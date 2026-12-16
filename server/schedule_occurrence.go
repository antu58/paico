package main

import (
	"context"
	"database/sql"
	"time"
)

// Claim IDs identify attempts. The first input ID identifies the occurrence
// across bounded retries. Both live in server-owned provenance, never the text.
type scheduleOccurrence struct {
	id, task, message string
}

// The same account lock serializes tool admission, outcomes and cancellation.
// Fence BEFORE a possible external write: response loss is not proof of failure.
func (a *app) fenceScheduleEffect(ctx context.Context, c callContext) {
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, c.Actor.UserID)
		require(liveContinuation(ctx, t, c), 403, "scheduled turn ended")
		changed(ctx, t, `UPDATE session_messages SET queue_input=queue_input||'{"effect_attempted":true}'::jsonb
   WHERE session_id=$1 AND turn_id=$2 AND role='user' AND id=$3 AND queue_input->'source'->>'kind'='schedule'`, c.Session, c.Turn, c.SourceMessageID)
	})
}

// An ambiguous or pruned binding is not permission to create a new task.
// Also reconcile durable receipts and activities, including older callbacks.
func retryOccurrence(ctx context.Context, t *sql.Tx, s scheduledTask, claim *time.Time) (o scheduleOccurrence, safe bool) {
	if claim == nil || s.SessionID == nil {
		return
	}
	err := t.QueryRowContext(ctx, `SELECT m.queue_input->'source'->>'occurrence_id',i.id,m.id
 FROM session_messages m JOIN items i ON (i.user_id,i.bot_id,i.session_id,i.id)=($1,$2,m.session_id,m.queue_input->'source'->>'task_id')
 WHERE m.session_id=$3 AND m.role='user' AND NOT m.webhook_origin AND i.status='needs-you'
 AND m.queue_input->'source'->>'kind'='schedule' AND m.queue_input->'source'->>'schedule_id'=$4
 AND m.queue_input->'source'->>'claim'=$5::timestamptz::text
 AND m.queue_input->'source'->>'instruction_hash'=$6
 AND EXISTS(SELECT FROM bot_sessions b WHERE b.user_id=i.user_id AND b.bot_id=i.bot_id AND b.id=i.session_id AND b.deleting_at IS NULL)
 AND coalesce(m.queue_input->'source'->>'occurrence_id','')<>'' AND NOT m.queue_input ? 'effect_attempted'
 AND NOT EXISTS(SELECT FROM workers w WHERE w.user_id=i.user_id AND w.task_id=i.id)
 AND NOT EXISTS(SELECT FROM bot_collaborations b WHERE b.user_id=i.user_id AND b.task_id=i.id)
 AND NOT EXISTS(SELECT FROM session_intent_receipts r WHERE r.user_id=i.user_id AND r.session_id=i.session_id AND r.scope IN ('tool:'||m.id,'tool:'||(m.queue_input->'source'->>'occurrence_id')))
 FOR UPDATE OF i,m`, s.UserID, s.ExecutorBotID, *s.SessionID, s.ID, claim, digest(s.Content)).Scan(&o.id, &o.task, &o.message)
	mustUnlessNoRows(err)
	return o, err == nil
}

func pauseOccurrence(ctx context.Context, t *sql.Tx, s scheduledTask) {
	exec(ctx, t, `UPDATE scheduled_tasks SET running_at=NULL,enabled=false,status='paused',next_run_at=NULL,last_run_status='failed',
 last_error=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, s.UserID, s.ID, localized(userLanguage(ctx, t, s.UserID), "请核对原任务后再手动运行", "Check the original task before running it again."))
}

// All task writers call this in changeTask under userLock. retry_claim covers
// cancellation between claiming an automatic retry and inserting its message.
func (a *app) cancelScheduledOccurrence(ctx context.Context, t *sql.Tx, p actor, task string) {
	exec(ctx, t, `UPDATE scheduled_tasks r SET enabled=false,status='paused',next_run_at=NULL,running_at=NULL,
 last_run_status='failed',last_error=$3,updated_at=now()
 WHERE r.user_id=$1 AND r.schedule_kind='once' AND (r.running_at IS NOT NULL OR
 (r.enabled AND r.last_run_status='failed' AND r.consecutive_failures>0))
 AND EXISTS(SELECT FROM session_messages m WHERE m.session_id=r.session_id AND m.role='user'
 AND m.queue_input->'source'->>'kind'='schedule' AND m.queue_input->'source'->>'task_id'=$2
 AND m.queue_input->'source'->>'schedule_id'=r.id AND (m.queue_input->'source'->>'claim'=r.last_run_at::text
 OR m.queue_input->>'retry_claim'=r.running_at::text))`, p.UserID, task, localized(userLanguage(ctx, t, p.UserID), "本次定时任务已取消", "Scheduled run canceled."))
	var session string
	err := t.QueryRowContext(ctx, `SELECT s.id FROM bot_sessions s JOIN session_messages m ON m.session_id=s.id AND m.turn_id=s.active_turn_id
 WHERE s.user_id=$1 AND m.role='user' AND m.queue_input->'source'->>'kind'='schedule'
 AND m.queue_input->'source'->>'task_id'=$2 FOR UPDATE OF s`, p.UserID, task).Scan(&session)
	mustUnlessNoRows(err)
	if err == nil {
		stopped := a.stopChatTurnTx(ctx, t, p, session)
		onTransactionCommit(t, func() {
			a.finishStoppedChat(p, session, stopped)
			a.abortChatTurn(p, session, stopped.turn, stopped.generation)
		})
	}
}
