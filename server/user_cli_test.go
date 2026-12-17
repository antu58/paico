package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestUserCLIOnboardingAndDispatch(t *testing.T) {
	ctx := context.Background()
	a := platformTestApp(t)
	a.gatewayIP = "127.0.0.1"
	t.Setenv("SKIFF_CLOUD_AUTH_MODE", "user_cli")
	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	var bot, session string
	must(a.db.QueryRow("SELECT bot_id,id FROM bot_sessions WHERE user_id=$1", user).Scan(&bot, &session))
	var mu sync.Mutex
	accounts := map[string]map[string]bool{}
	sessions := map[string][2]string{}
	chatCalled := false
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+a.runtimeSecret {
			t.Error("internal bearer missing")
			w.WriteHeader(401)
			return
		}
		mu.Lock()
		defer mu.Unlock()
		var b map[string]any
		must(json.NewDecoder(r.Body).Decode(&b))
		uid := b["user_id"].(string)
		if !validID.MatchString(uid) {
			t.Error("bad owner")
		}
		if accounts[uid] == nil {
			accounts[uid] = map[string]bool{}
		}
		path := strings.TrimPrefix(r.URL.Path, "/internal/user-cli")
		switch path {
		case "/probe":
			c := cliCatalog{Engines: []cliEngine{}}
			for _, name := range []string{"codex", "gemini"} {
				ok := accounts[uid][name]
				e := cliEngine{AgentProbeStatus: protocol.AgentProbeStatus{Engine: name, Found: true, Available: ok, Runnable: ok}, LoggedIn: ok}
				if ok {
					e.Models = []protocol.AgentModelCapability{{ID: "balanced", SupportedThinkingLevels: []string{"medium"}}, {ID: "flagship", SupportedThinkingLevels: []string{"high"}}}
					e.Chat = &platformChatDefaults{name, "balanced", "medium"}
					e.Exec = &platformChatDefaults{name, "flagship", "high"}
				}
				c.Engines = append(c.Engines, e)
			}
			jsonOut(w, 200, c)
		case "/login/start":
			sid := id()
			engine := b["engine"].(string)
			sessions[sid] = [2]string{uid, engine}
			jsonOut(w, 200, cliSession{ID: sid, Engine: engine, Status: "pending", Flow: "callback_url", URL: "https://accounts.google.com/", Expires: time.Now().Add(time.Minute)})
		case "/chat":
			if uid != user || b["engine"] != "codex" || b["auth_kind"] != "cli_login" || b["model"] != "balanced" || b["thinking"] != "medium" {
				t.Error("wrong chat account or model")
			}
			chatCalled = true
			jsonOut(w, 200, map[string]string{"text": "ok", "external_session_id": "synthetic-session"})
		default:
			if strings.HasPrefix(path, "/accounts/"+uid+"/") && r.Method == "DELETE" {
				delete(accounts[uid], strings.TrimPrefix(path, "/accounts/"+uid+"/"))
				jsonOut(w, 200, struct{}{})
				return
			}
			parts := strings.Split(path, "/")
			if len(parts) < 3 || sessions[parts[2]][0] != uid {
				w.WriteHeader(404)
				return
			}
			sid := parts[2]
			engine := sessions[sid][1]
			status := "pending"
			if r.Method == "POST" && strings.HasSuffix(path, "/callback") {
				if b["callback"] != "fixture-code" {
					http.Error(w, "do-not-reflect", 400)
					return
				}
				accounts[uid][engine] = true
			}
			if strings.HasSuffix(path, "/cancel") {
				status = "canceled"
			} else if accounts[uid][engine] {
				status = "completed"
			}
			jsonOut(w, 200, cliSession{ID: sid, Engine: engine, Status: status, Expires: time.Now().Add(time.Minute)})
		}
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	call := func(method, path, op, body string, status int) map[string]any {
		t.Helper()
		return platformObject(t, callPlatform(t, a, method, "/api/v1"+path, op, body, false, status))
	}
	list := func() map[string]any { return call("GET", "/cloud/agents", "listUserCloudAgents", "", 200) }
	workspace := call("GET", "/workspace", "workspaceSnapshot", "", 200)
	if s := workspace["cloud_setup"].(map[string]any); s["setup_required"] != true || s["user_managed_models"] != true || s["auth_mode"] != "user_cli" {
		t.Fatal(s)
	}
	chat := func(status int) map[string]any {
		return call("POST", "/bots/"+bot+"/chat", "plainChat", `{"message":"hello","session_id":"`+session+`"}`, status)
	}
	work := func(status int) map[string]any {
		return call("POST", "/bots/"+bot+"/workers", "dispatchWorker", `{"task":"fixture","node_id":"cloud","engine":"claude"}`, status)
	}
	for _, out := range []map[string]any{chat(409), work(409)} {
		if out["code"] != "CLOUD_AGENT_SETUP_REQUIRED" {
			t.Fatal(out)
		}
	}
	f := agentProbeFixture{t: t, a: a, h: a.handler(), p: actor{Expires: time.Now().Add(time.Hour)}}
	cached := func() (cloudSetup, bool) {
		a.workspaceCLI.mu.Lock()
		defer a.workspaceCLI.mu.Unlock()
		if e := a.workspaceCLI.users[user]; e != nil {
			return e.setup, true
		}
		return cloudSetup{}, false
	}
	cancel := call("POST", "/cloud/agents/codex/login/start", "startCloudLogin", "", 200)
	call("POST", "/cloud/agents/login/"+cancel["session_id"].(string)+"/cancel", "cancelCloudLogin", "", 200)
	if _, ok := cached(); ok {
		t.Fatal("cancellation retained cached setup")
	}
	login := func(engine string) {
		s := call("POST", "/cloud/agents/"+engine+"/login/start", "startCloudLogin", `{"user_id":"ignored"}`, 200)
		path := "/cloud/agents/login/" + s["session_id"].(string)
		if w := f.call("another-owner", "GET", path, "getCloudLogin", ""); w.Code != 404 {
			t.Fatal(w.Code)
		}
		if err := call("POST", path+"/callback", "submitCloudLogin", `{"callback":"invalid"}`, 400); strings.Contains(err["error"].(string), "do-not-reflect") {
			t.Fatal("callback diagnostics leaked")
		}
		call("POST", path+"/callback", "submitCloudLogin", `{"callback":"fixture-code"}`, 200)
		if out := call("GET", path, "getCloudLogin", "", 200); out["status"] != "completed" || out["agents"] == nil {
			t.Fatal(out)
		}
	}
	login("codex")
	chat(409)
	view := list()
	if view["logged_in_count"] != float64(1) || view["recommended_chat"].(map[string]any)["model"] != "balanced" || view["recommended_exec"].(map[string]any)["model"] != "flagship" {
		t.Fatal(view)
	}
	pref := string(mustJSON(map[string]any{"chat": view["recommended_chat"], "exec": view["recommended_exec"], "complete_onboarding": true}))
	for _, bad := range []string{strings.ReplaceAll(pref, "codex", "gemini"), strings.ReplaceAll(pref, "balanced", "other"), strings.ReplaceAll(pref, "high", "medium")} {
		call("PATCH", "/cloud/preferences", "updateCloudPreferences", bad, 400)
	}
	if out := call("PATCH", "/cloud/preferences", "updateCloudPreferences", pref, 200); out["setup_required"] != false || out["onboarding_completed"] != true {
		t.Fatal(out)
	}
	delta := call("GET", "/workspace/delta?since="+url.QueryEscape(workspace["cursor"].(string)), "workspaceDelta", "", 200)
	if s, ok := delta["cloud_setup"].(map[string]any); !ok || s["setup_required"] != false || s["logged_in_count"] != float64(1) {
		t.Fatal("missing setup delta")
	}
	chat(200)
	jobChat := a.foregroundDispatcher().claim(ctx)
	if jobChat == nil {
		t.Fatal("missing admitted chat")
	}
	a.runBackgroundForeground(ctx, jobChat)
	mu.Lock()
	called := chatCalled
	mu.Unlock()
	if !called {
		t.Fatal("chat did not reach runtime")
	}
	secret := strings.Repeat("f", 32)
	t.Setenv("CLOUD_NODE_SECRET", secret)
	srv := httptest.NewServer(a.handler())
	defer srv.Close()
	ws, _, err := websocket.DefaultDialer.Dial("ws"+strings.TrimPrefix(srv.URL, "http")+"/ws/node", http.Header{"Authorization": []string{"Bearer " + tenantNodeToken(secret, user)}})
	must(err)
	defer func() {
		ws.Close()
		reauditWait(t, a, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='cloud' AND NOT online", user)
	}()
	probes := []protocol.AgentProbeStatus{{Engine: "codex", Found: true}}
	must(ws.WriteJSON(protocol.Message{Type: "register", NodeID: "cloud", UserID: user, Name: "cloud", UserCLISupported: true, AgentProbes: &probes, Capabilities: &protocol.DeviceCapabilities{DeviceType: "server", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
	if readAgentProbeFrame(t, ws).Type != "registered" {
		t.Fatal("registration")
	}
	assertCloudAgent := func(path string, nodes []map[string]any) {
		t.Helper()
		for _, n := range nodes {
			if n["node_id"] != "cloud" {
				continue
			}
			agents, _ := n["agents"].([]any)
			if len(agents) != 1 {
				t.Fatalf("%s: expected one cloud agent, got %d", path, len(agents))
			}
			agent, _ := agents[0].(map[string]any)
			if agent["engine"] != "codex" || agent["command"] != "" || agent["auth_status"] != "not_required" {
				t.Errorf("%s: incomplete cloud agent: %v", path, agent)
			}
			return
		}
		t.Fatalf("%s: missing cloud node", path)
	}
	assertCloudAgent("/nodes", platformArray(t, callPlatform(t, a, "GET", "/api/v1/nodes", "listAgents", "", false, 200)))
	var snapshot struct {
		Nodes []map[string]any `json:"nodes"`
	}
	must(json.Unmarshal(callPlatform(t, a, "GET", "/api/v1/workspace", "workspaceSnapshot", "", false, 200).Body.Bytes(), &snapshot))
	assertCloudAgent("/workspace", snapshot.Nodes)
	work(202)
	job := readSharedDispatch(t, ws).Job
	if job.AuthKind != "cli_login" || job.Engine != "codex" || job.UserID != user || job.Model != "flagship" || job.Thinking != "high" {
		t.Fatal("wrong job profile")
	}
	admit := func(status int) {
		req := httptest.NewRequest("POST", "/internal/cloud-node/workers/"+job.ID+"/admit", strings.NewReader(`{"auth_kind":"cli_login"}`))
		req.Header.Set("Authorization", "Bearer "+tenantNodeToken(secret, user))
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != status {
			t.Fatal("admit", w.Code)
		}
	}
	admit(200)
	login("gemini")
	if _, ok := cached(); ok {
		t.Fatal("completed login retained old setup")
	}
	if next := call("DELETE", "/cloud/agents/codex", "deleteUserCloudAgent", "", 200); next["chat_selection"].(map[string]any)["engine"] != "gemini" || next["exec_selection"].(map[string]any)["engine"] != "gemini" || next["setup_required"] != false {
		t.Fatal(next)
	}
	if s, ok := cached(); !ok || s.Count != 1 || s.Exec == nil || s.Exec.Engine != "gemini" {
		t.Fatal("logout did not replace cached selections")
	}
	admit(409)
	if err := call("DELETE", "/cloud/agents/gemini", "deleteUserCloudAgent", "", 409); err["code"] != "LAST_CLOUD_AGENT_CONFIRM_REQUIRED" {
		t.Fatal(err)
	}
	if next := call("DELETE", "/cloud/agents/gemini?confirm=true", "deleteUserCloudAgent", "", 200); next["setup_required"] != true || next["chat_selection"] != nil || next["exec_selection"] != nil || next["onboarding_completed"] != false {
		t.Fatal(next)
	}
	if s, ok := cached(); !ok || !s.Required || s.Count != 0 || s.Completed {
		t.Fatal("last logout retained completed onboarding")
	}
	chat(409)
	work(409)
	if out := platformObject(t, f.call("another-owner", "GET", "/cloud/agents", "listUserCloudAgents", "")); out["logged_in_count"] != float64(0) {
		t.Fatal("cross-account login")
	}
}

func TestPersonalChatAdmissionDoesNotWaitForCLI(t *testing.T) {
	ctx := t.Context()
	a := platformTestApp(t)
	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	var bot, session string
	must(a.db.QueryRow("SELECT bot_id,id FROM bot_sessions WHERE user_id=$1", user).Scan(&bot, &session))
	var probes, runs atomic.Int32
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat" {
			probes.Add(1)
			time.Sleep(5 * time.Second)
			w.WriteHeader(503)
			return
		}
		runs.Add(1)
		var b map[string]any
		must(json.NewDecoder(r.Body).Decode(&b))
		if b["engine"] != "codex" || b["thinking"] != "medium" || b["model"] != "balanced" {
			t.Error("wrong saved target")
		}
		jsonOut(w, 422, map[string]string{"code": "cli_auth_required", "error": "private"})
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	send := func(key string, status int) map[string]any {
		t.Helper()
		request := map[string]any{"session_id": session, "message": "hello"}
		if key != "" {
			request["client_message_id"] = key
		}
		body := string(mustJSON(request))
		before := time.Now()
		result := platformObject(t, callPlatform(t, a, "POST", "/api/v1/bots/"+bot+"/chat", "plainChat", body, false, status))
		elapsed := time.Since(before)
		t.Logf("admission %d: %v", status, elapsed)
		if elapsed >= 200*time.Millisecond || probes.Load() != 0 {
			t.Fatal("admission waited for CLI")
		}
		return result
	}
	d := &platformChatDefaults{"codex", "balanced", "medium"}
	set := func(p cliPreferences) {
		exec(ctx, a.db, "UPDATE users SET cloud_preferences=$2 WHERE id=$1", user, string(mustJSON(p)))
	}
	set(cliPreferences{Completed: true, Chat: d, Exec: &platformChatDefaults{}})
	if send(id(), 409)["code"] != "CLOUD_AGENT_SETUP_REQUIRED" {
		t.Fatal("incomplete preferences admitted")
	}
	set(cliPreferences{Completed: true, Chat: d, Exec: d})
	for _, key := range []string{"", id()} {
		mid := send(key, 200)["message_id"]
		if !exists(ctx, a.db, "SELECT FROM session_messages WHERE id=$1 AND status='queued'", mid) {
			t.Fatal("missing durable message")
		}
		if key != "" && send(key, 200)["message_id"] != mid {
			t.Fatal("duplicate replay")
		}
		j := a.foregroundDispatcher().claim(ctx)
		if j == nil || j.messageID != mid {
			t.Fatal("not claimable")
		}
		a.runBackgroundForeground(ctx, j)
		if !exists(ctx, a.db, "SELECT FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed' AND error=$2", mid, cliAuthRequired.reason()) {
			t.Fatal("missing actionable error")
		}
	}
	if probes.Load() != 0 || runs.Load() != 2 {
		t.Fatalf("probes=%d runs=%d", probes.Load(), runs.Load())
	}
}

func TestCloudAgentRefreshTargets(t *testing.T) {
	a := platformTestApp(t)
	a.loadCloudPolicy(t.Context())
	a.initUser(t.Context(), "platform-owner")
	calls := make(chan map[string]string, 4)
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var b map[string]string
		must(json.NewDecoder(r.Body).Decode(&b))
		calls <- b
		c := cliCatalog{}
		for _, engine := range []string{"codex", "claude"} {
			c.Engines = append(c.Engines, cliEngine{LoggedIn: true, AgentProbeStatus: protocol.AgentProbeStatus{Engine: engine, Found: true, Runnable: true, Available: true, Models: []protocol.AgentModelCapability{{ID: "mini"}}}})
		}
		jsonOut(w, 200, c)
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	const path = "/api/v1/cloud/agents"
	callPlatform(t, a, "GET", path+"?engine=unknown", "listUserCloudAgents", "", false, 400)
	callPlatform(t, a, "GET", path+"?engine=codex", "listUserCloudAgents", "", false, 200)
	if b := <-calls; b["engine"] != "codex" || b["exec_engine"] != "" || b["validate"] != "" {
		t.Fatal("wrong refresh")
	}
	for _, target := range []string{"codex", "claude"} {
		body := string(mustJSON(map[string]any{"chat": platformChatDefaults{Engine: "codex", Model: "mini"}, "exec": platformChatDefaults{Engine: target, Model: "mini"}}))
		callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", body, false, 200)
		if target == "codex" {
			target = ""
		}
		if b := <-calls; b["engine"] != "codex" || b["exec_engine"] != target || b["validate"] != "true" {
			t.Fatal("wrong validation targets")
		}
	}
	resources := platformObject(t, callPlatform(t, a, "GET", "/api/v1/chat-resources", "listChatResources", "", false, 200))
	defaults := resources["chat_defaults"].(map[string]any)
	if len(resources["agents"].([]any)) != 2 || resources["user_managed_models"] != true || defaults["effective_engine"] != "codex" || defaults["available"] != true {
		t.Fatal("personal chat resources shape")
	}
}

func TestPlatformModelPolicy(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	a.loadPlatformChatDefaults(ctx)
	a.loadCloudPolicy(ctx)
	change := func(body string, status int) map[string]any {
		t.Helper()
		return platformObject(t, callPlatform(t, a, "PATCH", "/api/v1/admin/cloud-chat-defaults", "", body, true, status))
	}
	const managed = `{"user_managed_models":false}`
	if !a.userManaged() || change(managed, 409)["code"] != "PLATFORM_MODEL_REQUIRED" {
		t.Fatal("empty platform enabled")
	}
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonOut(w, 200, map[string]any{"scanned_at": time.Now(), "probes": []protocol.AgentProbeStatus{testCLIProbe()}})
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	a.refreshCloudAgents(ctx, true, true)
	change(`{"engine":"claude","model":"fixture/one","thinking":"off"}`, 200)
	change(managed, 409)
	change(`{"exec":{"engine":"claude","model":"fixture/one","thinking":"off"}}`, 409)
	callPlatform(t, a, "PATCH", "/api/v1/admin/cloud-agents/claude", "", `{"enabled":true}`, true, 200)
	change(`{"exec":{"engine":"claude","model":"fixture/one","thinking":"off"}}`, 200)
	if change(managed, 200)["user_managed_models"] != false {
		t.Fatal("not switched")
	}
	t.Setenv("SKIFF_CLOUD_AUTH_MODE", "user_cli")
	a.loadCloudPolicy(ctx)
	blocked := platformObject(t, callPlatform(t, a, "PATCH", "/api/v1/admin/cloud-agents/claude", "", `{"enabled":false}`, true, 409))
	if blocked["code"] != "PLATFORM_MODEL_REQUIRED" {
		t.Fatal("disabled last engine")
	}
	view := platformObject(t, callPlatform(t, a, "GET", "/api/v1/cloud/agents", "listUserCloudAgents", "", false, 200))
	if view["auth_mode"] != "platform_managed" || view["setup_required"] != false || view["exec_selection"].(map[string]any)["model"] != "fixture/one" {
		t.Fatal(view)
	}
	callPlatform(t, a, "POST", "/api/v1/cloud/agents/codex/login/start", "startCloudLogin", "", false, 409)
	change(`{"user_managed_models":true}`, 200)
	t.Setenv("SKIFF_CLOUD_AUTH_MODE", "platform_managed")
	a.loadCloudPolicy(ctx)
	if !a.userManaged() {
		t.Fatal("environment overrode saved policy")
	}
}
