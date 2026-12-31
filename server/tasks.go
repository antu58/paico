package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
)

const activeTaskError = "请先完成或取消仍在推进的任务"

const taskActive = "('planned','todo','doing','needs-you','blocked')"
const taskInProgress = "('doing','needs-you','blocked')"

var taskCodePattern = regexp.MustCompile(`^[Tt]-[0-9]+$`)

// Resolve inside the account; this never grants Pai permissions.
// For list filters leave a lone code to the scoped query (no existence oracle).
func taskReference(ctx context.Context, q querier, user string, i input, filter bool) string {
	var key string
	if _, ok := i["task_id"]; ok {
		scheduleString(i, "task_id", &key)
		safeID(key)
	}
	if _, ok := i["task_code"]; !ok {
		return key
	}
	code := i.raw("task_code")
	require(taskCodePattern.MatchString(code), 400, "invalid task code")
	code = strings.ToUpper(code)
	if filter && key == "" {
		return code
	}
	var resolved string
	err := q.QueryRowContext(ctx, "SELECT id FROM items WHERE user_id=$1 AND code=$2", user, code).Scan(&resolved)
	if err != sql.ErrNoRows {
		must(err)
	}
	require(key == "" || key == resolved, 400, "task identity mismatch")
	require(resolved != "", 404, "task not found")
	return resolved
}

// All clients render the same allowlisted projection; grants, secret handles,
// private proposals, lease and terminal protocol data are never serialized.
// A reply belongs to the receiving Pai's context, not to the transcript.
// Peer results live on the immutable terminal request; the reverse edge
// contains only the trigger's bounded preview. Owner decisions are unchanged.
const referenceCard = `c.kind='receipt' AND c.from_kind IN ('device','pai')`

// Cancellation and explicit one-way requests have no reverse edge. Their
// terminal evidence is available on the original activity, not a new turn.
const resultOnRequest = `c.kind='request' AND c.from_kind='pai' AND c.to_kind IN ('device','pai')
    AND (c.status='canceled' OR (NOT c.need_callback AND c.status IN ('done','failed')))`
const chatResult = `((` + referenceCard + `) OR (` + resultOnRequest + `))`

// Read the statement itself on disclosure. Remediation belongs to the
// model's private failure context, not to the sender's words.
const peerRequest = `c.kind='request' AND c.from_kind='pai' AND c.to_kind='pai'`
const cardReference = `CASE WHEN c.from_kind='pai' THEN coalesce(nullif(original.result_summary,''),c.description)
    ELSE coalesce(w.failure->>'reason',c.description) END`

const workerReceiptSource = `CASE WHEN w.status='succeeded' THEN 'reply' ELSE coalesce(w.failure->>'source','unknown') END`
const peerReceiptSource = `CASE coalesce(original.status,c.status)
    WHEN 'done' THEN 'reply'
    WHEN 'failed' THEN coalesce((SELECT m.queue_input->>'receipt_source' FROM session_messages m
        WHERE m.id=coalesce(c.reply_to_card_id,c.id) AND m.session_id=coalesce(original.target_session_id,c.target_session_id)),'unknown') END`

const receiptSource = `CASE WHEN c.kind='receipt' THEN CASE
    WHEN c.from_kind='device' THEN ` + workerReceiptSource + `
    WHEN c.from_kind='pai' THEN ` + peerReceiptSource + ` END END`

const cardFields = `SELECT c.id,c.id AS activity_id,c.task_id,i.code AS task_code,c.task_epoch,c.kind,c.created_seq,c.created_at,c.updated_at,
    c.from_kind,c.to_kind,c.from_bot_id,c.to_bot_id,c.node_id,c.need_callback,c.reply_to_card_id,` + receiptSource + ` AS receipt_source,
    coalesce(nullif(n.alias,''),n.name) AS node_name,
    CASE WHEN c.from_kind='device' THEN coalesce(nullif(n.alias,''),n.name) ELSE f.name END AS from_name,
    CASE WHEN c.to_kind='device' THEN coalesce(nullif(n.alias,''),n.name) ELSE b.name END AS to_name,
    c.status,CASE WHEN c.kind='receipt' AND c.status='failed' THEN c.status ELSE original.status END AS outcome,
    CASE WHEN c.kind='receipt' THEN coalesce(w.message_id,original.origin_message_id) END AS reply_to_message_id,
    coalesce(w.session_id,CASE WHEN c.kind='receipt' THEN c.delivery_session_id ELSE coalesce(c.origin_session_id,c.target_session_id) END) AS session_id,
    CASE WHEN c.to_kind='device' THEN coalesce(w.message_id,c.origin_message_id) ELSE c.origin_message_id END AS message_id,coalesce(owner.payload_json#>>'{card,title}',c.title) AS title,c.attachments,w.status AS phase,w.model,w.thinking,`
const cardTables = ` FROM ` + deliveryCards + ` c LEFT JOIN items i ON (i.user_id,i.id)=(c.user_id,c.task_id)
    LEFT JOIN bots f ON (f.user_id,f.id)=(c.user_id,c.from_bot_id)
    LEFT JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id)
    LEFT JOIN agent_nodes n ON (n.user_id,n.id)=(c.user_id,c.node_id)
    LEFT JOIN task_cards original ON (original.user_id,original.id)=(c.user_id,c.reply_to_card_id)
    LEFT JOIN decisions owner ON c.kind='decision' AND (owner.user_id,owner.session_id,owner.id)=(c.user_id,c.origin_session_id,c.id)
    LEFT JOIN workers w ON (w.user_id,w.id)=(c.user_id,coalesce(c.reply_to_card_id,c.id))`

