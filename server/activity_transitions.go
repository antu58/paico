package main

import (
	"context"
	"database/sql"
)

// All changes here run under the caller's account lock and transaction.
// Only a real edge propagates attention. Dedicated sessions follow their
// order; shared sessions must never forward unrelated decisions upstream.
func refreshSessionNeedsYou(ctx context.Context, t *sql.Tx, user, session string) {
	var waiting bool
	var order string
	err := t.QueryRowContext(ctx, `WITH desired AS (SELECT skiff_session_pending($2) AS waiting)
	 UPDATE bot_sessions SET needs_you=waiting,updated_at=now() FROM desired
	 WHERE user_id=$1 AND id=$2 AND needs_you<>waiting RETURNING needs_you,coalesce(collaboration_id,'')`, user, session).Scan(&waiting, &order)
	if err == sql.ErrNoRows {
		return
	}
	must(err)
	if waiting {
		exec(ctx, t, `INSERT INTO connector_inbox(user_id,bot_id,connector_id,session_id,external_chat_id,external_message_id,source_app_id,reply_id,sender_id,body,state,reply_text)
		 SELECT c.user_id,c.bot_id,c.id,s.id,v.external_chat_id,'skiff.attention.'||gen_random_uuid(),c.app_id,'','','','reply',$3
		 FROM connector_conversations v JOIN connectors c ON (c.user_id,c.id,c.bot_id)=(v.user_id,v.connector_id,v.bot_id)
		 JOIN bot_sessions s ON s.id=v.session_id AND s.user_id=c.user_id
		 WHERE s.user_id=$1 AND s.id=$2 AND c.enabled AND s.deleting_at IS NULL AND s.closed_at IS NULL
		 AND v.last_activity_at>clock_timestamp()-interval '12 hours'
		 AND NOT EXISTS(SELECT FROM connector_inbox i WHERE i.session_id=s.id AND i.state='running')`, user, session, imAttention(userLanguage(ctx, t, user)))
	}
	if order != "" {
		changeOrderAttention(ctx, t, user, order, session, waiting)
	}
}

func refreshSharedOrder(ctx context.Context, t *sql.Tx, user, order string) {
	if order == "" {
		return
	}
	waiting := exists(ctx, t, `SELECT FROM workers WHERE user_id=$1 AND collaboration_id=$2 AND status='waiting_user'
	 UNION ALL SELECT FROM bot_collaborations WHERE user_id=$1 AND parent_id=$2 AND expect_reply AND status='waiting_user'`, user, order)
	changeOrderAttention(ctx, t, user, order, "", waiting)
}

func changeOrderAttention(ctx context.Context, t *sql.Tx, user, order, dedicated string, waiting bool) {
	res, err := t.ExecContext(ctx, `UPDATE bot_collaborations c SET status=CASE WHEN $4 THEN 'waiting_user' WHEN c.started_at IS NULL THEN 'queued' ELSE 'running' END,updated_at=clock_timestamp()
	 FROM bot_sessions s WHERE c.user_id=$1 AND c.id=$2 AND (s.user_id,s.id)=(c.user_id,c.target_session_id)
	 AND ((s.id=$3 AND s.collaboration_id=c.id) OR ($3='' AND s.collaboration_id IS DISTINCT FROM c.id AND c.status<>'queued'))
	 AND (($4 AND c.status IN ('queued','running')) OR (NOT $4 AND c.status='waiting_user'))`, user, order, dedicated, waiting)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	if n > 0 {
		syncCollaboration(ctx, t, user, order, orderChange)
	}
}

type orderEvent string

const (
	orderNew      orderEvent = "insert"
	orderChange   orderEvent = "update"
	orderReceipt  orderEvent = "receipt"
	orderReopened orderEvent = "reopened"
	orderCanceled orderEvent = "canceled"
)

