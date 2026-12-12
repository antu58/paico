package connector

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/gorilla/websocket"
)

type mockPeer struct {
	socket *websocket.Conn
	mu     sync.Mutex
}

func (p *mockPeer) write(frame any) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.socket.WriteJSON(frame)
}

type wecomMock struct {
	dropHeartbeat         atomic.Bool
	url                   string
	peers                 chan *mockPeer
	auth, commands, pings chan wecomFrame
}

func newWecomMock(t *testing.T) *wecomMock {
	t.Helper()
	mock := &wecomMock{peers: make(chan *mockPeer, 8), auth: make(chan wecomFrame, 8), commands: make(chan wecomFrame, 32), pings: make(chan wecomFrame, 64)}
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		socket, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer socket.Close()
		peer := &mockPeer{socket: socket}
		var auth wecomFrame
		if socket.ReadJSON(&auth) != nil {
			return
		}
		mock.auth <- auth
		var body map[string]string
		code := 0
		if json.Unmarshal(auth.Body, &body) != nil || body["secret"] != "secret" || body["bot_id"] != "aibot" || auth.Cmd != "aibot_subscribe" {
			code = 40013
		}
		if err := peer.write(map[string]any{"headers": auth.Headers, "errcode": code, "errmsg": "ok"}); err != nil || code != 0 {
			return
		}
		mock.peers <- peer
		for {
			var f wecomFrame
			if socket.ReadJSON(&f) != nil {
				return
			}
			code := 0
			switch f.Cmd {
			case "ping":
				drop := mock.dropHeartbeat.Load()
				mock.pings <- f
				if drop {
					continue
				}
			case "aibot_respond_msg", "aibot_send_msg":
				mock.commands <- f
				if f.Headers.RequestID == "expired" {
					code = 846608
				}
			default:
				t.Errorf("unexpected cmd %q", f.Cmd)
				return
			}
			if peer.write(map[string]any{"headers": f.Headers, "errcode": code, "errmsg": "ok"}) != nil {
				return
			}
		}
	}))
	mock.url = "ws" + strings.TrimPrefix(srv.URL, "http")
	t.Cleanup(srv.Close)
	return mock
}

func (p *mockPeer) text(t *testing.T, msg, req, kind, user, group string) {
	t.Helper()
	body := map[string]any{"aibotid": "aibot", "msgid": msg, "msgtype": "text", "chattype": kind, "from": map[string]string{"userid": user}, "text": map[string]string{"content": "消息" + msg}}
	if group != "" {
		body["chatid"] = group
	}
	if err := p.write(wecomCommand("aibot_msg_callback", req, body)); err != nil {
		t.Fatal(err)
	}
}

