package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestModelProfileKeepsAuthoredNotes(t *testing.T) {
	for _, zh := range []bool{true, false} {
		seed := newAccountProfile(zh)
		soul := botFiles(seed.name, seed.persona, "", seed.summary)["SOUL.md"]
		if profileNotes(seed.name, seed.summary, soul) != "" {
			t.Fatal("duplicated default persona")
		}
		legacy := " I keep communication concise, clear, and focused on your goals."
		if zh {
			legacy = "沟通时我简洁自然，以主人的目标为先。"
		}
		old := botFiles(seed.name, seed.persona+legacy, "", seed.summary)["SOUL.md"]
		if profileNotes(seed.name, seed.summary, old) != "" {
			t.Fatal("legacy default persona injected")
		}
		for _, client := range []string{"web", "desktop", "ios", "android"} {
			_, welcome := welcomeCopy(zh, client)
			if welcomeContext(welcome, "ok") == welcome || welcomeContext(welcome, "quote the welcome") != welcome || welcomeContext(welcome, "刚才那段原文") != welcome {
				t.Fatal("prior welcome projection")
			}
		}
		const authored = "\n# My notes\n" + "只核对已确认的要求。\n\n"
		custom := profileSoul("Ada", "自定义简介", authored)
		if got := profileNotes("Ada", "自定义简介", custom); !strings.HasSuffix(got, authored) || !strings.Contains(got, "自定义简介") || strings.Contains(got, profileStart) {
			t.Fatal(got)
		}
	}
}

func TestCardInputEmptyArraysAndTypes(t *testing.T) {
	actionInput := actionCatalog["cards.send"].actionInput
	card := func(raw string) input { return input{"action": mustJSON("cards.send"), "input": json.RawMessage(raw)} }
	backend, data := actionInput(card(`{"to":"owner","description":"ok?","task_code":"T-001","secret_refs":[],"attachments":[],"options":[]}`))
	if backend != "ask_project_task" || len(data) != 2 || data.str("question") != "ok?" {
		t.Fatal("untrimmed card")
	}
	for _, tc := range []struct{ raw, path string }{
		{`{"to":"owner","description":"ok?","options":[7]}`, "options[0]"},
		{`{"to":"device","description":"run","task_id":"private-title"}`, "task_id"},
	} {
		func() {
			defer func() {
				err, ok := recover().(apiError)
				if !ok || !strings.Contains(err.message, tc.path) || strings.Contains(err.message, "private-title") {
					t.Error("invalid field diagnostic")
				}
			}()
			actionInput(card(tc.raw))
		}()
	}
}

