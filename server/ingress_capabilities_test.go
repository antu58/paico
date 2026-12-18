package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/connector"
)

func (f *imFixture) inboundMode(mode string) connector.Inbound {
	a, ctx, t := f.a, f.ctx, f.t
	e := f.external("feishu", "p2p")
	if mode != requireApproval {
		t.Setenv("CONNECTOR_ENCRYPTION_KEY", digest(id()))
		exec(ctx, a.db, "UPDATE connectors SET secret_ciphertext=$1 WHERE id=$2", a.encrypt("fixture-only"), e.ConnectorID)
		settings := map[string]string{"trust_mode": mode}
		if mode == fullTrust {
			a.imDispatcher().send = func(_ context.Context, _, _ string, d connector.Delivery) error {
				settings["binding_code"] = d.Text[len(d.Text)-16:]
				return nil
			}
			f.submit(e, "/bind")
		}
		callPlatform(t, a, "PATCH", "/api/v1/bots/"+f.bot+"/connectors/"+e.ConnectorID, "updateBotConnector", string(mustJSON(settings)), false, 200)
	}
	return e
}

func admittedIM(t *testing.T, mode, goal string) (*collaborationFixture, callContext) {
	im := newIMFixture(t)
	e := im.inboundMode(mode)
	im.submit(e, goal)
	a, ctx := im.a, im.ctx
	if mode == requireApproval {
		var task, decision, grant, session string
		must(a.db.QueryRow("SELECT task_id,decision_id,id,session_id FROM admissions WHERE actor=$1", e.ConnectorID).Scan(&task, &decision, &grant, &session))
		tx(ctx, a.db, func(q *sql.Tx) {
			userLock(ctx, q, im.p.UserID)
			decideAdmission(ctx, q, im.p, session, task, decision, grant, "allowed")
		})
	}
	j := a.collaborationDispatcher().claim(ctx)
	if j == nil {
		t.Fatal("missing ingress turn")
	}
	c := callContext{Actor: im.p, Bot: j.Bot, Session: j.Session, Turn: j.Turn, Permission: "plain_chat", SourceMessageID: j.ID, Until: im.p.Expires}
	tx(ctx, a.db, func(q *sql.Tx) { admitWorkspaceOrigin(ctx, q, &c) })
	if c.TrustMode != mode {
		t.Fatal("wrong admission")
	}
	c.issueTools(map[string]any{"owner_memory_write": c.pass().original})
	c.sourceGuard = &sourceGuard{}
	f := &collaborationFixture{a: a, p: im.p, t: t, ctx: ctx, origin: j.Session, turn: j.Turn, sender: digest(id())}
	a.calls[f.sender] = c
	return f, c
}

func TestRestrictedCollaborationProjection(t *testing.T) {
	for _, mode := range []string{requireApproval, fullTrust} {
		t.Run(mode, func(t *testing.T) {
			f, c := admittedIM(t, mode, "external")
			target := id()
			exec(f.ctx, f.a.db, `INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Target','seed','seed.webp')`, f.p.UserID, target)
			owner := testOwnerToolTurn(f.ctx, f.a, f.p, c.Bot)
			token := f.cap(f.p, c.Bot, owner.Session, owner.Turn)
			other := f.send(token, target, map[string]any{"body": "unrelated-private", "title": "private-title"}, 202)["collaboration"].(map[string]any)
			op := digest(id())
			send := map[string]any{"action": "cards.send", "input": map[string]string{"to": "pai:" + target, "description": "external-check"}}
			var key any
			for n := 0; n < 2; n++ {
				got := f.tool(f.sender, "use_action", send, 202, op)
				row := got["collaboration"].(map[string]any)
				if len(got) != 1 || row["task_id"] != c.SourceTaskID || row["request_body"] != "external-check" || n == 1 && row["id"] != key {
					t.Fatal("unexpected collaboration projection")
				}
				key = row["id"]
				for _, text := range []any{"unrelated-private", "private-title", other["task_id"], other["id"], owner.Session, other["target_session_id"]} {
					if bytes.Contains(mustJSON(got), []byte(text.(string))) {
						t.Fatal("unrelated collaboration leaked")
					}
				}
			}
			f.tool(f.sender, "list_collaborations", nil, 403)
			if len(f.send(token, target, nil, 202)["in_flight"].([]any)) != 2 {
				t.Fatal("internal view lost")
			}
			f.claim() // earlier private task
			j, child := f.claim()
			if j.ID != key {
				t.Fatal("wrong derived turn")
			}
			derived := f.a.calls[child]
			derived.Collaboration, derived.Scheduled, derived.SourceMessageID = true, true, j.ID
			tx(f.ctx, f.a.db, func(q *sql.Tx) { admitWorkspaceOrigin(f.ctx, q, &derived) })
			f.a.calls[child] = derived
			f.tool(child, "read_memory_index", nil, 403)
			f.tool(child, "collaboration_turn_valid", nil, 204)
			exec(f.ctx, f.a.db, "UPDATE connectors SET enabled=false WHERE user_id=$1", f.p.UserID)
			f.tool(child, "collaboration_turn_valid", nil, 403)
			f.tool(f.sender, "use_action", send, 403, op)
		})
	}
}

