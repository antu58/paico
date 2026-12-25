package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
)

// Only the dispatch that created the task can opt its generation in. A
// claimed wait no longer has a pending event, but still owns the session.
const dispatchReady = `i.status='doing'
 AND EXISTS(SELECT FROM task_events e JOIN workers w ON (w.user_id,w.id,w.task_id,w.task_epoch)=(e.user_id,e.activity_id,e.task_id,e.epoch)
   WHERE (e.user_id,e.task_id,e.epoch)=(i.user_id,i.id,i.epoch) AND e.event_type='dispatch.auto' AND w.bot_id=i.bot_id)
 AND NOT EXISTS(SELECT FROM bot_sessions s WHERE s.user_id=i.user_id AND s.id=i.session_id AND s.active_turn_id=i.source_turn_id)
 AND NOT EXISTS(SELECT FROM task_cards c WHERE (c.user_id,c.task_id,c.task_epoch)=(i.user_id,i.id,i.epoch) AND c.status IN ` + cardActive + `)
 AND NOT EXISTS(SELECT FROM workers w WHERE (w.user_id,w.task_id,w.task_epoch)=(i.user_id,i.id,i.epoch) AND w.status IN ` + collaborationActive + `)
 AND NOT EXISTS(SELECT FROM decisions d WHERE (d.user_id,d.task_id,d.task_epoch)=(i.user_id,i.id,i.epoch) AND d.status='pending')
 AND NOT EXISTS(SELECT FROM scheduled_tasks s WHERE (s.user_id,s.task_id)=(i.user_id,i.id) AND (s.enabled OR s.running_at IS NOT NULL))
 AND NOT EXISTS(SELECT FROM task_events e WHERE (e.user_id,e.task_id,e.epoch)=(i.user_id,i.id,i.epoch)
   AND (e.event_type='wait.pending' OR (` + liveReview + `)))
 AND NOT EXISTS(SELECT FROM task_events l WHERE (l.user_id,l.task_id,l.epoch)=(i.user_id,i.id,i.epoch) AND ` + leaseEnd + `>clock_timestamp())`

// Lease expiry, interrupted turns and trigger-driven cancellations may leave
// no final callback. Recheck the same predicate under the account lock.
func (a *app) recoverDispatchTasks(ctx context.Context) {
	defer func() {
		if recover() != nil {
			log.Print("dispatch settlement deferred")
		}
	}()
	var batch []struct{ User, Task string }
	must(json.Unmarshal(many(ctx, a.db, `SELECT i.user_id AS "User",i.id AS "Task" FROM items i WHERE `+dispatchReady+` LIMIT 32`), &batch))
	for _, job := range batch {
		tx(ctx, a.db, func(t *sql.Tx) {
			if exists(ctx, t, "SELECT WHERE pg_try_advisory_xact_lock(hashtextextended($1,1))", job.User) {
				settleDispatch(ctx, t, job.User, job.Task)
			}
		})
	}
}

// The device edge carries the bounded, redacted execution result. A successful
// receipt cannot erase an earlier failure, nor can cancellation imply success.
func settleDispatch(ctx context.Context, t *sql.Tx, user, task string) {
	if task == "" {
		return
	}
	exec(ctx, t, `WITH ready AS (
 SELECT i.epoch,(SELECT coalesce(CASE WHEN c.to_kind='device' THEN nullif(c.result_summary,'') END,c.status) FROM task_cards c
   WHERE (c.user_id,c.task_id,c.task_epoch)=(i.user_id,i.id,i.epoch) AND c.status IN ('failed','canceled')
   ORDER BY (c.status='failed') DESC, (c.to_kind='device') DESC,c.created_seq LIMIT 1) AS failure
 FROM items i WHERE i.user_id=$1 AND i.id=$2 AND `+dispatchReady+` FOR UPDATE)
 UPDATE items i SET status=CASE WHEN r.failure IS NULL THEN 'done' ELSE 'canceled' END,cancel_reason=coalesce(r.failure,'')
 FROM ready r WHERE i.user_id=$1 AND i.id=$2 AND i.epoch=r.epoch`, user, task)
}
