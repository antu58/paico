package main

import (
	"context"
	"database/sql"
	"regexp"
	"strings"
)

// Treat unknown tools as potential writes. Read-only inspection and
// capability validation do not consume a request's retry eligibility.
func readOnlyCollaborationTool(tool string) bool {
	switch tool {
	case "collaboration_turn_valid", "schedule_turn_valid", "inspect_worker_progress", "search_workspace", "read_memory_topic", "read_memory_index", "read_skill":
		return true
	}
	return strings.HasPrefix(tool, "list_") || strings.HasPrefix(tool, "lookup_")
}

const separateChinese = `(?:(?:逐个|逐条|分别|分阶段|分批)[^，,。；;\n]{0,4}(?:汇报|回报|回复|报告|告知|发给我|告诉我)|随到随报|每.{0,6}(?:就|立即).{0,3}(?:汇报|回复|告诉我))`
const separateTiming = `(?:separately|one at a time|as (?:each|they))\b`

// Keep the other clauses: an affirmative request for updates still takes priority.
var negatedReport = regexp.MustCompile(`(?i)(?:不要再|不要|无需|不用|切勿|不|别|勿)\s*` + separateChinese + `|\b(?:do\s+not|don['’]t|not)\b[^,.;!?\n]{0,36}` + separateTiming)
var separateReports = regexp.MustCompile(`(?i)` + separateChinese + `|\b(?:report|reply|send)\b[^,.;!?\n]{0,12}` + separateTiming)
var unifiedReport = regexp.MustCompile(`(?i)(统一|一起|一次性|合并|集中|只|最终).{0,8}(汇总|简答|答复|汇报|回复|回报)|汇总一次|等.{0,12}(齐|都|全部|全).{0,10}(再|汇总)|single (summary|report)|wait for (both|all)`)

// The card carries the trusted owner-message key, never caller-provided
// grouping metadata. Follow-ups replace (or clear) the previous round's key.
func tagReceiptGroup(ctx context.Context, t *sql.Tx, call callContext, key string) {
	var source, instruction string
	err := t.QueryRowContext(ctx, `SELECT id,content FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='user'
 AND queue_input @> '{"owner_workbench":true}' AND NOT webhook_origin AND NOT queue_input ? 'source'`, call.Session, call.Turn).Scan(&source, &instruction)
	if err != nil && err != sql.ErrNoRows {
		must(err)
	}
	if separateReports.MatchString(negatedReport.ReplaceAllString(instruction, "")) {
		source = ""
	}
	exec(ctx, t, `UPDATE session_messages m SET queue_input=(m.queue_input-'receipt_group'-'receipt_wait')||
 CASE WHEN $3='' THEN '{}'::jsonb ELSE jsonb_build_object('receipt_group',$3::text,'receipt_wait',$4::boolean) END
 FROM bot_collaborations c WHERE c.user_id=$1 AND c.id=$2 AND m.id=c.origin_message_id`, call.Actor.UserID, key, source, unifiedReport.MatchString(instruction))
}

// Only explicit joint reports wait for the other requested replies. The
// foreground remains runnable; canceled or one-way orders are never barriers.
const receiptReady = ` AND NOT EXISTS (
 SELECT 1 FROM session_messages card
 JOIN bot_collaborations peer ON peer.user_id=c.user_id AND peer.origin_session_id=c.origin_session_id
 JOIN session_messages other ON other.id=peer.origin_message_id
 WHERE card.id=c.origin_message_id AND card.queue_input @> '{"receipt_wait":true}'
 AND other.queue_input->>'receipt_group'=card.queue_input->>'receipt_group'
 AND peer.expect_reply AND peer.status IN ` + collaborationActive + `)`

// Include delayed siblings as well as ready ones. Acknowledgement and
// backoff are applied to this exact set in the outcome transaction.
func (j *collaborationJob) gatherReceipts(ctx context.Context, t *sql.Tx) {
	rows, err := t.QueryContext(ctx, `SELECT q.id,q.body,q.attempts FROM bot_collaboration_turns q
 JOIN bot_collaborations c ON (c.user_id,c.id)=(q.user_id,q.collaboration_id)
 JOIN session_messages m ON m.id=c.origin_message_id
 WHERE q.user_id=$1 AND q.session_id=$2 AND q.kind='receipt' AND q.turn_id IS NULL AND q.id<>$3 AND c.expect_reply
 AND m.queue_input->>'receipt_group'=(SELECT first.queue_input->>'receipt_group' FROM session_messages first
 JOIN bot_collaborations source ON source.origin_message_id=first.id WHERE source.user_id=$1 AND source.id=$4)
 ORDER BY q.created_at,q.id FOR UPDATE OF q`, j.User, j.Session, j.ID, j.Collaboration)
	must(err)
	defer rows.Close()
	for rows.Next() {
		var key, body string
		var attempts int
		must(rows.Scan(&key, &body, &attempts))
		j.batch = append(j.batch, key)
		j.Attempts = max(j.Attempts, attempts)
		j.Body += "\n" + body
	}
	must(rows.Err())
	if len(j.batch) > 1 {
		j.Body += "\nOne owner request; combine these receipts into one summary."
	}
}
