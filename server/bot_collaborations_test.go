package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func runCollaborationQueueForTest(parent context.Context, a *app) func() {
	ctx, cancel := context.WithCancel(parent)
	done := make(chan struct{})
	go func() {
		defer close(done)
		routed := make(chan struct{})
		go func() { defer close(routed); a.runDomainEvents(ctx) }()
		a.collaborationDispatcher().run(ctx)
		<-routed
	}()
	return func() { cancel(); <-done }
}

type collaborationFixture struct {
	t                    *testing.T
	ctx                  context.Context
	a                    *app
	p                    actor
	bots                 []string
	origin, turn, sender string
	traceStart           time.Time
}

// Only protocol constants, counters and predicate results belong in this trace.
func (f *collaborationFixture) trace(format string, args ...any) {
	if f.traceStart.IsZero() {
		return
	}
	f.t.Helper()
	f.t.Logf("handoff+%dms "+format, append([]any{time.Since(f.traceStart).Milliseconds()}, args...)...)
}

func newCollaborationFixture(t *testing.T) *collaborationFixture {
	t.Helper()
	db := connectorTestDB(t)
	must(migrate(db))
	f := &collaborationFixture{t: t, ctx: context.Background(), a: &app{db: db, root: t.TempDir(), calls: map[string]callContext{}, sourceSecret: strings.Repeat("z", 32)}, p: actor{UserID: id(), Subject: id(), Expires: time.Now().Add(time.Hour)}, turn: id()}

	exec(f.ctx, db, `INSERT INTO users(id,subject) VALUES($1,$2)`, f.p.UserID, f.p.Subject)
	exec(f.ctx, db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'desk',$2,'Desk','desktop'),($1,'worker',$2,'Worker','server')`, f.p.UserID, f.p.Subject)
	seedTestHost(f.ctx, db, f.p.UserID)
	for _, name := range []string{"A", "B", "C", "D", "E"} {
		b := id()
		f.bots = append(f.bots, b)
		exec(f.ctx, db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,$3,'seed','seed.webp')`, f.p.UserID, b, name)
	}
	f.a.connectTestHost(t, f.p)
	f.origin = f.a.createChatSession(f.ctx, db, f.p, f.bots[0], "Origin")
	exec(f.ctx, db, `UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1`, f.origin, f.turn)
	f.sender = f.cap(f.p, f.bots[0], f.origin, f.turn)
	return f
}

func (f *collaborationFixture) cap(p actor, bot, session, turn string) string {
	token := id() + id()
	f.a.callsMu.Lock()
	f.a.calls[token] = callContext{Actor: p, Bot: bot, Session: session, Turn: turn, Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Until: p.Expires}
	f.a.callsMu.Unlock()
	return token
}

// Exercise retained domain operations directly, not through retired model grants.
func (f *collaborationFixture) direct(token, name string, args any, status int, op ...string) map[string]any {
	f.t.Helper()
	f.a.callsMu.Lock()
	call := f.a.calls[token]
	f.a.callsMu.Unlock()
	var i input
	must(json.Unmarshal(mustJSON(args), &i))
	w := httptest.NewRecorder()
	recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx := f.ctx
		if len(op) > 0 {
			ctx = withToolIntent(ctx, call, name, op[0], i)
		}
		switch name {
		case "cancel_worker":
			jsonOut(w, 200, f.a.controlMemberWorker(ctx, call.Actor, i.str("worker_id"), &call, ""))
		default:
			f.a.collaborationTool(w, ctx, name, call, i)
		}
	})).ServeHTTP(w, httptest.NewRequest("POST", "/", nil))
	if w.Code != status {
		f.t.Fatalf("%s: expected %d got %d: %s", name, status, w.Code, w.Body)
	}
	var result map[string]any
	must(json.Unmarshal(w.Body.Bytes(), &result))
	return result
}

func (f *collaborationFixture) tool(token, name string, i map[string]any, status int, operation ...string) map[string]any {
	f.t.Helper()
	if i == nil {
		i = map[string]any{}
	}
	r := httptest.NewRequest("POST", "/internal/tools/"+name, bytes.NewReader(mustJSON(i)))
	if len(operation) > 0 {
		r.Header.Set("X-Skiff-Tool-Operation", operation[0])
	} else if name == "use_action" {
		r.Header.Set("X-Skiff-Tool-Operation", digest(id()))
	}
	r.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	f.a.toolTestHandler().ServeHTTP(w, r)
	f.trace("tool=%s want=%d got=%d", name, status, w.Code)
	if w.Code != status {
		f.t.Fatalf("%s: expected %d got %d", name, status, w.Code)
	}
	if status == 204 {
		return nil
	}
	var result map[string]any
	must(json.Unmarshal(w.Body.Bytes(), &result))
	return result
}

func (f *collaborationFixture) send(token, to string, extra map[string]any, status int) map[string]any {
	f.t.Helper()
	in := map[string]any{"to_bot_id": to, "kind": "delegate", "title": "交叉核对", "body": "请核对计划。"}
	for k, v := range extra {
		in[k] = v
	}
	return f.tool(token, "send_to_bot", in, status)
}

