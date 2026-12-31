package main

import (
	"context"
	"database/sql"
	"strings"
)

// A conversation reply is explicit. reply_to_message_id belongs to the model's
// single response slot; several user messages can quote the same source.
const replyKind = `CASE
 WHEN m.role NOT IN ('user','assistant') OR m.status<>'sent' OR m.interrupted
   OR m.queue_input ?| ARRAY['sensitive','secret_export_card','resource_card','failed_source','step_source'] THEN NULL
 WHEN d.kind IN ('task-question','item-decision') OR (d.kind='worker-decision'
   AND d.payload_json#>'{card,worker_decision}' @> '{"kind":"decision","allow_custom_input":true}'
   AND NOT d.payload_json#>'{card,worker_decision,options}' @> '[{"id":"choose_task_directory"}]') THEN 'question'
 WHEN d.id IS NULL AND NOT m.webhook_origin AND NOT (m.queue_input ? 'source')
   AND (btrim(m.content)<>'' OR m.attachment_count>0 OR m.queue_input ? 'local_files') THEN 'message' END`

const replyTargets = `SELECT m.id,m.session_id,m.role,
 coalesce(nullif(m.content,''),(SELECT a.filename FROM session_attachments a WHERE a.user_id=$1
   AND a.session_id=m.session_id AND a.message_id=m.id AND NOT a.deleting ORDER BY a.created_at,a.id LIMIT 1),
   m.queue_input#>>'{local_files,0,name}','') AS content,m.history_audience,` + replyKind + ` AS reply_kind,
 d.kind,d.status,d.task_id,d.target_id,d.payload_json#>>'{card,worker_decision,question_id}' AS question_id
 FROM session_messages m` + messageDecision + ` WHERE d.id IS NULL OR d.status IN ('pending','accepted')`

// Resolve previews on read, never from supplied prose or a durable copy. Keep
// the link without any text if the source is no longer available.
const publicQuote = `CASE WHEN m.queue_input ? 'quoted_message_id' THEN coalesce(
 (SELECT json_build_object('message_id',src.id,'role',src.role,'content',left(src.content,160),
   'answered',src.reply_kind='question' AND src.status='accepted')
 FROM (` + replyTargets + `) src WHERE src.session_id=m.session_id AND src.id=m.queue_input->>'quoted_message_id'
 AND src.reply_kind IS NOT NULL),json_build_object('message_id',m.queue_input->>'quoted_message_id')) END`

// Called under the account lock, after replay lookup. The immutable decision,
// not a client-provided task, option or approval, determines the destination.
func (a *app) answerQuote(ctx context.Context, t *sql.Tx, j *foregroundJob, delivery string, files int, storedBody string) bool {
	mid := j.options.str("quoted_message_id")
	var kind, task, worker, qid string
	err := t.QueryRowContext(ctx, `SELECT coalesce(kind,''),coalesce(task_id,''),coalesce(target_id,''),coalesce(question_id,'')
 FROM (`+replyTargets+`) src WHERE session_id=$2 AND id=$3 AND reply_kind IS NOT NULL`, j.p.UserID, j.session, mid).Scan(&kind, &task, &worker, &qid)
	require(err != sql.ErrNoRows, 409, "message no longer available")
	must(err)
	require(kind == "item-decision" || j.options["expected_version"] == nil, 400, "unexpected expected_version")
	if kind == "" {
		return false
	}
	require(delivery == "queue" && files == 0 && strings.TrimSpace(j.message) != "", 400, "text answer required")

	switch kind {
	case "task-question":
		a.answerTaskQuestion(ctx, t, j.p, j.session, mid, task, "", storedBody)
		// The decision trigger has already made the durable continuation and
		// its timeline anchor. Use that row instead of starting a second turn.
		err = t.QueryRowContext(ctx, `UPDATE session_messages m SET role='user',content=$4,queue_input=$5
 FROM task_cards c WHERE c.user_id=$1 AND c.target_session_id=$2 AND c.reply_to_card_id=$3 AND c.status='pending'
 AND m.session_id=$2 AND m.id=c.origin_message_id RETURNING m.id`, j.p.UserID, j.session, mid, storedBody, string(mustJSON(j.options))).Scan(&j.messageID)
		require(err != sql.ErrNoRows, 409, "question no longer pending")
		must(err)
	case "worker-decision":
		require(len(j.message) <= 4096, 400, "invalid custom input")
		require(exists(ctx, t, `SELECT FROM decisions d JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
 WHERE d.user_id=$1 AND d.id=$2 AND i.status IN `+taskActive+`
 AND NOT EXISTS(SELECT FROM task_cards c WHERE c.user_id=d.user_id AND c.id=d.id AND c.grant_ref IS NOT NULL
   AND NOT EXISTS(SELECT FROM live_ingress g WHERE g.user_id=c.user_id AND g.grant_id=c.grant_ref))`, j.p.UserID, mid), 409, "question no longer pending")
		var original string
		if j.options["full_text"] != nil {
			original = j.messageID
		}
		a.applyWorkerDecision(ctx, t, j.p, j.session, mid, task, worker, qid, "", storedBody, original)
	case "item-decision":
		require(j.options["expected_version"] != nil, 400, "expected_version required")
		require(!exists(ctx, t, `SELECT FROM decisions WHERE user_id=$1 AND task_id=$2 AND id<>$3 AND status='pending'`, j.p.UserID, task, mid), 409, "other decisions pending")
		if j.options["full_text"] != nil {
			taskText(a, input{"decision": mustJSON(j.message)}, "decision", 4000)
		}
		settleItemDecision(ctx, t, j.p.UserID, task, mid, "done")
		a.changeTask(ctx, t, j.p, task, "", "done", input{"expected_version": j.options["expected_version"], "decision": mustJSON(storedBody)})
	default:
		fail(409, "not a question")
	}
	if kind != "task-question" {
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at)
 VALUES($1,$2,'user',$3,$4,clock_timestamp())`, j.messageID, j.session, storedBody, string(mustJSON(j.options)))
	}
	changed(ctx, t, `UPDATE bot_sessions SET last_message_at=clock_timestamp(),last_message_preview=$3,updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2`, j.p.UserID, j.session, textPreview(j.message, 160))
	return true
}
