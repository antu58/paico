package main

import (
	"database/sql"
	"strings"
	"testing"
)

func TestTaskProjectHandoff(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, db, user := f.ctx, f.a.db, f.p.UserID
	bot := f.bots[1]
	exec(ctx, db, "UPDATE projects SET description='版本交接',context_note='长篇规范' WHERE id=$1", f.project)
	f.send(f.sender, bot, nil, 202)
	j, _ := f.claim()
	if j.Bot != bot || !strings.Contains(j.Prompt, "版本交接") || !strings.Contains(j.Prompt, "Project") || !strings.Contains(j.Prompt, f.code) || strings.Contains(j.Prompt, "长篇规范") {
		t.Fatal(j.Prompt)
	}
	readOnlyContinuation(f, j)
	projects := string(f.a.lookupProjects(ctx, db, f.p, "", f.code))
	if !strings.Contains(projects, "长篇规范") {
		t.Fatal(projects)
	}
	f.tool(f.sender, "update_project", map[string]any{"code": f.code, "description": "已交接"}, 200)
	task := f.tool(f.sender, "create_project_task", map[string]any{"project_code": f.code, "title": "交接验证"}, 201)
	f.tool(f.sender, "update_project_task", map[string]any{"task_id": task["id"], "summary": "开始核对"}, 200)
	f.send(f.sender, f.bots[2], map[string]any{"task_id": task["id"]}, 202)
	runtimeDeviceDispatcher(t, f)
	f.tool(f.sender, "use_action", map[string]any{"action": "cards.send", "input": map[string]any{"to": "device:My laptop", "task_id": task["id"], "project_code": f.code, "description": "核对"}}, 202)
	f.fact("SELECT FROM workers WHERE user_id=$1 AND bot_id=$2 AND task_id=$3 AND project_id=$4", user, bot, task["id"], f.project)
	other := id()
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$1)", other)
	foreign := id()
	exec(ctx, db, "INSERT INTO projects(user_id,id,name) VALUES($1,$2,'other')", other, foreign)
	f.tool(f.sender, "update_project", map[string]any{"project_id": foreign, "description": "拒绝"}, 404)
	f.send(f.sender, f.bots[2], map[string]any{"project_code": "", "project_id": foreign}, 403)
	group := id()
	exec(ctx, db, "INSERT INTO project_groups(user_id,id,name) VALUES($1,$2,'交付组')", user, group)
	exec(ctx, db, "UPDATE projects SET group_id=$1 WHERE id=$2", group, f.project)
	notes := string(f.a.lookupProjects(ctx, db, f.p, "", f.code))
	if !strings.Contains(notes, "已交接") || !strings.Contains(notes, "交付组") {
		t.Fatal(notes)
	}
}

