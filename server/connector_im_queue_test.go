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

	"github.com/antu58/skiff/server/internal/connector"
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
	a.llm = exampleCatalog()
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

func TestIMReplyTextBrandCompatibility(t *testing.T) {
	for _, tc := range []struct {
		name, eventID, text, want string
		systemGenerated           bool
	}{
		{"legacy trigger", "skiff.attention.123", legacyIMAttentionText, imAttentionText, true},
		{"new trigger", "skiff.attention.123", imAttentionText, imAttentionText, true},
		{"ordinary AI reply", "message-id", legacyIMAttentionText, legacyIMAttentionText, false},
		{"external event with reserved prefix", "skiff.attention.123", legacyIMAttentionText, legacyIMAttentionText, false},
		{"other system message", "other-system-event", legacyIMAttentionText, legacyIMAttentionText, true},
		{"nonexact trigger text", "skiff.attention.123", "前文\n" + legacyIMAttentionText, "前文\n" + legacyIMAttentionText, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := imReplyText(tc.eventID, tc.systemGenerated, tc.text); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
		})
	}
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
				exec(f.ctx, f.a.db, `UPDATE connector_conversations SET last_activity_at=clock_timestamp()-interval '12 hours' WHERE session_id=$1`, first)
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
				if exists(f.ctx, f.a.db, "SELECT 1 FROM connector_conversations WHERE session_id=$1", second) || !exists(f.ctx, f.a.db, "SELECT 1 FROM session_messages WHERE session_id=$1 AND content='保留的历史'", second) {
					t.Fatal("close lost history or retained a binding")
				}
				_, third := f.submit(e, "新的内容")
				if third == second {
					t.Fatal("closed session reused")
				}
				callPlatform(t, f.a, "DELETE", "/api/v1/sessions/"+third, "deleteChatSession", "", false, 204)
				_, current := f.submit(e, "删除后的首条")
				if current == third || exists(f.ctx, f.a.db, "SELECT 1 FROM connector_conversations WHERE session_id=$1", third) {
					t.Fatal("deleted binding reused")
				}
				for _, cmd := range []string{"/new", "新开会话", "开启新会话", "/new 帮我看看日志", "新开会话：帮我看看日志", "开启新会话 帮我看看日志", "新开会话，帮我看看日志", "新开会话帮我看看日志"} {
					ev, next := f.submit(e, cmd)
					if next == current {
						t.Fatal(cmd, "failed to rotate")
					}
					if strings.Contains(cmd, "日志") {
						if !exists(f.ctx, f.a.db, "SELECT 1 FROM connector_inbox WHERE session_id=$1 AND state='queued' AND body='帮我看看日志'", next) {
							t.Fatal("command lost suffix")
						}
					} else if !exists(f.ctx, f.a.db, "SELECT 1 FROM connector_inbox WHERE session_id=$1 AND state='reply' AND reply_text=$2", next, newIMConfirmation) {
						t.Fatal("missing confirmation")
					}
					start := next
					if err := f.a.SubmitIM(f.ctx, ev); err != nil {
						t.Fatal(err)
					}
					must(f.a.db.QueryRow("SELECT session_id FROM connector_conversations WHERE user_id=$1 AND connector_id=$2 AND external_chat_id=$3", e.UserID, e.ConnectorID, e.ChatID).Scan(&next))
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
	initial, session := f.submit(e, "第一条")
	claimed := make(chan struct{})
	unblock := make(chan struct{})
	var unblockOnce sync.Once
	release := func() { unblockOnce.Do(func() { close(unblock) }) }
	defer release()
	d.execute = func(ctx context.Context, j *imJob) (chatModelReply, error) {
		if j.body == "第一条" {
			close(claimed)
			select {
			case <-unblock:
			case <-ctx.Done():
				return chatModelReply{}, ctx.Err()
			}
			return chatModelReply{Text: "第一轮回复"}, nil
		}
		exec(ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,question_card) VALUES($1,$2,'assistant','请确认', '{"kind":"worker-decision"}')`, id(), session)
		exec(ctx, f.a.db, `UPDATE bot_sessions SET needs_you=skiff_session_pending(id) WHERE id=$1`, session)
		return chatModelReply{Text: "补充已收到"}, nil
	}
	done := make(chan bool, 1)
	go func() { done <- d.workModel(f.ctx) }()
	select {
	case <-claimed:
	case <-time.After(5 * time.Second):
		t.Fatal("no first turn")
	}
	e.SentAt = time.Now()
	third, _ := f.submit(e, "第三条")
	e.SentAt = e.SentAt.Add(-time.Second)
	f.submit(e, "第二条")
	if err := f.a.SubmitIM(f.ctx, third); err != nil {
		t.Fatal(err)
	}
	if j := d.claim(f.ctx); j != nil {
		t.Fatal("overlapping model turns", j.turn)
	}
	release()
	if !<-done {
		t.Fatal("first turn not completed")
	}
	if !d.workModel(f.ctx) || d.workModel(f.ctx) {
		t.Fatal("expected exactly one follow-up")
	}
	for _, body := range []string{"第一条", "第二条\n第三条"} {
		if !exists(f.ctx, f.a.db, "SELECT 1 FROM session_messages WHERE session_id=$1 AND role='user' AND status='sent' AND content=$2", session, body) {
			t.Fatal("missing merged input", body)
		}
	}
	var sent []connector.Delivery
	d.send = func(ctx context.Context, user, key string, m connector.Delivery) error {
		if user != e.UserID || key != e.ConnectorID || m.ChatID != e.ChatID || m.AppID != e.AppID {
			t.Fatal("delivery crossed conversation", m)
		}
		sent = append(sent, m)
		if len(sent) == 1 {
			return errors.New("disconnected")
		}
		return nil
	}
	if !d.workReply(f.ctx) || d.workReply(f.ctx) {
		t.Fatal("failed reply bypassed backoff or later reply overtook it")
	}
	exec(f.ctx, f.a.db, "UPDATE connector_inbox SET available_at=now() WHERE session_id=$1", session)
	if !d.workReply(f.ctx) || !d.workReply(f.ctx) || d.workReply(f.ctx) {
		t.Fatal("replies not drained")
	}
	if sent[0].ReplyID != initial.ReplyID || sent[0].DeliveryID != sent[1].DeliveryID || !strings.Contains(sent[2].Text, imAttentionText) {
		t.Fatal("reply correlation, retry or attention hint lost", sent)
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
	j := d.claim(f.ctx)
	if j == nil {
		t.Fatal("missing IM turn")
	}
	f.submit(e, "再汇报一次")
	// Boot first fences the old model capability and unresolved user message.
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", session)
	exec(f.ctx, f.a.db, "UPDATE session_messages SET status='failed' WHERE session_id=$1 AND status='sending'", session)
	f.a.recoverIMTurns(f.ctx)
	if !exists(f.ctx, f.a.db, "SELECT 1 FROM connector_inbox WHERE turn_id=$1 AND state='reply'", j.turn) {
		t.Fatal("interrupted turn lost user notification")
	}
	next := d.claim(f.ctx)
	if next == nil || next.body != "再汇报一次" {
		t.Fatal("queued user input did not survive restart", next)
	}
	d.persistOutcome(next, chatModelReply{Text: "已提交设备任务"}, nil)
	for d.workReply(f.ctx) {
	}
	// A node asks for approval after the IM model turn has completed.
	worker := (&collaborationFixture{t: t, a: f.a, ctx: f.ctx, p: f.p}).worker(session, f.bot, "cloud", "running")
	exec(f.ctx, f.a.db, `UPDATE workers SET status='waiting_user',pending_question='{}',pending_question_id=$2 WHERE id=$1`, worker, id())
	var attention connector.Delivery
	d.send = func(ctx context.Context, user, key string, m connector.Delivery) error { attention = m; return nil }
	if !d.workReply(f.ctx) || d.workReply(f.ctx) || attention.ChatID != e.ChatID || attention.ReplyID != "" || attention.Text != imAttentionText {
		t.Fatal("missing asynchronous workbench confirmation", attention)
	}
	// The old trigger remains intact; the outbound mapping must not change
	// the stored notice, nor an ordinary model reply containing the same text.
	if !exists(f.ctx, f.a.db, "SELECT 1 FROM connector_inbox WHERE session_id=$1 AND external_message_id LIKE 'skiff.attention.%' AND reply_text=$2 AND state='done'", session, legacyIMAttentionText) {
		t.Fatal("legacy trigger notice should remain unchanged at rest")
	}
	exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded',pending_question=NULL,pending_question_id=NULL WHERE id=$1", worker)
	reply, _ := f.submit(e, "请逐字引用原通知")
	quoted := d.claim(f.ctx)
	if quoted == nil {
		t.Fatal("missing ordinary turn")
	}
	d.persistOutcome(quoted, chatModelReply{Text: legacyIMAttentionText}, nil)
	if !d.workReply(f.ctx) || attention.ReplyID != reply.ReplyID || attention.Text != legacyIMAttentionText {
		t.Fatal("ordinary model reply must not be rebranded", attention)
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
	if f.a.imDispatcher().claim(f.ctx) != nil {
		t.Fatal("old message crossed platform account switch")
	}
}

func TestIMCrossSessionWorkerTools(t *testing.T) {
	for _, kind := range []string{"feishu", "wechat"} {
		t.Run(kind, func(t *testing.T) {
			f := newIMFixture(t)
			configureModelFixture(t, f.a, "http://127.0.0.1:1/v1", "fixture")
			e := f.external(kind, "p2p")
			manual := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bot, "工作台任务")
			cf := collaborationFixture{t: t, ctx: f.ctx, a: f.a, p: f.p}
			worker := cf.worker(manual, f.bot, "cloud", "running")
			collabBot := id()
			exec(f.ctx, f.a.db, `INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'同事','icon','avatar.webp')`, f.p.UserID, collabBot)
			manualTurn := id()
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", manual, manualTurn)
			collab := cf.send(cf.cap(f.p, f.bot, manual, manualTurn), collabBot, nil, 202)["collaboration"].(map[string]any)["id"].(string)
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", manual)
			var prompt, token string
			server := httptest.NewServer(http.HandlerFunc(func(out http.ResponseWriter, r *http.Request) {
				var in map[string]any
				must(json.NewDecoder(r.Body).Decode(&in))
				prompt, _ = in["message"].(string)
				token, _ = in["token"].(string)
				if in["external"] != true || in["im_connector"] != true || r.URL.Path != "/scheduled-chat" {
					t.Errorf("missing external turn flags or route: %v %s", in, r.URL.Path)
				}
				for _, tool := range []string{"list_workers", "inspect_worker_progress", "cancel_worker"} {
					req := httptest.NewRequest("POST", "/internal/tools/"+tool, strings.NewReader(string(mustJSON(map[string]string{"worker_id": worker, "session_id": manual}))))
					req.Header.Set("Authorization", "Bearer "+token)
					result := httptest.NewRecorder()
					f.a.handler().ServeHTTP(result, req)
					if result.Code != 200 || !strings.Contains(result.Body.String(), worker) {
						t.Errorf("%s: %d %s", tool, result.Code, result.Body)
					}
				}
				jsonOut(out, 200, map[string]string{"text": "已查到并取消工作台任务。"})
			}))
			defer server.Close()
			f.a.runtimeURL = server.URL
			f.submit(e, "停掉工作台任务")
			if !f.a.imDispatcher().workModel(f.ctx) {
				t.Fatal("IM model did not claim input")
			}
			if !strings.Contains(prompt, worker) || !strings.Contains(prompt, collab) {
				t.Fatal("model did not receive this member’s in-flight work", prompt)
			}
			if !exists(f.ctx, f.a.db, "SELECT 1 FROM workers WHERE id=$1 AND session_id=$2 AND status='canceled'", worker, manual) {
				t.Fatal("workbench task still running")
			}
			req := httptest.NewRequest("POST", "/internal/tools/list_workers", strings.NewReader("{}"))
			req.Header.Set("Authorization", "Bearer "+token)
			result := httptest.NewRecorder()
			f.a.handler().ServeHTTP(result, req)
			if result.Code != 401 {
				t.Fatal("finished IM tool token remains active", result.Code)
			}
		})
	}
}
