package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

const providerRoot = "/api/v1/admin/cloud-providers"

func TestUserCLIOnboardingAndDispatch(t *testing.T) {
	ctx := t.Context()
	a := platformTestApp(t)
	a.gatewayIP = "127.0.0.1"
	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", user).Scan(&bot))
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+a.runtimeSecret {
			t.Error("missing bearer")
		}
		if r.URL.Path == "/internal/user-cli/login/start" {
			jsonOut(w, 200, map[string]any{"provider": "google", "session_id": id(), "status": "completed", "expires_at": time.Now()})
			return
		}
		p := protocol.AgentProbeStatus{Engine: "agy", Found: true, Available: true, Runnable: true, Models: []protocol.AgentModelCapability{{ID: "flagship", SupportedThinkingLevels: []string{"high"}}}}
		jsonOut(w, 200, cliCatalog{Binding: "verified", Google: &cliEngine{p, true}})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	callPlatform(t, a, "POST", providerRoot+"/oauth_google/login/start", "", "{}", true, 200)
	exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"google_binding":"verified"}' WHERE id=$1`, providerPool)
	const choice = `{"account_id":"oauth_google","model":"flagship","thinking":"high"}`
	callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", `{"chat":`+choice+`,"exec":`+choice+`}`, false, 204)
	if exists(ctx, a.db, `SELECT FROM users WHERE id=$1 AND cloud_preferences#>'{shared,chat_selection}' IS NOT NULL`, user) {
		t.Fatal("legacy mixed patch persisted personal chat")
	}
	work := func(status int) {
		callPlatform(t, a, "POST", "/api/v1/bots/"+bot+"/workers", "dispatchWorker", `{"task":"fixture","node_id":"cloud"}`, false, status)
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
	probes := []protocol.AgentProbeStatus{{Engine: "agy", Found: true}}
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
			if n["kind"] != "cloud" || n["device_type"] != "cloud" {
				t.Fatalf("%s: missing cloud identity", path)
			}
			agents, _ := n["agents"].([]any)
			if len(agents) != 1 {
				t.Fatalf("%s: expected one cloud agent, got %d", path, len(agents))
			}
			agent, _ := agents[0].(map[string]any)
			if agent["engine"] != "agy" || agent["command"] != "" || agent["auth_status"] != "not_required" {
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
	for _, action := range []string{"install", "update", "uninstall"} {
		callPlatform(t, a, "POST", "/api/v1/nodes/cloud/cli/codex", "manageNodeCLI", `{"action":"`+action+`"}`, false, 403)
	}
	callPlatform(t, a, "PATCH", "/api/v1/nodes/cloud/agents/agy", "updateNodeAgent", `{"enabled":true}`, false, 409)
	work(202)
	job := readSharedDispatch(t, ws).Job
	if job.AuthKind != "cli_login" || job.Engine != "agy" || job.UserID != user || job.Model != "flagship" || job.Thinking != "high" {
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

	callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", `{"exec":null}`, false, 204)
	admit(409)
}
func TestPlatformModelPolicy(t *testing.T) {
	a := platformTestApp(t)
	a.loadCloudPolicy(t.Context())
	for _, tc := range [][2]string{{"POST", ""}, {"POST", "/discover"}, {"PATCH", "/key_x"}, {"DELETE", "/key_x"}, {"POST", "/oauth_google/login/start"}, {"GET", "/login/abc"}, {"POST", "/login/abc/callback"}, {"POST", "/login/abc/cancel"}, {"POST", "/key_x/test"}} {
		req := httptest.NewRequest(tc[0], "/api/v1/cloud/agents"+tc[1], nil)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != 404 && w.Code != 405 {
			t.Fatalf("%v: %d", tc, w.Code)
		}
	}
	callPlatform(t, a, "GET", providerRoot, "", "", false, 403)
}

// 608-4: failed probes do not create accounts. A known binding must stay
// visible while the runtime is unavailable and until the user reconnects.
func Test649ChatGPTCallback(t *testing.T) {
	methods := loginFor("oauth_openai-codex").methods
	if len(methods) != 2 || methods[0] != "device_code" || methods[1] != "browser" {
		t.Fatal("expected device login first and browser fallback")
	}
	sid, user := id(), id()
	const callback = "http://localhost:1455/auth/callback?code=fixture&state=example"
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		must(json.NewDecoder(r.Body).Decode(&body))
		if r.RequestURI != "/internal/user-cli/login/"+sid+"/callback" || body["callback"] != callback || body["user_id"] != user {
			t.Error("callback must be scoped and forwarded only in body")
		}
		jsonOut(w, 200, map[string]any{"session_id": sid, "provider": "openai-codex", "status": "completed",
			"flow": "callback_url", "auth_url": callback, "user_code": "private", "callback": callback})
	}))
	defer rt.Close()
	a := &app{runtimeURL: rt.URL, runtimeSecret: strings.Repeat("r", 32)}
	req := httptest.NewRequest("POST", "/api/v1/cloud/agents/login/"+sid+"/callback", strings.NewReader(`{"callback":"`+callback+`"}`))
	req.SetPathValue("session_id", sid)
	w := httptest.NewRecorder()
	a.loginAPI(w, req, user, "")
	v := platformObject(t, w)
	if w.Code != 200 || v["status"] != "completed" || len(v) != 3 {
		t.Fatal("terminal DTO must include only id, status and expiry")
	}
}

func TestCloudLoginProjectionAndCallback(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	user := providerPool
	a.runtimeURL = ""
	google := func(status string, added bool) {
		t.Helper()
		accounts := a.accounts(ctx, user)
		row := accounts[len(accounts)-1]
		if len(accounts) != 7 || row.ID != googleID || row.Status != status || row.Added != added {
			t.Fatal("incorrect login slot projection", row.Status, row.Added)
		}
	}
	google("disconnected", false)
	exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"google_binding":"verified"}' WHERE id=$1`, user)
	google("unavailable", true)
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/callback") {
			http.Error(w, "private-callback", 400)
			return
		}
		jsonOut(w, 200, cliCatalog{Google: &cliEngine{AgentProbeStatus: protocol.AgentProbeStatus{Engine: "agy", Found: true}}, Binding: "verified"})
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	google("reauth", true)
	exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"google_binding":"disconnected"}' WHERE id=$1`, user)
	google("disconnected", false)
	w := callPlatform(t, a, "POST", providerRoot+"/login/"+id()+"/callback", "submitCloudLogin", `{"callback":"private-callback"}`, true, 400)
	if platformObject(t, w)["code"] != "INVALID_CLI_CALLBACK" || strings.Contains(w.Body.String(), "private-callback") {
		t.Fatal("callback error was ambiguous or unsafe")
	}
}
