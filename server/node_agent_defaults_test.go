package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestWorkerEnginePriority(t *testing.T) {
	codex := "codex"
	node := executionNode{ID: "desktop", DeviceType: "desktop", DefaultWorkerEngine: &codex}
	for _, tc := range []struct{ explicit, preferred, lastNode, lastEngine, expected string }{
		{"agy", "pi", "desktop", "pi", "agy"},
		{"", "pi", "desktop", "pi", "pi"},
		{"", "", "desktop", "pi", "pi"},
		{"", "", "other", "pi", "codex"},
		{"", "", "", "", "codex"},
	} {
		if got := selectExecutionEngine(node, tc.explicit, tc.preferred, tc.lastNode, tc.lastEngine); got != tc.expected {
			t.Errorf("%+v: got %q", tc, got)
		}
	}
	node.DefaultWorkerEngine = nil
	if got := selectExecutionEngine(node, "", "", "", ""); got != "pi" {
		t.Fatalf("desktop built-in: %s", got)
	}
	if got := selectExecutionEngine(executionNode{DeviceType: "cloud"}, "", "", "", ""); got != "pi" {
		t.Fatalf("cloud built-in: %s", got)
	}
	if got := selectExecutionEngine(executionNode{DeviceType: "server"}, "", "", "", ""); got != "pi" {
		t.Fatalf("server built-in preference: %s", got)
	}
}