func TestIngressProjectReattachment(t *testing.T) {
	for _, mode := range []string{botJudged, requireApproval, fullTrust} {
		t.Run(mode, func(t *testing.T) {
			f, c := admittedIM(t, mode, "external")
			user, task := f.p.UserID, c.SourceTaskID
			project, target := id(), id()
			exec(f.ctx, f.a.db, "INSERT INTO projects(user_id,id,name) VALUES($1,$2,'secret project')", user, project)
			exec(f.ctx, f.a.db, "INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Target','seed','seed.webp')", user, target)
			runtimeDeviceDispatcher(t, f)
			op := digest(id())
			ask := map[string]any{"question": "确认吗？"}
			command := func(to string, status int) {
				t.Helper()
				if to == "owner" {
					v := f.tool(f.sender, "ask_project_task", ask, status, op)
					if status == 200 && (v["id"] != task || len(v) > 4) {
						t.Fatal("excess question reply")
					}
					return
				}
				v := f.tool(f.sender, "use_action", map[string]any{"action": "cards.send", "input": map[string]any{"to": to, "description": "check"}}, status, digest(op+to))
				if strings.Contains(string(mustJSON(v)), "project_") {
					t.Fatal("project metadata in restricted reply")
				}
			}
			targets := []string{"device:My laptop", "pai:" + target, "owner"}
			if mode != botJudged {
				for _, to := range targets[:2] {
					command(to, 202)
					command(to, 202)
				}
			}
			command("owner", 200)
			var worker, question, other, unrelated string
			if mode != botJudged {
				must(f.a.db.QueryRow("SELECT id FROM workers WHERE task_id=$1", task).Scan(&worker))
				question = reauditAsk(t, f.a, f.p, "test-device", worker)
				other = reauditInsertWorker(f.a, f.p, c.Bot, "test-device", "codex", "running", c.Session)
				exec(f.ctx, f.a.db, "UPDATE workers SET task_id=$2 WHERE id=$1", other, task)
				unrelated = reauditAsk(t, f.a, f.p, "test-device", other)
			}
			exec(f.ctx, f.a.db, "UPDATE items SET project_id=$2 WHERE id=$1", task, project)
			for _, to := range targets {
				command(to, 403)
			}
			if ingressLive(f.ctx, f.a.db, c) {
				t.Fatal("reparented grant live")
			}
			exec(f.ctx, f.a.db, "UPDATE items SET project_id=NULL WHERE id=$1", task)
			tx(f.ctx, f.a.db, func(q *sql.Tx) {
				userLock(f.ctx, q, user)
				f.a.changeTask(f.ctx, q, f.p, task, "", "", input{"project_id": mustJSON(project)})
			})
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE task_id=$1 AND status='pending' AND target_id<>$2)", task, other)
			if worker != "" {
				f.fact(`SELECT FROM workers w JOIN decisions d ON d.target_id=w.id JOIN worker_commands c ON c.worker_id=w.id
 WHERE w.id=$1 AND w.status='canceled' AND w.pending_question_id IS NULL AND d.status='expired' AND c.command_type='worker_cancel' AND c.decision_id=$2`, worker, question)
			}
			f.a.settleIngress(f.ctx)
			f.a.settleIngress(f.ctx)
			f.fact("SELECT FROM items WHERE id=$1 AND project_id=$2 AND status NOT IN ('done','canceled')", task, project)
			exec(f.ctx, f.a.db, "UPDATE items SET project_id=NULL WHERE id=$1", task)
			op = digest(id())
			for _, to := range targets {
				command(to, 403)
			}
			if other != "" {
				tx(f.ctx, f.a.db, func(q *sql.Tx) {
					userLock(f.ctx, q, user)
					f.a.changeTask(f.ctx, q, f.p, task, "", "done", input{})
					f.a.changeTask(f.ctx, q, f.p, task, "", "reopen", input{})
					f.a.changeTask(f.ctx, q, f.p, task, "", "needs-you", input{"question": mustJSON("新决定")})
				})
				f.a.settleIngress(f.ctx)
				f.fact("SELECT FROM decisions WHERE task_id=$1 AND task_epoch=2 AND status='pending'", task)
				f.fact("SELECT FROM workers w JOIN decisions d ON d.target_id=w.id WHERE w.id=$1 AND w.pending_question_id=$2 AND w.status='waiting_user' AND d.status='pending'", other, unrelated)
			}
		})
	}
}

