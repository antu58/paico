package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

type agentProbeFixture struct {
	t       *testing.T
	a       *app
	p       actor
	h       http.Handler
	version protocol.NodeVersion
}

func newAgentProbeFixture(t *testing.T) *agentProbeFixture {
	t.Helper()
	a := platformTestApp(t)
	a.gatewayIP = "127.0.0.1"
	p := actor{UserID: id(), Subject: "agent-probe-owner", Expires: time.Now().Add(time.Hour)}
	exec(context.Background(), a.db, "INSERT INTO users(id,subject) VALUES($1,$2)", p.UserID, p.Subject)
	return &agentProbeFixture{t: t, a: a, p: p, h: a.handler(), version: currentTestNode}
}

func (f *agentProbeFixture) headers(subject, op string) http.Header {
	h := http.Header{}
	for k, v := range map[string]string{
		"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true",
		"X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": subject,
		"X-Gateway-Issuer": f.a.issuer, "X-User-Token-Expires-At": f.p.Expires.Format(time.RFC3339Nano),
	} {
		h.Set(k, v)
	}
	return h
}

func (f *agentProbeFixture) call(subject, method, path, op, body string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	r.RemoteAddr = "127.0.0.1:12345"
	r.Header = f.headers(subject, op)
	r.Header.Set("X-Skiff-Node-Id", "phone")
	w := httptest.NewRecorder()
	f.h.ServeHTTP(w, r)
	return w
}

