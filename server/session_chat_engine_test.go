package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestInputLimitModelFailure(t *testing.T) {
	failure := runtimeFailure(422, []byte(`{"code":"cli_input_too_large"}`))
	if failure.cliCode() != "CLI_INPUT_TOO_LARGE" || failure.reason() != "单次输入过长，请分段发送" || failure.retryable() {
		t.Fatal(failure)
	}
}

func TestActionBridgeNativeFailureDoesNotReplay(t *testing.T) {
	for _, code := range []modelFailure{cliActionDenied, cliIncomplete} {
		failure := runtimeFailure(422, mustJSON(map[string]any{"code": code, "error": "private fixture"}))
		if failure != code || failure.retryable() || failure.cliCode() == "" || !strings.Contains(chatFailureReason(failure, ""), "已提交的任务") {
			t.Fatal("native failure lost or retryable", code)
		}
	}
}

func TestAgyAuthModelFailure(t *testing.T) {
	const payload = `{"code":"cli_auth_required","error":"https://example.invalid/private"}`
	for _, stream := range []bool{false, true} {
		status, body := 422, []byte(payload)
		if stream {
			var err error
			status, body, err = readRuntimeChatStream(strings.NewReader(`{"type":"error","status":422,"body":`+payload+`}`), nil)
			if err != nil {
				t.Fatal(err)
			}
		}
		failure := runtimeFailure(status, body)
		wrapped := fmt.Errorf("turn: %w", failure)
		if failure != cliAuthRequired || failureClass(wrapped).retryable() || chatFailureReason(wrapped, "") != "云端模型不可用，请选择其他模型或联系管理员" {
			t.Fatal("unexpected Agy failure classification")
		}
	}
	if runtimeFailure(422, []byte(`{"error":"cli_auth_required"}`)) != modelRejected || !runtimeFailure(503, nil).retryable() {
		t.Fatal("non-auth failures misclassified")
	}
}

// Mock the provider directory independently of runtime handoff assertions.
func switchProviderFixture(t *testing.T, a *app) func(string, string, string) {
	t.Helper()
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("b", 64))
	ctx := t.Context()
	for _, name := range []string{"anthropic", "openai-codex"} {
		exec(ctx, a.db, `INSERT INTO cloud_model_accounts(user_id,id,provider,binding,ciphertext,nonce,wrapped_dek)
			VALUES($1,'oauth_'||$2,$2,$3,'','','')`, providerPool, name, id())
	}
	patch := func(key, model, thinking string) {
		exec(ctx, a.db, `UPDATE users SET cloud_preferences=jsonb_set(cloud_preferences,'{chat_selection}',$2::jsonb) WHERE id=$1`, providerPool, string(mustJSON(chatChoice{key, model, thinking})))
		a.workspaceCLI.invalidate(providerPool)
	}
	patch("oauth_anthropic", "fixture/two", "off")
	return patch
}

