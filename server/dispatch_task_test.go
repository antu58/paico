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
	for _, mode := range []string{"success", "covered", "failure", "lost", "blocked", "retry", "retry-failed", "retry-blocked", "parallel", "partial-stop", "continue", "explicit", "keep", "reopen", "one-way", "other-turn", "cancel", "interrupted", "wait"} {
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
			if mode == "parallel" || mode == "partial-stop" {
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
			case "cancel", "partial-stop":
				result = "canceled"
			case "failure", "retry", "retry-failed", "retry-blocked", "parallel":
				result = "failed"
			case "blocked":
				result, _ = normalizeWorkerResult("succeeded", `{"type":"device_blocked"}`)
			}
			if mode == "reopen" {
				f.fact("SELECT FROM workers WHERE id=$1 AND status='canceled'", worker)
				f.fact("SELECT FROM items WHERE id=$1 AND status='doing' AND epoch=2", task)
				return
			}
			if mode == "lost" {
				tx(ctx, a.db, func(t *sql.Tx) { failWorkerLeases(ctx, t, user, []string{worker}, "disconnect_expired") })
				f.fact("SELECT FROM ("+chatCardProjection+") c WHERE reply_to_card_id=$1 AND receipt_source='dispatch'", worker)
				f.fact("SELECT FROM ("+taskActivities+") c WHERE task_id=$2 AND channel_status='disconnected' GROUP BY task_id HAVING count(*)=2", user, task)
				f.fact("SELECT FROM bot_sessions WHERE id=$1 AND last_message_preview IN ('收到调度反馈','Dispatch feedback')", f.origin)
				f.fact(`SELECT FROM (SELECT `+sessionPreview+` FROM bot_sessions WHERE id=$1) v
 WHERE last_message_preview LIKE '↙ 来自 调度系统 · My laptop%' OR last_message_preview LIKE '↙ From Dispatch · My laptop%'`, f.origin)
			} else {
				finish(worker, result)
			}
			if mode == "explicit" {
				f.fact("SELECT FROM bot_sessions WHERE id=$1 AND last_message_preview IN ('收到设备回执','Received device reply')", f.origin)
			}
			if parallel != "" {
				finish(parallel, "succeeded")
			}
			if callback && result != "canceled" {
				f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
				j, _ := f.claim()
				if mode == "explicit" {
					exec(ctx, a.db, "INSERT INTO items(user_id,id,title,bot_id,session_id,status) VALUES($1,$2,'Other',$3,$4,'done')", user, id(), j.Bot, f.origin)
				}
				switch mode {
				case "retry-blocked":
					if !a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "执行超时"}, nil) {
						t.Fatal("failed receipt lost")
					}
					f.fact("SELECT FROM items WHERE id=$1 AND status='doing' AND closed_at IS NULL", task)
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
				if mode == "covered" {
					changed(ctx, a.db, "UPDATE session_messages SET queue_input=queue_input || '{\"reported_by\":\"owner-reply\"}' WHERE session_id=$1 AND id=(SELECT origin_message_id FROM task_cards WHERE id=$2)", f.origin, j.ID)
				}
				if !a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "核对结果已收到"}, err) {
					t.Fatal("receipt not stored")
				}
				if mode == "covered" {
					a.collaborationDispatcher().releaseOutputs(ctx, time.Now().Add(time.Second))
					f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE turn_id=$1 AND role='assistant') AND NOT EXISTS(SELECT FROM notification_intents)", j.Turn)
				}
				if mode == "success" || mode == "explicit" {
					closed := mode == "success"
					f.fact("SELECT FROM task_cards WHERE id=$1 AND task_id=$2 AND turn_id=$3 AND origin='owner_workbench' AND grant_ref IS NULL AND kind='receipt' AND status='done'", j.ID, task, j.Turn)
					f.fact("SELECT FROM items WHERE id=$1 AND done_means='' AND (status='done')=$2", task, closed)
					f.fact("SELECT FROM task_events WHERE task_id=$1 AND event_type='task.done' AND actor_kind='system' AND evidence_ref NOT LIKE 'turn:%' HAVING count(*)=$2::boolean::int", task, closed)
					d := a.collaborationDispatcher()
					d.saveOutcome(j, chatModelReply{Text: "duplicate"}, nil)
					d.releaseOutputs(ctx, time.Now().Add(time.Second))
					msg := foregroundReplyID(f.origin, j.Turn)
					f.fact("SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' HAVING count(*)=1 AND bool_and(id=$3 AND content='核对结果已收到' AND status='sent' AND NOT interrupted AND NOT webhook_origin AND history_audience='' AND attachment_count=0)", f.origin, j.Turn, msg)
					var important bool
					var notices int
					must(a.db.QueryRowContext(ctx, "SELECT m.important,(SELECT count(*) FROM notification_intents WHERE message_id=m.id) FROM session_messages m WHERE id=$1", msg).Scan(&important, &notices))
					t.Logf("sent=true important=%t intents=%d systemDone=%t", important, notices, closed)
					if important != closed {
						t.Error("importance must match receipt settlement")
					}
					f.fact("SELECT FROM notification_intents WHERE user_id=$1 AND visible_session_id=$2 AND message_id=$3 HAVING count(*)=$4::boolean::int", user, f.origin, msg, closed)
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
			case "failure", "lost", "interrupted", "blocked", "retry-failed", "parallel", "partial-stop":
				f.fact("SELECT WHERE NOT EXISTS (SELECT FROM task_events WHERE task_id=$1 AND event_type='task.done')", task)
				a.recoverDispatchTasks(ctx)
				f.fact("SELECT FROM items i WHERE id=$1 AND status='doing' AND closed_at IS NULL AND cancel_reason='' AND NOT ("+dispatchReady+")", task)
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE task_id=$1 AND status='pending')", task)
				if mode == "failure" || mode == "retry-failed" {
					f.fact("SELECT FROM task_cards WHERE task_id=$1 AND status='failed' AND result_summary LIKE $2", task, map[string]string{"failure": "%execution_timeout%", "retry-failed": "%execution_failed%"}[mode])
				}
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