func (f *collaborationFixture) claim() (*collaborationJob, string) {
	f.t.Helper()
	f.trace("events=drain")
	n := drainDomainEvents(f.ctx, f.a)
	f.trace("events=drained count=%d claim=start", n)
	j := f.a.collaborationDispatcher().claim(f.ctx)
	f.trace("claim want=true got=%t", j != nil)
	if j == nil {
		f.t.Fatal("expected runnable collaboration turn")
	}
	return j, f.cap(f.p, j.Bot, j.Session, j.Turn)
}

func (f *collaborationFixture) fact(query string, args ...any) {
	f.t.Helper()
	ok := exists(f.ctx, f.a.db, query, args...)
	f.trace("visible want=true got=%t", ok)
	if !ok {
		f.t.Fatal("expected fact visible, got false")
	}
}

func fixtureDecision(ctx context.Context, t *sql.Tx, user, session, key string, card map[string]any, payload any) {
	task := id()
	changed(ctx, t, `INSERT INTO items(user_id,id,title,bot_id,session_id,status) SELECT user_id,$3,'fixture decision',bot_id,id,'doing' FROM bot_sessions WHERE user_id=$1 AND id=$2`, user, session, task)
	insertDecision(ctx, t, user, session, "", task, key, "请确认", card, payload, nil)
	refreshSessionNeedsYou(ctx, t, user, session)
}

func (f *collaborationFixture) attention(session string, waiting bool) {
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		userLock(f.ctx, t, f.p.UserID)
		if waiting {
			fixtureDecision(f.ctx, t, f.p.UserID, session, id(), map[string]any{"kind": "workspace-action", "decision_only": true}, nil)
			return
		}
		var key string
		must(t.QueryRowContext(f.ctx, "SELECT id FROM decisions WHERE session_id=$1 AND kind='workspace-action' AND status='pending'", session).Scan(&key))
		settleDecision(f.ctx, t, f.p.UserID, session, key, "confirmed", nil)
	})
}

func (f *collaborationFixture) worker(session, bot, node, status string) string {
	return f.workerOnTask(session, bot, node, status, "")
}

