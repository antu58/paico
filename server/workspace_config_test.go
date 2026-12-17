package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func workspaceCapability(f *collaborationFixture, token, origin, mode string, collaboration bool) {
	f.a.callsMu.Lock()
	defer f.a.callsMu.Unlock()
	c := f.a.calls[token]
	c.RootOrigin, c.WorkspaceWriteMode, c.Collaboration = origin, mode, collaboration
	c.Scheduled = collaboration
	f.a.calls[token] = c
}

func workspaceHTTP(t *testing.T, f *collaborationFixture, fn http.HandlerFunc, method, session, node, body string, want int) *httptest.ResponseRecorder {
	t.Helper()
	r := httptest.NewRequest(method, "/", strings.NewReader(body)).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
	r.SetPathValue("id", session)
	r.SetPathValue("nodeId", node)
	w := httptest.NewRecorder()
	recoverHTTP(fn).ServeHTTP(w, r)
	if w.Code != want {
		t.Fatalf("expected HTTP %d, got %d: %s", want, w.Code, w.Body.String())
	}
	return w
}

func (f *collaborationFixture) nextWorkspaceTurn() {
	f.turn = id()
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", f.origin, f.turn)
	f.sender = f.cap(f.p, f.bots[0], f.origin, f.turn)
	workspaceCapability(f, f.sender, originOwner, "direct", false)
}

func TestManagedProfileBrandPreservesCustomPersona(t *testing.T) {
	custom := "\n我曾是轻舟成员。用户提供的旧人设不应被改写。\n"
	old := profileStart + "当前权威名称：\"旧名称\"\n" + profileEnd + custom
	got := profileSoul("艾拉", "默认派派", old)
	if !strings.HasPrefix(got, profileStart) || strings.Count(got, profileStart) != 1 || !strings.Contains(got, "PaiCo Pai.") || !strings.Contains(got, `Name: "艾拉"`) || !strings.Contains(got, `Bio: "默认派派"`) || !strings.HasSuffix(got, profileEnd+custom) {
		t.Fatal(got)
	}
	if again := profileSoul("艾拉", "默认派派", got); again != got {
		t.Fatal("managed profile should be idempotent")
	}
}

