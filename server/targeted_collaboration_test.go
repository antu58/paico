package main

import (
	"database/sql"
	"strings"
	"testing"
)

func TestTargetedCollaborationRouteAndReceipt(t *testing.T) {
	f := newCollaborationFixture(t)
	targetBot := f.bots[1]
	session := f.a.createChatSession(f.ctx, f.a.db, f.p, targetBot, "项目现场")
	original := f.worker(session, targetBot, "desk", "running")
	exec(f.ctx, f.a.db, `UPDATE workers SET project_id=$2,task_title='核对定价' WHERE id=$1`, original, f.project)
	busy := id()
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1`, session, busy)

	f.send(f.sender, targetBot, map[string]any{"target_session_id": 17}, 400)
	f.send(f.sender, f.bots[2], map[string]any{"target_worker_id": original}, 403)
	f.send(f.sender, targetBot, map[string]any{"target_worker_id": original, "target_session_id": f.origin}, 403)
	f.send(f.sender, targetBot, map[string]any{"target_worker_id": original, "project_code": "P-999999"}, 403)

	active := f.tool(f.sender, "list_project_active_tasks", map[string]any{"project_code": f.code, "bot_id": targetBot}, 200)["active_tasks"].([]any)
	card := active[0].(map[string]any)
	x := f.send(f.sender, targetBot, map[string]any{"target_worker_id": card["worker_id"]}, 202)["collaboration"].(map[string]any)
	key := x["id"].(string)
	if x["target_session_id"] != session || x["project_id"] != f.project {
		t.Fatal(x)
	}
	f.fact(`SELECT 1 WHERE (SELECT count(*) FROM bot_sessions WHERE user_id=$1)=2`, f.p.UserID)
	var message string
	must(f.a.db.QueryRow(`SELECT id FROM session_messages WHERE session_id=$1 AND status='queued' AND queue_input->'source' @> jsonb_build_object('kind','collaboration','bot_id',$2::text,'bot_name','A','session_id',$3::text,'collaboration_id',$4::text,'worker_id',$5::text)`, session, f.bots[0], f.origin, key, original).Scan(&message))
	api := foregroundTestAPI{t: t, a: f.a, p: f.p, bot: targetBot, session: session}
	api.call(f.a.cancelQueuedMessage, "DELETE", session, "", message, 409)
	api.call(f.a.interruptWithQueuedMessage, "POST", session, "", message, 409)
	later := api.send("再补充一条", "queue", nil, 202)["message_id"].(string)
	if f.a.collaborationDispatcher().claim(f.ctx) != nil || f.a.foregroundDispatcher().claim(f.ctx) != nil {
		t.Fatal("injected into a busy turn")
	}
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1`, session)
	if f.a.foregroundDispatcher().claim(f.ctx) != nil {
		t.Fatal("later input overtook targeted request")
	}
	j, receiver := f.claim()
	if j.Session != session || j.Collaboration != key || j.ID != message || !strings.Contains(j.Prompt, "Project collaboration") || !strings.Contains(j.Prompt, "核对定价") {
		t.Fatal(j.Prompt)
	}
	f.tool(receiver, "list_workers", map[string]any{"session_id": session, "worker_id": original}, 200)
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "已结合设备上的任务核对。"}, nil) {
		t.Fatal("outcome not persisted")
	}
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='completed'`, key)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, original)
	f.fact(`SELECT 1 FROM session_messages WHERE session_id=$1 AND reply_to_message_id=$2 AND role='assistant'`, session, message)
	f.fact(`SELECT 1 FROM bot_collaboration_turns WHERE collaboration_id=$1 AND session_id=$2 AND kind='receipt'`, key, f.origin)
	fg := f.a.foregroundDispatcher().claim(f.ctx)
	if fg == nil || fg.messageID != later {
		t.Fatal("foreground queue lost the next turn")
	}
	independent := f.send(f.sender, targetBot, nil, 202)["collaboration"].(map[string]any)
	if independent["target_session_id"] == session {
		t.Fatal("unrelated request reused active task session")
	}
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2 AND collaboration_id IS NULL`, session, fg.turn)
}

