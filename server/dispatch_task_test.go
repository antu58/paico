package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"testing"
	"time"
)

// Replay a dispatch followed by a plain-text receipt, without relying on a
// model to issue a separate task update. Use the real card/worker triggers.
func TestDispatchTask(t *testing.T) {
	for _, mode := range []string{"success", "failure", "blocked", "retry", "retry-failed", "retry-blocked", "parallel", "continue", "explicit", "keep", "reopen", "one-way", "other-turn", "cancel", "interrupted", "wait"} {
		t.Run(mode, func(t *testing.T) {
			f, _, mid := personalFixture(t)
			ctx, a, user := f.ctx, f.a, f.p.UserID
			memoryDeviceDispatcher(t, f, mid)
			callback := mode != "one-way" && mode != "other-turn"
			args := map[string]any{"to": "device:My laptop", "description": "核对数据", "need_callback": callback}
			if mode == "explicit" {
				args["task_id"] = f.action(f.sender, "tasks.create", map[string]any{"title": "长期目标"}, 201)["id"]
			}
			job := f.action(f.sender, "cards.send", args, 202)
			worker, task := job["activity"].(string), job["task_id"].(string)
			var target, parallel string
			if mode == "parallel" {
				args["task_id"], args["need_callback"] = task, false
				parallel = f.action(f.sender, "cards.send", args, 202)["activity"].(string)
			}
			if mode == "wait" {
				target = f.doing(f.sender)
				f.action(f.sender, "tasks.wait_once", map[string]any{"task_id": task, "event": "task.done", "target_task_id": target, "deadline": time.Now().Add(time.Hour)}, 200)
			}
			a.finishPlainChat(f.p, f.origin, f.turn, "已派工", "", true)
			if mode == "other-turn" {
				exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", f.origin, id())
			}
			if mode == "reopen" {
				tx(ctx, a.db, func(tx *sql.Tx) {
					userLock(ctx, tx, user)
					a.changeTask(ctx, tx, f.p, task, "", "done", nil)
					a.changeTask(ctx, tx, f.p, task, "", "reopen", nil)
				})
			}
			finish := func(worker, status string) {
				tx(ctx, a.db, func(tx *sql.Tx) {
					userLock(ctx, tx, user)
					changed(ctx, tx, "UPDATE workers SET status=$2,log_summary=CASE WHEN $2='failed' AND $1=$3 THEN '[execution_timeout] fixture' WHEN $2='failed' THEN '[execution_failed] fixture' ELSE $2 END WHERE id=$1", worker, status, job["activity"])
					syncWorker(ctx, tx, user, worker)
				})
			}
			result := "succeeded"
			switch mode {
			case "cancel":
				result = "canceled"
			case "failure", "retry", "retry-failed", "retry-blocked", "parallel":
				result = "failed"
			case "blocked":
				result, _ = normalizeWorkerResult("succeeded", `{"type":"device_blocked"}`)
			}
			finish(worker, result)
			if parallel != "" {
				finish(parallel, "succeeded")
			}
			if mode == "reopen" {
				f.fact("SELECT FROM items WHERE id=$1 AND status='doing' AND epoch=2", task)
				return
			}
			if callback && mode != "cancel" {
				f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
				j, _ := f.claim()
				switch mode {
				case "retry-blocked":
					if !a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "执行超时"}, nil) {
						t.Fatal("failed receipt lost")
					}
					f.fact("SELECT FROM items WHERE id=$1 AND status='blocked' AND summary LIKE '%execution_timeout%'", task)
					f.turn = id()
					exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", f.origin, f.turn)
					args["task_id"] = task
					next := f.action(f.cap(f.p, f.bots[0], f.origin, f.turn), "cards.send", args, 202)
					a.finishPlainChat(f.p, f.origin, f.turn, "再次核对", "", true)
					finish(next["activity"].(string), "succeeded")
					a.recoverDispatchTasks(ctx)
					f.fact("SELECT FROM items WHERE id=$1 AND status='doing' AND epoch=1", task)
					j, _ = f.claim()
				case "continue", "keep", "retry", "retry-failed":
					startContinuation(f, j)
					if mode == "keep" {
						f.action(f.sender, "tasks.update", map[string]any{"task_id": task, "status": "doing"}, 200)
					} else {
						next := f.action(f.sender, "cards.send", args, 202)
						if next["task_id"] != task || !a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "继续核对"}, nil) {
							t.Fatal("continuation lost")
						}
						f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
						if mode == "retry-failed" {
							finish(next["activity"].(string), "failed")
						} else {
							finish(next["activity"].(string), "succeeded")
						}
						j, _ = f.claim()
					}
				}
				var err error
				if mode == "interrupted" {
					err = context.DeadlineExceeded
				}
				if !a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "核对结果已收到"}, err) {
					t.Fatal("receipt not stored")
				}
			}
			switch mode {
			case "explicit", "keep", "wait":
				f.fact("SELECT FROM items WHERE id=$1 AND status='doing' AND closed_at IS NULL", task)
				if mode == "wait" {
					exec(ctx, a.db, "UPDATE items SET status='done' WHERE id=$1", target)
					wake, _ := f.claim()
					a.recoverDispatchTasks(ctx)
					f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
					_, _, reply := a.startTestCard(t, wake)
					reply("等待结束")
				}
				a.recoverDispatchTasks(ctx)
				open := mode == "explicit" || mode == "keep"
				f.fact("SELECT FROM items WHERE id=$1 AND (status='doing')=$2 AND (status='done')<>$2", task, open)
			case "failure", "interrupted", "blocked", "retry-failed", "parallel":
				f.fact("SELECT WHERE NOT EXISTS (SELECT FROM task_events WHERE task_id=$1 AND event_type='task.done')", task)
				f.fact("SELECT FROM items WHERE id=$1 AND status='blocked' AND summary<>'' AND cancel_reason='' AND ($2<>'failure' OR summary LIKE '%execution_timeout%') AND ($2<>'retry-failed' OR summary LIKE '%execution_failed%')", task, mode)
			case "cancel":
				f.fact("SELECT FROM items WHERE id=$1 AND status='canceled' AND closed_at IS NOT NULL AND cancel_reason<>''", task)
			default:
				f.fact("SELECT FROM items WHERE id=$1 AND status='done' AND closed_at IS NOT NULL", task)
				if mode == "retry" || mode == "retry-blocked" {
					f.fact("SELECT FROM items WHERE id=$1 AND summary='succeeded'", task)
				}
				f.fact("SELECT FROM task_events WHERE task_id=$1 AND event_type='task.done' AND actor_kind='system' HAVING count(*)=1", task)
				f.fact("SELECT FROM event_outbox o JOIN task_events e ON e.xmin=o.xmin AND e.task_id=o.resource_id WHERE o.type='task.updated' AND o.resource_id=$1 AND e.event_type='task.done'", task)
			}
		})
	}
}

