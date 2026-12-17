package main

import (
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/connector"
)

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
				callback(in.Token, "read_memory_index", map[string]any{}, 200)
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
