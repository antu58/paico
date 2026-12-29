package notification

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/server/eventbus"
)

func TestPushFailureLogsNoPrivatePayload(t *testing.T) {
	var b bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&b)
	defer log.SetOutput(prev)
	d := PushDispatcher{subjects: &subjectCache{lookup: func(context.Context, string) (string, error) { return "subject", nil }}, resolve: func(context.Context, pushCandidate) (pushNotice, error) {
		return pushNotice{}, errors.New("private message Bearer test-secret /data/private")
	}}
	d.dispatch(context.Background(), pushCandidate{id: "123", resourceID: "secret", decision: "private message"})
	if !strings.Contains(b.String(), "event=offline_push class=event_lookup_failed request_id=123") || strings.Contains(b.String(), "private") || strings.Contains(b.String(), "secret") {
		t.Fatal(b.String())
	}
}

func TestSSEIdleWriteDeadline(t *testing.T) {
	hub := &Hub{}
	hub.setReady(true)
	// The per-frame write budget is 5s. Idle time must not spend it.
	service := Service{Hub: hub, Heartbeat: 5500 * time.Millisecond,
		Authenticate: func(*http.Request) (string, time.Time, bool) { return "owner", time.Now().Add(time.Minute), true }}
	server := httptest.NewUnstartedServer(service.Handler())
	server.EnableHTTP2 = true
	server.StartTLS()
	defer server.Close()
	client := server.Client()
	client.Timeout = 9 * time.Second
	res, err := client.Get(server.URL + "/notifications/stream")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	scan := bufio.NewScanner(res.Body)
	for _, want := range []string{"event: ready", `data: {"protocol_version":1,"requires_snapshot":true}`, "", ": keepalive"} {
		if !scan.Scan() || scan.Text() != want {
			t.Fatalf("%s missing %q after idle: %v", res.Proto, want, scan.Err())
		}
	}
}