// Materialize the sender's message once per visible order transition. Only
// completing an expect-reply order generates unread credit, never progress.
func syncCollaboration(ctx context.Context, t *sql.Tx, user, key string, event orderEvent) {
	var origin, target, parent, preview, bot string
	var expect bool
	must(t.QueryRowContext(ctx, `SELECT origin_session_id,target_session_id,coalesce(parent_id,''),left(coalesce(nullif(result_summary,''),title),160),to_bot_id,expect_reply
	 FROM bot_collaborations WHERE user_id=$1 AND id=$2`, user, key).Scan(&origin, &target, &parent, &preview, &bot, &expect))
	exec(ctx, t, `UPDATE session_messages m SET question_card=jsonb_build_object('kind','bot-collaboration','task_id',c.task_id,'activity_id',c.id,
	 'collaboration',jsonb_build_object('id',c.id,'kind',c.kind,'from_bot_id',c.from_bot_id,'to_bot_id',c.to_bot_id,
	 'origin_session_id',c.origin_session_id,'target_session_id',c.target_session_id,'project_id',c.project_id,
	 'title',c.title,'status',c.status,'progress_note',c.progress_note,'result_summary',c.result_summary,'error_message',c.error_message,'expect_reply',c.expect_reply))
	 FROM bot_collaborations c WHERE c.user_id=$1 AND c.id=$2 AND (m.session_id,m.id)=(c.origin_session_id,c.origin_message_id)`, user, key)
	receipt := event == orderReceipt && expect
	if event == orderNew || receipt {
		exec(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+$3::boolean::int,has_unread=has_unread OR $3,
		 last_message_at=clock_timestamp(),last_message_preview=$4,updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2`, user, origin, receipt, preview)
	}
	refreshSessionNeedsYou(ctx, t, user, origin)
	refreshSharedOrder(ctx, t, user, parent)
	terminal := event == orderReceipt || event == orderCanceled
	if terminal || !expect {
		releaseOrderSession(ctx, t, user, origin)
	}
	if terminal || event == orderNew || event == orderReopened {
		if !terminal || !releaseOrderSession(ctx, t, user, target) {
			exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('session.updated',$1,'session',$2,jsonb_build_object('bot_id',$3::text,'operation','update'))`, user, target, bot)
		}
	}
	op := "update"
	if event == orderNew {
		op = "insert"
	}
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('collaboration.updated',$1,'collaboration',$2,jsonb_build_object('operation',$3::text,'session_id',$4::text,'expect_reply',$5::boolean))`, user, key, op, origin, expect)
}

func releaseOrderSession(ctx context.Context, t *sql.Tx, user, session string) bool {
	res, err := t.ExecContext(ctx, `UPDATE bot_sessions SET status='idle',updated_at=clock_timestamp()
	 WHERE user_id=$1 AND id=$2 AND status='running' AND active_turn_id IS NULL AND (`+sessionInactiveStatus+`)='idle'`, user, session)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	return n > 0
}

// A worker is an activity. Finishing it never finishes its parent task.
func syncWorker(ctx context.Context, t *sql.Tx, user, worker string) {
	var session, status, order string
	must(t.QueryRowContext(ctx, `SELECT coalesce(session_id,''),status,coalesce(collaboration_id,'') FROM workers WHERE user_id=$1 AND id=$2`, user, worker).Scan(&session, &status, &order))
	terminal := status == "succeeded" || status == "failed" || status == "canceled"
	if terminal {
		exec(ctx, t, `DELETE FROM worker_commands WHERE user_id=$1 AND worker_id=$2 AND (delivered_at IS NOT NULL OR command_type='worker_resume')`, user, worker)
	}
	if session == "" {
		return
	}
	exec(ctx, t, `UPDATE session_messages m SET worker_ids=jsonb_build_array(w.id),workers=jsonb_build_array(jsonb_build_object(
	 'id',w.id,'activity_id',w.id,'task_id',w.task_id,'status',w.status,'summary',CASE WHEN w.status='succeeded' THEN w.log_summary ELSE '' END,
	 'error',CASE WHEN w.status='failed' THEN w.log_summary ELSE '' END,'updated_at',w.updated_at)) FROM workers w
	 WHERE w.user_id=$1 AND w.id=$2 AND (m.id,m.session_id)=(w.message_id,w.session_id)`, user, worker)
	if terminal || status == "waiting_user" {
		lang := userLanguage(ctx, t, user)
		preview := map[string]string{"succeeded": localized(lang, "任务已完成", "Task completed"), "failed": localized(lang, "任务执行失败", "Task failed"), "canceled": localized(lang, "任务已取消", "Task canceled"), "waiting_user": localized(lang, "任务执行需要你确认", "Task needs your confirmation")}[status]
		exec(ctx, t, `UPDATE bot_sessions s SET status=CASE WHEN active_turn_id IS NOT NULL OR EXISTS(
		 SELECT FROM workers WHERE user_id=$1 AND session_id=$2 AND status IN ('queued','running')) THEN 'running' ELSE 'idle' END,
		 unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, user, session, preview)
	} else {
		exec(ctx, t, `UPDATE bot_sessions SET status='running',updated_at=now() WHERE user_id=$1 AND id=$2 AND status<>'running'`, user, session)
	}
	refreshSessionNeedsYou(ctx, t, user, session)
	refreshSharedOrder(ctx, t, user, order)
}