func TestWeComWireRoutingAndReconnect(t *testing.T) {
	mock := newWecomMock(t)
	cfg := Config{UserID: "u", BotID: "member", ID: "im", Kind: "wechat", AppID: "aibot", Secret: "secret"}
	h := hostFor(cfg)
	m := NewManager(h, WithWeComEndpoint(mock.url))
	m.heartbeat = 120 * time.Millisecond
	m.retry = 5 * time.Millisecond
	startManager(t, m)
	auth, peer := next(t, mock.auth), next(t, mock.peers)
	expectState(t, h, "connected")
	if !strings.HasPrefix(auth.Headers.RequestID, "aibot_subscribe_") {
		t.Fatal("subscription is missing its request id")
	}
	ping := next(t, mock.pings)
	if ping.Cmd != "ping" || ping.Body != nil || !strings.HasPrefix(ping.Headers.RequestID, "ping_") {
		t.Fatalf("wrong heartbeat: %+v", ping)
	}
	ctx := context.Background()
	if err := m.Test(ctx, cfg); err != nil {
		t.Fatalf("active connection test: %v", err)
	}
	select {
	case <-mock.auth:
		t.Fatal("testing active connector opened a competing socket")
	default:
	}
	for _, tc := range []struct{ kind, chat, typ string }{{"single", "alice", "p2p"}, {"group", "room", "group"}} {
		peer.text(t, "msg"+tc.kind, "req"+tc.kind, tc.kind, "alice", tc.chat)
		in := next(t, h.inbox)
		if in.UserID != "u" || in.ConnectorID != "im" || in.BotID != "member" || in.AppID != "aibot" || in.Kind != "wechat" || in.ChatID != tc.chat || in.ChatType != tc.typ || in.MessageID != "msg"+tc.kind || in.ReplyID != "req"+tc.kind || in.SenderID != "alice" || in.Text != "消息msg"+tc.kind {
			t.Fatalf("unexpected inbound %+v", in)
		}
		d := Delivery{ChatID: in.ChatID, ReplyID: in.ReplyID, Text: "已收到", DeliveryID: in.MessageID}
		if err := m.Send(ctx, "u", "im", d); err != nil {
			t.Fatal(err)
		}
		frame := next(t, mock.commands)
		var body struct {
			MsgType string `json:"msgtype"`
			Stream  struct {
				ID, Content string
				Finish      bool
			}
		}
		if json.Unmarshal(frame.Body, &body) != nil || frame.Cmd != "aibot_respond_msg" || frame.Headers.RequestID != in.ReplyID || body.MsgType != "stream" || !body.Stream.Finish || body.Stream.ID == "" || body.Stream.Content != d.Text {
			t.Fatalf("wrong reply %s", frame.Body)
		}
	}
	if err := m.Send(ctx, "u", "im", Delivery{ChatID: "room", Text: "进度", AppID: "previous-account"}); !errors.Is(err, errDisconnected) {
		t.Errorf("sent to a new account: %v", err)
	}
	for _, reply := range []string{"", "expired"} {
		if err := m.Send(ctx, "u", "im", Delivery{ChatID: "room", Text: "进度", ReplyID: reply}); err != nil {
			t.Fatal(err)
		}
		if reply != "" {
			next(t, mock.commands)
		}
		frame := next(t, mock.commands)
		var body struct {
			ChatID   string `json:"chatid"`
			Type     string `json:"msgtype"`
			Markdown struct{ Content string }
		}
		if json.Unmarshal(frame.Body, &body) != nil || frame.Cmd != "aibot_send_msg" || body.ChatID != "room" || body.Type != "markdown" || body.Markdown.Content != "进度" {
			t.Fatalf("wrong push: %s", frame.Body)
		}
	}

	// Multi-byte text crossing a frame boundary remains complete and ordered.
	longText := strings.Repeat("舟", 7000)
	if err := m.Send(ctx, "u", "im", Delivery{ChatID: "room", ReplyID: "long-reply", Text: longText, DeliveryID: "long-delivery"}); err != nil {
		t.Fatal(err)
	}
	first, second := next(t, mock.commands), next(t, mock.commands)
	var response struct{ Stream struct{ Content string } }
	var continuation struct{ Markdown struct{ Content string } }
	if json.Unmarshal(first.Body, &response) != nil || json.Unmarshal(second.Body, &continuation) != nil ||
		first.Cmd != "aibot_respond_msg" || second.Cmd != "aibot_send_msg" || !utf8.ValidString(response.Stream.Content) ||
		len(response.Stream.Content) > 20480 || response.Stream.Content+continuation.Markdown.Content != longText {
		t.Fatal("split response lost or reordered text")
	}

	peer.socket.Close()
	expectState(t, h, "reconnecting")
	next(t, mock.peers)
	expectState(t, h, "connected")
	cfg.AllowedSenders = []string{"allowed"}
	h.change(m, cfg)
	peer = next(t, mock.peers)
	expectState(t, h, "connected")
	peer.text(t, "denied", "q1", "single", "outsider", "")
	peer.text(t, "accepted", "q2", "group", "allowed", "new-room")
	if in := next(t, h.inbox); in.MessageID != "accepted" {
		t.Fatalf("sender whitelist bypassed: %+v", in)
	}
	h.change(m)
	expectState(t, h, "disabled")
	if err := m.Send(ctx, "u", "im", Delivery{ChatID: "room", Text: "after disable"}); !errors.Is(err, errDisconnected) {
		t.Fatalf("disabled connector delivered: %v", err)
	}
}

func TestWeComAuthenticationFailureAndStandaloneProbe(t *testing.T) {
	mock := newWecomMock(t)
	cfg := Config{UserID: "u", BotID: "member", ID: "im", Kind: "wechat", AppID: "aibot", Secret: "invalid"}
	h := hostFor(cfg)
	m := NewManager(h, WithWeComEndpoint(mock.url))
	startManager(t, m)
	expectState(t, h, "error")
	h.change(m)
	expectState(t, h, "disabled")
	if err := m.Test(context.Background(), cfg); !errors.Is(err, errCredentials) {
		t.Fatalf("bad credentials: %v", err)
	}
	cfg.Secret = "secret"
	if err := m.Test(context.Background(), cfg); err != nil {
		t.Fatalf("valid credentials: %v", err)
	}
}

