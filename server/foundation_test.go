package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestFoundationTwoCardsOneReply(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	session, turn, u := a.createChatSession(ctx, a.db, p, bot, "双卡"), id(), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", session, turn)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id,queue_input) VALUES($1,$2,'user','U','sending',$3,'{"owner_workbench":true}')`, u, session, turn)
	f := collaborationFixture{t: t, ctx: ctx, p: p, a: a}
	token := f.cap(p, bot, session, turn)
	call := a.calls[token]
	call.ChatEngine = "claude"
	call.SourceMessageID = u
	a.calls[token] = call
	for _, choice := range []string{"allow", "deny"} {
		r := httptest.NewRequest("POST", "/internal/v1/approvals", strings.NewReader(`{"operation":"command","target":"workspace","timeout_seconds":3}`))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		done := make(chan struct{})
		go func() { defer close(done); a.toolTestHandler().ServeHTTP(w, r) }()
		var activity, task, approval string
		for n := 0; n < 200; n++ {
			err := a.db.QueryRow(`SELECT d.id,d.task_id,d.target_id FROM decisions d JOIN session_messages m ON m.id=d.id WHERE d.turn_id=$1 AND d.status='pending' AND m.reply_to_message_id IS NULL AND (d.payload_json->'card')->>'decision_id'=d.id`, turn).Scan(&activity, &task, &approval)
			if err == nil {
				break
			}
			if err != sql.ErrNoRows {
				t.Fatal(err)
			}
			time.Sleep(time.Millisecond * 5)
		}
		if activity == "" {
			<-done
			t.Fatalf("approval missing %d", w.Code)
		}
		callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/approvals/"+approval, "answerApproval", string(mustJSON(map[string]string{"task_id": task, "activity_id": activity, "decision": choice})), false, 200)
		<-done
		if w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
	f.fact(`SELECT FROM session_messages JOIN decisions USING(session_id,id) WHERE session_id=$1 AND reply_to_message_id IS NULL HAVING count(*)=2`, session)
	if !a.finishPlainChat(p, session, turn, "R-real-reply", "", true) {
		t.Fatal("reply not committed")
	}
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2,active_turn_expires_at=now()-interval '1 second' WHERE id=$1", session, turn)
	a.recoverForegroundTurn(ctx, expiredForeground{p, session, turn})
	f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL AND NOT needs_you`, session)
	r := callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/retry", "retryChatSession", `{"message_id":"`+u+`"}`, false, 200)
	if !strings.Contains(r.Body.String(), "R-real-reply") {
		t.Fatal("retry returned a card")
	}
	f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND reply_to_message_id=$2 AND content='R-real-reply' HAVING count(*)=1`, session, u)
}

