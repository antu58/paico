package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func connectProgressFixture(t *testing.T, f *collaborationFixture, node string, supported bool) (*websocket.Conn, *nodeConn) {
	t.Helper()
	done := make(chan struct{})
	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		f.a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, f.p)))
	})))
	t.Cleanup(srv.Close)
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1), nil)
	must(err)
	t.Cleanup(func() { _ = ws.Close(); <-done })
	must(ws.WriteJSON(protocol.Message{Type: "register", NodeVersion: currentTestNode, HostProtocol: 1, UserID: f.p.UserID, AgentProbes: &[]protocol.AgentProbeStatus{{Engine: "codex", Found: true, Available: true, Runnable: true}}, NodeID: node, Name: node, Engines: []string{"codex"},
		ReviewSupported: supported, WorkerSteerSupported: supported, WorkerLiveProgressSupported: supported, Capabilities: &protocol.DeviceCapabilities{DeviceType: "server", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
	if readHostRegistration(t, ws).SupportsWorkerUsage {
		t.Fatal("Core advertised retired Worker metering")
	}
	must(ws.SetReadDeadline(time.Now().Add(30 * time.Second)))
	f.a.nodesMu.Lock()
	n := f.a.nodes[nodeKey(f.p.UserID, node)]
	f.a.nodesMu.Unlock()
	if n == nil || n.liveProgressSupported != supported {
		t.Fatal("registration did not capture capability")
	}
	return ws, n
}

func TestInspectWorkerProgressRPC(t *testing.T) {
	f := newCollaborationFixture(t)
	deviceTurnInput(f.ctx, f.a.db, f.origin, f.turn, id())
	if f.a.nodes == nil {
		f.a.nodes = map[string]*nodeConn{}
	}
	ws, n := connectProgressFixture(t, f, "desk", true)
	legacy, _ := connectProgressFixture(t, f, "legacy", false)
	worker := f.worker(f.origin, f.bots[0], "desk", "running")
	terminal := f.worker(f.origin, f.bots[0], "desk", "succeeded")
	exec(f.ctx, f.a.db, "UPDATE workers SET log_summary='final summary' WHERE id=$1", terminal)
	offline := f.worker(f.origin, f.bots[0], "worker", "queued")
	old := f.worker(f.origin, f.bots[0], "legacy", "running")
	otherSession := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "Other")
	other := f.worker(otherSession, f.bots[1], "desk", "running")
	args := func(id string) map[string]any { return map[string]any{"worker_id": id} }
	inspect := func(id string) map[string]any { return f.direct(f.sender, "inspect_worker_progress", args(id), 200) }
	f.direct(f.sender, "inspect_worker_progress", nil, 400)
	f.direct(f.sender, "inspect_worker_progress", args(other), 403)
	f.direct(f.sender, "inspect_worker_progress", args(id()), 403)
	foreign := actor{UserID: id(), Subject: id(), Expires: f.p.Expires}
	exec(f.ctx, f.a.db, "INSERT INTO users(id,subject) VALUES($1,$2)", foreign.UserID, foreign.Subject)
	foreignBot := id()
	seedTestHost(f.ctx, f.a.db, foreign.UserID)
	exec(f.ctx, f.a.db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Foreign','seed','seed.webp')", foreign.UserID, foreignBot)
	foreignSession := f.a.createChatSession(f.ctx, f.a.db, foreign, foreignBot, "Foreign")
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", foreignSession, f.turn)
	f.direct(f.cap(foreign, foreignBot, foreignSession, f.turn), "inspect_worker_progress", args(worker), 403)
	for _, test := range []struct{ id, note string }{{offline, "离线"}, {old, "暂不支持"}, {terminal, ""}} {
		got := inspect(test.id)
		if got["live_source"] != "database" || got["live_progress"] != nil || test.note != "" && !strings.Contains(got["live_note"].(string), test.note) {
			t.Fatal(got)
		}
		if test.id == terminal && got["log_summary"] != "final summary" {
			t.Fatal(got)
		}
	}
	// A legacy runner must receive no unrecognized RPC frame; it stays online.
	must(legacy.WriteJSON(protocol.Message{Type: "heartbeat"}))
	var heartbeat protocol.Message
	must(legacy.ReadJSON(&heartbeat))
	if heartbeat.Type != "heartbeat" {
		t.Fatal(heartbeat)
	}

	start := func(ctx context.Context) (<-chan *httptest.ResponseRecorder, protocol.Message) {
		t.Helper()
		result := make(chan *httptest.ResponseRecorder, 1)
		go func() {
			w := httptest.NewRecorder()
			f.a.inspectWorkerProgress(w, ctx, f.a.calls[f.sender], worker)
			result <- w
		}()
		var m protocol.Message
		must(ws.ReadJSON(&m))
		if m.Type != protocol.WorkerProgressRead || m.WorkerID != worker || !validID.MatchString(m.RequestID) {
			t.Fatal(m)
		}
		return result, m
	}
	reply := func(m protocol.Message, phase string) {
		p := protocol.WorkerLiveProgress{WorkerID: m.WorkerID, Phase: phase, CurrentActivity: "运行测试", OutputTail: "go test ./server"}
		must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerProgressResult, RequestID: m.RequestID, WorkerID: m.WorkerID, LiveProgress: &p}))
	}
	read := func(c <-chan *httptest.ResponseRecorder) map[string]any {
		t.Helper()
		select {
		case w := <-c:
			if w.Code != 200 {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
			var got map[string]any
			must(json.Unmarshal(w.Body.Bytes(), &got))
			return got
		case <-time.After(7 * time.Second):
			t.Fatal("read never returned")
		}
		return nil
	}
	n.sessionMu.Lock()
	n.progressSending = 16
	n.sessionMu.Unlock()
	busy := inspect(worker)
	if busy["live_source"] != "database" || !strings.Contains(busy["live_note"].(string), "繁忙") || !strings.Contains(busy["live_note"].(string), "不会中断") {
		t.Fatal(busy)
	}
	n.sessionMu.Lock()
	n.progressSending = 0
	n.sessionMu.Unlock()
	c, m := start(f.ctx)
	// Wrong worker/request replies do not satisfy a pending read.
	wrong := m
	wrong.WorkerID = other
	reply(wrong, "running")
	wrong = m
	wrong.RequestID = id()
	reply(wrong, "running")
	reply(m, "running")
	got := read(c)
	if got["live_source"] != "node_live" || got["status"] != "running" || got["live_progress"].(map[string]any)["current_activity"] != "运行测试" {
		t.Fatal(got)
	}
	f.fact("SELECT 1 FROM workers WHERE id=$1 AND status='running' AND log_summary=''", worker)
	c, m = start(f.ctx)
	reply(m, "not_found")
	got = read(c)
	if got["live_source"] != "database" || got["live_note"] == nil {
		t.Fatal(got)
	}
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		task, qid := id(), id()
		exec(f.ctx, t, "INSERT INTO items(user_id,id,title) VALUES($1,$2,'fixture')", f.p.UserID, task)
		exec(f.ctx, t, "UPDATE workers SET status='waiting_user',pending_question_id=$2,task_id=$3 WHERE id=$1", worker, qid, task)
		insertDecision(f.ctx, t, f.p.UserID, f.origin, "", task, id(), "confirm", map[string]any{"kind": "worker-decision", "worker_decision": map[string]string{"worker_id": worker, "question_id": qid, "title": "需要确认", "summary": "请选择目录"}}, nil, nil)
	})
	c, m = start(f.ctx)
	reply(m, "waiting_user")
	got = read(c)
	if got["status"] != "waiting_user" || got["live_source"] != "node_live" || got["pending_question"].(map[string]any)["summary"] != "请选择目录" {
		t.Fatal(got)
	}
	exec(f.ctx, f.a.db, "UPDATE workers SET status='running',pending_question_id=NULL WHERE id=$1", worker)
	c, _ = start(f.ctx)
	got = read(c) // Supported but no response, five-second deadline.
	if got["live_source"] != "database" || !strings.Contains(got["live_note"].(string), "未及时") {
		t.Fatal(got)
	}

	ctx, cancel := context.WithCancel(f.ctx)
	c, _ = start(ctx)
	cancel()
	select {
	case <-c:
	case <-time.After(time.Second):
		t.Fatal("ctx cancellation did not return promptly")
	}
	n.sessionMu.Lock()
	if len(n.progressPending) != 0 {
		t.Error("pending request leaked")
	}
	n.sessionMu.Unlock()
	c, m = start(f.ctx)
	exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded',log_summary='finished while reading' WHERE id=$1", worker)
	reply(m, "running")
	got = read(c)
	if got["live_source"] != "database" || got["status"] != "succeeded" || got["log_summary"] != "finished while reading" {
		t.Fatal(got)
	}
	// Disconnection releases an outstanding RPC immediately, independently of SQL.
	disconnected := make(chan string, 1)
	go func() { _, note := n.readWorkerProgress(f.ctx, worker); disconnected <- note }()
	must(ws.ReadJSON(&m))
	if m.Type != protocol.WorkerProgressRead {
		t.Fatal(m)
	}
	must(ws.Close())
	select {
	case note := <-disconnected:
		if !strings.Contains(note, "断开") {
			t.Fatal(note)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("disconnect did not release request")
	}
}

// Run the real packaged Claude against a loopback-only model fixture. The model
// calls the real unified MCP, which calls the Core capability and its live
// node WebSocket. No provider or production service is involved.