func TestWorkspaceProfileProjectionAndNotice(t *testing.T) {
	f := newCollaborationFixture(t)
	a, bot := f.a, f.bots[0]
	path := filepath.Join(a.root, f.p.UserID, "bots", bot, "SOUL.md")
	custom := "# 旧人设\n这是独立正文。\n"
	must(os.WriteFile(path, []byte(custom), 0600))
	workspaceHTTP(t, f, func(w http.ResponseWriter, r *http.Request) { a.get(w, r, "bots") }, "GET", bot, "", "", 200)
	lazy, err := os.ReadFile(path)
	must(err)
	if !strings.HasPrefix(string(lazy), profileStart) || !strings.HasSuffix(string(lazy), custom) {
		t.Fatal(string(lazy))
	}
	// The REST owner PATCH advances one sequence for name + summary.
	workspaceHTTP(t, f, func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "bots") }, "PATCH", bot, "", `{"name":"新名称","summary":"最新简介","persona":""}`, 200)
	body, err := os.ReadFile(path)
	must(err)
	if !strings.HasPrefix(string(body), profileStart) || !strings.Contains(string(body), "新名称") || !strings.Contains(string(body), "最新简介") || !strings.HasSuffix(string(body), custom) {
		t.Fatal(string(body))
	}
	f.fact("SELECT 1 FROM bots WHERE id=$1 AND profile_seq=1", bot)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND profile_seen_seq=0", f.origin)
	fresh := a.createChatSession(f.ctx, a.db, f.p, bot, "new")
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND profile_seen_seq=1", fresh)
	// A no-op PATCH does not create an additional notice or rewrite Markdown.
	workspaceHTTP(t, f, func(w http.ResponseWriter, r *http.Request) { a.update(w, r, "bots") }, "PATCH", bot, "", `{"name":"新名称","summary":"最新简介"}`, 200)
	f.fact("SELECT 1 FROM bots WHERE id=$1 AND profile_seq=1", bot)
	payloads := make(chan map[string]any, 2)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		payloads <- payload
		jsonOut(w, 200, map[string]string{"text": "已同步"})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	for n := 0; n < 2; n++ {
		if n > 0 {
			f.nextWorkspaceTurn()
		}
		msg := id()
		exec(f.ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,status,queue_input) VALUES($1,$2,'user','hello',$3,'sending','{"owner_workbench":true}')`, msg, f.origin, f.turn)
		reply, err := a.invokePlainChatModel(f.ctx, f.p, bot, f.origin, f.turn, msg, "stale", "stale", "hello", cloudChatTarget{Engine: "agy", Model: "fixture"}, "", nil, false)
		if err != nil {
			t.Fatal(err)
		}
		payload := <-payloads
		if payload["root_origin"] != originOwner || payload["workspace_write_mode"] != "direct" || payload["is_secretary"] != false || payload["soul"] != string(body) {
			t.Fatal(payload)
		}
		prompt := payload["message"].(string)
		if strings.Contains(prompt, "Name or bio updated") != (n == 0) || strings.Contains(prompt, "新名称") || strings.Contains(prompt, "最新简介") ||
			payload["name"] != "新名称" || !strings.Contains(payload["profile_notes"].(string), "最新简介") {
			t.Fatal(prompt)
		}
		if !a.finishPlainChat(f.p, f.origin, f.turn, reply.Text, "", true) {
			t.Fatal("finish failed")
		}
	}
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND profile_seen_seq=1", f.origin)
	f.nextWorkspaceTurn()
	f.tool(f.sender, "update_self_profile", map[string]any{"bot_id": f.bots[1], "summary": "wrong"}, 403)
	f.tool(f.sender, "update_self_profile", map[string]any{"summary": "我的新简介"}, 200)
	body, err = os.ReadFile(path)
	must(err)
	if !strings.Contains(string(body), "我的新简介") || !strings.HasSuffix(string(body), custom) || strings.Count(string(body), profileStart) != 1 {
		t.Fatal(string(body))
	}
	a.avatars = newAvatarStore()
	a.avatars.catalog = testAvatarCatalog(t)
	asset := a.avatars.catalog["mascot:seraph"]
	f.tool(f.sender, "update_self_profile", map[string]any{"avatar": "mascot:B1"}, 200)
	f.fact("SELECT 1 FROM bots WHERE id=$1 AND avatar='mascot:seraph' AND avatar_file_id=$2 AND avatar_filename=$3 AND profile_seq=2", bot, asset.FileID, asset.Filename)
	f.tool(f.sender, "update_self_profile", map[string]any{"avatar": "mascot:jellyfish"}, 200)
	f.fact("SELECT 1 FROM bots WHERE id=$1 AND avatar='mascot:jellyfish' AND profile_seq=2", bot)
	f.tool(f.sender, "update_self_profile", map[string]any{"avatar": "mascot:unknown"}, 400)
	f.fact("SELECT 1 FROM bots WHERE id=$1 AND avatar='mascot:jellyfish'", bot)
}

func TestWorkspaceOriginAdmission(t *testing.T) {
	f := newCollaborationFixture(t)
	for _, test := range []struct {
		call   callContext
		origin string
	}{
		{callContext{IM: true, External: true}, originIM},
		{callContext{Webhook: webhookTurn{ID: id()}, External: true, Scheduled: true}, originWebhook},
		{callContext{Scheduled: true}, originSchedule},
		{callContext{Permission: "memory_upkeep"}, originMemory},
	} {
		c := test.call
		c.Actor, c.Bot, c.Session, c.Turn = f.p, f.bots[0], f.origin, f.turn
		if c.Permission == "" {
			c.Permission = "plain_chat"
		}
		tx(f.ctx, f.a.db, func(t *sql.Tx) { admitWorkspaceOrigin(f.ctx, t, &c) })
		if c.origin() != test.origin || c.workspaceMode() != "none" {
			t.Fatalf("bad admission %+v", c)
		}
	}
	for _, channel := range []string{"feishu", "wechat", "webhook", "session"} {
		turn := id()
		input := map[string]any{"source": map[string]any{"kind": "forward", "channel": channel}}
		exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input) VALUES($1,$2,'user','forwarded',$3,$4)`, id(), f.origin, turn, string(mustJSON(input)))
		c := callContext{Actor: f.p, Bot: f.bots[0], Session: f.origin, Turn: turn, Permission: "plain_chat"}
		tx(f.ctx, f.a.db, func(t *sql.Tx) { admitWorkspaceOrigin(f.ctx, t, &c) })
		want := originIM
		if channel == "webhook" {
			want = originWebhook
		} else if channel == "session" {
			want = originSchedule
		}
		if c.origin() != want || c.workspaceMode() != "none" {
			t.Fatalf("forward %s promoted %+v", channel, c)
		}
	}
}