func TestFoundationAdmissionAndAgyRouting(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	if a.nodes == nil {
		a.nodes = map[string]*nodeConn{}
	}
	f := collaborationFixture{t: t, ctx: ctx, p: p, a: a}
	connect, disconnect := reauditSocket(t, a, p, "agy")
	offline := connect("offline")
	disconnect(offline, "offline")
	ws := connect("local-agy")
	defer disconnect(ws, "local-agy")
	a.projectNodePreference(ctx, nodePreference{user: p.UserID, bot: bot, node: "local-agy", engine: "agy"})
	route := a.resolveExecution(ctx, a.db, p, bot, "", "")
	if route.Status != "ready" || route.NodeID != "local-agy" || route.Engine != "agy" {
		t.Fatal(route)
	}
	source := id()
	for range 2 {
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			a.proposeAdmission(ctx, t, p.UserID, bot, "shared", source, "guest", "核对公开资料")
		})
	}
	var session, task, activity, approval string
	must(a.db.QueryRow(`SELECT session_id,task_id,decision_id,id FROM admissions WHERE source_id=$1 AND status='pending'`, source).Scan(&session, &task, &activity, &approval))
	f.fact(`SELECT FROM bot_sessions WHERE id=$1 AND needs_you`, session)
	f.fact(`SELECT FROM event_outbox WHERE type='question.updated' AND payload->>'decision_id'=$1 AND payload->>'decision_status'='pending'`, activity)
	f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM workers WHERE task_id=$1)`, task)
	allow := func(want int) string {
		return callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/approvals/"+approval, "answerApproval", string(mustJSON(map[string]string{"task_id": task, "activity_id": activity, "decision": "allow"})), false, want).Body.String()
	}
	// A ready execution device cannot substitute for the original chat host.
	host := a.hosts(ctx, a.db, p)["fixture-host"].conn
	expires := host.expiresAt.Swap(0)
	if !strings.Contains(allow(409), "PAI_HOST_OFFLINE") {
		t.Fatal("missing host rejection")
	}
	f.fact(`SELECT FROM admissions WHERE id=$1 AND status='pending' AND NOT EXISTS(SELECT FROM admissions WHERE parent_admission_id=$1) AND NOT EXISTS(SELECT FROM session_messages WHERE session_id=$2 AND role='user')`, approval, session)
	host.expiresAt.Store(expires)
	allow(200)
	allow(409)
	f.fact(`SELECT FROM admissions WHERE parent_admission_id=$1 AND status='active' HAVING count(*)=1`, approval)
	j := a.foregroundDispatcher().claimAccount(ctx, p.UserID)
	if j == nil || j.session != session || j.host == nil {
		t.Fatal("approved grant not dispatched")
	}
	a.runBackgroundForeground(ctx, j)
	f.fact(`SELECT FROM workers w JOIN decisions d ON w.id=d.result_ref WHERE w.task_id=$1 AND w.node_id='local-agy' AND w.engine='agy' AND w.root_origin='external_im' AND d.status='accepted'`, task)
	f.fact(`SELECT FROM decisions WHERE task_id=$1 HAVING count(*)=1`, task)
	// An external root does not inherit write authority from an execution grant.
	exec(ctx, a.db, "UPDATE workers SET status='succeeded' WHERE task_id=$1", task)
	receipt, token := f.claim()
	if receipt.Session != session || receipt.Kind != "receipt" {
		t.Fatal("wrong receipt")
	}
	call := a.calls[token]
	call.Scheduled, call.Collaboration, call.SourceMessageID = true, true, receipt.ID
	tx(ctx, a.db, func(t *sql.Tx) {
		admitWorkspaceOrigin(ctx, t, &call)
		if call.pass().mode != "none" || call.pass().audience != externalMemoryAudience {
			f.t.Fatal("external root elevated")
		}
	})
	call.issueTools(map[string]any{"memory_audience": originOwner})
	a.calls[token] = call
	f.tool(token, "dispatch_worker", map[string]any{"task": "new"}, 403)
	f.tool(token, "use_action", map[string]any{"action": "memory", "input": map[string]any{"op": "add", "text": "已核对公开资料"}}, 403)
	f.tool(token, "use_action", map[string]any{"action": "memory", "input": map[string]any{"op": "find", "query": "已核对"}}, 403)
	f.tool(token, "save_memory", map[string]any{"action": "forget", "note": "已核对公开资料"}, 403)
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", session)
	f.tool(token, "read_memory_index", nil, 403)
	f.tool(token, "save_memory", map[string]any{"note": "stale"}, 403)
}

func TestFoundationDirectForm(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	if a.nodes == nil {
		a.nodes = map[string]*nodeConn{}
	}
	connect, disconnect := reauditSocket(t, a, p, "agy")
	ws := connect("local-agy")
	defer disconnect(ws, "local-agy")
	session, turn, message := a.createChatSession(ctx, a.db, p, bot, "提交执行"), id(), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", session, turn)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,status,turn_id,queue_input) VALUES($1,$2,'user','检查','sending',$3,'{"owner_workbench":true,"execute":true}')`, message, session, turn)
	ok, out := a.executionTurn(ctx, p, bot, session, turn, "检查", input{"execute": mustJSON(true), "node_id": mustJSON("local-agy")}, nil)
	if !ok || out["worker_id"] == nil {
		t.Fatal("unique target did not run")
	}
	f := collaborationFixture{t: t, ctx: ctx, p: p, a: a}
	f.fact(`SELECT FROM workers w JOIN bot_sessions s ON s.id=w.session_id WHERE w.session_id=$1 AND w.engine='agy' AND w.root_origin='owner_workbench' AND s.active_turn_id IS NULL AND NOT s.needs_you AND NOT EXISTS(SELECT FROM decisions WHERE session_id=$1)`, session)
	callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/retry", "retryChatSession", string(mustJSON(map[string]string{"message_id": message})), false, 409)
	f.fact("SELECT FROM workers WHERE session_id=$1 HAVING count(*)=1", session)
}

