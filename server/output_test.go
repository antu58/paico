package main

import (
	"database/sql"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestOutputJoin(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, a, user := f.ctx, f.a, f.p.UserID
	other := a.createChatSession(ctx, a.db, f.p, f.bots[0], "other")
	now := time.Now()
	for _, v := range []struct{ session, body string }{{f.origin, "A"}, {other, "private"}, {f.origin, "B"}} {
		exec(ctx, a.db, "INSERT INTO pending_outputs(user_id,session_id,id,turn_id,body,created_at) VALUES($1,$2,$3,$4,$5,$6)", user, v.session, id(), id(), v.body, now)
		now = now.Add(time.Millisecond)
	}
	tx1, err := a.db.BeginTx(ctx, &sql.TxOptions{})
	must(err)
	_, _, body, _ := takeOutputs(ctx, tx1, user, f.origin, "")
	must(tx1.Rollback())
	if body != "A\n\nB" {
		t.Fatal("wrong scope or order")
	}
	m, next := f.startOwnerTurn("问题")
	answer := "回答"
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &answer})))
	next(protocol.TurnCommitted)
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' HAVING count(*)=1 AND bool_and(content=$3)", f.origin, m.TurnID, "回答\n\nA\n\nB")
	f.fact("SELECT FROM pending_outputs HAVING count(*)=1 AND bool_and(session_id=$1)", other)
	exec(ctx, a.db, "INSERT INTO notification_views(user_id,installation,scene,generation,visible_session_id,valid_until,connected_until,typing_until) VALUES($1,'phone','tab','gen',$2,$3,$3,$3)", user, other, now.Add(6*time.Second))
	exec(ctx, a.db, "INSERT INTO notification_views(user_id,installation,scene,generation,visible_session_id,valid_until,connected_until,typing_until) VALUES($1,'desk','window','desk-gen',$2,$3,$3,$3)", user, other, now.Add(30*time.Second))
	exec(ctx, a.db, "UPDATE notification_views SET typing_until=NULL WHERE user_id=$1 AND generation='desk-gen'", user)
	d := a.collaborationDispatcher()
	d.releaseOutputs(ctx, now.Add(time.Second))
	f.fact("SELECT FROM pending_outputs HAVING count(*)=1")
	d.releaseOutputs(ctx, now.Add(7*time.Second))
	d.releaseOutputs(ctx, now.Add(8*time.Second))
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='private' HAVING count(*)=1", other)
	f.fact("SELECT FROM notification_intents HAVING count(*)=0")
}

func TestOutputHostBoundary(t *testing.T) {
	f := newCollaborationFixture(t)
	add := func(body string) {
		exec(f.ctx, f.a.db, "INSERT INTO pending_outputs(user_id,session_id,id,turn_id,body) VALUES($1,$2,$3,$4,$5)", f.p.UserID, f.origin, id(), id(), body)
	}
	add("before")
	m, next := f.startOwnerTurn("question")
	add("during")
	auditHost(t, m, next, `if(input.message!=="question" || input.untrusted_background?.[0]?.body!=="before" || input.untrusted_background.length!==1) throw Error("wrong background context")`)
	add("late")
	f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Second))
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND turn_id=$2 HAVING count(*)=1 AND bool_and(content=$3)", f.origin, m.TurnID, "done\n\nbefore\n\nduring")
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='late' AND turn_id<>$2 HAVING count(*)=1", f.origin, m.TurnID)
}

func TestOutputRecovery(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("question")
	now := time.Now()
	exec(f.ctx, f.a.db, "INSERT INTO pending_outputs(user_id,session_id,id,turn_id,body,created_at) VALUES($1,$2,$3,$4,'keep',$5)", f.p.UserID, f.origin, id(), id(), now)
	d := f.a.collaborationDispatcher()
	d.releaseOutputs(f.ctx, now.Add(time.Second))
	f.fact("SELECT FROM pending_outputs HAVING count(*)=1")
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: "MODEL_TIMEOUT"})))
	next(protocol.TurnCommitted)
	d.releaseOutputs(f.ctx, now.Add(799*time.Millisecond))
	f.fact("SELECT FROM pending_outputs HAVING count(*)=1")
	var wg sync.WaitGroup
	for range 2 {
		wg.Go(func() { d.releaseOutputs(f.ctx, now.Add(time.Second)) })
	}
	wg.Wait()
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='keep' HAVING count(*)=1", f.origin)
}

