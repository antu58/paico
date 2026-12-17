package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

type foregroundTestAPI struct {
	t            *testing.T
	a            *app
	p            actor
	bot, session string
}

func (f foregroundTestAPI) call(h http.HandlerFunc, method, path, body, message string, want int) map[string]any {
	f.t.Helper()
	r := httptest.NewRequest(method, "/", strings.NewReader(body)).WithContext(context.WithValue(context.Background(), contextKey{}, f.p))
	r.SetPathValue("id", path)
	r.SetPathValue("messageId", message)
	w := httptest.NewRecorder()
	recoverHTTP(h).ServeHTTP(w, r)
	if w.Code != want {
		f.t.Fatalf("%s %s: want %d got %d %s", method, path, want, w.Code, w.Body.String())
	}
	var value map[string]any
	if w.Body.Len() > 0 {
		must(json.Unmarshal(w.Body.Bytes(), &value))
	}
	return value
}
func (f foregroundTestAPI) send(message, delivery string, attachments []string, want int) map[string]any {
	return f.call(f.a.plainChat, "POST", f.bot, string(mustJSON(map[string]any{"session_id": f.session, "message": message, "delivery": delivery, "attachment_ids": attachments})), "", want)
}
func (f foregroundTestAPI) upload(name, body string) string {
	f.t.Helper()
	var b bytes.Buffer
	m := multipart.NewWriter(&b)
	part, err := m.CreateFormFile("file", name)
	must(err)
	_, err = part.Write([]byte(body))
	must(err)
	must(m.WriteField("session_id", f.session))
	must(m.WriteField("bot_id", f.bot))
	must(m.Close())
	r := httptest.NewRequest("POST", "/", &b).WithContext(context.WithValue(context.Background(), contextKey{}, f.p))
	r.Header.Set("Content-Type", m.FormDataContentType())
	w := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(f.a.uploadAttachment)).ServeHTTP(w, r)
	if w.Code != 201 {
		f.t.Fatalf("upload %d: %s", w.Code, w.Body)
	}
	var out attachmentMetadata
	must(json.Unmarshal(w.Body.Bytes(), &out))
	return out.ID
}
func queueEventually(t *testing.T, condition func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(15 * time.Millisecond)
	}
	t.Fatal("queue condition timed out")
}
func runForegroundTestQueue(a *app) func() {
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { defer close(done); a.foregroundDispatcher().run(ctx) }()
	return func() { cancel(); <-done }
}

type chatQueueRuntimeRequest struct{ Turn, Message, Session string }
type queueRuntimeFixture struct {
	t        *testing.T
	requests chan chatQueueRuntimeRequest
	aborts   chan chatQueueRuntimeRequest
	mu       sync.Mutex
	gates    map[string]chan struct{}
}

