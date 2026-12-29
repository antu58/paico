package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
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
		for _, tool := range []string{"suggest_topic_split", "list_topics", "read_topic", "send_topic", "manage_topics"} {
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
		for _, tool := range []string{"suggest_topic_split", "list_topics", "read_topic", "send_topic", "manage_topics"} {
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
					t.Log("topics.read → candidates → list → read → send; self-send rejected")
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
	args["message"] = "何时完成？"
	args["ask"] = true
	f.action("topics.send", args, 400)
	delete(args, "ask")
	f.action("topics.send", args, 200)
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input#>>'{topic_message,source_session_id}'=$2`, sid, f.origin)
	args["session_id"] = f.origin
	f.action("topics.send", args, 409)
}

func TestCollaborationTopicPreview(t *testing.T) {
	f := topicFixture(t, "请协作核对项目")
	f.main()
	exec(f.ctx, f.a.db, "UPDATE users SET preferred_locale='zh-CN' WHERE id=$1", f.p.UserID)
	card := f.send(f.sender, f.bots[1], map[string]any{"title": "设置与横排图规范"}, 202)["collaboration"].(map[string]any)
	target := card["target_session_id"].(string)
	preview := func(want string) {
		t.Helper()
		rows := f.request("GET", "bots/"+f.bots[1]+"/topics?status=active", nil, 200)["items"].([]any)
		if got := rows[0].(map[string]any)["last_message_preview"]; got != want {
			t.Errorf("topic preview = %q, want %q", got, want)
		}
	}
	preview("排队中 · 设置与横排图规范")
	j, _ := f.claim()
	preview("进行中 · 设置与横排图规范")
	exec(f.ctx, f.a.db, "UPDATE users SET preferred_locale='en-US' WHERE id=$1", f.p.UserID)
	preview("In progress · 设置与横排图规范")
	exec(f.ctx, f.a.db, "UPDATE users SET preferred_locale='zh-CN' WHERE id=$1", f.p.UserID)
	body := "已核对两种布局。\n" + strings.Repeat("规范", 6000)
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: body}, nil) {
		t.Fatal("completion")
	}
	preview("已完成 · 设置与横排图规范")
	f.fact(`SELECT FROM (`+chatSessionSelect+`WHERE id=$1) s WHERE last_message_preview='已完成 · 设置与横排图规范'`, f.origin)
	f.fact(`SELECT FROM (SELECT `+publicSessionMessageColumns+` FROM session_messages m`+messageDecision+`
		WHERE m.id=$2 AND m.queue_input->>'card_id'=m.id) r WHERE content='' AND task_card->>'reply_preview'='已核对两种布局。'
		AND task_card->>'result_summary' IS NULL`, f.p.UserID, j.ID)
	f.fact("SELECT FROM task_cards WHERE id=$1 AND result_summary=$2", j.ID, body)
	exec(f.ctx, f.a.db, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','下一条')", id(), target)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET last_message_preview='下一条' WHERE id=$1", target)
	preview("下一条")
}

func TestCollaborationPreviewPrivacy(t *testing.T) {
	f := topicFixture(t, "检查交接")
	f.main()
	exec(f.ctx, f.a.db, "UPDATE users SET preferred_locale='zh-CN' WHERE id=$1", f.p.UserID)
	body := "请核对 token=QA1063CANARY 完成情况。\n仅详情可见"
	title := "复核 [资料](file:///" + strings.Repeat("路径", 40) + ")"
	c := f.send(f.sender, f.bots[1], map[string]any{"title": title, "body": body}, 202)["collaboration"].(map[string]any)
	target := c["target_session_id"]
	for _, id := range []any{c["id"], c["origin_message_id"]} {
		var row struct {
			Card struct {
				Preview string `json:"request_preview"`
			} `json:"task_card"`
		}
		must(json.Unmarshal(one(f.ctx, f.a.db, "SELECT "+publicSessionMessageColumns+" FROM session_messages m"+messageDecision+" WHERE m.id=$2", f.p.UserID, id), &row))
		if row.Card.Preview != "请核对 token=[redacted] 完成情况。" {
			t.Error("expected a scrubbed first line on both anchors")
		}
	}
	f.fact("SELECT FROM task_cards WHERE id=$1 AND description=$2", c["id"], body)
	f.fact("SELECT FROM ("+chatSessionSelect+"WHERE id=$1) s WHERE title='复核 资料' AND last_message_preview='排队中 · 复核 资料'", target)
	f.fact("SELECT FROM ("+chatSessionSelect+"WHERE bot_id=$1 AND collaboration_id=$2) s WHERE last_message_preview LIKE '% · 复核 资料'", f.bots[0], c["id"])
	for raw, want := range map[string]string{
		"[旧资料](file:///" + strings.Repeat("长", 130) + ")": "排队中 · 旧资料",
		"FILE:///fixture": "排队中",
		"[链接](https://example.org) file:///fixture": "排队中 · 链接",
	} {
		exec(f.ctx, f.a.db, "UPDATE task_cards SET title=$2 WHERE id=$1", c["id"], raw)
		f.fact("SELECT FROM ("+chatSessionSelect+"WHERE id=$1) s WHERE last_message_preview=$2", target, want)
	}
}