// Real PostgreSQL schema, HTTP router and WS interface; no model inference.
func TestNodeAgentWorkerDefaults(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for real PostgreSQL integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "node_agent_defaults_test_" + id()
	if _, err := admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrate(db); err != nil {
		t.Fatal(err)
	}
	catalog := filepath.Join(t.TempDir(), "models.json")
	if err := os.WriteFile(catalog, []byte(`{"providers":{"fixture":{"baseUrl":"http://127.0.0.1:19891/v1","api":"openai-completions","apiKey":"$TEST_KEY","models":[{"id":"model","name":"Test","reasoning":true},{"id":"second","name":"Other"}]}}}`), 0600); err != nil {
		t.Fatal(err)
	}
	user, subject, bot, project := id(), "routing-user", id(), id()
	const node = "desktop"
	const prefix = "/api/v1"
	a := &app{db: db, root: t.TempDir(), nodes: map[string]*nodeConn{}, gatewayIP: "127.0.0.1", issuer: "http://test.example"}
	t.Setenv("PI_MODELS_FILE", catalog)
	t.Setenv("PI_DEFAULT_MODEL", "fixture/model")
	t.Setenv("TEST_KEY", "test-key")
	startTestResource(t, a)
	if !a.llmReady() {
		t.Fatal("catalog fixture not configured")
	}
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", user, subject)
	exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,online,device_type) VALUES($1,'cloud',$2,'Cloud',true,'cloud')", user, subject)
	cloudAgent := id()
	exec(ctx, db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,is_builtin,auth_status,ready) VALUES($1,'cloud',$2,'pi','Pi',true,'authenticated',true)", user, cloudAgent)
	p := actor{UserID: user, Subject: subject, Expires: time.Now().Add(time.Hour)}
	header := func(op string) http.Header {
		h := http.Header{}
		for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": subject, "X-Gateway-Issuer": a.issuer, "X-User-Token-Expires-At": p.Expires.Format(time.RFC3339Nano)} {
			h.Set(k, v)
		}
		return h
	}
	h := a.handler()
	call := func(method, path, op, body string, status int) []byte {
		t.Helper()
		r := httptest.NewRequest(method, prefix+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:12345"
		r.Header = header(op)
		// A separate signed-in mobile client can change desktop/cloud Agent
		// defaults; the requested node need not be the calling device.
		if method == "PATCH" {
			r.Header.Set("X-Skiff-Node-Id", "phone")
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: expected %d got %d: %s", method, path, status, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	row := func(raw []byte) map[string]any {
		t.Helper()
		var v map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	list := func(raw []byte) []map[string]any {
		t.Helper()
		var v []map[string]any
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	agentsPath := "/nodes/desktop/agents"
	nodePath := "/nodes/desktop"
	// A legacy caller cannot claim built-in readiness on an offline device.
	call("POST", "/nodes/register-device", "registerDevice", `{"node_id":"desktop","name":"Test desktop","device_type":"desktop","supports_agents":true,"default_agent_auth_status":"authenticated"}`, 200)
	builtin := list(call("GET", agentsPath, "listNodeAgents", "", 200))[0]
	if builtin["ready"] != false || builtin["auth_status"] != "unauthenticated" || builtin["engine"] != "pi" {
		t.Fatalf("untrusted readiness: %+v", builtin)
	}
	builtinPath := agentsPath + "/" + builtin["id"].(string)
	exec(ctx, db, "INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Routing test')", user, project)
	exec(ctx, db, "INSERT INTO project_nodes VALUES($1,$2,$3)", user, project, node)
	exec(ctx, db, "INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Bot','file','avatar.webp')", user, bot)
	exec(ctx, db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", user, project, bot)
	a.ensureBotFiles(user, bot, "Bot", "persona", "test")
	if !exists(ctx, db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND default_engine=''", user, bot) {
		t.Fatal("new bot must inherit the node's engine")
	}
	server := httptest.NewServer(h)
	defer server.Close()
	connectAt := func(serverURL, nodeID string, engines ...string) *websocket.Conn {
		t.Helper()
		ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(serverURL, "http", "ws", 1)+"/ws/node", header("nodeSocket"))
		if err != nil {
			t.Fatal(err)
		}
		if err := ws.WriteJSON(protocol.Message{Type: "register", UserID: user, NodeID: nodeID, Name: "Test desktop", Engines: engines, DetectedEngines: func() *[]string {
			v := []string{}
			for _, e := range engines {
				if e != "pi" {
					v = append(v, e)
				}
			}
			return &v
		}(), Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage(`[]`)}}); err != nil {
			t.Fatal(err)
		}
		_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
		var m protocol.Message
		if err := ws.ReadJSON(&m); err != nil || m.Type != "registered" {
			t.Fatalf("WS register %+v %v", m, err)
		}
		return ws
	}
	connect := func(engines ...string) *websocket.Conn { return connectAt(server.URL, node, engines...) }
	ws := connect("pi", "codex")
	defer ws.Close()
	if !exists(ctx, db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine='pi' AND ready AND auth_status='authenticated'", user, node) {
		t.Fatal("connected built-in was not ready")
	}
	call("PATCH", builtinPath, "updateNodeAgent", `{"model":"fixture/model","thinking":"low"}`, 200)
	call("PATCH", builtinPath, "updateNodeAgent", `{"model":"not-managed"}`, 400)
	call("PATCH", builtinPath, "updateNodeAgent", `{"thinking":"invalid"}`, 400)
	call("PATCH", builtinPath, "updateNodeAgent", `{"model":"fixture/second","thinking":"high"}`, 400)
	for _, body := range []string{`{"name":"Rename"}`, `{"enabled":false}`, `{"engine":"codex"}`, `{"api_key":"invalid"}`} {
		call("PATCH", builtinPath, "updateNodeAgent", body, 409)
	}
	call("DELETE", builtinPath, "deleteNodeAgent", "", 409)
	call("PATCH", "/nodes/cloud/agents/"+cloudAgent, "updateNodeAgent", `{"model":"fixture/model","thinking":"medium"}`, 200)
	call("PATCH", "/nodes/cloud/agents/"+cloudAgent, "updateNodeAgent", `{"model":"not-managed"}`, 400)
	call("PATCH", "/nodes/cloud/agents/"+cloudAgent, "updateNodeAgent", `{"model":"fixture/second","thinking":"high"}`, 400)
	call("PATCH", "/nodes/cloud/agents/"+cloudAgent, "updateNodeAgent", `{"enabled":false}`, 409)
	cloudExternal := id()
	exec(ctx, db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled) VALUES($1,'cloud',$2,'zcode','ZCode',false)", user, cloudExternal)
	call("PATCH", "/nodes/cloud/agents/"+cloudExternal, "updateNodeAgent", `{"model":"cloud-custom","thinking":"max"}`, 409)
	call("PATCH", "/nodes/cloud", "updateNode", `{"default_worker_engine":"codex"}`, 400)
	call("PATCH", "/nodes/cloud", "updateNode", `{"default_worker_engine":"pi"}`, 200)
	routePath := "/bots/" + bot + "/execution-route"
	route := func(params string) executionRoute {
		t.Helper()
		var r executionRoute
		if !strings.Contains(params, "node_id=") {
			if params == "" {
				params = "?node_id=desktop"
			} else {
				params += "&node_id=desktop"
			}
		}
		must(json.Unmarshal(call("GET", routePath+params, "resolveExecutionRoute", "", 200), &r))
		return r
	}
	assertRoute := func(r executionRoute, status, engine, model, thinking string) {
		t.Helper()
		if r.Status != status || r.Engine != engine || r.Model != model || r.Thinking != thinking {
			t.Fatalf("route want status=%s engine=%s model=%s thinking=%s; got %+v", status, engine, model, thinking, r)
		}
	}
	assertRoute(route(""), "ready", "pi", "fixture/model", "low")
	call("PATCH", nodePath, "updateNode", `{"default_worker_engine":"codex"}`, 400)
	createCodex := func() string {
		t.Helper()
		a := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"codex","name":"Manual Codex","enabled":true,"model":"configured-model","thinking":"medium"}`, 201))
		if a["ready"] != true {
			t.Fatalf("codex not ready: %+v", a)
		}
		return agentsPath + "/" + a["id"].(string)
	}
	if result := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"claude","name":"Missing Claude"}`, 409)); result["code"] != "AGENT_NOT_INSTALLED" {
		t.Fatalf("wrong error: %v", result)
	}
	// Installation alone is not sufficient without a usable local login.
	exec(ctx, db, `UPDATE agent_nodes SET detected_engines=array_append(detected_engines,'agy'),agent_probes=agent_probes || '[{"engine":"agy","found":true,"runnable":false,"available":false,"status":"unavailable"}]'::jsonb WHERE user_id=$1 AND id=$2`, user, node)
	if result := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"agy","name":"Agy"}`, 409)); result["code"] != "AGENT_UNAVAILABLE" {
		t.Fatalf("wrong adapter error: %v", result)
	}
	codexPath := createCodex()
	// Modern runners can advertise changed readiness and per-model capability
	// lists without reconnecting, and the server broadcasts the new state.
	probeHeartbeat := func(available bool) {
		t.Helper()
		probes := []protocol.AgentProbeStatus{{Engine: "codex", Found: true, Runnable: available, Available: available, Version: "1.2.3", DefaultModel: "configured-model", DefaultThinking: "medium", Models: []protocol.AgentModelCapability{{ID: "configured-model", Name: "Configured model", IsDefault: true, SupportedThinkingLevels: []string{"medium", "high"}, DefaultThinking: "medium"}}}, {Engine: "agy", Found: true, Available: available, Runnable: available, DefaultModel: "gemini-4-neon", DefaultThinking: "high", Models: []protocol.AgentModelCapability{{ID: "gemini-4-neon", Name: "Gemini 4 Neon", SupportedThinkingLevels: []string{"low", "high"}, DefaultThinking: "high"}, {ID: "gemini-pro-orchestrator-high"}}}, {Engine: "claude"}, {Engine: "pi"}, {Engine: "zcode"}}
		if err := ws.WriteJSON(protocol.Message{Type: "heartbeat", AgentProbes: &probes}); err != nil {
			t.Fatal(err)
		}
		var message protocol.Message
		if err := ws.ReadJSON(&message); err != nil || message.Type != "heartbeat" {
			t.Fatalf("probe heartbeat: %+v %v", message, err)
		}
	}
	probeHeartbeat(false)
	if got := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"codex","enabled":true}`, 409)); got["code"] != "AGENT_UNAVAILABLE" {
		t.Fatalf("unavailable probe accepted: %+v", got)
	}
	if exists(ctx, db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine='codex' AND ready", user, node) {
		t.Fatal("lost login still ready")
	}
	probeHeartbeat(true)
	call("PATCH", codexPath, "updateNodeAgent", `{"thinking":"xhigh"}`, 400)
	if !exists(ctx, db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine='codex' AND ready", user, node) {
		t.Fatal("readiness did not recover")
	}
	setDefault := func(v string) map[string]any {
		t.Helper()
		return row(call("PATCH", nodePath, "updateNode", `{"default_worker_engine":`+v+`}`, 200))
	}
	// Exercise both legacy submissions and stored preferences in device reads
	// and routing against the new family catalogue.
	agy := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"agy","model":"gemini-4-neon-high"}`, 201))
	if agy["model"] != "gemini-4-neon" || agy["thinking"] != "high" {
		t.Fatal(agy)
	}
	agyID := agy["id"].(string)
	agyPath := agentsPath + "/" + agyID
	exec(ctx, db, "UPDATE node_agents SET model='gemini-4-neon-high',thinking='' WHERE user_id=$1 AND node_id=$2 AND id=$3", user, node, agyID)
	setDefault(`"agy"`)
	assertRoute(route(""), "ready", "agy", "gemini-4-neon", "high")
	for _, agent := range list(call("GET", agentsPath, "listNodeAgents", "", 200)) {
		if agent["id"] == agyID && (agent["model"] != "gemini-4-neon" || agent["thinking"] != "high") {
			t.Fatal(agent)
		}
	}
	for _, n := range list(call("GET", "/nodes", "listAgents", "", 200)) {
		if n["node_id"] != node {
			continue
		}
		for _, raw := range n["agents"].([]any) {
			agent := raw.(map[string]any)
			if agent["id"] == agyID && (agent["model"] != "gemini-4-neon" || agent["thinking"] != "high") {
				t.Fatal(agent)
			}
		}
	}
	call("PATCH", agyPath, "updateNodeAgent", `{"thinking":"max"}`, 400)
	call("PATCH", agyPath, "updateNodeAgent", `{"model":"gemini-pro-orchestrator-high","thinking":"high"}`, 400)
	call("PATCH", agyPath, "updateNodeAgent", `{"thinking":"low"}`, 200)
	assertRoute(route(""), "ready", "agy", "gemini-4-neon", "low")
	call("DELETE", agyPath, "deleteNodeAgent", "", 204)
	if got := setDefault(`"codex"`)["default_worker_engine"]; got != "codex" {
		t.Fatalf("PATCH node: %v", got)
	}
	assertRoute(route(""), "ready", "codex", "configured-model", "medium")
	// Both snapshot surfaces and the commit event include the same settings.
	assertSnapshot := func(nodes []map[string]any) {
		t.Helper()
		for _, n := range nodes {
			if n["node_id"] == node && n["default_worker_engine"] == "codex" {
				for _, agent := range n["agents"].([]any) {
					a := agent.(map[string]any)
					if a["engine"] == "codex" && a["model"] == "configured-model" && a["thinking"] == "medium" {
						return
					}
				}
			}
		}
		t.Fatalf("node/agent defaults missing: %+v", nodes)
	}
	assertSnapshot(list(call("GET", "/nodes", "listAgents", "", 200)))
	snapshot := row(call("GET", "/workspace", "workspaceSnapshot", "", 200))
	raw, _ := json.Marshal(snapshot["nodes"])
	assertSnapshot(list(raw))
	if !exists(ctx, db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='node.updated' AND resource_id=$2 AND payload->>'default_worker_engine'='codex'", user, node) {
		t.Fatal("default setting missing from committed event")
	}
	call("PATCH", codexPath, "updateNodeAgent", `{"enabled":false}`, 200)
	if !exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND default_worker_engine IS NULL", user, node) {
		t.Fatal("disable did not clear node preference")
	}
	assertRoute(route(""), "ready", "pi", "fixture/model", "low")
	call("PATCH", nodePath, "updateNode", `{"default_worker_engine":"codex"}`, 400)
	if a := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"codex","enabled":true}`, 200)); a["id"] != strings.TrimPrefix(codexPath, agentsPath+"/") || a["model"] != "configured-model" || a["thinking"] != "medium" || a["enabled"] != true {
		t.Fatalf("idempotent enable lost settings: %+v", a)
	}
	call("PATCH", codexPath, "updateNodeAgent", `{"model":"custom-model","thinking":"xhigh"}`, 200)
	call("PATCH", codexPath, "updateNodeAgent", `{"thinking":"max"}`, 400)
	assertRoute(route("?engine=codex"), "ready", "pi", "fixture/model", "low")
	setDefault(`"codex"`)
	assertRoute(route(""), "ready", "codex", "custom-model", "xhigh")
	if !exists(ctx, db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='node.agent.updated' AND resource_id=$2 AND payload->>'model'='custom-model' AND payload->>'thinking'='xhigh'", user, strings.TrimPrefix(codexPath, agentsPath+"/")) {
		t.Fatal("updated defaults missing from event")
	}
	call("DELETE", codexPath, "deleteNodeAgent", "", 204)
	assertRoute(route(""), "ready", "pi", "fixture/model", "low")
	if !exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND default_worker_engine IS NULL", user, node) {
		t.Fatal("delete did not clear node preference")
	}
	codexPath = createCodex()
	setDefault(`"codex"`)
	// Legacy Bot and turn configuration cannot override node defaults.
	exec(ctx, db, "UPDATE bots SET default_engine='pi',worker_model='fixture/second',worker_thinking='high' WHERE user_id=$1 AND id=$2", user, bot)
	assertRoute(route(""), "ready", "codex", "configured-model", "medium")
	assertRoute(route("?engine=codex&model=turn-model&thinking=xhigh"), "ready", "codex", "configured-model", "medium")
	exec(ctx, db, "UPDATE bots SET default_engine='',worker_model='',worker_thinking='' WHERE user_id=$1 AND id=$2", user, bot)
	// Actual wire job and worker row record the fully resolved model/thinking.
	call("PATCH", codexPath, "updateNodeAgent", `{"model":"configured-model","thinking":"high"}`, 200)
	workerPath := "/bots/" + bot + "/workers"
	readJob := func(conn *websocket.Conn) *protocol.Job {
		t.Helper()
		_ = conn.SetReadDeadline(time.Now().Add(5 * time.Second))
		var m protocol.Message
		if err := conn.ReadJSON(&m); err != nil || m.Type != "dispatch" || m.Job == nil {
			t.Fatalf("dispatch %+v %v", m, err)
		}
		return m.Job
	}
	assertJob := func(j *protocol.Job, engine, model, thinking string) {
		t.Helper()
		if j.Engine != engine || j.Model != model || j.Thinking != thinking {
			t.Fatalf("unexpected job: %+v", j)
		}
		if !exists(ctx, db, "SELECT 1 FROM workers WHERE user_id=$1 AND id=$2 AND engine=$3 AND model=$4 AND thinking=$5", user, j.ID, engine, model, thinking) {
			t.Fatal("worker row missing dispatch choices")
		}
	}
	call("POST", workerPath, "dispatchWorker", `{"task":"node defaults","node_id":"desktop"}`, 202)
	j := readJob(ws)
	assertJob(j, "codex", "configured-model", "high")
	call("POST", workerPath, "dispatchWorker", `{"task":"explicit override","node_id":"desktop","engine":"pi","model":"fixture/second","thinking":"max"}`, 202)
	assertJob(readJob(ws), "codex", "configured-model", "high")
	// A successful result remembers both node AND Agent; the same node's last
	// successful engine is used even when the node default is changed.
	if err := ws.WriteJSON(protocol.Message{Type: "result", WorkerID: j.ID, Status: "succeeded", Log: "fixture finished"}); err != nil {
		t.Fatal(err)
	}
	if err := ws.WriteJSON(protocol.Message{Type: "heartbeat"}); err != nil {
		t.Fatal(err)
	}
	var heartbeat protocol.Message
	if err := ws.ReadJSON(&heartbeat); err != nil || heartbeat.Type != "heartbeat" {
		t.Fatalf("heartbeat %+v %v", heartbeat, err)
	}
	queueEventually(t, func() bool {
		return exists(ctx, db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND last_node_id=$3 AND last_engine='codex'", user, bot, node)
	})
	memory, _ := os.ReadFile(filepath.Join(a.root, user, "bots", bot, "MEMORY.md"))
	if !strings.Contains(string(memory), node+"；Agent：codex") {
		t.Fatalf("missing memory: %s", memory)
	}
	setDefault("null")
	assertRoute(route(""), "ready", "pi", "fixture/model", "low")
	// Reconnect without Codex: remembered target never silently falls back.
	ws2 := connect("pi")
	defer ws2.Close()
	unavailable := route("")
	assertRoute(unavailable, "ready", "pi", "fixture/model", "low")
	// The unavailable default falls back to the ready built-in on the same node.
	exec(ctx, db, "UPDATE bots SET last_node_id=NULL,last_engine=NULL WHERE user_id=$1 AND id=$2", user, bot)
	setDefault(`"codex"`)
	assertRoute(route(""), "ready", "pi", "fixture/model", "low")
	call("POST", workerPath, "dispatchWorker", `{"task":"fallback to ready engine","node_id":"desktop"}`, 202)
	assertJob(readJob(ws2), "pi", "fixture/model", "low")
	var count int
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM workers WHERE user_id=$1", user).Scan(&count))
	if count != 3 {
		t.Fatalf("unexpected worker count %d", count)
	}
	// An existing confirmation uses the same ready fallback.
	sid := id()
	state, _ := json.Marshal(executionState{Task: "confirmed replacement", Route: executionRoute{Status: "ready", NodeID: node, NodeName: "Test desktop", Engine: "codex"}})
	exec(ctx, db, "INSERT INTO bot_sessions(id,user_id,bot_id,needs_you,execution_state) VALUES($1,$2,$3,true,$4)", sid, user, bot, string(state))
	confirmPath := "/sessions/" + sid + "/execution"
	call("POST", confirmPath, "confirmExecution", `{"confirm":true}`, 202)
	replacement := readJob(ws2)
	assertJob(replacement, "pi", "fixture/model", "low")
	if !exists(ctx, db, "SELECT 1 FROM bot_sessions s JOIN workers w ON w.session_id=s.id JOIN session_messages m ON m.id=w.message_id WHERE s.id=$1 AND w.id=$2 AND s.status='running' AND m.worker_ids->>0=w.id", sid, replacement.ID) {
		t.Fatal("local worker not linked to running session")
	}
	if err := ws2.WriteJSON(protocol.Message{Type: "result", WorkerID: replacement.ID, Status: "succeeded", Log: "fixture finished"}); err != nil {
		t.Fatal(err)
	}
	if err := ws2.WriteJSON(protocol.Message{Type: "heartbeat"}); err != nil {
		t.Fatal(err)
	}
	if err := ws2.ReadJSON(&heartbeat); err != nil || heartbeat.Type != "heartbeat" {
		t.Fatal(err)
	}
	queueEventually(t, func() bool {
		return exists(ctx, db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND last_engine='pi'", user, bot)
	})
	if !exists(ctx, db, "SELECT 1 FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id WHERE s.id=$1 AND s.status='idle' AND s.has_unread AND m.workers->0->>'status'='succeeded'", sid) {
		t.Fatal("local worker result not returned to session")
	}
	connectCloud, closeCloud := reauditSocket(t, a, p, "pi")
	cloudSocket := connectCloud("cloud")
	defer closeCloud(cloudSocket, "cloud")
	// Last successful choice is scoped to its node; cloud still uses its built-in.
	exec(ctx, db, "INSERT INTO project_nodes VALUES($1,$2,'cloud')", user, project)
	assertRoute(route("?node_id=cloud"), "ready", "pi", "fixture/model", "medium")
	call("PATCH", builtinPath, "updateNodeAgent", `{"model":null,"thinking":""}`, 200)
	assertRoute(route("?node_id=desktop&engine=pi"), "ready", "pi", "", "")
	// Even a correctly authenticated runner claiming the built-in adapter
	// cannot advertise it as ready when no managed provider is configured.
	noLLMApp := &app{resource: a.resource, db: db, root: a.root, nodes: map[string]*nodeConn{}, gatewayIP: a.gatewayIP, issuer: a.issuer}
	noLLMServer := httptest.NewServer(noLLMApp.handler())
	defer noLLMServer.Close()
	noLLMNode := connectAt(noLLMServer.URL, "desktop-no-llm", "pi", "codex")
	if !exists(ctx, db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='desktop-no-llm' AND engine='pi' AND NOT ready AND auth_status='unauthenticated'", user) {
		t.Fatal("unconfigured server reported managed Agent readiness")
	}
	noLLMNode.Close()
	defer noLLMNode.Close()
	ws2.Close()
	deadline := time.Now().Add(3 * time.Second)
	for !exists(ctx, db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine='pi' AND NOT ready", user, node) || !exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='desktop-no-llm' AND NOT online", user) {
		if time.Now().After(deadline) {
			t.Fatal("disconnect did not clear Agent readiness")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
