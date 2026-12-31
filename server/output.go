package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// Only short, standalone successes can be covered by a direct answer.
// The receipt anchor identifies the offered result across retries.
const pendingReceipts = `SELECT m.id,c.from_kind AS source,i.code AS task,c.description AS body
 FROM ` + deliveryCards + ` c JOIN task_cards src ON (src.user_id,src.id)=(c.user_id,c.reply_to_card_id)
 JOIN session_messages m ON (m.session_id,m.id)=(c.delivery_session_id,c.origin_message_id)
 JOIN items i ON (i.user_id,i.id,i.epoch,i.bot_id,i.session_id)=(c.user_id,c.task_id,c.task_epoch,$2,$3)
 WHERE c.user_id=$1 AND c.to_bot_id=$2 AND c.delivery_session_id=$3 AND c.kind='receipt'
 AND c.status='pending' AND c.available_at<=now() AND c.created_at>=now()-interval '45 seconds'
 AND c.from_kind IN ('device','pai') AND c.origin='owner_workbench' AND c.grant_ref IS NULL
 AND c.parent_id IS NULL AND c.attachments='[]' AND src.status='done' AND i.status='doing'
 AND btrim(i.done_means)='' AND c.description=src.result_summary AND btrim(c.description)<>''
 AND length(c.description)<=320 AND NOT (m.queue_input ? 'reported_by') ORDER BY c.created_seq LIMIT 8`

// Only the same generation's closing owner exchange is evidence for a
// continuation. It never acknowledges a receipt or grants permission.
const receiptForeground = `SELECT i.epoch,i.status,m.id,m.content,m.queue_input->'full_text',
 jsonb_build_array(e.seq,e.xmin::text,origin.id,origin.xmin::text,m.xmin::text)::text
 FROM task_cards c JOIN items i ON (i.user_id,i.id,i.epoch)=(c.user_id,c.task_id,c.task_epoch)
 JOIN session_messages anchor ON (anchor.session_id,anchor.id)=(i.session_id,c.origin_message_id)
 JOIN task_events e ON (e.user_id,e.task_id,e.epoch)=(i.user_id,i.id,i.epoch)
 JOIN session_messages origin ON origin.session_id=i.session_id AND e.evidence_ref='turn:'||origin.turn_id
 JOIN session_messages m ON (m.session_id,m.turn_id,m.reply_to_message_id)=(origin.session_id,origin.turn_id,origin.id)
 WHERE (c.user_id,c.id,c.to_bot_id,c.target_session_id,i.bot_id,i.session_id)=($1,$2,$3,$4,$3,$4)
 AND c.kind='receipt' AND c.origin='owner_workbench' AND c.grant_ref IS NULL AND c.parent_id IS NULL
 AND c.turn_id=$5 AND c.task_id=$6 AND NOT anchor.queue_input ? 'reported_by' AND i.status='done'
 AND e.event_type='task.done' AND e.actor_kind='pai' AND e.actor_id=i.bot_id
 AND ` + ownerHistorySource + ` AND ` + historyMessage + `
 AND m.role='assistant' AND NOT m.queue_input ? 'device_handoff' AND btrim(m.content)<>''
 ORDER BY m.position DESC LIMIT 1`

// The proof identifies the exact input, answer and closing event, plus
// the connection that supplied any original. A write-queue recheck must
// never fetch a file under the delivery lock or substitute a newer answer.
type closingProof struct {
	epoch                int
	id, status, revision string
	source               *nodeConn
}

func (a *app) closingReply(ctx context.Context, c *collaborationJob, load bool) (proof closingProof, answer string) {
	var raw []byte
	err := a.db.QueryRowContext(ctx, receiptForeground, c.User, c.ID, c.Bot, c.Session, c.Turn, c.Task).Scan(&proof.epoch, &proof.status, &proof.id, &answer, &raw, &proof.revision)
	mustUnlessNoRows(err)
	if err != nil || len(raw) == 0 {
		return proof, answer
	}
	// The inline opening is not a replacement for an unavailable original.
	var src fullText
	if json.Unmarshal(raw, &src) != nil || src.Session != c.Session || src.Bot != c.Bot {
		return closingProof{}, ""
	}
	defer func() {
		switch e := recover().(type) {
		case nil:
		case apiError, devicePaused:
			proof, answer = closingProof{}, ""
		default:
			panic(e)
		}
	}()
	proof.source = a.fullTextHost(ctx, c.Actor, src)
	if proof.source.paused.Load() {
		return closingProof{}, ""
	}
	if load {
		return proof, src.read(ctx, c.Actor, proof.source)
	}
	return proof, ""
}

