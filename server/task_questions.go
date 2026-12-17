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
	options := []protocol.WorkerOption{}
	for n, choice := range choices {
		require(len([]rune(choice)) <= 120 && strings.TrimSpace(choice) != "", 400, "invalid option")
		options = append(options, protocol.WorkerOption{ID: "choice-" + strconv.Itoa(n), Label: a.connectorText(choice, "")})
	}
	require(len([]rune(question)) <= 4000, 400, "question too long")
	question = a.connectorText(required(question), "")
	var title, turn string
	must(t.QueryRowContext(ctx, `SELECT i.title,coalesce(s.active_turn_id,'') FROM items i JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
 WHERE i.user_id=$1 AND i.id=$2 AND i.session_id=$3 AND s.deleting_at IS NULL`, user, task, session).Scan(&title, &turn))
	card := map[string]any{"kind": "worker-decision", "decision_kind": "task-question", "title": title, "description": question, "target_kind": "task", "target_id": task,
		"worker_decision": map[string]any{"worker_id": activity, "question_id": activity, "kind": "decision", "title": title, "summary": question, "options": options, "allow_custom_input": true}}
	insertDecision(ctx, t, user, session, turn, task, activity, question, card, nil, nil)
	changed(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,has_unread=true,last_message_at=clock_timestamp(),last_message_preview=$3 WHERE user_id=$1 AND id=$2`, user, session, textPreview(question, 160))
	refreshSessionNeedsYou(ctx, t, user, session)
}

func (a *app) answerTaskQuestion(ctx context.Context, p actor, session, activity, qid, task, option, note string) {
	require(qid == activity, 409, "question changed")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.chatSessionBot(ctx, t, p, session)
		var raw []byte
		var code string
		err := t.QueryRowContext(ctx, `SELECT d.payload_json#>'{card,worker_decision}',i.code FROM decisions d JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
   WHERE d.user_id=$1 AND d.session_id=$2 AND d.id=$3 AND d.task_id=$4 AND d.kind='task-question' AND d.status='pending' AND i.status='needs-you' FOR UPDATE`, p.UserID, session, activity, task).Scan(&raw, &code)
		require(err != sql.ErrNoRows, 409, "question no longer pending")
		must(err)
		var q protocol.WorkerQuestionPayload
		must(json.Unmarshal(raw, &q))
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
			require(label != "" || option == "" && strings.TrimSpace(note) != "", 400, "invalid answer")
			answer := string(mustJSON(map[string]string{"option_label": label, "custom_input": note}))
			changed(ctx, t, `UPDATE session_messages SET question_card=jsonb_set(question_card,'{worker_decision,answer}',$2::jsonb) WHERE id=$1`, activity, answer)
			message := id()
			content := code + " · " + q.Summary + "\n" + label + " " + note
			var grant, origin string
			err := t.QueryRowContext(ctx, "SELECT grant_id,origin FROM live_ingress WHERE user_id=$1 AND task_id=$2 AND session_id=$3", p.UserID, task, session).Scan(&grant, &origin)
			mustUnlessNoRows(err)
			if err == nil {
				queueIngress(ctx, t, message, session, content, origin, grant, task)
			} else {
				require(!exists(ctx, t, "SELECT FROM admissions WHERE user_id=$1 AND task_id=$2", p.UserID, task), 409, "request expired")
				exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,status,content,queue_input) VALUES($1,$2,'user','queued',$3,'{"owner_workbench":true}')`, message, session, content)
			}
			changed(ctx, t, `UPDATE decisions SET result_ref=$3 WHERE user_id=$1 AND id=$2`, p.UserID, activity, message)
		}
		settleDecision(ctx, t, p.UserID, session, activity, status)
		exec(ctx, t, `UPDATE items SET status='doing' WHERE user_id=$1 AND id=$2 AND status='needs-you' AND NOT EXISTS(SELECT FROM decisions WHERE user_id=$1 AND task_id=$2 AND kind='task-question' AND status='pending')`, p.UserID, task)
		refreshSessionNeedsYou(ctx, t, p.UserID, session)
	})
	a.foregroundDispatcher().signal()
}