func TestDispatchTaskOfflineResumeCancel(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	connect, disconnect := reauditSocket(t, a, p, "codex")
	ws := connect("device")
	session := id()
	exec(t.Context(), a.db, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", session, p.UserID, bot)
	worker := reauditInsertWorker(a, p, bot, "device", "codex", "running", session)
	qid := reauditAsk(t, a, p, "device", worker)
	disconnect(ws, "device")
	answer := callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/worker-decision", "answerWorkerDecision", decisionInput(a.db, session, `{"worker_id":"`+worker+`","question_id":"`+qid+`","option_id":"retry"}`), false, 200)
	var out input
	must(json.Unmarshal(answer.Body.Bytes(), &out))
	if out.str("status") != "queued" || !exists(t.Context(), a.db, `SELECT FROM workers w JOIN worker_commands c ON c.worker_id=w.id WHERE w.id=$1 AND w.status='queued' AND c.delivered_at IS NULL`, worker) {
		t.Fatal("offline answer did not queue resume")
	}
	callPlatform(t, a, "POST", "/api/v1/workers/"+worker+"/cancel", "cancelWorker", "", false, 200)
	if !exists(t.Context(), a.db, `SELECT FROM workers WHERE id=$1 AND status='canceled' AND NOT EXISTS(SELECT FROM worker_commands WHERE worker_id=$1 AND command_type='worker_resume')`, worker) {
		t.Fatal("offline cancellation left an executable resume")
	}
}
