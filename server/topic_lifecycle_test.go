package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
)

func TestTopicLifecycle(t *testing.T) {
	if actionCatalog["topics.manage"].Backend != "manage_topics" {
		t.Fatal("topics.manage missing from catalog")
	}
	f := topicTest{newCollaborationFixture(t)}
	main := f.main()
	bot := f.bots[0]
	create := func(b, name string) string {
		return f.request("POST", "bots/"+b+"/topics", map[string]string{"title": name}, 201)["id"].(string)
	}
	a, b, busy, card, other := create(bot, "Alpha"), create(bot, "Beta"), create(bot, "Busy"), create(bot, "Pending"), create(f.bots[1], "Foreign")
	live := testOwnerToolTurn(f.ctx, f.a, f.p, bot).Session
	f.worker(main, bot, "desk", "running")
	f.attention(card, true)
	m, next := f.startOwnerTurn("管理合成话题")
	api := foregroundTestAPI{t, f.a, f.p, bot, main}
	send := func(op, mode string, ids ...string) {
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "manage_topics", OperationID: op, Args: mustJSON(map[string]any{"mode": mode, "session_ids": ids})})))
	}
	result := func(ok bool) string {
		var out protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
		if out.OK != ok {
			t.Fatalf("ok=%v code=%s result=%s", out.OK, out.Code, out.Result)
		}
		return string(out.Result)
	}
	review := func(choice string, change func()) {
		var c map[string]any
		queueEventually(t, func() bool {
			for _, x := range api.call(f.a.chatSessionMessages, "GET", main, "", "", 200)["items"].([]any) {
				row := x.(map[string]any)
				if q, _ := row["question_card"].(map[string]any); q["action_key"] == "topics.manage" && row["card_status"] == nil {
					c = q
					return true
				}
			}
			return false
		})
		text := string(mustJSON(c))
		if !strings.Contains(text, "Alpha") || strings.Contains(text, "Foreign") {
			t.Fatal(text)
		}
		if strings.Contains(text, "Permanently delete") && !strings.Contains(text, "不可恢复") {
			t.Fatal("missing irreversible warning")
		}
		if change != nil {
			change()
		}
		f.answerReview(c["approval_id"].(string), c["task_id"].(string), c["activity_id"].(string), choice)
	}
	archived := func(n int) {
		if got := len(f.request("GET", "bots/"+bot+"/topics?status=archived", nil, 200)["items"].([]any)); got != n {
			t.Fatalf("archived=%d want %d", got, n)
		}
	}
	send(digest(id()), "archive", a)
	review("deny", nil)
	result(false)
	archived(0)
	send(digest(id()), "archive", a)
	review("allow", nil)
	result(true)
	archived(1)
	send(digest(id()), "restore", a)
	result(true)
	archived(0)
	op := digest(id())
	send(op, "archive", a, b, busy, card, main, other, live)
	review("allow", func() { f.worker(busy, bot, "desk", "running") })
	out := result(true)
	for _, word := range []string{"main_session", "pending_decision", "device_job", "active_turn", "unavailable", a, b} {
		if !strings.Contains(out, word) {
			t.Fatal(out)
		}
	}
	archived(2)
	send(digest(id()), "restore", a, b)
	result(true)
	archived(0)
	send(op, "archive", a, b, busy, card, main, other, live)
	result(false)
	archived(0)
	bus := &eventbus.Memory{}
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	events, err := bus.Subscribe(ctx)
	must(err)
	flush := func() int {
		_, err := eventbus.DispatchBatch(ctx, f.a.db, bus)
		must(err)
		count := 0
		for len(events) > 0 {
			ev := <-events
			if ev.Type == "session.updated" && ev.ResourceID == a {
				count++
			}
		}
		return count
	}
	flush()
	send(digest(id()), "delete", a, b)
	review("allow", func() {
		f.request("PATCH", "sessions/"+a+"/topic", map[string]string{"status": "archived"}, 200)
		api.call(f.a.updateChatSession, "PATCH", b, `{"title":"Retitled"}`, "", 200)
	})
	stale := result(true)
	if !strings.Contains(stale, "status_changed") || !strings.Contains(stale, "title_changed") {
		t.Fatal(stale)
	}
	archived(1)
	send(digest(id()), "restore", a)
	result(true)
	flush()
	send(digest(id()), "delete", a, b, busy, card, main, other, live)
	review("allow", nil)
	result(true)
	if flush() == 0 {
		t.Fatal("missing deletion event")
	}
	if len(f.request("GET", "bots/"+bot+"/topics", nil, 200)["items"].([]any)) != 3 {
		t.Fatal("unexpected remaining topics")
	}
	a = create(bot, "Alpha")
	send(digest(id()), "delete", a)
	review("allow", nil)
	if !strings.Contains(result(true), "success") {
		t.Fatal("single deletion")
	}
	reply := "done"
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &reply})))
	next(protocol.TurnCommitted)
}

func TestTopicLifecycleArguments(t *testing.T) {
	f := topicFixture(t, "清理")
	f.main()
	key := f.request("POST", "bots/"+f.bots[0]+"/topics", map[string]string{"title": "Exact"}, 201)["id"].(string)
	for _, args := range []map[string]any{
		{"mode": "delete", "title": "Exact"},
		{"mode": "archive", "session_ids": []string{}},
		{"mode": "archive", "session_ids": []string{key, key}},
		{"mode": "delete", "session_ids": []string{"Exact"}},
		{"mode": "all", "session_ids": []string{key}},
		{"mode": "restore", "session_ids": []string{key}, "pai_id": f.bots[1]},
	} {
		f.action("topics.manage", args, 400)
	}
	op := digest(id())
	args := map[string]any{"action": "topics.manage", "input": map[string]any{"mode": "restore", "session_ids": []string{key}}}
	f.tool(f.sender, "use_action", args, 200, op)
	f.request("PATCH", "sessions/"+key+"/topic", map[string]string{"status": "archived"}, 200)
	// A lost response to an earlier no-op cannot reactivate a later archive.
	f.tool(f.sender, "use_action", args, 409, op)
	items := f.action("topics.list", map[string]any{}, 200)["items"].([]any)
	if len(items) != 2 || items[1].(map[string]any)["topic_status"] != "archived" {
		t.Fatal("missing archived topic")
	}
}

func TestTopicLifecycleLegacyRoutes(t *testing.T) {
	for _, mode := range []string{"close", "delete", "async"} {
		t.Run(mode, func(t *testing.T) {
			f := topicFixture(t, "hi")
			f.main()
			live := testOwnerToolTurn(f.ctx, f.a, f.p, f.bots[0]).Session
			api := foregroundTestAPI{t, f.a, f.p, f.bots[0], live}
			if mode == "close" {
				api.call(f.a.closeChatSession, "POST", live, "{}", "", 409)
				return
			}
			api.call(func(w http.ResponseWriter, r *http.Request) {
				if mode == "async" {
					r.URL.RawQuery = "async=1"
				}
				f.a.deleteChatSession(w, r)
			}, "DELETE", live, "", "", 409)
		})
	}
}