func TestOutputReceiptWindow(t *testing.T) {
	for _, mode := range []string{"covered", "important", "unreported", "failed", "late"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			ctx, db := f.ctx, f.a.db
			task := id()
			exec(ctx, db, "INSERT INTO items(user_id,id,title,bot_id,session_id,status) VALUES($1,$2,'test',$3,$4,'doing')", f.p.UserID, task, f.bots[0], f.origin)
			w := f.workerOnTask(f.origin, f.bots[0], "worker", "running", task)
			other := f.a.createChatSession(ctx, db, f.p, f.bots[0], "other")
			private := id()
			exec(ctx, db, "INSERT INTO items(user_id,id,title,bot_id,session_id,status) VALUES($1,$2,'private',$3,$4,'doing')", f.p.UserID, private, f.bots[0], other)
			foreign := f.workerOnTask(other, f.bots[0], "worker", "running", private)
			exec(ctx, db, "UPDATE workers SET status='succeeded',log_summary='private' WHERE id=$1", foreign)
			exec(ctx, db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", other, id())
			complete := func() {
				exec(ctx, db, "UPDATE workers SET status='succeeded',log_summary='索引已生成，共 37 项' WHERE id=$1", w)
			}
			if mode != "late" {
				complete()
			}
			m, next := f.startOwnerTurn("问题")
			switch mode {
			case "late":
				complete()
				auditHost(t, m, next, `if(input.untrusted_receipts) throw Error("late receipt")`)
			case "failed":
				must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "failed", Code: "MODEL_TIMEOUT"})))
				next(protocol.TurnCommitted)
			case "unreported":
				auditHost(t, m, next, `return {answer:"只回答问题", reported_receipts:["not-offered"]}`)
			default:
				auditHost(t, m, next, `
 const r = input.untrusted_receipts;
 if(input.message!=="问题" || r?.length!==1 || r[0].body!=="索引已生成，共 37 项") throw Error("wrong receipt context");
 return {answer:"回答。索引收录了 37 项。",reported_receipts:[r[0].id]}`)
				f.fact("SELECT FROM session_messages WHERE turn_id=$1 AND content='回答。索引收录了 37 项。'", m.TurnID)
			}
			j, _ := f.claim()
			if j.WorkerID != w {
				t.Fatal("receipt lost")
			}
			_, token, finish := f.a.startTestCard(t, j)
			if mode == "important" {
				f.tool(token, "use_action", map[string]any{"action": "tasks.update", "input": map[string]string{"task_id": task, "done_means": "verify", "status": "done"}}, 200)
			}
			finish("独立续轮结论")
			f.a.collaborationDispatcher().releaseOutputs(ctx, time.Now().Add(time.Second))
			f.fact("SELECT FROM task_cards WHERE id=$1 AND status='done' AND result_summary='独立续轮结论'", j.ID)
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='独立续轮结论' HAVING count(*)=$2::boolean::int", f.origin, mode != "covered")
			f.fact("SELECT FROM notification_intents HAVING count(*)=$1::boolean::int", mode == "important")
		})
	}
}

func TestOutputScheduleBlock(t *testing.T) {
	f := newCollaborationFixture(t)
	root := onceTurn(f)
	w := runtimeDeviceDispatcher(t, f)(f.sender, "check")
	if !f.a.collaborationDispatcher().saveOutcome(root, chatModelReply{Text: "internal"}, nil) {
		t.Fatal("park root")
	}
	exec(f.ctx, f.a.db, "UPDATE workers SET status='failed' WHERE id=$1", w)
	j, _ := claimScheduleTurn(f)
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "无法完成"}, nil) {
		t.Fatal("receipt failed")
	}
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='无法完成' AND important HAVING count(*)=1", root.Session)
	f.fact("SELECT FROM notification_intents WHERE visible_session_id=$1 HAVING count(*)=1", root.Session)
}

func TestOutputImportance(t *testing.T) {
	for _, criteria := range []string{"", "verify"} {
		for _, outcome := range []string{"failed", "blocked", "done"} {
			t.Run(outcome+"-"+criteria, func(t *testing.T) {
				f, _, _ := personalFixture(t)
				ctx, db := f.ctx, f.a.db
				task := id()
				exec(ctx, db, "INSERT INTO items(user_id,id,title,bot_id,session_id,status,done_means) VALUES($1,$2,'test',$3,$4,'doing',$5)", f.p.UserID, task, f.bots[0], f.origin, criteria)
				exec(ctx, db, "INSERT INTO notification_views(user_id,installation,scene,generation,visible_session_id,typing_until,valid_until,connected_until) VALUES($1,'phone','a','a',$2,now()+interval '6 seconds',now()+interval '30 seconds',now()+interval '30 seconds')", f.p.UserID, f.origin)
				w := f.workerOnTask(f.origin, f.bots[0], "worker", "running", task)
				exec(ctx, db, "UPDATE workers SET log_summary='progress' WHERE id=$1", w)
				f.fact("SELECT FROM workers WHERE id=$1 AND status='running' AND log_summary='progress'", w)
				f.fact("SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND content<>'' HAVING count(*)=0", f.origin)
				f.fact("SELECT FROM notification_intents HAVING count(*)=0")
				exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
				state := "failed"
				if outcome == "done" {
					state = "succeeded"
				}
				exec(ctx, db, "UPDATE workers SET status=$2 WHERE id=$1", w, state)
				if outcome == "blocked" {
					exec(ctx, db, "UPDATE items SET status='blocked' WHERE id=$1", task)
				}
				j, _ := f.claim()
				_, token, finish := f.a.startTestCard(t, j)
				if outcome == "done" {
					f.tool(token, "use_action", map[string]any{"action": "tasks.update", "input": map[string]string{"task_id": task, "status": "done"}}, 200)
				}
				finish("same")
				important := criteria != ""
				f.fact("SELECT FROM items WHERE id=$1 AND (status='done')=$2", task, outcome == "done")
				f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='same' HAVING count(*)=$2::boolean::int", f.origin, important)
				f.fact("SELECT FROM notification_intents WHERE visible_session_id=$1 HAVING count(*)=$2::boolean::int", f.origin, important)
				f.a.collaborationDispatcher().releaseOutputs(ctx, time.Now().Add(7*time.Second))
				f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='same' HAVING count(*)=1", f.origin)
			})
		}
	}
}