const cardProgress = `CASE WHEN w.status IN ('queued','running') AND w.resume_history->-1 ? 'guidance' THEN left(w.log_summary,240) ELSE c.progress_note END`

// Match TextPreview on a bounded prefix. The 201st character can confirm
// a word or sentence boundary, but is reserved for the ellipsis.
func cardPreview(expr string) string {
	return `(SELECT CASE WHEN length(src)<=1600 THEN src ELSE
		rtrim(left(src,1399)||coalesce(substring(tail FROM '^.*(?:[。！？!?\r\n](?=.)|\.[[:space:]])'),
			substring(tail FROM '^.*[[:space:]]'),left(tail,200)),E' \t\r\n')||'…' END
		FROM (SELECT left(` + expr + `,1601) AS src) p
		CROSS JOIN LATERAL (SELECT substr(src,1400,201) AS tail) cut)`
}

// Legacy device deliveries already hold a redacted 1600-character prefix.
// Only consult the original length. Never splice in the unredacted log.
var resultPreview = cardPreview(`CASE WHEN length(c.result_summary)=1600 AND length(left(w.log_summary,1601))>1600
	THEN c.result_summary||'…' ELSE c.result_summary END`)

var cardProjection = cardFields + `
    CASE WHEN $4<>'' AND ` + referenceCard + ` THEN ` + cardReference + `
    WHEN $4<>'' AND ` + peerRequest + ` THEN c.description ELSE ` + cardPreview(`coalesce(owner.payload_json#>>'{card,description}',owner.payload_json#>>'{card,title}',c.description)`) + ` END AS description,
    ` + cardProgress + ` AS progress_note,CASE WHEN $4<>'' AND (c.from_kind='schedule' OR ` + resultOnRequest + `) THEN c.result_summary
        WHEN NOT c.need_callback AND owner.status<>'pending' THEN ` + cardPreview(`coalesce(nullif(concat_ws(' ',owner.answer_json->>'option_label',owner.answer_json->>'custom_input'),''),owner.status)`) + `
        WHEN NOT c.need_callback THEN ` + resultPreview + ` END AS result_summary` + cardTables

var chatCardDetails = `
    CASE WHEN c.kind='receipt' AND c.created_at>=original.created_at
         THEN floor(extract(epoch FROM (c.created_at-original.created_at))*1000)::bigint END AS elapsed_ms,
    CASE WHEN ` + referenceCard + ` OR ` + peerRequest + ` THEN '' ELSE ` + cardPreview("c.description") + ` END AS description,
    CASE WHEN NOT (` + referenceCard + `) THEN ` + cardProgress + ` END AS progress_note,
    CASE WHEN NOT c.need_callback AND NOT ` + chatResult + ` THEN ` + resultPreview + ` END AS result_summary,
    CASE WHEN ` + chatResult + ` AND (c.from_kind='device' OR c.to_kind='device') THEN
        (SELECT report_id FROM task_reports r WHERE (r.user_id,r.task_id,r.worker_id)=(c.user_id,c.task_id,coalesce(c.reply_to_card_id,c.id))
         AND r.connection_id IS NULL) END AS output_report_id` + cardTables

// A receipt is a separate handoff. Its anchor lives in the receiver's
// conversation. Keep the result on the original request, once.
// The task timeline alone exposes channel health. A business refusal is
// still a real return. An interrupted continuation affects only its own row.
const channelStatus = `CASE
    WHEN c.status='canceled' THEN NULL
    WHEN c.kind='receipt' AND c.status='failed' THEN 'receipt_error'
    WHEN w.status='succeeded' THEN 'returned'
    WHEN w.status='failed' THEN CASE
        WHEN w.failure->>'code' IN ('device_offline','delivery_failed') THEN 'undelivered'
        WHEN w.failure->>'code' IN ('host_lost','disconnect_expired') THEN 'disconnected'
        WHEN w.failure->>'code' IN ('execution_timeout','queue_timeout','upstream_timeout') THEN 'timeout'
        WHEN w.failure->>'code' IN ('agent_signaled','agent_start_failed','agent_exit_nonzero','execution_interrupted',
            'parse_failed','no_terminal_frame','turn_failed','empty_result','output_processing_failed','agent_network_error',
            'upstream_failed','report_failed','sandbox_failed','workspace_unavailable')
          OR w.failure#>>'{diagnostics,signal}'<>'' OR w.failure#>>'{diagnostics,process_exit_code}'<>'0' THEN 'interrupted'
        WHEN w.failure->>'code'='device_blocked' OR w.failure->>'conclusion'='true' THEN 'returned' END
    WHEN c.from_kind='pai' AND c.to_kind='pai' THEN CASE ` + peerReceiptSource + `
        WHEN 'reply' THEN 'returned' WHEN 'dispatch' THEN 'interrupted' END
    END`