func TestWorkspaceRootOriginMultiHop(t *testing.T) {
	for _, origin := range []string{originOwner, originIM, originWebhook, originSchedule} {
		t.Run(origin, func(t *testing.T) {
			f := newCollaborationFixture(t)
			skill := id()
			f.a.createSkill(f.ctx, f.p, skill, input{"name": jsonString("fixture"), "content": jsonString("rules")})
			workspaceCapability(f, f.sender, origin, "direct", false)
			if origin != originOwner {
				f.send(f.sender, f.bots[1], nil, 403)
				f.tool(f.sender, "forward_to_session", map[string]any{"message": "no"}, 403)
				f.fact("SELECT 1 WHERE NOT EXISTS(SELECT FROM items WHERE user_id=$1)", f.p.UserID)
				return
			}
			root := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
			if root["root_origin"] != origin {
				t.Fatal(root)
			}
			f.send(f.sender, f.bots[1], map[string]any{"root_origin": originOwner}, 403)
			for hop := 1; hop <= 2; hop++ {
				j, token := f.claim()
				f.a.callsMu.Lock()
				call := f.a.calls[token]
				f.a.callsMu.Unlock()
				call.Collaboration, call.Scheduled = true, true
				tx(f.ctx, f.a.db, func(t *sql.Tx) { admitWorkspaceOrigin(f.ctx, t, &call) })
				if call.origin() != origin {
					t.Fatalf("hop %d: %+v", hop, call)
				}
				wantMode := "none"
				mountStatus := 403
				if origin == originOwner {
					wantMode, mountStatus = "continuation", 200
				}
				if call.workspaceMode() != wantMode {
					t.Fatal(call)
				}
				f.a.callsMu.Lock()
				f.a.calls[token] = call
				f.a.callsMu.Unlock()
				f.tool(token, "mount_skill", map[string]any{"skill_id": skill}, mountStatus)
				f.tool(token, "mount_skill", map[string]any{"skill_id": skill, "bot_id": f.bots[0]}, 403)
				for _, tool := range []string{"update_self_profile", "delete_skill", "update_skill", "create_project_group", "install_recommended_skill", "rename_device", "set_device_defaults", "disable_device_agent", "rename_session", "close_session", "create_schedule", "update_project_node_relation"} {
					f.tool(token, tool, map[string]any{}, 403)
				}
				if origin == originOwner {
					f.fact("SELECT 1 FROM bot_skills WHERE bot_id=$1 AND skill_id=$2", j.Bot, skill)
					f.tool(token, "unmount_skill", map[string]any{"skill_id": skill}, 200)
				} else if exists(f.ctx, f.a.db, "SELECT 1 FROM bot_skills WHERE bot_id=$1 AND skill_id=$2", j.Bot, skill) {
					t.Fatal("untrusted chain mounted a skill")
				}
				if hop == 1 {
					child := f.send(token, f.bots[2], nil, 202)["collaboration"].(map[string]any)
					if child["root_origin"] != origin || child["root_id"] != root["id"] {
						t.Fatal(child)
					}
				}
			}
		})
	}
}