func TestSessionChatEngineLifecycle(t *testing.T) {
	a := platformTestApp(t)
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("a", 64))
	ctx := context.Background()
	patch := switchProviderFixture(t, a)
	a.initRecommendedSkills(ctx)
	user := a.initUser(ctx, "platform-owner")
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	h := a.handler()
	call := func(method, path, op, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return callPlatform(t, a, method, "/api/v1"+path, op, body, false, status)
	}
	admin := func(enabled bool) {
		t.Helper()
		callPlatform(t, a, "PATCH", "/api/v1/admin/cloud-agents/agy", "", fmt.Sprintf(`{"enabled":%t}`, enabled), true, 200)
	}
	createSession := func() string {
		t.Helper()
		row := platformObject(t, call("POST", "/bots/"+bot+"/sessions", "createChatSession", "{}", 201))
		if value, ok := row["chat_engine"]; !ok || value == nil {
			t.Fatalf("new session must snapshot the platform engine: %v", row)
		}
		if _, ok := row["external_session_id"]; ok {
			t.Fatal("internal runtime ref exposed")
		}
		return row["id"].(string)
	}
	chat := func(session, message string, status int) map[string]any {
		t.Helper()
		body := string(mustJSON(map[string]string{"session_id": session, "message": message}))
		row := platformObject(t, call("POST", "/bots/"+bot+"/chat", "plainChat", body, status))
		if _, ok := row["external_session_id"]; ok {
			t.Fatal("runtime ref leaked in reply")
		}
		return row
	}
	assertState := func(session, engine, ref, status string) {
		t.Helper()
		if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND COALESCE(chat_engine,'')=$2 AND external_session_id=$3 AND status=$4", session, engine, ref, status) {
			t.Fatalf("session %s expected %s/%s/%s", session, engine, ref, status)
		}
	}
	countMessages := func(session string) int {
		var count int
		must(a.db.QueryRow("SELECT count(*) FROM session_messages WHERE session_id=$1", session).Scan(&count))
		return count
	}
	expect := func(got map[string]any, expected map[string]any) {
		t.Helper()
		for key, value := range expected {
			if got[key] != value {
				t.Fatalf("payload %s: got %v want %v (payload %v)", key, got[key], value, got)
			}
		}
	}
	type received struct {
		path string
		body map[string]any
	}
	calls := make(chan received, 32)
	readCall := func(path string, expected map[string]any) map[string]any {
		t.Helper()
		select {
		case c := <-calls:
			if c.path != path {
				t.Fatalf("runtime path got %s want %s", c.path, path)
			}
			expect(c.body, expected)
			return c.body
		case <-time.After(5 * time.Second):
			t.Fatalf("runtime %s not called", path)
			return nil
		}
	}
	// A real desktop WebSocket verifies dispatch still uses the selected
	// node's own configuration, not the originating conversation engine.
	socketServer := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})))
	defer socketServer.Close()
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(socketServer.URL, "http", "ws", 1), nil)
	must(err)
	defer ws.Close()
	must(ws.WriteJSON(protocol.Message{Type: "register", NodeVersion: currentTestNode, UserID: user, NodeID: "desktop", Name: "Desktop", Engines: []string{"claude"},
		Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage(`[]`)}}))
	must(ws.SetReadDeadline(time.Now().Add(5 * time.Second)))
	var registration protocol.Message
	must(ws.ReadJSON(&registration))
	if registration.Type != "registered" {
		t.Fatalf("node registration: %+v", registration)
	}
	call("POST", "/nodes/desktop/agents", "createNodeAgent", `{"engine":"claude"}`, 201)
	call("PATCH", "/nodes/desktop", "updateNode", `{"default_worker_engine":"claude"}`, 200)
	var desktopAgent string
	must(a.db.QueryRow("SELECT id FROM node_agents WHERE user_id=$1 AND node_id='desktop' AND engine='claude'", user).Scan(&desktopAgent))
	call("PATCH", "/nodes/desktop/agents/"+desktopAgent, "updateNodeAgent", `{"model":"fixture/one","thinking":"off"}`, 200)

	var failTurn atomic.Bool
	var agyReady atomic.Bool
	agyReady.Store(true)
	var dispatchID atomic.Value

	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+a.runtimeSecret {
			t.Error("runtime authorization changed")
			w.WriteHeader(401)
			return
		}
		if r.URL.Path == "/internal/user-cli/probe" {
			jsonOut(w, 200, cliCatalog{Binding: "verified", Google: &cliEngine{protocol.AgentProbeStatus{Engine: "agy", Found: true, Available: agyReady.Load()}, true}})
			return
		}
		if r.URL.Path == "/cloud-agents/probe" {
			jsonOut(w, 200, map[string]any{"scanned_at": time.Now().UTC(), "probes": []any{
				testCLIProbe(),
				map[string]any{"engine": "agy", "found": true, "available": agyReady.Load(), "runnable": true,
					"default_model": "alpha", "default_thinking": "high",
					"models": []any{
						map[string]any{"id": "alpha", "name": "Alpha", "is_default": true, "supported_thinking_levels": []string{"high"}, "default_thinking": "high"},
						map[string]any{"id": "beta", "name": "Beta", "supported_thinking_levels": []string{"low"}, "default_thinking": "low"},
					}},
			}})
			return
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(400)
			return
		}
		calls <- received{r.URL.Path, body}
		if r.URL.Path == "/chat/abort" {
			jsonOut(w, 200, map[string]bool{"ok": true})
			return
		}
		tool := func(name, input string) *httptest.ResponseRecorder {
			req := httptest.NewRequest("POST", "/internal/tools/"+name, strings.NewReader(input))
			req.Header.Set("Authorization", "Bearer "+body["token"].(string))
			response := httptest.NewRecorder()
			h.ServeHTTP(response, req)
			return response
		}
		switch body["message"] {
		case "agy login fixture":
			jsonOut(w, 422, map[string]string{"code": "cli_auth_required", "error": "private fixture diagnostic"})
			return
		case "approval timeout fixture":
			jsonOut(w, 409, map[string]string{"code": "APPROVAL_EXPIRED", "error": "fixture"})
			return
		case "retry fixture":
			if failTurn.Load() {
				jsonOut(w, 503, map[string]string{"error": "fixture"})
				return
			}
		case "dispatch fixture":
			lookup := tool("lookup_nodes", "{}")
			if lookup.Code != 200 || !strings.Contains(lookup.Body.String(), "claude") {
				t.Errorf("unexpected node lookup: %d %s", lookup.Code, lookup.Body)
				w.WriteHeader(500)
				return
			}
			response := tool("dispatch_worker", `{"node_id":"desktop","task":"整理项目摘要"}`)
			if response.Code != 202 {
				t.Errorf("dispatch callback: %d %s", response.Code, response.Body)
				w.WriteHeader(500)
				return
			}
			var job protocol.Job
			must(json.Unmarshal(response.Body.Bytes(), &job))
			dispatchID.Store(job.ID)

			if job.NodeID != "desktop" || job.Engine != "claude" || job.Model != "fixture/one" || job.Thinking != "off" {
				t.Errorf("desktop dispatch inherited cloud chat: %+v", job)
			}
			var command protocol.Message
			must(ws.SetReadDeadline(time.Now().Add(5 * time.Second)))
			must(ws.ReadJSON(&command))
			if command.Type != "dispatch" || command.Job == nil || command.Job.ID != job.ID || command.Job.Engine != "claude" {
				t.Errorf("invalid desktop command: %+v", command)
			}
			// Finish before the dispatching turn commits, to exercise its
			// external-ref handoff rather than starting a second conversation.
			must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: job.ID, Status: "succeeded", Log: "桌面摘要完成"}))
			deadline := time.Now().Add(3 * time.Second)
			for !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND status='succeeded'", job.ID) && time.Now().Before(deadline) {
				time.Sleep(10 * time.Millisecond)
			}
			jsonOut(w, 200, map[string]string{"text": "已派单", "external_session_id": "agy-dispatch-context"})
			return
		}
		if r.URL.Path == "/collaboration-chat" {
			// The receipt can read the owner's current memory, not legacy worker lists.
			if got := tool("read_memory_index", "{}"); got.Code != 200 {
				t.Errorf("report turn lost its scoped memory lookup: %d", got.Code)
			}
			if got := tool("list_workers", "{}"); got.Code != 403 {
				t.Errorf("report turn exposed a retired tool: %d", got.Code)
			}
			jsonOut(w, 200, map[string]string{"text": "Agy 汇报：桌面摘要已完成", "external_session_id": "agy-report-context"})
			return
		}
		if body["engine"] == "agy" {
			jsonOut(w, 200, map[string]string{"text": "Agy 回复", "thinking": "thought", "external_session_id": "agy-context"})
		} else {
			jsonOut(w, 200, map[string]string{"text": "Claude 回复", "external_session_id": "claude-native"})
		}
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	a.refreshCloudAgents(ctx, true, true)
	stopQueue := runCollaborationQueueForTest(ctx, a)
	defer stopQueue()

	// A stale personal choice must not pin new sessions, retries or scheduled turns.
	exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"shared":{"chat_selection":{"account_id":"oauth_openai-codex","model":"old"}}}' WHERE id=$1`, user)
	legacy := createSession()
	chat(legacy, "before switch", 200)
	readCall("/chat", map[string]any{"engine": "pi", "account_id": "oauth_anthropic", "external_session_id": nil})
	assertState(legacy, "oauth_anthropic", "claude-native", "idle")
	unmarked := createSession()
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'user','历史消息')", id(), unmarked)
	admin(true)
	patch(googleID, "alpha", "high")
	empty := createSession()
	probeDefault := createSession()
	chat(probeDefault, "follow probe defaults", 200)
	readCall("/chat", map[string]any{"engine": "agy", "model": "alpha", "thinking": "high"})
	assertState(probeDefault, googleID, "agy-context", "idle")
	patch(googleID, "alpha", "high")
	chat(empty, "first external", 200)
	sessionKey := digest("plain-chat|" + p.Subject + "|" + empty)
	readCall("/chat", map[string]any{"engine": "agy", "model": "alpha", "thinking": "high", "external_session_id": nil, "session_key": sessionKey})
	assertState(empty, googleID, "agy-context", "idle")
	for _, session := range []string{legacy, unmarked} {
		chat(session, "switch silently", 200)
		got := readCall("/chat", map[string]any{"engine": "agy", "model": "alpha", "thinking": "high", "external_session_id": nil})
		if strings.HasPrefix(got["message"].(string), handoffStart) != (session == legacy) {
			t.Fatal("handoff must carry only authenticated history")
		}
		assertState(session, googleID, "agy-context", "idle")
	}
	checkPublic := func(row map[string]any) {
		t.Helper()
		if row["chat_engine"] != googleID {
			t.Fatalf("missing locked engine: %v", row)
		}
		if _, ok := row["external_session_id"]; ok {
			t.Fatal("external session reference exposed")
		}
	}
	checkPublic(platformObject(t, call("PATCH", "/sessions/"+empty+"/state", "updateChatSession", `{"title":"测试会话"}`, 200)))
	checkPublic(platformObject(t, call("POST", "/sessions/"+empty+"/read", "readChatSession", "{}", 200)))
	for _, result := range []struct {
		response *httptest.ResponseRecorder
		field    string
	}{
		{call("GET", "/bots/"+bot+"/sessions", "listChatSessions", "", 200), "items"},
		{call("GET", "/workspace", "workspaceSnapshot", "", 200), "sessions"},
	} {
		found := false
		for _, item := range platformObject(t, result.response)[result.field].([]any) {
			row := item.(map[string]any)
			if row["id"] == empty {
				found = true
				checkPublic(row)
			}
		}
		if !found {
			t.Fatal("session absent from projection")
		}
	}

	patch(googleID, "beta", "low")
	chat(empty, "same engine new model", 200)
	readCall("/chat", map[string]any{"engine": "agy", "model": "beta", "thinking": "low", "external_session_id": "agy-context", "session_key": sessionKey})
	assertState(empty, googleID, "agy-context", "idle")
	failTurn.Store(true)
	expired := chat(empty, "approval timeout fixture", 409)
	readCall("/chat", map[string]any{"engine": "agy"})
	if expired["code"] != "APPROVAL_EXPIRED" || expired["error"] != approvalExpired.reason() || !exists(ctx, a.db, "SELECT FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed' AND error=$2", expired["message_id"], approvalExpired.reason()) {
		t.Fatal("approval timeout lost", expired)
	}
	auth := chat(empty, "agy login fixture", 409)
	readCall("/chat", map[string]any{"engine": "agy", "external_session_id": "agy-context"})
	if auth["code"] != "CLI_AUTH_REQUIRED" || auth["error"] != cliAuthRequired.reason() || !exists(ctx, a.db, "SELECT FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed' AND error=$2", auth["message_id"], cliAuthRequired.reason()) {
		t.Fatal("Agy login failure lost")
	}
	assertState(empty, googleID, "agy-context", "idle")
	failed := chat(empty, "retry fixture", 503)
	readCall("/chat", map[string]any{"engine": "agy", "external_session_id": "agy-context"})
	failTurn.Store(false)
	call("POST", "/sessions/"+empty+"/retry", "retryChatSession", string(mustJSON(map[string]any{"message_id": failed["message_id"]})), 200)
	readCall("/chat", map[string]any{"engine": "agy", "model": "beta", "thinking": "low", "external_session_id": "agy-context"})
	assertState(empty, googleID, "agy-context", "idle")

	chat(empty, "dispatch fixture", 200)
	readCall("/chat", map[string]any{"engine": "agy", "external_session_id": "agy-context", "permission": "plain_chat", "session_key": sessionKey})
	report := readCall("/collaboration-chat", map[string]any{"engine": "agy", "model": "beta", "thinking": "low", "external_session_id": "agy-dispatch-context",
		"permission": "plain_chat", "session_key": sessionKey})
	if !strings.Contains(report["message"].(string), "桌面摘要完成") || report["memory"] == "" {
		t.Fatal("terminal report lost worker summary or member memory")
	}

	deadline := time.Now().Add(5 * time.Second)
	for !exists(ctx, a.db, "SELECT 1 FROM session_messages WHERE role='assistant' AND session_id=$1 AND content='Agy 汇报：桌面摘要已完成'", empty) && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	assertState(empty, googleID, "agy-report-context", "idle")
	if !exists(ctx, a.db, "SELECT 1 FROM session_messages WHERE role='assistant' AND session_id=$1 AND content='Agy 汇报：桌面摘要已完成'", empty) ||
		!exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND session_id=$2 AND node_id='desktop' AND engine='claude' AND status='succeeded'", dispatchID.Load().(string), empty) {
		t.Fatal("worker completion was not closed in the original conversation")
	}

	// A dedicated scheduled session follows the default once, then resumes
	// its lock and ref, including on later scheduled invocations.
	exec(ctx, a.db, "UPDATE bots SET chat_engine='',chat_model='',chat_thinking='' WHERE id=$1", bot)
	var scheduleInput input
	must(json.Unmarshal([]byte(`{"schedule_kind":"interval","interval_seconds":43200,"content":"scheduled fixture"}`), &scheduleInput))
	s := a.createSchedule(ctx, p, bot, scheduleInput)
	stopQueue()
	d := a.scheduler()
	runSchedule := func() scheduledTask {
		t.Helper()
		call("POST", "/schedules/"+s.ID+"/run", "runSchedule", "", 202)
		j := d.claim(ctx, scheduleCandidate{UserID: user, ID: s.ID}, true)
		if j == nil {
			t.Fatal("schedule not claimed")
		}
		a.collaborationDispatcher().runJob(ctx, a.collaborationDispatcher().claim(ctx))
		return scheduleFor(ctx, a.db, user, s.ID)
	}
	s = runSchedule()
	readCall("/scheduled-chat", map[string]any{"engine": "agy", "model": "beta", "thinking": "low", "external_session_id": nil})
	if s.LastRunStatus != "succeeded" || s.SessionID == nil {
		t.Fatalf("schedule did not complete: %+v", s)
	}
	assertState(*s.SessionID, googleID, "agy-context", "idle")
	s = runSchedule()
	readCall("/scheduled-chat", map[string]any{"engine": "agy", "external_session_id": "agy-context"})

	var hook connectorView
	must(json.Unmarshal(call("POST", "/bots/"+bot+"/connectors", "createBotConnector", `{"kind":"webhook","inbound_enabled":true,"enabled":true,"name":"Agy fixture webhook"}`, 201).Body.Bytes(), &hook))
	runWebhook := func() protocol.BotWebhookAccepted {
		t.Helper()
		var accepted protocol.BotWebhookAccepted
		must(json.Unmarshal(call("POST", "/bots/"+bot+"/connectors/"+hook.ID+"/test?sample=true", "testBotConnector", "", 202).Body.Bytes(), &accepted))
		if exists(ctx, a.db, "SELECT FROM admissions WHERE source_id=$1", accepted.TaskID) {
			t.Fatal("sample invoked an engine")
		}
		return accepted
	}
	firstWebhook := runWebhook()
	secondWebhook := runWebhook()
	if secondWebhook.SessionID != firstWebhook.SessionID {
		t.Fatal("webhook reuse opened another session")
	}

	failTurn.Store(true)
	failed = chat(empty, "retry fixture", 503)
	readCall("/chat", map[string]any{"engine": "agy", "external_session_id": "agy-report-context"})
	admin(false)
	failTurn.Store(false)
	chat(empty, "disabled device policy does not stop chat", 200)
	readCall("/chat", map[string]any{"engine": "agy", "external_session_id": "agy-report-context"})
	assertState(empty, googleID, "agy-context", "idle")
	before := countMessages(empty)
	agyReady.Store(false)
	exec(ctx, a.db, `UPDATE users SET cloud_preferences=cloud_preferences||'{"google_disabled":true}'::jsonb WHERE id=$1`, providerPool)
	callPlatform(t, a, "POST", "/api/v1/admin/cloud-agents/rescan", "", "", true, 200)
	unavailable := chat(empty, "disabled engine", 409)
	expect(unavailable, map[string]any{"code": "CLOUD_AGENT_SETUP_REQUIRED", "error": setupRequired})
	call("POST", "/sessions/"+empty+"/retry", "retryChatSession", string(mustJSON(map[string]any{"message_id": failed["message_id"]})), 409)
	assertState(empty, googleID, "agy-context", "idle")
	if countMessages(empty) != before {
		t.Fatal("disabled engine mutated messages")
	}
	s = runSchedule()
	if s.LastRunStatus != "failed" || !strings.Contains(s.LastError, "云端模型") {
		t.Fatalf("disabled schedule silently migrated: %+v", s)
	}
	assertState(*s.SessionID, googleID, "agy-context", "idle")
	thirdWebhook := runWebhook()
	if thirdWebhook.SessionID != firstWebhook.SessionID ||
		!exists(ctx, a.db, "SELECT 1 FROM bot_webhook_deliveries WHERE id=$1 AND status='succeeded' AND is_sample", thirdWebhook.TaskID) {
		t.Fatal("disabled webhook silently migrated")
	}
	if countMessages(firstWebhook.SessionID) != 0 {
		t.Fatal("diagnostic produced model history")
	}
	// A permanent engine failure is acknowledged by the receipt dispatcher
	// without invoking a different engine or duplicating the terminal result.
	fallbackWorker := id()
	exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,session_id,status,log_summary)
		VALUES($1,$2,$3,'desktop','claude','fixture',$4,'running','fallback fixture')`, user, fallbackWorker, bot, empty)
	exec(ctx, a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", fallbackWorker)
	if j := a.collaborationDispatcher().claim(ctx); j != nil {
		a.collaborationDispatcher().runJob(ctx, j)
	}
	reauditWait(t, a, "SELECT FROM task_cards WHERE reply_to_card_id=$1 AND target_session_id=$2 AND status='failed' AND description='fallback fixture'", fallbackWorker, empty)
	if exists(ctx, a.db, "SELECT 1 FROM session_messages WHERE id=md5($1||'worker-final')", fallbackWorker) {
		t.Fatal("trigger produced a synthetic terminal reply")
	}
	// Public reads must not rewrite stored history or model text.
	const historicalReceipt = "任务已完成：fallback fixture"
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES(md5($1||'worker-final'),$2,'assistant',$3)", fallbackWorker, empty, historicalReceipt)
	var receipt string
	must(a.db.QueryRowContext(ctx, "SELECT content FROM (SELECT "+publicSessionMessageColumns+" FROM session_messages m"+messageDecision+" WHERE m.id=md5($2||'worker-final')) x", user, fallbackWorker).Scan(&receipt))
	if receipt != historicalReceipt {
		t.Fatalf("public task receipt changed: %q", receipt)
	}
	select {
	case c := <-calls:
		t.Fatalf("disabled engine unexpectedly invoked model: %+v", c)
	default:
	}
	stopQueue()
	patch("oauth_anthropic", "fixture/one", "off")
	if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND chat_engine='oauth_google' AND chat_model='beta' AND chat_thinking='low'", empty) {
		t.Fatal("switch lost the prior engine configuration")
	}
	after := createSession()
	chat(after, "new session after disable", 200)
	readCall("/chat", map[string]any{"engine": "pi", "account_id": "oauth_anthropic", "model": "fixture/one", "thinking": "off", "external_session_id": nil})
	assertState(after, "oauth_anthropic", "claude-native", "idle")

	// Aborting or deleting an external turn sends a bounded best-effort
	// abort even when that engine is no longer enabled.
	observed := id()
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", empty, observed)
	call("POST", "/sessions/"+empty+"/stop", "stopChatSession", string(mustJSON(map[string]string{"turn_id": observed})), 200)
	readCall("/chat/abort", map[string]any{"session_key": sessionKey, "user_id": user})
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", empty, id())
	exec(ctx, a.db, "UPDATE items SET status='done' WHERE session_id=$1 AND status='doing'", empty)
	call("DELETE", "/sessions/"+empty, "deleteChatSession", "", 204)
	readCall("/chat/abort", map[string]any{"session_key": sessionKey, "user_id": user})
}

func TestSessionChatEngineBaselineAndMissingCloud(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	user, bot, oldSession, emptySession := id(), id(), id(), id()
	exec(ctx, a.db, "INSERT INTO users(id,subject) VALUES($1,'legacy-user')", user)
	seedTestHost(ctx, a.db, user)
	exec(ctx, a.db, "INSERT INTO bots(host_node_id,user_id,id,kind,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'secretary','Fixture','file','avatar.webp')", user, bot)
	exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id,title) VALUES($1,$3,$4,'old'),($2,$3,$4,'empty')", oldSession, emptySession, user, bot)
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','history')", id(), oldSession)
	// A populated database restart retains the persisted engine lock.
	exec(ctx, a.db, "UPDATE bot_sessions SET chat_engine='claude' WHERE id=$1", oldSession)
	must(migrate(a.db))
	if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND chat_engine='claude' AND external_session_id=''", oldSession) ||
		!exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND COALESCE(chat_engine,'')='' AND external_session_id=''", emptySession) {
		t.Fatal("baseline lost engine lock or left empty session locked")
	}
	if _, err := a.db.Exec("UPDATE bot_sessions SET chat_engine='unknown' WHERE id=$1", emptySession); err == nil {
		t.Fatal("invalid chat engine accepted")
	}
	a.cloudAgentTx(ctx, func(tx *sql.Tx) {
		got, err := a.resolveCloudChatTarget(ctx, tx, user, emptySession)
		if _, ok := err.(sessionEngineUnavailable); !ok || got.Engine != "" {
			t.Fatalf("missing hosted model must fail clearly: %+v %v", got, err)
		}
	})
}