func (f *collaborationFixture) workerOnTask(session, bot, node, status, task string) string {
	w := id()
	exec(f.ctx, f.a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,session_id,status,task_id,collaboration_id,root_origin) VALUES($1,$2,$3,$4,'claude','fixture',$5,$6,nullif($7,''),(SELECT c.id FROM task_cards c JOIN bot_sessions s ON s.id=c.target_session_id AND s.active_turn_id=c.turn_id WHERE s.id=$5 AND c.status='running'),'owner_workbench')`, f.p.UserID, w, bot, node, session, status, task)
	return w
}

func TestCollaborationActivityFields(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	j, receiver := f.claim()
	f.direct(receiver, "update_collaboration_progress", map[string]any{"collaboration_id": j.ID, "progress_note": "reviewing"}, 200)
	result := f.tool(f.sender, "list_tasks", map[string]any{"pai_id": f.bots[0], "task_id": j.Task}, 200)
	row := result["tasks"].([]any)[0].(map[string]any)["activities"].([]any)[0].(map[string]any)
	if row["progress_note"] != "reviewing" || row["started_at"] == nil || row["elapsed_seconds"] == nil {
		t.Fatal("missing public progress")
	}
	f.tool(f.sender, "list_tasks", map[string]any{"pai_id": f.bots[0], "overview": true, "limit": 1}, 200)
	for _, bad := range []map[string]any{{"limit": 1}, {"overview": true, "task_id": j.Task}, {"pai_id": f.bots[0], "bot_id": f.bots[1]}} {
		f.tool(f.sender, "list_tasks", bad, 400)
	}
}

func TestDeleteOrphanChain(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	j, _ := f.claim()
	d := f.a.collaborationDispatcher()
	d.saveOutcome(j, chatModelReply{Text: "reviewed"}, nil)
	f.idle()
	r, _ := f.claim()
	d.saveOutcome(r, chatModelReply{Text: "received"}, nil)
	exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", j.Task)
	exec(f.ctx, f.a.db, "UPDATE bots SET setup_hash=$1 WHERE id=$2", temporarySetup+id(), f.bots[0])
	// Same account, disjoint roots. Unrelated old orphans must not be swept.
	add := func(from, to, state string, dep any) string {
		key := id()
		exec(f.ctx, f.a.db, `INSERT INTO task_cards(user_id,id,root_id,from_bot_id,to_bot_id,status,description,need_callback,depends_on_id)
		VALUES($1,$2,$2,$3,$4,$5,'',false,$6)`, f.p.UserID, key, from, to, state, dep)
		return key
	}
	other := add(id(), id(), "canceled", nil)
	protected := add(f.bots[0], f.bots[1], "canceled", nil)
	add(f.bots[2], f.bots[3], "canceled", protected)
	active := id()
	exec(f.ctx, f.a.db, `INSERT INTO task_cards(user_id,id,root_id,from_bot_id,to_bot_id,target_session_id,status,description,need_callback)
		VALUES($1,$2,$2,$3,$4,$5,'pending','',false)`, f.p.UserID, active, f.bots[1], f.bots[0], f.origin)
	for i, bot := range f.bots[:2] {
		tx(f.ctx, f.a.db, func(t *sql.Tx) { f.a.deleteBotRows(f.ctx, t, f.p.UserID, bot) })
		f.fact("SELECT FROM task_cards WHERE root_id=$1 HAVING count(*)=$2", j.ID, 2-2*i)
		s := newWorkspaceSelection()
		s.add("collaborations")
		snapshot := map[string]any{}
		tx(f.ctx, f.a.db, func(t *sql.Tx) { f.a.readWorkspaceDomains(f.ctx, t, f.p, s, snapshot) })
		var rows []struct{ ID string }
		must(json.Unmarshal(mustJSON(snapshot["collaborations"]), &rows))
		seen := map[string]bool{}
		for _, r := range rows {
			seen[r.ID] = true
		}
		if seen[other] || seen[j.ID] != (i == 0) || seen[protected] != (i == 0) {
			t.Fatal("wrong orphan projection")
		}
		f.fact("SELECT FROM task_cards WHERE id IN ($1,$2,$3) HAVING count(*)=3", other, protected, active)
	}
}

func TestBotCollaborationDispatchDependencyAndReceipts(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.collaborationDispatcher()
	x := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	key := x["id"].(string)
	target := x["target_session_id"].(string)
	if x["status"] != "queued" || x["origin_session_id"] != f.origin || x["depth"] != float64(1) || x["elapsed_seconds"].(float64) < 0 {
		t.Fatal(x)
	}
	f.fact(`SELECT 1 FROM bot_sessions s JOIN session_messages m ON m.id=$2 WHERE s.id=$1 AND s.is_main AND m.session_id=$5 AND EXISTS(SELECT FROM task_cards c WHERE c.origin_message_id=m.id AND c.id=$4 AND c.from_bot_id=$3 AND c.target_session_id=s.id)`, target, x["origin_message_id"], f.bots[0], key, f.origin)
	f.fact("SELECT FROM event_outbox WHERE type='message.created' AND resource_id=$1 HAVING count(*)=1", x["origin_message_id"])
	f.fact("SELECT FROM event_outbox WHERE type='task.updated' AND resource_id=$1 HAVING count(*)=1", x["task_id"])
	dependent := f.send(f.sender, f.bots[2], map[string]any{"depends_on_id": key}, 202)
	if dependent["in_flight"] != nil {
		t.Fatal("unrelated orders in response")
	}
	next := dependent["collaboration"].(map[string]any)
	res := f.tool(f.sender, "list_collaborations", map[string]any{"collaboration_id": next["id"], "direction": "sent", "active_only": true}, 200)
	if res["items"].([]any)[0].(map[string]any)["blocked_reason"] != "dependency" {
		t.Fatal(res)
	}
	j, b := f.claim()
	if j.Session != target || !strings.Contains(j.Prompt, "Collaboration") || !strings.Contains(j.Prompt, j.Task) || d.claim(f.ctx) != nil {
		t.Fatal("dependency started early or missing task")
	}
	f.direct(b, "update_collaboration_progress", map[string]any{"collaboration_id": key, "progress_note": strings.Repeat("字", 241)}, 400)
	f.direct(b, "update_collaboration_progress", map[string]any{"collaboration_id": key, "progress_note": "核对中"}, 200)
	f.fact(`SELECT 1 FROM task_cards WHERE origin_message_id=$1 AND progress_note='核对中'`, x["origin_message_id"])
	f.tool(b, "reply_collaboration", map[string]any{"collaboration_id": key, "status": "completed", "summary": "好了 token=do-not-forward"}, 200)
	if !d.saveOutcome(j, chatModelReply{Text: "重复回执？"}, nil) {
		t.Fatal("explicit finish failed")
	}
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='done' AND result_summary NOT LIKE '%do-not-forward%'`, key)
	k, _ := f.claim()
	if k.Collaboration != next["id"] {
		t.Fatal("dependent did not unlock")
	}
	if !d.saveOutcome(k, chatModelReply{Text: "回执来自最终回复 Bearer abc-secret"}, nil) {
		t.Fatal("fallback failed")
	}
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='done' AND result_summary LIKE '回执来自最终回复%' AND result_summary NOT LIKE '%abc-secret%'`, next["id"])
	if d.claim(f.ctx) != nil {
		t.Fatal("woke busy foreground session")
	}
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET active_turn_id=NULL,status='running' WHERE id=$1`, f.origin)
	otherWorker := f.worker(f.origin, f.bots[0], "desk", "running")
	r, _ := f.claim()
	if r.Session != f.origin || r.Kind != "receipt" || r.Collaboration != key || d.claim(f.ctx) != nil {
		t.Fatal("receipt serialization failed")
	}
	// Simulate a crash after the lease but before receiving a final reply.
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1`, f.origin)
	f.a.recoverCollaborationTurns(f.ctx)
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='failed'", r.ID)
	if d.saveOutcome(r, chatModelReply{Text: "old process"}, nil) {
		t.Fatal("stale process committed after restart")
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE content='old process')")
	second, _ := f.claim()
	if second.Session != f.origin || second.Collaboration != next["id"] || second.Kind != "receipt" {
		t.Fatal("second receipt out of order")
	}
	d.saveOutcome(second, chatModelReply{Text: "收齐"}, nil)
	f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Second))
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL AND status='running' AND unread_count>0`, f.origin)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, otherWorker)
	f.fact(`SELECT 1 FROM event_outbox WHERE transaction_id IS NOT NULL AND resource_type='collaboration' AND resource_id=$1`, key)
	f.fact(`SELECT 1 FROM event_outbox WHERE transaction_id IS NOT NULL AND resource_type='message' AND resource_id=$1`, x["origin_message_id"])
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1`, f.origin, f.turn)
	follow := f.send(f.sender, f.bots[1], map[string]any{"collaboration_id": key, "body": "补充核对另一处"}, 202)["collaboration"].(map[string]any)
	if follow["target_session_id"] != target || follow["origin_message_id"] == x["origin_message_id"] || follow["id"] == key {
		t.Fatal("follow-up forked session or card")
	}
	j, _ = f.claim()
	if j.Body != "补充核对另一处" {
		t.Fatal("follow-up payload lost")
	}
	d.saveOutcome(j, chatModelReply{}, context.DeadlineExceeded)
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='failed' AND completed_at IS NOT NULL`, follow["id"])
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='done'", key)
}