func TestModelTaskStatusesAndActionBoundary(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	session, turn := a.createChatSession(ctx, a.db, p, bot, "Plan"), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", session, turn)
	f := collaborationFixture{t: t, a: a, p: p, ctx: ctx}
	token := f.cap(p, bot, session, turn)
	use := func(action string, args map[string]any, status int) map[string]any {
		t.Helper()
		return f.tool(token, "use_action", map[string]any{"action": action, "input": args}, status)
	}
	for _, s := range []string{"planned", "todo"} {
		row := use("tasks.create", map[string]any{"title": s, "status": s}, 201)
		if row["status"] != s || row["project_id"] != nil || len(row["activities"].([]any)) > 0 {
			t.Fatal(row)
		}
	}
	for _, s := range []string{"planned", "todo", "doing", "needs-you", "done"} {
		if s == "done" {
			// A Pai cannot close a task while its owner question is pending.
			use("tasks.update", map[string]any{"task_code": "T-001", "status": s}, 409)
			callPlatform(t, a, "PATCH", "/api/v1/tasks/T-001", "updateTask", `{"status":"doing"}`, false, 200)
		}
		row := use("tasks.update", map[string]any{"task_code": "T-001", "status": s}, 200)
		if row["code"] != "T-001" || row["status"] != s {
			t.Fatal(row)
		}
		for _, list := range []map[string]any{
			platformObject(t, callPlatform(t, a, "GET", "/api/v1/tasks?status="+s+"&task_code=T-001", "listTasks", "", false, 200)),
			use("tasks.list", map[string]any{"task_code": "T-001", "status": s}, 200),
		} {
			rows := list["tasks"].([]any)
			if len(rows) != 1 || rows[0].(map[string]any)["status"] != s {
				t.Fatal(list)
			}
		}
	}
	use("tasks.update", map[string]any{"task_code": "T-001", "status": "doing"}, 409)
	callPlatform(t, a, "POST", "/api/v1/tasks/T-001/reopen", "reopenTask", "{}", false, 200)
	use("tasks.update", map[string]any{"task_code": "T-001", "status": "canceled"}, 200)
	// Existing blocked rows remain individually filterable but are not a new planning state.
	callPlatform(t, a, "PATCH", "/api/v1/tasks/T-002", "updateTask", `{"status":"blocked"}`, false, 400)
	use("tasks.update", map[string]any{"task_code": "T-002", "status": "blocked"}, 400)
	for filter, want := range map[string]int{"active": 1, "in_progress": 0} {
		if rows := use("tasks.list", map[string]any{"status": filter}, 200)["tasks"].([]any); len(rows) != want {
			t.Fatal(filter, rows)
		}
	}
	exec(ctx, a.db, "UPDATE items SET status='blocked' WHERE user_id=$1 AND code='T-002'", p.UserID)
	for _, list := range []map[string]any{
		platformObject(t, callPlatform(t, a, "GET", "/api/v1/tasks?status=blocked", "listTasks", "", false, 200)),
		use("tasks.list", map[string]any{"status": "blocked"}, 200),
	} {
		rows := list["tasks"].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["code"] != "T-002" {
			t.Fatal(list)
		}
	}
	callPlatform(t, a, "GET", "/api/v1/tasks?status=invalid", "listTasks", "", false, 400)
	use("tasks.list", map[string]any{"status": "invalid"}, 400)
	for _, key := range []string{"dispatch_worker", "https://invalid.invalid", "../internal/tools/list_projects", "__proto__", "command"} {
		use(key, map[string]any{}, 403)
	}
	for _, data := range []map[string]any{{"status": "done", "title": "invalid"}, {"title": "bad", "extra": 1}, {"title": false}, {"title": nil}} {
		use("tasks.create", data, 400)
	}
	use("event_subscriptions.create", map[string]any{"event_type": "device.online", "filters": map[string]any{"url": "invalid"}}, 403)
	use("skills.install_recommended", map[string]any{"slug": "x", "recommended_skill_id": id()}, 400)
	use("activities.cancel", map[string]any{"worker_id": id()}, 403)
	use("tasks.update", map[string]any{"status": "done"}, 400)
	f.tool(token, "use_action", map[string]any{"action": "tasks.list", "input": map[string]any{}, "url": "x"}, 400)
	f.fact("SELECT FROM items WHERE user_id=$1 GROUP BY user_id HAVING count(*)=2", p.UserID)
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", session)
	use("tasks.create", map[string]any{"title": "stale"}, 403)
}

func TestModelActionUntrustedAndIdempotent(t *testing.T) {
	f := newCollaborationFixture(t)
	call := f.a.calls[f.sender]
	call.SourceMessageID = id()
	f.a.calls[f.sender] = call
	request := func(title string, status int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/internal/tools/use_action", strings.NewReader(string(mustJSON(map[string]any{"action": "tasks.create", "input": map[string]string{"title": title}}))))
		r.Header.Set("Authorization", "Bearer "+f.sender)
		if title != "no-operation" {
			r.Header.Set("X-Skiff-Tool-Operation", digest("model-action"))
		}
		w := httptest.NewRecorder()
		f.a.toolTestHandler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("got %d want %d: %s", w.Code, status, w.Body)
		}
		var row struct{ ID string }
		must(json.Unmarshal(w.Body.Bytes(), &row))
		return row.ID
	}
	request("no-operation", 400)
	key := request("one", 201)
	if key == "" || request("one", 201) != key {
		t.Fatal("action replay created duplicate task")
	}
	request("two", 409)
	for _, origin := range []string{originIM, originWebhook, originSchedule, originBusinessEvent} {
		call.RootOrigin = origin
		call.WorkspaceWriteMode = "direct"
		call.Tools = &toolFacts{save: true}
		f.a.calls[f.sender] = call
		for action, data := range map[string]map[string]any{
			"memory": {"op": "find"}, "memory.index": {}, "memory.save": {"note": "untrusted"},
			"cards.send": {"to": "pai:B", "description": "no"}, "collaborations.forward": {"target_task_id": key, "message": "no"},
			"tasks.create": {"title": "hidden"}, "skills.mount": {"skill_id": id()}, "mcp_servers.list": {}, "mcp_servers.delete": {"id": "mcp_" + id()}, "devices.set_defaults": {"device": "desk", "default_engine": "codex"},
		} {
			f.tool(f.sender, "use_action", map[string]any{"action": action, "input": data}, 403)
		}
	}
	f.fact("SELECT FROM items WHERE user_id=$1 GROUP BY user_id HAVING count(*)=1", f.p.UserID)
}