var taskActivities = `SELECT c.id,c.created_at,c.created_seq,` + receiptSource + ` AS receipt_source,` + channelStatus + ` AS channel_status,c.task_id,c.task_epoch,c.reply_to_card_id,c.from_bot_id AS source_bot_id,sender.name AS source_bot_name,
    CASE WHEN c.kind='receipt' THEN c.to_bot_id ELSE coalesce(c.from_bot_id,c.to_bot_id) END AS bot_id,
    coalesce(w.session_id,CASE WHEN c.kind='receipt' THEN c.delivery_session_id ELSE coalesce(c.origin_session_id,c.target_session_id) END) AS session_id,
    CASE WHEN c.kind='receipt' THEN 'receipt' WHEN c.to_kind='device' THEN 'device_run'
         WHEN c.schedule_id IS NOT NULL THEN 'schedule' ELSE 'collaboration' END AS activity_type,
    coalesce(CASE WHEN c.kind='request' THEN w.status END,CASE c.status WHEN 'pending' THEN 'queued' WHEN 'done' THEN 'completed' ELSE c.status END) AS status,
    CASE WHEN c.kind='receipt' THEN c.progress_note
         ELSE coalesce(nullif(CASE WHEN c.from_kind='schedule' THEN c.result_summary ELSE ` + resultPreview + ` END,''),nullif(` + cardProgress + `,''),nullif(c.title,''),left(c.description,160)) END AS summary,
    c.node_id,n.name AS node_name,n.alias AS node_alias,c.to_bot_id AS target_bot_id,b.name AS target_bot_name,
    c.started_at,CASE WHEN ` + peerRequest + ` THEN ` + cardElapsed + ` END AS elapsed_seconds,
    CASE WHEN ` + peerRequest + ` THEN c.progress_note END AS progress_note,
    c.updated_at,CASE WHEN c.from_kind='owner' THEN c.reply_to_card_id WHEN c.to_kind='device' THEN coalesce(w.message_id,c.origin_message_id) ELSE c.origin_message_id END AS message_id,c.title AS action_title,CASE WHEN c.kind='request' THEN w.failure END AS failure
    FROM ` + deliveryCards + ` c LEFT JOIN task_cards original ON (original.user_id,original.id)=(c.user_id,c.reply_to_card_id)
    LEFT JOIN workers w ON (w.user_id,w.id)=(c.user_id,coalesce(c.reply_to_card_id,c.id))
    LEFT JOIN agent_nodes n ON (n.user_id,n.id)=(c.user_id,c.node_id)
    LEFT JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id)
    LEFT JOIN bots sender ON (sender.user_id,sender.id)=(c.user_id,c.from_bot_id)
    WHERE c.user_id=$1 AND (c.kind='request' OR (` + referenceCard + `) OR (c.kind='receipt' AND c.from_kind='owner' AND c.status='failed'))`

var taskSelect = `SELECT i.id,i.code,(SELECT id FROM scheduled_tasks st WHERE st.user_id=i.user_id AND st.task_id=i.id) AS schedule_id,
	i.bot_id,coalesce(b.name,'') AS bot_name,i.session_id,coalesce(s.title,'') AS session_title,
	i.title,i.description,i.summary,i.status,i.version,i.epoch,i.done_means,i.completion_note,i.cancel_reason,i.last_activity_at,i.created_at,i.updated_at,i.closed_at,
	coalesce((SELECT json_agg(a ORDER BY a.created_at DESC,a.created_seq DESC,a.id) FROM (SELECT * FROM (
	 SELECT id,id AS activity_id,task_id,task_epoch,reply_to_card_id,source_bot_id,source_bot_name,activity_type,status,summary,node_id,node_name,node_alias,target_bot_id,target_bot_name,updated_at,bot_id,session_id,message_id,action_title,failure,created_at,created_seq,receipt_source,channel_status,started_at,elapsed_seconds,progress_note,
        NULL::text AS approval_id,NULL::text AS expires_at,NULL::text AS decision_kind,NULL::bigint AS revision,NULL::text AS decision_id
	 FROM (` + taskActivities + `) a WHERE a.task_id=i.id
	 UNION ALL SELECT d.id,d.id,i.id,d.task_epoch,NULL,NULL,NULL,'needs_you',
        CASE WHEN d.status='pending' AND (d.expires_at<=now() OR d.task_epoch<>i.epoch OR d.kind<>'worker-decision' AND i.status NOT IN ` + taskActive + `) THEN 'expired' ELSE coalesce(` + publicCardStatus + `,'needs-you') END,
        coalesce(d.payload_json#>>'{card,description}',d.payload_json#>>'{card,title}',$2::text),
        NULL,NULL,NULL,NULL,NULL,d.updated_at,owner.bot_id,d.session_id,d.id,NULL,NULL,d.created_at,NULL,NULL,NULL,NULL,NULL,NULL,
        d.payload_json#>>'{card,approval_id}',d.payload_json#>>'{card,expires_at}',d.payload_json#>>'{card,kind}',d.revision,d.id
     FROM decisions d JOIN bot_sessions owner ON (owner.user_id,owner.id)=(d.user_id,d.session_id)
     WHERE d.user_id=i.user_id AND d.task_id=i.id
     ) recent ORDER BY (status IN ('needs-you','queued','running','waiting_user')) DESC,created_at DESC,created_seq DESC,id LIMIT (50 + (SELECT count(*) FROM task_cards open WHERE open.user_id=i.user_id AND open.task_id=i.id AND open.status IN ('pending','running')))) a),'[]') AS activities
	FROM items i
	LEFT JOIN bots b ON (b.user_id,b.id)=(i.user_id,i.bot_id)
	LEFT JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
	WHERE i.user_id=$1`

