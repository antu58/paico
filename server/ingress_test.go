package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/antu58/paico/server/internal/connector"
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
