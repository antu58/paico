package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/server/internal/connector"
	"github.com/gorilla/websocket"
)

// Exercise the two module boundaries together: provider -> committed session
// -> correlated reply, then an independent owner turn -> that active window.
func TestWeComMemberAPIAndLiveConversation(t *testing.T) {
	f := newIMFixture(t)
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("e", 32))
	type frame struct {
		Cmd     string
		Headers map[string]string
		Body    map[string]any
	}
	messages := make(chan frame, 4)
	socketClosed := make(chan struct{})
	var closeOnce sync.Once
	up := websocket.Upgrader{}
	mock := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		defer closeOnce.Do(func() { close(socketClosed) })
		for {
			var incoming frame
			if ws.ReadJSON(&incoming) != nil {
				return
			}
			if incoming.Cmd == "aibot_subscribe" && (incoming.Body["bot_id"] != "provider" || incoming.Body["secret"] != "private-fixture") {
				t.Error("wrong provider credential")
				return
			}
			if ws.WriteJSON(map[string]any{"headers": incoming.Headers, "errcode": 0}) != nil {
				return
			}
			switch incoming.Cmd {
			case "aibot_subscribe":
				event := map[string]any{"cmd": "aibot_msg_callback", "headers": map[string]string{"req_id": "event-frame"}, "body": map[string]any{
					"aibotid": "provider", "msgtype": "text", "msgid": "external-id", "chattype": "group", "chatid": "room", "from": map[string]string{"userid": "allowed"}, "text": map[string]string{"content": "/new"}}}
				if ws.WriteJSON(event) != nil {
					return
				}
			case "aibot_respond_msg", "aibot_send_msg":
				messages <- incoming
			}
		}
	}))
	defer mock.Close()
	a := f.a
	a.managerOnce.Do(func() {
		a.connectorManager = connector.NewManager(a, connector.WithWeComEndpoint("ws"+strings.TrimPrefix(mock.URL, "http")))
	})
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	wg.Go(func() { a.imManager().Run(ctx) })
	wg.Go(func() { a.imDispatcher().run(ctx) })
	defer func() { cancel(); wg.Wait() }()
	path := "/api/v1/bots/" + f.bot + "/connectors"
	result := platformObject(t, callPlatform(t, a, "POST", path, "createBotConnector", `{"name":"Live","kind":"wechat","enabled":true,"bot_id":"provider","secret":"private-fixture","allowed_senders":["allowed"]}`, false, 201))
	key := result["id"].(string)
	next := func(cmd string) frame {
		t.Helper()
		select {
		case got := <-messages:
			if got.Cmd != cmd {
				t.Fatalf("got %s, want %s", got.Cmd, cmd)
			}
			return got
		case <-time.After(10 * time.Second):
			t.Fatalf("timed out waiting for %s", cmd)
		}
		return frame{}
	}
	reply := next("aibot_respond_msg")
	if reply.Headers["req_id"] != "event-frame" {
		t.Fatal("lost reply correlation")
	}
	tested := platformObject(t, callPlatform(t, a, "POST", path+"/"+key+"/test", "testBotConnector", "", false, 200))
	if tested["ok"] != true || tested["status"] != "connected" {
		t.Fatal(tested)
	}
	var destination string
	must(a.db.QueryRow("SELECT id FROM bot_sessions WHERE im_last_activity_at IS NOT NULL AND user_id=$1 AND connector_id=$2 AND external_chat_id='room'", f.p.UserID, key).Scan(&destination))
	caller := a.createChatSession(ctx, a.db, f.p, f.bot, "Workbench")
	turn := id()
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$1 WHERE id=$2", turn, caller)
	client := collaborationFixture{a: a, p: f.p, t: t}
	token := client.cap(f.p, f.bot, caller, turn)
	client.approveConnectorSend(token, map[string]any{"connector_id": key, "session_id": destination, "text": "主动推送"}, 200)
	push := next("aibot_send_msg")
	raw, _ := json.Marshal(push.Body)
	if push.Body["chatid"] != "room" || !strings.Contains(string(raw), "主动推送") {
		t.Fatal("wrong proactive destination or message")
	}
	callPlatform(t, a, "DELETE", path+"/"+key, "deleteBotConnector", "", false, 204)
	select {
	case <-socketClosed:
	case <-time.After(5 * time.Second):
		t.Fatal("deleted connector kept its socket")
	}
}