func taskStatusFilter(status string) string {
	switch status {
	case "", "active":
		return " AND i.status IN " + taskActive
	case "periodic":
		return " AND EXISTS(SELECT FROM scheduled_tasks st WHERE st.user_id=i.user_id AND st.task_id=i.id)"
	case "all":
		return ""
	case "in_progress":
		return " AND i.status IN " + taskInProgress
	case "needs-you":
		return ` AND EXISTS(SELECT FROM decisions d WHERE (d.user_id,d.task_id,d.task_epoch)=(i.user_id,i.id,i.epoch)
		 AND d.status='pending' AND (d.expires_at IS NULL OR d.expires_at>now()) AND (d.kind='worker-decision' OR i.status IN ` + taskActive + `))`
	case "planned", "todo", "doing", "blocked", "done", "canceled":
		return " AND i.status='" + status + "'"
	default:
		fail(400, "invalid task status filter")
		return ""
	}
}

func (a *app) filteredTasks(ctx context.Context, q querier, user, bot, session, status, ref string) json.RawMessage {
	for _, key := range []string{bot, session} {
		if key != "" {
			safeID(key)
		}
	}
	return many(ctx, q, taskSelect+` AND ($3='' OR i.bot_id=$3)
	 AND ($4='' OR i.session_id=$4) AND ($5='' OR i.id=$5 OR i.code=$5)`+taskStatusFilter(status)+` ORDER BY i.updated_at DESC,i.id`, user, localized(userLanguage(ctx, q, user), "需要主人确认", "Owner approval required"), bot, session, ref)
}

func (a *app) taskRow(ctx context.Context, q querier, user, key string) json.RawMessage {
	return one(ctx, q, taskSelect+" AND i.id=$3", user, localized(userLanguage(ctx, q, user), "需要主人确认", "Owner approval required"), key)
}

func (a *app) listTasks(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p := r.Context(), who(r)
	q := strictQuery(r, "task_id", "task_code", "bot_id", "session_id", "status", "before_card", "card_id", "report_id", "offset", "after")
	i := input{}
	for _, key := range []string{"task_id", "task_code"} {
		if q.Has(key) {
			i[key] = mustJSON(q.Get(key))
		}
	}
	if q.Has("before_card") || q.Has("card_id") || q.Has("report_id") {
		key := required(taskReference(ctx, a.db, p.UserID, i, false))
		require(exists(ctx, a.db, "SELECT FROM items WHERE user_id=$1 AND id=$2", p.UserID, key), 404, "task not found")
		if q.Has("report_id") {
			offset, err := strconv.ParseInt(firstConfigured(q.Get("offset"), "0"), 10, 64)
			require(err == nil && offset >= 0, 400, "invalid offset")
			jsonOut(w, 200, one(ctx, a.db, `SELECT r.report_chars,r.report_id,c.body AS text,c.char_offset+length(c.body) AS next_offset FROM task_reports r
                JOIN task_report_chunks c USING(user_id,report_id) WHERE r.user_id=$1 AND r.task_id=$2 AND r.report_id=$3 AND r.connection_id IS NULL AND c.char_offset=$4`, p.UserID, key, q.Get("report_id"), offset))
			return
		}
		cursor, err := strconv.ParseInt(firstConfigured(q.Get("before_card"), "0"), 10, 64)
		require(err == nil && cursor >= 0, 400, "invalid card cursor")
		var cards []input
		must(json.Unmarshal(many(ctx, a.db, cardProjection+` WHERE c.user_id=$1 AND c.task_id=$2 AND ($3::bigint=0 OR c.created_seq<$3) AND ($4='' OR c.id=$4) ORDER BY c.created_seq DESC LIMIT 50`, p.UserID, key, cursor, q.Get("card_id")), &cards))
		mask := a.sourceMask(ctx, a.db, p.UserID)
		for _, card := range cards {
			card["description"] = mustJSON(a.searchRedact(mask.text(card.raw("description"))))
		}
		jsonOut(w, 200, map[string]any{"cards": cards})
		return
	}
	if q.Has("after") {
		key := required(taskReference(ctx, a.db, p.UserID, i, false))
		after, err := strconv.ParseInt(q.Get("after"), 10, 64)
		require(err == nil && after >= 0, 400, "invalid event cursor")
		require(exists(ctx, a.db, "SELECT FROM items WHERE user_id=$1 AND id=$2", p.UserID, key), 404, "task not found")
		jsonOut(w, 200, map[string]any{"events": many(ctx, a.db, `SELECT task_id,seq,epoch,activity_id,activity_type,actor_kind,actor_id,event_type,summary,
			CASE WHEN event_type IN ('wait.pending','wait.claimed') THEN '' ELSE evidence_ref END AS evidence_ref,created_at
			FROM task_events WHERE user_id=$1 AND task_id=$2 AND seq>$3 ORDER BY seq LIMIT 100`, p.UserID, key, after)})
		return
	}
	jsonOut(w, 200, a.taskList(ctx, p.UserID, q.Get("bot_id"), q.Get("session_id"), q.Get("status"), i))
}

func (a *app) taskList(ctx context.Context, user, bot, session, status string, i input) map[string]any {
	ref := taskReference(ctx, a.db, user, i, true)
	tasks := a.filteredTasks(ctx, a.db, user, bot, session, status, ref)
	return map[string]any{"tasks": tasks}
}

