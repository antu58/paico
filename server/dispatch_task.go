package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
)

// The exit status only establishes communication. For legacy one-shot work
// accept an explicit final verdict, never an example introduced by a colon.
// A measurement must match a single requested action, and either name its
// subject or be confirmed verbatim by the owning Pai. Otherwise await its decision.
const dispatchUnmet = `(c.status='failed' OR c.to_kind='device' AND c.status='done' AND NOT EXISTS(
 SELECT FROM workers w WHERE (w.user_id,w.id)=(c.user_id,c.id) AND w.status='succeeded'
 AND (w.log_summary ~* '^\s*(succeeded|delivered|pass)\s*$'
   OR w.log_summary ~* '(^|[，、。；,;]|[^:：\s][ \t]*\r?\n)[ \t*_]*(本次|本轮|最终)?((交付|任务)已?完成|已交付|验收通过|已修复|task completed|pass / go)[\s*_。.!！]*$'
   OR EXISTS(
     SELECT FROM regexp_match(w.task,'^\s*(?:请\s*)?(核对|核算|统计|测量|查询|计算|清点)([^，,。、；;并再且\n]+)(?:并(?:给出|返回|报告)(?:数[字值]|结果))?。?$') goal,
                 regexp_match(w.log_summary,'^([^，,：:\n]+)[：:,，] *([^，,。\n]*[0-9][^，,。\n]*)(?:[，,]([^，,。\n]+))?。?$') result
     WHERE result[1]=goal[1]||goal[2] AND result[3]=goal[1]||'完成'
        OR result[1]=goal[1]||'结果' AND result[3] IS NULL AND EXISTS(
          SELECT FROM task_cards r WHERE (r.user_id,r.reply_to_card_id,r.to_bot_id)=(w.user_id,w.id,w.bot_id)
          AND r.kind='receipt' AND r.status='done' AND rtrim(r.result_summary,'。')='已'||goal[1]||'，'||result[2])))))`

// Only the dispatch that created the task can opt its generation in. An
// explicit takeover is permanent for that generation. A claimed wait no longer
// has a private condition, but its turn still owns the session.
// Only a later successful retry can supersede a failed run. Parallel
// success, an interrupted receipt or a partial stop needs the Pai's decision.
const dispatchReady = `i.status='doing'
 AND EXISTS(SELECT FROM task_events e JOIN workers w ON (w.user_id,w.id,w.task_id,w.task_epoch)=(e.user_id,e.activity_id,e.task_id,e.epoch)
   WHERE (e.user_id,e.task_id,e.epoch)=(i.user_id,i.id,i.epoch) AND e.event_type='dispatch.auto' AND w.bot_id=i.bot_id)
 AND NOT EXISTS(SELECT FROM bot_sessions s WHERE s.user_id=i.user_id AND s.id=i.session_id AND s.active_turn_id=i.source_turn_id)
 AND NOT EXISTS(SELECT FROM task_cards c WHERE (c.user_id,c.task_id,c.task_epoch)=(i.user_id,i.id,i.epoch) AND c.status IN ` + cardActive + `)
 AND NOT EXISTS(SELECT FROM workers w WHERE (w.user_id,w.task_id,w.task_epoch)=(i.user_id,i.id,i.epoch) AND w.status IN ` + collaborationActive + `)
 AND NOT EXISTS(SELECT FROM task_cards c WHERE (c.user_id,c.task_id,c.task_epoch)=(i.user_id,i.id,i.epoch)
   AND (` + dispatchUnmet + `
     AND (c.to_kind<>'device' OR NOT EXISTS(SELECT FROM task_cards d
        WHERE (d.user_id,d.task_id,d.task_epoch)=(i.user_id,i.id,i.epoch)
        AND d.to_kind='device' AND d.status='done' AND d.created_seq>c.created_seq AND d.created_at>=c.completed_at))
     OR c.status='canceled' AND EXISTS(SELECT FROM task_cards d
        WHERE (d.user_id,d.task_id,d.task_epoch)=(i.user_id,i.id,i.epoch) AND d.to_kind='device' AND d.status='done')))
 AND NOT EXISTS(SELECT FROM decisions d WHERE (d.user_id,d.task_id,d.task_epoch)=(i.user_id,i.id,i.epoch) AND d.status='pending')
 AND NOT EXISTS(SELECT FROM scheduled_tasks s WHERE (s.user_id,s.task_id)=(i.user_id,i.id) AND (s.enabled OR s.running_at IS NOT NULL))
 AND NOT EXISTS(SELECT FROM task_events e WHERE (e.user_id,e.task_id,e.epoch)=(i.user_id,i.id,i.epoch)
   AND (e.event_type='dispatch.managed' OR e.event_type='wait.pending' AND e.evidence_ref<>''))`

// Interrupted turns and trigger-driven cancellations may leave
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

func settleDispatch(ctx context.Context, t *sql.Tx, user, task string) {
	if task == "" {
		return
	}
	exec(ctx, t, `WITH ready AS (
SELECT i.epoch,r.status,r.reason FROM items i LEFT JOIN LATERAL (
 SELECT c.status,coalesce(nullif(c.result_summary,''),c.status) AS reason FROM task_cards c
 WHERE (c.user_id,c.task_id,c.task_epoch)=(i.user_id,i.id,i.epoch) AND c.to_kind='device'
 ORDER BY c.created_seq DESC LIMIT 1
 ) r ON true WHERE i.user_id=$1 AND i.id=$2 AND `+dispatchReady+` FOR UPDATE OF i)
 UPDATE items i SET status=CASE WHEN r.status='canceled' THEN 'canceled' ELSE 'done' END,
 summary=CASE WHEN r.status='done' AND EXISTS(SELECT FROM task_cards c WHERE (c.user_id,c.task_id,c.task_epoch)=(i.user_id,i.id,i.epoch) AND `+dispatchUnmet+`)
         THEN `+cardPreview("r.reason")+` ELSE i.summary END,
 cancel_reason=CASE WHEN r.status='canceled' THEN r.reason ELSE '' END
 FROM ready r WHERE i.user_id=$1 AND i.id=$2 AND i.epoch=r.epoch`, user, task)
}
