package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/server/internal/connector"
)

type imFixture struct {
	a   *app
	p   actor
	bot string
	ctx context.Context
	t   *testing.T
}

func newIMFixture(t *testing.T) *imFixture {
	t.Helper()
	a := platformTestApp(t)
	configureTestCLI(a)
	ctx := context.Background()
	p := actor{Subject: "platform-owner", UserID: a.initUser(ctx, "platform-owner"), Expires: time.Now().Add(time.Hour)}
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", p.UserID).Scan(&bot))
	return &imFixture{a: a, p: p, ctx: ctx, t: t, bot: bot}
}

func (f *imFixture) external(kind, chatType string) connector.Inbound {
	event := connector.Inbound{UserID: f.p.UserID, ConnectorID: id(), BotID: f.bot, Kind: kind, AppID: id(), SenderID: "member", ChatType: chatType, ChatID: id()}
	exec(f.ctx, f.a.db, `INSERT INTO connectors(user_id,bot_id,id,kind,name,app_id,enabled) VALUES($1,$2,$3,$4,'Fixture',$5,true)`, event.UserID, event.BotID, event.ConnectorID, kind, event.AppID)
	return event
}

func (f *imFixture) submit(e connector.Inbound, text string) (connector.Inbound, string) {
	f.t.Helper()
	e.MessageID, e.ReplyID, e.Text = id(), id(), text
	if err := f.a.SubmitIM(f.ctx, e); err != nil {
		f.t.Fatal(err)
	}
	var session string
	must(f.a.db.QueryRow("SELECT session_id FROM connector_inbox WHERE user_id=$1 AND connector_id=$2 AND external_message_id=$3", e.UserID, e.ConnectorID, e.MessageID).Scan(&session))
	return e, session
}

func TestIMConversationLifecycle(t *testing.T) {
	f := newIMFixture(t)
	manual := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bot, "手动会话")
	for _, kind := range []string{"feishu", "wechat"} {
		for _, chat := range []string{"p2p", "group"} {
			t.Run(kind+"/"+chat, func(t *testing.T) {
				e := f.external(kind, chat)
				_, first := f.submit(e, "你好")
				if _, v := f.submit(e, "继续"); v != first {
					t.Fatal("active conversation changed")
				}
				exec(f.ctx, f.a.db, `UPDATE bot_sessions SET im_last_activity_at=clock_timestamp()-interval '12 hours' WHERE id=$1`, first)
				_, second := f.submit(e, "再次联络")
				if first == second {
					t.Fatal("idle conversation reused")
				}
				exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant','保留的历史')`, id(), second)
				path := "/api/v1/sessions/" + second + "/close"
				one := platformObject(t, callPlatform(t, f.a, "POST", path, "closeChatSession", "{}", false, 200))
				two := platformObject(t, callPlatform(t, f.a, "POST", path, "closeChatSession", "{}", false, 200))
				if one["closed_at"] == nil || one["closed_at"] != two["closed_at"] || one["connector_kind"] != kind || one["connector_id"] != e.ConnectorID {
					t.Fatal("close is not idempotent", one, two)
				}
				if exists(f.ctx, f.a.db, "SELECT 1 FROM bot_sessions WHERE im_last_activity_at IS NOT NULL AND id=$1", second) || !exists(f.ctx, f.a.db, "SELECT 1 FROM session_messages WHERE session_id=$1 AND content='保留的历史'", second) {
					t.Fatal("close lost history or retained a binding")
				}
				_, third := f.submit(e, "新的内容")
				if third == second {
					t.Fatal("closed session reused")
				}
				callPlatform(t, f.a, "DELETE", "/api/v1/sessions/"+third, "deleteChatSession", "", false, 204)
				_, current := f.submit(e, "删除后的首条")
				if current == third || exists(f.ctx, f.a.db, "SELECT 1 FROM bot_sessions WHERE im_last_activity_at IS NOT NULL AND id=$1", third) {
					t.Fatal("deleted binding reused")
				}
				for _, cmd := range []string{"/new", "新开会话", "开启新会话", "/new 帮我看看日志", "新开会话：帮我看看日志", "开启新会话 帮我看看日志", "新开会话，帮我看看日志", "新开会话帮我看看日志"} {
					ev, next := f.submit(e, cmd)
					if next == current {
						t.Fatal(cmd, "failed to rotate")
					}
					if strings.Contains(cmd, "日志") {
						if !exists(f.ctx, f.a.db, "SELECT 1 FROM connector_inbox WHERE session_id=$1 AND state='waiting' AND body='帮我看看日志'", next) {
							t.Fatal("command lost suffix")
						}
					} else if !exists(f.ctx, f.a.db, "SELECT 1 FROM connector_inbox WHERE session_id=$1 AND state='reply' AND reply_text=$2", next, newIMConfirmation) {
						t.Fatal("missing confirmation")
					}
					start := next
					if err := f.a.SubmitIM(f.ctx, ev); err != nil {
						t.Fatal(err)
					}
					must(f.a.db.QueryRow("SELECT id FROM bot_sessions WHERE im_last_activity_at IS NOT NULL AND user_id=$1 AND connector_id=$2 AND external_chat_id=$3", e.UserID, e.ConnectorID, e.ChatID).Scan(&next))
					if next != start {
						t.Fatal("redelivery changed binding")
					}
					current = next
				}
				if _, next := f.submit(e, "/newspaper"); next != current {
					t.Fatal("ordinary slash-prefixed text switched sessions")
				}
			})
		}
	}
	if !exists(f.ctx, f.a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND closed_at IS NULL AND connector_id IS NULL AND title='手动会话'", manual) {
		t.Fatal("manual conversation changed")
	}
}