func TestBotCollaborationDepthCycleAndOwnerScope(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[0], nil, 409)
	x := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	j, b := f.claim()
	if !strings.Contains(j.Prompt, `"source_task_id":"`+j.Task+`"`) || strings.Contains(j.Prompt, `"task_id":"`+j.Task+`"`) || !strings.Contains(j.Prompt, `"read_only":true`) {
		t.Error("source task looks writable by recipient")
	}
	f.send(b, f.bots[2], map[string]any{"task_id": j.Task}, 403)
	f.send(b, f.bots[0], nil, 409)
	f.send(b, f.bots[2], map[string]any{"depends_on_id": x["id"]}, 409)
	child := f.send(b, f.bots[2], nil, 202)["collaboration"].(map[string]any)
	if child["task_id"] == j.Task || child["parent_id"] != x["id"] || child["root_id"] != x["id"] {
		t.Fatal("handoff must retain the original parent on a separate task")
	}
	_, c := f.claim()
	f.send(c, f.bots[1], nil, 409)
	f.send(c, f.bots[3], nil, 202)
	_, d := f.claim()
	f.send(d, f.bots[4], nil, 409)
	foreign := actor{UserID: id(), Subject: id(), Expires: f.p.Expires}
	exec(f.ctx, f.a.db, "INSERT INTO users(id,subject) VALUES($1,$2)", foreign.UserID, foreign.Subject)
	other := id()
	seedTestHost(f.ctx, f.a.db, foreign.UserID)
	exec(f.ctx, f.a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'foreign','file','seed.png')`, foreign.UserID, other)
	f.send(f.sender, other, nil, 403)
	foreignSession := f.a.createChatSession(f.ctx, f.a.db, foreign, other, "foreign")
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1`, foreignSession, f.turn)
	ft := f.cap(foreign, other, foreignSession, f.turn)
	f.tool(ft, "list_collaborations", map[string]any{"collaboration_id": x["id"]}, 403)
	f.tool(ft, "cancel_collaboration", map[string]any{"collaboration_id": x["id"]}, 403)
	f.tool(f.sender, "reply_collaboration", map[string]any{"collaboration_id": x["id"], "status": "completed", "summary": "wrong sender"}, 403)
	for _, c := range []callContext{
		{Actor: f.p, Bot: f.bots[0], Permission: "read_only", Until: f.p.Expires},
		{Actor: f.p, Bot: f.bots[0], Permission: "plain_chat", External: true, Session: f.origin, Turn: f.turn, Until: f.p.Expires},
		{Actor: f.p, Bot: f.bots[0], Permission: "plain_chat", External: true, RootOrigin: originWebhook, Session: f.origin, Turn: f.turn, Until: f.p.Expires},
	} {
		token := id() + id()
		f.a.calls[token] = c
		f.send(token, f.bots[4], nil, 403)
		f.tool(token, "list_workers", nil, 403)
	}
}

func TestCollaborationAttentionEnds(t *testing.T) {
	for _, mode := range []string{"cancel-root", "cancel-leaf", "sibling", "completed", "failed", "reopen"} {
		t.Run(mode, func(t *testing.T) {
			f := topicFixture(t, "协作")
			origin := f.startTopic("核对")
			f.send(f.sender, f.bots[1], nil, 202)
			parent, b := f.claim()
			f.send(b, f.bots[2], nil, 202)
			leaf, c := f.claim()
			f.a.collaborationDispatcher().saveOutcome(parent, chatModelReply{Text: "等待核对"}, nil)
			task := f.doing(c)
			tx(f.ctx, f.a.db, func(txn *sql.Tx) {
				insertDecision(f.ctx, txn, f.p.UserID, leaf.Session, leaf.Turn, task, id(), "确认", map[string]any{"kind": "workspace-action"}, nil, nil)
			})
			f.fact("SELECT FROM bot_sessions WHERE needs_you AND skiff_session_pending(id) HAVING count(*)=3")
			switch mode {
			case "cancel-root", "cancel-leaf":
				key := parent.ID
				if mode == "cancel-leaf" {
					key = leaf.ID
				}
				f.a.cancelCollaboration(f.ctx, f.p, nil, key)
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE status='pending')")
				f.tool(f.sender, "update_task", map[string]any{"task_id": parent.Task, "status": "done"}, 200)
				exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", origin)
				tx(f.ctx, f.a.db, func(txn *sql.Tx) {
					if !sessionCanClose(f.ctx, txn, f.p.UserID, origin) {
						t.Error("origin cannot be archived")
					}
				})
			case "sibling":
				f.attention(origin, true)
				f.a.cancelCollaboration(f.ctx, f.p, nil, parent.ID)
				f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", origin)
				f.attention(origin, false)
			case "reopen":
				tx(f.ctx, f.a.db, func(txn *sql.Tx) {
					for _, status := range []string{"done", "reopen"} {
						f.a.changeTask(f.ctx, txn, f.p, parent.Task, "", status, nil)
					}
				})
				f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", leaf.Session)
			default:
				f.direct(c, "reply_collaboration", map[string]any{"collaboration_id": leaf.ID, "status": mode, "summary": "checked"}, 200)
				f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", leaf.Session)
			}
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM bot_sessions WHERE needs_you<>skiff_session_pending(id))")
		})
	}
}

