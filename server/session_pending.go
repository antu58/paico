package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
)

const activeWorkersError = "ACTIVE_WORKERS_EXIST: 仍有任务正在执行，请等待完成或停止后再删除"

// decisions owns lifecycle and immutable intent; messages project the original card.
// A standalone owner request gets its own explicit task, never a task inferred
// from the number of open items in a conversation or turn.
func (a *app) decisionTask(ctx context.Context, t *sql.Tx, call callContext, title string, card map[string]any) string {
	if call.TaskID != "" && exists(ctx, t, `SELECT FROM items WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND session_id=$4 AND status IN `+taskInProgress, call.Actor.UserID, call.TaskID, call.Bot, call.Session) {
		return call.TaskID
	}
	card["decision_only"] = true
	return a.insertTask(ctx, t, call.Actor.UserID, call.Bot, call.Session, "doing", input{"title": mustJSON(title)})
}

const publicCardStatus = `CASE d.status
 WHEN 'accepted' THEN CASE WHEN d.payload_json#>>'{card,kind}'='agent-approval' THEN 'allowed' ELSE 'confirmed' END
 WHEN 'declined' THEN coalesce(d.revocation_reason,'denied') WHEN 'expired' THEN CASE WHEN d.kind='pai-delete' AND d.result_ref='missing' THEN 'missing' ELSE 'expired' END
 WHEN 'revoked' THEN CASE WHEN d.revocation_reason='canceled' THEN 'canceled' ELSE 'expired' END END`

// answer_json stores only the label and free text. Task option labels are
// unique on the immutable original card; never infer an ID from free text.
const taskOptionID = `coalesce((SELECT o->>'id' FROM jsonb_array_elements(d.payload_json#>'{card,worker_decision,options}') o WHERE o->>'label'=d.answer_json->>'option_label' LIMIT 1),'')`

const publicQuestion = `CASE WHEN d.kind='item-decision' THEN
 (SELECT d.payload_json->'card' || jsonb_build_object('title',i.title,'description',concat_ws(E'\n',nullif(i.description,''),nullif(i.question_card->>'title',i.title),i.question_card->>'description'),
 'fields',i.question_card->'fields','version',i.version,'decision',CASE WHEN d.status='accepted' THEN i.decision END)
 FROM items i WHERE (i.user_id,i.id)=(d.user_id,d.task_id))
 WHEN d.kind='pai-delete' THEN d.payload_json->'card' || jsonb_build_object('revision',d.revision)
 WHEN d.kind='pai-create' THEN d.payload_json->'card' || jsonb_build_object('revision',d.revision,'bot_id',
   (SELECT b.id FROM bots b WHERE (b.user_id,b.id)=(d.user_id,d.result_ref) AND d.status='accepted' AND b.deleted_at IS NULL AND b.deleting_at IS NULL))
 WHEN d.answer_json IS NULL THEN d.payload_json->'card'
 WHEN d.kind='task-question' AND d.payload_json#>'{card,worker_decision,options,0}' IS NOT NULL
 THEN jsonb_set(d.payload_json->'card','{worker_decision,answer}',d.answer_json||jsonb_build_object('option_id',` + taskOptionID + `))
 ELSE jsonb_set(d.payload_json->'card','{worker_decision,answer}',d.answer_json) END`

const messageDecision = ` LEFT JOIN decisions d ON (d.user_id,d.session_id,d.id)=($1,m.session_id,m.id) `

