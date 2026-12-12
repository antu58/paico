package connector

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gorilla/websocket"
	larkws "github.com/larksuite/oapi-sdk-go/v3/ws"
)

type larkCall struct {
	path, query string
	body        map[string]string
}
type larkMock struct {
	base  string
	peers chan *websocket.Conn
	acks  chan larkws.Frame
	calls chan larkCall
}

func newLarkMock(t *testing.T) *larkMock {
	t.Helper()
	mock := &larkMock{peers: make(chan *websocket.Conn, 8), acks: make(chan larkws.Frame, 16), calls: make(chan larkCall, 16)}
	upgrader := websocket.Upgrader{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/ws" {
			socket, err := upgrader.Upgrade(w, r, nil)
			if err != nil {
				return
			}
			defer socket.Close()
			mock.peers <- socket
			for {
				_, raw, err := socket.ReadMessage()
				if err != nil {
					return
				}
				var frame larkws.Frame
				if err := frame.Unmarshal(raw); err != nil {
					t.Error(err)
					return
				}
				if frame.Method == int32(larkws.FrameTypeData) {
					mock.acks <- frame
				}
			}
		}
		w.Header().Set("Content-Type", "application/json")
		var body map[string]string
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Errorf("invalid JSON request to %s", r.URL.Path)
			return
		}
		switch r.URL.Path {
		case larkws.GenEndpointUri:
			if body["AppID"] != "lark-app" || body["AppSecret"] != "secret" {
				t.Error("wrong bootstrap credentials")
			}
			json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]string{"URL": "ws://" + r.Host + "/ws?device_id=mock&service_id=1"}})
		case "/open-apis/auth/v3/tenant_access_token/internal":
			if body["app_id"] != "lark-app" || body["app_secret"] != "secret" {
				json.NewEncoder(w).Encode(map[string]int{"code": 10003})
				return
			}
			json.NewEncoder(w).Encode(map[string]any{"code": 0, "tenant_access_token": "token", "expire": 7200})
		default:
			if !strings.HasPrefix(r.URL.Path, "/open-apis/im/v1/messages") || r.Header.Get("Authorization") != "Bearer token" {
				t.Errorf("wrong message request: %s", r.URL)
			}
			mock.calls <- larkCall{r.URL.Path, r.URL.RawQuery, body}
			json.NewEncoder(w).Encode(map[string]any{"code": 0, "data": map[string]string{"message_id": "sent"}})
		}
	}))
	mock.base = srv.URL
	t.Cleanup(srv.Close)
	return mock
}

func (m *larkMock) text(t *testing.T, peer *websocket.Conn, id, chat, typ, open, user string) {
	t.Helper()
	msg := map[string]any{"message_id": id, "chat_id": chat, "chat_type": typ, "message_type": "text", "content": `{"text":"测试"}`}
	if typ == "group" {
		msg["content"] = `{"text":"@_user_1 /new 测试"}`
		msg["mentions"] = []any{map[string]string{"key": "@_user_1", "mentioned_type": "bot"}}
	}
	event := map[string]any{"schema": "2.0", "header": map[string]string{"event_id": "event-" + id, "event_type": "im.message.receive_v1"}, "event": map[string]any{
		"sender":  map[string]any{"sender_type": "user", "sender_id": map[string]string{"open_id": open, "user_id": user}},
		"message": msg}}
	payload, _ := json.Marshal(event)
	frame := larkws.Frame{Method: int32(larkws.FrameTypeData), Payload: payload, Headers: []larkws.Header{{Key: "type", Value: "event"}, {Key: "message_id", Value: id}}}
	raw, err := frame.Marshal()
	if err != nil {
		t.Fatal(err)
	}
	if err := peer.WriteMessage(websocket.BinaryMessage, raw); err != nil {
		t.Fatal(err)
	}
	ack := next(t, m.acks)
	var body larkws.Response
	if larkws.Headers(ack.Headers).GetString("message_id") != id || json.Unmarshal(ack.Payload, &body) != nil || body.StatusCode != 200 {
		t.Fatalf("bad SDK ACK: %s", ack.Payload)
	}
}

func TestFeishuSDKWebSocketAndIMAPI(t *testing.T) {
	mock := newLarkMock(t)
	cfg := Config{UserID: "owner", ID: "im", BotID: "bot", Kind: "feishu", AppID: "lark-app", Secret: "secret"}
	h := hostFor(cfg)
	m := NewManager(h, WithFeishuEndpoint(mock.base))
	startManager(t, m)
	expectState(t, h, "connected")
	peer := next(t, mock.peers)
	ctx := context.Background()
	if err := m.Test(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	for _, kind := range []string{"p2p", "group"} {
		id := "msg-" + kind
		chat := "chat-" + kind
		mock.text(t, peer, id, chat, kind, "ou-user", "user")
		in := next(t, h.inbox)
		if in.ChatID != chat || in.ChatType != kind || in.SenderID != "user" || in.SenderOpenID != "ou-user" || in.MessageID != id || in.ReplyID != id || in.ConnectorID != "im" || in.AppID != "lark-app" || in.BotID != "bot" {
			t.Fatalf("SDK callback changed: %+v", in)
		}
		if kind == "group" && in.Text != "/new 测试" {
			t.Fatalf("group mention obscured command: %+v", in)
		}
		if err := m.Send(ctx, "owner", "im", Delivery{ChatID: chat, ReplyID: id, Text: "收到", DeliveryID: "stable-" + id}); err != nil {
			t.Fatal(err)
		}
		call := next(t, mock.calls)
		if call.path != "/open-apis/im/v1/messages/"+id+"/reply" || call.body["msg_type"] != "text" || call.body["content"] != `{"text":"收到"}` || call.body["uuid"] == "" {
			t.Fatalf("wrong Reply: %+v", call)
		}
		if err := m.Send(ctx, "owner", "im", Delivery{ChatID: chat, Text: "主动发送", DeliveryID: "push-" + id}); err != nil {
			t.Fatal(err)
		}
		call = next(t, mock.calls)
		if call.path != "/open-apis/im/v1/messages" || call.query != "receive_id_type=chat_id" || call.body["receive_id"] != chat || call.body["content"] != `{"text":"主动发送"}` {
			t.Fatalf("wrong Create: %+v", call)
		}
	}
	cfg.AllowedSenders = []string{"allow-open", "allow-user"}
	h.change(m, cfg)
	peer = next(t, mock.peers)
	expectState(t, h, "connected")
	mock.text(t, peer, "blocked", "new-chat", "group", "stranger", "stranger-id")
	for _, sender := range [][2]string{{"allow-open", "x"}, {"x", "allow-user"}} {
		mock.text(t, peer, "allowed-"+sender[0], "new-chat", "p2p", sender[0], sender[1])
		in := next(t, h.inbox)
		if in.MessageID != "allowed-"+sender[0] {
			t.Fatalf("wrong whitelist result: %+v", in)
		}
	}
	h.change(m)
	expectState(t, h, "disabled")
}
