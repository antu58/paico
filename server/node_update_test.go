package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

var currentTestNode = protocol.NodeVersion{ClientVersion: recommendedNodeVersion, ProtocolVersion: protocol.NodeProtocol, BuildNumber: 1}

func TestNodeVersionGate(t *testing.T) {
	for _, tc := range []struct {
		version  string
		protocol int
		want     string
	}{
		{"", 0, "update_required"}, {"1.0.2", 0, "update_required"}, {"1.0.0", 1, "update_required"}, {"1.0.1", 1, "update_available"}, {"1.0.2", 1, "compatible"}, {"1.0.10", 1, "compatible"}, {"1.0.2x", 1, "update_required"},
	} {
		got := versionSnapshot(protocol.NodeVersion{ClientVersion: tc.version, ProtocolVersion: tc.protocol, SelfUpdate: true}, "server").(string)
		if !strings.Contains(got, tc.want) || strings.Contains(got, "self_update") {
			t.Fatal(got)
		}
	}
	if versionSnapshot(protocol.NodeVersion{}, "cloud") != nil {
		t.Fatal("cloud must follow Core")
	}
}

func TestNodeUpdateHTTP(t *testing.T) {
	f := newAgentProbeFixture(t)
	ctx, db, owner := context.Background(), f.a.db, f.p.Subject
	f.connect("legacy", false, nil, nil, nil)
	f.version.SelfUpdate = true
	ws := f.connect("desk", false, nil, nil, nil)
	exec(ctx, db, `INSERT INTO users(id,subject) VALUES($1,'other')`, id())
	exec(ctx, db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES
		($1,'offline',$2,'Offline','desktop'),($1,'foreign','other','Foreign','desktop')`, f.p.UserID, owner)
	post := func(subject, node, body string) *httptest.ResponseRecorder {
		return f.call(subject, "POST", "/nodes/"+node+"/update", "triggerNodeUpdate", body)
	}
	assertProbeHTTP(t, post("", "desk", "{}"), 401, "")
	assertProbeHTTP(t, post("other", "desk", "{}"), 404, "")
	for _, node := range []string{"missing", "foreign"} {
		assertProbeHTTP(t, post(owner, node, "{}"), 404, "")
	}
	for _, node := range []string{"offline", "legacy"} {
		assertProbeHTTP(t, post(owner, node, "{}"), 409, "")
	}
	assertProbeHTTP(t, f.call(owner, "POST", "/nodes/desk/update?version=1", "triggerNodeUpdate", ""), 400, "")
	for _, body := range []string{
		`{"url":"https://example.org"}`, `{"version":"1.2.3"}`, `{"command":"run"}`, `{"auto_update":true}`, `{"other":null}`,
		`null`, `[]`, `{`, `{} {}`, `{}x`, " ", "{}" + strings.Repeat(" ", 256),
	} {
		assertProbeHTTP(t, post(owner, "desk", body), 400, "")
	}

	responses := make(chan *httptest.ResponseRecorder, 2)
	for range 2 {
		go func() { responses <- post(owner, "desk", "{}") }()
	}
	accepted, conflict := <-responses, <-responses
	if accepted.Code == 409 {
		accepted, conflict = conflict, accepted
	}
	assertProbeHTTP(t, conflict, 409, "")
	if got := platformObject(t, conflict); len(got) != 1 || got["error"] != "device already updating" {
		t.Fatal(got)
	}
	check := func(w *httptest.ResponseRecorder) {
		t.Helper()
		assertProbeHTTP(t, w, 202, "")
		if got := platformObject(t, w); len(got) != 2 || got["status"] != "checking" || got["node_id"] != "desk" {
			t.Fatal(got)
		}
		m := readAgentProbeFrame(t, ws)
		if m.Type != "trigger_update" || !exists(ctx, db, `SELECT FROM agent_nodes WHERE user_id=$1 AND id='desk' AND connection_id=$2
			AND metrics->>'update_status'='checking' AND NOT metrics ? 'auto_update'`, f.p.UserID, m.ConnectionID) {
			t.Fatal("wrong update command, state or preference", m)
		}
		if exists(ctx, db, `SELECT FROM decisions`) || exists(ctx, db, `SELECT FROM session_messages`) {
			t.Fatal("direct update created a chat decision or message")
		}
	}
	check(accepted)
	must(ws.WriteJSON(protocol.Message{Type: "update_status", Status: "current"}))
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
	if m := readAgentProbeFrame(t, ws); m.Type != "heartbeat" {
		t.Fatal("duplicate command", m)
	}
	for _, body := range []string{`{"auto_update":false}`, `{"auto_update":true,"alias":"Studio"}`} {
		w := f.call(owner, "PATCH", "/nodes/desk", "updateNode", body)
		assertProbeHTTP(t, w, 200, "")
		if platformObject(t, w)["auto_update"] != false {
			t.Fatal("legacy client received an enabled or missing preference")
		}
	}
	if !exists(ctx, db, `SELECT FROM agent_nodes WHERE user_id=$1 AND id='desk' AND alias='Studio' AND metrics->>'update_status'='current'`, f.p.UserID) {
		t.Fatal("legacy PATCH affected the update or dropped another field")
	}
	check(post(owner, "desk", ""))
}

func updateSocket(t *testing.T) (*collaborationFixture, func(string) *websocket.Conn) {
	f := newCollaborationFixture(t)
	if f.a.nodes == nil {
		f.a.nodes = map[string]*nodeConn{}
	}
	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, f.p)))
	})))
	t.Cleanup(srv.Close)
	connect := func(version string) *websocket.Conn {
		ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1), nil)
		must(err)
		must(ws.WriteJSON(protocol.Message{Type: "register", NativeExecution: true, HostProtocol: 1, NodeID: "desk", Name: "Desk", UserID: f.p.UserID, NodeVersion: protocol.NodeVersion{ClientVersion: version, ProtocolVersion: 1, SelfUpdate: true}, Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
		readHostRegistration(t, ws)
		return ws
	}
	return f, connect
}

func TestNodeUpdateOrdering(t *testing.T) {
	for _, order := range [][]string{{"draining", "installing"}, {"installing", "draining"}} {
		for result, version := range map[string]string{"updated": "1.0.2", "rolled_back": "1.0.0"} {
			t.Run(order[0]+"/"+result, func(t *testing.T) {
				f, connect := updateSocket(t)
				ws := connect("1.0.0")
				defer ws.Close()
				for _, status := range order {
					must(ws.WriteJSON(protocol.Message{Type: "update_status", Status: status, RequestID: f.turn}))
					if status == "draining" {
						if m := readAgentProbeFrame(t, ws); m.Type != "update_idle" || m.RequestID != f.turn {
							t.Fatal("lost drain acknowledgement")
						}
					}
				}
				must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
				if readAgentProbeFrame(t, ws).Type != "heartbeat" {
					t.Fatal("missing heartbeat")
				}
				if !exists(f.ctx, f.a.db, `SELECT FROM agent_nodes WHERE user_id=$1 AND id='desk' AND metrics->>'update_status'='installing'`, f.p.UserID) {
					t.Error("installing overwritten")
				}
				next := connect(version)
				defer next.Close()
				f.fact(`SELECT FROM agent_nodes WHERE user_id=$1 AND id='desk' AND metrics#>>'{node_update,result}'=$2`, f.p.UserID, result)
			})
		}
	}
}

