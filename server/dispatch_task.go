package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
)

// Only a fully canceled automatic dispatch can cancel its task. Delivery
// proves communication, never completion of the task's business objective.
const dispatchCanceled = `i.status='doing'
 AND EXISTS(SELECT FROM task_events e JOIN workers w ON (w.user_id,w.id,w.task_id,w.task_epoch)=(e.user_id,e.activity_id,e.task_id,e.epoch)
   WHERE (e.user_id,e.task_id,e.epoch)=(i.user_id,i.id,i.epoch) AND e.event_type='dispatch.auto' AND w.bot_id=i.bot_id AND w.status='canceled')
 AND NOT EXISTS(SELECT FROM bot_sessions s WHERE s.user_id=i.user_id AND s.id=i.session_id AND s.active_turn_id=i.source_turn_id)
 AND NOT EXISTS(SELECT FROM task_cards c WHERE (c.user_id,c.task_id,c.task_epoch)=(i.user_id,i.id,i.epoch)
   AND (c.status IN ` + cardActive + ` OR c.status='failed' OR c.to_kind='device' AND c.status<>'canceled'))
 AND NOT EXISTS(SELECT FROM workers w WHERE (w.user_id,w.task_id,w.task_epoch)=(i.user_id,i.id,i.epoch) AND w.status IN ` + collaborationActive + `)
 AND NOT EXISTS(SELECT FROM decisions d WHERE (d.user_id,d.task_id,d.task_epoch)=(i.user_id,i.id,i.epoch) AND d.status='pending')
 AND NOT EXISTS(SELECT FROM scheduled_tasks s WHERE (s.user_id,s.task_id)=(i.user_id,i.id) AND (s.enabled OR s.running_at IS NOT NULL))
 AND NOT EXISTS(SELECT FROM task_events e WHERE (e.user_id,e.task_id,e.epoch)=(i.user_id,i.id,i.epoch)
   AND (e.event_type='dispatch.managed' OR e.event_type='wait.pending' AND e.evidence_ref<>''))`

// Interrupted turns and trigger-driven cancellations may leave
// no final callback. Recheck the same predicate under the account lock.
func (a *app) recoverDispatchTasks(ctx context.Context) {
	defer func() {
		if recover() != nil {
			log.Print("dispatch cancellation deferred")
		}
	}()
	var batch []struct{ User, Task string }
	must(json.Unmarshal(many(ctx, a.db, `SELECT i.user_id AS "User",i.id AS "Task" FROM items i WHERE `+dispatchCanceled+` LIMIT 32`), &batch))
	for _, job := range batch {
		tx(ctx, a.db, func(t *sql.Tx) {
			if exists(ctx, t, "SELECT WHERE pg_try_advisory_xact_lock(hashtextextended($1,1))", job.User) {
				cancelDispatchTask(ctx, t, job.User, job.Task)
			}
		})
	}
}

func cancelDispatchTask(ctx context.Context, t *sql.Tx, user, task string) {
	if task == "" {
		return
	}
	exec(ctx, t, `UPDATE items i SET status='canceled',cancel_reason=(
 SELECT coalesce(nullif(c.result_summary,''),c.status) FROM task_cards c
 WHERE (c.user_id,c.task_id,c.task_epoch)=(i.user_id,i.id,i.epoch) AND c.to_kind='device'
 ORDER BY c.created_seq DESC LIMIT 1)
 WHERE i.user_id=$1 AND i.id=$2 AND `+dispatchCanceled, user, task)
}
