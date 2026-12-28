package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"github.com/antu58/paico/packages/protocol"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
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
	return f.call(f.a.plainChat, "POST", f.bot, string(mustJSON(map[string]any{"client_message_id": id(), "session_id": f.session, "message": message, "delivery": delivery, "attachment_ids": attachments})), "", want)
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
	must(m.WriteField("target_node_id", "fixture-host"))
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

type chatQueueRuntimeRequest struct {
	Turn, Message, Session string
	start                  protocol.TurnStartPayload
}
type queueRuntimeFixture struct {
	t        *testing.T
	requests chan chatQueueRuntimeRequest
	aborts   chan chatQueueRuntimeRequest
	mu       sync.Mutex
	gates    map[string]chan struct{}
	failOnce map[string]bool
}

var queuePeers sync.Map

func (rt *queueRuntimeFixture) handle(m protocol.Message, send func(protocol.Message) error) {
	req := chatQueueRuntimeRequest{Turn: m.TurnID, Session: m.SessionID}
	if m.Type == protocol.TurnCancel {
		rt.aborts <- req
		return
	}
	var start protocol.TurnStartPayload
	var data struct{ Message string }
	must(json.Unmarshal(m.Payload, &start))
	must(json.Unmarshal(start.Input, &data))
	req.start = start
	req.Message = data.Message
	if len(start.Resources) > 0 {
		req.Message += "\n" + string(mustJSON(start.Resources))
	}
	partial := "partial " + data.Message
	_ = send(hostEnvelope(protocol.TurnStream, m, protocol.TurnStreamPayload{Seq: 1, Text: &partial}))
	rt.requests <- req
	rt.mu.Lock()
	gate := rt.gates[data.Message]
	fail := rt.failOnce[data.Message]
	delete(rt.failOnce, data.Message)
	rt.mu.Unlock()
	go func() {
		if gate != nil {
			<-gate
		}
		reply := "reply " + data.Message
		status := "succeeded"
		if fail {
			status = "failed"
		}
		_ = send(hostEnvelope(protocol.TurnFinish, m, protocol.TurnFinishPayload{Seq: 2, Status: status, Text: &reply}))
	}()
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
	rt := &queueRuntimeFixture{t: t, requests: make(chan chatQueueRuntimeRequest, 32), aborts: make(chan chatQueueRuntimeRequest, 32), gates: map[string]chan struct{}{}, failOnce: map[string]bool{"fail queued": true}}
	queuePeers.Store(a, rt.handle)
	t.Cleanup(func() { queuePeers.Delete(a); rt.releaseAll() })
	return rt
}
func (f foregroundTestAPI) asyncSend(message string) <-chan int {
	return f.asyncDelivery(message, "queue")
}
func (f foregroundTestAPI) asyncDelivery(message, delivery string) <-chan int {
	done := make(chan int, 1)
	go func() {
		r := httptest.NewRequest("POST", "/", bytes.NewReader(mustJSON(map[string]string{"client_message_id": id(), "session_id": f.session, "message": message, "delivery": delivery}))).WithContext(context.WithValue(context.Background(), contextKey{}, f.p))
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
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE id=$1) AND NOT EXISTS(SELECT 1 FROM session_attachments WHERE id=$2 UNION ALL SELECT 1 FROM chat_uploads WHERE id=$2)`, drop, toDelete)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND last_message_preview='q3'`, f.origin)
	if f.a.foregroundDispatcher().claim(f.ctx) != nil {
		t.Fatal("claimed while model active")
	}
	// The durable queue pre-dates dispatcher startup, simulating a new
	// dispatcher discovering committed work after restart. Old failed
	// in-flight sends are not replayed.
	rt.release("first")
	assertAsyncCode(t, done, 202)
	queueEventually(t, func() bool {
		return exists(f.ctx, f.a.db, `SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant' AND content='reply first'`, first.Turn)
	})
	stop := runForegroundTestQueue(f.a)
	defer stop()
	rt.next("q1")
	api.call(f.a.cancelQueuedMessage, "DELETE", f.origin, "", one, 409)
	rt.release("q1")
	if got := rt.next("q2"); !strings.Contains(got.Message, "attached.txt") || !strings.Contains(got.Message, attachment) || strings.Contains(got.Message, "exact queued attachment") {
		t.Fatal("expected bound attachment reference only", got)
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
	assertAsyncCode(t, before, 202)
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
	assertAsyncCode(t, done, 202)
	f.fact(`SELECT 1 FROM session_messages u JOIN session_messages r ON r.reply_to_message_id=u.id WHERE u.turn_id=$1 AND u.status='sent' AND r.interrupted AND r.content='partial old'`, old.Turn)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE turn_id=$1 AND role='assistant' AND content<>'partial old')`, old.Turn)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, worker)
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='running'`, collab)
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
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='running'`, collab)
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
	assertAsyncCode(t, clearDone, 202)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE id=$1)`, clearID)
}

