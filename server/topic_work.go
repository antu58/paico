package main

import (
	"context"
	"database/sql"
	"encoding/json"
)

// The dispatch message, not the last touched task or a title match, binds
// a split to its exchange. Recheck the task generation and every active edge
// under userLock. A pending receipt can have won the race with confirmation.
func moveTopicWork(ctx context.Context, t *sql.Tx, user, bot, main, proposal, topic string) {
	var jobs []struct{ Worker, Turn string }
	var raw []byte
	must(t.QueryRowContext(ctx, `WITH related AS (
 SELECT w.id AS worker,i.id AS task,i.epoch,m.queue_input->>'activity_turn_id' AS turn,
        m.queue_input->>'activity_turn_id'=p.queue_input->>'activity_turn_id' AS current_turn
 FROM session_messages p JOIN workers w ON w.user_id=$1 AND w.bot_id=$2 AND w.session_id=p.session_id
 JOIN items i ON (i.user_id,i.id,i.epoch,i.bot_id,i.session_id)=(w.user_id,w.task_id,w.task_epoch,w.bot_id,w.session_id)
 JOIN task_cards c ON (c.user_id,c.id,c.origin_session_id)=(w.user_id,w.id,w.session_id)
 JOIN session_messages m ON (m.session_id,m.id)=(w.session_id,w.message_id)
 WHERE p.session_id=$3 AND p.id=$4 AND i.status IN `+taskInProgress+` AND c.origin='owner_workbench'
 AND c.parent_id IS NULL AND c.grant_ref IS NULL AND m.queue_input ? 'device_dispatch' AND m.position<p.position
 AND m.queue_input->>'activity_turn_id' IN (p.queue_input->>'activity_turn_id',p.queue_input->>'previous_turn')
 AND (w.status IN ('queued','running') OR EXISTS(SELECT FROM task_cards r
    WHERE r.user_id=w.user_id AND r.reply_to_card_id=w.id AND r.status='pending'))
), moved AS (
 UPDATE items i SET session_id=$5 WHERE i.user_id=$1 AND (i.id,i.epoch) IN
  (SELECT task,epoch FROM related WHERE current_turn=(SELECT bool_or(current_turn) FROM related))
 AND NOT EXISTS(SELECT FROM task_cards k WHERE (k.user_id,k.task_id,k.task_epoch)=(i.user_id,i.id,i.epoch)
   AND k.status IN ('pending','running') AND NOT (
    k.to_kind='device' AND k.id IN (SELECT worker FROM related)
    OR k.kind='receipt' AND k.status='pending' AND k.reply_to_card_id IN (SELECT worker FROM related)))
 RETURNING id
) SELECT coalesce(json_agg(json_build_object('worker',worker,'turn',turn)),'[]') FROM related JOIN moved ON id=task`, user, bot, main, proposal, topic).Scan(&raw))
	must(json.Unmarshal(raw, &jobs))
	for _, j := range jobs {
		// Keep the original anchor for history and peer grouping. The new
		// timeline links the same card; there is no new execution or grant.
		anchor := id()
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at) VALUES($1,$2,'assistant','',jsonb_build_object('card_id',$3::text,'device_dispatch',true,'activity_turn_id',$4::text),clock_timestamp())`, anchor, topic, j.Worker, j.Turn)
		changed(ctx, t, "UPDATE workers SET session_id=$3,message_id=$4 WHERE user_id=$1 AND id=$2", user, j.Worker, topic, anchor)
		exec(ctx, t, "UPDATE task_reports SET session_id=$3 WHERE user_id=$1 AND worker_id=$2 AND session_id=$4", user, j.Worker, topic, main)
		placeDeviceReceipt(ctx, t, user, j.Worker, topic)
	}
}

// card_result creates an empty anchor in the original chat. Insert that same
// unpublished anchor in the delivery session to allocate its local position.
func placeDeviceReceipt(ctx context.Context, t *sql.Tx, user, worker, session string) {
	exec(ctx, t, `WITH moved AS (
 DELETE FROM session_messages m USING task_cards r WHERE r.user_id=$1 AND r.reply_to_card_id=$2
 AND r.status='pending' AND r.from_kind='device' AND r.origin='owner_workbench' AND r.parent_id IS NULL AND r.grant_ref IS NULL
 AND (m.session_id,m.id)=(r.target_session_id,r.origin_message_id) AND m.session_id<>$3 AND m.role='assistant' AND m.content=''
 RETURNING m.id,m.created_at,m.queue_input)
 INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input)
 SELECT id,$3,'assistant','',created_at,queue_input FROM moved`, user, worker, session)
}