func TestNodeUpdateConfirmationAndDrain(t *testing.T) {
	f, connect := updateSocket(t)
	ws := connect("1.0.0")
	defer ws.Close()
	// A stored opt-in from an old server must not authorize even an idle restart.
	exec(f.ctx, f.a.db, `UPDATE agent_nodes SET metrics=metrics || '{"auto_update":true,"user_home":"/home/owner","cpu_percent":12,"tools":[]}' WHERE user_id=$1 AND id='desk'`, f.p.UserID)
	if got := f.a.routeExecution(f.ctx, f.a.db, f.p, f.bots[0], "desk"); got.Status != "update_required" {
		t.Fatal(got)
	}
	for _, tc := range []struct {
		direct        bool
		subject, home string
	}{{false, f.p.Subject, ""}, {true, "another", ""}, {true, f.p.Subject, `"/home/owner"`}} {
		p := f.p
		p.Subject = tc.subject
		var nodes []input
		must(json.Unmarshal(f.a.lookupNodes(f.ctx, f.a.db, p, false, tc.direct), &nodes))
		var desk input
		for _, node := range nodes {
			if node.str("node_id") == "desk" {
				desk = node
			}
		}
		if desk == nil || !strings.Contains(string(desk["node_update"]), "update_required") || string(desk["auto_update"]) != "false" {
			t.Fatal("missing tool status")
		}
		if desk["owned"] != nil || desk["metrics"] != nil || desk["tools"] != nil || string(desk["user_home"]) != tc.home {
			t.Fatal("unexpected device details", tc)
		}
	}
	use := func(status int, extra map[string]any) map[string]any {
		input := map[string]any{"node_id": "desk"}
		for k, v := range extra {
			input[k] = v
		}
		return f.tool(f.sender, "use_action", map[string]any{"action": "devices.trigger_update", "input": input}, status)
	}
	use(400, map[string]any{"url": "https://example.org"})
	workspaceCapability(f, f.sender, originSchedule, "continuation", true)
	use(403, nil)
	workspaceCapability(f, f.sender, originOwner, "direct", false)
	result := use(202, nil)
	if result["status"] != "needs-you" {
		t.Fatal(result)
	}
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
	if m := readAgentProbeFrame(t, ws); m.Type != "heartbeat" {
		t.Fatal("stored preference bypassed confirmation", m)
	}
	var body string
	must(f.a.db.QueryRow(`SELECT jsonb_build_object('task_id',task_id,'activity_id',id,'choice','confirm','proposal_id',payload_json#>>'{proposal,proposal_id}')::text FROM decisions WHERE id=$1`, result["activity_id"]).Scan(&body))
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	workspaceHTTP(t, f, f.a.answerWorkspaceActionHTTP, "POST", f.origin, "", body, 200)
	workspaceHTTP(t, f, f.a.answerWorkspaceActionHTTP, "POST", f.origin, "", body, 409)
	if m := readAgentProbeFrame(t, ws); m.Type != "trigger_update" || m.ConnectionID == "" {
		t.Fatal(m)
	}
	worker := f.worker(f.origin, f.bots[0], "desk", "running")
	drain := func() {
		must(ws.WriteJSON(protocol.Message{Type: "update_status", Status: "draining", RequestID: worker}))
		must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
	}
	drain()
	if m := readAgentProbeFrame(t, ws); m.Type != "heartbeat" {
		t.Fatal("restarted with worker", m)
	}
	f.fact("SELECT FROM workers WHERE id=$1 AND status='running'", worker)
	exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", worker)
	f.a.transferMu.Lock()
	f.a.transferEntries = map[string]transferEntry{"busy": {UserID: f.p.UserID, TargetNodeID: "desk", Transfer: protocol.Transfer{Status: "transferring"}}}
	f.a.transferMu.Unlock()
	drain()
	if m := readAgentProbeFrame(t, ws); m.Type != "heartbeat" {
		t.Fatal("restarted with transfer", m)
	}
	f.a.transferMu.Lock()
	delete(f.a.transferEntries, "busy")
	f.a.transferMu.Unlock()
	drain()
	if m := readAgentProbeFrame(t, ws); m.Type != "update_idle" || m.RequestID != worker {
		t.Fatal(m)
	}
	readAgentProbeFrame(t, ws)
	workspaceHTTP(t, f, f.a.updateNode, "PATCH", "", "desk", `{"auto_update":null}`, 400)
	workspaceHTTP(t, f, f.a.updateNode, "PATCH", "", "cloud", `{"auto_update":true}`, 404)
	other := *f
	other.p.Subject = id()
	workspaceHTTP(t, &other, f.a.updateNode, "PATCH", "", "desk", `{"auto_update":true}`, 404)
	workspaceHTTP(t, f, f.a.updateNode, "PATCH", "", "desk", `{"auto_update":true}`, 200)
	must(ws.WriteJSON(protocol.Message{Type: "update_status", Status: "installing"}))
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat"}))
	readAgentProbeFrame(t, ws)
	next := connect("1.0.2")
	defer next.Close()
	f.nextWorkspaceTurn()
	f.fact(`SELECT FROM agent_nodes WHERE user_id=$1 AND id='desk' AND NOT metrics ? 'auto_update' AND metrics#>>'{node_update,result}'='updated'`, f.p.UserID)
	f.a.transferMu.Lock()
	f.a.transferEntries["busy"] = transferEntry{UserID: f.p.UserID, TargetNodeID: "desk", Transfer: protocol.Transfer{Status: "connecting"}}
	f.a.transferMu.Unlock()
	if result := use(202, nil); result["status"] != "needs-you" {
		t.Fatal(result)
	}
	f.a.transferMu.Lock()
	delete(f.a.transferEntries, "busy")
	f.a.transferMu.Unlock()
	must(next.WriteJSON(protocol.Message{Type: "heartbeat"}))
	if m := readAgentProbeFrame(t, next); m.Type != "heartbeat" {
		t.Fatal("unconfirmed update", m)
	}
}
