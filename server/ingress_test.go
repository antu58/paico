package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/server/internal/connector"
	webhookdriver "github.com/antu58/paico/server/internal/connector/webhook"
)

func TestPrivateBindingAndImmediateRevocation(t *testing.T) {
	f := newIMFixture(t)
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("a", 40))
	e := f.external("feishu", "p2p")
	exec(f.ctx, f.a.db, "UPDATE connectors SET secret_ciphertext=$1 WHERE id=$2", f.a.encrypt("fixture-only"), e.ConnectorID)
	patch := func(body string, status int) {
		t.Helper()
		callPlatform(t, f.a, "PATCH", "/api/v1/bots/"+e.BotID+"/connectors/"+e.ConnectorID, "updateBotConnector", body, false, status)
	}
	patch(`{"trust_mode":"full_trust"}`, 400)
	var code string
	f.a.imDispatcher().send = func(_ context.Context, user, key string, d connector.Delivery) error {
		if user != e.UserID || key != e.ConnectorID || d.ChatID != e.ChatID {
			t.Fatal("binding challenge redirected")
		}
		code = d.Text[len(d.Text)-16:]
		return nil
	}
	group := e
	group.ChatType = "group"
	group.ChatID = id()
	f.submit(group, "/bind")
	if code != "" {
		t.Fatal("group acquired proof")
	}
	f.submit(e, "/bind")
	if code == "" || exists(f.ctx, f.a.db, "SELECT FROM admissions WHERE actor=$1", e.ConnectorID) {
		t.Fatal("challenge created real work")
	}
	body := string(mustJSON(map[string]string{"trust_mode": fullTrust, "binding_code": code}))
	patch(body, 200)
	patch(body, 400)
	f.submit(e, "private request")
	other := e
	other.SenderID = "guest"
	f.submit(other, "sender mismatch")
	f.submit(group, "not private")
	if !exists(f.ctx, f.a.db, `SELECT FROM live_ingress WHERE mode='full_trust' HAVING count(*)=1`) ||
		!exists(f.ctx, f.a.db, "SELECT FROM admissions WHERE status='pending' HAVING count(*)=2") {
		t.Fatal("trust escaped the verified identity")
	}
	patch(`{"enabled":false}`, 200)
	if exists(f.ctx, f.a.db, "SELECT FROM bound_ingress") {
		t.Fatal("disabled connector is still live")
	}
	patch(`{"enabled":true}`, 200)
	f.a.settleIngress(f.ctx)
	if exists(f.ctx, f.a.db, "SELECT FROM admissions WHERE actor=$1 AND finalized_at IS NULL", e.ConnectorID) ||
		exists(f.ctx, f.a.db, "SELECT FROM decisions WHERE status='pending'") || f.a.foregroundDispatcher().claim(f.ctx) != nil || f.a.imDispatcher().workReply(f.ctx) {
		t.Fatal("reenable resurrected old work")
	}
}

func TestAdmissionDuplicateAndConcurrentDecision(t *testing.T) {
	f := newIMFixture(t)
	event, _ := f.submit(f.external("wechat", "p2p"), "single decision")
	must(f.a.SubmitIM(f.ctx, event))
	var session, task, activity, approval string
	must(f.a.db.QueryRow("SELECT session_id,task_id,decision_id,id FROM admissions WHERE actor=$1", event.ConnectorID).Scan(&session, &task, &activity, &approval))
	if !exists(f.ctx, f.a.db, "SELECT FROM admissions WHERE actor=$1 HAVING count(*)=1", event.ConnectorID) ||
		!exists(f.ctx, f.a.db, "SELECT FROM decisions WHERE task_id=$1 AND status='pending' HAVING count(*)=1", task) ||
		f.a.foregroundDispatcher().claim(f.ctx) != nil || f.a.collaborationDispatcher().claim(f.ctx) != nil {
		t.Fatal("duplicate or executable pending admission")
	}
	results := make(chan int, 2)
	for range 2 {
		go func() {
			body := string(mustJSON(map[string]string{"task_id": task, "activity_id": activity, "decision": "allow"}))
			r := httptest.NewRequest("POST", "/", strings.NewReader(body))
			r.SetPathValue("id", session)
			r.SetPathValue("approval", approval)
			w := httptest.NewRecorder()
			recoverHTTP(http.HandlerFunc(f.a.answerApproval)).ServeHTTP(w, r.WithContext(context.WithValue(f.ctx, contextKey{}, f.p)))
			results <- w.Code
		}()
	}
	first, second := <-results, <-results
	if !(first == 200 && second == 409 || first == 409 && second == 200) {
		t.Fatalf("approval statuses: %d, %d", first, second)
	}
	d := f.a.collaborationDispatcher()
	if job := d.claim(f.ctx); job == nil || job.Task != task || job.Session != session {
		t.Fatal("approval did not admit a bound task")
	}
	if d.claim(f.ctx) != nil || !exists(f.ctx, f.a.db, "SELECT FROM task_cards WHERE task_id=$1 AND from_kind='admission' HAVING count(*)=1", task) {
		t.Fatal("duplicate execution after concurrent approval")
	}
}