func TestSSEIsolationHeartbeatAndDisconnect(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bus, hub := &eventbus.Memory{}, &Hub{}
	go hub.Run(ctx, bus)
	deadline := time.Now().Add(time.Second)
	for !hub.Ready() && time.Now().Before(deadline) {
		time.Sleep(time.Millisecond)
	}
	service := Service{Hub: hub, Heartbeat: 20 * time.Millisecond, MaxLifetime: time.Second,
		Authenticate: func(r *http.Request) (string, time.Time, bool) {
			user := r.Header.Get("Authorization")
			return user, time.Now().Add(time.Minute), user == "a" || user == "b"
		}}
	server := httptest.NewServer(service.Handler())
	defer server.Close()
	client := &http.Client{Timeout: 2 * time.Second}
	response, err := client.Get(server.URL + "/notifications/stream")
	if err != nil || response.StatusCode != 401 {
		t.Fatalf("unauthorized: %v", err)
	}
	response.Body.Close()
	type stream struct {
		reader *bufio.Reader
		close  func() error
	}
	open := func(user string) stream {
		t.Helper()
		req, _ := http.NewRequest("GET", server.URL+"/notifications/stream?user_id=forged", nil)
		req.Header.Set("Authorization", user)
		res, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != 200 || !strings.HasPrefix(res.Header.Get("Content-Type"), "text/event-stream") {
			res.Body.Close()
			t.Fatal(res.StatusCode)
		}
		r := bufio.NewReader(res.Body)
		for expected := range 3 {
			line, err := r.ReadString('\n')
			if err != nil || (expected == 0 && line != "event: ready\n") {
				t.Fatalf("invalid ready frame %q %v", line, err)
			}
		}
		return stream{r, res.Body.Close}
	}
	a1, a2, b := open("a"), open("a"), open("b")
	defer a1.close()
	defer a2.close()
	defer b.close()
	e := eventbus.Event{ID: "1", UserID: "a", Type: "node.registered", ResourceType: "node", ResourceID: "one", Payload: json.RawMessage(`{}`)}
	if err := bus.Publish(ctx, e); err != nil {
		t.Fatal(err)
	}
	readEvent := func(s stream, want string) {
		t.Helper()
		for {
			line, err := s.reader.ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			if strings.HasPrefix(line, "data: ") {
				var got eventbus.Event
				if err = json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &got); err != nil || got.UserID != want {
					t.Fatalf("wrong recipient %v %v", got, err)
				}
				return
			}
		}
	}
	readEvent(a1, "a")
	readEvent(a2, "a")
	line, err := b.reader.ReadString('\n')
	if err != nil || line != ": keepalive\n" {
		t.Fatalf("other user received event or missing heartbeat: %q %v", line, err)
	}
	e.ID, e.UserID = "2", "b"
	if err := bus.Publish(ctx, e); err != nil {
		t.Fatal(err)
	}
	readEvent(b, "b")
	_ = a1.close()
	for until := time.Now().Add(time.Second); time.Now().Before(until); {
		hub.mu.Lock()
		n := len(hub.users["a"])
		hub.mu.Unlock()
		if n == 1 {
			cancel() // transport loss closes the other streams for snapshot recovery
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("disconnected subscriber leaked")
}

func TestGatewayAuthRejectsForgedIdentity(t *testing.T) {
	auth := GatewayAuth(nil, "172.31.57.10", "http://issuer")
	req := httptest.NewRequest("GET", "/notifications/stream", nil)
	req.RemoteAddr = "172.31.57.99:12345"
	for k, v := range map[string]string{
		"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": "streamWorkspaceEvents",
		"X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1",
		"X-Gateway-Principal-Type": "user", "X-Gateway-Issuer": "http://issuer",
		"X-User-Subject": "test", "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339),
	} {
		req.Header.Set(k, v)
	}
	if _, _, ok := auth(req); ok {
		t.Fatal("untrusted peer accepted")
	}
	req.RemoteAddr = "172.31.57.10:12345"
	req.Header.Add("X-User-Subject", "forged")
	if _, _, ok := auth(req); ok {
		t.Fatal("ambiguous principal accepted")
	}
}

func TestSlowSubscriberIsDisconnected(t *testing.T) {
	h := &Hub{}
	h.setReady(true)
	ch, unsubscribe, _ := h.subscribe("a")
	defer unsubscribe()
	for i := range 200 {
		h.deliver(eventbus.Event{ID: fmt.Sprint(i), UserID: "a"})
	}
	count := 0
	for range ch {
		count++
	}
	if count != 128 {
		t.Fatal(count)
	}
}

func TestChatStreamOptInAndSlowClients(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bus, hub := &eventbus.Memory{}, &Hub{}
	go hub.Run(ctx, bus)
	for deadline := time.Now().Add(time.Second); !hub.Ready(); {
		if time.Now().After(deadline) {
			t.Fatal("Hub did not start")
		}
		time.Sleep(time.Millisecond)
	}
	service := Service{Hub: hub, Heartbeat: 15 * time.Millisecond, MaxLifetime: 3 * time.Second,
		Authenticate: func(r *http.Request) (string, time.Time, bool) {
			user := r.Header.Get("Authorization")
			return user, time.Now().Add(time.Minute), user == "a" || user == "b"
		}}
	srv := httptest.NewServer(service.Handler())
	defer srv.Close()
	client := &http.Client{Timeout: 4 * time.Second}
	open := func(user, features string) *bufio.Reader {
		t.Helper()
		req, _ := http.NewRequest("GET", srv.URL+"/notifications/stream", nil)
		req.Header.Set("Authorization", user)
		req.Header.Set("X-Skiff-Notification-Features", features)
		response, err := client.Do(req)
		if err != nil || response.StatusCode != 200 {
			t.Fatal(response, err)
		}
		t.Cleanup(func() { response.Body.Close() })
		r := bufio.NewReader(response.Body)
		for range 3 {
			if _, err := r.ReadString('\n'); err != nil {
				t.Fatal(err)
			}
		}
		return r
	}
	newA := open("a", "another-feature, chat-stream-v1")
	oldA := open("a", "")
	newB := open("b", "chat-stream-v1")
	e := eventbus.Event{ID: "1", UserID: "a", Type: "chat.stream.delta", ResourceType: "session", ResourceID: "s", Payload: json.RawMessage(`{"delta":"private"}`)}
	if err := bus.Publish(ctx, e); err != nil {
		t.Fatal(err)
	}
	for {
		line, err := newA.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "event: chat.stream.delta\n" {
			break
		}
	}
	for _, reader := range []*bufio.Reader{oldA, newB} {
		line, err := reader.ReadString('\n')
		if err != nil || line != ": keepalive\n" {
			t.Fatalf("unexpected chat stream on old/different-user connection: %q %v", line, err)
		}
	}
	// The Hub must drop a slow opted-in subscriber, not slow model fanout
	// or unnecessarily disconnect a legacy subscription.
	stalled, unsubscribe, _ := hub.subscribe("slow", true)
	defer unsubscribe()
	legacy, closeLegacy, _ := hub.subscribe("slow")
	defer closeLegacy()
	e.UserID = "slow"
	for range 200 {
		hub.deliver(e)
	}
	count := 0
	for range stalled {
		count++
	}
	if count != 128 {
		t.Fatal("unexpected slow stream buffer", count)
	}
	select {
	case <-legacy:
		t.Fatal("legacy subscriber should not be affected by stream fragments")
	default:
	}
	cancel() // close HTTP SSE connections before httptest server cleanup
}

func TestMemoryUpdateSSEOnly(t *testing.T) {
	run := func(t *testing.T, bus eventbus.Bus) {
		t.Helper()
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		// Observe exactly which events would enter the offline queue. There is
		// no worker here, so even accidental candidate admission is visible.
		push := &PushDispatcher{queue: make(chan pushCandidate, 16)}
		hub := &Hub{Push: push}
		done := make(chan struct{})
		go func() {
			defer close(done)
			hub.Run(ctx, bus)
		}()
		defer func() { cancel(); <-done }()
		for deadline := time.Now().Add(time.Second); !hub.Ready(); {
			if time.Now().After(deadline) {
				t.Fatal("Hub did not start")
			}
			time.Sleep(time.Millisecond)
		}
		service := Service{Hub: hub, Heartbeat: 20 * time.Millisecond, MaxLifetime: 4 * time.Second,
			Authenticate: func(r *http.Request) (string, time.Time, bool) {
				user := r.Header.Get("Authorization")
				return user, time.Now().Add(time.Minute), user == "a" || user == "b"
			}}
		server := httptest.NewServer(service.Handler())
		defer func() { cancel(); server.Close() }()
		client := &http.Client{Timeout: 5 * time.Second}
		open := func(user, features string) *bufio.Reader {
			t.Helper()
			req, _ := http.NewRequestWithContext(ctx, "GET", server.URL+"/notifications/stream", nil)
			req.Header.Set("Authorization", user)
			req.Header.Set("X-Skiff-Notification-Features", features)
			response, err := client.Do(req)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { response.Body.Close() })
			if response.StatusCode != http.StatusOK {
				t.Fatal(response.StatusCode)
			}
			r := bufio.NewReader(response.Body)
			for n := range 3 {
				line, err := r.ReadString('\n')
				if err != nil || n == 0 && line != "event: ready\n" {
					t.Fatalf("invalid ready frame %q: %v", line, err)
				}
			}
			return r
		}
		legacy, optIn, other := open("a", ""), open("a", "chat-stream-v1"), open("b", "chat-stream-v1")

		next := func(r *bufio.Reader, want eventbus.Event) {
			t.Helper()
			read := func() string {
				t.Helper()
				line, err := r.ReadString('\n')
				if err != nil {
					t.Fatal(err)
				}
				return line
			}
			line := read()
			for line == "\n" || line == ": keepalive\n" {
				line = read()
			}
			if line != "id: "+want.ID+"\n" || read() != "event: "+want.Type+"\n" {
				t.Fatalf("unexpected SSE event; id line %q, want ID %s and type %s", line, want.ID, want.Type)
			}
			var got eventbus.Event
			if err := json.Unmarshal([]byte(strings.TrimPrefix(read(), "data: ")), &got); err != nil ||
				got.ID != want.ID || got.Type != want.Type || got.UserID != want.UserID ||
				got.ResourceType != want.ResourceType || got.ResourceID != want.ResourceID || string(got.Payload) != string(want.Payload) {
				t.Fatalf("unexpected SSE envelope: %+v, want %+v, err %v", got, want, err)
			}
		}
		e := eventbus.Event{ID: "1", UserID: "a", Type: "message.created", ResourceType: "message", ResourceID: "event", Payload: json.RawMessage(`{"session_id":"session","role":"system","operation":"insert","memory_update":{"added":0,"edited":1,"removed":0}}`)}
		if err := bus.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
		next(legacy, e)
		next(optIn, e)
		e.ID, e.ResourceID = "2", "compacted"
		e.Payload = json.RawMessage(`{"session_id":"session","role":"system","operation":"insert","context_compaction":{"summarized_messages":18}}`)
		if err := bus.Publish(ctx, e); err != nil {
			t.Fatal(err)
		}
		next(legacy, e)
		next(optIn, e)
		// A subsequent event to b acts as an ordering barrier. Its first
		// business frame must be its own event, never account a's save state.
		barrier := eventbus.Event{ID: "4", UserID: "b", Type: "message.created", ResourceType: "message", ResourceID: "message", Payload: json.RawMessage(`{"operation":"insert","role":"assistant"}`)}
		if err := bus.Publish(ctx, barrier); err != nil {
			t.Fatal(err)
		}
		next(other, barrier)
		if len(push.queue) != 0 {
			t.Fatalf("SSE-only events queued %d push candidates", len(push.queue))
		}
	}
	t.Run("memory", func(t *testing.T) { run(t, &eventbus.Memory{}) })
	t.Run("redis", func(t *testing.T) {
		addr := os.Getenv("SKIFF_TEST_REDIS_ADDR")
		if addr == "" {
			t.Skip("set SKIFF_TEST_REDIS_ADDR")
		}
		bus := &eventbus.Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: fmt.Sprintf("skiff:test:memory-save:%d", time.Now().UnixNano())}
		defer bus.Close()
		run(t, bus)
	})
}