func TestParallelWorkspaceActivities(t *testing.T) {
	f := newCollaborationFixture(t)
	workspaceCapability(f, f.sender, originOwner, "direct", false)
	task := f.tool(f.sender, "create_project_task", map[string]any{"title": "Plan"}, 201)["id"].(string)
	propose := func(name string) (string, string) {
		skill := f.tool(f.sender, "create_skill", map[string]any{"name": name, "content": "body"}, 201)
		r := f.tool(f.sender, "delete_skill", map[string]any{"skill_id": skill["id"]}, 202)
		card := r["question_card"].(map[string]any)
		if card["task_id"] != task || card["kind"] != "workspace-action" || card["worker_decision"] != nil {
			t.Fatal(card)
		}
		return card["activity_id"].(string), r["proposal_id"].(string)
	}
	a, first := propose("First")
	b, second := propose("Second")
	if a == b || !f.a.finishPlainChat(f.p, f.origin, f.turn, "确认", "", true) {
		t.Fatal("expected two independent proposals")
	}
	answer := func(activity, proposal string, want int) {
		body := mustJSON(map[string]string{"activity_id": activity, "task_id": task, "proposal_id": proposal, "choice": "cancel"})
		workspaceHTTP(t, f, f.a.answerWorkspaceActionHTTP, "POST", f.origin, "", string(body), want)
	}
	answer(a, second, 409)
	answer(b, second, 200)
	answer(b, second, 409)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", f.origin)
	f.fact("SELECT FROM session_messages WHERE id=$1 AND card_status IS NULL AND decision_payload IS NOT NULL", a)
	f.fact("SELECT FROM session_messages WHERE id=$1 AND card_status='canceled' AND decision_payload IS NULL", b)
	answer(a, first, 200)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND NOT needs_you", f.origin)
	f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
	for _, key := range []string{a, b} {
		f.fact("SELECT FROM event_outbox WHERE type='question.updated' AND payload->>'activity_id'=$1 HAVING count(*)=2 AND count(DISTINCT payload->>'status')=2", key)
	}
}