func TestIMDurableBurstAndDelivery(t *testing.T) {
	f := newIMFixture(t)
	e := f.external("feishu", "group")
	d := f.a.imDispatcher()
	initial, thread := f.submit(e, "one")
	e.SenderID = "second"
	second, _ := f.submit(e, "two")
	if err := f.a.SubmitIM(f.ctx, second); err != nil {
		t.Fatal(err)
	}
	second.Text = "conflict"
	if err := f.a.SubmitIM(f.ctx, second); err == nil {
		t.Fatal("accepted conflicting replay")
	}
	if !exists(f.ctx, f.a.db, `SELECT FROM admissions a JOIN decisions d ON d.id=a.decision_id
 JOIN notification_intents n ON n.decisions ? d.id JOIN items i ON i.id=a.task_id
 WHERE a.scope_json->>'thread'=$1 AND d.status='pending' AND i.status='needs-you'
 HAVING count(distinct a.session_id)=2 AND count(distinct a.scope_json->>'principal')=2`, thread) {
		t.Fatal("merged requests or missing intents")
	}
	if f.a.foregroundDispatcher().claim(f.ctx) != nil || d.workReply(f.ctx) {
		t.Fatal("pre-approval side effect")
	}
	var source string
	must(f.a.db.QueryRow("SELECT seq::text FROM connector_inbox WHERE external_message_id=$1", initial.MessageID).Scan(&source))
	approveAndFinish(t, f.a, f.ctx, source)
	var sent []connector.Delivery
	d.send = func(ctx context.Context, user, key string, m connector.Delivery) error {
		if user != e.UserID || key != e.ConnectorID || m.ChatID != e.ChatID || m.AppID != e.AppID || m.ReplyID != initial.ReplyID || strings.Contains(m.Text, "private") {
			t.Error("unbound result")
		}
		sent = append(sent, m)
		if len(sent) == 1 {
			return errors.New("disconnected")
		}
		return nil
	}
	if !d.workReply(f.ctx) || d.workReply(f.ctx) {
		t.Fatal("retry ignored backoff")
	}
	exec(f.ctx, f.a.db, "UPDATE connector_inbox SET available_at=now() WHERE session_id=$1", thread)
	if !d.workReply(f.ctx) || d.workReply(f.ctx) || len(sent) != 2 || sent[0].DeliveryID != sent[1].DeliveryID {
		t.Fatal("unexpected sends", len(sent))
	}
}

func approveAndFinish(t *testing.T, a *app, ctx context.Context, source string) {
	t.Helper()
	var session, task, activity, approval, user string
	must(a.db.QueryRow("SELECT session_id,task_id,decision_id,id,user_id FROM admissions WHERE source_id=$1", source).Scan(&session, &task, &activity, &approval, &user))
	for _, code := range []int{200, 409} {
		callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/approvals/"+approval, "answerApproval", string(mustJSON(map[string]string{"task_id": task, "activity_id": activity, "decision": "allow"})), false, code)
	}
	j := a.collaborationDispatcher().claim(ctx)
	if j == nil || j.Session != session {
		t.Fatal("missing bounded turn")
	}
	var count int
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		must(json.NewDecoder(r.Body).Decode(&body))
		if r.URL.Path != "/chat" || body["workspace_write_mode"] != "ingress" || body["source_task_id"] != task {
			t.Error("unbound model invocation")
		}
		count++
		jsonOut(w, 200, map[string]string{"text": "private result"})
	}))
	defer server.Close()
	a.runtimeURL = server.URL
	a.collaborationDispatcher().runJob(ctx, j)
	a.settleIngress(ctx)
	if count != 1 || !exists(ctx, a.db, "SELECT FROM admissions WHERE id=$1 AND finalized_at IS NOT NULL", approval) {
		t.Fatal("unsettled approval", count)
	}
}