func TestTaskDecisionExpiry(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, db, user := f.ctx, f.a.db, f.p.UserID
	task := f.doing(f.sender)
	w := f.workerOnTask(f.origin, f.bots[0], "desk", "running", task)
	q := id()
	tx(ctx, db, func(txn *sql.Tx) {
		exec(ctx, txn, "UPDATE workers SET status='waiting_user',pending_question_id=$2 WHERE id=$1", w, q)
		insertDecision(ctx, txn, user, f.origin, "", task, id(), "确认", map[string]any{"kind": "worker-decision", "expires_at": time.Now().Add(500 * time.Millisecond), "worker_decision": map[string]string{"worker_id": w, "question_id": q}}, nil, nil)
		syncWorker(ctx, txn, user, w)
	})
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", f.origin)
	queueEventually(t, func() bool {
		return exists(ctx, db, "SELECT FROM decisions WHERE target_id=$1 AND expires_at<=now()", w)
	})
	f.tool(f.sender, "update_task", map[string]any{"task_id": task, "status": "done"}, 200)
	for range 2 {
		f.fact(`SELECT FROM decisions d JOIN workers w ON w.id=d.target_id JOIN bot_sessions s ON s.id=d.session_id
 WHERE w.id=$1 AND d.status='expired' AND w.status='failed' AND w.failure->>'code'='approval_expired'
 AND w.pending_question_id IS NULL AND NOT s.needs_you AND NOT skiff_session_pending(s.id)
 AND (SELECT count(*) FROM worker_commands WHERE worker_id=w.id AND command_type='worker_cancel')=1`, w)
		f.a.expireWorkerPermissions(ctx)
	}
}

func TestTaskDecisionCleanup(t *testing.T) {
	f := newCollaborationFixture(t)
	task := f.doing(f.sender)
	w := f.workerOnTask(f.origin, f.bots[0], "desk", "running", task)
	q := id()
	tx(f.ctx, f.a.db, func(txn *sql.Tx) {
		exec(f.ctx, txn, "UPDATE workers SET status='waiting_user',pending_question_id=$2 WHERE id=$1", w, q)
		for _, worker := range []string{w, id()} {
			insertDecision(f.ctx, txn, f.p.UserID, f.origin, "", task, id(), "确认", map[string]any{"kind": "worker-decision", "worker_decision": map[string]string{"worker_id": worker, "question_id": q}}, nil, nil)
		}
		syncWorker(f.ctx, txn, f.p.UserID, w)
		f.a.changeTask(f.ctx, txn, f.p, task, "", "done", nil)
	})
	f.fact("SELECT FROM decisions WHERE status='pending' HAVING count(*)=1 AND bool_and(target_id=$1)", w)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", f.origin)
	tx(f.ctx, f.a.db, func(txn *sql.Tx) {
		// A legacy terminal task may still carry an old non-worker proposal.
		insertDecision(f.ctx, txn, f.p.UserID, f.origin, "", task, id(), "旧卡", map[string]any{"kind": "workspace-action"}, nil, nil)
		f.a.changeTask(f.ctx, txn, f.p, task, "", "reopen", nil)
	})
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE status='pending') AND NOT EXISTS(SELECT FROM bot_sessions WHERE needs_you)")
}

