package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
)

func waitChatStream(t *testing.T, ch <-chan eventbus.Event, kind string) chatStreamPayload {
	t.Helper()
	timer := time.NewTimer(3 * time.Second)
	defer timer.Stop()
	for {
		select {
		case e := <-ch:
			if e.Type == kind {
				var p chatStreamPayload
				if err := json.Unmarshal(e.Payload, &p); err != nil || e.ResourceType != "session" || e.ResourceID != p.SessionID || e.UserID == "" {
					t.Fatalf("invalid stream event %+v: %v", e, err)
				}
				return p
			}
		case <-timer.C:
			t.Fatal("missing event", kind)
		}
	}
}

type failStreamBus struct {
	eventbus.Memory
	failed atomic.Bool
}

func (b *failStreamBus) Publish(ctx context.Context, e eventbus.Event) error {
	if e.Type == "chat.stream.delta" && !b.failed.Swap(true) {
		return fmt.Errorf("temporary Redis failure")
	}
	return b.Memory.Publish(ctx, e)
}

func TestChatStreamBatchingSnapshotAndRecovery(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bus := &failStreamBus{}
	ch, err := bus.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	registry := &chatStreamRegistry{}
	s := registry.start(bus, "alice", "bot", "session", "turn")
	defer registry.finish("alice", "session", "turn", "canceled", "")
	if p := waitChatStream(t, ch, "chat.stream.start"); p.Seq != 0 || p.TurnID != "turn" {
		t.Fatal(p)
	}
	s.append("你", false)
	s.append("好", false)
	// First publication was lost; the next batch is a replacement prefix,
	// rather than silently leaving an unrecoverable missing character.
	p := waitChatStream(t, ch, "chat.stream.snapshot")
	if p.Seq != 2 || p.Text == nil || *p.Text != "你好" {
		t.Fatal(p)
	}
	if snapshot, ok := s.activeSnapshot(); !ok || snapshot.Seq != p.Seq || *snapshot.Text != "你好" {
		t.Fatal(snapshot)
	}
	s.append("！", false)
	if p = waitChatStream(t, ch, "chat.stream.delta"); p.Seq != 3 || p.Delta != "！" {
		t.Fatal(p)
	}
	// Claude may run a tool and then start a new assistant message. The preview
	// must represent the final assistant message, not concatenate two replies.
	s.append("", true)
	s.append("最终答复", false)
	if p = waitChatStream(t, ch, "chat.stream.snapshot"); p.Seq != 4 || *p.Text != "最终答复" {
		t.Fatal(p)
	}
	registry.finish("alice", "session", "turn", "completed", "reply")
	if p = waitChatStream(t, ch, "chat.stream.end"); p.Seq != 5 || p.Status != "completed" || p.MessageID != "reply" {
		t.Fatal(p)
	}
	if registry.get("alice", "session", "turn") != nil {
		t.Fatal("terminal prefix not removed")
	}
}

type slowStreamBus struct {
	eventbus.Memory
	entered, release chan struct{}
	once             sync.Once
}

func (b *slowStreamBus) Publish(ctx context.Context, e eventbus.Event) error {
	b.once.Do(func() { close(b.entered) })
	select {
	case <-b.release:
		return b.Memory.Publish(ctx, e)
	case <-ctx.Done():
		return ctx.Err()
	}
}

func TestChatStreamSlowPublisherDoesNotBlockProducer(t *testing.T) {
	bus := &slowStreamBus{entered: make(chan struct{}), release: make(chan struct{})}
	registry := &chatStreamRegistry{}
	s := registry.start(bus, "alice", "bot", "session", "turn")
	select {
	case <-bus.entered:
	case <-time.After(time.Second):
		t.Fatal("publisher did not start")
	}
	defer close(bus.release)
	finished := make(chan struct{})
	go func() {
		for range 18000 {
			s.append("字", false)
		}
		registry.finish("alice", "session", "turn", "canceled", "")
		close(finished)
	}()
	select {
	case <-finished:
	case <-time.After(500 * time.Millisecond):
		t.Fatal("slow live publication blocked main model producer")
	}
	if _, ok := s.activeSnapshot(); ok {
		t.Fatal("canceled prefix still active")
	}
}