func (a *app) listTasksTool(ctx context.Context, call callContext, i input) map[string]any {
	pass := call.pass()
	require(pass.workspace, 403, "task read access denied")
	if v, ok := i["pai_id"]; ok {
		argument(i["bot_id"] == nil, 400, argInvalidField, "use only pai_id")
		i["bot_id"] = v
		delete(i, "pai_id")
	}
	overview := scheduleBool(i, "overview", false)
	fields := []string{"overview", "pai_id", "session_id", "current_session_only"}
	if overview {
		fields = append(fields, "cursor", "limit")
	} else {
		fields = append(fields, "status", "task_id", "task_code")
	}
	for k := range i {
		if k != "bot_id" && !slices.Contains(fields, k) {
			argument(false, 400, argUnknownField, "Allowed fields: "+strings.Join(fields, ", "))
		}
	}
	var bot, status, session string
	scheduleString(i, "bot_id", &bot)
	scheduleString(i, "status", &status)
	scheduleString(i, "session_id", &session)
	if scheduleBool(i, "current_session_only", false) {
		require(call.Session != "", 400, "current session unavailable")
		require(session == "" || session == call.Session, 400, "task session mismatch")
		session = call.Session
	}
	if call.Collaboration {
		require(bot == "" || bot == call.Bot, 403, "collaboration can only read this Pai's tasks")
		bot = call.Bot
	}
	if overview {
		return a.taskOverview(ctx, call.Actor.UserID, bot, session, i)
	}
	result := a.taskList(ctx, call.Actor.UserID, bot, session, status, i)
	var tasks []map[string]any
	must(json.Unmarshal(result["tasks"].(json.RawMessage), &tasks))
	for _, task := range tasks {
		for _, value := range task["activities"].([]any) {
			row := value.(map[string]any)
			if row["activity_type"] == "device_run" && (row["status"] == "failed" || row["status"] == "canceled") {
				row["summary"] = workerResultText(row, row["summary"].(string))
			}
		}
	}
	result["tasks"] = tasks
	if pass.internal && (i["task_id"] != nil || i["task_code"] != nil) {
		result["reports"] = many(ctx, a.db, `SELECT r.report_id,r.worker_id AS activity,r.task_epoch,r.report_chars,r.received_bytes AS report_bytes,r.filename,r.created_at
				FROM task_reports r JOIN items i ON (i.user_id,i.id)=(r.user_id,r.task_id)
				WHERE r.user_id=$1 AND r.bot_id=$2 AND r.session_id=$3 AND r.connection_id IS NULL
				AND ($4='' OR i.id=$4) AND ($5='' OR i.code=upper($5)) AND ($4<>'' OR $5<>'')
				ORDER BY r.created_at DESC LIMIT 50`, call.Actor.UserID, call.Bot, call.Session, i.str("task_id"), i.str("task_code"))
	}
	return result
}

func taskText(a *app, i input, key string, limit int) string {
	var s string
	scheduleString(i, key, &s)
	require(len([]rune(s)) <= limit, 400, "task "+key+" too long")
	return a.connectorText(s, "")
}

func (a *app) insertTask(ctx context.Context, t *sql.Tx, user, bot, session, status string, i input) string {
	scheduleString(i, "status", &status)
	require(status == "planned" || status == "doing" || status == "todo", 400, "invalid initial task status")
	key := id()

	exec(ctx, t, `INSERT INTO items(user_id,id,bot_id,session_id,title,description,summary,status,done_means,source_turn_id)
        VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,(SELECT active_turn_id FROM bot_sessions WHERE user_id=$1 AND bot_id=$3 AND id=$4))`, user, key, bot, session,
		required(taskText(a, i, "title", 120)), taskText(a, i, "description", 8000), taskText(a, i, "summary", 4000), status, taskText(a, i, "done_means", 4000))
	return key
}

func (a *app) createOwnerTask(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p, i := r.Context(), who(r), readInput(w, r)
	scheduleFields(i, "title", "description", "status", "done_means", "client_request_id")
	requestID := i.str("client_request_id")
	if i["client_request_id"] != nil {
		require(requestID != "" && requestID == i.raw("client_request_id") && localFileText(requestID, 128), 400, "invalid client request ID")
	}
	// Keep existing intent fingerprints stable across retries.
	hash := digest(string(mustJSON([]any{"", i})))
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		exec(ctx, t, "SELECT set_config('paico.task_actor',$1,true)", "owner:"+p.UserID)
		receipt := intentReceipt{user: p.UserID, scope: "task-create", key: requestID, fingerprint: hash}
		key := receipt.lookup(ctx, t)
		if key == "" {
			key = a.insertTask(ctx, t, p.UserID, "", "", "planned", i)
			receipt.save(ctx, t, key)
		}
		result = a.taskRow(ctx, t, p.UserID, key)
	})
	jsonOut(w, 201, result)
}

func (a *app) createTaskTool(ctx context.Context, call callContext, i input) json.RawMessage {
	scheduleFields(i, "title", "description", "summary", "status", "done_means")
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, call.Actor.UserID)
		requireWorkspaceTurn(ctx, t, call)
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			result = a.taskRow(ctx, t, call.Actor.UserID, saved)
			return
		}
		exec(ctx, t, "SELECT set_config('paico.task_actor',$1,true)", "pai:"+call.Bot)
		key := a.insertTask(ctx, t, call.Actor.UserID, call.Bot, call.Session, "doing", i)
		result = a.taskRow(ctx, t, call.Actor.UserID, key)
		receipt.save(ctx, t, key)
	})
	return result
}

func (a *app) changeTask(ctx context.Context, t *sql.Tx, p actor, key, bot, status string, i input) json.RawMessage {
	return a.changeTaskWithGrant(ctx, t, p, key, bot, status, i, "", "")
}