func TestBotCollaborationOptionBAndCascadeCancel(t *testing.T) {
	f := newCollaborationFixture(t)
	x := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	key := x["id"]
	j, b := f.claim()
	y := f.send(b, f.bots[2], nil, 202)["collaboration"].(map[string]any)
	k, _ := f.claim()
	local := f.worker(j.Session, j.Bot, "desk", "running")
	cloud := f.worker(k.Session, k.Bot, "worker", "queued")
	f.direct(b, "list_workers", map[string]any{"worker_id": cloud}, 403)
	list := f.direct(b, "list_workers", map[string]any{"worker_id": local, "session_id": j.Session, "active_only": true}, 200)
	row := list["items"].([]any)[0].(map[string]any)
	if row["worker_id"] != local || row["node_name"] != "Desk" || row["elapsed_seconds"] == nil {
		t.Fatal(row)
	}
	decision := id()
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		exec(f.ctx, t, `UPDATE workers SET status='waiting_user',pending_question_id=$2 WHERE id=$1`, local, decision)
		fixtureDecision(f.ctx, t, f.p.UserID, j.Session, decision, map[string]any{"kind": "worker-decision", "worker_decision": map[string]string{"worker_id": local, "question_id": decision}}, nil)
		syncWorker(f.ctx, t, f.p.UserID, local)
	})
	f.fact(`SELECT 1 FROM bot_sessions o JOIN session_messages m ON m.session_id=o.id WHERE o.id=$1 AND o.needs_you AND m.id=$2 AND EXISTS(SELECT FROM task_cards c WHERE c.origin_message_id=m.id AND c.status='running' AND c.target_session_id=$3)`, f.origin, x["origin_message_id"], j.Session)
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "等待处理中"}, nil) {
		t.Fatal("could not close model round")
	}
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='running'`, key)
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		settleDecision(f.ctx, t, f.p.UserID, j.Session, decision, "confirmed", `{"option_label":"continue","custom_input":""}`)
		exec(f.ctx, t, `UPDATE workers SET status='running',pending_question_id=NULL WHERE id=$1`, local)
		syncWorker(f.ctx, t, f.p.UserID, local)
	})
	f.fact(`SELECT 1 FROM bot_sessions o JOIN task_cards c ON c.origin_session_id=o.id WHERE o.id=$1 AND NOT o.needs_you AND c.status='running'`, f.origin)
	rt := setupQueueRuntime(t, f.a)
	rt.hold(k.Prompt)
	f.a.collaborationDispatcher().runJob(f.ctx, k)
	started := rt.next(strings.Split(k.Prompt, "\n")[0])
	f.direct(f.sender, "cancel_collaboration", map[string]any{"collaboration_id": key}, 200)
	f.direct(f.sender, "cancel_collaboration", map[string]any{"collaboration_id": key}, 200)
	for _, w := range []string{local, cloud} {
		f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='canceled'`, w)
	}
	for _, c := range []any{key, y["id"]} {
		f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='canceled'`, c)
	}
	f.fact(`SELECT 1 FROM worker_commands WHERE worker_id=$1 AND command_type='worker_cancel'`, local)
	rt.aborted(started)
	if !exists(f.ctx, f.a.db, "SELECT 1 FROM worker_commands WHERE worker_id=$1 AND command_type='worker_cancel'", cloud) {
		t.Error("missing cloud worker abort")
	}
	if f.a.collaborationDispatcher().claim(f.ctx) != nil {
		t.Fatal("canceled target woke again")
	}
}

func TestBotCollaborationForegroundAndReceiptWhileWaiting(t *testing.T) {
	f := newCollaborationFixture(t)
	x := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	j, _ := f.claim()
	local := f.worker(f.origin, f.bots[0], "desk", "running")
	waiting := f.worker(f.origin, f.bots[0], "worker", "queued")
	qid, card := id(), id()
	exec(f.ctx, f.a.db, `UPDATE workers SET status='waiting_user',pending_question_id=$2 WHERE id=$1`, waiting, qid)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='running',needs_you=true WHERE id=$1", f.origin)
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		fixtureDecision(f.ctx, t, f.p.UserID, f.origin, card, map[string]any{"kind": "item-decision"}, nil)
		fixtureDecision(f.ctx, t, f.p.UserID, f.origin, id(), map[string]any{"kind": "worker-decision", "worker_decision": map[string]string{"question_id": qid, "worker_id": waiting}}, nil)
	})
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	rt := setupQueueRuntime(t, f.a)
	rt.hold("first")
	first := api.send("first", "queue", nil, 202)
	rt.next("first")
	second := api.queued("second", nil)
	d := f.a.collaborationDispatcher()
	d.saveOutcome(j, chatModelReply{Text: "Bot2 最终回执"}, nil)
	if d.claim(f.ctx) != nil {
		t.Fatal("receipt raced the foreground model")
	}
	rt.release("first")
	api.waitReply(first["message_id"].(string), "reply first")
	if d.claim(f.ctx) != nil {
		t.Fatal("receipt overtook foreground queue")
	}
	queued := f.a.foregroundDispatcher().claim(f.ctx)
	if queued == nil {
		t.Fatal("queued foreground not claimed")
	}
	f.a.runBackgroundForeground(f.ctx, queued)
	rt.next("second")
	api.waitReply(second, "reply second")
	receipt, _ := f.claim()
	if receipt.Kind != "receipt" || receipt.Collaboration != x["id"] {
		t.Fatal("pending cards blocked receipt")
	}
	_, _, finish := f.a.startTestCard(t, receipt)
	finish("已收到回执")
	f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Second))
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL AND status='running' AND needs_you", f.origin)
	f.fact(`SELECT 1 FROM decisions WHERE session_id=$1 AND id=$2 AND status='pending'`, f.origin, card)
	f.fact(`SELECT 1 FROM decisions WHERE session_id=$1 AND payload_json->'card'->'worker_decision'->>'question_id'=$2 AND status='pending'`, f.origin, qid)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, local)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='waiting_user'`, waiting)
	f.fact(`SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant' AND content='已收到回执'`, f.origin)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE id=$1 AND role='user')`, receipt.ID)
}

func TestBotCollaborationRESTContract(t *testing.T) {
	f := newCollaborationFixture(t)
	key := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)["id"].(string)
	for _, test := range []struct{ method, path, op string }{{"GET", "/api/v1/collaborations", "listCollaborations"}, {"POST", "/api/v1/collaborations/{id}/cancel", "cancelCollaboration"}} {
		found := false
		for _, r := range f.a.routes() {
			if r.Path != test.path || r.Method != test.method {
				continue
			}
			found = true
			if r.Op != test.op {
				t.Fatal(r.Op)
			}
			req := httptest.NewRequest(r.Method, strings.ReplaceAll(r.Path, "{id}", key), nil).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
			req.SetPathValue("id", key)
			w := httptest.NewRecorder()
			recoverHTTP(r.Handler).ServeHTTP(w, req)
			if w.Code != 200 || !strings.Contains(w.Body.String(), key) {
				t.Fatal(w.Code, w.Body)
			}
		}
		if !found {
			t.Fatal("missing route", test.op)
		}
	}
}

// Both recipients run through the real dispatcher and Host grants.
// Hold B's model response while C completes, then release the busy origin.
func TestBotCollaborationBackgroundPoolAndScopedWake(t *testing.T) {
	f := newCollaborationFixture(t)
	b := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	c := f.send(f.sender, f.bots[2], nil, 202)["collaboration"].(map[string]any)
	first, _ := f.claim()
	_, bt, finishB := f.a.startTestCard(t, first)
	second, _ := f.claim()
	_, ct, finishC := f.a.startTestCard(t, second)
	if first.Bot != f.bots[1] || second.Bot != f.bots[2] {
		t.Fatal("background turns misrouted")
	}
	f.tool(ct, "collaboration_turn_valid", nil, 204)
	f.tool(ct, "update_collaboration_progress", map[string]any{"collaboration_id": c["id"], "progress_note": "正在整理"}, 403)
	f.tool(ct, "list_collaborations", map[string]any{"direction": "received"}, 200)
	finishC("C 的最终回复")
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='done' AND result_summary='C 的最终回复'`, c["id"])
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='running'`, b["id"])
	f.tool(bt, "collaboration_turn_valid", nil, 204)
	f.tool(bt, "reply_collaboration", map[string]any{"collaboration_id": b["id"], "status": "completed", "summary": "B 的精炼结论"}, 200)
	finishB("B 轮次结束")
	drainDomainEvents(f.ctx, f.a)
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND result_summary='B 的精炼结论' AND status='done'`, b["id"])
	f.fact(`SELECT 1 WHERE (SELECT count(*) FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND target_session_id=$1 AND kind='receipt' AND turn_id IS NULL)=2`, f.origin)
	f.a.finishPlainChat(f.p, f.origin, f.turn, "原轮次完成", "", true)
	for range 2 {
		receipt, _ := f.claim()
		if receipt.Session != f.origin || receipt.Kind != "receipt" {
			t.Fatal("incorrect receipt session")
		}
		_, token, finish := f.a.startTestCard(t, receipt)
		f.tool(token, "list_collaborations", map[string]any{"direction": "sent"}, 200)
		finish("已读回执，继续处理")
	}
	f.fact("SELECT FROM pending_outputs WHERE session_id=$1 HAVING count(*)=2", f.origin)
	f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Second))
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND content=$2 HAVING count(*)=1", f.origin, "已读回执，继续处理\n\n已读回执，继续处理")
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL AND unread_count>0`, f.origin)
}

func TestBotCollaborationFollowUpFencesEarlierReplies(t *testing.T) {
	f := newCollaborationFixture(t)
	key := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)["id"]
	d := f.a.collaborationDispatcher()
	j, b := f.claim()
	follow := f.send(f.sender, f.bots[1], map[string]any{"collaboration_id": key, "body": "补充 A"}, 202)["collaboration"].(map[string]any)
	f.tool(b, "reply_collaboration", map[string]any{"collaboration_id": follow["id"], "status": "completed", "summary": "wrong turn"}, 403)
	d.saveOutcome(j, chatModelReply{Text: "first"}, nil)
	second, b := f.claim()
	if second.Body != "补充 A" || second.Session != j.Session || second.ID == j.ID {
		t.Fatal(second)
	}
	worker := f.worker(j.Session, j.Bot, "desk", "running")
	f.tool(b, "reply_collaboration", map[string]any{"collaboration_id": second.ID, "status": "completed", "summary": "too early"}, 409)
	d.saveOutcome(second, chatModelReply{}, context.DeadlineExceeded)
	d.saveOutcome(j, chatModelReply{Text: "late"}, nil)
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='done' AND result_summary='first'", key)
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='canceled' AND parent_id=$2", worker, second.ID)
	f.fact("SELECT FROM workers WHERE id=$1 AND status='canceled'", worker)
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='failed' AND result_summary<>''", second.ID)
}

func TestBotCollaborationSummaryRedaction(t *testing.T) {
	a := &app{sourceSecret: "fixture-runtime-private"}
	s := a.collaborationSummary(`完成 {"access_token":"fixture-access","api_key":"fixture-key"} client_secret=fixture-client https://example.test/?refresh_token=fixture-refresh Bearer fixture-bearer
