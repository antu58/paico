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
	"time"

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
		if page["main_session"].(map[string]any)["id"] != c.Session || len(page["items"].([]any)) != 0 {
			t.Fatal("admission missed main or exposed a separate topic")
		}
		if mode != requireApproval {
			f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND role='user' AND content='请帮我查阅项目'
				AND history_audience='external_im' AND queue_input#>>'{source,kind}'='admission' AND NOT queue_input ? 'owner_workbench'`, c.Session)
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
				prompt := "请把季度迁移的灰度与回滚拆为新话题"
				if sample == "simple" {
					prompt = "继续深入讨论季度迁移的灰度与回滚"
				} else if sample == "relay" {
					prompt = "请把刚刚的重点整理后传到季度计划话题"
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
					finish(frame, "先验证回滚")
					f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='先验证回滚'`, main)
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

func TestHandoffPerspectives(t *testing.T) {
	for _, mode := range []string{"reply", "declined", "oneWay", "interrupted"} {
		t.Run(mode, func(t *testing.T) {
			f := topicFixture(t, "核对材料")
			from := f.startTopic("材料")
			send := f.send(f.sender, f.bots[1], map[string]any{"expect_reply": mode != "oneWay"}, 202)["collaboration"].(map[string]any)
			to := send["target_session_id"].(string)
			j, token := f.claim()
			checkPair := func(card, origin, other string, receipt bool) {
				t.Helper()
				f.fact(`WITH entries AS (SELECT `+publicSessionMessageColumns+` FROM session_messages m`+messageDecision+`
 WHERE m.session_id IN ($3,$4) AND m.role='assistant' AND m.turn_id IS NULL AND m.content='')
 SELECT FROM entries e JOIN entries peer ON (peer.session_id,peer.id)=(e.task_card#>>'{peer,session_id}',e.task_card#>>'{peer,message_id}')
 WHERE e.session_id<>peer.session_id AND peer.task_card->>'id'=$2 AND e.task_card->>'id'=$2
 AND (e.task_card->>'elapsed_ms' IS NOT NULL)=$5 HAVING count(*)=2`, f.p.UserID, card, origin, other, receipt)
			}
			checkPair(j.ID, from, to, false)
			if mode == "declined" {
				f.tool(token, "reply_collaboration", map[string]any{"collaboration_id": j.ID, "status": "failed", "summary": "没有权限"}, 200)
				f.finishTopicJob(j, "")
			} else if mode == "interrupted" {
				f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{}, modelEmpty)
			} else {
				f.finishTopicJob(j, "材料和原始记录一致")
			}
			f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND unread_count=0 AND active_turn_id IS NULL
 AND NOT EXISTS(SELECT FROM notification_intents WHERE visible_session_id=$1)`, to)
			if mode == "oneWay" || mode == "interrupted" {
				f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM task_cards c JOIN session_messages m ON m.id=c.id
 WHERE c.reply_to_card_id=$1 AND m.session_id=$2)`, j.ID, to)
				return
			}
			var receipt string
			must(f.a.db.QueryRow("SELECT id FROM task_cards WHERE reply_to_card_id=$1", j.ID).Scan(&receipt))
			checkPair(receipt, to, from, true)
			f.fact("SELECT FROM task_cards WHERE task_id=$1 HAVING count(*)=2", j.Task)
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET deleting_at=now() WHERE id=$1", to)
			f.fact(`SELECT FROM (SELECT `+publicSessionMessageColumns+` FROM session_messages m`+messageDecision+` WHERE m.session_id=$2) msg
 WHERE task_card->>'id'=$3 AND task_card->>'peer' IS NULL`, f.p.UserID, from, receipt)
		})
	}
}

func TestCollaborationTopicPreview(t *testing.T) {
	f := topicFixture(t, "请协作核对项目")
	origin := f.startTopic("布局复核")
	exec(f.ctx, f.a.db, "UPDATE users SET preferred_locale='zh-CN' WHERE id=$1", f.p.UserID)
	card := f.send(f.sender, f.bots[1], map[string]any{"title": "设置与横排图规范"}, 202)["collaboration"].(map[string]any)
	target := card["target_session_id"].(string)
	preview := func(want string) {
		t.Helper()
		rows := f.request("GET", "bots/"+f.bots[1]+"/topics?status=active", nil, 200)["items"].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["id"] != target || rows[0].(map[string]any)["title"] != "布局复核" {
			t.Fatal("expected a single matching peer topic")
		}
		if rows[0].(map[string]any)["handoff_preview"] != (want != "下一条") {
			t.Error("wrong handoff marker")
		}
		if got := rows[0].(map[string]any)["last_message_preview"]; got != want {
			t.Errorf("topic preview = %q, want %q", got, want)
		}
	}
	preview("来自 A · 设置与横排图规范")
	j, _ := f.claim()
	preview("来自 A · 设置与横排图规范")
	exec(f.ctx, f.a.db, "UPDATE users SET preferred_locale='en-US' WHERE id=$1", f.p.UserID)
	preview("From A · 设置与横排图规范")
	exec(f.ctx, f.a.db, "UPDATE users SET preferred_locale='zh-CN' WHERE id=$1", f.p.UserID)
	body := "已核对两种布局。\n" + strings.Repeat("规范", 6000)
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: body}, nil) {
		t.Fatal("completion")
	}
	preview("发给 A · 设置与横排图规范")
	f.fact(`SELECT FROM (`+chatSessionSelect+`WHERE id=$1) s WHERE last_message_preview='来自 B · 设置与横排图规范'`, origin)
	f.fact(`SELECT FROM (SELECT `+publicSessionMessageColumns+` FROM session_messages m`+messageDecision+`
		WHERE m.id=$2 AND m.queue_input->>'card_id'=m.id) r WHERE content='' AND NOT task_card::jsonb ? 'reply_preview'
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
	prefix, tail := "请核对 token=QA1063CANARY 完成情况。\n", "仅详情可见"
	body := prefix + strings.Repeat("资", 2000-len([]rune(prefix+tail))) + tail
	f.send(f.sender, f.bots[1], map[string]any{"body": body + "字"}, 400)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards)")
	title := "复核 [资料](file:///" + strings.Repeat("路径", 40) + ")"
	c := f.send(f.sender, f.bots[1], map[string]any{"title": title, "body": body}, 202)["collaboration"].(map[string]any)
	target := c["target_session_id"]
	for _, id := range []any{c["id"], c["origin_message_id"]} {
		row := one(f.ctx, f.a.db, "SELECT "+publicSessionMessageColumns+" FROM session_messages m"+messageDecision+" WHERE m.id=$2", f.p.UserID, id)
		if strings.Contains(string(row), "QA1063CANARY") || strings.Contains(string(row), "仅详情可见") || strings.Contains(string(row), "request_preview") {
			t.Error("a collapsed handoff must not carry a private request")
		}
	}
	req := httptest.NewRequest("GET", "/api/v1/tasks?task_id="+c["task_id"].(string)+"&card_id="+c["id"].(string), nil)
	rec := httptest.NewRecorder()
	f.a.listTasks(rec, req.WithContext(context.WithValue(f.ctx, contextKey{}, f.p)))
	var detail struct {
		Cards []struct{ Description string }
	}
	must(json.Unmarshal(rec.Body.Bytes(), &detail))
	if len(detail.Cards) != 1 || detail.Cards[0].Description != strings.ReplaceAll(body, "QA1063CANARY", "[redacted]") {
		t.Error("a single authorized detail must retain the complete redacted request")
	}
	f.fact("SELECT FROM task_cards WHERE id=$1 AND description=$2", c["id"], body)
	f.fact("SELECT FROM ("+chatSessionSelect+"WHERE id=$1) s WHERE is_main AND last_message_preview='来自 A · 复核 资料'", target)
	f.fact("SELECT FROM ("+chatSessionSelect+"WHERE id=$1) s WHERE is_main AND last_message_preview='发给 B · 复核 资料'", f.origin)
	for raw, want := range map[string]string{
		"[旧资料](file:///" + strings.Repeat("长", 130) + ")": "来自 A · 旧资料",
		"FILE:///fixture": "来自 A",
		"[链接](https://example.org) file:///fixture": "来自 A · 链接",
	} {
		exec(f.ctx, f.a.db, "UPDATE task_cards SET title=$2 WHERE id=$1", c["id"], raw)
		f.fact("SELECT FROM ("+chatSessionSelect+"WHERE id=$1) s WHERE last_message_preview=$2", target, want)
	}
}

