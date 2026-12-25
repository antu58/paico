package main

import (
	"context"
	"encoding/json"
	"fmt"
	"github.com/antu58/paico/packages/protocol"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

type topicTest struct{ *collaborationFixture }

func topicFixture(t *testing.T, prompt string) topicTest {
	f := newCollaborationFixture(t)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input) VALUES($1,$2,$3,'user',$4,'{"owner_workbench":true}')`, id(), f.origin, f.turn, prompt)
	return topicTest{f}
}
func (f topicTest) request(method, path string, body any, want int) map[string]any {
	f.t.Helper()
	mux := http.NewServeMux()
	for _, r := range f.a.routes() {
		if strings.Contains(r.Path, "/topic") {
			mux.HandleFunc(r.Method+" "+r.Path, r.Handler)
		}
	}
	req := httptest.NewRequest(method, "/api/v1/"+path, strings.NewReader(string(mustJSON(body))))
	w := httptest.NewRecorder()
	recoverHTTP(mux).ServeHTTP(w, req.WithContext(context.WithValue(req.Context(), contextKey{}, f.p)))
	if w.Code != want {
		f.t.Fatalf("%s %s: want %d got %d: %s", method, path, want, w.Code, w.Body)
	}
	var out map[string]any
	must(json.Unmarshal(w.Body.Bytes(), &out))
	return out
}
func (f topicTest) action(name string, args map[string]any, status int) map[string]any {
	f.t.Helper()
	return f.tool(f.sender, "use_action", map[string]any{"action": name, "input": args}, status)
}
func (f topicTest) main() string {
	return f.request("GET", "bots/"+f.bots[0]+"/topics", nil, 200)["main_session"].(map[string]any)["id"].(string)
}
func TestTopicsConcurrentClaim(t *testing.T) {
	f := topicFixture(t, "hi")
	for n := 0; n < 4; n++ {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			t.Parallel()
			copy := *f.collaborationFixture
			copy.t = t
			if (topicTest{&copy}).main() != f.origin {
				t.Fatal("concurrent claim drift")
			}
		})
	}
}
func TestTopics(t *testing.T) {
	f := topicFixture(t, "hello")
	path := "bots/" + f.bots[0] + "/topics"
	f.request("GET", path+"?status=unknown", nil, 400)
	if f.main() != f.origin {
		t.Fatal("legacy owner history lost")
	}
	if len(f.request("GET", path, nil, 200)["items"].([]any)) != 0 {
		t.Fatal("expected []")
	}
	fresh := "bots/" + f.bots[1] + "/topics"
	first := f.request("GET", fresh, nil, 200)["main_session"].(map[string]any)
	if first["is_main"] != true || first["id"] != f.request("GET", fresh, nil, 200)["main_session"].(map[string]any)["id"] {
		t.Fatal("empty Pai main not pinned")
	}
	f.request("POST", path, map[string]string{"title": strings.Repeat("字", 61)}, 400)
	var last string
	for n := 0; n < 5; n++ {
		topic := f.request("POST", path, map[string]string{"title": fmt.Sprint(n)}, 201)
		last = topic["id"].(string)
		if topic["topic_status"] != "active" || topic["status"] != "idle" || topic["is_main"] != false {
			t.Fatal(topic)
		}
	}
	page := f.request("GET", path, nil, 200)
	items := page["items"].([]any)
	if len(items) != 4 || page["has_more"] != true || items[0].(map[string]any)["id"] != last || f.main() != f.origin {
		t.Fatal("recent order or main drift")
	}
	if len(f.request("GET", path+"?limit=4&offset=4", nil, 200)["items"].([]any)) != 1 {
		t.Fatal("pagination")
	}
	state := func(s, status string, want int) {
		f.request("PATCH", "sessions/"+s+"/topic", map[string]string{"status": status}, want)
	}
	state(f.origin, "archived", 409)
	state(last, "archived", 200)
	if len(f.request("GET", path+"?status=archived", nil, 200)["items"].([]any)) != 1 || f.request("GET", path, nil, 200)["has_more"] != false {
		t.Fatal("archive leaked")
	}
	state(last, "active", 200)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	api.call(f.a.closeChatSession, "POST", f.origin, "{}", "", 409)
	api.call(f.a.deleteChatSession, "DELETE", f.origin, "", "", 409)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND closed_at IS NULL`, last)
	if _, err := f.a.db.Exec(`UPDATE bot_sessions SET is_main=true WHERE id=$1`, last); err == nil {
		t.Fatal("second main allowed")
	}
}
func TestTopicsIngress(t *testing.T) {
	for _, mode := range []string{botJudged, requireApproval, fullTrust} {
		f, c := admittedIM(t, mode, "请帮我查阅项目")
		page := (topicTest{f}).request("GET", "bots/"+c.Bot+"/topics", nil, 200)
		if page["main_session"].(map[string]any)["id"] == c.Session || len(page["items"].([]any)) != 0 {
			t.Fatal("external admission became internal")
		}
		for _, tool := range []string{"suggest_topic_split", "list_topics", "read_topic", "send_topic"} {
			f.tool(f.sender, tool, nil, 403)
		}
	}
}
func TestTopicsIsolation(t *testing.T) {
	f := topicFixture(t, "hello")
	a := f.a
	foreign := f.a.createChatSession(f.ctx, a.db, f.p, f.bots[0], "External")
	exec(f.ctx, a.db, `UPDATE bot_sessions SET connector_kind='feishu' WHERE id=$1`, foreign)
	if f.main() != f.origin || len(f.request("GET", "bots/"+f.bots[0]+"/topics", nil, 200)["items"].([]any)) != 0 {
		t.Fatal("external thread became a topic")
	}
	f.request("PATCH", "sessions/"+foreign+"/topic", map[string]string{"status": "active"}, 403)
	f.action("topics.read", map[string]any{"session_id": foreign}, 403)
	f.action("topics.list", map[string]any{"pai_id": id()}, 403)
	owner := f.p
	f.p.Subject = id()
	f.request("GET", "bots/"+f.bots[0]+"/topics", nil, 403)
	f.p = owner
	sid := a.createChatSession(f.ctx, a.db, f.p, f.bots[0], "Other")
	turn := id()
	exec(f.ctx, a.db, `UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1`, sid, turn)
	exec(f.ctx, a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input) VALUES($1,$2,$3,'user','split','{"owner_workbench":true}')`, id(), sid, turn)
	f.tool(f.cap(f.p, f.bots[0], sid, turn), "suggest_topic_split", map[string]any{"title": "test", "context_summary": "test"}, 403)
	for _, origin := range []string{originIM, originWebhook} {
		c := a.calls[f.sender]
		c.RootOrigin = origin
		c.External = true
		a.calls[f.sender] = c
		for _, tool := range []string{"suggest_topic_split", "list_topics", "read_topic", "send_topic"} {
			f.tool(f.sender, tool, nil, 403)
		}
	}
}

// Offline v1: replay the owner and Host actions against real policy, DB and projections.
func TestTopicTrajectory(t *testing.T) {
	for _, sample := range []string{"long", "simple", "decline", "relay"} {
		for run := 1; run <= 3; run++ {
			t.Run(fmt.Sprintf("%s/%d", sample, run), func(t *testing.T) {
				prompt := "继续深入讨论季度迁移的灰度与回滚"
				if sample == "simple" {
					prompt = "今天星期几？"
				}
				f := topicTest{newCollaborationFixture(t)}
				main, a := f.origin, f.a
				if sample == "long" {
					exec(f.ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$3,'user','季度数据迁移怎么规划？','{"owner_workbench":true}'),($2,$3,'user','再细化风险和回滚策略','{"owner_workbench":true}')`, id(), id(), main)
				}
				frame, next := f.startOwnerBridge(prompt)
				var grant protocol.TurnStartPayload
				must(json.Unmarshal(frame.Payload, &grant))
				if !slices.Contains(grant.AllowedTools, "suggest_topic_split") || sample == "long" && len(grant.History) != 2 {
					t.Fatal("main context or grant missing")
				}
				finish := func(m hostPacket, reply string) {
					must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &reply})))
					next(protocol.TurnCommitted)
				}
				if sample == "simple" {
					finish(frame, "星期三")
					f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='星期三'`, main)
					t.Log("chat.reply → no proposal")
					f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'topic_split')`, main)
					return
				}
				if sample == "relay" {
					f.relay(t)
					t.Log("topics.read → candidates → list → read → send(ask) → isolated conclusion; self-send rejected")
					return
				}
				title := strings.Repeat("🌊", 60)
				summary := "先灰度，再评估回滚"
				input := map[string]any{"title": title, "context_summary": summary}
				f.tool(f.sender, "suggest_topic_split", map[string]any{"title": title + "字", "context_summary": summary}, 400)
				card := f.tool(f.sender, "suggest_topic_split", input, 200)
				pid := card["proposal_id"].(string)
				if card["status"] != "pending" || card["waiting_for"] != "owner" {
					t.Fatal(card)
				}
				path := "sessions/" + main + "/topic-split"
				decision := map[string]string{"proposal_id": pid, "decision": "decline"}
				if sample == "decline" {
					f.request("POST", path, decision, 200)
					if f.tool(f.sender, "suggest_topic_split", input, 409)["code"] != "TOPIC_COOLDOWN" {
						t.Fatal("no cooldown")
					}
					f.fact(`SELECT FROM session_messages WHERE id=$1 AND queue_input#>>'{topic_split,status}'='declined'`, pid)
					t.Log("suggest_topic_split → decline → TOPIC_COOLDOWN")
					finish(frame, "留在主会话")
					return
				}
				decision["decision"] = "accept"
				decision["title"] = title + "字"
				f.request("POST", path, decision, 400)
				decision["title"] = "灰度上线"
				receipt := f.request("POST", path, decision, 200)
				sid := receipt["session_id"].(string)
				s := receipt["session"].(map[string]any)
				if s["id"] != sid || s["bot_id"] != f.bots[0] || s["title"] != "灰度上线" || s["topic_status"] != "active" {
					t.Fatal(receipt)
				}
				if f.request("POST", path, decision, 409)["code"] != "TOPIC_SPLIT_RESOLVED" {
					t.Fatal("replayed decision")
				}
				api := foregroundTestAPI{t, a, f.p, f.bots[0], main}
				history := func(s string) []any { return api.call(a.chatSessionMessages, "GET", s, "", "", 200)["items"].([]any) }
				msgs := history(main)
				jump := msgs[len(msgs)-1].(map[string]any)["topic_split"].(map[string]any)
				opening := history(sid)[0].(map[string]any)["topic_context"].(map[string]any)
				if len(msgs) != 4 || jump["status"] != "accepted" || jump["session_id"] != sid || opening["source_session_id"] != main || opening["context_summary"] != summary || opening["proposal_id"] != pid {
					t.Fatal("wrong split projection")
				}
				f.fact(`SELECT FROM event_outbox WHERE type='message.created' AND resource_id=$1 AND payload->>'operation'='update' AND NOT payload ? 'context_summary'`, pid)
				f.fact(`SELECT FROM event_outbox WHERE type='session.updated' AND resource_id=$1`, sid)
				finish(frame, "已拆分")
				api.session = sid
				api.send("继续", "queue", nil, 202)
				open := next(protocol.TurnStart)
				var target protocol.TurnStartPayload
				must(json.Unmarshal(open.Payload, &target))
				if len(target.History) != 1 || !strings.Contains(string(target.History[0]), summary) || slices.Contains(target.AllowedTools, "suggest_topic_split") {
					t.Fatal("topic context or grant")
				}
				finish(open, "继续灰度")
				t.Log("long history → suggest_topic_split → accept → jump + visible opening → Host history")
			})
		}
	}
}
func (f topicTest) relay(t *testing.T) {
	bot := f.bots[1]
	path := "bots/" + bot + "/topics"
	var sid string
	for range 2 {
		sid = f.request("POST", path, map[string]string{"title": "季度计划"}, 201)["id"].(string)
	}
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'user',repeat('进度',1000),'{"owner_workbench":true}'),($3,$2,'user','PROTECTED','{"owner_workbench":true,"sensitive":[]}')`, id(), sid, id())
	args := map[string]any{"pai_id": bot, "title": "季度"}
	if len(f.action("topics.read", args, 200)["candidates"].([]any)) != 2 {
		t.Fatal("ambiguous")
	}
	if len(f.action("topics.list", map[string]any{"pai_id": bot}, 200)["items"].([]any)) != 3 {
		t.Fatal("missing main")
	}
	args = map[string]any{"session_id": sid}
	body := string(mustJSON(f.action("topics.read", args, 200)))
	if !strings.Contains(body, "进度") || strings.Contains(body, "PROTECTED") || len([]rune(body)) > 900 {
		t.Fatal("bad snippet")
	}
	starts := make(chan protocol.Message, 1)
	queuePeers.Store(f.a, func(m protocol.Message, send func(protocol.Message) error) {
		starts <- m
		answer := strings.Repeat("完成", 300)
		must(send(hostEnvelope(protocol.TurnFinish, m, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	})
	defer queuePeers.Delete(f.a)
	args["message"] = "何时完成？"
	args["ask"] = true
	out := f.action("topics.send", args, 200)
	if n := len([]rune(out["conclusion"].(string))); n == 0 || n > 240 {
		t.Fatal("unbounded reply")
	}
	m := <-starts
	var turn protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &turn))
	if m.BotID != bot || len(turn.AllowedTools) != 0 || turn.MemoryMode != "" || len(turn.History) != 1 || !strings.Contains(string(turn.Input), "何时完成") {
		t.Fatal("loop or history breach")
	}
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input#>>'{topic_message,source_session_id}'=$2`, sid, f.origin)
	args["session_id"] = f.origin
	f.action("topics.send", args, 409)
}
