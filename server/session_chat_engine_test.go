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

	"github.com/antu58/skiff/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestSessionChatEngineLifecycle(t *testing.T) {
	a := platformTestApp(t)
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("a", 64))
	ctx := context.Background()
	const upstreamKey = "fixture-hosted-secret"
	var upstreamCalls atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		upstreamCalls.Add(1)
		var request map[string]any
		if json.NewDecoder(r.Body).Decode(&request) != nil || request["model"] != "one" || r.URL.Path != "/v1/chat/completions" ||
			r.Header.Get("Authorization") != "Bearer "+upstreamKey || r.Header.Get("X-Skiff-Node-Id") != "" {
			t.Errorf("desktop managed inference changed: %v", request)
			w.WriteHeader(400)
			return
		}
		jsonOut(w, 200, map[string]any{"choices": []any{map[string]any{"message": map[string]string{"content": "hosted response"}}}})
	}))
	defer upstream.Close()
	configureModelFixture(t, a, upstream.URL+"/v1", upstreamKey)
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
	must(ws.WriteJSON(protocol.Message{Type: "register", UserID: user, NodeID: "desktop", Name: "Desktop", Engines: []string{"builtin_pi"},
		Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage(`[]`)}}))
	must(ws.SetReadDeadline(time.Now().Add(5 * time.Second)))
	var registration protocol.Message
	must(ws.ReadJSON(&registration))
	if registration.Type != "registered" {
		t.Fatalf("node registration: %+v", registration)
	}
	call("PATCH", "/nodes/desktop", "updateNode", `{"default_worker_engine":"pi"}`, 200)
	var desktopAgent string
	must(a.db.QueryRow("SELECT id FROM node_agents WHERE user_id=$1 AND node_id='desktop' AND engine='pi'", user).Scan(&desktopAgent))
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
		if r.URL.Path == "/cloud-agents/probe" {
			jsonOut(w, 200, map[string]any{"scanned_at": time.Now().UTC(), "probes": []any{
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
		switch body["message"] {
		case "retry fixture":
			if failTurn.Load() {
				jsonOut(w, 503, map[string]string{"error": "fixture"})
				return
			}
		case "dispatch fixture":
			tool := func(name, input string) *httptest.ResponseRecorder {
				req := httptest.NewRequest("POST", "/internal/tools/"+name, strings.NewReader(input))
				req.Header.Set("Authorization", "Bearer "+body["token"].(string))
				response := httptest.NewRecorder()
				h.ServeHTTP(response, req)
				return response
			}
			lookup := tool("lookup_nodes", "{}")
			if lookup.Code != 200 || !strings.Contains(lookup.Body.String(), "pi") {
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

			if job.NodeID != "desktop" || job.Engine != "pi" || job.Model != "fixture/one" || job.Thinking != "off" {
				t.Errorf("desktop dispatch inherited cloud chat: %+v", job)
			}
			var command protocol.Message
			must(ws.SetReadDeadline(time.Now().Add(5 * time.Second)))
			must(ws.ReadJSON(&command))
			if command.Type != "dispatch" || command.Job == nil || command.Job.ID != job.ID || command.Job.Engine != "builtin_pi" {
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
			// The receipt wakes the owner Bot with a scoped, active conversation.
			req := httptest.NewRequest("POST", "/internal/tools/list_workers", strings.NewReader(`{}`))
			req.Header.Set("Authorization", "Bearer "+body["token"].(string))
			response := httptest.NewRecorder()
			h.ServeHTTP(response, req)
			if response.Code != 200 {
				t.Errorf("report turn lost its scoped worker lookup: %d", response.Code)
			}
			jsonOut(w, 200, map[string]string{"text": "Agy 汇报：桌面摘要已完成", "external_session_id": "agy-report-context"})
			return
		}
		if body["engine"] == "agy" {
			jsonOut(w, 200, map[string]string{"text": "Agy 回复", "thinking": "thought", "external_session_id": "agy-context"})
		} else {
			jsonOut(w, 200, map[string]string{"text": "Pi 回复", "external_session_id": "must-not-store"})
		}
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	stopQueue := runCollaborationQueueForTest(ctx, a)
	defer stopQueue()

	limited := createSession()
	exec(ctx, a.db, "INSERT INTO user_llm_quotas(user_id,daily_token_limit) VALUES($1,0)", user)
	denied := chat(limited, "over quota", 429)
	if denied["code"] != "LLM_TOKEN_QUOTA_EXCEEDED" || denied["session_id"] != limited || denied["message_id"] == nil {
		t.Fatalf("cloud chat quota denial: %v", denied)
	}
	exec(ctx, a.db, "DELETE FROM user_llm_quotas WHERE user_id=$1", user)
	legacy := createSession()
	chat(legacy, "before switch", 200)
	readCall("/chat", map[string]any{"engine": "pi", "external_session_id": nil})
	assertState(legacy, "pi", "", "idle")
	unmarked := createSession()
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'user','历史消息')", id(), unmarked)
	admin(true)
	call("PATCH", "/bots/"+bot+"/chat-defaults", "updateBotChatDefaults", `{"chat_engine":"agy"}`, 409)
	callPlatform(t, a, "PATCH", "/api/v1/admin/cloud-chat-defaults", "", `{"engine":"agy"}`, true, 200)
	empty := createSession()
	var pi string
	must(a.db.QueryRow("SELECT id FROM node_agents WHERE user_id=$1 AND node_id='cloud' AND engine='pi'", user).Scan(&pi))
	probeDefault := createSession()
	chat(probeDefault, "follow probe defaults", 200)
	readCall("/chat", map[string]any{"engine": "agy", "model": "alpha", "thinking": "high"})
	assertState(probeDefault, "agy", "agy-context", "idle")
	callPlatform(t, a, "PATCH", "/api/v1/admin/cloud-chat-defaults", "", `{"engine":"agy","model":"alpha","thinking":"high"}`, true, 200)
	call("PATCH", "/nodes/cloud/agents/"+pi, "updateNodeAgent", `{"model":"fixture/one","thinking":"off"}`, 200)
	chat(empty, "first external", 200)
	sessionKey := digest("plain-chat|" + p.Subject + "|" + empty)
	readCall("/chat", map[string]any{"engine": "agy", "model": "alpha", "thinking": "high", "external_session_id": nil, "session_key": sessionKey})
	assertState(empty, "agy", "agy-context", "idle")
	for _, session := range []string{legacy, unmarked} {
		chat(session, "switch silently", 200)
		got := readCall("/chat", map[string]any{"engine": "agy", "model": "alpha", "thinking": "high", "external_session_id": nil})
		if !strings.HasPrefix(got["message"].(string), handoffStart) {
			t.Fatal("handoff missing")
		}
		assertState(session, "agy", "agy-context", "idle")
	}
	checkPublic := func(row map[string]any) {
		t.Helper()
		if row["chat_engine"] != "agy" {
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

	callPlatform(t, a, "PATCH", "/api/v1/admin/cloud-chat-defaults", "", `{"engine":"agy","model":"beta","thinking":"low"}`, true, 200)
	chat(empty, "same engine new model", 200)
	readCall("/chat", map[string]any{"engine": "agy", "model": "beta", "thinking": "low", "external_session_id": "agy-context", "session_key": sessionKey})
	assertState(empty, "agy", "agy-context", "idle")
	failTurn.Store(true)
	failed := chat(empty, "retry fixture", 503)
	readCall("/chat", map[string]any{"engine": "agy", "external_session_id": "agy-context"})
	failTurn.Store(false)
	call("POST", "/sessions/"+empty+"/retry", "retryChatSession", string(mustJSON(map[string]any{"message_id": failed["message_id"]})), 200)
	readCall("/chat", map[string]any{"engine": "agy", "model": "beta", "thinking": "low", "external_session_id": "agy-context"})
	assertState(empty, "agy", "agy-context", "idle")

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
	assertState(empty, "agy", "agy-report-context", "idle")
	if !exists(ctx, a.db, "SELECT 1 FROM session_messages WHERE role='assistant' AND session_id=$1 AND content='Agy 汇报：桌面摘要已完成'", empty) ||
		!exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND session_id=$2 AND node_id='desktop' AND engine='pi' AND status='succeeded'", dispatchID.Load().(string), empty) {
		t.Fatal("worker completion was not closed in the original conversation")
	}

	// The actual hosted endpoint still maps the desk's model and injects
	// the operator-owned upstream API key regardless of the cloud selection.
	req := httptest.NewRequest("POST", "/api/v1/llm/v1/chat/completions", strings.NewReader(`{"model":"fixture/one","messages":[]}`))
	req.RemoteAddr = a.gatewayIP + ":1234"
	for key, value := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": "managedChatCompletions", "X-Gateway-Authenticated": "true",
		"X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": p.Subject, "X-Gateway-Issuer": a.issuer,
		"X-User-Token-Expires-At": p.Expires.Format(time.RFC3339Nano), "X-Skiff-Node-Id": "desktop"} {
		req.Header.Set(key, value)
	}
	res := httptest.NewRecorder()
	h.ServeHTTP(res, req)
	if res.Code != 200 || upstreamCalls.Load() != 1 || !strings.Contains(res.Body.String(), "hosted response") || strings.Contains(res.Body.String(), upstreamKey) {
		t.Fatalf("hosted desktop proxy regression: %d %s", res.Code, res.Body)
	}

	// A dedicated scheduled session follows the default once, then resumes
	// its lock and ref, including on later scheduled invocations.
	var scheduleInput input
	must(json.Unmarshal([]byte(`{"schedule_kind":"interval","interval_seconds":43200,"content":"scheduled fixture"}`), &scheduleInput))
	s := a.createSchedule(ctx, p, bot, scheduleInput)
	d := a.scheduler()
	runSchedule := func() scheduledTask {
		t.Helper()
		call("POST", "/schedules/"+s.ID+"/run", "runSchedule", "", 202)
		j := d.claim(ctx, scheduleCandidate{UserID: user, ID: s.ID}, true)
		if j == nil {
			t.Fatal("schedule not claimed")
		}
		d.runJob(ctx, *j)
		return scheduleFor(ctx, a.db, user, s.ID)
	}
	s = runSchedule()
	readCall("/scheduled-chat", map[string]any{"engine": "agy", "model": "beta", "thinking": "low", "external_session_id": nil})
	if s.LastRunStatus != "succeeded" || s.SessionID == nil {
		t.Fatalf("schedule did not complete: %+v", s)
	}
	assertState(*s.SessionID, "agy", "agy-context", "idle")
	s = runSchedule()
	readCall("/scheduled-chat", map[string]any{"engine": "agy", "external_session_id": "agy-context"})

	var hook protocol.BotWebhookCredential
	must(json.Unmarshal(call("POST", "/bots/"+bot+"/webhooks", "createBotWebhook", `{"name":"Agy fixture webhook"}`, 201).Body.Bytes(), &hook))
	webhooks := a.webhookDispatcher()
	runWebhook := func() protocol.BotWebhookAccepted {
		t.Helper()
		var accepted protocol.BotWebhookAccepted
		must(json.Unmarshal(call("POST", "/bots/"+bot+"/webhooks/"+hook.Webhook.ID+"/test", "testBotWebhook", "", 202).Body.Bytes(), &accepted))
		if !webhooks.work(ctx) {
			t.Fatal("webhook delivery was not claimed")
		}
		return accepted
	}
	firstWebhook := runWebhook()
	readCall("/scheduled-chat", map[string]any{"engine": "agy", "model": "beta", "thinking": "low", "external_session_id": nil, "webhook_permission": "analyze_only"})
	assertState(firstWebhook.SessionID, "agy", "agy-context", "idle")
	secondWebhook := runWebhook()
	if secondWebhook.SessionID != firstWebhook.SessionID {
		t.Fatal("webhook reuse opened another session")
	}
	readCall("/scheduled-chat", map[string]any{"engine": "agy", "external_session_id": "agy-context", "webhook_permission": "analyze_only"})

	failTurn.Store(true)
	failed = chat(empty, "retry fixture", 503)
	readCall("/chat", map[string]any{"engine": "agy", "external_session_id": "agy-report-context"})
	admin(false)
	failTurn.Store(false)
	chat(empty, "disabled device policy does not stop chat", 200)
	readCall("/chat", map[string]any{"engine": "agy", "external_session_id": "agy-report-context"})
	assertState(empty, "agy", "agy-context", "idle")
	before := countMessages(empty)
	agyReady.Store(false)
	callPlatform(t, a, "POST", "/api/v1/admin/cloud-agents/rescan", "", "", true, 200)
	unavailable := chat(empty, "disabled engine", 409)
	expect(unavailable, map[string]any{"code": "SESSION_ENGINE_UNAVAILABLE", "error": "当前平台默认对话智能体暂不可用，请稍后重试或联系管理员"})
	call("POST", "/sessions/"+empty+"/retry", "retryChatSession", string(mustJSON(map[string]any{"message_id": failed["message_id"]})), 409)
	assertState(empty, "agy", "agy-context", "idle")
	if countMessages(empty) != before {
		t.Fatal("disabled engine mutated messages")
	}
	s = runSchedule()
	if s.LastRunStatus != "failed" || !strings.Contains(s.LastError, "平台默认") {
		t.Fatalf("disabled schedule silently migrated: %+v", s)
	}
	assertState(*s.SessionID, "agy", "agy-context", "idle")
	thirdWebhook := runWebhook()
	if thirdWebhook.SessionID != firstWebhook.SessionID ||
		!exists(ctx, a.db, "SELECT 1 FROM bot_webhook_deliveries WHERE id=$1 AND status='failed' AND error_message LIKE '%平台默认%'", thirdWebhook.TaskID) {
		t.Fatal("disabled webhook silently migrated")
	}
	assertState(firstWebhook.SessionID, "agy", "agy-context", "idle")
	// A permanent engine failure is acknowledged by the receipt dispatcher
	// without invoking a different engine or duplicating the terminal result.
	fallbackWorker := id()
	exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,session_id,status,log_summary)
		VALUES($1,$2,$3,$4,'desktop','pi','fixture',$5,'succeeded','fallback fixture')`, user, fallbackWorker, bot, p.Subject, empty)
	reauditWait(t, a, "SELECT 1 FROM session_messages WHERE id=md5($3||':'||$1||':worker-fallback') AND session_id=$2 AND content='设备任务执行成功。设备摘要：fallback fixture'", fallbackWorker, empty, user)
	if exists(ctx, a.db, "SELECT 1 FROM session_messages WHERE id=md5($1||'worker-final')", fallbackWorker) {
		t.Fatal("trigger produced a synthetic terminal reply")
	}
	// Stored historical receipts retain their public terminology projection.
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES(md5($1||'worker-final'),$2,'assistant','节点任务已完成：fallback fixture')", fallbackWorker, empty)
	var receipt string
	must(a.db.QueryRowContext(ctx, "SELECT content FROM (SELECT "+publicSessionMessageColumns+" FROM session_messages m WHERE id=md5($1||'worker-final')) x", fallbackWorker).Scan(&receipt))
	if receipt != "任务已完成：fallback fixture" {
		t.Fatalf("public task receipt used internal terminology: %q", receipt)
	}
	select {
	case c := <-calls:
		t.Fatalf("disabled engine unexpectedly invoked model: %+v", c)
	default:
	}
	stopQueue()
	callPlatform(t, a, "PATCH", "/api/v1/admin/cloud-chat-defaults", "", `{"engine":"pi","model":"fixture/one","thinking":"off"}`, true, 200)
	if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND chat_engine='agy' AND chat_model='beta' AND chat_thinking='low'", empty) {
		t.Fatal("switch lost the prior engine configuration")
	}
	after := createSession()
	chat(after, "new session after disable", 200)
	readCall("/chat", map[string]any{"engine": "pi", "model": "fixture/one", "thinking": "off", "external_session_id": nil})
	assertState(after, "pi", "", "idle")

	// Aborting or deleting an external turn sends a bounded best-effort
	// abort even when that engine is no longer enabled.
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", empty, id())
	call("PATCH", "/sessions/"+empty+"/state", "updateChatSession", `{"status":"idle"}`, 200)
	readCall("/chat/abort", map[string]any{"session_key": sessionKey, "user_id": user})
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", empty, id())
	call("DELETE", "/sessions/"+empty, "deleteChatSession", "", 204)
	readCall("/chat/abort", map[string]any{"session_key": sessionKey, "user_id": user})
}

func TestSessionChatEngineBaselineAndMissingCloud(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	user, bot, oldSession, emptySession := id(), id(), id(), id()
	exec(ctx, a.db, "INSERT INTO users(id,subject) VALUES($1,'legacy-user')", user)
	exec(ctx, a.db, "INSERT INTO bots(user_id,id,kind,name,avatar_file_id,avatar_filename) VALUES($1,$2,'secretary','Fixture','file','avatar.webp')", user, bot)
	exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id,title) VALUES($1,$3,$4,'old'),($2,$3,$4,'empty')", oldSession, emptySession, user, bot)
	exec(ctx, a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','history')", id(), oldSession)
	// A populated database restart retains the persisted engine lock.
	exec(ctx, a.db, "UPDATE bot_sessions SET chat_engine='pi' WHERE id=$1", oldSession)
	must(migrate(a.db))
	if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND chat_engine='pi' AND external_session_id=''", oldSession) ||
		!exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND chat_engine='pi' AND external_session_id=''", emptySession) {
		t.Fatal("baseline lost engine lock or left empty session locked")
	}
	if _, err := a.db.Exec("UPDATE bot_sessions SET chat_engine='unknown' WHERE id=$1", emptySession); err == nil {
		t.Fatal("invalid chat engine accepted")
	}
	a.cloudAgentTx(ctx, func(tx *sql.Tx) {
		got, err := a.resolveCloudChatTarget(ctx, tx, user, emptySession)
		if _, ok := err.(sessionEngineUnavailable); !ok || got.Engine != "pi" {
			t.Fatalf("missing hosted model must fail clearly: %+v %v", got, err)
		}
	})
}