func TestModelActionNamesAndConfirmation(t *testing.T) {
	f := newCollaborationFixture(t)
	workspaceCapability(f, f.sender, originOwner, "direct", false)
	use := func(action string, data map[string]any, code int) map[string]any {
		t.Helper()
		return f.tool(f.sender, "use_action", map[string]any{"action": action, "input": data}, code)
	}
	use("devices.rename", map[string]any{"device": "Desk", "alias": "QA"}, 403)
	f.fact("SELECT FROM agent_nodes WHERE user_id=$1 AND id='desk' AND coalesce(alias,'')=''", f.p.UserID)
	use("cards.send", map[string]any{"to": "pai:B", "title": "Check", "description": "Verify this"}, 202)
	f.fact("SELECT FROM task_cards WHERE user_id=$1 AND to_bot_id=$2", f.p.UserID, f.bots[1])
	exec(f.ctx, f.a.db, "UPDATE bots SET name='B' WHERE id=$1", f.bots[2])
	use("cards.send", map[string]any{"to": "pai:B", "title": "Check", "description": "Verify this"}, 409)
	use("skills.create", map[string]any{"name": "Custom", "content": "fixture", "scope": "pai"}, 201)
	use("skills.delete", map[string]any{"skill_id": id()}, 403)
}

func TestOwnerSkillActions(t *testing.T) {
	f := newCollaborationFixture(t)
	f.a.initRecommendedSkills(f.ctx)
	use := func(op string, data map[string]any, code int) map[string]any {
		t.Helper()
		return f.tool(f.sender, "use_action", map[string]any{"action": "skills." + op, "input": data}, code)
	}
	recs := use("list_recommended", map[string]any{}, 200)["items"].([]any)
	rec := map[string]any{"recommended_skill_id": recs[0].(map[string]any)["id"]}
	installed := use("install_recommended", rec, 201)["skill_id"]
	if installed == nil || installed != use("install_recommended", rec, 200)["skill_id"] {
		t.Fatal("copy was not idempotent")
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM bot_skills WHERE skill_id=$1)", installed)
	data := map[string]any{"name": "personal-fixture", "content": "body", "scope": "pai"}
	operation := digest(id())
	create := func() any { return f.tool(f.sender, "create_skill", data, 201, operation)["skill_id"] }
	key := create()
	if key == nil || key != create() {
		t.Fatal("replayed creation")
	}
	use("update", map[string]any{"skill_id": key, "content": "changed"}, 200)
	f.fact("SELECT FROM skill_versions WHERE skill_id=$1 AND version=2 AND content='changed'", key)
	args := map[string]any{"skill_id": key}
	use("mount", args, 200)
	f.fact("SELECT FROM bot_skills WHERE bot_id=$1 AND skill_id=$2", f.bots[0], key)
	f.fact("SELECT FROM event_outbox WHERE resource_id=$1 AND type='bot.updated'", f.bots[0])
	items := use("list", map[string]any{"query": "personal-fixture"}, 200)["items"].([]any)
	if len(items) != 1 || items[0].(map[string]any)["mounted"] != true {
		t.Fatal("missing mount")
	}
	use("unmount", args, 200)
	args["pai_id"] = f.bots[1]
	use("mount", args, 200)
	f.fact("SELECT FROM bot_skills WHERE skill_id=$1 HAVING count(*)=1 AND min(bot_id)=$2", key, f.bots[1])
	other := f.a.initUser(f.ctx, "peer")
	peer := id()
	seedTestHost(f.ctx, f.a.db, other)
	exec(f.ctx, f.a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'peer','seed','seed.webp')`, other, peer)
	args["pai_id"] = peer
	use("mount", args, 403)
	use("list", map[string]any{"pai_id": peer}, 403)
	use("mount", map[string]any{"skill_id": key, "bot_id": peer}, 400)
	foreign := f.a.createSkill(f.ctx, actor{UserID: other}, id(), input{"name": jsonString("Other"), "content": jsonString("private")})
	use("mount", map[string]any{"skill_id": foreign}, 404)
	use("update", map[string]any{"skill_id": foreign, "content": "overwritten"}, 404)
	f.tool(f.sender, "create_skill", map[string]any{"name": "remote", "source_ref": "https://127.0.0.1/skill"}, 422, digest(id()))
}

func TestModelScheduleTaskCancelFencesOnlyItsTurn(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.scheduler()
	s := f.a.createSchedule(f.ctx, f.p, f.bots[0], input{"schedule_kind": mustJSON("once"), "run_at": mustJSON(time.Now().Add(time.Hour)), "content": mustJSON("check"), "executor_bot_id": mustJSON(f.bots[1])})
	tx(f.ctx, f.a.db, func(t *sql.Tx) { f.a.requestScheduleRun(f.ctx, t, f.p.UserID, s.ID, false) })
	j := d.claim(f.ctx, scheduleCandidate{UserID: f.p.UserID, ID: s.ID}, true)
	if j == nil {
		t.Fatal("claim lost")
	}
	execute := func(ctx context.Context, s scheduledTask, p actor, session, turn, msg string) (chatModelReply, error) {
		c := callContext{Actor: p, Bot: s.ExecutorBotID, Session: session, Turn: turn, SourceMessageID: msg, Permission: "plain_chat", Scheduled: true}
		tx(ctx, f.a.db, func(t *sql.Tx) { admitWorkspaceOrigin(ctx, t, &c) })
		if c.Bot != f.bots[1] || c.TaskID == "" || c.pass().mode != "continuation" {
			t.Error("missing scheduled executor authority")
		}
		token := f.cap(p, c.Bot, session, turn)
		c.Until = p.Expires
		f.a.callsMu.Lock()
		f.a.calls[token] = c
		f.a.callsMu.Unlock()
		f.tool(token, "use_action", map[string]any{"action": "projects.update", "input": map[string]any{"code": f.code, "context_note": "verified", "append_context_note": true}}, 200)
		f.fact("SELECT FROM projects WHERE id=$1 AND context_note='verified'", f.project)
		f.tool(token, "use_action", map[string]any{"action": "projects.update", "input": map[string]any{"code": f.code, "name": "forbidden"}}, 400)
		f.tool(token, "use_action", map[string]any{"action": "memory", "input": map[string]any{"op": "find"}}, 403)
		r := httptest.NewRequest("PATCH", "/api/v1/tasks/"+c.TaskID, strings.NewReader(`{"status":"canceled"}`))
		r.SetPathValue("id", c.TaskID)
		r = r.WithContext(context.WithValue(r.Context(), contextKey{}, p))
		f.a.cancelCollaboration(ctx, p, nil, msg)
		f.a.taskHTTP(httptest.NewRecorder(), r, "")
		if origin, _, _ := continuationSource(ctx, f.a.db, c); origin != "" {
			t.Error("canceled schedule retained authority")
		}
		return chatModelReply{Text: "late reply"}, nil
	}
	job, _ := f.claim()
	reply, err := execute(f.ctx, s, f.p, job.Session, job.Turn, job.ID)
	for range 2 {
		f.a.collaborationDispatcher().saveOutcome(job, reply, err)
	}
	f.fact("SELECT FROM items WHERE user_id=$1 AND bot_id=$2 HAVING count(*)=1", f.p.UserID, f.bots[1])
	f.fact("SELECT FROM items WHERE user_id=$1 AND bot_id=$2 AND status='canceled' AND closed_at IS NOT NULL", f.p.UserID, f.bots[1])
	f.fact("SELECT FROM scheduled_tasks WHERE id=$1 AND running_at IS NULL AND NOT enabled AND next_run_at IS NULL", s.ID)
}
