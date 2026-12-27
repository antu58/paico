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

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestWorkerEnginePriority(t *testing.T) {
	codex := "codex"
	node := executionNode{DefaultWorkerEngine: &codex, Engines: []string{"agy", "codex"}}
	if got := readyExecutionEngine(node); got != "codex" {
		t.Fatalf("node default: %s", got)
	}
	node.Engines = []string{"agy"}
	if got := readyExecutionEngine(node); got != "agy" {
		t.Fatalf("only ready engine: %s", got)
	}
	node.DefaultWorkerEngine = nil
	node.Engines = []string{"agy", "codex"}
	if got := readyExecutionEngine(node); got != "" {
		t.Fatalf("unexpected inferred default: %s", got)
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
	user, subject, bot := id(), "routing-user", id()
	const node = "desktop"
	const prefix = "/api/v1"
	a := &app{db: db, root: t.TempDir(), nodes: map[string]*nodeConn{}, gatewayIP: "127.0.0.1", issuer: "http://test.example"}
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", user, subject)
	exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,online,device_type) VALUES($1,'cloud',$2,'Cloud',true,'cloud')", user, subject)
	header := func(op string) http.Header {
		h := http.Header{}
		for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": subject, "X-Gateway-Issuer": a.issuer, "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339Nano)} {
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
	// A legacy caller cannot claim external CLI readiness on an offline device.
	call("POST", "/nodes/register-device", "registerDevice", `{"node_id":"desktop","name":"Test desktop","device_type":"desktop","supports_agents":true,"default_agent_auth_status":"authenticated"}`, 200)
	if len(list(call("GET", agentsPath, "listNodeAgents", "", 200))) != 0 {
		t.Fatal("unexpected agent")
	}
	seedTestHost(ctx, db, user)
	exec(ctx, db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Bot','file','avatar.webp')", user, bot)
	if !exists(ctx, db, `SELECT FROM (`+botSelect+`) b WHERE id=$2 AND NOT (to_jsonb(b) ?| ARRAY['project_id','group_id','role_kind','model','thinking','worker_model','worker_thinking','default_node_id','default_engine','is_protected'])`, user, bot) {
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
		if err := ws.WriteJSON(protocol.Message{Type: "register", NativeExecution: true, HostProtocol: 1, NodeVersion: currentTestNode, UserID: user, NodeID: nodeID, Name: "Test desktop", Engines: engines, DetectedEngines: func() *[]string {
			return &engines
		}(), Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage(`[]`)}}); err != nil {
			t.Fatal(err)
		}
		readHostRegistration(t, ws)
		return ws
	}
	connect := func(engines ...string) *websocket.Conn { return connectAt(server.URL, node, engines...) }
	empty := connect()
	if !exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND online AND NOT agent_probes @> '[{\"found\":true}]'", user, node) {
		t.Fatal("empty node not online")
	}
	empty.Close()
	ws := connect("gemini", "codex")
	defer ws.Close()
	call("POST", agentsPath, "createNodeAgent", `{"engine":"gemini","command":"not-allowed"}`, 400)
	gemini := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"gemini","command":"","model":"fixture/model","thinking":"low"}`, 201))
	if _, ok := gemini["command"]; ok {
		t.Fatal("obsolete command exposed")
	}
	geminiPath := agentsPath + "/" + gemini["id"].(string)
	call("PATCH", geminiPath, "updateNodeAgent", `{"command":"not-allowed"}`, 400)
	call("PATCH", geminiPath, "updateNodeAgent", `{"command":""}`, 200)
	cloudExternal := id()
	exec(ctx, db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled) VALUES($1,'cloud',$2,'zcode','ZCode',false)", user, cloudExternal)
	call("PATCH", "/nodes/cloud/agents/"+cloudExternal, "updateNodeAgent", `{"model":"cloud-custom","thinking":"max"}`, 409)
	call("PATCH", "/nodes/cloud", "updateNode", `{"default_worker_engine":"codex"}`, 409)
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
	assertRoute(route(""), "ready", "gemini", "fixture/model", "low")
	call("PATCH", nodePath, "updateNode", `{"default_worker_engine":"codex"}`, 400)
	createCodex := func(want int) string {
		t.Helper()
		a := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"codex","name":"Manual Codex","enabled":true,"model":"configured-model","thinking":"medium"}`, want))
		if a["ready"] != true {
			t.Fatalf("codex not ready: %+v", a)
		}
		return agentsPath + "/" + a["id"].(string)
	}
	if result := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"claude","name":"Missing Claude"}`, 409)); result["code"] != "AGENT_NOT_INSTALLED" {
		t.Fatalf("wrong error: %v", result)
	}
	// Installation alone is not sufficient without a usable local login.
	exec(ctx, db, `UPDATE agent_nodes SET agent_probes=agent_probes || '[{"engine":"agy","found":true,"runnable":false,"available":false,"status":"unavailable"}]'::jsonb WHERE user_id=$1 AND id=$2`, user, node)
	if result := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"agy","name":"Agy"}`, 409)); result["code"] != "AGENT_UNAVAILABLE" {
		t.Fatalf("wrong adapter error: %v", result)
	}
	codexPath := createCodex(201)
	// Without a pinned source disabling the legacy default leaves the sole ready engine.
	call("PATCH", nodePath, "updateNode", `{"default_worker_engine":"codex"}`, 200)
	call("PATCH", codexPath, "updateNodeAgent", `{"enabled":false}`, 200)
	assertRoute(route(""), "ready", "gemini", "fixture/model", "low")
	call("PATCH", codexPath, "updateNodeAgent", `{"enabled":true}`, 200)
	// Modern runners can advertise changed readiness and per-model capability
	// lists without reconnecting, and the server broadcasts the new state.
	probeHeartbeat := func(available bool) {
		t.Helper()
		probes := []protocol.AgentProbeStatus{{Engine: "codex", Found: true, Runnable: available, Available: available, Version: "1.2.3", DefaultModel: "configured-model", DefaultThinking: "medium", Models: []protocol.AgentModelCapability{{ID: "configured-model", Name: "Configured model", IsDefault: true, SupportedThinkingLevels: []string{"medium", "high", "max"}, DefaultThinking: "medium"}, {ID: "turn-model", SupportedThinkingLevels: []string{"xhigh"}}}}, {Engine: "agy", Found: true, Available: available, Runnable: available, DefaultModel: "gemini-4-neon", DefaultThinking: "high", Models: []protocol.AgentModelCapability{{ID: "gemini-4-neon", Name: "Gemini 4 Neon", SupportedThinkingLevels: []string{"low", "high"}, DefaultThinking: "high"}, {ID: "gemini-pro-orchestrator-high"}}}, {Engine: "claude"}, {Engine: "gemini", Found: true, Available: true, Runnable: true, Models: []protocol.AgentModelCapability{{ID: "fixture/model"}, {ID: "fixture/second"}}}, {Engine: "zcode"}}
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
	agy := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"agy","model":"gemini-4-neon-high"}`, 200))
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
	assertRoute(route(""), "agent_unavailable", "codex", "configured-model", "medium")
	if !exists(ctx, db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND default_worker_model->>'provider'='openai'", user, node) {
		t.Fatal("disabled source was forgotten")
	}
	call("PATCH", nodePath, "updateNode", `{"default_worker_engine":"codex"}`, 400)
	if a := row(call("POST", agentsPath, "createNodeAgent", `{"engine":"codex","enabled":true}`, 200)); a["id"] != strings.TrimPrefix(codexPath, agentsPath+"/") || a["model"] != "configured-model" || a["thinking"] != "medium" || a["enabled"] != true {
		t.Fatalf("idempotent enable lost settings: %+v", a)
	}
	call("PATCH", codexPath, "updateNodeAgent", `{"model":"custom-model","thinking":"xhigh"}`, 200)
	call("PATCH", codexPath, "updateNodeAgent", `{"thinking":"max"}`, 400)
	assertRoute(route("?engine=codex"), "ready", "codex", "configured-model", "medium")
	setDefault(`"codex"`)
	assertRoute(route(""), "ready", "codex", "configured-model", "medium")
	if !exists(ctx, db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='node.agent.updated' AND resource_id=$2 AND payload->>'model'='custom-model' AND payload->>'thinking'='xhigh'", user, strings.TrimPrefix(codexPath, agentsPath+"/")) {
		t.Fatal("updated defaults missing from event")
	}
	call("DELETE", codexPath, "deleteNodeAgent", "", 204)
	assertRoute(route(""), "agent_unavailable", "codex", "custom-model", "xhigh")
	if !exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND default_worker_engine IS NULL", user, node) {
		t.Fatal("delete did not clear node preference")
	}
	codexPath = createCodex(200)
	setDefault(`"codex"`)
	// A one-shot selection changes neither the device nor the Pai's chat.
	exec(ctx, db, "UPDATE bots SET chat_engine='gemini',chat_model='fixture/second',chat_thinking='high' WHERE user_id=$1 AND id=$2", user, bot)
	assertRoute(route(""), "ready", "codex", "configured-model", "medium")
	assertRoute(route("?engine=codex&model=turn-model&thinking=xhigh"), "ready", "codex", "turn-model", "xhigh")
	assertRoute(route(""), "ready", "codex", "configured-model", "medium")
	exec(ctx, db, "UPDATE bots SET chat_engine='',chat_model='',chat_thinking='' WHERE user_id=$1 AND id=$2", user, bot)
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
	for bad, want := range map[string]string{
		`"engine":"gemini","model":"fixture/second","thinking":"max"`: "THINKING_UNSUPPORTED",
		`"provider":"missing"`: "MODEL_UNAVAILABLE", `"model":"unknown"`: "MODEL_UNAVAILABLE",
		`"model":"turn-model","thinking":"max"`: "THINKING_UNSUPPORTED", `"engine":"claude"`: "AGENT_UNAVAILABLE",
	} {
		if got := row(call("POST", workerPath, "dispatchWorker", `{"task":"reject","node_id":"desktop",`+bad+`}`, 409)); got["code"] != want || got["failure"] == nil {
			t.Fatal(got)
		}
	}
	call("POST", workerPath, "dispatchWorker", `{"task":"complex","node_id":"desktop","thinking":"max"}`, 202)
	assertJob(readJob(ws), "codex", "configured-model", "max")
	call("POST", workerPath, "dispatchWorker", `{"task":"different","node_id":"desktop","model":"turn-model","thinking":"xhigh"}`, 202)
	assertJob(readJob(ws), "codex", "turn-model", "xhigh")
	call("POST", workerPath, "dispatchWorker", `{"task":"explicit override","node_id":"desktop","engine":"gemini","provider":"google","model":"fixture/second"}`, 202)
	assertJob(readJob(ws), "gemini", "fixture/second", "")
	call("POST", workerPath, "dispatchWorker", `{"task":"normal","node_id":"desktop"}`, 202)
	assertJob(readJob(ws), "codex", "configured-model", "high")
	assertJob(j, "codex", "configured-model", "high")
	// Remember the actual completed job, not a concurrent override.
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
	if _, err := os.Stat(filepath.Join(a.root, user, "bots", bot, "MEMORY.md")); !os.IsNotExist(err) {
		t.Fatal("Worker wrote memory in Core")
	}
	setDefault("null")
	assertRoute(route(""), "ready", "codex", "configured-model", "high")
	// Reconnect without Codex: remembered target never silently falls back.
	ws2 := connect("gemini")
	defer ws2.Close()
	unavailable := route("")
	assertRoute(unavailable, "agent_unavailable", "codex", "configured-model", "high")
	// Only a legacy engine preference without a pinned model may use the sole ready engine.
	setDefault("null")
	exec(ctx, db, "UPDATE bots SET last_node_id=NULL,last_engine=NULL WHERE user_id=$1 AND id=$2", user, bot)
	setDefault(`"codex"`)
	assertRoute(route(""), "ready", "gemini", "fixture/model", "low")
	call("POST", workerPath, "dispatchWorker", `{"task":"fallback to ready engine","node_id":"desktop"}`, 202)
	assertJob(readJob(ws2), "gemini", "fixture/model", "low")
	var count int
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM workers WHERE user_id=$1", user).Scan(&count))
	if count != 6 {
		t.Fatalf("unexpected worker count %d", count)
	}
	// An existing confirmation uses the same ready fallback.
	sid := id()
	state, _ := json.Marshal(executionState{Task: "confirmed replacement", Route: executionRoute{Status: "ready", NodeID: node, NodeName: "Test desktop", Engine: "codex"}})
	exec(ctx, db, "INSERT INTO bot_sessions(id,user_id,bot_id,needs_you) VALUES($1,$2,$3,true)", sid, user, bot)
	confirmPath := "/sessions/" + sid + "/execution"
	tx(ctx, db, func(t *sql.Tx) {
		task := a.insertTask(ctx, t, user, bot, sid, "doing", input{"title": mustJSON("replacement")})
		insertDecision(ctx, t, user, sid, "", task, id(), "", map[string]any{"kind": "execution-route"}, json.RawMessage(state), map[string]any{})
	})
	call("POST", confirmPath, "confirmExecution", decisionInput(db, sid, `{"confirm":true}`), 202)
	replacement := readJob(ws2)
	assertJob(replacement, "gemini", "fixture/model", "low")
	if !exists(ctx, db, "SELECT 1 FROM bot_sessions s JOIN workers w ON w.session_id=s.id JOIN session_messages m ON m.id=w.message_id WHERE s.id=$1 AND w.id=$2 AND s.status='running' AND EXISTS(SELECT FROM task_cards c WHERE c.origin_message_id=m.id AND c.id=w.id AND c.to_kind='device')", sid, replacement.ID) {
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
		return exists(ctx, db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND last_engine='gemini'", user, bot)
	})
	if !exists(ctx, db, "SELECT 1 FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id WHERE s.id=$1 AND s.status='idle' AND s.unread_count>0 AND EXISTS(SELECT FROM task_cards c WHERE c.origin_message_id=m.id AND c.status='done')", sid) {
		t.Fatal("local worker result not returned to session")
	}
	ws2.Close()
	deadline := time.Now().Add(3 * time.Second)
	for !exists(ctx, db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine='gemini' AND NOT ready", user, node) {
		if time.Now().After(deadline) {
			t.Fatal("disconnect did not clear Agent readiness")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