func (rt *queueRuntimeFixture) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Turn         string `json:"turn_id"`
		Message      string `json:"message"`
		Session      string `json:"session_key"`
		HistoryBytes int    `json:"handoff_context_bytes"`
	}
	must(json.NewDecoder(r.Body).Decode(&in))
	// This fixture returns no native reference. Route the current input,
	// not the quoted context restored on each subsequent cold start.
	if n := in.HistoryBytes; n > 0 {
		if n > len(in.Message) || !strings.HasPrefix(in.Message, handoffStart) || !strings.HasSuffix(in.Message[:n], handoffEnd) {
			rt.t.Error("invalid history boundary")
			w.WriteHeader(400)
			return
		}
		in.Message = in.Message[n:]
	}
	req := chatQueueRuntimeRequest{in.Turn, in.Message, in.Session}
	if r.URL.Path == "/chat/abort" {
		rt.aborts <- req
		jsonOut(w, 200, map[string]bool{"ok": true, "aborted": true})
		return
	}
	if r.URL.Path != "/chat" {
		rt.t.Errorf("unexpected runtime route %s", r.URL.Path)
		w.WriteHeader(400)
		return
	}
	if in.Turn == "" {
		rt.t.Error("runtime turn missing")
	}
	w.Header().Set("Content-Type", "application/x-ndjson")
	fmt.Fprintln(w, string(mustJSON(map[string]string{"type": "delta", "delta": "partial " + strings.Split(in.Message, "\n")[0]})))
	w.(http.Flusher).Flush()
	rt.requests <- req
	rt.mu.Lock()
	gate := rt.gates[in.Message]
	rt.mu.Unlock()
	if gate != nil {
		select {
		case <-gate:
		case <-r.Context().Done():
			return
		}
	}
	if in.Message == "fail queued" {
		fmt.Fprintln(w, `{"type":"error","status":503,"body":{"error":"fixture failure"}}`)
		return
	}
	fmt.Fprintln(w, string(mustJSON(map[string]string{"type": "delta", "delta": " LATE"})))
	fmt.Fprintln(w, string(mustJSON(map[string]any{"type": "result", "body": map[string]string{"text": "reply " + strings.Split(in.Message, "\n")[0]}})))
}
func (rt *queueRuntimeFixture) hold(message string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	rt.gates[message] = make(chan struct{})
}
func (rt *queueRuntimeFixture) release(message string) {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	if c := rt.gates[message]; c != nil {
		close(c)
		delete(rt.gates, message)
	}
}
func (rt *queueRuntimeFixture) releaseAll() {
	rt.mu.Lock()
	defer rt.mu.Unlock()
	for k, c := range rt.gates {
		close(c)
		delete(rt.gates, k)
	}
}
func (rt *queueRuntimeFixture) next(want string) chatQueueRuntimeRequest {
	rt.t.Helper()
	select {
	case req := <-rt.requests:
		if strings.Split(req.Message, "\n")[0] != want {
			rt.t.Fatalf("FIFO: want %q got %q", want, req.Message)
		}
		return req
	case <-time.After(5 * time.Second):
		rt.t.Fatalf("runtime did not start %q", want)
	}
	return chatQueueRuntimeRequest{}
}
func (rt *queueRuntimeFixture) aborted(want chatQueueRuntimeRequest) {
	rt.t.Helper()
	select {
	case got := <-rt.aborts:
		if got.Turn != want.Turn || got.Session != want.Session {
			rt.t.Fatalf("wrong abort: %+v want %+v", got, want)
		}
	case <-time.After(5 * time.Second):
		rt.t.Fatal("abort missing")
	}
}
func setupQueueRuntime(t *testing.T, a *app) *queueRuntimeFixture {
	rt := &queueRuntimeFixture{t: t, requests: make(chan chatQueueRuntimeRequest, 32), aborts: make(chan chatQueueRuntimeRequest, 32), gates: map[string]chan struct{}{}}
	srv := httptest.NewServer(rt)
	a.runtimeURL = srv.URL
	t.Cleanup(func() { rt.releaseAll(); srv.Close() })
	return rt
}
func (f foregroundTestAPI) asyncSend(message string) <-chan int {
	done := make(chan int, 1)
	go func() {
		r := httptest.NewRequest("POST", "/", bytes.NewReader(mustJSON(map[string]string{"session_id": f.session, "message": message}))).WithContext(context.WithValue(context.Background(), contextKey{}, f.p))
		r.SetPathValue("id", f.bot)
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(f.a.plainChat)).ServeHTTP(w, r)
		done <- w.Code
	}()
	return done
}
func assertAsyncCode(t *testing.T, done <-chan int, want int) {
	t.Helper()
	select {
	case got := <-done:
		if got != want {
			t.Fatalf("async HTTP %d want %d", got, want)
		}
	case <-time.After(8 * time.Second):
		t.Fatal("async chat stuck")
	}
}
func (f foregroundTestAPI) queued(message string, ids []string) string {
	f.t.Helper()
	value := f.send(message, "queue", ids, 202)
	m := value["message"].(map[string]any)
	if value["queued"] != true || m["status"] != "queued" || m["turn_id"] != nil || m["id"] != value["message_id"] || value["session"].(map[string]any)["id"] != f.session {
		f.t.Fatal("bad queued admission", value)
	}
	return m["id"].(string)
}
func (f foregroundTestAPI) waitReply(id, body string) {
	queueEventually(f.t, func() bool {
		return exists(context.Background(), f.a.db, `SELECT 1 FROM session_messages u JOIN session_messages r ON r.reply_to_message_id=u.id AND r.session_id=u.session_id
		WHERE u.id=$1 AND u.status='sent' AND r.content=$2 AND NOT r.interrupted AND r.turn_id=u.turn_id`, id, body)
	})
}
func (f foregroundTestAPI) waitPartial(turn, text string) {
	f.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	var observed string
	for time.Now().Before(deadline) {
		s := f.a.chatStreams.get(f.p.UserID, f.session, turn)
		if s != nil {
			s.mu.Lock()
			observed = string(s.current)
			s.mu.Unlock()
			if observed == text {
				return
			}
		}
		time.Sleep(15 * time.Millisecond)
	}
	f.t.Fatalf("partial %q missing (last %q); messages: %s", text, observed, many(context.Background(), f.a.db, `SELECT role,status,content,error FROM session_messages WHERE session_id=$1 ORDER BY created_at,id`, f.session))
}