func TestTargetedCollaborationCancelPreservesSessionAndOtherOrders(t *testing.T) {
	f := newCollaborationFixture(t)
	session := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "现场")
	original := f.worker(session, f.bots[1], "desk", "running")
	exec(f.ctx, f.a.db, `UPDATE workers SET project_id=$2 WHERE id=$1`, original, f.project)
	send := func() string {
		return f.send(f.sender, f.bots[1], map[string]any{"target_session_id": session}, 202)["collaboration"].(map[string]any)["id"].(string)
	}
	first, second, third := send(), send(), send()
	j, receiver := f.claim()
	if j.Collaboration != first {
		t.Fatal("unexpected order")
	}
	child := f.send(receiver, f.bots[2], nil, 202)["collaboration"].(map[string]any)["id"].(string)
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND parent_id=$2`, child, first)
	derived := f.worker(session, j.Bot, "desk", "running")
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		assignWorkerCollaboration(f.ctx, t, f.p.UserID, derived, []dispatchOrigin{{Session: session, Turn: j.Turn}})
	})
	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		exec(f.ctx, t, `UPDATE workers SET status='waiting_user',pending_question='{}',pending_question_id=$2 WHERE id=$1`, derived, id())
		syncWorker(f.ctx, t, f.p.UserID, derived)
	})
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='waiting_user'`, first)
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='queued'`, second)
	f.tool(f.sender, "cancel_collaboration", map[string]any{"collaboration_id": third}, 200)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2`, session, j.Turn)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='waiting_user'`, derived)
	f.tool(f.sender, "cancel_collaboration", map[string]any{"collaboration_id": first}, 200)
	for _, key := range []string{first, third, child} {
		f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='canceled'`, key)
	}
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='canceled'`, derived)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, original)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL AND collaboration_id IS NULL AND title='现场'`, session)
	f.fact(`SELECT 1 FROM bot_collaboration_turns WHERE collaboration_id=$1 AND turn_id IS NULL`, second)
	next, _ := f.claim()
	if next.Collaboration != second || next.Session != session {
		t.Fatal("sibling order canceled or misrouted")
	}
	exec(f.ctx, f.a.db, `UPDATE workers SET status='succeeded' WHERE id=$1`, original)
	drainDomainEvents(f.ctx, f.a)
	f.fact(`SELECT 1 FROM bot_collaboration_turns WHERE kind='worker_receipt' AND worker_id=$1 AND session_id=$2`, original, session)
	f.a.collaborationDispatcher().saveOutcome(next, chatModelReply{Text: "处理第二封协作"}, nil)
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='completed'`, second)
}

func TestTargetedCollaborationRecoveryAndStopKeepSource(t *testing.T) {
	f := newCollaborationFixture(t)
	session := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "现场")
	original := f.worker(session, f.bots[1], "desk", "running")
	exec(f.ctx, f.a.db, `UPDATE workers SET project_id=$2 WHERE id=$1`, original, f.project)
	key := f.send(f.sender, f.bots[1], map[string]any{"target_worker_id": original}, 202)["collaboration"].(map[string]any)["id"].(string)
	j, _ := f.claim()
	f.a.recoverChatTurns(f.ctx)
	f.a.recoverCollaborationTurns(f.ctx)
	f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND status='queued' AND turn_id IS NULL AND queue_input->'source'->>'collaboration_id'=$2`, j.ID, key)
	recovered, _ := f.claim()
	if recovered.ID != j.ID || recovered.Turn == j.Turn {
		t.Fatal("recovery lost message or reused lease")
	}
	api := foregroundTestAPI{t: t, a: f.a, p: f.p, bot: f.bots[1], session: session}
	api.call(f.a.stopChatSession, "POST", session, `{"cancel_queued":true}`, "", 200)
	f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND status='sent'`, j.ID)
	f.fact(`SELECT 1 FROM session_messages m JOIN bot_collaboration_turns q ON (q.session_id,q.id)=(m.session_id,m.id)
		WHERE m.session_id=$1 AND m.id<>$2 AND m.status='queued' AND m.queue_input->'source'->>'collaboration_id'=$3 AND m.queue_input->'source'->>'worker_id'=$4 AND q.turn_id IS NULL`, session, j.ID, key, original)
	api.call(f.a.cancelCollaborationHTTP, "POST", key, "", "", 200)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, original)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE session_id=$1 AND status='queued')`, session)
}

func TestTargetedTaskFollowupKeepsExactTask(t *testing.T) {
	f := newCollaborationFixture(t)
	bot := f.bots[1]
	session := f.a.createChatSession(f.ctx, f.a.db, f.p, bot, "parallel tasks")
	a, b := id(), id()
	exec(f.ctx, f.a.db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3),($1,$2,$4)", f.p.UserID, f.project, f.bots[0], bot)
	for _, key := range []string{a, b} {
		exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,project_id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,$5,'parallel','doing')`, f.p.UserID, key, f.project, bot, session)
	}
	row := f.send(f.sender, bot, map[string]any{"target_task_id": a}, 202)["collaboration"].(map[string]any)
	key := row["id"].(string)
	f.send(f.sender, bot, map[string]any{"collaboration_id": key, "target_task_id": b}, 409)
	f.send(f.sender, bot, map[string]any{"collaboration_id": key}, 202)
	exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", a)
	// The existing collaboration route remains valid after its target task
	// closes; the same task ID must survive the follow-up.
	f.send(f.sender, bot, map[string]any{"collaboration_id": key}, 202)
	f.fact(`SELECT 1 FROM session_messages WHERE session_id=$1 AND queue_input->'source'->>'collaboration_id'=$2 AND queue_input->'source'->>'target_task_id'=$3 GROUP BY session_id HAVING count(*)=3`, session, key, a)
}
