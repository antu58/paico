package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func deviceWorkRequest(t *testing.T, a *app, p actor, method, path, op, body string, status int, overrides ...string) input {
	t.Helper()
	r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(body))
	r.RemoteAddr = a.gatewayIP + ":1234"
	for k, v := range map[string]string{
		"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1",
		"X-Gateway-Principal-Type": "user", "X-Gateway-Issuer": a.issuer, "X-User-Subject": p.Subject,
		"X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339Nano),
		"X-Gateway-Client-ID":     "skiff-client", "X-Identity-Credential-Type": "interactive", "X-Identity-Session-ID": "session",
	} {
		r.Header.Set(k, v)
	}
	for i := 0; i < len(overrides); i += 2 {
		r.Header.Set(overrides[i], overrides[i+1])
	}
	w := httptest.NewRecorder()
	a.toolTestHandler().ServeHTTP(w, r)
	var out input
	if w.Code != status || json.Unmarshal(w.Body.Bytes(), &out) != nil {
		t.Fatalf("%s %s got %d want %d: %s", method, path, w.Code, status, w.Body)
	}
	return out
}

func TestDeviceWorkOwner(t *testing.T) {
	a := platformTestApp(t)
	p, _ := reauditOwner(t, a)
	register := func(kind string) input {
		return deviceWorkRequest(t, a, p, "POST", "/nodes/register-device", "registerDevice", `{"node_id":"test-`+kind+`","name":"Desk","device_type":"`+kind+`","supports_file_transfer":true}`, 200)
	}
	set := func(node, body string, status int, headers ...string) input {
		return deviceWorkRequest(t, a, p, "PUT", "/nodes/"+node+"/accepting-work", "setDeviceWork", body, status, headers...)
	}
	const off = `{"accepting_work":false}`
	const on = `{"accepting_work":true}`
	for _, kind := range []string{"desktop", "server"} {
		node := "test-" + kind
		if !register(kind).yes("accepting_work") {
			t.Fatal("new device paused", node)
		}
		for _, body := range []string{off, on} {
			for _, h := range [][]string{{"X-User-Subject", "another"}, {"X-Gateway-Principal-Type", "bot"}, {"X-Gateway-Principal-Type", "worker"}, {"X-Gateway-Client-ID", "skiff-local-cli"}, {"X-Identity-Credential-Type", "pat"}, {"X-Identity-Session-ID", ""}, {"X-Gateway-Client-ID", ""}} {
				set(node, body, 403, h...)
			}
			if set(node, body, 200).yes("accepting_work") != (body == on) {
				t.Fatal(node)
			}
		}
		for _, bad := range []string{`{}`, `{"accepting_work":null}`, `{"accepting_work":"false"}`, `{"accepting_work":false,"alias":"bad"}`} {
			set(node, bad, 400)
		}
		events := func() int {
			var count int
			must(a.db.QueryRowContext(t.Context(), "SELECT count(*) FROM event_outbox WHERE user_id=$1 AND type='node.updated' AND resource_id=$2", p.UserID, node).Scan(&count))
			return count
		}
		before := events()
		set(node, off, 200)
		set(node, off, 200)
		if events() != before+1 {
			t.Fatal("expected exactly one state change event")
		}
		deviceWorkRequest(t, a, p, "POST", "/nodes/register-device", "registerDevice", `{"node_id":"`+node+`","device_type":"`+kind+`","name":"Desk","accepting_work":true}`, 403)
		if string(register(kind)["accepting_work"]) != "false" {
			t.Fatal("registration reset pause")
		}
		deviceWorkRequest(t, a, p, "PATCH", "/nodes/"+node, "updateNode", on, 403)
	}
	if register("ios")["accepting_work"] != nil {
		t.Fatal("phone toggle")
	}
	set("test-ios", off, 403)
	exec(t.Context(), a.db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'test-cloud',$2,'Cloud','cloud')`, p.UserID, p.Subject)
	set("test-cloud", off, 403)
	if deviceWorkRequest(t, a, p, "GET", "/nodes/test-cloud", "getNode", "", 200)["accepting_work"] != nil {
		t.Fatal("cloud toggle")
	}
	catalog, err := os.ReadFile("../runtime/bot-runtime/actions/catalog.json")
	if err != nil || strings.Contains(string(catalog), "accepting_work") || strings.Contains(string(catalog), "setDeviceWork") {
		t.Fatal("unexpected device control in tool catalog", err)
	}
}

func TestDeviceWorkPause(t *testing.T) {
	f := newCollaborationFixture(t)
	a, p := f.a, f.p
	connect, disconnect := reauditSocket(t, a, p, "codex")
	ws := connect("desk")
	defer func() { disconnect(ws, "desk") }()
	call := func(method, path, op, body string, status int) input {
		return deviceWorkRequest(t, a, p, method, path, op, body, status)
	}
	const path = "/nodes/desk"
	set := func(enabled string) {
		call("PUT", path+"/accepting-work", "setDeviceWork", `{"accepting_work":`+enabled+"} ", 200)
	}
	heartbeat := func() {
		must(ws.SetReadDeadline(time.Now().Add(5 * time.Second)))
		must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
		var m protocol.Message
		must(ws.ReadJSON(&m))
		if m.Type != "heartbeat" {
			t.Fatal("unexpected frame", m.Type)
		}
		row := call("GET", path, "getNode", "", 200)
		if !row.yes("online") || string(row["accepting_work"]) != "false" || row.yes("host_ready") {
			t.Fatal("wrong paused projection")
		}
	}
	exec(f.ctx, a.db, "UPDATE agent_nodes SET supports_terminal=true, supports_file_transfer=true WHERE user_id=$1 AND id='desk'", p.UserID)
	ticket := call("POST", path+"/session-ticket", "issueDeviceTicket", `{"kind":"terminal"}`, 201).str("ticket")
	transfer := call("POST", "/transfers", "createTransfer", `{"target_node_id":"desk","file_name":"f","file_size":0,"sha256":"`+digest("")+`"}`, 201).str("id")
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, "desk")]
	a.nodesMu.Unlock()
	s := &deviceSession{kind: "terminal", done: make(chan struct{})}
	if !n.addSession("test", s) {
		t.Fatal("session missing")
	}
	set("false")
	a.nodesMu.Lock()
	_, valid := a.deviceTickets[ticket]
	a.nodesMu.Unlock()
	if valid {
		t.Fatal("ticket survived pause")
	}
	select {
	case <-s.done:
	default:
		t.Fatal("session survived pause")
	}
	if msg := readAgentProbeFrame(t, ws); msg.Type != "transfer_signal" || msg.Signal == nil || msg.Signal.Type != "cancel" || msg.Transfer.ID != transfer {
		t.Fatal("transfer survived pause", msg.Type)
	}
	call("GET", "/transfers/"+transfer+"/signals", "listTransferSignals", "", 403)
	heartbeat()
	disconnect(ws, "desk")
	ws = connect("desk")
	heartbeat()
	exec(f.ctx, a.db, `UPDATE agent_nodes SET supports_terminal=true,supports_file_transfer=true,supports_remote_desktop=true,alias='Office' WHERE user_id=$1 AND id='desk'`, p.UserID)
	for _, c := range [][4]string{
		{"POST", path + "/session-ticket", "issueDeviceTicket", `{"kind":"terminal"}`},
		{"POST", path + "/session-ticket", "issueDeviceTicket", `{"kind":"desktop"}`},
		{"GET", path + "/secrets", "listNodeSecrets", ""},
		{"GET", path + "/tools", "listDeviceTools", ""},
		{"POST", path + "/probe-agents", "probeNodeAgents", "{}"},
		{"POST", path + "/update", "triggerNodeUpdate", "{}"},
		{"POST", "/transfers", "createTransfer", `{"target_node_id":"desk","file_name":"f","file_size":0,"sha256":"` + digest("") + `"}`},
	} {
		if out := call(c[0], c[1], c[2], c[3], 403); out.str("code") != "device_paused" || !strings.Contains(out.str("message"), "Office") {
			t.Fatal(c[2], string(mustJSON(out)))
		}
	}
	for _, enabled := range []bool{true, false} {
		f.tool(f.sender, "setDeviceWork", map[string]any{"node_id": "desk", "accepting_work": enabled}, 403)
	}
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerReconcile, Reconcile: []protocol.WorkerReconcileItem{{WorkerID: "missing"}}}))
	m, next := f.startOwnerTurn("run task")
	invoke := func(tool string, args any) protocol.ToolResultPayload {
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: tool, OperationID: digest(id()), Args: mustJSON(args)})))
		var out protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
		return out
	}
	args := map[string]string{"to": "device:desk", "description": "read probe"}
	out := invoke("dispatch_worker", args)
	if out.OK || out.Code != "device_paused" || !strings.Contains(string(out.Result), `"retryable":false`) || !strings.Contains(string(out.Result), "Office") || !strings.Contains(string(out.Result), "owner") && !strings.Contains(string(out.Result), "主人") {
		t.Fatal(out.Code, string(out.Result))
	}
	if out = invoke("setDeviceWork", map[string]any{"accepting_work": true}); out.OK {
		t.Fatal("granted toggle to tool")
	}
	heartbeat()
	f.fact("SELECT FROM agent_nodes WHERE user_id=$1 AND id='desk' AND NOT accepting_work AND NOT EXISTS(SELECT FROM workers WHERE node_id='desk')", p.UserID)
	set("true")
	if readAgentProbeFrame(t, ws).Type != protocol.HostSync {
		t.Fatal("missing host refresh")
	}
	if msg := readAgentProbeFrame(t, ws); msg.Type != protocol.WorkerReconcileResult || len(msg.Reconcile) != 1 || msg.Reconcile[0].Status != "drop" {
		t.Fatal("reconciliation did not resume", msg.Type)
	}
	call("POST", path+"/session-ticket", "issueDeviceTicket", `{"kind":"terminal"}`, 201)
	exec(f.ctx, a.db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,'desk',$2,'codex','Codex',true,true) ON CONFLICT(user_id,node_id,engine) DO UPDATE SET enabled=true,ready=true", p.UserID, id())
	if out = invoke("dispatch_worker", args); !out.OK {
		t.Fatal(out.Code, string(out.Result))
	}
	if readSharedDispatch(t, ws).Type != "dispatch" {
		t.Fatal("not resumed")
	}
}

func TestDeviceWorkFiles(t *testing.T) {
	f := syntheticResources(t)
	files := f.files("", "report.txt")
	set := func(node, enabled string) {
		deviceWorkRequest(t, f.a, f.p, "PUT", "/nodes/"+node+"/accepting-work", "setDeviceWork", `{"accepting_work":`+enabled+"}", 200)
	}
	read := func(status int) string {
		return callPlatform(t, f.a, "GET", resourceAPI+files.ID+"/files/"+files.Items[0].ID, "readMessageFile", "", false, status).Body.String()
	}
	original := read(200)
	set("source", "false")
	if got := read(403); !strings.Contains(got, "device_paused") || strings.Contains(got, original) {
		t.Fatal("preview available during pause")
	}
	f.action("files", map[string]any{"device": "source", "title": "read", "activity": f.activity, "paths": []string{f.path("source", "report.txt")}}, 403)
	f.action("transfer", map[string]any{"device": "source", "target": "target", "title": "copy", "activity": f.activity, "operation": "copy", "paths": []string{f.path("source", "report.txt")}}, 403)
	set("source", "true")
	if read(200) != original {
		t.Fatal("file changed on resume")
	}
	set("target", "false")
	f.action("transfer", map[string]any{"device": "source", "target": "target", "title": "copy", "activity": f.activity, "operation": "copy", "paths": []string{f.path("source", "report.txt")}}, 403)
	set("target", "true")
	f.files("copy", "report.txt")
}

func TestDeviceWorkServerHost(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("server work")
	switchWork := func(value string) {
		deviceWorkRequest(t, f.a, f.p, "PUT", "/nodes/fixture-host/accepting-work", "setDeviceWork", `{"accepting_work":`+value+"}", 200)
	}
	ready := func() *nodeConn {
		t.Helper()
		conn, code := f.a.prepareTarget(f.ctx, f.a.db, f.p, "fixture-host")
		if conn == nil || code != "" {
			t.Fatal("host unavailable", code)
		}
		return conn
	}
	before := ready()
	switchWork("false")
	assertNoMemoryRoutes(t, f.a, f.p, f.bots[0], id())
	if conn, code := f.a.prepareTarget(f.ctx, f.a.db, f.p, "fixture-host"); conn != nil || code != devicePausedCode {
		t.Fatal("accepted host request", code)
	}
	must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "list_tasks", OperationID: digest(id()), Args: mustJSON(map[string]any{})})))
	var result protocol.ToolResultPayload
	must(json.Unmarshal(next(protocol.HostToolResult).Payload, &result))
	if result.OK || result.Code != devicePausedCode || !strings.Contains(string(result.Result), `"retryable":false`) {
		t.Fatal("unexpected paused host tool result", result.Code)
	}
	switchWork("true")
	if ready() != before {
		t.Fatal("resume changed host connection")
	}
	assertNoMemoryRoutes(t, f.a, f.p, f.bots[0], id())
}
