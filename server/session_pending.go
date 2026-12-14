package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
)

const activeWorkersError = "ACTIVE_WORKERS_EXIST: 仍有任务正在执行，请等待完成或停止后再删除"

// The message is the decision record: its primary key is the activity ID,
// card_status is the sole outcome, decision_payload is private to Core.
// A standalone owner request gets its own explicit task, never a task inferred
// from the number of open items in a conversation or turn.
func (a *app) decisionTask(ctx context.Context, t *sql.Tx, call callContext, title string, card map[string]any) string {
	if call.TaskID != "" && exists(ctx, t, `SELECT FROM items WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND session_id=$4 AND status IN `+taskInProgress, call.Actor.UserID, call.TaskID, call.Bot, call.Session) {
		return call.TaskID
	}
	card["decision_only"] = true
	return a.insertTask(ctx, t, call.Actor.UserID, "", call.Bot, call.Session, "doing", input{"title": mustJSON(title)})
}

func insertDecision(ctx context.Context, t *sql.Tx, user, session, turn, task, activity, content string, card map[string]any, payload any, route any) json.RawMessage {
	card["task_id"], card["activity_id"] = task, activity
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
	exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,turn_id,content,question_card,decision_payload,execution_route,reply_to_message_id,created_at)
	 VALUES($1,$2,'assistant',nullif($3,''),$4,$5,$6,$7,(SELECT id FROM session_messages WHERE session_id=$2 AND role='user' AND turn_id=$3 LIMIT 1),clock_timestamp())`, activity, session, turn, content, string(mustJSON(card)), body, execution)
	decisionChanged(ctx, t, user, session, activity)
	if execution != nil {
		return json.RawMessage(execution.(string))
	}
	return mustJSON(card)
}

// Lock the exact payload and session in the transaction that applies it.
func lockProposal(ctx context.Context, t *sql.Tx, user, session, kind string, i input, dest any) {
	var raw []byte
	err := t.QueryRowContext(ctx, `SELECT m.decision_payload FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
	 WHERE s.user_id=$1 AND s.id=$2 AND s.active_turn_id IS NULL AND s.deleting_at IS NULL
	 AND m.id=$3 AND m.question_card->>'task_id'=$4 AND m.question_card->>'kind'=$5
	 AND m.card_status IS NULL AND m.decision_payload IS NOT NULL FOR UPDATE OF s,m`, user, session, safeID(i.str("activity_id")), safeID(i.str("task_id")), kind).Scan(&raw)
	require(err != sql.ErrNoRows, 409, "decision no longer active")
	must(err)
	if dest != nil {
		must(json.Unmarshal(raw, dest))
	}
}

func settleDecision(ctx context.Context, t *sql.Tx, user, session, activity, status string) {
	changed(ctx, t, `UPDATE session_messages SET card_status=$3,decision_payload=NULL WHERE session_id=$1 AND id=$2 AND card_status IS NULL`, session, activity, status)
	decisionChanged(ctx, t, user, session, activity)
}

func decisionChanged(ctx context.Context, t *sql.Tx, user, session, activity string) {
	var task, kind, status string
	var standalone bool
	must(t.QueryRowContext(ctx, `SELECT question_card->>'task_id',question_card->>'kind',coalesce(card_status,'needs-you'),coalesce(question_card->>'decision_only'='true',false)
	 FROM session_messages WHERE session_id=$1 AND id=$2`, session, activity).Scan(&task, &kind, &status, &standalone))
	// Only a decision-owned task may close here. A dispatched execution or
	// replacement route retains its task; a parent task is never auto-closed.
	closeTask := standalone && status != "needs-you" && (kind != "execution-route" || status == "canceled")
	if closeTask {
		outcome := "canceled"
		if status == "confirmed" || status == "allowed" {
			outcome = "done"
		}
		exec(ctx, t, `UPDATE items SET status=$3 WHERE user_id=$1 AND id=$2 AND status='doing'
		 AND NOT EXISTS(SELECT FROM workers WHERE user_id=$1 AND task_id=$2)
		 AND NOT EXISTS(SELECT FROM bot_collaborations WHERE user_id=$1 AND task_id=$2)
		 AND NOT EXISTS(SELECT FROM session_messages WHERE question_card->>'task_id'=$2 AND card_status IS NULL AND question_card->>'kind'<>'bot-collaboration')`, user, task, outcome)
	} else if !standalone && kind != "worker-decision" {
		exec(ctx, t, `UPDATE items SET updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2`, user, task)
	}
	exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
	 VALUES('question.updated',$1,'session',$2,jsonb_build_object('task_id',$3::text,'activity_id',$4::text,'status',$5::text))`, user, session, task, activity, status)
	if kind != "worker-decision" {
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
		settleDecision(ctx, t, p.UserID, session, i.str("activity_id"), "canceled")
		changed(ctx, t, "UPDATE bot_sessions SET unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, session, content)
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), session, content)
	})
	jsonOut(w, 200, map[string]any{"session_id": session, "text": content, "canceled": true})
}
