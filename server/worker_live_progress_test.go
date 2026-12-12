package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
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
	must(ws.SetReadDeadline(time.Now().Add(30 * time.Second)))
	must(ws.WriteJSON(protocol.Message{Type: "register", UserID: f.p.UserID, NodeID: node, Name: node, Engines: []string{"codex"},
		WorkerLiveProgressSupported: supported, Capabilities: &protocol.DeviceCapabilities{DeviceType: "server", SupportsAgents: true, MCPCapabilities: json.RawMessage("[]")}}))
	var reply protocol.Message
	must(ws.ReadJSON(&reply))
	if reply.Type != "registered" {
		t.Fatal(reply)
	}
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
	f.a.nodes = map[string]*nodeConn{}
	ws, n := connectProgressFixture(t, f, "desk", true)
	legacy, _ := connectProgressFixture(t, f, "legacy", false)
	worker := f.worker(f.origin, f.bots[0], "desk", "running")
	terminal := f.worker(f.origin, f.bots[0], "desk", "succeeded")
	exec(f.ctx, f.a.db, "UPDATE workers SET log_summary='final summary' WHERE id=$1", terminal)
	offline := f.worker(f.origin, f.bots[0], "cloud", "queued")
	old := f.worker(f.origin, f.bots[0], "legacy", "running")
	otherSession := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "Other")
	other := f.worker(otherSession, f.bots[1], "desk", "running")
	args := func(id string) map[string]any { return map[string]any{"worker_id": id} }
	inspect := func(id string) map[string]any { return f.tool(f.sender, "inspect_worker_progress", args(id), 200) }
	f.tool(f.sender, "inspect_worker_progress", nil, 400)
	f.tool(f.sender, "inspect_worker_progress", args(other), 403)
	f.tool(f.sender, "inspect_worker_progress", args(id()), 403)
	foreign := actor{UserID: id(), Subject: id(), Expires: f.p.Expires}
	exec(f.ctx, f.a.db, "INSERT INTO users(id,subject) VALUES($1,$2)", foreign.UserID, foreign.Subject)
	foreignBot := id()
	exec(f.ctx, f.a.db, "INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Foreign','seed','seed.webp')", foreign.UserID, foreignBot)
	foreignSession := f.a.createChatSession(f.ctx, f.a.db, foreign, foreignBot, "Foreign")
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", foreignSession, f.turn)
	f.tool(f.cap(foreign, foreignBot, foreignSession, f.turn), "inspect_worker_progress", args(worker), 403)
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
			r := httptest.NewRequest("POST", "/internal/tools/inspect_worker_progress", bytes.NewReader(mustJSON(args(worker)))).WithContext(ctx)
			r.Header.Set("Authorization", "Bearer "+f.sender)
			w := httptest.NewRecorder()
			f.a.handler().ServeHTTP(w, r)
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
	lease := f.a.storageLease(f.ctx, f.p.UserID)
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
	f.a.releaseWriter(lease)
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
	exec(f.ctx, f.a.db, `UPDATE workers SET status='waiting_user',pending_question='{"title":"需要确认","summary":"请选择目录"}',pending_question_id=$2 WHERE id=$1`, worker, id())
	c, m = start(f.ctx)
	reply(m, "waiting_user")
	got = read(c)
	if got["status"] != "waiting_user" || got["live_source"] != "node_live" || got["pending_question"].(map[string]any)["summary"] != "请选择目录" {
		t.Fatal(got)
	}
	exec(f.ctx, f.a.db, "UPDATE workers SET status='running',pending_question=NULL,pending_question_id=NULL WHERE id=$1", worker)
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