func TestCollaborationTopicLinks(t *testing.T) {
	for _, tc := range []struct{ locale, raw, title, preview string }{
		{"zh-CN", "FILE:///fixture", "协作话题", "排队中"},
		{"en-US", "file:///project(1)/internal-note.txt", "Collaboration topic", "Queued"},
		{"zh-CN", "复核 [资料](file:///project(v2)/internal-note.txt)", "复核 资料", "排队中 · 复核 资料"},
		{"zh-CN", "看 [甲](file:///a(b(c))/报告(1).txt) 和 [乙](https://example.org)", "看 甲 和 乙", "排队中 · 看 甲 和 乙"},
		{"zh-CN", "看 [甲](file:///a(b(c(d(e))))/" + strings.Repeat("字", 50) + ".txt)", "看 甲", "排队中 · 看 甲"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			f := topicFixture(t, "核对")
			f.main()
			exec(f.ctx, f.a.db, "UPDATE users SET preferred_locale=$2 WHERE id=$1", f.p.UserID, tc.locale)
			f.send(f.sender, f.bots[1], map[string]any{"title": tc.raw}, 202)
			page := f.request("GET", "bots/"+f.bots[1]+"/topics?status=active", nil, 200)
			row := page["items"].([]any)[0].(map[string]any)
			if row["title"] != tc.title || row["last_message_preview"] != tc.preview {
				t.Errorf("title=%q preview=%q", row["title"], row["last_message_preview"])
			}
			opts := parseSearchOptions(tc.title, "sessions", f.bots[1], "", "", 10)
			hits := f.a.workspaceSearch(f.ctx, f.p, opts, nil).Sessions
			if len(hits) != 1 || hits[0].Title != tc.title || hits[0].LastMessagePreview != tc.preview {
				t.Errorf("search disagrees with topic page: %+v", hits)
			}
		})
	}
}

func TestTopicsCollaboration(t *testing.T) {
	f := topicFixture(t, "请协作核对项目")
	f.main()
	send := func(args map[string]any, want int) map[string]any {
		return f.send(f.sender, f.bots[1], args, want)
	}
	card := send(map[string]any{"expect_reply": false}, 202)["collaboration"].(map[string]any)
	only := func(bot, status string) string {
		t.Helper()
		rows := f.request("GET", "bots/"+bot+"/topics?status="+status, nil, 200)["items"].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["bot_id"] != bot {
			t.Fatalf("expected one %s topic for participant, got %d", status, len(rows))
		}
		return rows[0].(map[string]any)["id"].(string)
	}
	target := only(f.bots[1], "active")
	if target != card["target_session_id"] || card["origin_session_id"] != f.origin {
		t.Fatal("route changed")
	}
	state := func(s, status string, want int) {
		f.request("PATCH", "sessions/"+s+"/topic", map[string]string{"status": status}, want)
	}
	state(target, "archived", 409)
	j, _ := f.claim()
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "Ready"}, nil) {
		t.Fatal("completion")
	}
	state(target, "archived", 200)
	if only(f.bots[1], "archived") != target {
		t.Fatal("archive lost")
	}
	follow := map[string]any{"collaboration_id": card["id"]}
	send(follow, 409)
	source := only(f.bots[0], "active")
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content<>''", source)
	state(target, "active", 200)
	send(follow, 202)
	if only(f.bots[0], "active") != source || only(f.bots[1], "active") != target {
		t.Fatal("follow-up duplicated topics")
	}
	state(source, "archived", 409)
}

func TestTopicsDirectedTask(t *testing.T) {
	f := topicFixture(t, "项目交接")
	f.main()
	bot := f.bots[1]
	target := f.request("GET", "bots/"+bot+"/topics", nil, 200)["main_session"].(map[string]any)["id"]
	task := id()
	exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,'Project','doing')`, f.p.UserID, task, bot, target)
	args := map[string]any{"kind": "delegate", "title": "Project", "body": "Review", "target_task_id": task, "expect_reply": false}
	op := digest(id())
	for n := 0; n < 2; n++ {
		if f.tool(f.sender, "send_to_bot", args, 202, op)["collaboration"].(map[string]any)["target_session_id"] != target {
			t.Fatal("directed task moved")
		}
	}
	f.fact("SELECT FROM task_cards WHERE task_id=$1 HAVING count(*)=1", task)
	j, _ := f.claim()
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "Ready"}, nil) {
		t.Fatal("completion")
	}
	exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", task)
	for _, b := range f.bots[:2] {
		path := "bots/" + b + "/topics"
		items := f.request("GET", path, nil, 200)["items"].([]any)
		if len(items) != 1 {
			t.Fatal("missing or duplicate topic")
		}
		key := items[0].(map[string]any)["id"].(string)
		f.request("PATCH", "sessions/"+key+"/topic", map[string]string{"status": "archived"}, 200)
		if len(f.request("GET", path, nil, 200)["items"].([]any)) != 0 {
			t.Fatal("archived topic still active")
		}
	}
}