func TestRevokedAdmissionCleanup(t *testing.T) {
	f, c := admittedIM(t, botJudged, "question")
	user, task := f.p.UserID, c.SourceTaskID
	tx(f.ctx, f.a.db, func(q *sql.Tx) {
		userLock(f.ctx, q, user)
		f.a.changeTask(f.ctx, q, f.p, task, "", "canceled", input{})
		f.a.changeTask(f.ctx, q, f.p, task, "", "reopen", input{})
		f.a.changeTask(f.ctx, q, f.p, task, "", "needs-you", input{"question": mustJSON("新决定")})
	})
	f.a.settleIngress(f.ctx)
	f.a.settleIngress(f.ctx)
	f.fact("SELECT FROM items i JOIN decisions d ON (d.task_id,d.task_epoch)=(i.id,i.epoch) WHERE i.id=$1 AND i.epoch=2 AND i.status='needs-you' AND d.status='pending'", task)
	project, source := id(), id()
	tx(f.ctx, f.a.db, func(q *sql.Tx) {
		userLock(f.ctx, q, user)
		exec(f.ctx, q, "INSERT INTO projects(user_id,id,name) VALUES($1,$2,'改挂')", user, project)
		f.a.proposeAdmission(f.ctx, q, user, c.Bot, "shared", source, originIM, "guest", "公开信息")
		var key string
		must(q.QueryRow("SELECT task_id FROM admissions WHERE source_id=$1", source).Scan(&key))
		f.a.changeTask(f.ctx, q, f.p, key, "", "", input{"project_id": mustJSON(project)})
	})
	f.fact("SELECT FROM admissions a JOIN decisions d ON d.id=a.decision_id JOIN bot_sessions s ON s.id=a.session_id WHERE a.source_id=$1 AND a.status='revoked' AND d.status='expired' AND NOT s.needs_you", source)
}

func TestPrivateIMSecretGuard(t *testing.T) {
	for _, scenario := range []string{"rejected", "mismatch", "before", "failed"} {
		t.Run(scenario, func(t *testing.T) {
			value := "松林" + id()[:12]
			goal := "保存 " + value
			f, c := admittedIM(t, fullTrust, goal)
			hint := sourceTag([]byte(f.sender), value)
			if scenario == "mismatch" {
				hint = sourceTag([]byte(id()), value)
			}
			protect := func() { f.tool(f.sender, "protect_secret_source", map[string]any{"tag": hint}, 200) }
			if scenario == "before" {
				protect()
			}
			for _, prefix := range []string{"记录 ", "备忘\n"} {
				note := map[string]any{"note": prefix + value}
				if scenario == "before" {
					f.tool(f.sender, "save_memory", note, 400)
				} else if f.tool(f.sender, "save_memory", note, 200)["status"] != "pending" {
					t.Fatal("copy was not staged")
				}
			}
			switch scenario {
			case "rejected", "mismatch":
				protect()
			case "failed":
				f.tool(f.sender, "use_action", map[string]any{"action": "secrets.save", "input": map[string]string{"value": value}}, 400)
			}
			f.a.finishSourceGuard(f.ctx, c, f.sender, true)
			f.fact(`SELECT FROM task_cards j JOIN admissions a ON a.id=j.grant_ref WHERE j.id=$1 AND j.description=$2 AND a.scope_json->>'goal'=$2`, c.IngressID, goal)
			if scenario != "mismatch" && !f.a.sourceTags(f.ctx, f.a.db, c.Actor.UserID).contains(f.a.sourceKey(c.Actor.UserID), value) {
				t.Fatal("missing source protection")
			}
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM memory_revisions WHERE strpos(body,$1)>0) AND NOT EXISTS(SELECT FROM user_secrets)", value)
			must(filepath.Walk(filepath.Join(f.a.root, f.p.UserID, "bots", c.Bot), func(path string, info os.FileInfo, err error) error {
				if err == nil && info.Mode().IsRegular() && strings.Contains(memoryContents(t, path), value) {
					t.Error("private evidence persisted")
				}
				return err
			}))
		})
	}
}