// Run the real packaged Pi against a loopback-only model fixture. The model
// calls the real unified MCP, which calls the Core capability and its live
// node WebSocket. No provider or production service is involved.
func TestInspectWorkerProgressRealPiRPC(t *testing.T) {
	pi := os.Getenv("SKIFF_TEST_BUNDLED_PI")
	if pi == "" {
		t.Skip("set SKIFF_TEST_BUNDLED_PI to exercise real Pi RPC")
	}
	f := newCollaborationFixture(t)
	f.a.nodes = map[string]*nodeConn{}
	ws, _ := connectProgressFixture(t, f, "desk", true)
	worker := f.worker(f.origin, f.bots[0], "desk", "running")
	nodeResult := make(chan error, 1)
	go func() {
		var m protocol.Message
		if err := ws.ReadJSON(&m); err != nil {
			nodeResult <- err
			return
		}
		if m.Type != protocol.WorkerProgressRead || m.WorkerID != worker || !validID.MatchString(m.RequestID) {
			nodeResult <- fmt.Errorf("unexpected node request: %+v", m)
			return
		}
		p := protocol.WorkerLiveProgress{WorkerID: worker, Phase: "running", CurrentActivity: "测试实时进度 /work/project", OutputTail: "fixture command result"}
		nodeResult <- ws.WriteJSON(protocol.Message{Type: protocol.WorkerProgressResult, RequestID: m.RequestID, WorkerID: worker, LiveProgress: &p})
	}()
	var modelCalls atomic.Int32
	var sawNodeResult atomic.Bool
	runtimeSecret := id() + id()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/internal/v1/cloud-storage/lease":
			jsonOut(w, 200, map[string]string{"lease": "fixture"})
		case "/internal/v1/cloud-storage/check", "/internal/v1/cloud-storage/release":
			jsonOut(w, 200, map[string]any{})
		case "/v1/chat/completions":
			if r.Header.Get("Authorization") != "Bearer fixture-fuel-token" {
				t.Error("wrong model capability")
				w.WriteHeader(401)
				return
			}
			var payload json.RawMessage
			if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
				t.Error(err)
				w.WriteHeader(400)
				return
			}
			count := modelCalls.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			send := func(delta map[string]any, finish any) {
				fmt.Fprintf(w, "data: %s\n\n", mustJSON(map[string]any{
					"id": "fixture-progress", "object": "chat.completion.chunk", "created": 1, "model": "model",
					"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}},
				}))
			}
			if count == 1 {
				if !strings.Contains(string(payload), "mcp__skiff__device_tasks") {
					t.Error("Pi tool not advertised")
				}
				send(map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": "inspect", "type": "function", "function": map[string]string{"name": "mcp__skiff__device_tasks", "arguments": string(mustJSON(map[string]string{"action": "inspect", "worker_id": worker}))}}}}, nil)
				send(map[string]any{}, "tool_calls")
			} else {
				if strings.Contains(string(payload), "node_live") && strings.Contains(string(payload), "测试实时进度 /work/project") {
					sawNodeResult.Store(true)
				}
				send(map[string]any{"role": "assistant", "content": "fixture verified"}, "stop")
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			f.a.handler().ServeHTTP(w, r)
		}
	}))
	defer server.Close()
	root := t.TempDir()
	bin := filepath.Join(root, "bin")
	must(os.Mkdir(bin, 0700))
	must(os.WriteFile(filepath.Join(bin, "pi"), []byte("#!/bin/sh\nexec '"+strings.ReplaceAll(pi, "'", "'\\''")+"' \"$@\"\n"), 0700))
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	must(err)
	port := fmt.Sprint(listener.Addr().(*net.TCPAddr).Port)
	must(listener.Close())
	ctx, cancel := context.WithTimeout(f.ctx, 30*time.Second)
	defer cancel()
	runtime := osexec.CommandContext(ctx, "node", "../runtime/bot-runtime/service.mjs")
	runtime.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"), "WORKSPACE_ROOT="+root, "BOT_WORKSPACES_DIR="+root,
		"BOT_RUNTIME_SECRET="+runtimeSecret, "SKIFF_CALLBACK_URL="+server.URL, "PI_PORT="+port, "PI_TURN_SECONDS=20")
	var stderr bytes.Buffer
	runtime.Stderr = &stderr
	must(runtime.Start())
	defer func() {
		_ = runtime.Process.Kill()
		_ = runtime.Wait()
		if t.Failed() {
			t.Log(stderr.String())
		}
	}()
	origin := "http://127.0.0.1:" + port
	client := &http.Client{Timeout: 25 * time.Second}
	for {
		res, err := client.Get(origin + "/healthz")
		if err == nil {
			res.Body.Close()
			if res.StatusCode == 200 {
				break
			}
		}
		if ctx.Err() != nil {
			t.Fatal("runtime did not become healthy")
		}
		time.Sleep(30 * time.Millisecond)
	}
	payload := map[string]any{
		"user_id": f.p.UserID, "bot_id": f.bots[0], "session_key": id() + id(), "turn_id": f.turn,
		"token": f.sender, "name": "fixture Pai", "persona": "fixture", "memory": "", "message": "任务进度怎么样",
		"permission": "plain_chat", "root_origin": "owner_workbench", "workspace_write_mode": "direct",
		"engine": "pi", "model": "fixture/model", "fuel_base_url": server.URL + "/v1", "fuel_token": "fixture-fuel-token",
		"catalog": map[string]any{"version": "fixture", "default_model": "fixture/model", "data": []any{map[string]any{"id": "fixture/model", "name": "fixture", "context_window": 32000, "max_tokens": 4096, "input": []string{"text"}}}},
	}
	req, err := http.NewRequestWithContext(ctx, "POST", origin+"/chat", bytes.NewReader(mustJSON(payload)))
	must(err)
	req.Header.Set("Authorization", "Bearer "+runtimeSecret)
	req.Header.Set("Content-Type", "application/json")
	res, err := client.Do(req)
	must(err)
	defer res.Body.Close()
	var result map[string]any
	must(json.NewDecoder(res.Body).Decode(&result))
	if res.StatusCode != 200 || result["text"] != "fixture verified" || !sawNodeResult.Load() {
		t.Fatalf("Pi did not receive live progress: %d %v, calls=%d", res.StatusCode, result, modelCalls.Load())
	}
	select {
	case err := <-nodeResult:
		must(err)
	case <-ctx.Done():
		t.Fatal("no node reply")
	}
	f.fact("SELECT 1 FROM workers WHERE id=$1 AND status='running' AND log_summary=''", worker)
}