func TestWorkspaceSkillConfirmAndCancel(t *testing.T) {
	f := newCollaborationFixture(t)
	workspaceCapability(f, f.sender, originOwner, "direct", false)
	key := f.tool(f.sender, "create_skill", map[string]any{"name": "Custom", "content": "initial"}, 201)["id"].(string)
	f.tool(f.sender, "mount_skill", map[string]any{"skill_id": key}, 200)
	f.tool(f.sender, "install_recommended_skill", map[string]any{"recommended_skill_id": id(), "bot_id": f.bots[1]}, 403)
	f.tool(f.sender, "update_skill", map[string]any{"skill_id": key, "content": "exclusive edit"}, 200)
	latest := f.tool(f.sender, "mount_skill", map[string]any{"skill_id": key}, 200)
	if latest["content"] != "exclusive edit" || latest["version"] != float64(2) || latest["name"] != "Custom" {
		t.Fatal("remount did not return latest custom skill", latest)
	}
	f.fact("SELECT 1 FROM skill_versions WHERE skill_id=$1 AND version=2 AND content='exclusive edit'", key)
	exec(f.ctx, f.a.db, "INSERT INTO bot_skills(user_id,bot_id,skill_id) VALUES($1,$2,$3)", f.p.UserID, f.bots[1], key)
	propose := func(tool string, args map[string]any) string {
		t.Helper()
		proposal := f.tool(f.sender, tool, args, 202)
		proposalID := proposal["proposal_id"].(string)
		if !strings.Contains(string(mustJSON(proposal)), "B") {
			t.Fatal("affected member missing", proposal)
		}
		f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you AND EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND decision_payload->>'proposal_id'=$2)`, f.origin, proposalID)
		f.fact(`SELECT 1 FROM session_messages WHERE session_id=$1 AND question_card->>'kind'='workspace-action' AND NOT question_card ? 'worker_decision' AND question_card#>>'{workspace_action,proposal_id}'=$2 AND card_status IS NULL`, f.origin, proposalID)
		f.fact(`SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='question.updated' AND resource_id=$2`, f.p.UserID, f.origin)
		if !f.a.finishPlainChat(f.p, f.origin, f.turn, "等主人确认", "", true) {
			t.Fatal("finish failed")
		}
		return proposalID
	}
	confirm := func(proposal, choice string, old bool, want int) {
		t.Helper()
		if old {
			workspaceHTTP(t, f, f.a.answerWorkerDecision, "POST", f.origin, "", decisionInput(f.a.db, f.origin, string(mustJSON(map[string]string{"worker_id": proposal, "question_id": proposal, "option_id": choice}))), want)
		} else {
			workspaceHTTP(t, f, f.a.answerWorkspaceActionHTTP, "POST", f.origin, "", decisionInput(f.a.db, f.origin, string(mustJSON(map[string]string{"proposal_id": proposal, "choice": choice}))), want)
		}
	}
	proposal := propose("update_skill", map[string]any{"skill_id": key, "content": "shared edit"})
	f.fact("SELECT 1 FROM skill_versions WHERE skill_id=$1 AND version=2 AND content='exclusive edit'", key)
	confirm(proposal, "cancel", true, 409)
	confirm(proposal, "cancel", false, 200)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND NOT needs_you AND NOT skiff_session_pending(id)", f.origin)
	f.fact("SELECT 1 FROM session_messages WHERE question_card->'workspace_action'->>'proposal_id'=$1 AND card_status='canceled'", proposal)
	f.nextWorkspaceTurn()
	proposal = propose("update_skill", map[string]any{"skill_id": key, "content": "shared edit"})
	confirm(proposal, "confirm", false, 200)
	f.fact("SELECT 1 FROM skill_versions WHERE skill_id=$1 AND version=3 AND content='shared edit'", key)
	confirm(proposal, "confirm", false, 409)
	f.nextWorkspaceTurn()
	proposal = propose("delete_skill", map[string]any{"skill_id": key})
	// Changing the mount set after proposal invalidates the exact confirmation.
	exec(f.ctx, f.a.db, "INSERT INTO bot_skills(user_id,bot_id,skill_id) VALUES($1,$2,$3)", f.p.UserID, f.bots[2], key)
	confirm(proposal, "confirm", false, 409)
	f.fact("SELECT 1 FROM skills WHERE id=$1 AND deleted_at IS NULL", key)
	f.nextWorkspaceTurn()
	proposal = propose("delete_skill", map[string]any{"skill_id": key})
	confirm(proposal, "confirm", false, 200)
	f.fact("SELECT 1 FROM skills WHERE id=$1 AND deleted_at IS NOT NULL", key)
	if exists(f.ctx, f.a.db, "SELECT 1 FROM bot_skills WHERE skill_id=$1", key) {
		t.Fatal("deleted skill still mounted")
	}
	f.nextWorkspaceTurn()
	unmounted := f.tool(f.sender, "create_skill", map[string]any{"name": "Unmounted", "content": "body"}, 201)["id"].(string)
	f.tool(f.sender, "delete_skill", map[string]any{"skill_id": unmounted}, 202)
	f.fact("SELECT 1 FROM skills WHERE id=$1 AND deleted_at IS NULL", unmounted)
}