-----BEGIN PRIVATE KEY-----
fixture-pem
-----END PRIVATE KEY-----
fixture-runtime-private`, 1200)
	if strings.Contains(s, "fixture-") || strings.Contains(s, "\n") || !strings.Contains(s, "完成") {
		t.Fatal(s)
	}
	if got := a.collaborationSummary(strings.Repeat("语", 1250), 1200); len([]rune(got)) != 1200 {
		t.Fatal("wrong unicode bound")
	}
}

func TestBotCollaborationWaitingFollowUpDoesNotBlockReceipts(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.collaborationDispatcher()
	key := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)["id"]
	parent, receiver := f.claim()
	childKey := f.send(receiver, f.bots[2], nil, 202)["collaboration"].(map[string]any)["id"]
	child, _ := f.claim()
	worker := f.worker(parent.Session, parent.Bot, "desk", "running")
	pending := id()
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		fixtureDecision(f.ctx, t, f.p.UserID, parent.Session, pending, map[string]any{"kind": "execution-route"}, map[string]string{"task": "等待确认"})
		refreshSessionNeedsYou(f.ctx, t, f.p.UserID, parent.Session)
	})
	d.saveOutcome(parent, chatModelReply{Text: "等待确认后继续"}, nil)
	f.send(f.sender, parent.Bot, map[string]any{"collaboration_id": key, "body": "请补充核对"}, 202)
	followUp, _ := f.claim()
	if followUp.Session != parent.Session || followUp.ID == parent.ID {
		t.Fatal("new request must be independent")
	}
	d.saveOutcome(followUp, chatModelReply{Text: "补充"}, nil)
	exec(f.ctx, f.a.db, `UPDATE workers SET status='succeeded',log_summary='节点核对结果' WHERE id=$1`, worker)
	d.saveOutcome(child, chatModelReply{Text: "子协作结论"}, nil)

	first, _ := f.claim()
	if first.Session != parent.Session || first.Kind != "receipt" {
		t.Fatalf("oldest ready worker receipt was blocked by follow-up: %+v", first)
	}
	// A failed host turn must neither replay nor block unrelated receipts.
	d.saveOutcome(first, chatModelReply{}, context.DeadlineExceeded)
	second, receiver := f.claim()
	if second.Session != parent.Session || second.Kind != "receipt" || second.Collaboration != childKey {
		t.Fatalf("child receipt was blocked by a failed receipt: %+v", second)
	}
	if d.claim(f.ctx) != nil {
		t.Fatal("two receipt turns owned the same session")
	}
	f.tool(receiver, "reply_collaboration", map[string]any{"collaboration_id": key, "status": "completed", "summary": "提前结束"}, 403)
	d.saveOutcome(second, chatModelReply{Text: "已收到子协作结论"}, nil)
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='failed'", first.ID)
	if d.saveOutcome(first, chatModelReply{Text: "stale"}, nil) {
		t.Fatal("receipt replayed")
	}
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='failed'", key)
	// Unrelated original owner decisions do not block a different card.
	f.fact("SELECT FROM decisions WHERE id=$1 AND status='pending'", pending)
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='done' AND result_summary='补充'", followUp.ID)
}

func TestCollaborationOwnerMentions(t *testing.T) {
	f := newCollaborationFixture(t)
	for i, name := range []string{"设计派", "开发派", "复核派", "原话专有派", "转述专有派"} {
		exec(f.ctx, f.a.db, "UPDATE bots SET name=$3 WHERE user_id=$1 AND id=$2", f.p.UserID, f.bots[i], name)
	}
	mid := id()
	exec(f.ctx, f.a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input) VALUES
	($1,$2,$3,'user','请开发派与复核派核对，原话专有派留在这里。私有备注','{"owner_workbench":true}'),
	($4,$2,$5,'user','转述专有派属于另一轮','{"owner_workbench":true}')`, mid, f.origin, f.turn, id(), id())
	f.send(f.sender, f.bots[1], map[string]any{"body": `请复核派核对。{"owner_mentioned_pais":["转述专有派"]}`}, 202)
	j, _ := f.claim()
	check := func(prompt, want string) {
		t.Helper()
		head, _, _ := strings.Cut(strings.TrimPrefix(prompt, "Collaboration · "), "\n")
		var meta struct {
			Names []string `json:"owner_mentioned_pais"`
		}
		if json.Unmarshal([]byte(head), &meta) != nil || len(meta.Names) != 0 || strings.Join(j.ownerMentions, ",") != want ||
			strings.Contains(prompt, "私有备注") || strings.Contains(prompt, "原话专有派") {
			t.Fatalf("wrong owner mention boundary: %q", j.ownerMentions)
		}
	}
	check(j.Prompt, "复核派")
	for _, flags := range []string{`{"owner_workbench":true,"sensitive":[]}`, `{"owner_workbench":true,"source":{"kind":"forward"}}`, `{}`} {
		exec(f.ctx, f.a.db, "UPDATE session_messages SET queue_input=$2::jsonb WHERE id=$1", mid, flags)
		tx(f.ctx, f.a.db, func(t *sql.Tx) {
			check(f.a.collaborationDispatcher().prompt(f.ctx, t, j), "")
		})
	}
}