func TestCollaborationTopicLinks(t *testing.T) {
	for _, tc := range []struct{ locale, raw, title, preview string }{
		{"zh-CN", "FILE:///fixture", "协作话题", "来自 A"},
		{"en-US", "file:///project(1)/internal-note.txt", "Collaboration topic", "From A"},
		{"zh-CN", "复核 [资料](file:///project(v2)/internal-note.txt)", "复核 资料", "来自 A · 复核 资料"},
		{"zh-CN", "看 [甲](file:///a(b(c))/报告(1).txt) 和 [乙](https://example.org)", "看 甲 和 乙", "来自 A · 看 甲 和 乙"},
		{"zh-CN", "看 [甲](file:///a(b(c(d(e))))/" + strings.Repeat("字", 50) + ".txt)", "看 甲", "来自 A · 看 甲"},
	} {
		t.Run(tc.raw, func(t *testing.T) {
			f := topicFixture(t, "核对")
			f.startTopic("讨论")
			exec(f.ctx, f.a.db, "UPDATE users SET preferred_locale=$2 WHERE id=$1", f.p.UserID, tc.locale)
			card := f.send(f.sender, f.bots[1], map[string]any{"title": tc.raw}, 202)["collaboration"].(map[string]any)
			f.fact("SELECT FROM ("+chatSessionSelect+"WHERE id=$1) s WHERE title='讨论' AND last_message_preview=$2", card["target_session_id"], tc.preview)
			// In 1.0.6 each collaboration created its own topic using the raw card title.
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET title=$2,collaboration_id=$3,topic_key=NULL WHERE id=$1",
				card["target_session_id"], textPreview(tc.raw, sessionTitleLimit), card["id"])
			page := f.request("GET", "bots/"+f.bots[1]+"/topics?status=active", nil, 200)
			rows := page["items"].([]any)
			if len(rows) != 1 {
				t.Fatalf("expected one legacy topic, got %d", len(rows))
			}
			row := rows[0].(map[string]any)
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
	card := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND bot_id=$2 AND is_main", card["target_session_id"], f.bots[1])
	f.fact("SELECT FROM bot_sessions HAVING count(*)=2 AND bool_and(is_main)")
	j, _ := f.claim()
	f.finishTopicJob(j, "核对完成")
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	r, _ := f.claim()
	if r.Session != f.origin || r.Collaboration != card["id"] || r.Body != "核对完成" {
		t.Fatal("main receipt lost its address")
	}
	f.finishTopicJob(r, "已确认")
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='已确认' HAVING count(*)=1", f.origin)
	f.fact("SELECT FROM bot_sessions HAVING count(*)=2 AND bool_and(is_main)")
}

func (f topicTest) finishTopicJob(j *collaborationJob, text string) {
	f.t.Helper()
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: text}, nil) {
		f.t.Fatal("topic job did not commit")
	}
	f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))
}

