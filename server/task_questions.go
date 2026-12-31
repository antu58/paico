package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strconv"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

type versionConflict struct {
	field   string
	current int64
}

func checkExpected(i input, field string, current int64) {
	if raw, ok := i[field]; ok {
		var version int64
		require(json.Unmarshal(raw, &version) == nil && version > 0, 400, "invalid "+field)
		if current != version {
			panic(versionConflict{strings.TrimPrefix(field, "expected_"), current})
		}
	}
}

// Existing clients already render this question shape and post to the original
// card. Its opaque activity key is not a node job and never reaches a device.
func (a *app) askTask(ctx context.Context, t *sql.Tx, user, task, session, question string, i input) {
	activity := id()
	var choices []string
	if i["options"] != nil {
		require(json.Unmarshal(i["options"], &choices) == nil && len(choices) <= 8, 400, "invalid options")
	}
	recommended := -1
	if i["recommended"] != nil {
		argument(json.Unmarshal(i["recommended"], &recommended) == nil && recommended >= 0 && recommended < len(choices), 400, argInvalidField, "recommended: expected a zero-based index in options")
	}
	labels := map[string]bool{}
	options := []protocol.WorkerOption{}
	for n, choice := range choices {
		argument(len([]rune(choice)) <= 120 && strings.TrimSpace(choice) != "", 400, argInvalidField, "options["+strconv.Itoa(n)+"]: expected 1–120 characters")
		label := a.connectorText(strings.TrimSpace(choice), "")
		argument(label != "" && !labels[label], 400, argInvalidField, "options["+strconv.Itoa(n)+"]: duplicate or empty option")
		labels[label] = true
		options = append(options, protocol.WorkerOption{ID: "choice-" + strconv.Itoa(n), Label: label, Recommended: n == recommended})
	}
	argument(question != "", 400, argInvalidField, "description: expected question")
	argument(!overlong(question), 400, argInvalidLength, protocol.ChatTextCorrection)
	question = a.connectorText(question, "")
	var title, turn string
	must(t.QueryRowContext(ctx, `SELECT i.title,coalesce(s.active_turn_id,'') FROM items i JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
 WHERE i.user_id=$1 AND i.id=$2 AND i.session_id=$3 AND s.deleting_at IS NULL`, user, task, session).Scan(&title, &turn))
	card := map[string]any{"kind": "worker-decision", "decision_kind": "task-question", "title": title, "description": question, "target_kind": "task", "target_id": task,
		"worker_decision": map[string]any{"worker_id": activity, "question_id": activity, "kind": "decision", "title": title, "summary": question, "options": options, "allow_custom_input": true}}
	insertDecision(ctx, t, user, session, turn, task, activity, question, card, nil, nil)
	changed(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,last_message_at=clock_timestamp(),last_message_preview=$3 WHERE user_id=$1 AND id=$2`, user, session, textPreview(question, 160))
	refreshSessionNeedsYou(ctx, t, user, session)
}

func (a *app) answerTaskQuestion(ctx context.Context, t *sql.Tx, p actor, session, activity, task, option, note string) {
	var raw []byte
	err := t.QueryRowContext(ctx, `SELECT d.payload_json#>'{card,worker_decision}' FROM decisions d JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
   WHERE d.user_id=$1 AND d.session_id=$2 AND d.id=$3 AND d.task_id=$4 AND d.kind='task-question' AND d.status='pending' AND i.status='needs-you' AND i.session_id=d.session_id FOR UPDATE`, p.UserID, session, activity, task).Scan(&raw)
	require(err != sql.ErrNoRows, 409, "question no longer pending")
	must(err)
	var q protocol.WorkerQuestionPayload
	must(json.Unmarshal(raw, &q))
	var answer any
	status, label := "confirmed", ""
	for _, o := range q.Options {
		if o.ID == option {
			label = o.Label
		}
	}
	if option == "cancel" {
		status = "canceled"
		exec(ctx, t, "UPDATE admissions SET outcome='stopped' WHERE user_id=$1 AND task_id=$2 AND policy_version=2 AND status='active'", p.UserID, task)
	} else {
		require((label != "" || option == "" && strings.TrimSpace(note) != "") && (note == "" || q.AllowCustomInput), 400, "invalid answer")
		answer = string(mustJSON(map[string]string{"option_label": label, "custom_input": note}))
		require(!exists(ctx, t, `SELECT FROM task_cards c WHERE c.user_id=$1 AND c.id=$2 AND c.grant_ref IS NOT NULL
 AND NOT EXISTS(SELECT FROM live_ingress g WHERE g.user_id=c.user_id AND g.grant_id=c.grant_ref)`, p.UserID, activity), 409, "request expired")
	}
	settleDecision(ctx, t, p.UserID, session, activity, status, answer)
	exec(ctx, t, `UPDATE items SET status='doing' WHERE user_id=$1 AND id=$2 AND status='needs-you' AND NOT EXISTS(SELECT FROM decisions WHERE user_id=$1 AND task_id=$2 AND kind='task-question' AND status='pending')`, p.UserID, task)
	onTransactionCommit(t, a.collaborationDispatcher().signal)
}