func TestRejectedIngressNeverExecutesOrReplies(t *testing.T) {
	f := newIMFixture(t)
	e := f.external("wechat", "p2p")
	f.submit(e, "reject")
	var session, task, activity, approval string
	must(f.a.db.QueryRow("SELECT session_id,task_id,decision_id,id FROM admissions WHERE actor=$1", e.ConnectorID).Scan(&session, &task, &activity, &approval))
	callPlatform(t, f.a, "POST", "/api/v1/sessions/"+session+"/approvals/"+approval, "answerApproval", string(mustJSON(map[string]string{"task_id": task, "activity_id": activity, "decision": "deny"})), false, 200)
	f.a.settleIngress(f.ctx)
	if !exists(f.ctx, f.a.db, "SELECT FROM connector_inbox WHERE admission_id=$1 AND state='revoked' AND reply_text=''", approval) ||
		f.a.foregroundDispatcher().claim(f.ctx) != nil || f.a.imDispatcher().workReply(f.ctx) {
		t.Fatal("rejected request had effects")
	}
}

func TestVisibilityLeaseRejectsOldSceneAndIdleInput(t *testing.T) {
	f := newIMFixture(t)
	session := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bot, "active")
	install, scene, generation := id(), id(), id()
	exec(f.ctx, f.a.db, "INSERT INTO notification_views(user_id,installation,scene,generation,connected_until) VALUES($1,$2,$3,$4,now()+interval '30 seconds')", f.p.UserID, install, scene, generation)
	report := func(gen string, seq, idle int, s string) {
		t.Helper()
		body := mustJSON(map[string]any{"installation": install, "scene": scene, "generation": gen, "seq": seq, "typing": seq == 2, "idle_ms": idle, "visible_session_id": s})
		callPlatform(t, f.a, "POST", "/api/v1/notifications/visibility", "reportVisibility", string(body), false, 204)
	}
	report(generation, 2, 50000, session)
	report(id(), 5, 0, "")
	report(generation, 1, 0, "")
	report(generation, 3, 0, id())
	if !exists(f.ctx, f.a.db, "SELECT FROM notification_views WHERE visible_session_id=$1 AND seq=2 AND typing_until BETWEEN now() AND now()+interval '6 seconds' AND valid_until BETWEEN now() AND now()+interval '10 seconds'", session) {
		t.Fatal("wrong TTL or foreign scene overwrote lease")
	}
	report(generation, 4, 60000, session)
	if exists(f.ctx, f.a.db, "SELECT FROM notification_views WHERE typing_until IS NOT NULL OR valid_until>clock_timestamp()") {
		t.Fatal("idle view suppressed reminders")
	}
	report(generation, 5, 0, "")
	if exists(f.ctx, f.a.db, "SELECT FROM notification_views WHERE visible_session_id IS NOT NULL") {
		t.Fatal("blur did not clear lease")
	}
}