func TestIMRedeliveryRecoveryAndAsyncConfirmation(t *testing.T) {
	f := newIMFixture(t)
	e := f.external("wechat", "p2p")
	d := f.a.imDispatcher()
	e.MessageID, e.ReplyID, e.Text = id(), id(), "/new"
	var group sync.WaitGroup
	for range 5 {
		group.Add(1)
		go func() {
			defer group.Done()
			if err := f.a.SubmitIM(f.ctx, e); err != nil {
				t.Error(err)
			}
		}()
	}
	group.Wait()
	var count int
	must(f.a.db.QueryRow("SELECT count(*) FROM bot_sessions WHERE connector_id=$1", e.ConnectorID).Scan(&count))
	if count != 1 {
		t.Fatal("concurrent command redeliveries created", count, "sessions")
	}
	sent := 0
	d.send = func(ctx context.Context, user, key string, m connector.Delivery) error { sent++; return nil }
	if !d.workReply(f.ctx) || d.workReply(f.ctx) || sent != 1 {
		t.Fatal("pure command should only reply once")
	}

	_, session := f.submit(e, "交给设备")
	f.submit(e, "再汇报一次")
	f.a.recoverIMTurns(f.ctx)
	if d.workReply(f.ctx) || f.a.foregroundDispatcher().claim(f.ctx) != nil || !exists(f.ctx, f.a.db, "SELECT FROM connector_inbox WHERE session_id=$1 AND state='waiting' HAVING count(*)=2", session) {
		t.Fatal("restart activated pending requests")
	}
}

func TestIMAdmissionScope(t *testing.T) {
	f := newIMFixture(t)
	e := f.external("feishu", "group")
	e.MessageID, e.ReplyID, e.Text = id(), id(), "这条消息需要去重"
	exec(f.ctx, f.a.db, `UPDATE connectors SET config='{"allowed_senders":["allowed"]}' WHERE id=$1`, e.ConnectorID)
	if err := f.a.SubmitIM(f.ctx, e); err != nil {
		t.Fatal(err)
	}
	e.SenderOpenID = "allowed"
	account := e.AppID
	e.AppID = id()
	if err := f.a.SubmitIM(f.ctx, e); err != nil {
		t.Fatal(err)
	}
	if exists(f.ctx, f.a.db, "SELECT 1 FROM connector_inbox WHERE connector_id=$1", e.ConnectorID) {
		t.Fatal("stale account or unlisted sender admitted")
	}
	e.AppID = account
	if err := f.a.SubmitIM(f.ctx, e); err != nil {
		t.Fatal(err)
	}
	if !exists(f.ctx, f.a.db, "SELECT 1 FROM connector_inbox WHERE connector_id=$1 AND source_app_id=$2", e.ConnectorID, account) {
		t.Fatal("allowlisted sender was not accepted")
	}
	exec(f.ctx, f.a.db, "UPDATE connectors SET app_id=$2 WHERE id=$1", e.ConnectorID, id())
	if f.a.foregroundDispatcher().claim(f.ctx) != nil || exists(f.ctx, f.a.db, "SELECT FROM bound_ingress WHERE actor=$1", e.ConnectorID) {
		t.Fatal("old message crossed platform account switch")
	}
}

func TestIMCannotUseCrossSessionWorkerTools(t *testing.T) {
	for _, kind := range []string{"feishu", "wechat"} {
		t.Run(kind, func(t *testing.T) {
			f := newIMFixture(t)
			e := f.external(kind, "p2p")
			exec(f.ctx, f.a.db, "UPDATE connectors SET trust_mode='bot_judged' WHERE id=$1", e.ConnectorID)
			seedPrivateMemory(f.a, f.p.UserID, f.bot)
			f.submit(e, "summarize")
			j := f.a.collaborationDispatcher().claim(f.ctx)
			if j == nil {
				t.Fatal("missing autonomous turn")
			}
			var token string
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var in map[string]any
				must(json.NewDecoder(r.Body).Decode(&in))
				token, _ = in["token"].(string)
				if in["ingress_mode"] != botJudged || !strings.Contains(in["memory"].(string), privateHome) {
					t.Error("missing read projection")
				}
				cf := collaborationFixture{a: f.a, ctx: f.ctx, p: f.p, t: t}
				for _, tool := range []string{"dispatch_worker", "send_to_bot", "forward_to_session", "save_memory", "create_schedule", "send_connector_message", "update_project_task"} {
					cf.tool(token, tool, nil, 403)
				}
				cf.tool(token, "read_memory_index", nil, 200)
				cf.tool(token, "ask_project_task", map[string]any{"question": "confirm?"}, 200)
				jsonOut(w, 200, map[string]string{"text": ""})
			}))
			defer server.Close()
			f.a.runtimeURL = server.URL
			f.a.collaborationDispatcher().runJob(f.ctx, j)
			f.a.settleIngress(f.ctx)
			if token == "" || exists(f.ctx, f.a.db, "SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND NOT EXISTS(SELECT FROM decisions d WHERE (d.session_id,d.id)=(session_messages.session_id,session_messages.id))", j.Session) ||
				!exists(f.ctx, f.a.db, "SELECT FROM decisions WHERE session_id=$1 AND kind='task-question' AND status='pending'", j.Session) || f.a.imDispatcher().workReply(f.ctx) {
				t.Fatal("card-only answer did not wait")
			}
		})
	}
}
