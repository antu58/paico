package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Only the closing turn may announce a one-shot schedule or a task with
// acceptance criteria. A failed delivery on such a task needs attention too.
const importantOutput = `SELECT FROM task_events e JOIN items i ON (i.user_id,i.id,i.epoch)=(e.user_id,e.task_id,e.epoch)
 JOIN bot_sessions s ON (s.user_id,s.id,s.bot_id)=(i.user_id,i.session_id,i.bot_id)
 WHERE e.user_id=$1 AND i.session_id=$2 AND e.evidence_ref='turn:'||$3 AND e.event_type='task.done'
 AND e.actor_kind='pai' AND e.actor_id=i.bot_id AND i.status='done'
 AND (btrim(i.done_means)<>'' OR EXISTS(SELECT FROM scheduled_tasks r
 WHERE r.user_id=i.user_id AND r.task_id=i.id AND r.schedule_kind='once'))
 UNION ALL SELECT FROM task_cards c JOIN task_cards src ON (src.user_id,src.id)=(c.user_id,c.reply_to_card_id)
 JOIN items i ON (i.user_id,i.id,i.epoch)=(src.user_id,src.task_id,src.task_epoch)
 WHERE c.user_id=$1 AND c.target_session_id=$2 AND c.turn_id=$3 AND c.kind='receipt'
 AND (i.session_id,i.bot_id)=(c.target_session_id,c.to_bot_id) AND c.origin='owner_workbench'
 AND src.status='failed' AND i.status='doing' AND btrim(i.done_means)<>''`

// Consume only inside the transaction inserting the visible message. Keep
// tool data out of the owner's instruction and never rewrite an earlier reply.
func takeOutputs(ctx context.Context, t *sql.Tx, user, session string) (key, turn, body string) {
	err := t.QueryRowContext(ctx, `WITH batch AS (DELETE FROM pending_outputs WHERE user_id=$1 AND session_id=$2 RETURNING *)
 SELECT (array_agg(id ORDER BY created_at,id))[1],(array_agg(turn_id ORDER BY created_at,id))[1],
 string_agg(body,E'\n\n' ORDER BY created_at,id) FROM batch HAVING count(*)>0`, user, session).Scan(&key, &turn, &body)
	mustUnlessNoRows(err)
	return
}

const dueOutputs = ` FROM pending_outputs o JOIN bot_sessions s ON (s.user_id,s.id)=(o.user_id,o.session_id)
 WHERE s.active_turn_id IS NULL AND s.deleting_at IS NULL AND o.created_at<=$1::timestamptz-interval '800 milliseconds'
 AND NOT EXISTS(SELECT FROM session_messages m WHERE m.session_id=s.id AND ` + foregroundRunnable + `)
 AND (o.created_at<=$1::timestamptz-interval '45 seconds' OR NOT EXISTS(SELECT FROM notification_views v
 WHERE v.user_id=o.user_id AND v.visible_session_id=s.id AND least(v.typing_until,v.valid_until,v.connected_until)>$1 AND v.typing_until IS NOT NULL))`

func (d *collaborationDispatcher) releaseOutputs(ctx context.Context, now time.Time) {
	var ready []struct{ User, Session string }
	must(json.Unmarshal(many(ctx, d.app.db, `SELECT DISTINCT o.user_id AS "User",o.session_id AS "Session"`+dueOutputs+" LIMIT 32", now), &ready))
	for _, r := range ready {
		tx(ctx, d.app.db, func(t *sql.Tx) {
			userLock(ctx, t, r.User)
			if !exists(ctx, t, "SELECT"+dueOutputs+" AND o.user_id=$2 AND o.session_id=$3 FOR UPDATE OF s", now, r.User, r.Session) {
				return
			}
			key, turn, body := takeOutputs(ctx, t, r.User, r.Session)
			changed(ctx, t, `INSERT INTO session_messages(id,session_id,turn_id,role,content,created_at) VALUES($1,$2,$3,'assistant',$4,clock_timestamp())`, key, r.Session, turn, body)
			changed(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,last_message_preview=$2,last_message_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1`, r.Session, textPreview(body, 160))
		})
	}
}