func TestConnectorTopic(t *testing.T) {
	for _, kind := range []string{"feishu", "wechat", "webhook"} {
		t.Run(kind, func(t *testing.T) {
			f := newIMFixture(t)
			t.Setenv("CONNECTOR_ENCRYPTION_KEY", digest(id()))
			b := id()
			exec(f.ctx, f.a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename)
				SELECT host_node_id,user_id,$2,'Other','seed','seed.webp' FROM bots WHERE id=$1`, f.bot, b)
			topics := topicTest{&collaborationFixture{a: f.a, p: f.p, t: t, ctx: f.ctx, bots: []string{f.bot, b}}}
			main := topics.main()
			first, second, foreign := topics.create(f.bot, "收件"), topics.create(f.bot, "周报"), topics.create(b, "周报")
			path := "/api/v1/bots/" + f.bot + "/connectors"
			opts := map[string]any{"kind": kind, "name": "收件箱", "enabled": true, "app_id": "app", "app_secret": "fixture", "bot_id": "app", "secret": "fixture", "inbound_enabled": true, "default_topic_id": first}
			row := platformObject(t, callPlatform(t, f.a, "POST", path, "createBotConnector", string(mustJSON(opts)), false, 201))
			key := row["id"].(string)
			if row["default_topic_id"] != first {
				t.Fatal("create lost default topic")
			}
			patch := func(input any, status int) {
				t.Helper()
				callPlatform(t, f.a, "PATCH", path+"/"+key, "updateBotConnector", string(mustJSON(input)), false, status)
			}
			check := func(want string, reset bool) {
				t.Helper()
				var list []map[string]any
				must(json.Unmarshal(callPlatform(t, f.a, "GET", path, "listBotConnectors", "", false, 200).Body.Bytes(), &list))
				if len(list) != 1 || list[0]["default_topic_id"] != want || (list[0]["topic_unavailable"] == true) != reset {
					t.Fatal("unexpected connector destination or fallback")
				}
			}
			check(first, false)
			patch(map[string]string{"name": "收件箱 2"}, 200)
			check(first, false)
			chat := id()
			deliver := func(goal, want string) string {
				t.Helper()
				if kind == "webhook" {
					body := mustJSON(map[string]string{"event": goal})
					headers := webhookdriver.SampleHeaders("standard", row["inbound_secret"].(string), id(), body, time.Now())
					for range 2 {
						req := httptest.NewRequest("POST", "/api/v1/webhooks/inbound/"+row["config"].(map[string]any)["public_id"].(string), bytes.NewReader(body))
						req.Header = headers.Clone()
						req.RemoteAddr = f.a.gatewayIP + ":1234"
						w := httptest.NewRecorder()
						f.a.handler().ServeHTTP(w, req)
						if w.Code != 202 {
							t.Fatalf("signed webhook returned %d", w.Code)
						}
					}
				} else {
					ev, _ := f.submit(connector.Inbound{UserID: f.p.UserID, ConnectorID: key, BotID: f.bot, Kind: kind, AppID: "app", SenderID: "guest", ChatType: "group", ChatID: chat}, goal)
					must(f.a.SubmitIM(f.ctx, ev))
				}
				var thread, source string
				must(f.a.db.QueryRow(`SELECT a.scope_json->>'thread',a.source_id FROM admissions a JOIN decisions d ON d.id=a.decision_id
				   JOIN items i ON i.id=a.task_id JOIN session_messages m ON m.id=d.id
				   WHERE a.actor=$1 AND a.session_id=$2 AND i.session_id=$2 AND m.session_id=$2 AND a.status='pending'
				   AND strpos(m.content,$3)>0`, key, want, goal).Scan(&thread, &source))
				topics.fact("SELECT FROM admissions WHERE actor=$1 AND source_id=$2 AND session_id<>$3 HAVING count(*)=1", key, source, thread)
				return thread
			}
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", first, id())
			thread := deliver("第一件", first)
			topics.fact("SELECT FROM items WHERE session_id=$1 AND source_turn_id IS NULL", first)
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", first)
			for _, bad := range []string{foreign, main, thread, id()} {
				patch(map[string]string{"default_topic_id": bad}, 400)
			}
			patch(map[string]string{"default_topic_id": second}, 200)
			check(second, false)
			topics.fact("SELECT FROM bound_ingress WHERE session_id=$1 AND status='pending'", first)
			d := f.a.collaborationDispatcher()
			var task, activity, approval string
			must(f.a.db.QueryRow("SELECT task_id,decision_id,id FROM admissions WHERE actor=$1 AND session_id=$2", key, first).Scan(&task, &activity, &approval))
			callPlatform(t, f.a, "POST", "/api/v1/sessions/"+first+"/approvals/"+approval, "answerApproval", string(mustJSON(map[string]string{"task_id": task, "activity_id": activity, "decision": "allow"})), false, 200)
			exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input) VALUES($1,$2,'user','OWNER-PRIVATE','{"owner_workbench":true}')`, id(), first)
			job := d.claim(f.ctx)
			if job == nil || job.Session != first || job.Task != task {
				t.Fatal("existing admission moved")
			}
			data, token, finish := f.a.startTestCard(t, job)
			if len(data.History) > 0 || len(data.Resources) > 0 || data.CacheID != "" || bytes.Contains(data.Input, []byte("OWNER-PRIVATE")) {
				t.Fatal("private context leaked")
			}
			topics.tool(token, "read_topic", map[string]any{"session_id": first}, 403)
			finish("已处理")
			f.a.settleIngress(f.ctx)
			topics.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='已处理'", first)
			topics.request("PATCH", "sessions/"+second+"/topic", map[string]string{"status": "archived"}, 200)
			check("", true)
			deliver("回落", main)
			patch(map[string]string{"default_topic_id": second}, 400)
			topics.request("PATCH", "sessions/"+second+"/topic", map[string]string{"status": "active"}, 200)
			check("", true)
			patch(map[string]string{"default_topic_id": second}, 200)
			api := foregroundTestAPI{t, f.a, f.p, f.bot, second}
			api.call(f.a.deleteChatSession, "DELETE", second, "", "", 204)
			check("", true)
			deliver("删除后", main)
			patch(map[string]string{"default_topic_id": first}, 200)
			patch(map[string]string{"default_topic_id": ""}, 200)
			check("", false)
			deliver("清空后", main)
			topics.fact("SELECT FROM bot_sessions WHERE bot_id=$1 AND connector_kind IS NULL HAVING count(*)=2", f.bot)
		})
	}
}