func TestWeComMissingHeartbeatAndConnectionTakeover(t *testing.T) {
	mock := newWecomMock(t)
	cfg := Config{UserID: "u", BotID: "member", ID: "im", Kind: "wechat", AppID: "aibot", Secret: "secret"}
	h := hostFor(cfg)
	m := NewManager(h, WithWeComEndpoint(mock.url))
	m.heartbeat = 50 * time.Millisecond
	m.retry = 5 * time.Millisecond
	mock.dropHeartbeat.Store(true)
	startManager(t, m)
	next(t, mock.peers)
	expectState(t, h, "connected")
	next(t, mock.pings)
	next(t, mock.pings)
	mock.dropHeartbeat.Store(false)
	expectState(t, h, "reconnecting")
	peer := next(t, mock.peers)
	expectState(t, h, "connected")
	if err := peer.write(wecomCommand("aibot_event_callback", "kicked", map[string]any{"event": map[string]string{"eventtype": "disconnected_event"}})); err != nil {
		t.Fatal(err)
	}
	expectState(t, h, "disconnected")
	// An explicit probe can reclaim a superseded connection. Normal
	// reconciliation keeps it stopped and avoids a reconnect fight.
	if err := m.Test(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	next(t, mock.peers)
	expectState(t, h, "connected")
}

func TestWeComProbeCannotEvictActiveAccount(t *testing.T) {
	mock := newWecomMock(t)
	cfg := Config{UserID: "owner", ID: "enabled", BotID: "member", Kind: "wechat", AppID: "aibot", Secret: "secret"}
	h := hostFor(cfg)
	m := NewManager(h, WithWeComEndpoint(mock.url))
	startManager(t, m)
	next(t, mock.auth)
	expectState(t, h, "connected")
	duplicate := cfg
	duplicate.ID, duplicate.BotID, duplicate.UserID = "disabled", "other-member", "other-owner"
	stale := cfg
	stale.Secret = "previous-secret"
	otherAccount := cfg
	otherAccount.AppID = "previous-app"
	for _, rejected := range []Config{duplicate, stale, otherAccount} {
		if err := m.Test(context.Background(), rejected); !errors.Is(err, errAccountInUse) {
			t.Fatalf("probe with conflicting account or connector ID accepted: %v", err)
		}
	}
	if err := m.Test(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	select {
	case <-mock.auth:
		t.Fatal("conflicting probe opened a second socket")
	default:
	}
}

func TestWeComEnableSupersedesPendingStandaloneProbe(t *testing.T) {
	firstAuth := make(chan struct{})
	firstClosed := make(chan struct{})
	var subscriptions atomic.Int32
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer s.Close()
		var f wecomFrame
		if s.ReadJSON(&f) != nil {
			return
		}
		if subscriptions.Add(1) == 1 {
			close(firstAuth)
			s.ReadMessage() // Standalone authentication was interrupted before its ACK.
			close(firstClosed)
			return
		}
		if s.WriteJSON(map[string]any{"headers": f.Headers, "errcode": 0}) != nil {
			return
		}
		for s.ReadJSON(&f) == nil {
			if s.WriteJSON(map[string]any{"headers": f.Headers, "errcode": 0}) != nil {
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	disabled := Config{UserID: "u", ID: "off", BotID: "member", Kind: "wechat", AppID: "aibot", Secret: "secret"}
	h := hostFor(disabled)
	h.configs = nil
	m := NewManager(h, WithWeComEndpoint("ws"+strings.TrimPrefix(srv.URL, "http")))
	startManager(t, m)
	result := make(chan error, 1)
	go func() { result <- m.Test(context.Background(), disabled) }()
	next(t, firstAuth)
	enabled := disabled
	enabled.ID = "on"
	h.change(m, enabled)
	next(t, firstClosed)
	if err := next(t, result); err == nil {
		t.Fatal("interrupted standalone probe succeeded")
	}
	expectState(t, h, "connected")
	if err := m.Test(context.Background(), enabled); err != nil {
		t.Fatal(err)
	}
	if n := subscriptions.Load(); n != 2 {
		t.Fatalf("expected one probe and one managed subscription, got %d", n)
	}
}
