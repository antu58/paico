package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"regexp"
	"strings"
	"time"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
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

// Match visible text, not incidental digits in a link destination, a larger
// number, or a generated resource ID. Code examples are not illustrations.
func receiptEvidence(answer string) (string, bool) {
	raw := []byte(answer)
	var plain strings.Builder
	var illustrated bool
	doc := goldmark.DefaultParser().Parse(text.NewReader(raw))
	must(ast.Walk(doc, func(n ast.Node, enter bool) (ast.WalkStatus, error) {
		if enter {
			switch v := n.(type) {
			case *ast.Image:
				illustrated = illustrated || len(v.Destination) > 0
				return ast.WalkSkipChildren, nil
			case *ast.CodeSpan:
				return ast.WalkSkipChildren, nil
			case *ast.Text:
				plain.Write(v.Segment.Value(raw))
				plain.WriteByte(' ')
			}
		}
		return ast.WalkContinue, nil
	}))
	return plain.String(), illustrated
}

// A close alone is not delivery. Only receipts queued before this Pai's
// same-epoch close can be covered. A single illustrated delivery is unambiguous;
// otherwise require the result itself or the explicit per-anchor acknowledgment.
func (reply chatModelReply) acknowledgeReceipts(ctx context.Context, t *sql.Tx, user, session, turn, replyID string) {
	anchors := reply.reported
	if anchors == nil {
		var queued []struct {
			ID, Result   string
			Only, Unique bool
		}
		must(json.Unmarshal(many(ctx, t, `WITH closed AS (
 SELECT i.id,i.epoch,i.bot_id,e.seq FROM task_events e
 JOIN items i ON (i.user_id,i.id,i.epoch)=(e.user_id,e.task_id,e.epoch)
 JOIN session_messages origin ON origin.session_id=i.session_id AND origin.turn_id=$3
 WHERE e.user_id=$1 AND i.session_id=$2 AND e.evidence_ref='turn:'||$3 AND e.event_type='task.done'
 AND e.actor_kind='pai' AND e.actor_id=i.bot_id AND i.status='done' AND `+ownerHistorySource+`)
 SELECT c.origin_message_id AS id,btrim(src.result_summary) AS result,(SELECT count(*)=1 FROM closed) AS only,
 count(*) OVER (PARTITION BY btrim(src.result_summary))=1 AS unique
 FROM closed i JOIN task_cards c ON (c.user_id,c.task_id,c.task_epoch,c.to_bot_id,c.target_session_id)=($1,i.id,i.epoch,i.bot_id,$2)
 JOIN task_cards src ON (src.user_id,src.id)=(c.user_id,c.reply_to_card_id)
 JOIN task_events q ON (q.user_id,q.task_id,q.epoch,q.activity_id)=(c.user_id,c.task_id,c.task_epoch,c.id)
 WHERE c.kind='receipt' AND c.status='pending' AND c.from_kind IN ('pai','device') AND c.parent_id IS NULL
 AND c.origin='owner_workbench' AND c.grant_ref IS NULL AND src.status='done'
 AND q.event_type='receipt.pending' AND q.seq<i.seq`, user, session, turn), &queued))
		if len(queued) == 0 {
			return
		}
		plain, illustrated := receiptEvidence(reply.Text)
		// A chart can carry the whole result. A relink or a concurrent
		// pending output is not work authored by the closing turn.
		if len(queued) == 1 && queued[0].Only && !illustrated && len(reply.resources) != 0 {
			illustrated = exists(ctx, t, `SELECT FROM session_messages sent
 CROSS JOIN LATERAL jsonb_each_text(sent.queue_input->'resource_refs') ref
 JOIN session_messages work ON work.id=ref.key AND work.session_id=$1
 WHERE sent.session_id=$1 AND sent.id=$2 AND work.queue_input->>'activity_turn_id'=$3
 AND work.queue_input#>>'{resource_card,rev}'=ref.value`, session, replyID, turn)
		}
		for _, r := range queued {
			result := strings.TrimSpace(r.Result)
			covered := len(queued) == 1 && r.Only && illustrated
			if !covered && r.Unique && result != "" && strings.Contains(plain, result) {
				covered, _ = regexp.MatchString("(^|[^[:alnum:]])"+regexp.QuoteMeta(result)+"($|[^[:alnum:]])", plain)
			}
			if covered {
				anchors = append(anchors, r.ID)
			}
		}
	}
	for _, anchor := range anchors {
		exec(ctx, t, `UPDATE session_messages SET queue_input=queue_input||jsonb_build_object('reported_by',$3::text)
 WHERE session_id=$1 AND id=$2 AND NOT queue_input ? 'reported_by'`, session, anchor, replyID)
	}
}

const deliveredBeforeWake = `SELECT FROM task_cards c
 JOIN session_messages m ON (m.session_id,m.id)=(c.target_session_id,c.origin_message_id)
 JOIN items i ON (i.user_id,i.id,i.epoch)=(c.user_id,c.task_id,c.task_epoch)
 WHERE (c.user_id,c.id,i.bot_id,i.session_id)=($1,$2,$3,$4) AND i.status='done' AND m.queue_input ? 'reported_by'`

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