func TestProjectCollaborationContextIsolation(t *testing.T) {
	f := newCollaborationFixture(t)
	other := id()
	exec(f.ctx, f.a.db, "INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Other')", f.p.UserID, other)
	first := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	second := f.send(f.sender, f.bots[1], map[string]any{"project_code": "", "project_id": other, "title": "OtherWork"}, 202)
	if len(second["in_flight"].([]any)) != 0 {
		t.Fatal("response crossed project boundary")
	}
	exec(f.ctx, f.a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,project_id,status,task_id) VALUES($1,$2,$3,'desk','claude','moved',$4,'running',$5)`, f.p.UserID, id(), f.bots[1], f.project, second["collaboration"].(map[string]any)["task_id"])
	for _, project := range []string{f.project, other} {
		exec(f.ctx, f.a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,project_id,status) VALUES($1,$2,$3,'desk','claude',$4,$5,'running')`, f.p.UserID, id(), f.bots[1], "goal-"+project, project)
	}
	j, _ := f.claim()
	if j.ID != first["id"] || !strings.Contains(j.Prompt, "goal-"+f.project) || strings.Contains(j.Prompt, "goal-"+other) || strings.Contains(j.Prompt, "OtherWork") || strings.Contains(j.Prompt, "moved") {
		t.Fatal("work crossed project boundary")
	}
}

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
	must(f.a.db.QueryRow(`SELECT id FROM task_cards WHERE target_session_id=$1 AND status='pending' AND from_bot_id=$2 AND origin_session_id=$3 AND id=$4 AND target_worker_id=$5`, session, f.bots[0], f.origin, key, original).Scan(&message))
	api := foregroundTestAPI{t: t, a: f.a, p: f.p, bot: targetBot, session: session}
	api.call(f.a.cancelQueuedMessage, "DELETE", session, "", message, 404)
	api.call(f.a.interruptWithQueuedMessage, "POST", session, "", message, 404)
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
	f.direct(receiver, "list_workers", map[string]any{"session_id": session, "worker_id": original}, 200)
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "已结合设备上的任务核对。"}, nil) {
		t.Fatal("outcome not persisted")
	}
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='done'`, key)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, original)
	f.fact(`SELECT 1 FROM task_cards WHERE target_session_id=$1 AND id=$2 AND status='done'`, session, message)
	f.fact(`SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND coalesce(reply_to_card_id,id)=$1 AND target_session_id=$2 AND kind='receipt'`, key, f.origin)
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
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND parent_id=$2`, child, first)
	derived := f.worker(session, j.Bot, "desk", "running")

	tx(f.ctx, f.a.db, func(t *sql.Tx) {
		exec(f.ctx, t, `UPDATE workers SET status='waiting_user',pending_question_id=$2 WHERE id=$1`, derived, id())
		syncWorker(f.ctx, t, f.p.UserID, derived)
	})
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='running'`, first)
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='pending'`, second)
	f.direct(f.sender, "cancel_collaboration", map[string]any{"collaboration_id": third}, 200)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2`, session, j.Turn)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='waiting_user'`, derived)
	f.direct(f.sender, "cancel_collaboration", map[string]any{"collaboration_id": first}, 200)
	for _, key := range []string{first, third, child} {
		f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='canceled'`, key)
	}
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='canceled'`, derived)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, original)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL AND collaboration_id IS NULL AND title='现场'`, session)
	f.fact(`SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND coalesce(reply_to_card_id,id)=$1 AND turn_id IS NULL`, second)
	next, _ := f.claim()
	if next.Collaboration != second || next.Session != session {
		t.Fatal("sibling order canceled or misrouted")
	}
	exec(f.ctx, f.a.db, `UPDATE workers SET status='succeeded' WHERE id=$1`, original)
	drainDomainEvents(f.ctx, f.a)
	f.fact(`SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND kind='receipt' AND reply_to_card_id=$1 AND target_session_id=$2`, original, session)
	f.a.collaborationDispatcher().saveOutcome(next, chatModelReply{Text: "处理第二封协作"}, nil)
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='done'`, second)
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
	f.fact(`SELECT FROM task_cards WHERE id=$1 AND status='failed' AND target_worker_id=$2`, key, original)
	if f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "late"}, nil) {
		t.Fatal("recovered stale claim")
	}
	f.turn = id()
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", f.origin, f.turn)
	f.sender = f.cap(f.p, f.bots[0], f.origin, f.turn)
	key = f.send(f.sender, f.bots[1], map[string]any{"target_worker_id": original}, 202)["collaboration"].(map[string]any)["id"].(string)
	j, _ = f.claim()
	if j.ID != key {
		t.Fatal("wrong stop target")
	}
	api := foregroundTestAPI{t: t, a: f.a, p: f.p, bot: f.bots[1], session: session}
	api.call(f.a.stopChatSession, "POST", session, `{"cancel_queued":true}`, "", 200)
	f.fact("SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL", session)
	f.fact("SELECT FROM task_cards WHERE target_session_id=$1 AND id=$2 AND status='canceled' AND target_worker_id=$3", session, key, original)
	api.call(f.a.cancelCollaborationHTTP, "POST", key, "", "", 200)
	f.fact(`SELECT 1 FROM workers WHERE id=$1 AND status='running'`, original)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE session_id=$1 AND status='queued')`, session)
}

func TestTargetedTaskFollowupKeepsExactTask(t *testing.T) {
	f := newCollaborationFixture(t)
	bot := f.bots[1]
	session := f.a.createChatSession(f.ctx, f.a.db, f.p, bot, "parallel tasks")
	a, b := id(), id()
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
	f.fact(`SELECT FROM task_cards WHERE target_session_id=$1 AND root_id IS NOT NULL AND target_task_id=$3 HAVING count(*)=3 AND bool_or(id=$2)`, session, key, a)
}