func (f *agentProbeFixture) connect(node string, supported bool, engines []string, detected *[]string, probes *[]protocol.AgentProbeStatus, tools ...protocol.DeviceTool) *websocket.Conn {
	f.t.Helper()
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		f.h.ServeHTTP(w, r)
	}))
	f.t.Cleanup(srv.Close)
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1)+"/ws/node", f.headers(f.p.Subject, "nodeSocket"))
	if err != nil {
		f.t.Fatal(err)
	}
	f.t.Cleanup(func() {
		_ = ws.Close()
		<-done
	})
	must(ws.WriteJSON(protocol.Message{Type: "register", NativeExecution: true, HostProtocol: 1, NodeVersion: f.version, NodeID: node, UserID: f.p.UserID, Name: node,
		Engines: engines, DetectedEngines: detected, AgentProbes: probes, ProbeAgentsSupported: supported, ManagedCLISupported: supported, RegisterModels: supported, Tools: tools,
		Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
	readHostRegistration(f.t, ws)
	return ws
}

func readHostRegistration(t *testing.T, ws *websocket.Conn) protocol.Message {
	t.Helper()
	m := readAgentProbeFrame(t, ws)
	if m.Type != "registered" || m.HostProtocol != 1 || readAgentProbeFrame(t, ws).Type != protocol.HostSync {
		t.Fatal("expected Host v1 registration and sync")
	}
	return m
}

func readAgentProbeFrame(t *testing.T, ws *websocket.Conn) protocol.Message {
	t.Helper()
	must(ws.SetReadDeadline(time.Now().Add(5 * time.Second)))
	var m protocol.Message
	if err := ws.ReadJSON(&m); err != nil {
		t.Fatal(err)
	}
	return m
}

func assertProbeHTTP(t *testing.T, w *httptest.ResponseRecorder, status int, code string) {
	t.Helper()
	if w.Code != status {
		t.Fatalf("expected HTTP %d, got %d: %s", status, w.Code, w.Body)
	}
	if code != "" {
		v := platformObject(t, w)
		if v["code"] != code {
			t.Fatalf("expected error %s: %v", code, v)
		}
	}
}

func (f *agentProbeFixture) enable(node, engine string, status int) map[string]any {
	f.t.Helper()
	w := f.call(f.p.Subject, "POST", "/nodes/"+node+"/agents", "createNodeAgent", `{"engine":"`+engine+`","enabled":true}`)
	assertProbeHTTP(f.t, w, status, "")
	got := platformObject(f.t, w)
	if got["enabled"] != true || got["ready"] != true {
		f.t.Fatalf("remote enable did not immediately become ready: %v", got)
	}
	return got
}

func TestManagedToolboxExpansion(t *testing.T) {
	f := newAgentProbeFixture(t)
	names := []string{"pi-agent", "opencode", "qwen", "kimi"}
	var probes []protocol.AgentProbeStatus
	for _, name := range names {
		probes = append(probes, protocol.AgentProbeStatus{Engine: name, Managed: true, Found: true, Available: true, Runnable: true, Status: "ready", Version: "1.11.0", SupportsChat: name == "pi-agent"})
	}
	f.connect("desktop", true, nil, &names, &probes)
	for _, name := range names {
		f.enable("desktop", name, 200)
		w := f.call(f.p.Subject, "PATCH", "/nodes/desktop", "updateNode", `{"default_worker_engine":"`+name+`"}`)
		assertProbeHTTP(t, w, 200, "")
	}
}

func TestDeviceOnlineWithoutCLI(t *testing.T) {
	f := newAgentProbeFixture(t)
	probes := []protocol.AgentProbeStatus{}
	for _, name := range protocol.ExternalEngines() {
		probes = append(probes, protocol.AgentProbeStatus{Engine: name, Status: "not_installed"})
	}
	f.connect("bare-device", true, []string{}, &[]string{}, &probes)
	if !exists(context.Background(), f.a.db, `SELECT 1 FROM agent_nodes n
		WHERE user_id=$1 AND id='bare-device' AND online AND supports_agents
		AND default_worker_engine IS NULL AND NOT agent_probes @> '[{"found":true}]'
		AND NOT EXISTS(SELECT 1 FROM node_agents WHERE user_id=n.user_id AND node_id=n.id)`, f.p.UserID) {
		t.Fatal("a device without installed CLIs must stay online without a synthetic agent")
	}
	w := f.call(f.p.Subject, "POST", "/nodes/bare-device/agents", "createNodeAgent", `{"engine":"codex","enabled":true}`)
	assertProbeHTTP(t, w, 409, "")
}

func TestRemoteEnableDiscoveredAgentAndDispatch(t *testing.T) {
	f := newAgentProbeFixture(t)
	ctx := context.Background()
	probes := []protocol.AgentProbeStatus{{Engine: "codex", Found: true, Runnable: true, Available: true}}
	ws := f.connect("desktop", true, []string{"claude"}, &[]string{"codex"}, &probes)
	// Simulate the startup advertisement being the only in-memory
	// capability: the current persisted discovery is still authoritative.
	f.a.nodesMu.Lock()
	n := f.a.nodes[nodeKey(f.p.UserID, "desktop")]
	if !n.engines["codex"] {
		f.a.nodesMu.Unlock()
		t.Fatal("register did not incorporate discovered external capability")
	}
	n.engines = map[string]bool{"claude": true}
	f.a.nodesMu.Unlock()
	// No local enable or subsequent heartbeat is necessary.
	f.enable("desktop", "codex", 200)
	w := f.call(f.p.Subject, "PATCH", "/nodes/desktop", "updateNode", `{"default_worker_engine":"codex"}`)
	assertProbeHTTP(t, w, 200, "")
	bot := id()
	seedTestHost(ctx, f.a.db, f.p.UserID)
	exec(ctx, f.a.db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Bot','file','avatar.webp')", f.p.UserID, bot)
	w = f.call(f.p.Subject, "POST", "/bots/"+bot+"/workers", "dispatchWorker", `{"task":"test immediate dispatch","node_id":"desktop"}`)
	assertProbeHTTP(t, w, 202, "")
	m := readAgentProbeFrame(t, ws)
	if m.Type != "dispatch" || m.Job == nil || m.Job.Engine != "codex" || m.Job.NodeID != "desktop" {
		t.Fatalf("expected immediate Codex dispatch: %+v", m)
	}
	if !exists(ctx, f.a.db, "SELECT 1 FROM workers WHERE user_id=$1 AND id=$2 AND engine='codex'", f.p.UserID, m.Job.ID) {
		t.Fatal("worker not persisted")
	}
	assertProbeHTTP(t, f.call(f.p.Subject, "POST", "/nodes/desktop/cli/codex", "manageNodeCLI", `{"action":"uninstall"}`), 409, "ACTIVE_WORKERS_EXIST")

	// Older devices may only report the discovered installation names.
	legacy := f.connect("legacy", false, []string{"claude"}, &[]string{"codex", "agy"}, nil)
	f.enable("legacy", "codex", 201)
	w = f.call(f.p.Subject, "POST", "/nodes/legacy/agents", "createNodeAgent", `{"engine":"agy"}`)
	assertProbeHTTP(t, w, 409, "AGENT_UNAVAILABLE")
	must(legacy.WriteJSON(protocol.Message{Type: "heartbeat", DetectedEngines: &[]string{"claude"}}))
	if m := readAgentProbeFrame(t, legacy); m.Type != "heartbeat" {
		t.Fatal(m)
	}
	if exists(ctx, f.a.db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='legacy' AND engine='codex' AND ready", f.p.UserID) {
		t.Fatal("lost legacy discovery still ready")
	}
	f.enable("legacy", "claude", 201)
	f.connect("reported", false, []string{"claude", "zcode"}, nil, nil)
	f.enable("reported", "zcode", 201)
}

func TestManageNodeCLI(t *testing.T) {
	f := newAgentProbeFixture(t)
	ctx, user := context.Background(), f.p.UserID
	probes := []protocol.AgentProbeStatus{{Engine: "codex", Managed: true, Status: "not_installed"}}
	ws := f.connect("desktop", true, nil, &[]string{}, &probes)
	f.connect("old", false, nil, nil, nil)
	exec(ctx, f.a.db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_agents) VALUES
 ($1,'offline',$2,'Offline','server',true),($1,'wrong','someone','Wrong','desktop',true)`, user, f.p.Subject)
	post := func(node, tool, body string) *httptest.ResponseRecorder {
		return f.call(f.p.Subject, "POST", "/nodes/"+node+"/cli/"+tool, "manageNodeCLI", body)
	}
	for _, tc := range []struct {
		node, tool, body string
		status           int
	}{
		{"cloud", "codex", `{"action":"install"}`, 404}, {"wrong", "codex", `{"action":"install"}`, 403},
		{"old", "codex", `{"action":"install"}`, 409}, {"offline", "codex", `{"action":"install"}`, 409},
		{"desktop", "other", `{"action":"install"}`, 400}, {"desktop", "codex", `{"action":"shell"}`, 400},
		{"desktop", "codex", `{"action":"install","url":"https://example.org"}`, 400},
		{"desktop", "codex", `{"action":"install","script":"true"}`, 400},
	} {
		assertProbeHTTP(t, post(tc.node, tc.tool, tc.body), tc.status, "")
	}
	exec(ctx, f.a.db, "UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='desktop'", user)
	assertProbeHTTP(t, post("desktop", "codex", `{"action":"logout"}`), 409, "")
	probes[0] = protocol.AgentProbeStatus{Engine: "codex", Version: "0.180.0", Managed: true, Found: true, Available: true, Runnable: true, Status: "ready"}
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", AgentProbes: &probes, DetectedEngines: &[]string{"codex"}}))
	if readAgentProbeFrame(t, ws).Type != "heartbeat" {
		t.Fatal("ready heartbeat rejected")
	}
	for _, action := range []string{"install", "cancel", "update", "logout", "uninstall"} {
		done := make(chan *httptest.ResponseRecorder, 1)
		go func() { done <- post("desktop", "codex", `{"action":"`+action+`"}`) }()
		m := readAgentProbeFrame(t, ws)
		if m.Type != protocol.ManageCLI || m.Status != action || m.Tool != "codex" || !validID.MatchString(m.RequestID) || m.Path != "" {
			t.Fatal(m)
		}
		must(ws.WriteJSON(protocol.Message{Type: protocol.ManageCLIResult, RequestID: m.RequestID}))
		assertProbeHTTP(t, <-done, 202, "")
	}
	probes[0].Progress = &protocol.CLIProgress{Action: "install", Bytes: 25, Total: 100}
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", AgentProbes: &probes, DetectedEngines: &[]string{}}))
	if readAgentProbeFrame(t, ws).Type != "heartbeat" {
		t.Fatal("heartbeat rejected")
	}
	res := f.call(f.p.Subject, "GET", "/nodes/desktop/cli/codex", "getNodeCLI", "")
	assertProbeHTTP(t, res, 200, "")
	if !strings.Contains(res.Body.String(), `"bytes":25`) {
		t.Fatal("missing progress")
	}
	// A confirmed uninstall also leaves the selection visible for recovery.
	if !exists(ctx, f.a.db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='desktop' AND default_worker_engine='codex'", user) {
		t.Fatal("cleared default before removal")
	}
	probes[0] = protocol.AgentProbeStatus{Engine: "codex", Managed: true, Status: "not_installed"}
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", AgentProbes: &probes}))
	if readAgentProbeFrame(t, ws).Type != "heartbeat" || !exists(ctx, f.a.db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id='desktop' AND default_worker_engine='codex'", user) {
		t.Fatal("lost default on confirmed removal")
	}
}

func TestManagedProbeSanitization(t *testing.T) {
	for _, code := range []string{"self_test_timeout", "self_test_exit", "self_test_missing", "self_test_denied", "self_test_launch", "self_test_output", "self_test_mismatch", "self_test_/private"} {
		p := cleanAgentProbe(protocol.AgentProbeStatus{Managed: true, Engine: "codex", Reason: code, Progress: &protocol.CLIProgress{Action: "install", Error: code}})
		if strings.Contains(code, "private") {
			if p.Reason != "" || p.Progress.Error != "storage" {
				t.Fatal(p)
			}
		} else if p.Reason != code || p.Progress.Error != code {
			t.Fatal(code, p)
		}
	}
	for _, status := range []string{"needs_login", "update_required", "ready", "update_available", "unavailable"} {
		p := cleanAgentProbe(protocol.AgentProbeStatus{Managed: true, Engine: "codex", Found: true, Available: true, Runnable: true, Status: status, Version: "1.0.0", LatestVersion: "/private", Reason: "/private", Progress: &protocol.CLIProgress{Action: "install", Error: "/private"}})
		if p.Available != (status == "ready" || status == "update_available") || p.Runnable != p.Available || p.Status != status || strings.Contains(probeJSON([]protocol.AgentProbeStatus{p}), "private") {
			t.Fatal(p)
		}
	}
}

func TestRemoteAgentProbeRPC(t *testing.T) {
	f := newAgentProbeFixture(t)
	ctx := context.Background()
	user := f.p.UserID
	initial := []protocol.AgentProbeStatus{{Engine: "codex", Found: true, Available: true}, {Engine: "agy", Found: true, Runnable: true}}
	ws := f.connect("desktop", true, []string{"claude"}, &[]string{"codex", "agy"}, &initial)
	old := f.connect("old", false, []string{"claude"}, nil, nil)
	codex := f.enable("desktop", "codex", 200)["id"].(string)
	w := f.call(f.p.Subject, "POST", "/nodes/desktop/agents", "createNodeAgent", `{"engine":"agy","enabled":false}`)
	assertProbeHTTP(t, w, 200, "")

	exec(ctx, f.a.db, `INSERT INTO users(id,subject) VALUES($1,'other-owner')`, id())
	exec(ctx, f.a.db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_agents) VALUES
		($1,'offline',$2,'Offline','server',true),($1,'cloud',$2,'Cloud','cloud',true),
		($1,'phone',$2,'Phone','ios',false),($1,'wrong-owner','other-owner','Other','desktop',true)`, user, f.p.Subject)
	probe := func(subject, node string) *httptest.ResponseRecorder {
		return f.call(subject, "POST", "/nodes/"+node+"/probe-agents", "probeNodeAgents", "")
	}
	for _, tc := range []struct {
		sub, node, code string
		status          int
	}{
		{f.p.Subject, "missing", "", 404},
		{"other-owner", "desktop", "", 404},
		{f.p.Subject, "wrong-owner", "", 403},
		{f.p.Subject, "cloud", "HOST_MANAGED", 409},
		{f.p.Subject, "offline", "AGENT_PROBE_OFFLINE", 409},
		{f.p.Subject, "old", "AGENT_PROBE_UNSUPPORTED", 409},
		{f.p.Subject, "phone", "AGENT_PROBE_UNAVAILABLE", 409},
	} {
		assertProbeHTTP(t, probe(tc.sub, tc.node), tc.status, tc.code)
	}
	must(old.WriteJSON(protocol.Message{Type: "heartbeat"}))
	if m := readAgentProbeFrame(t, old); m.Type != "heartbeat" {
		t.Fatalf("unsupported device received remote scan: %+v", m)
	}

	start := func() (<-chan *httptest.ResponseRecorder, protocol.Message) {
		t.Helper()
		ch := make(chan *httptest.ResponseRecorder, 1)
		go func() { ch <- probe(f.p.Subject, "desktop") }()
		m := readAgentProbeFrame(t, ws)
		if m.Type != protocol.ProbeAgentsRequest || !validID.MatchString(m.RequestID) {
			t.Fatalf("invalid scan request %+v", m)
		}
		return ch, m
	}
	finish := func(ch <-chan *httptest.ResponseRecorder, status int, code string) *httptest.ResponseRecorder {
		t.Helper()
		select {
		case w := <-ch:
			assertProbeHTTP(t, w, status, code)
			return w
		case <-time.After(agentProbeTimeout + 3*time.Second):
			t.Fatal("RPC failed to return within deadline")
			return nil
		}
	}
	// Confirm private fields are discarded before the REST response and DB.
	var cursor int64
	must(f.a.db.QueryRow("SELECT COALESCE(max(event_id),0) FROM event_outbox").Scan(&cursor))
	result, req := start()
	must(ws.WriteJSON(map[string]any{
		"type": protocol.ProbeAgentsResult, "request_id": req.RequestID, "path": "/private/root",
		"detected_engines": []string{"claude", "agy"},
		"agent_probes": []map[string]any{
			{"engine": "claude", "found": true, "runnable": true, "path": "/private/bin/claude", "reason": "/private/config", "version": "cli 1.2.3 /private"},
			{"engine": "codex", "found": true, "available": false},
			{"engine": "agy", "found": true, "available": true},
		},
	}))
	w = finish(result, 200, "")
	var got struct {
		NodeID string                      `json:"node_id"`
		Probes []protocol.AgentProbeStatus `json:"agent_probes"`
	}
	must(json.Unmarshal(w.Body.Bytes(), &got))
	if got.NodeID != "desktop" || len(got.Probes) != 3 || !got.Probes[0].Available || got.Probes[0].Version != "1.2.3" || strings.Contains(w.Body.String(), "private") || strings.Contains(w.Body.String(), `"path"`) {
		t.Fatalf("unexpected cleaned response: %s", w.Body)
	}
	var raw string
	must(f.a.db.QueryRow("SELECT agent_probes::text FROM agent_nodes WHERE user_id=$1 AND id='desktop'", user).Scan(&raw))
	if strings.Contains(raw, "private") || strings.Contains(raw, `"path"`) || !exists(ctx, f.a.db, `SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='desktop' AND agent_probes @> '[{"engine":"claude","found":true},{"engine":"agy","found":true},{"engine":"codex","found":true}]' AND NOT agent_probes @> '[{"engine":"gemini","found":true}]'`, user) {
		t.Fatalf("unexpected persisted probes: %s", raw)
	}
	if !exists(ctx, f.a.db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND id=$2 AND enabled AND NOT ready", user, codex) ||
		!exists(ctx, f.a.db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='desktop' AND engine='agy' AND NOT enabled AND NOT ready", user) {
		t.Fatal("scan changed enable switches, or did not clear unavailable Codex")
	}
	if !exists(ctx, f.a.db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='node.updated' AND resource_id='desktop' AND event_id>$2", user, cursor) ||
		!exists(ctx, f.a.db, "SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='node.agent.updated' AND resource_id=$2 AND payload->>'ready'='false' AND event_id>$3", user, codex, cursor) {
		t.Fatal("scan changes not emitted through the outbox")
	}
	f.enable("desktop", "claude", 200)

	for _, tc := range []struct {
		err, code string
		status    int
	}{
		{protocol.AgentProbeBusy, "AGENT_PROBE_BUSY", 409},
		{protocol.AgentProbeTimeout, "AGENT_PROBE_TIMEOUT", 504},
		{protocol.AgentProbeUnavailable, "AGENT_PROBE_UNAVAILABLE", 502},
		{"arbitrary /private error", "AGENT_PROBE_UNAVAILABLE", 502},
		{"", "AGENT_PROBE_UNAVAILABLE", 502}, // malformed success
	} {
		result, req := start()
		must(ws.WriteJSON(protocol.Message{Type: protocol.ProbeAgentsResult, RequestID: req.RequestID, Error: tc.err}))
		finish(result, tc.status, tc.code)
	}

	result, req = start()
	// A result with no waiter must not update the database.
	must(ws.WriteJSON(protocol.Message{Type: protocol.ProbeAgentsResult, RequestID: id(), DetectedEngines: &[]string{}, AgentProbes: &[]protocol.AgentProbeStatus{}}))
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
	if m := readAgentProbeFrame(t, ws); m.Type != "heartbeat" {
		t.Fatal(m)
	}
	if !exists(ctx, f.a.db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='desktop' AND engine='claude' AND ready", user) {
		t.Fatal("unmatched reply changed readiness")
	}
	started := time.Now()
	finish(result, 504, "AGENT_PROBE_TIMEOUT")
	if elapsed := time.Since(started); elapsed < agentProbeTimeout-2*time.Second {
		t.Fatalf("timeout fired early: %v", elapsed)
	}
	// A delayed success must not overwrite a subsequent heartbeat.
	must(ws.WriteJSON(protocol.Message{Type: protocol.ProbeAgentsResult, RequestID: req.RequestID, DetectedEngines: &[]string{}, AgentProbes: &[]protocol.AgentProbeStatus{}}))
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
	if m := readAgentProbeFrame(t, ws); m.Type != "heartbeat" {
		t.Fatal(m)
	}
	if !exists(ctx, f.a.db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='desktop' AND engine='claude' AND ready", user) {
		t.Fatal("late reply changed readiness")
	}

	// Recovery and explicit empty results replace readiness without a restart.
	result, req = start()
	must(ws.WriteJSON(protocol.Message{Type: protocol.ProbeAgentsResult, RequestID: req.RequestID, DetectedEngines: &[]string{"codex"}, AgentProbes: &[]protocol.AgentProbeStatus{{Engine: "codex", Found: true, Runnable: true}}}))
	finish(result, 200, "")
	if !exists(ctx, f.a.db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND id=$2 AND ready", user, codex) {
		t.Fatal("scan did not recover existing enabled Codex")
	}
	result, req = start()
	must(ws.WriteJSON(protocol.Message{Type: protocol.ProbeAgentsResult, RequestID: req.RequestID, DetectedEngines: &[]string{}, AgentProbes: &[]protocol.AgentProbeStatus{}}))
	w = finish(result, 200, "")
	if !strings.Contains(w.Body.String(), `"agent_probes":[]`) || !exists(ctx, f.a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='desktop' AND agent_probes='[]'::jsonb", user) ||
		exists(ctx, f.a.db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='desktop' AND ready", user) {
		t.Fatalf("empty scan did not clear external readiness: %s", w.Body)
	}
	// Reconnect fences the old waiter. Even a replay of its exact request
	// ID on the replacement connection cannot overwrite its registration.
	result, req = start()
	replacement := f.connect("desktop", true, []string{"claude"}, &[]string{"codex"}, &initial)
	finish(result, 409, "AGENT_PROBE_OFFLINE")
	must(replacement.WriteJSON(protocol.Message{Type: protocol.ProbeAgentsResult, RequestID: req.RequestID, DetectedEngines: &[]string{}, AgentProbes: &[]protocol.AgentProbeStatus{}}))
	must(replacement.WriteJSON(protocol.Message{Type: "heartbeat"}))
	if m := readAgentProbeFrame(t, replacement); m.Type != "heartbeat" {
		t.Fatal(m)
	}
	if !exists(ctx, f.a.db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND id=$2 AND ready", user, codex) {
		t.Fatal("old request replay changed replacement readiness")
	}
	ws = replacement
	result, _ = start()
	_ = ws.Close()
	finish(result, 409, "AGENT_PROBE_OFFLINE")
}