const importantTask = `(btrim(i.done_means)<>'' OR EXISTS(SELECT FROM scheduled_tasks r
 WHERE r.user_id=i.user_id AND r.task_id=i.id AND r.schedule_kind='once'))`

const importantBlock = `j.kind='receipt' AND j.origin IN ('owner_workbench','schedule') AND j.grant_ref IS NULL
 AND EXISTS(SELECT FROM task_cards src JOIN items i ON (i.user_id,i.id,i.epoch)=(src.user_id,src.task_id,src.task_epoch)
 WHERE (src.user_id,src.id)=(j.user_id,j.reply_to_card_id) AND src.status='failed'
 AND (i.session_id,i.bot_id)=(j.delivery_session_id,j.to_bot_id) AND i.status IN ` + taskInProgress + ` AND ` + importantTask + `)`

// Only the closing turn may announce a one-shot schedule or a task with
// acceptance criteria. A failed delivery on such a task needs attention too.
const importantCompletion = `SELECT FROM task_events e JOIN items i ON (i.user_id,i.id,i.epoch)=(e.user_id,e.task_id,e.epoch)
 JOIN bot_sessions s ON (s.user_id,s.id,s.bot_id)=(i.user_id,i.session_id,i.bot_id)
 WHERE e.user_id=$3 AND i.session_id=$1 AND e.evidence_ref='turn:'||$2 AND e.event_type='task.done'
 AND e.actor_kind='pai' AND e.actor_id=i.bot_id AND i.status='done'
 AND ` + importantTask

const importantOutput = importantCompletion + `
 UNION ALL SELECT FROM ` + deliveryCards + ` j WHERE j.user_id=$3 AND j.delivery_session_id=$1 AND j.turn_id=$2 AND (` + importantBlock + ` OR ` + periodicReport + `)`

// Consume only inside the transaction inserting the visible message. Keep
// tool data out of the owner's instruction and never rewrite an earlier reply.
func takeOutputs(ctx context.Context, t *sql.Tx, user, session, foreground string) (key, turn, body string, refs resultRefs) {
	var raw []byte
	err := t.QueryRowContext(ctx, `WITH batch AS (DELETE FROM pending_outputs WHERE user_id=$1 AND session_id=$2 RETURNING *)
 SELECT (array_agg(id ORDER BY created_at,id))[1],(array_agg(turn_id ORDER BY created_at,id))[1],
 concat_ws(E'\n\n',nullif($3::text,''),string_agg(nullif(body,''),E'\n\n' ORDER BY created_at,id)),
 (`+resultCards+`(SELECT jsonb_object_agg(ref.key,ref.value ORDER BY o.created_at,o.id) FROM batch o
 JOIN `+deliveryCards+` c ON c.user_id=o.user_id AND c.delivery_session_id=o.session_id AND c.turn_id=o.turn_id
 JOIN session_messages origin ON origin.id=c.origin_message_id `+unreportedResults+`
 AND c.origin='owner_workbench' AND c.grant_ref IS NULL)`+liveResults+`)
 FROM batch HAVING count(*)>0`, user, session, foreground).Scan(&key, &turn, &body, &raw)
	if raw != nil {
		var cards []resourceCard
		must(json.Unmarshal(raw, &cards))
		body, refs = linkedReply(body, cards), cardRefs(cards)
	}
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
			key, turn, body, refs := takeOutputs(ctx, t, r.User, r.Session, "")
			if body == "" {
				return
			}
			body, refs = d.app.linkPublished(ctx, t, r.User, r.Session, body, refs)
			changed(ctx, t, `INSERT INTO session_messages(id,session_id,turn_id,role,content,created_at,queue_input) VALUES($1,$2,$3,'assistant',$4,clock_timestamp(),jsonb_strip_nulls(jsonb_build_object('resource_refs',$5::jsonb)))`, key, r.Session, turn, body, string(mustJSON(refs)))
			changed(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,last_message_preview=$2,last_message_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1`, r.Session, textPreview(body, 160))
		})
	}
}