func (a *app) changeTaskWithGrant(ctx context.Context, t *sql.Tx, p actor, key, bot, status string, i input, grant, turn string) json.RawMessage {
	user := p.UserID
	var current, session, title, summary string
	var version int64
	err := t.QueryRowContext(ctx, `SELECT status,version,session_id,title,summary FROM items WHERE user_id=$1 AND id=$2 AND ($3='' OR bot_id=$3) FOR UPDATE`, user, key, bot).Scan(&current, &version, &session, &title, &summary)
	require(err != sql.ErrNoRows, 404, "task not found")
	must(err)
	checkExpected(i, "expected_version", version)
	terminal := current == "done" || current == "canceled"
	reopen := status == "reopen"
	if reopen {
		require(bot == "", 403, "owner reopen required")
		require(i["status"] == nil, 409, "use reopen command")
		if current == "doing" {
			return a.taskRow(ctx, t, user, key)
		}
		require(terminal, 409, "task is not closed")
		status = "doing"
		require(session == "" || exists(ctx, t, `SELECT FROM items i JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
        JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id) WHERE i.user_id=$1 AND i.id=$2 AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL`, user, key), 409, "原任务会话已删除，无法重新打开")
	} else if terminal {
		require(status == "" || status == current, 409, "reopen required")
	}
	switch status {
	case "", "planned", "todo", "doing", "needs-you", "done", "canceled":
	default:
		argument(false, 400, argInvalidField, "invalid task status")
	}
	if status == "needs-you" && current != "needs-you" && session != "" {
		require(strings.TrimSpace(firstConfigured(i.str("question"), i.str("summary"), summary, title)) != "", 400, "question required")
	}
	args := []any{user, key}
	var assignments []string
	set := func(field string, value any) {
		args = append(args, value)
		assignments = append(assignments, field+"=$"+strconv.Itoa(len(args)))
	}
	// An explicit decision to keep work open takes precedence even when
	// setting doing again would not change the task version.
	if !reopen && (status == "doing" || status == "planned" || status == "todo" || i["done_means"] != nil) {
		exec(ctx, t, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,actor_id,event_type)
		 SELECT e.user_id,e.task_id,e.epoch,e.activity_id,CASE WHEN $3='' THEN 'owner' ELSE 'pai' END,coalesce(nullif($3,''),$1),'dispatch.managed'
		 FROM items i JOIN task_events e ON (e.user_id,e.task_id,e.epoch)=(i.user_id,i.id,i.epoch)
		 WHERE i.user_id=$1 AND i.id=$2 AND e.event_type='dispatch.auto'
		 AND NOT EXISTS (SELECT FROM task_events m WHERE (m.user_id,m.task_id,m.epoch)=(i.user_id,i.id,i.epoch) AND m.event_type='dispatch.managed')`, user, key, bot)
	}
	if status != "" && status != current {
		set("status", status)
	}
	if reopen {
		assignments = append(assignments, "epoch=epoch+1", "completion_note=''", "cancel_reason=''")
	}
	for _, field := range []string{"title", "description", "summary", "done_means", "completion_note", "cancel_reason", "decision"} {
		if i[field] == nil {
			continue
		}
		limit := 4000
		if field == "title" {
			limit = 120
		} else if field == "description" {
			limit = 8000
		}
		value := taskText(a, i, field, limit)
		if field == "title" {
			required(value)
		}
		set(field, value)
	}
	if len(assignments) > 0 {
		actor := "owner:" + user
		if bot != "" {
			actor = "pai:" + bot
		}
		exec(ctx, t, "SELECT set_config('paico.task_actor',$1,true)", actor)
		changed(ctx, t, "UPDATE items SET "+strings.Join(assignments, ",")+" WHERE user_id=$1 AND id=$2", args...)
		// The row lock and transition (not an idempotent update) identify
		// exactly the task.done event just emitted by task_history.
		if turn != "" && status == "done" && !terminal {
			changed(ctx, t, `UPDATE task_events e SET evidence_ref='turn:'||$3 FROM items i
			 WHERE (i.user_id,i.id) = ($1,$2) AND (e.user_id,e.task_id,e.epoch)=(i.user_id,i.id,i.epoch)
			 AND e.event_type='task.done' AND e.actor_kind='pai' AND e.actor_id=i.bot_id`, user, key, turn)
		}
	}

	if status == "canceled" || reopen {
		cause := "execution_canceled"
		if reopen {
			cause = "attempt_superseded"
		}
		a.stopWorkers(ctx, t, user, cause, `w.task_id=$2 AND EXISTS(SELECT FROM items i WHERE i.user_id=$1 AND i.id=$2 AND (i.status='canceled' OR w.task_epoch<i.epoch))`, key)
	}
	if reopen {
		refreshEndedCards(ctx, t, user, "task_id=$2 AND status='canceled' AND task_epoch=(SELECT epoch-1 FROM items WHERE user_id=$1 AND id=$2)", key)
	}
	closing := status == "done" || status == "canceled"
	if closing || reopen || (current == "needs-you" || current == "blocked") && status != "" && status != "needs-you" {
		// Closing does not stop a device. Only its exact live question survives;
		// an orphan or a superseded generation cannot accept an answer.
		var pending []struct {
			ID, Session string
			Expired     bool
		}
		must(json.Unmarshal(many(ctx, t, `SELECT d.id,d.session_id AS session,w.id IS NOT NULL AS expired
 FROM decisions d JOIN items i ON (i.user_id,i.id)=(d.user_id,d.task_id)
 LEFT JOIN workers w ON w.status='waiting_user' AND w.task_epoch=i.epoch AND `+pendingWorkerDecision+`
 WHERE d.user_id=$1 AND d.task_id=$2 AND d.status='pending'
 AND (d.kind IN ('task-question','item-decision') OR $3 AND (w.id IS NULL OR d.expires_at<=clock_timestamp()))`, user, key, closing || reopen), &pending))
		for _, d := range pending {
			if d.Expired {
				a.expireWorkerPermission(ctx, t, user, d.ID)
				continue
			}
			settleDecision(ctx, t, user, d.Session, d.ID, "revoked", nil)
		}
		if closing {
			onTransactionCommit(t, a.collaborationDispatcher().signal)
			withdrawQueuedSchedules(ctx, t, user, key, "")
			closeTaskAdmissions(ctx, t, user, key, grant)
		}
	}
	if status == "needs-you" && session != "" && (current != "needs-you" || i["question"] != nil) {
		a.askTask(ctx, t, user, key, session, firstConfigured(i.str("question"), i.str("summary"), summary, title), i)
	} else if status == "needs-you" && session == "" && current != status && current != "blocked" {
		a.askOwnerTask(ctx, t, p, key)
	}
	return a.taskRow(ctx, t, user, key)
}

func (c callContext) checkScheduleTask(key string) {
	require(!c.Scheduled || c.Collaboration || key == c.SourceTaskID, 403, "schedule task mismatch")
}

func (a *app) updateTaskTool(ctx context.Context, call callContext, i input) json.RawMessage {
	scheduleFields(i, "task_id", "task_code", "title", "description", "summary", "status", "expected_version", "done_means", "completion_note", "cancel_reason", "question", "options", "recommended")
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, call.Actor.UserID)
		requireWorkspaceTurn(ctx, t, call)
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			require(exists(ctx, t, "SELECT FROM items WHERE user_id=$1 AND id=$2 AND bot_id=$3", call.Actor.UserID, saved, call.Bot), 403, "only task owner can update")
			call.checkIngressTarget(saved)
			result = a.taskRow(ctx, t, call.Actor.UserID, saved)
			return
		}
		key := taskReference(ctx, t, call.Actor.UserID, i, false)
		if i.str("status") == "needs-you" && call.Collaboration {
			require(call.SourceTaskID != "" && (key == "" || key == call.SourceTaskID), 403, "question must stay on its source task")
			key = call.SourceTaskID
		}
		if i.str("status") == "needs-you" && call.pass().direct {
			require(!exists(ctx, t, proposedInTurn+` AND ($3 OR queue_input#>>'{topic_split,status}'<>'pending')`, call.Session, call.Turn, key == ""), 409, "TOPIC_SPLIT_RESOLVED: use the original proposal")
		}
		if key == "" && i.str("question") != "" && i.str("status") == "needs-you" {
			key = call.TaskID
			if key == "" {
				require(call.IngressID == "" && i["expected_version"] == nil, 400, "task required")
				key = a.insertTask(ctx, t, call.Actor.UserID, call.Bot, call.Session, "doing", input{"title": mustJSON(a.collaborationSummary(i.str("question"), 120))})
			}
		}
		required(key)
		call.checkIngressTarget(key)
		call.checkScheduleTask(key)
		require(exists(ctx, t, "SELECT 1 FROM items WHERE user_id=$1 AND id=$2 AND bot_id=$3", call.Actor.UserID, key, call.Bot), 403, "only task owner can update")
		var status string
		scheduleString(i, "status", &status)
		// A plain turn cannot stand in for the owner's answer, including
		// when a sibling question has just resumed the same task.
		if status != "" && status != "needs-you" {
			require(!exists(ctx, t, `SELECT FROM decisions WHERE user_id=$1 AND task_id=$2 AND kind='task-question' AND status='pending'`, call.Actor.UserID, key), 409, "pending owner question")
		}
		touchTask(ctx, t, call.Actor.UserID, key, call.Session)
		grant := ""
		if status == "done" && call.IngressID != "" && call.pass().execute && key == call.SourceTaskID {
			// An explicit conclusion cannot bypass outstanding decisions or executions.
			require(!exists(ctx, t, `SELECT FROM task_cards WHERE user_id=$1 AND grant_ref=$2 AND status IN ('pending','running')
			 AND (turn_id IS DISTINCT FROM $3 AND NOT (to_kind='pai' AND status='running' AND turn_id IS NULL))`, call.Actor.UserID, call.IngressID, call.Turn), 409, "pending downstream results")
			grant = call.IngressID
		}
		turn := ""
		if call.RootOrigin == originOwner || call.RootOrigin == originSchedule && key == call.SourceTaskID {
			turn = call.Turn
		}
		result = a.changeTaskWithGrant(ctx, t, call.Actor, key, call.Bot, status, i, grant, turn)
		receipt.save(ctx, t, key)
	})
	if call.IngressID != "" {
		var row map[string]json.RawMessage
		must(json.Unmarshal(result, &row))
		result = mustJSON(map[string]json.RawMessage{"id": row["id"], "code": row["code"], "status": row["status"], "version": row["version"]})
	}
	return result
}