func TestRuntimeChatStreamRequiresTerminalFrame(t *testing.T) {
	registry := &chatStreamRegistry{}
	s := registry.start(nil, "alice", "bot", "session", "turn")
	defer registry.finish("alice", "session", "turn", "failed", "")
	if _, _, err := readRuntimeChatStream(strings.NewReader("{\"type\":\"delta\",\"delta\":\"partial\"}\n"), s); err == nil {
		t.Fatal("partial reply unexpectedly accepted as final result")
	}
	status, body, err := readRuntimeChatStream(strings.NewReader("{\"type\":\"error\",\"status\":413,\"body\":{\"code\":\"CLOUD_STORAGE_QUOTA_EXCEEDED\"}}\n"), s)
	if err != nil || status != 413 || !strings.Contains(string(body), "CLOUD_STORAGE_QUOTA_EXCEEDED") {
		t.Fatalf("lost runtime error contract: %d %s %v", status, body, err)
	}
}

func TestChatStreamHTTPAuthoritativeCommitAndAccountIsolation(t *testing.T) {
	a := platformTestApp(t)
	configureTestCLI(a)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	var bus eventbus.Bus = &eventbus.Memory{}
	if addr := os.Getenv("SKIFF_TEST_REDIS_ADDR"); addr != "" {
		bus = eventbus.Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: "skiff:test-chat-stream:" + id()}
	}
	a.liveBus = bus
	ch, err := bus.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	user, other := a.initUser(ctx, "stream-owner"), a.initUser(ctx, "stream-other")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", user).Scan(&bot))
	session := id()
	exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", session, user, bot)
	first, release := make(chan struct{}), make(chan struct{})
	var releaseOnce sync.Once
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/chat" || r.Header.Get("Authorization") != "Bearer "+a.runtimeSecret || r.Header.Get("Accept") != "application/x-ndjson" {
			t.Error("runtime stream contract mismatch")
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"type":"delta","delta":"你"}`)
		fmt.Fprintln(w, `{"type":"delta","delta":"好"}`)
		w.(http.Flusher).Flush()
		close(first)
		<-release
		fmt.Fprintln(w, `{"type":"delta","delta":"！"}`)
		fmt.Fprintln(w, `{"type":"result","body":{"text":"你好！"}}`)
	}))
	defer runtime.Close()
	defer releaseOnce.Do(func() { close(release) })
	a.runtimeURL = runtime.URL
	handler := a.handler()
	call := func(method, path, op, subject, body string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = a.gatewayIP + ":5555"
		for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-Gateway-Issuer": a.issuer, "X-User-Subject": subject, "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339Nano)} {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		return w
	}
	result := make(chan *httptest.ResponseRecorder, 1)
	go func() {
		result <- call("POST", "/api/v1/bots/"+bot+"/chat", "plainChat", "stream-owner", fmt.Sprintf(`{"session_id":%q,"message":"hello"}`, session))
	}()
	select {
	case <-first:
	case <-time.After(3 * time.Second):
		t.Fatal("runtime never started")
	}
	start := waitChatStream(t, ch, "chat.stream.start")
	partial := waitChatStream(t, ch, "chat.stream.delta")
	if start.SessionID != session || partial.Seq != 1 || partial.Delta != "你好" || partial.TurnID != start.TurnID {
		t.Fatal(start, partial)
	}
	if exists(ctx, a.db, `SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant'`, session) {
		t.Fatal("temporary content was written to transcript")
	}
	readStreams := func(subject string) []chatStreamPayload {
		t.Helper()
		w := call("GET", "/api/v1/workspace/streams?user_id="+user, "workspaceStreams", subject, "")
		var body struct{ Streams []chatStreamPayload }
		if err = json.Unmarshal(w.Body.Bytes(), &body); err != nil || w.Code != 200 {
			t.Fatal(w.Code, w.Body.String(), err)
		}
		return body.Streams
	}
	if streams := readStreams("stream-owner"); len(streams) != 1 || *streams[0].Text != "你好" || streams[0].Seq != partial.Seq {
		t.Fatal(streams)
	}
	if streams := readStreams("stream-other"); len(streams) != 0 {
		t.Fatal("cross-account active prefix exposed", other, streams)
	}
	releaseOnce.Do(func() { close(release) })
	end := waitChatStream(t, ch, "chat.stream.end")
	if end.Status != "completed" || end.MessageID == "" || end.TurnID != start.TurnID {
		t.Fatal(end)
	}
	if !exists(ctx, a.db, `SELECT 1 FROM session_messages WHERE id=$1 AND session_id=$2 AND turn_id=$3 AND role='assistant' AND content='你好！'`, end.MessageID, session, end.TurnID) {
		t.Fatal("end event preceded authoritative reply commit")
	}
	if exists(ctx, a.db, `SELECT 1 FROM event_outbox WHERE type LIKE 'chat.stream.%'`) {
		t.Fatal("ephemeral stream entered Postgres outbox")
	}
	if streams := readStreams("stream-owner"); len(streams) != 0 {
		t.Fatal("completed stream leaked", streams)
	}
	select {
	case w := <-result:
		if w.Code != 200 || !strings.Contains(w.Body.String(), "你好！") {
			t.Fatal(w.Code, w.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("ordinary JSON reply not returned")
	}

	// A reset while the model continues running must revoke the temporary
	// prefix immediately and prevent a late runtime reply from reappearing.
	resetSession := id()
	exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", resetSession, user, bot)
	resetGate := make(chan struct{})
	var resetOnce sync.Once
	resetRuntime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chat/abort" {
			jsonOut(w, 200, map[string]bool{"ok": true})
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"type":"delta","delta":"interrupted"}`)
		w.(http.Flusher).Flush()
		<-resetGate
		fmt.Fprintln(w, `{"type":"delta","delta":" stale"}`)
		fmt.Fprintln(w, `{"type":"result","body":{"text":"interrupted stale"}}`)
	}))
	defer resetRuntime.Close()
	defer resetOnce.Do(func() { close(resetGate) })
	a.runtimeURL = resetRuntime.URL
	go func() {
		result <- call("POST", "/api/v1/bots/"+bot+"/chat", "plainChat", "stream-owner", fmt.Sprintf(`{"session_id":%q,"message":"reset"}`, resetSession))
	}()
	start = waitChatStream(t, ch, "chat.stream.start")
	partial = waitChatStream(t, ch, "chat.stream.delta")
	if start.SessionID != resetSession || partial.Delta != "interrupted" {
		t.Fatal(start, partial)
	}
	if w := call("PATCH", "/api/v1/sessions/"+resetSession+"/state", "updateChatSession", "stream-owner", `{"status":"idle"}`); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	if !exists(ctx, a.db, "SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id=$2 AND status='running'", resetSession, start.TurnID) {
		t.Fatal("state patch interrupted a live turn")
	}
	if w := call("POST", "/api/v1/sessions/"+resetSession+"/stop", "stopChatSession", "stream-owner", fmt.Sprintf(`{"turn_id":%q}`, start.TurnID)); w.Code != 200 {
		t.Fatal(w.Code, w.Body.String())
	}
	end = waitChatStream(t, ch, "chat.stream.end")
	if end.Status != "canceled" || end.TurnID != start.TurnID || len(readStreams("stream-owner")) != 0 {
		t.Fatal("reset did not clear active stream", end)
	}
	resetOnce.Do(func() { close(resetGate) })
	select {
	case w := <-result:
		if w.Code != 409 {
			t.Fatal(w.Code, w.Body.String())
		}
	case <-time.After(3 * time.Second):
		t.Fatal("reset did not release late response")
	}
	if !exists(ctx, a.db, `SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant' AND interrupted AND content='interrupted'`, resetSession) || exists(ctx, a.db, `SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant' AND NOT interrupted`, resetSession) {
		t.Fatal("stale reply persisted after reset")
	}
	select {
	case e := <-ch:
		t.Fatal("stale fragment emitted after terminal", e)
	case <-time.After(chatStreamBatch * 2):
	}

	// Runtime failure after partial generation emits failure only after the
	// durable original user message is marked retryable.
	failedSession := id()
	exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", failedSession, user, bot)
	failRuntime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"type":"delta","delta":"irrecoverable partial"}`)
		w.(http.Flusher).Flush()
		fmt.Fprintln(w, `{"type":"error","status":503,"body":{"error":"fixture failure"}}`)
	}))
	defer failRuntime.Close()
	a.runtimeURL = failRuntime.URL
	w := call("POST", "/api/v1/bots/"+bot+"/chat", "plainChat", "stream-owner", fmt.Sprintf(`{"session_id":%q,"message":"fail"}`, failedSession))
	if w.Code != 503 {
		t.Fatal(w.Code, w.Body.String())
	}
	end = waitChatStream(t, ch, "chat.stream.end")
	if end.Status != "failed" || end.MessageID != "" || !exists(ctx, a.db, `SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant' AND status='failed' AND turn_id=$2 AND reply_to_message_id IS NULL AND queue_input ? 'failed_source'`, failedSession, end.TurnID) || len(readStreams("stream-owner")) != 0 {
		t.Fatal("failure did not settle authoritative retry state", end)
	}

	// The same stream path must admit the locked external engine, expose its
	// public engine in a targeted delta, and persist only the opaque native
	// session reference alongside the final message.
	a.cloudAgentsMu.Lock()
	a.cloudAgents = cloudAgentSnapshot{reachable: true, enabled: map[string]bool{"agy": true}, probes: map[string]protocol.AgentProbeStatus{"agy": {Engine: "agy", Found: true, Available: true, DefaultModel: "fixture-model", DefaultThinking: "high"}}}
	configureTestProvider(a, "fixture-model", "high")
	a.cloudAgentsMu.Unlock()
	exec(ctx, a.db, `INSERT INTO node_agents(user_id,node_id,id,engine,name,ready,model,thinking) VALUES($1,'cloud',$2,'agy','Agy',true,'fixture-model','high')`, user, id())
	exec(ctx, a.db, `UPDATE bots SET chat_engine='agy',chat_model='fixture-model',chat_thinking='high' WHERE user_id=$1`, user)
	externalSession := id()
	exec(ctx, a.db, `INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)`, externalSession, user, bot)
	var snapshot struct {
		Cursor string `json:"cursor"`
	}
	externalGate := make(chan struct{})
	var externalOnce sync.Once
	externalRuntime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/user-cli/probe" {
			jsonOut(w, 200, cliCatalog{Binding: "verified", Google: &cliEngine{a.cloudAgentSnapshot().probes["agy"], true}})
			return
		}
		var body map[string]any
		if json.NewDecoder(r.Body).Decode(&body) != nil || body["engine"] != "agy" || body["model"] != "fixture-model" || body["thinking"] != "high" || r.Header.Get("Accept") != "application/x-ndjson" {
			t.Error("locked external stream request contract", body)
			w.WriteHeader(400)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		fmt.Fprintln(w, `{"type":"delta","delta":"外部生成中"}`)
		w.(http.Flusher).Flush()
		<-externalGate
		fmt.Fprintln(w, `{"type":"delta","delta":"，完成"}`)
		fmt.Fprintln(w, `{"type":"result","body":{"text":"外部生成中，完成","external_session_id":"native-fixture-ref"}}`)
	}))
	defer externalRuntime.Close()
	defer externalOnce.Do(func() { close(externalGate) })
	a.runtimeURL = externalRuntime.URL
	a.workspaceCLI.invalidate(user)
	must(json.Unmarshal(call("GET", "/api/v1/workspace", "workspaceSnapshot", "stream-owner", "").Body.Bytes(), &snapshot))
	go func() {
		result <- call("POST", "/api/v1/bots/"+bot+"/chat", "plainChat", "stream-owner", fmt.Sprintf(`{"session_id":%q,"message":"external"}`, externalSession))
	}()
	start = waitChatStream(t, ch, "chat.stream.start")
	partial = waitChatStream(t, ch, "chat.stream.delta")
	if partial.Delta != "外部生成中" || start.SessionID != externalSession || partial.TurnID != start.TurnID {
		t.Fatal(start, partial)
	}
	path := "/api/v1/workspace/delta?since=" + url.QueryEscape(snapshot.Cursor)
	view := call("GET", path, "workspaceDelta", "stream-owner", "")
	// Inspect the public wire names directly: the native reference is never
	// returned even while the engine and active turn are visible.
	var projection struct {
		Sessions []map[string]any `json:"sessions"`
	}
	must(json.Unmarshal(view.Body.Bytes(), &projection))
	if view.Code != 200 || len(projection.Sessions) != 1 || projection.Sessions[0]["id"] != externalSession || projection.Sessions[0]["chat_engine"] != googleID || projection.Sessions[0]["active_turn_id"] != start.TurnID {
		t.Fatal(view.Code, view.Body.String())
	}
	if _, ok := projection.Sessions[0]["external_session_id"]; ok {
		t.Fatal("native reference exposed")
	}
	externalOnce.Do(func() { close(externalGate) })
	end = waitChatStream(t, ch, "chat.stream.end")
	if end.Status != "completed" || !exists(ctx, a.db, `SELECT 1 FROM bot_sessions WHERE id=$1 AND chat_engine='oauth_google' AND external_session_id='native-fixture-ref' AND active_turn_id IS NULL`, externalSession) || !exists(ctx, a.db, `SELECT 1 FROM session_messages WHERE id=$1 AND content='外部生成中，完成' AND turn_id=$2`, end.MessageID, end.TurnID) {
		t.Fatal(end)
	}
	if response := <-result; response.Code != 200 || strings.Contains(response.Body.String(), "native-fixture-ref") {
		t.Fatal(response.Code, response.Body.String())
	}
	if len(readStreams("stream-owner")) != 0 || exists(ctx, a.db, `SELECT 1 FROM event_outbox WHERE type LIKE 'chat.stream.%'`) {
		t.Fatal("external stream persisted or leaked")
	}
}
