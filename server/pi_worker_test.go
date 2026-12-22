package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/secrets"
	"github.com/gorilla/websocket"
)

func TestPiWorkerPersonalDispatch(t *testing.T) {
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("b", 64))
	secret := strings.Repeat("c", 32)
	t.Setenv("CLOUD_NODE_SECRET", secret)
	ctx := t.Context()
	a := platformTestApp(t)
	a.gatewayIP = "127.0.0.1"
	a.loadCloudPolicy(ctx)
	user, other := a.initUser(ctx, "platform-owner"), a.initUser(ctx, "other")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", user).Scan(&bot))
	const codex, claude = "oauth_openai-codex", "oauth_anthropic"
	key := "key_" + id()
	for _, owner := range []string{providerPool, other} {
		for _, account := range []string{codex, claude, key} {
			rec := accountRecord{CloudModel: secrets.CloudModel{Owner: owner, ID: account, Provider: loginFor(account).provider, Binding: id()}, Enabled: true}
			val := mustJSON(map[string]any{"type": "oauth", "access": "fixture-" + owner + account, "refresh": "never-transfer", "expires": time.Now().Add(time.Hour).UnixMilli()})
			if account == key {
				rec.Provider, rec.Model, rec.URL = "openai-completions", "same", "https://fixture.invalid/v1"
				val = []byte("fixture-" + owner + key)
			}
			tx(ctx, a.db, func(tx *sql.Tx) { rec.save(ctx, tx, val) })
		}
	}
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/user-cli/models":
			jsonOut(w, 200, map[string]any{"models": []modelOption{{ID: "same", Thinking: []string{"medium", "high"}}}})
		case "/internal/user-cli/worker":
			var in map[string]string
			must(json.NewDecoder(r.Body).Decode(&in))
			lease, ok := a.modelLeases.Load(in["lease"])
			if !ok || lease.(*modelLease).Account != in["account_id"] || lease.(*modelLease).User != providerPool || in["model"] != "same" {
				t.Error("wrong preflight lease")
				w.WriteHeader(409)
				return
			}
			jsonOut(w, 200, map[string]string{"thinking": "high"})
		default:
			jsonOut(w, 200, cliCatalog{})
		}
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	save := func(account, level string, status int) {
		t.Helper()
		d := chatChoice{account, "same", level}
		callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", string(mustJSON(map[string]any{"exec": d})), false, status)
		if status == 204 {
			var got struct{ Exec, Chat *chatChoice }
			must(json.Unmarshal(callPlatform(t, a, "GET", directoryRoot, "listUserCloudAgents", "", false, 200).Body.Bytes(), &got))
			if got.Chat != nil || got.Exec == nil || *got.Exec != d {
				t.Fatal("selection did not round trip independently")
			}
		}
	}
	save(codex, "max", 400)
	save(codex, "high", 204)
	srv := httptest.NewServer(a.handler())
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/node", http.Header{"Authorization": []string{"Bearer " + tenantNodeToken(secret, user)}})
	must(err)
	defer func() {
		ws.Close()
		reauditWait(t, a, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='cloud' AND NOT online", user)
	}()
	must(ws.WriteJSON(protocol.Message{Type: "register", NodeID: "cloud", UserID: user, Name: "cloud", PiWorkerSupported: true, Capabilities: &protocol.DeviceCapabilities{DeviceType: "server", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
	if readAgentProbeFrame(t, ws).Type != "registered" {
		t.Fatal("missing register")
	}
	work := func(code int) *protocol.Job {
		t.Helper()
		callPlatform(t, a, "POST", "/api/v1/bots/"+bot+"/workers", "dispatchWorker", `{"task":"fixture","node_id":"cloud"}`, false, code)
		if code != 202 {
			return nil
		}
		j := readSharedDispatch(t, ws).Job
		if j.Engine != "pi" || !strings.HasPrefix(j.AuthKind, "pi:") || j.Model != "same" || strings.Contains(string(mustJSON(j)), "fixture-") {
			t.Fatal("wrong or sensitive dispatch")
		}
		return j
	}
	capability := func(supported bool) {
		a.nodesMu.Lock()
		defer a.nodesMu.Unlock()
		a.nodes[nodeKey(user, "cloud")].piWorkerSupported = supported
	}
	capability(false)
	work(409)
	capability(true)
	admit := func(owner string, j *protocol.Job, account string, status int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/internal/cloud-node/workers/"+j.ID+"/admit", strings.NewReader(string(mustJSON(map[string]string{"auth_kind": j.AuthKind, "model": j.Model, "thinking": j.Thinking}))))
		req.Header.Set("Authorization", "Bearer "+tenantNodeToken(secret, owner))
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != status || strings.Contains(w.Body.String(), "never-transfer") || strings.Contains(w.Body.String(), "fixture-"+other) || (status == 200) != strings.Contains(w.Body.String(), "fixture-"+providerPool+account) {
			t.Fatalf("wrong material or status: %d, want %d", w.Code, status)
		}
	}
	j := work(202)
	admit(user, j, codex, 200)
	rotate := func(account string, expires time.Time) {
		tx(ctx, a.db, func(t *sql.Tx) {
			r, _ := loadAccount(ctx, t, providerPool, account, true)
			r.save(ctx, t, mustJSON(map[string]any{"type": "oauth", "access": "fixture-" + providerPool + account, "refresh": "never-transfer", "expires": expires.UnixMilli()}))
		})
	}
	rotate(codex, time.Now().Add(-time.Minute))
	work(409)
	admit(user, j, codex, 409)
	rotate(codex, time.Now().Add(time.Hour))
	admit(user, j, codex, 200)
	admit(other, j, codex, 409)
	forged := *j
	forged.Model = "forged"
	admit(user, &forged, codex, 409)
	forged = *j
	forged.Thinking = "medium"
	admit(user, &forged, codex, 409)
	capability(false)
	admit(user, j, codex, 409)
	capability(true)
	save(claude, "high", 204)
	admit(user, j, codex, 409)
	second := work(202)
	admit(user, second, claude, 200)
	// A real suspended decision must keep its original binding, including when model names match.
	session := id()
	exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id,status) VALUES($1,$2,$3,'idle')", session, user, bot)
	exec(ctx, a.db, "UPDATE workers SET session_id=$2 WHERE id=$1", second.ID, session)
	var generation, activity, qid string
	must(a.db.QueryRow("SELECT connection_id FROM agent_nodes WHERE user_id=$1 AND id='cloud'", user).Scan(&generation))
	question := protocol.WorkerQuestionPayload{Kind: "decision", Title: "选择", Summary: "继续？", Options: []protocol.WorkerOption{{ID: "retry", Label: "继续", Style: "primary"}, {ID: "cancel", Label: "取消", Style: "danger"}}}
	if !a.workerQuestion(ctx, user, "cloud", generation, second.ID, &question) {
		t.Fatal("not suspended")
	}
	must(a.db.QueryRow("SELECT id,payload_json#>>'{card,worker_decision,question_id}' FROM decisions WHERE session_id=$1", session).Scan(&activity, &qid))
	resume := func(code int) {
		t.Helper()
		callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/worker-decision", "answerWorkerDecision", string(mustJSON(map[string]string{"worker_id": second.ID, "question_id": qid, "activity_id": activity, "task_id": second.TaskID, "option_id": "retry"})), false, code)
	}
	save(codex, "high", 204)
	resume(409)
	save(claude, "high", 204)
	rotate(claude, time.Now().Add(-time.Minute))
	resume(409)
	rotate(claude, time.Now().Add(time.Hour))
	resume(200)
	if m := readAgentProbeFrame(t, ws); m.Type != protocol.WorkerResume || m.Job.AuthKind != second.AuthKind {
		t.Fatal("resume changed binding")
	}
	exec(ctx, a.db, "UPDATE cloud_model_accounts SET binding=$3 WHERE user_id=$1 AND id=$2", providerPool, claude, id())
	admit(user, second, claude, 409)
	work(409)
	save(key, "high", 400)
	save(key, "", 204)
	third := work(202)
	admit(user, third, key, 200)
	callPlatform(t, a, "PATCH", providerRoot+"/"+key, "updateCloudAccount", `{"enabled":false}`, true, 204)
	if readCLI(ctx, a.db, user).Exec != nil {
		t.Fatal("disable left selection")
	}
	admit(user, third, key, 409)
	if !exists(ctx, a.db, "SELECT FROM workers WHERE id=$1 AND status='canceled'", third.ID) || !exists(ctx, a.db, "SELECT FROM workers WHERE id=$1 AND status='queued'", j.ID) {
		t.Fatal("disable did not cancel exactly the affected account")
	}
	save(codex, "high", 204)
	rec, _ := loadAccount(ctx, a.db, providerPool, codex, false)
	callPlatform(t, a, "DELETE", providerRoot+"/"+codex, "deleteUserCloudAgent", "", true, 409)
	callPlatform(t, a, "DELETE", providerRoot+"/"+codex+"?confirm="+rec.revision(), "deleteUserCloudAgent", "", true, 204)
	if readCLI(ctx, a.db, user).Exec != nil {
		t.Fatal("delete left selection")
	}
	admit(user, j, codex, 409)
	if !exists(ctx, a.db, "SELECT FROM worker_commands WHERE worker_id=$1 AND command_type='worker_cancel'", j.ID) {
		t.Fatal("missing cancellation on deletion")
	}
}