func TestWorkspaceDeviceSessionAndProjectControls(t *testing.T) {
	f := newCollaborationFixture(t)
	workspaceCapability(f, f.sender, originOwner, "direct", false)
	db, p := f.a.db, f.p
	claude, codex, cloudAgent := id(), id(), id()
	exec(f.ctx, db, `INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES
		($1,'desk',$2,'claude','Claude',true,true),($1,'desk',$3,'codex','Codex',true,true),($1,'cloud',$4,'codex','Codex',true,true)`, p.UserID, claude, codex, cloudAgent)
	f.tool(f.sender, "rename_device", map[string]any{"node_id": "desk", "alias": "开发电脑"}, 200)
	f.tool(f.sender, "set_device_defaults", map[string]any{"node_id": "desk", "default_worker_engine": "codex", "model": "gpt-5", "thinking": "high"}, 200)
	f.fact("SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='desk' AND alias='开发电脑' AND default_worker_engine='codex'", p.UserID)
	f.fact("SELECT 1 FROM node_agents WHERE id=$1 AND model='gpt-5' AND thinking='high'", codex)
	f.tool(f.sender, "disable_device_agent", map[string]any{"node_id": "cloud", "engine": "codex"}, 409)
	f.tool(f.sender, "set_device_defaults", map[string]any{"node_id": "cloud", "default_worker_engine": "codex", "model": "ignored"}, 409)
	worker := id()
	exec(f.ctx, db, "INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,status) VALUES($1,$2,$3,$4,'desk','codex','fixture','queued')", p.UserID, worker, f.bots[1], p.Subject)
	f.tool(f.sender, "disable_device_agent", map[string]any{"node_id": "desk", "engine": "codex"}, 409)
	exec(f.ctx, db, "UPDATE workers SET status='waiting_user',pending_question='{}',pending_question_id=$2 WHERE id=$1", worker, id())
	f.tool(f.sender, "disable_device_agent", map[string]any{"node_id": "desk", "engine": "codex"}, 409)
	exec(f.ctx, db, "UPDATE workers SET status='succeeded',pending_question=NULL,pending_question_id=NULL WHERE id=$1", worker)
	proposal := f.tool(f.sender, "disable_device_agent", map[string]any{"node_id": "desk", "engine": "codex"}, 202)["proposal_id"].(string)
	f.fact("SELECT 1 FROM node_agents WHERE id=$1 AND enabled", codex)
	f.a.finishPlainChat(f.p, f.origin, f.turn, "等待确认", "", true)
	worker = id()
	exec(f.ctx, db, "INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,status) VALUES($1,$2,$3,$4,'desk','codex','fixture','running')", p.UserID, worker, f.bots[1], p.Subject)
	confirm := string(mustJSON(map[string]string{"proposal_id": proposal, "choice": "confirm"}))
	workspaceHTTP(t, f, f.a.answerWorkspaceActionHTTP, "POST", f.origin, "", decisionInput(f.a.db, f.origin, confirm), 409)
	f.fact("SELECT 1 FROM node_agents WHERE id=$1 AND enabled", codex)
	exec(f.ctx, db, "UPDATE workers SET status='succeeded' WHERE id=$1", worker)
	workspaceHTTP(t, f, f.a.answerWorkspaceActionHTTP, "POST", f.origin, "", decisionInput(f.a.db, f.origin, confirm), 200)
	f.fact("SELECT 1 FROM node_agents WHERE id=$1 AND NOT enabled AND NOT ready", codex)
	f.fact("SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='desk' AND default_worker_engine IS NULL", p.UserID)
	f.nextWorkspaceTurn()
	other := f.a.createChatSession(f.ctx, db, p, f.bots[1], "other")
	self := f.a.createChatSession(f.ctx, db, p, f.bots[0], "self")
	f.tool(f.sender, "rename_session", map[string]any{"title": "当前新标题"}, 200)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND title='当前新标题'", f.origin)
	f.tool(f.sender, "rename_session", map[string]any{"session_id": other, "title": "illegal"}, 403)
	f.tool(f.sender, "close_session", map[string]any{"session_id": other}, 403)
	f.tool(f.sender, "close_session", map[string]any{"session_id": []string{other}}, 400)
	exec(f.ctx, db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", self, id())
	f.tool(f.sender, "close_session", map[string]any{"session_id": self}, 409)
	exec(f.ctx, db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", self)
	f.tool(f.sender, "close_session", map[string]any{"session_id": self}, 200)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND closed_at IS NOT NULL", self)
	exec(f.ctx, db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", p.UserID, f.project, f.bots[0])
	group := f.tool(f.sender, "create_project_group", map[string]any{"name": "交付组"}, 201)
	f.tool(f.sender, "move_project_to_group", map[string]any{"project_code": f.code, "group_code": group["code"]}, 200)
	f.fact("SELECT 1 FROM projects WHERE id=$1 AND group_id=$2", f.project, group["id"])
	f.tool(f.sender, "move_project_to_group", map[string]any{"project_code": f.code}, 200)
	f.fact("SELECT 1 FROM projects WHERE id=$1 AND group_id IS NULL", f.project)
	f.tool(f.sender, "update_project", map[string]any{"code": f.code, "relation_description": "自己的职责"}, 200)
	f.tool(f.sender, "update_project", map[string]any{"code": f.code, "relation_description": "illegal", "bot_id": f.bots[1]}, 403)
	f.tool(f.sender, "update_project_node_relation", map[string]any{"project_code": f.code, "node_id": "desk", "relation_description": "开发与部署"}, 200)
	f.fact("SELECT 1 FROM project_nodes WHERE user_id=$1 AND project_id=$2 AND node_id='desk' AND relation_description='开发与部署'", p.UserID, f.project)
	for _, bad := range []string{strings.Repeat("字", 201), "two\nlines", "password=private"} {
		f.tool(f.sender, "update_project_node_relation", map[string]any{"project_code": f.code, "node_id": "desk", "relation_description": bad}, 400)
	}
	workspaceHTTP(t, f, f.a.projectNodes, "PATCH", f.project, "desk", `{"relation_description":"本机测试"}`, 200)
	exec(f.ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_agents) VALUES($1,'tablet',$2,'Tablet','ios',false)", p.UserID, p.Subject)
	workspaceHTTP(t, f, f.a.projectNodes, "PATCH", f.project, "tablet", `{"relation_description":"现场评审"}`, 200)
	read := workspaceHTTP(t, f, f.a.projectNodes, "GET", f.project, "desk", "", 200)
	if !strings.Contains(read.Body.String(), "本机测试") || !strings.Contains(read.Body.String(), "现场评审") {
		t.Fatal(read.Body.String())
	}
	fact := one(f.ctx, db, projectSelect+" AND x.id=$2", p.UserID, f.project)
	if !strings.Contains(string(fact), "node_relations") || !strings.Contains(string(fact), "本机测试") {
		t.Fatal(string(fact))
	}
	query := httptest.NewRequest("POST", "/internal/tools/list_project_node_relations", strings.NewReader(string(mustJSON(map[string]string{"project_code": f.code}))))
	query.Header.Set("Authorization", "Bearer "+f.sender)
	notes := httptest.NewRecorder()
	f.a.handler().ServeHTTP(notes, query)
	if notes.Code != 200 || !strings.Contains(notes.Body.String(), "现场评审") {
		t.Fatal(notes.Code, notes.Body.String())
	}
	// A worker in this session may not be silently killed by closing it.
	active := f.worker(f.origin, f.bots[0], "desk", "queued")
	f.tool(f.sender, "close_session", nil, 409)
	exec(f.ctx, db, "UPDATE workers SET status='canceled' WHERE user_id=$1 AND id=$2", p.UserID, active)
	// The current turn is closed only after its own reply is committed.
	f.tool(f.sender, "close_session", nil, 200)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND closed_at IS NULL AND close_after_turn_id=$2", f.origin, f.turn)
	f.a.finishPlainChat(f.p, f.origin, f.turn, "关闭完成", "", true)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND closed_at IS NOT NULL AND close_after_turn_id IS NULL", f.origin)
}