func TestBrowserOSPresencePayload(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bus, hub := &eventbus.Memory{}, &Hub{}
	hub.setReady(true)
	events, err := bus.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	service := Service{Hub: hub, PresenceBus: bus, Heartbeat: 10 * time.Millisecond, MaxLifetime: time.Second,
		Authenticate: func(*http.Request) (string, time.Time, bool) { return "user", time.Now().Add(time.Minute), true }}
	req := httptest.NewRequest("GET", "/notifications/stream", nil).WithContext(ctx)
	req.Header.Set("X-Skiff-Browser-Id", strings.Repeat("a", 32))
	req.Header.Set("X-Skiff-Browser-Name", "Safari")
	// Actual HTTP rejects raw newlines in headers; exercise the application
	// sanitizer directly as well, including a multibyte truncation boundary.
	prefix := "macOS <b>fixture</b> "
	req.Header.Set("X-Skiff-Browser-OS", " "+prefix+"\x00\r\n"+strings.Repeat("界", 50))
	want := prefix + strings.Repeat("界", (128-len(prefix))/3)
	done := make(chan struct{})
	go func() {
		defer close(done)
		service.Handler().ServeHTTP(httptest.NewRecorder(), req)
	}()
	defer func() { cancel(); <-done }()
	for _, action := range []string{"connected", "heartbeat"} {
		select {
		case event := <-events:
			var payload map[string]any
			if err := json.Unmarshal(event.Payload, &payload); err != nil || event.Type != "presence.browser."+action || payload["os_version"] != want || strings.Contains(string(event.Payload), "<b>") {
				t.Fatalf("unexpected presence payload: %+v %v", event, err)
			}
		case <-time.After(time.Second):
			t.Fatalf("missing presence %s event", action)
		}
	}
}