func insertDecision(ctx context.Context, t *sql.Tx, user, session, turn, task, activity, content string, card map[string]any, payload any, route any) json.RawMessage {
	card["task_id"], card["activity_id"], card["decision_id"], card["revision"] = task, activity, activity, 1
	if turn != "" {
		card["turn_id"] = turn
	}
	var body, execution any
	if payload != nil {
		body = string(mustJSON(payload))
	}
	if route != nil {
		var fields input
		must(json.Unmarshal(mustJSON(route), &fields))
		fields["task_id"], fields["activity_id"] = mustJSON(task), mustJSON(activity)
		execution = string(mustJSON(fields))
	}
	display := string(mustJSON(card))
	// Store the private proposal separately from the public, immutable display.
	changed(ctx, t, `INSERT INTO decisions(user_id,id,task_id,task_epoch,session_id,turn_id,kind,target_kind,target_id,target_digest,payload_json,expires_at)
    SELECT $1,$2,i.id,coalesce(w.task_epoch,i.epoch),$4,nullif($5,''),coalesce($6::jsonb->>'decision_kind',$6::jsonb->>'kind'),
      coalesce($6::jsonb->>'target_kind',$6::jsonb->>'kind'),
      coalesce($6::jsonb->>'target_id',$6::jsonb#>>'{worker_decision,worker_id}',$6::jsonb->>'approval_id',$2),
      $7,jsonb_build_object('card',$6::jsonb,'proposal',$8::jsonb,'route',$9::jsonb),($6::jsonb->>'expires_at')::timestamptz
    FROM items i LEFT JOIN workers w ON (w.user_id,w.task_id,w.id)=(i.user_id,i.id,$6::jsonb#>>'{worker_decision,worker_id}')
    WHERE i.user_id=$1 AND i.id=$3`, user, activity, task, session, turn, display, digest(string(mustJSON([]any{card, payload}))), body, execution)
	exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,turn_id,content,created_at)
     VALUES($1,$2,'assistant',nullif($3,''),$4,clock_timestamp())`, activity, session, turn, content)
	decisionChanged(ctx, t, user, session, activity)
	if execution != nil {
		return json.RawMessage(execution.(string))
	}
	return mustJSON(card)
}

// Lock the exact payload and session in the transaction that applies it.
func lockProposal(ctx context.Context, t *sql.Tx, user, session, kind string, i input, dest any) {
	version := int64(1)
	if i["expected_version"] != nil {
		version = i.integer("expected_version")
	}
	var raw []byte
	err := t.QueryRowContext(ctx, `SELECT d.payload_json->'proposal' FROM decisions d JOIN bot_sessions s ON (s.user_id,s.id)=(d.user_id,d.session_id)
     JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
     WHERE d.user_id=$1 AND s.id=$2 AND s.deleting_at IS NULL
     AND s.active_turn_id IS NULL
     AND d.id=$3 AND d.task_id=$4 AND d.kind=$5 AND d.status='pending' AND d.revision=$6 AND i.status IN `+taskActive+`
     AND (d.expires_at IS NULL OR d.expires_at>clock_timestamp()) AND d.payload_json->'proposal'<>'null'::jsonb FOR UPDATE OF s,d,i`, user, session, safeID(i.str("activity_id")), safeID(i.str("task_id")), kind, version).Scan(&raw)
	require(err != sql.ErrNoRows, 409, "decision no longer active")
	must(err)
	if dest != nil {
		must(json.Unmarshal(raw, dest))
	}
}

func settleDecision(ctx context.Context, t *sql.Tx, user, session, activity, status string, answer any) {
	outcome := map[string]string{"allowed": "accepted", "confirmed": "accepted", "denied": "declined", "expired": "expired", "canceled": "revoked", "revoked": "revoked"}[status]
	require(outcome != "", 400, "invalid decision outcome")
	res, err := t.ExecContext(ctx, `UPDATE decisions d SET status=$4,answer_json=$6,revocation_reason=CASE WHEN $4='revoked' THEN $5 END,
       result_ref=CASE WHEN d.kind='task-question' AND $4='accepted' THEN replace(gen_random_uuid()::text,'-','')
        WHEN d.kind='pai-delete' AND $4='expired' AND NOT EXISTS(SELECT FROM bots target WHERE target.user_id=d.user_id AND target.id=d.target_id AND target.deleted_at IS NULL) THEN 'missing' ELSE result_ref END,
       revision=revision+1,decided_by=CASE WHEN $4 IN ('expired','revoked') THEN 'system' ELSE 'owner:'||$1 END,
       updated_at=clock_timestamp(),decided_at=clock_timestamp()
       FROM items i WHERE (d.user_id,d.session_id,d.id)=($1,$2,$3) AND d.status='pending' AND (i.user_id,i.id)=(d.user_id,d.task_id)
       AND ($4<>'accepted' OR ((d.expires_at IS NULL OR d.expires_at>clock_timestamp()) AND
        (d.kind='worker-decision' OR (i.epoch=d.task_epoch AND i.status IN `+taskActive+`))))`, user, session, activity, outcome, status, answer)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	require(n == 1, 409, "decision no longer active")
	decisionChanged(ctx, t, user, session, activity)
	if outcome == "revoked" || outcome == "expired" {
		refreshEndedCards(ctx, t, user, "id=$2 AND need_callback", activity)
	}
}

func decisionChanged(ctx context.Context, t *sql.Tx, user, session, activity string) {
	var task, kind, status string
	var standalone bool
	must(t.QueryRowContext(ctx, `SELECT d.task_id,d.payload_json#>>'{card,kind}',coalesce(`+publicCardStatus+`,'needs-you'),coalesce(d.payload_json#>>'{card,decision_only}'='true',false)
	 FROM decisions d WHERE d.user_id=$1 AND d.session_id=$2 AND d.id=$3`, user, session, activity).Scan(&task, &kind, &status, &standalone))
	// A confirmed dispatch keeps its task. Expired and canceled cards may
	// close only their own decision-only task, never the parent.
	closeTask := standalone && status != "needs-you" && !(kind == "execution-route" && status == "confirmed")
	if closeTask {
		outcome := "canceled"
		if status == "confirmed" || status == "allowed" {
			outcome = "done"
		}
		exec(ctx, t, `UPDATE items SET status=$3 WHERE user_id=$1 AND id=$2 AND status='doing'
         AND epoch=(SELECT task_epoch FROM decisions WHERE user_id=$1 AND id=$4)
		 AND NOT EXISTS(SELECT FROM workers WHERE user_id=$1 AND task_id=$2)
		 AND NOT EXISTS(SELECT FROM task_cards WHERE kind='request' AND user_id=$1 AND task_id=$2)
		 AND NOT EXISTS(SELECT FROM decisions WHERE user_id=$1 AND task_id=$2 AND status='pending')`, user, task, outcome, activity)
	} else if !standalone && kind != "worker-decision" {
		exec(ctx, t, `UPDATE items SET updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2`, user, task)
	}
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
	 SELECT 'question.updated',$1,'session',$2,jsonb_build_object('task_id',$3::text,'activity_id',$4::text,'status',$5::text,'decision_id',$4::text,'revision',d.revision,'decision_status',d.status) FROM decisions d WHERE d.user_id=$1 AND d.id=$4`, user, session, task, activity, status)
	if kind != "worker-decision" || status != "needs-you" {
		refreshSessionNeedsYou(ctx, t, user, session)
	}
}

func cancelConfirmation(i input) bool {
	return i.yes("cancel") || string(i["confirm"]) == "false" || i.str("choice") == "skip" || i.str("choice") == "cancel"
}

func (a *app) cancelSessionConfirmation(w http.ResponseWriter, r *http.Request, p actor, session, kind, content string, i input) {
	ctx := r.Context()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.chatSessionBot(ctx, t, p, session)
		lockProposal(ctx, t, p.UserID, session, kind, i, nil)
		settleDecision(ctx, t, p.UserID, session, i.str("activity_id"), "canceled", nil)
		changed(ctx, t, "UPDATE bot_sessions SET unread_count=unread_count+1,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, session, content)
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), session, content)
	})
	jsonOut(w, 200, map[string]any{"session_id": session, "text": content, "canceled": true})
}