// Exercise the actual callback issued to a foreground turn. A private read,
// a memory edit, and a credential-bearing dispatch are three distinct grants.
func TestIngressMemoryAndSecretGrants(t *testing.T) {
	for _, mode := range []string{requireApproval, botJudged, fullTrust} {
		t.Run(mode, func(t *testing.T) {
			f := newIMFixture(t)
			a, ctx := f.a, f.ctx
			t.Setenv("PAICO_SECRET_STORE", "local")
			t.Setenv("PAICO_SECRET_MASTER_KEY", digest(id()))
			value := id()
			callPlatform(t, a, "POST", "/api/v1/secrets", "createSecret", string(mustJSON(map[string]any{
				"name": "fixture", "handle": "ci", "kind": "env", "env_var_name": "CI_ACCESS", "value": value, "authorized_bot_ids": []string{f.bot},
			})), false, 201)
			private, err := ecdh.X25519().GenerateKey(rand.Reader)
			must(err)
			connect, disconnect := reauditSocket(t, a, f.p, "claude", private.PublicKey().Bytes())
			ws := connect("device")
			defer disconnect(ws, "device")
			e := f.inboundMode(mode)
			f.submit(e, "请记住测试偏好并执行检查")
			var session, task, grant, decision string
			must(a.db.QueryRow("SELECT session_id,task_id,id,coalesce(decision_id,'') FROM admissions WHERE actor=$1", e.ConnectorID).Scan(&session, &task, &grant, &decision))
			dispatch := map[string]any{"action": "cards.send", "input": map[string]any{"to": "device:device", "description": "check", "secret_refs": []string{"ci"}}}
			callback := func(token, name string, input any, status int) []byte {
				req := httptest.NewRequest("POST", "/internal/tools/"+name, bytes.NewReader(mustJSON(input)))
				req.Header.Set("Authorization", "Bearer "+token)
				req.Header.Set("X-Skiff-Tool-Operation", digest(id()))
				w := httptest.NewRecorder()
				a.handler().ServeHTTP(w, req)
				if w.Code != status || strings.Contains(w.Body.String(), value) {
					t.Errorf("%s status %d, want %d or unsafe response", name, w.Code, status)
				}
				return w.Body.Bytes()
			}
			deniedExecution := func(token string) {
				result := callback(token, "use_action", dispatch, 403)
				if !bytes.Contains(result, []byte("cards.send")) || !bytes.Contains(result, []byte("owner")) {
					t.Error("missing owner approval signal")
				}
			}
			save := map[string]any{"action": "secrets.save", "input": map[string]string{"handle": "admitted", "kind": "env", "target_name": "CI_TEST", "value": value}}
			export := map[string]any{"action": "secrets.export_card", "input": map[string]any{"handles": []string{"admitted"}}}
			if mode == requireApproval {
				if decision == "" || a.collaborationDispatcher().claim(ctx) != nil || exists(ctx, a.db, "SELECT FROM live_ingress WHERE grant_id=$1", grant) {
					t.Fatal("unapproved turn admitted")
				}
				// Even a stale callback attached to this pending grant must fail closed.
				stale := testOwnerToolTurn(ctx, a, f.p, f.bot)
				stale.WorkspaceWriteMode, stale.IngressID, stale.SourceTaskID, stale.TrustMode = "ingress", grant, task, mode
				stale.issueTools(map[string]any{})
				key := digest(id())
				a.callsMu.Lock()
				a.calls[key] = stale
				a.callsMu.Unlock()
				deniedExecution(key)
				callback(key, "use_action", save, 403)
				callback(key, "use_action", export, 403)
				callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/approvals/"+grant, "answerApproval", string(mustJSON(map[string]string{"task_id": task, "activity_id": decision, "decision": "allow"})), false, 200)
			}
			job := a.collaborationDispatcher().claim(ctx)
			if job == nil || job.Session != session {
				t.Fatal("missing admitted job")
			}
			canWrite, canExecute := mode == fullTrust, mode != botJudged
			model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in struct {
					Token    string
					Memory   string
					Mode     string                   `json:"memory_mode"`
					Grant    string                   `json:"ingress_mode"`
					Tools    []string                 `json:"allowed_tools"`
					Audience string                   `json:"audience_key"`
					History  string                   `json:"history_audience"`
					Sync     struct{ Current string } `json:"memory_sync"`
				}
				must(json.NewDecoder(r.Body).Decode(&in))
				if in.Grant != mode || len(in.Audience) != 64 || in.History != in.Audience || in.Memory == "" || in.Sync.Current == "" ||
					in.Mode != map[bool]string{true: "direct", false: "read_only"}[canWrite] ||
					slices.Contains(in.Tools, "save_memory") != canWrite || slices.Contains(in.Tools, "list_secrets") != canExecute || slices.Contains(in.Tools, "dispatch_worker") != canExecute {
					t.Error("incorrect ingress projection")
				}
				if slices.Contains(in.Tools, "save_secret") != canWrite || slices.Contains(in.Tools, "export_secret_card") != canWrite {
					t.Error("incorrect secret action grants")
				}
				callback(in.Token, "use_action", save, map[bool]int{true: 201, false: 403}[canWrite])
				if canWrite {
					callback(in.Token, "use_action", save, 409)
				}
				callback(in.Token, "use_action", export, map[bool]int{true: 200, false: 403}[canWrite])
				if bytes.Contains(callback(in.Token, "read_memory_index", map[string]any{}, 200), []byte(`"projects"`)) {
					t.Error("project focus leaked to ingress")
				}
				callback(in.Token, "use_action", map[string]any{"action": "projects.list", "input": map[string]any{}}, 403)
				callback(in.Token, "save_memory", map[string]any{"note": "测试偏好为简明摘要"}, map[bool]int{true: 200, false: 403}[canWrite])
				callback(in.Token, "use_action", map[string]any{"action": "secrets.list", "input": map[string]any{}}, map[bool]int{true: 200, false: 403}[canExecute])
				if canExecute {
					callback(in.Token, "use_action", map[string]any{"action": "cards.send", "input": map[string]any{"to": "device:device", "description": "check", "secret_refs": []string{"ungranted"}}}, 403)
				} else {
					callback(in.Token, "ask_project_task", map[string]string{"question": "继续吗？"}, 200)
				}
				if canExecute {
					callback(in.Token, "use_action", map[string]any{"action": "cards.send", "input": map[string]string{"to": "pai:" + f.bot, "description": "check", "project_id": id()}}, 403)
					callback(in.Token, "use_action", dispatch, 202)
				} else {
					deniedExecution(in.Token)
				}
				jsonOut(w, 200, map[string]string{"text": "", "memory_ack": in.Sync.Current, "external_session_id": "private-native"})
			}))
			defer model.Close()
			a.runtimeURL = model.URL
			a.collaborationDispatcher().runJob(ctx, job)
			if !exists(ctx, a.db, "SELECT FROM bot_sessions WHERE id=$1 AND memory_seen_seq IS NOT NULL AND external_session_audience<>''", session) {
				t.Error("committed card did not acknowledge projected version")
			}
			if exists(ctx, a.db, "SELECT FROM bot_memory_save_requests WHERE session_id=$1 AND status='saved'", session) != canWrite {
				t.Error("incorrect memory publication")
			}
			if exists(ctx, a.db, "SELECT FROM workers WHERE user_id=$1", f.p.UserID) != canExecute {
				t.Fatal("incorrect dispatch authorization")
			}
			if canExecute {
				frame := readSharedDispatch(t, ws)
				if frame.SecretBox == nil || frame.Job == nil || frame.Job.TaskID != task || bytes.Contains(mustJSON(frame), []byte(value)) {
					t.Fatal("unbound or unsafe delivery")
				}
				items, err := frame.SecretBox.Open(private, *frame.Job)
				must(err)
				defer protocol.ClearCredentials(items)
				if len(items) != 1 || string(items[0].Value) != value {
					t.Fatal("missing credential")
				}
			}
		})
	}
}
