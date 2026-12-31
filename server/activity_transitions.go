package main

import (
	"context"
	"database/sql"
)

// All changes here run under the caller's account lock and transaction.
// Only a real edge propagates attention. Dedicated sessions follow their
// order; shared sessions must never forward unrelated decisions upstream.
func refreshSessionNeedsYou(ctx context.Context, t *sql.Tx, user, session string) {
	exec(ctx, t, `WITH RECURSIVE affected(id) AS (
 SELECT $2::text UNION SELECT c.origin_session_id FROM affected a JOIN task_cards c ON c.user_id=$1 AND c.target_session_id=a.id WHERE c.need_callback AND c.status IN ('pending','running'))
 UPDATE bot_sessions SET needs_you=skiff_session_pending(id),updated_at=clock_timestamp()
 WHERE user_id=$1 AND id IN (SELECT id FROM affected) AND needs_you<>skiff_session_pending(id)`, user, session)
}

// A terminal card no longer appears in the live reverse graph. The last
// child can also cancel parked parents in card_result. Follow their original
// IDs, not historical links to other orders in the same conversation.
func refreshEndedCards(ctx context.Context, t *sql.Tx, user, predicate, key string) {
	exec(ctx, t, `WITH RECURSIVE chain AS (
 SELECT id,parent_id,origin_session_id FROM task_cards WHERE user_id=$1 AND `+predicate+`
 UNION SELECT p.id,p.parent_id,p.origin_session_id FROM task_cards p JOIN chain c ON p.user_id=$1 AND p.id=c.parent_id)
 UPDATE bot_sessions SET needs_you=false,updated_at=clock_timestamp()
 WHERE user_id=$1 AND needs_you AND id IN (SELECT origin_session_id FROM chain) AND NOT skiff_session_pending(id)`, user, key)
}

func releaseOrderSession(ctx context.Context, t *sql.Tx, user, session string) bool {
	res, err := t.ExecContext(ctx, `UPDATE bot_sessions SET status='idle',updated_at=clock_timestamp()
	 WHERE user_id=$1 AND id=$2 AND status='running' AND active_turn_id IS NULL AND (`+sessionInactiveStatus+`)='idle'`, user, session)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	return n > 0
}

func syncWorker(ctx context.Context, t *sql.Tx, user, worker string) {
	var session, status, task string
	must(t.QueryRowContext(ctx, `SELECT coalesce(session_id,''),status,coalesce(task_id,'') FROM workers WHERE user_id=$1 AND id=$2`, user, worker).Scan(&session, &status, &task))
	syncWorkerActivity(ctx, t, user, worker, session, status, task, false)
}

func syncWorkerActivity(ctx context.Context, t *sql.Tx, user, worker, session, status, task string, reportUnavailable bool) {
	terminal := status == "succeeded" || status == "failed" || status == "canceled"
	if terminal {
		retireImages(ctx, t, user)
		logWorkerTerminal(ctx, t, user, worker, status, reportUnavailable)
		if session != "" && status != "canceled" {
			placeDeviceReceipt(ctx, t, user, worker, session)
		}
		exec(ctx, t, `DELETE FROM worker_commands WHERE user_id=$1 AND worker_id=$2 AND (delivered_at IS NOT NULL OR command_type='worker_resume')`, user, worker)
		if status == "canceled" {
			refreshEndedCards(ctx, t, user, "id=$2", worker)
			cancelDispatchTask(ctx, t, user, task)
		}
	}
	if session == "" {
		return
	}
	// card_result already refreshes the original dispatch. The new topic
	// has a second timeline link to the same activity.
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
 SELECT 'message.created',w.user_id,'message',w.message_id,jsonb_build_object('session_id',w.session_id,'operation','update')
 FROM workers w JOIN task_cards c USING(user_id,id) WHERE w.user_id=$1 AND w.id=$2 AND w.session_id<>c.origin_session_id`, user, worker)
	if terminal || status == "waiting_user" {
		lang := userLanguage(ctx, t, user)
		preview := localized(lang, "设备动态", "Device activity")
		if status == "waiting_user" {
			preview = localized(lang, "需要你确认", "Confirmation needed")
		} else if status != "canceled" {
			var source string
			must(t.QueryRowContext(ctx, `SELECT CASE WHEN EXISTS(SELECT FROM task_cards c WHERE c.user_id=w.user_id AND c.reply_to_card_id=w.id)
			 THEN `+workerReceiptSource+` ELSE '' END FROM workers w WHERE w.user_id=$1 AND w.id=$2`, user, worker).Scan(&source))
			switch source {
			case "reply":
				preview = localized(lang, "收到设备回执", "Received device reply")
			case "dispatch":
				preview = localized(lang, "收到调度反馈", "Dispatch feedback")
			}
		}
		exec(ctx, t, `UPDATE bot_sessions s SET status=CASE WHEN active_turn_id IS NOT NULL OR EXISTS(
		 SELECT FROM workers WHERE user_id=$1 AND session_id=$2 AND status IN ('queued','running')) THEN 'running' ELSE 'idle' END,
		 unread_count=unread_count+1,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, user, session, preview)
	} else {
		exec(ctx, t, `UPDATE bot_sessions SET status='running',updated_at=now() WHERE user_id=$1 AND id=$2 AND status<>'running'`, user, session)
	}
	refreshSessionNeedsYou(ctx, t, user, session)
}