func TestForegroundQueueFIFOAttachmentsAndRecovery(t *testing.T) {
	f := newCollaborationFixture(t)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	files := &attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}}
	fileServer := httptest.NewServer(files)
	defer fileServer.Close()
	for _, key := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(key, fileServer.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	rt := setupQueueRuntime(t, f.a)
	defer rt.releaseAll()
	rt.hold("first")
	rt.hold("q1")
	done := api.asyncSend("first")
	first := rt.next("first")
	one := api.queued("q1", nil)
	attachment := api.upload("attached.txt", "exact queued attachment")
	two := api.queued("q2", []string{attachment})
	three := api.queued("q3", nil)
	toDelete := api.upload("cancel.txt", "remove me")
	drop := api.queued("cancel", []string{toDelete})
	f.fact(`SELECT 1 FROM event_outbox WHERE type='message.created' AND resource_id=$1`, two)
	f.fact(`SELECT 1 FROM session_attachments WHERE id=$1 AND message_id=$2`, attachment, two)
	api.call(f.a.cancelQueuedMessage, "DELETE", f.origin, "", drop, 204)
	files.check(t, 1)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE id=$1) AND NOT EXISTS(SELECT 1 FROM session_attachments WHERE id=$2)`, drop, toDelete)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND last_message_preview='q3'`, f.origin)
	if f.a.foregroundDispatcher().claim(f.ctx) != nil {
		t.Fatal("claimed while model active")
	}
	// The durable queue pre-dates dispatcher startup, simulating a new
	// dispatcher discovering committed work after restart. Old failed
	// in-flight sends are not replayed.
	rt.release("first")
	assertAsyncCode(t, done, 200)
	f.fact(`SELECT 1 FROM session_messages WHERE turn_id=$1 AND role='assistant' AND content='reply first'`, first.Turn)
	stop := runForegroundTestQueue(f.a)
	defer stop()
	rt.next("q1")
	api.call(f.a.cancelQueuedMessage, "DELETE", f.origin, "", one, 409)
	rt.release("q1")
	if got := rt.next("q2"); !strings.Contains(got.Message, "exact queued attachment") {
		t.Fatal("bound attachment bytes not re-read", got)
	}
	rt.next("q3")
	api.waitReply(one, "reply q1")
	api.waitReply(two, "reply q2")
	api.waitReply(three, "reply q3")
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL`, f.origin)
	// A failed queued model attempt releases its lease; it cannot strand
	// subsequent items or consume them as part of the failed message.
	rt.hold("before failure")
	before := api.asyncSend("before failure")
	rt.next("before failure")
	failed := api.queued("fail queued", nil)
	after := api.queued("after failure", nil)
	rt.release("before failure")
	assertAsyncCode(t, before, 200)
	rt.next("fail queued")
	rt.next("after failure")
	api.waitReply(after, "reply after failure")
	f.fact(`SELECT 1 FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed'`, failed)
}