func TestFoundationIMAdmissionScope(t *testing.T) {
	im := newIMFixture(t)
	event := im.external("feishu", "group")
	_, session := im.submit(event, "请求设备执行")
	f := collaborationFixture{t: t, a: im.a, p: im.p, ctx: im.ctx}
	if im.a.foregroundDispatcher().claim(im.ctx) != nil {
		t.Fatal("pending request was executable")
	}
	f.fact("SELECT FROM admissions WHERE session_id<>$1 AND scope_json->>'thread'=$1", session)
	f.fact(`SELECT FROM admissions WHERE user_id=$1 AND channel='im' AND actor=$2 AND status='pending' AND session_id<>$3 HAVING count(*)=1`, im.p.UserID, event.ConnectorID, session)
	f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM workers WHERE user_id=$1)`, im.p.UserID)
	exec(im.ctx, im.a.db, "UPDATE admissions SET expires_at=now() WHERE user_id=$1", im.p.UserID)
	im.a.expireAdmissions(im.ctx)
	f.fact(`SELECT FROM decisions WHERE user_id=$1 AND kind='admission' AND status='expired'`, im.p.UserID)
}

func TestFoundationTaskCASQuestionEpoch(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	session, turn := a.createChatSession(ctx, a.db, p, bot, "验收"), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", session, turn)
	f := collaborationFixture{t: t, ctx: ctx, p: p, a: a}
	token := f.cap(p, bot, session, turn)
	row := f.tool(token, "create_project_task", map[string]any{"title": "版本", "done_means": "检查通过"}, 201)
	task := row["id"].(string)
	path := "/api/v1/tasks/" + task
	if row["version"] != float64(1) || row["done_means"] != "检查通过" {
		t.Fatal("initial version")
	}
	f.tool(token, "ask_project_task", map[string]any{"task_id": task, "expected_version": 1, "question": "哪种格式？", "options": []string{"文档", "表格"}}, 200)
	var activity string
	must(a.db.QueryRow(`SELECT id FROM decisions WHERE task_id=$1 AND kind='task-question' AND status='pending'`, task).Scan(&activity))
	if _, err := a.db.Exec("UPDATE decisions SET payload_json='{}' WHERE id=$1", activity); err == nil {
		t.Fatal("mutable decision intent")
	}
	if v := platformObject(t, callPlatform(t, a, "PATCH", path, "updateTask", `{"summary":"进度","expected_version":2}`, false, 200)); v["version"] != float64(2) {
		t.Fatal("progress invalidated semantic version")
	}
	if v := platformObject(t, callPlatform(t, a, "PATCH", path, "updateTask", `{"title":"过期","expected_version":1}`, false, 409)); v["current_version"] != float64(2) {
		t.Fatal(v)
	}
	callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/worker-decision", "answerWorkerDecision", string(mustJSON(map[string]string{"worker_id": activity, "task_id": task, "activity_id": activity, "question_id": activity, "option_id": "choice-0"})), false, 200)
	callPlatform(t, a, "PATCH", path, "updateTask", `{"status":"done","completion_note":"已核对"}`, false, 200)
	callPlatform(t, a, "PATCH", path, "updateTask", `{"status":"doing"}`, false, 409)
	callPlatform(t, a, "POST", path+"/reopen", "reopenTask", "", false, 200)
	f.fact(`SELECT FROM items WHERE id=$1 AND epoch=2 AND code='T-001' AND done_means='检查通过' AND last_activity_at IS NOT NULL`, task)
	var seq int64
	must(a.db.QueryRow(`SELECT min(seq) FROM task_events WHERE task_id=$1`, task).Scan(&seq))
	events := platformObject(t, callPlatform(t, a, "GET", fmt.Sprintf("/api/v1/tasks?task_id=%s&after=%d", task, seq), "listTasks", "", false, 200))["events"].([]any)
	if len(events) < 4 || events[0].(map[string]any)["seq"].(float64) <= float64(seq) {
		t.Fatal("cursor or events lost")
	}
}