func (a *app) taskHTTP(w http.ResponseWriter, r *http.Request, status string) {
	a.requireOwner(r)
	ctx, p, ref := r.Context(), who(r), r.PathValue("id")
	i := input{}
	if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
		i = readInput(w, r)
	}
	start := status == "start"
	answer := i["decision"] != nil || i["activity_id"] != nil || i["task_id"] != nil
	if status == "" {
		if answer {
			scheduleFields(i, "task_id", "activity_id", "decision", "status", "expected_version")
			require(i["expected_version"] != nil && (i.str("status") == "canceled" || i.str("status") == "done" && i.str("decision") != ""), 400, "invalid task answer")
		} else {
			scheduleFields(i, "title", "description", "summary", "status", "expected_version", "done_means", "completion_note", "cancel_reason")
		}
		if _, ok := i["status"]; ok {
			scheduleString(i, "status", &status)
			required(status)
		}
	} else if status == "reopen" {
		scheduleFields(i, "summary", "expected_version")
	} else {
		scheduleFields(i, "summary", "expected_version", "completion_note", "cancel_reason")
	}
	var result json.RawMessage
	var running bool
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		key := ref
		if taskCodePattern.MatchString(ref) {
			key = taskReference(ctx, t, p.UserID, input{"task_code": mustJSON(ref)}, false)
		} else {
			safeID(key)
		}
		if start {
			require(!exists(ctx, t, "SELECT 1 FROM items WHERE user_id=$1 AND id=$2 AND status NOT IN ('planned','todo','doing')", p.UserID, key), 409, "task is not planned")
			status = "doing"
		}
		if answer {
			require(i.str("task_id") == key, 409, "task decision no longer active")
			settleItemDecision(ctx, t, p.UserID, key, safeID(i.str("activity_id")), status)
		}
		result = a.changeTask(ctx, t, p, key, "", status, i)
		running = exists(ctx, t, "SELECT 1 FROM workers WHERE user_id=$1 AND task_id=$2 AND status IN "+collaborationActive, p.UserID, key)
	})
	var row map[string]any
	must(json.Unmarshal(result, &row))
	row["has_active_workers"] = running
	jsonOut(w, 200, row)
}