func TestForegroundStopInterruptFenceAndPreserveWork(t *testing.T) {
	f := newCollaborationFixture(t)
	collab := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)["id"]
	cj, _ := f.claim()
	worker := f.worker(f.origin, f.bots[0], "desk", "running")
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='running' WHERE id=$1", f.origin)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	rt := setupQueueRuntime(t, f.a)
	defer rt.releaseAll()
	stopQueue := runForegroundTestQueue(f.a)
	defer func() { rt.releaseAll(); stopQueue() }()
	rt.hold("old")
	rt.hold("next")
	done := api.asyncSend("old")
	old := rt.next("old")
	api.waitPartial(old.Turn, "partial old")
	next := api.queued("next", nil)
	resp := api.call(f.a.stopChatSession, "POST", f.origin, "{}", "", 200)
	if resp["stopped_turn_id"] != old.Turn || resp["interrupted_message_id"] == "" || resp["session"].(map[string]any)["status"] != "running" {
		t.Fatal(resp)
	}
	rt.aborted(old)
	nextTurn := rt.next("next")
	retryStop := api.call(f.a.stopChatSession, "POST", f.origin, string(mustJSON(map[string]string{"turn_id": old.Turn})), "", 200)
	if retryStop["stopped_turn_id"] != "" {
		t.Fatal("late duplicate stop interrupted successor", retryStop)
	}
	rt.release("old")
	assertAsyncCode(t, done, 409)
	f.fact(`SELECT 1 FROM session_messages u JOIN session_messages r ON r.reply_to_message_id=u.id WHERE u.turn_id=$1 AND u.status='sent' AND r.interrupted AND r.content='partial old'`, old.Turn)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE turn_id=$1 AND role='assistant' AND content<>'partial old')`, old.Turn)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, worker)
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='running'`, collab)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2`, cj.Session, cj.Turn)
	qA := api.queued("a", nil)
	qB := api.queued("b", nil)
	api.waitPartial(nextTurn.Turn, "partial next")
	rt.hold("new")
	interrupt := api.send("new", "interrupt", nil, 202)
	if interrupt["queued"] != false || interrupt["message"].(map[string]any)["status"] != "sent" {
		t.Fatal(interrupt)
	}
	rt.aborted(nextTurn)
	newTurn := rt.next("new")
	rt.release("next")
	api.waitPartial(newTurn.Turn, "partial new")
	rt.hold("b")
	selected := api.call(f.a.interruptWithQueuedMessage, "POST", f.origin, "", qB, 202)
	if selected["message_id"] != qB || selected["queued"] != false {
		t.Fatal(selected)
	}
	rt.aborted(newTurn)
	bTurn := rt.next("b")
	rt.release("new")
	f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND status='queued'`, qA)
	f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND status='sent'`, next)
	f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND status='sent' AND turn_id=$2`, qB, bTurn.Turn)
	rt.release("b")
	rt.next("a")
	api.waitReply(qB, "reply b")
	api.waitReply(qA, "reply a")
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, worker)
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='running'`, collab)
	// Idempotent on idle, including sessions running only background work.
	for range 2 {
		result := api.call(f.a.stopChatSession, "POST", f.origin, "{}", "", 200)
		if result["stopped_turn_id"] != "" {
			t.Fatal(result)
		}
	}
	// Optional cancellation clears retained queued items and leaves an empty
	// interrupted turn with its user message sent, not failed or sending.
	rt.hold("clear")
	clearDone := api.asyncSend("clear")
	clearTurn := rt.next("clear")
	api.waitPartial(clearTurn.Turn, "partial clear")
	clearID := api.queued("remove me", nil)
	result := api.call(f.a.stopChatSession, "POST", f.origin, `{"cancel_queued":true}`, "", 200)
	if result["canceled_queued"] != float64(1) {
		t.Fatal(result)
	}
	rt.aborted(clearTurn)
	rt.release("clear")
	assertAsyncCode(t, clearDone, 409)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE id=$1)`, clearID)
}

func TestForegroundQueueRecoverAbandonedTurnAndEmptyStop(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	rt := setupQueueRuntime(t, f.a)
	old := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id) VALUES($1,$2,'user','abandoned','sending',$3)`, old, f.origin, f.turn)
	next := api.queued("survives restart", nil)
	// Startup owns no in-memory turn state. Recover the persisted lease
	// and leave the queued user message available to a new process.
	f.a.recoverChatTurns(f.ctx)
	rt.aborted(chatQueueRuntimeRequest{Turn: f.turn, Session: digest("plain-chat|" + f.p.Subject + "|" + f.origin)})
	f.fact(`SELECT 1 FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed'`, old)
	stop := runForegroundTestQueue(f.a)
	defer stop()
	rt.next("survives restart")
	api.waitReply(next, "reply survives restart")
	turn, msg := id(), id()
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1`, f.origin, turn)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id) VALUES($1,$2,'user','just sent','sending',$3)`, msg, f.origin, turn)
	result := api.call(f.a.stopChatSession, "POST", f.origin, "", "", 200)
	rt.aborted(chatQueueRuntimeRequest{Turn: turn, Session: digest("plain-chat|" + f.p.Subject + "|" + f.origin)})
	if result["interrupted_message_id"] != "" || result["stopped_turn_id"] != turn {
		t.Fatal(result)
	}
	f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND status='sent'`, msg)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE turn_id=$1 AND role='assistant')`, turn)
}

