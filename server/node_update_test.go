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

func TestNodeUpdateConfirmationAndDrain(t *testing.T) {
	f := newCollaborationFixture(t)
	f.a.nodes = map[string]*nodeConn{}
	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, f.p)))
	})))
	defer srv.Close()
	connect := func(version string) *websocket.Conn {
		ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1), nil)
		must(err)
		must(ws.WriteJSON(protocol.Message{Type: "register", NodeID: "desk", Name: "Desk", UserID: f.p.UserID, NodeVersion: protocol.NodeVersion{ClientVersion: version, ProtocolVersion: 1, SelfUpdate: true}, Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
		if readAgentProbeFrame(t, ws).Type != "registered" {
			t.Fatal("register")
		}
		return ws
	}
	ws := connect("1.0.0")
	defer ws.Close()
	if got := f.a.resolveExecution(f.ctx, f.a.db, f.p, f.bots[0], "", "desk"); got.Status != "update_required" {
		t.Fatal(got)
	}
	if !strings.Contains(string(f.a.lookupNodes(f.ctx, f.a.db, f.p, false)), "update_required") {
		t.Fatal("missing tool status")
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
	workspaceHTTP(t, f, f.a.updateNode, "PATCH", "", "cloud", `{"auto_update":true}`, 409)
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
	f.fact(`SELECT FROM agent_nodes WHERE user_id=$1 AND id='desk' AND metrics->>'auto_update'='true' AND metrics#>>'{node_update,result}'='updated'`, f.p.UserID)
	// Even an explicit opt-in cannot bypass confirmation during a transfer.
	f.a.transferMu.Lock()
	f.a.transferEntries["busy"] = transferEntry{UserID: f.p.UserID, TargetNodeID: "desk", Transfer: protocol.Transfer{Status: "connecting"}}
	f.a.transferMu.Unlock()
	if result := use(202, nil); result["status"] != "needs-you" {
		t.Fatal(result)
	}
	f.a.transferMu.Lock()
	delete(f.a.transferEntries, "busy")
	f.a.transferMu.Unlock()
	if result := use(202, nil); result["status"] != "checking" {
		t.Fatal(result)
	}
	if m := readAgentProbeFrame(t, next); m.Type != "trigger_update" {
		t.Fatal(m)
	}
}