func (f topicTest) create(bot, title string) string {
	f.t.Helper()
	return f.request("POST", "bots/"+bot+"/topics", map[string]string{"title": title}, 201)["id"].(string)
}

func (f topicTest) startTopic(title string) string {
	f.t.Helper()
	key := f.create(f.bots[0], title)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", key, f.turn)
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input)
		VALUES($1,$2,$3,'user','请把讨论要点交给同伴','{"owner_workbench":true}')`, id(), key, f.turn)
	f.sender = f.cap(f.p, f.bots[0], key, f.turn)
	return key
}

func TestTopicRelay(t *testing.T) {
	f := topicFixture(t, "主会话")
	a := f.startTopic("话题 1")
	unrelated := f.create(f.bots[1], "话题 1")
	card := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	b, token := f.claim()
	if b.Session == unrelated || b.Session != card["target_session_id"] {
		t.Fatal("same title is not the same topic")
	}
	f.send(token, f.bots[2], nil, 202)
	f.finishTopicJob(b, "")
	c, _ := f.claim()
	f.fact("SELECT FROM bot_sessions WHERE id IN ($1,$2,$3) AND title='话题 1' AND NOT is_main AND closed_at IS NULL HAVING count(DISTINCT bot_id)=3", a, b.Session, c.Session)
	f.finishTopicJob(c, "丙的结果")
	r, _ := f.claim()
	if r.Session != b.Session || r.Body != "丙的结果" || r.Parent != b.ID {
		t.Fatal("C did not resume B")
	}
	f.finishTopicJob(r, "乙的结果")
	// B owns the subtask. Sending its result does not close the task.
	exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", r.Task)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", a)
	r, _ = f.claim()
	if r.Session != a || r.Body != "乙的结果" || r.Task != card["task_id"] {
		t.Fatal("B did not resume A")
	}
	f.finishTopicJob(r, "汇总完成")
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", a, f.turn)
	for n, to := range []string{b.Session, c.Session} {
		got := f.send(f.sender, f.bots[n+1], map[string]any{"expect_reply": false}, 202)["collaboration"].(map[string]any)
		if got["target_session_id"] != to {
			t.Fatal("repeat contact did not reuse the active peer")
		}
		j, _ := f.claim()
		f.finishTopicJob(j, "完成")
	}
	f.request("PATCH", "sessions/"+b.Session+"/topic", map[string]string{"status": "archived"}, 200)
	f.send(f.sender, f.bots[1], map[string]any{"collaboration_id": card["id"], "expect_reply": false}, 202)
	next, _ := f.claim()
	if next.Session == b.Session || next.Session == unrelated {
		t.Fatal("archived or unrelated topic reused")
	}
	f.finishTopicJob(next, "再次完成")
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND closed_at IS NOT NULL", b.Session)
	f.request("PATCH", "sessions/"+b.Session+"/topic", map[string]string{"status": "active"}, 200)
	f.send(f.sender, f.bots[1], map[string]any{"expect_reply": false}, 202)
	restored, _ := f.claim()
	if restored.Session != next.Session {
		t.Fatal("restoring the archive stole the active route")
	}
	f.finishTopicJob(restored, "继续")
	f.fact("SELECT FROM bot_sessions WHERE id IN ($1,$2,$3) AND title='话题 1' AND closed_at IS NULL HAVING count(*)=3", a, c.Session, next.Session)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[1], next.Session}
	api.call(f.a.deleteChatSession, "DELETE", next.Session, "", "", 204)
	f.send(f.sender, f.bots[1], map[string]any{"expect_reply": false}, 202)
	last, _ := f.claim()
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND id NOT IN ($2,$3,$4) AND title='话题 1'", last.Session, unrelated, b.Session, next.Session)
	f.finishTopicJob(last, "删除后重新交接")
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='汇总完成'", a)
}

func TestTopicReturn(t *testing.T) {
	for _, mode := range []string{"archive", "delete", "clear", "before_claim"} {
		t.Run(mode, func(t *testing.T) {
			f := topicFixture(t, "主会话")
			origin := f.startTopic("话题 1")
			same := f.create(f.bots[0], "话题 1")
			card := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
			var j *collaborationJob
			if mode == "before_claim" {
				f.send(f.sender, f.bots[2], nil, 202)
			} else {
				j, _ = f.claim()
			}
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", origin)
			switch mode {
			case "archive":
				f.request("PATCH", "sessions/"+origin+"/topic", map[string]string{"status": "archived"}, 200)
			case "clear":
				f.a.gatewayIP = "127.0.0.1"
				url := "/api/v1/sessions/" + origin + "/history?version=" + historyVersion(f.ctx, f.a.db, f.p.UserID, origin)
				callPlatformAs(t, f.a, f.p.Subject, "DELETE", url, "clearSessionHistory", "", false, 200)
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1)", origin)
			case "delete", "before_claim":
				api := foregroundTestAPI{t, f.a, f.p, f.bots[0], origin}
				api.call(f.a.deleteChatSession, "DELETE", origin, "", "", 204)
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM bot_sessions WHERE id=$1)", origin)
			}
			if mode == "before_claim" {
				j, _ = f.claim()
			}
			f.finishTopicJob(j, "交付")
			if mode == "before_claim" {
				second, _ := f.claim()
				f.finishTopicJob(second, "第二份")
			}
			r, _ := f.claim()
			if r.Session == same || r.Session == origin || r.Collaboration != card["id"] || r.Task != card["task_id"] || r.Body != "交付" {
				t.Fatal("receipt switched task or entered an unrelated topic")
			}
			input, _, finish := f.a.startTestCard(t, r)
			if strings.Contains(string(input.Input), "请把讨论要点交给同伴") || len(input.History) != 0 {
				t.Fatal("new topic replayed a retired conversation")
			}
			finish("接到回执")
			f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Minute))
			if mode == "before_claim" {
				second, _ := f.claim()
				if second.Session != r.Session || second.Body != "第二份" {
					t.Fatal("parallel receipts diverged")
				}
				f.finishTopicJob(second, "收到第二份")
				req := httptest.NewRequest("GET", "/api/v1/workspace", nil).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
				w := httptest.NewRecorder()
				f.a.workspaceSnapshot(w, req)
				if w.Code != 200 || strings.Contains(w.Body.String(), `"origin_session_id":null`) {
					t.Fatal("detaching a topic broke the mobile collaboration address")
				}
			}
			f.fact(`SELECT FROM bot_sessions s JOIN items i ON i.session_id=s.id JOIN task_cards c ON c.task_id=i.id
				JOIN session_messages m ON (m.session_id,m.id)=(s.id,c.origin_message_id)
				WHERE s.id=$1 AND s.bot_id=$2 AND s.title='话题 1' AND NOT s.is_main AND s.closed_at IS NULL AND c.reply_to_card_id=$3 AND c.status='done'`, r.Session, f.bots[0], j.ID)
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='接到回执' HAVING count(*)=1", r.Session)
			if mode != "clear" {
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM bot_sessions WHERE id=$1 AND closed_at IS NULL)", origin)
			}
			f.fact("SELECT FROM bot_sessions WHERE id=$1 AND closed_at IS NULL", j.Session)
		})
	}
}

func TestTopicLateReceipt(t *testing.T) {
	f := topicFixture(t, "主会话")
	origin := f.startTopic("旧标题")
	f.send(f.sender, f.bots[1], nil, 202)
	f.send(f.sender, f.bots[2], nil, 202)
	b, _ := f.claim()
	c, _ := f.claim()
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", origin)
	f.request("PATCH", "sessions/"+origin+"/topic", map[string]string{"status": "archived"}, 200)

	f.finishTopicJob(b, "第一份")
	first, _ := f.claim()
	f.finishTopicJob(first, "已收第一份")
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], first.Session}
	api.call(f.a.updateChatSession, "PATCH", first.Session, `{"title":"主人改名"}`, "", 200)
	f.finishTopicJob(c, "第二份")
	last, _ := f.claim()
	if last.Session != first.Session || last.Body != "第二份" {
		t.Fatal("late receipt did not reuse the active copy")
	}
	f.finishTopicJob(last, "已收第二份")
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND closed_at IS NULL AND title='主人改名' AND title_customized", first.Session)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND closed_at IS NOT NULL AND title='旧标题'", origin)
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
	f.fact("SELECT FROM bot_sessions HAVING count(*)=2 AND bool_and(is_main)")
}

func TestTopicTransfer(t *testing.T) {
	for _, from := range []string{"main", "topic"} {
		t.Run(from, func(t *testing.T) {
			f := topicFixture(t, "只把发布要点转给话题 2，不要转发上下文")
			source := f.main()
			bot := f.bots[0]
			if from == "topic" {
				source = f.startTopic("话题 1")
				bot = f.bots[1]
			}
			dest := f.create(bot, "话题 2")
			old := f.create(bot, "话题 2")
			f.request("PATCH", "sessions/"+old+"/topic", map[string]string{"status": "archived"}, 200)
			f.create(bot, "话题 20")
			args := map[string]any{"title": "话题 2", "message": "周四灰度，周五复盘。"}
			if bot != f.bots[0] {
				args["pai_id"] = bot
			}
			op := digest(id())
			for range 2 {
				got := f.tool(f.sender, "use_action", map[string]any{"action": "topics.send", "input": args}, 200, op)
				if got["session_id"] != dest || got["message_id"] == nil {
					t.Fatal("no exact active target receipt")
				}
			}
			f.fact(`SELECT FROM session_messages WHERE session_id=$1 HAVING count(*)=1 AND bool_and(content=$2
				AND queue_input#>>'{topic_message,source_session_id}'=$3 AND role='assistant')`, dest, args["message"], source)
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1)", old)
			f.action("topics.send", map[string]any{"session_id": old, "message": "不要复活"}, 409)
			f.action("topics.send", map[string]any{"session_id": dest, "pai_id": f.bots[2], "message": "不得串派"}, 403)
			f.action("topics.send", map[string]any{"session_id": dest, "message": strings.Repeat("字", 601)}, 400)
			f.create(bot, "话题 2")
			if f.tool(f.sender, "use_action", map[string]any{"action": "topics.send", "input": args}, 200, op)["session_id"] != dest {
				t.Fatal("retry lost its confirmed destination after a name collision")
			}
			if len(f.action("topics.send", args, 200)["candidates"].([]any)) != 2 {
				t.Fatal("ambiguous active titles")
			}
			f.fact("SELECT FROM session_messages WHERE session_id=$1 HAVING count(*)=1", dest)
			f.origin, f.bots[0] = dest, bot
			frame, next := f.startOwnerTurn("接着讲")
			var grant protocol.TurnStartPayload
			must(json.Unmarshal(frame.Payload, &grant))
			history := string(mustJSON(grant.History))
			if !strings.Contains(history, args["message"].(string)) || strings.Contains(history, "只把发布要点") {
				t.Fatal("target did not receive only the extracted note")
			}
			answer := "周四开始。"
			must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
			next(protocol.TurnCommitted)
		})
	}
}