func TestForegroundQueueRecoverAbandonedTurnAndEmptyStop(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	rt := setupQueueRuntime(t, f.a)
	old := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id) VALUES($1,$2,'user','abandoned','sending',$3)`, old, f.origin, f.turn)
	next := api.queued("survives restart", nil)
	// Restart loses the reservation: keep the failed input for explicit retry.
	f.a.recoverChatTurns(f.ctx)
	f.fact(`SELECT 1 FROM session_messages WHERE role='assistant' AND queue_input->>'failed_source'=$1 AND status='failed'`, old)
	stop := runForegroundTestQueue(f.a)
	defer stop()
	f.fact("SELECT FROM session_messages WHERE id=$1 AND status='failed' AND error='PAI_HOST_OFFLINE'", next)
	select {
	case <-rt.requests:
		t.Fatal("resent after restart")
	default:
	}
	turn, msg := id(), id()
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1`, f.origin, turn)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id) VALUES($1,$2,'user','just sent','sending',$3)`, msg, f.origin, turn)
	result := api.call(f.a.stopChatSession, "POST", f.origin, "", "", 200)
	if result["interrupted_message_id"] != "" || result["stopped_turn_id"] != turn {
		t.Fatal(result)
	}
	f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND status='sent'`, msg)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE turn_id=$1 AND role='assistant')`, turn)
}

func TestForegroundStopFencesCardAndDescendants(t *testing.T) {
	f := newCollaborationFixture(t)
	collab := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)["id"]
	job, _ := f.claim()
	api := foregroundTestAPI{t, f.a, f.p, job.Bot, job.Session}
	rt := setupQueueRuntime(t, f.a)
	rt.hold(job.Prompt)
	f.a.collaborationDispatcher().runJob(f.ctx, job)
	rt.next(strings.Split(job.Prompt, "\n")[0])
	if f.a.chatStreams.get(f.p.UserID, job.Session, job.Turn) != nil {
		t.Fatal("internal collaboration streamed")
	}
	work := f.worker(job.Session, job.Bot, "desk", "running")
	api.call(f.a.stopChatSession, "POST", job.Session, "{}", "", 200)
	rt.aborted(chatQueueRuntimeRequest{Turn: job.Turn, Session: job.Session})
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='canceled'", collab)
	f.fact("SELECT FROM workers WHERE id=$1 AND status='canceled'", work)
	f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND content<>'' HAVING count(*)=0", job.Turn)
	if f.a.collaborationDispatcher().saveOutcome(job, chatModelReply{Text: "late"}, nil) {
		t.Fatal("late result accepted")
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id IN ($1,$2))", collab, work)
	if f.a.collaborationDispatcher().claim(f.ctx) != nil {
		t.Fatal("canceled work reclaimed")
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
	bus := testLiveBus(t, "skiff:test-queue:")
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
		body := string(mustJSON(map[string]any{"new_session_id": api.session, "client_message_id": key, "message": "multi-client", "explicit_queue": true}))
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

func TestRapidImageInterrupt(t *testing.T) {
	f := newCollaborationFixture(t)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	files := httptest.NewServer(&attachmentFileFixture{t: t, objects: map[string]*storedFixtureAttachment{}})
	defer files.Close()
	for _, key := range []string{"FILE_CONTROL_URL", "FILE_DATA_URL", "FILE_IDENTITY_URL"} {
		t.Setenv(key, files.URL)
	}
	t.Setenv("FILE_SEED_CLIENT_SECRET", "fixture-only")
	png, err := base64.StdEncoding.DecodeString("iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aY1cAAAAASUVORK5CYII=")
	must(err)
	img := api.upload("test.png", string(png))
	rt := setupQueueRuntime(t, f.a)
	defer rt.releaseAll()
	rt.hold("A")
	rt.hold("B")
	api.send("A", "interrupt", nil, 202)
	a := rt.next("A")
	api.waitPartial(a.Turn, "partial A")
	api.send("B", "interrupt", []string{img}, 202)
	rt.aborted(a)
	b := rt.next("B")
	c := api.send("C", "interrupt", nil, 202)
	rt.aborted(b)
	d := rt.next("C").start
	rt.release("B")
	rt.release("A")
	api.waitReply(c["message_id"].(string), "reply C")
	if len(d.Resources) != 1 || !strings.Contains(string(d.Resources[0]), digest(string(png))) || !strings.Contains(string(d.Resources[0]), img) {
		t.Fatal("missing original image or digest")
	}
	var got []string
	for _, raw := range d.History {
		var m struct{ Role, Content string }
		must(json.Unmarshal(raw, &m))
		if m.Role != "user" {
			t.Fatal("uncommitted assistant in prompt")
		}
		got = append(got, m.Content)
	}
	if strings.Join(got, ",") != "A,B" {
		t.Fatalf("want A,B got %q", got)
	}
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND NOT interrupted HAVING count(*)=1", f.origin)
}

func TestUnansweredImages(t *testing.T) {
	t.Run("count", func(t *testing.T) { unansweredImages(t, 100, 5) })
	t.Run("bytes", func(t *testing.T) { unansweredImages(t, 10<<20, 4) })
}

func unansweredImages(t *testing.T, size, want int) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	rt := setupQueueRuntime(t, f.a)
	defer rt.releaseAll()
	rt.mu.Lock()
	rt.failOnce["second"] = true
	rt.mu.Unlock()
	images := func(prefix string) []string {
		var ids []string
		for i := 0; i < 3; i++ {
			key := id()
			ids = append(ids, key)
			exec(f.ctx, f.a.db, `INSERT INTO chat_uploads(id,user_id,node_id,session_id,filename,size_bytes,sha256,saved_path) VALUES($1,$2,'fixture-host',$3,$4,$7,$5,$6)`, key, f.p.UserID, f.origin, prefix+".png", digest(key), "/managed/"+key, size)
			exec(f.ctx, f.a.db, `INSERT INTO session_attachments(id,user_id,bot_id,session_id,file_object_id,file_batch_id,file_upload_id,filename,mime_type,size_bytes,kind) VALUES($1,$2,$3,$4,$1,$1,$1,$5,'image/png',$6,'image')`, key, f.p.UserID, api.bot, f.origin, prefix+".png", size)
		}
		return ids
	}
	rt.hold("first")
	api.send("first", "interrupt", images("old"), 202)
	a := rt.next("first")
	current := images("new")
	api.send("second", "interrupt", current, 202)
	rt.aborted(a)
	check := func(start protocol.TurnStartPayload) {
		if len(start.Resources) != want || !strings.Contains(string(start.Input), "omitted_history_images") {
			t.Errorf("history not bounded or omission hidden: %d", len(start.Resources))
		}
		for _, key := range current {
			if !strings.Contains(string(mustJSON(start.Resources)), key) {
				t.Error("lost recent image")
			}
		}
	}
	queueEventually(t, func() bool {
		return !exists(f.ctx, f.a.db, "SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NOT NULL", f.origin)
	})
	if len(rt.requests) > 0 {
		check(rt.next("second").start)
	} else {
		t.Error("second failed before inference")
	}
	last := api.send("text", "queue", nil, 202)
	d := rt.next("text").start
	check(d)
	if len(d.History) != 2 || !strings.Contains(string(d.History[1]), "second") {
		t.Fatal("lost pending text")
	}
	api.waitReply(last["message_id"].(string), "reply text")
	after := api.send("after", "queue", nil, 202)
	api.waitReply(after["message_id"].(string), "reply after")
	if len(rt.next("after").start.Resources) != 0 {
		t.Fatal("carried images past answer")
	}
}

func TestLateChat(t *testing.T) {
	for _, kind := range []string{"interrupt", "promote", "archived"} {
		t.Run(kind, func(t *testing.T) {
			f := newCollaborationFixture(t)
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
			body := string(mustJSON(map[string]string{"session_id": f.origin, "message": "old", "client_message_id": id(), "delivery": "interrupt", "turn_id": id()}))
			switch kind {
			case "archived":
				topics := topicTest{f}
				topics.main()
				api.session = topics.request("POST", "bots/"+api.bot+"/topics", map[string]string{"title": "Late"}, 201)["id"].(string)
				f.a.changeTopic(f.ctx, f.p, api.session, true, nil)
				api.send("late", "queue", nil, 409)
				f.fact("SELECT 1 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1)", api.session)
			case "interrupt":
				api.call(f.a.plainChat, "POST", api.bot, body, "", 409)
			case "promote":
				mid := api.send("queued", "queue", nil, 202)["message_id"].(string)
				api.call(f.a.interruptWithQueuedMessage, "POST", api.session, string(mustJSON(map[string]string{"turn_id": id()})), mid, 409)
				f.fact("SELECT FROM session_messages WHERE id=$1 AND status='queued'", mid)
			}
			f.fact("SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id=$2", f.origin, f.turn)
		})
	}
}