func TestForegroundStopActiveCollaborationKeepsRequest(t *testing.T) {
	f := newCollaborationFixture(t)
	collab := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)["id"]
	job, _ := f.claim()
	api := foregroundTestAPI{t, f.a, f.p, job.Bot, job.Session}
	rt := setupQueueRuntime(t, f.a)
	s := f.a.chatStreams.start(nil, f.p.UserID, job.Bot, job.Session, job.Turn)
	s.append("partial collaboration", false)
	work := f.worker(job.Session, job.Bot, "desk", "running")
	api.call(f.a.stopChatSession, "POST", job.Session, "{}", "", 200)
	rt.aborted(chatQueueRuntimeRequest{Turn: job.Turn, Session: digest("plain-chat|" + f.p.Subject + "|" + job.Session)})
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='running'`, collab)
	f.fact(`SELECT 1 FROM bot_collaboration_turns WHERE collaboration_id=$1 AND turn_id IS NULL AND id<>$2`, collab, job.ID)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, work)
	f.fact(`SELECT 1 FROM session_messages WHERE turn_id=$1 AND interrupted AND content='partial collaboration'`, job.Turn)
	if !f.a.collaborationDispatcher().saveOutcome(job, chatModelReply{Text: "late collaboration"}, nil) {
		t.Fatal("old outcome not fenced")
	}
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='running'`, collab)
	exec(f.ctx, f.a.db, `UPDATE bot_collaboration_turns SET available_at=now() WHERE collaboration_id=$1`, collab)
	retry := f.a.collaborationDispatcher().claim(f.ctx)
	if retry == nil || retry.Turn == job.Turn || retry.ID == job.ID {
		t.Fatal("collaboration request lost", retry)
	}
}

func TestForegroundQueueEventsReachBothNotificationClients(t *testing.T) {
	t.Run("existing", func(t *testing.T) { testForegroundQueueEventsReachBothNotificationClients(t, false) })
	t.Run("lazy first", func(t *testing.T) { testForegroundQueueEventsReachBothNotificationClients(t, true) })
}

func testForegroundQueueEventsReachBothNotificationClients(t *testing.T, lazy bool) {
	f := newCollaborationFixture(t)
	ctx, cancel := context.WithTimeout(f.ctx, 10*time.Second)
	defer cancel()
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	var bus eventbus.Bus = &eventbus.Memory{}
	if addr := os.Getenv("SKIFF_TEST_REDIS_ADDR"); addr != "" {
		bus = eventbus.Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: "skiff:test-queue:" + id()}
	}
	hub := &notification.Hub{}
	go hub.Run(ctx, bus)
	queueEventually(t, hub.Ready)
	svc := notification.Service{Hub: hub, Authenticate: func(*http.Request) (string, time.Time, bool) { return f.p.UserID, f.p.Expires, true }}
	srv := httptest.NewServer(svc.Handler())
	defer srv.Close()
	var scanners []*bufio.Scanner
	for range 2 {
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/notifications/stream", nil)
		must(err)
		resp, err := srv.Client().Do(req)
		must(err)
		defer resp.Body.Close()
		if resp.StatusCode != 200 {
			t.Fatal(resp.Status)
		}
		scanners = append(scanners, bufio.NewScanner(resp.Body))
	}
	exec(ctx, f.a.db, "DELETE FROM event_outbox")
	var queued string
	if lazy {
		api.session = id()
		key := id()
		body := lazyChatBody(api.session, key, "multi-client")
		queued = requireReceipt(t, api.call(f.a.plainChat, "POST", api.bot, body, "", 202), api.session, "multi-client")
		if replayed := requireReceipt(t, api.call(f.a.plainChat, "POST", api.bot, body, "", 202), api.session, "multi-client"); replayed != queued {
			t.Fatal("lazy replay changed message ID")
		}
	} else {
		queued = api.queued("multi-client", nil)
	}
	flush := func() {
		for {
			n, err := eventbus.DispatchBatch(ctx, f.a.db, bus)
			must(err)
			if n < 100 {
				return
			}
		}
	}
	flush()
	observe := func(scan *bufio.Scanner) {
		seenMessage, seenSession := false, false
		for scan.Scan() {
			if !strings.HasPrefix(scan.Text(), "data: ") {
				continue
			}
			var e eventbus.Event
			if json.Unmarshal([]byte(strings.TrimPrefix(scan.Text(), "data: ")), &e) != nil {
				continue
			}
			if e.Type == "message.created" && e.ResourceID == queued {
				seenMessage = true
			}
			if e.Type == "session.updated" && e.ResourceID == api.session {
				seenSession = true
			}
			if seenMessage && seenSession {
				return
			}
		}
		t.Fatal("missing queued message/session SSE invalidation", scan.Err())
	}
	for _, scan := range scanners {
		observe(scan)
	}
	api.call(f.a.cancelQueuedMessage, "DELETE", api.session, "", queued, 204)
	flush()
	for _, scan := range scanners {
		observe(scan)
	}
}