func settleItemDecision(ctx context.Context, t *sql.Tx, user, key, activity, status string) {
	var session string
	err := t.QueryRowContext(ctx, `SELECT d.session_id FROM decisions d JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
			 JOIN bot_sessions s ON (s.user_id,s.id)=(d.user_id,d.session_id)
			 WHERE d.user_id=$1 AND d.task_id=$2 AND d.id=$3 AND d.kind='item-decision' AND d.status='pending' AND s.deleting_at IS NULL
			 AND i.status IN ('needs-you','blocked') AND i.bot_id='' AND i.session_id='' FOR UPDATE`, user, key, activity).Scan(&session)
	require(err != sql.ErrNoRows, 409, "task decision no longer active")
	must(err)
	outcome := "canceled"
	if status == "done" {
		outcome = "confirmed"
	}
	settleDecision(ctx, t, user, session, activity, outcome, nil)
}

func requireDoing(status string) {
	require(status == "doing", 409, "TASK_NOT_STARTED: task is "+status+"; start the task before attaching work")
}

// A queued plan is never a source of work. Starting it requires an authorized
// status update, not an implicit promotion by an external dispatch.
func (a *app) resolveTaskAttachment(ctx context.Context, t *sql.Tx, user, bot string, i input, dispatch *callContext) string {
	key := taskReference(ctx, t, user, i, false)
	if key == "" {
		return ""
	}
	var status string
	var owned bool
	err := t.QueryRowContext(ctx, `SELECT status,bot_id=$3 FROM items
		WHERE user_id=$1 AND id=$2 AND (bot_id='' OR bot_id=$3) FOR UPDATE`, user, key, bot).Scan(&status, &owned)
	require(err != sql.ErrNoRows, 403, "task access denied")
	must(err)
	switch status {
	case "done", "canceled":
		fail(409, "TASK_CLOSED: task "+status+"; omit task_id/task_code to create a new task")
	case "needs-you":
		fail(409, "PENDING_OWNER_DECISION: task is needs-you; wait for the owner's decision")
	case "blocked":
		require(owned && dispatch != nil && dispatch.pass().workspace, 409, "TASK_BLOCKED: task is blocked; its owner must resume it before dispatch")
		dispatch.checkScheduleTask(key)
		require(!exists(ctx, t, "SELECT FROM workers WHERE user_id=$1 AND task_id=$2 AND status IN "+collaborationActive, user, key), 409, "ACTIVE_WORKER_EXISTS: blocked task has an active device execution; wait for it to finish")
		require(!exists(ctx, t, "SELECT FROM decisions WHERE user_id=$1 AND task_id=$2 AND status='pending'", user, key), 409, "PENDING_OWNER_DECISION: blocked task has a pending decision; wait for the owner")
		// Attaching a retry is not an explicit decision to keep an auto-created task open.
		exec(ctx, t, "SELECT set_config('paico.task_actor',$1,true)", "pai:"+bot)
		changed(ctx, t, "UPDATE items SET status='doing' WHERE user_id=$1 AND id=$2", user, key)
	default:
		requireDoing(status)
	}
	return key
}

func touchTask(ctx context.Context, t *sql.Tx, user, key, session string) {
	// An explicit reference from the active turn, not just a chat match.
	exec(ctx, t, `UPDATE items i SET updated_at=clock_timestamp(), source_turn_id=CASE WHEN i.session_id=$3 THEN
      (SELECT active_turn_id FROM bot_sessions WHERE user_id=$1 AND id=$3) ELSE source_turn_id END
      WHERE user_id=$1 AND id=$2`, user, key, session)
}
