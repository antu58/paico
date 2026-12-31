package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

const cardActive = "('pending','running')"
const collaborationActive = "('queued','running','waiting_user')"

const cardElapsed = `greatest(0, floor(extract(epoch from coalesce(c.completed_at,clock_timestamp())-coalesce(c.started_at,c.created_at))))::bigint`

const collaborationSelect = `SELECT c.id,c.purpose AS kind,c.from_bot_id,f.name AS from_bot_name,coalesce(c.origin_session_id,'') AS origin_session_id,c.origin_message_id,
	c.to_bot_id,b.name AS to_bot_name,coalesce(c.target_session_id,'') AS target_session_id,c.depends_on_id,c.parent_id,c.root_id,c.depth,c.origin AS root_origin,
	CASE c.status WHEN 'pending' THEN 'queued' WHEN 'done' THEN 'completed' ELSE c.status END AS status,c.title,c.description AS request_body,c.progress_note,left(c.result_summary,1200) AS result_summary,CASE WHEN c.status='failed' THEN left(c.result_summary,1200) ELSE '' END AS error_message,c.created_at,c.started_at,c.updated_at,c.completed_at,c.task_id,c.need_callback AS expect_reply,
	` + cardElapsed + ` AS elapsed_seconds,
	CASE WHEN c.status='pending' AND d.status IN ` + cardActive + ` THEN 'dependency'
	     WHEN skiff_session_pending(c.target_session_id) THEN 'waiting_user' ELSE '' END AS blocked_reason
	FROM task_cards c JOIN bots f ON (f.user_id,f.id)=(c.user_id,c.from_bot_id)
	JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id)
	LEFT JOIN task_cards d ON (d.user_id,d.id)=(c.user_id,c.depends_on_id)
	WHERE c.user_id=$1 AND c.kind='request' AND c.from_kind='pai' AND c.to_kind='pai'`

var collabSecretPattern = regexp.MustCompile(protocol.CredentialTokenPattern)

var collabCredentialField = regexp.MustCompile(protocol.CredentialFieldPattern)

func (a *app) receiptSafeText(s string) string {
	s = collabSecretPattern.ReplaceAllString(redactWebhookText(s, a.sourceSecret), "[redacted]")
	return collabCredentialField.ReplaceAllString(s, "${1}[redacted]")
}

func (a *app) collaborationSummary(s string, limit int) string {
	return textPreview(strings.Join(strings.Fields(a.receiptSafeText(s)), " "), limit)
}

func collaborationRow(ctx context.Context, q querier, user, key string) json.RawMessage {
	return one(ctx, q, collaborationSelect+" AND c.id=$2", user, key)
}

func collaborationList(ctx context.Context, q querier, user, bot, direction, key string, active bool) json.RawMessage {
	require(direction == "" || direction == "sent" || direction == "received" || direction == "all", 400, "invalid direction")
	require(bot != "" || direction == "" || direction == "all", 400, "bot_id required for direction")
	if key != "" {
		safeID(key)
		require(exists(ctx, q, "SELECT 1 FROM task_cards WHERE user_id=$1 AND id=$2", user, key), 403, "collaboration access denied")
	}
	return many(ctx, q, collaborationSelect+`
		AND ($2='' OR ($3<>'received' AND c.from_bot_id=$2) OR ($3<>'sent' AND c.to_bot_id=$2))
		AND ($4='' OR c.id=$4) AND (NOT $5 OR c.status IN `+cardActive+`)
		ORDER BY c.created_at DESC,c.id`, user, bot, direction, key, active)
}

func (a *app) listCollaborations(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	q := strictQuery(r, "bot_id", "direction", "collaboration_id", "active_only")
	jsonOut(w, 200, map[string]any{"items": collaborationList(r.Context(), a.db, who(r).UserID, q.Get("bot_id"), q.Get("direction"), q.Get("collaboration_id"), q.Get("active_only") == "true")})
}

func (a *app) cancelCollaborationHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	jsonOut(w, 200, a.cancelCollaboration(r.Context(), who(r), nil, safeID(r.PathValue("id"))))
}

func (a *app) collaborationTool(w http.ResponseWriter, ctx context.Context, tool string, call callContext, i input) {
	user := call.Actor.UserID
	switch tool {
	case "send_to_bot":
		jsonOut(w, http.StatusAccepted, a.sendCollaboration(ctx, call, i))
	case "inspect_worker_progress":
		a.inspectWorkerProgress(w, ctx, call, safeID(i.str("worker_id")))
	case "list_workers":
		session, worker := i.str("session_id"), i.str("worker_id")
		if session != "" {
			require(session == call.Session, 403, "task session access denied")
		}
		if worker != "" {
			require(exists(ctx, a.db, "SELECT 1 FROM workers WHERE user_id=$1 AND bot_id=$2 AND id=$3", user, call.Bot, safeID(worker)), 403, "task access denied")
		}
		items := many(ctx, a.db, `SELECT w.id AS worker_id,CASE WHEN w.status IN ('queued','running') THEN `+workerStopID+` END AS stop_id,w.task_id,i.code AS task_code,w.node_id,COALESCE(NULLIF(n.alias, ''), n.name) AS node_name,w.session_id,w.engine,w.provider,w.model,w.thinking,w.status,left(w.task,240) AS task_summary,CASE WHEN w.session_id=$6 AND w.status IN ('succeeded','failed','canceled') THEN `+cardPreview("w.log_summary")+` END AS log_summary,CASE WHEN w.session_id=$6 THEN w.failure END AS failure,
			greatest(0, floor(extract(epoch from (CASE WHEN w.status IN ('queued','running','waiting_user') THEN clock_timestamp() ELSE w.updated_at END)-w.created_at)))::bigint AS elapsed_seconds,
			w.status='waiting_user' AS needs_you,w.pending_question_id FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
			LEFT JOIN items i ON (i.user_id,i.id)=(w.user_id,w.task_id)
			WHERE w.user_id=$1 AND w.bot_id=$2 AND ($3='' OR w.session_id=$3) AND ($4='' OR w.id=$4) AND (NOT $5 OR w.status IN ('queued','running','waiting_user')) ORDER BY w.created_at DESC,w.id`, user, call.Bot, session, worker, i.yes("active_only"), call.Session)
		var observed []map[string]any
		must(json.Unmarshal(items, &observed))
		for _, row := range observed {
			if summary, ok := row["task_summary"].(string); ok {
				row["task_summary"] = a.receiptSafeText(summary)
			}
			if text, ok := row["log_summary"].(string); ok {
				row["log_summary"] = a.receiptSafeText(workerResultText(row, text))
			} else {
				delete(row, "failure")
			}
		}
		jsonOut(w, 200, map[string]any{"items": observed})
	case "list_collaborations":
		jsonOut(w, 200, map[string]any{"items": collaborationList(ctx, a.db, user, call.Bot, i.str("direction"), i.str("collaboration_id"), i.yes("active_only"))})
	case "cancel_collaboration":
		jsonOut(w, 200, a.cancelCollaboration(ctx, call.Actor, &call, safeID(i.str("collaboration_id"))))
	case "reply_collaboration", "update_collaboration_progress":
		key := safeID(i.str("collaboration_id"))
		var result json.RawMessage
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, user)
			requireWorkspaceTurn(ctx, t, call)
			require(exists(ctx, t, `SELECT 1 FROM task_cards WHERE user_id=$1 AND id=$2 AND to_bot_id=$3 AND target_session_id=$4 AND turn_id=$5 AND kind='request' AND from_kind='pai'`, user, key, call.Bot, call.Session, call.Turn), 403, "only the receiving conversation can reply")
			require(exists(ctx, t, "SELECT 1 FROM task_cards WHERE user_id=$1 AND id=$2 AND status='running'", user, key), 409, "collaboration is not running")
			if tool == "reply_collaboration" {
				status, summary := i.str("status"), a.receiptSafeText(i.raw("summary"))
				require((status == "completed" || status == "failed") && strings.TrimSpace(summary) != "", 400, "status and summary required")
				require(!collaborationBlocked(ctx, t, user, key, call.Session), 409, "pending downstream results")
				attachments := cardAttachments(ctx, t, call, i)
				if attachments != "[]" {
					exec(ctx, t, "UPDATE task_cards SET attachments=$3 WHERE user_id=$1 AND id=$2", user, key, attachments)
				}
				completeCollaboration(ctx, t, user, key, status, summary, "reply")
			} else {
				note := i.str("progress_note")
				require(note != "" && len([]rune(note)) <= 240, 400, "progress note must be 1 to 240 characters")
				exec(ctx, t, "UPDATE task_cards SET progress_note=$3,updated_at=now() WHERE user_id=$1 AND id=$2", user, key, a.collaborationSummary(note, 240))
			}
			result = collaborationRow(ctx, t, user, key)
		})
		a.collaborationDispatcher().signal()
		jsonOut(w, 200, result)
	}
}

func resolvePaiTarget(ctx context.Context, q querier, user, to string) string {
	if to == "" || validID.MatchString(to) {
		return to
	}
	var count int
	var key string
	must(q.QueryRowContext(ctx, `SELECT count(*),coalesce(min(id),'') FROM (
		SELECT id FROM bots WHERE user_id=$1 AND deleted_at IS NULL AND deleting_at IS NULL
		AND lower(btrim(name))=lower(btrim($2)) LIMIT 2
	) matches`, user, to).Scan(&count, &key))
	require(count > 0, 404, "target Pai not found")
	require(count == 1, 409, "ambiguous Pai name; specify the Pai ID")
	return key
}

func (a *app) sendCollaboration(ctx context.Context, call callContext, i input) map[string]any {
	pass := call.pass()
	require(pass.execute, 403, "owner task turn required")
	require(i["root_origin"] == nil, 403, "协作来源由平台维护")
	user, to, key := call.Actor.UserID, i.str("to_bot_id"), i.str("collaboration_id")
	title, body, kind := i.str("title"), i.str("body"), i.str("kind")
	require(kind == "ask" || kind == "delegate", 400, "invalid collaboration kind")
	require(title != "" && len([]rune(title)) <= 120 && body != "", 400, "invalid collaboration title or body")
	argument(!overlong(body), 400, argInvalidLength, protocol.ChatTextCorrection)
	title = a.collaborationSummary(title, 120)
	var expectReply *bool
	if raw := i["expect_reply"]; raw != nil {
		require(json.Unmarshal(raw, &expectReply) == nil, 400, "expect_reply must be a boolean")
	}
	var result map[string]any
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		requireWorkspaceTurn(ctx, t, call)
		setResult := func(key string) {
			if !pass.internal {
				result = map[string]any{"collaboration": one(ctx, t, `SELECT id,task_id,description AS request_body,status FROM task_cards
 WHERE user_id=$1 AND id=$2 AND grant_ref=$3 AND task_id=$4`, user, key, call.IngressID, call.SourceTaskID)}
				return
			}
			result = map[string]any{"collaboration": collaborationRow(ctx, t, user, key)}
		}
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			require(exists(ctx, t, `SELECT FROM task_cards c JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id)
              WHERE c.user_id=$1 AND c.id=$2 AND c.from_bot_id=$3 AND c.origin_session_id=$4 AND b.deleted_at IS NULL AND b.deleting_at IS NULL`, user, saved, call.Bot, call.Session), 403, "collaboration access denied")
			setResult(saved)
			return
		}
		to = resolvePaiTarget(ctx, t, user, to)
		if g := call.images; g != nil {
			require(g.Recipient == to && g.Bot == call.Bot && g.Session == call.Session, 403, "image recipient mismatch")
			g.check(ctx, t, call.Actor)
			require(exists(ctx, t, `SELECT FROM bots WHERE user_id=$1 AND id=$2 AND host_node_id=$3 AND host_epoch=$4 AND deleted_at IS NULL AND deleting_at IS NULL`, user, to, g.Target, g.Epoch), 409, "image_target_changed")
		}
		task := a.resolveTaskAttachment(ctx, t, user, call.Bot, i, nil)
		call.checkIngressTarget(task)
		depends, targetTaskID := i.str("depends_on_id"), i.str("target_task_id")
		var target, worker string
		if key != "" {
			var originalBot, originalTask, priorDepends, priorKind, priorOrigin, priorTask string
			var callback bool
			err := t.QueryRowContext(ctx, `SELECT to_bot_id,coalesce(target_session_id,''),coalesce(target_task_id,''),coalesce(target_worker_id,''),
				coalesce(depends_on_id,''),purpose,need_callback,origin,coalesce(task_id,'') FROM task_cards
				WHERE user_id=$1 AND id=$2 AND from_bot_id=$3 AND origin_session_id=$4 FOR UPDATE`,
				user, safeID(key), call.Bot, call.Session).Scan(&originalBot, &target, &originalTask, &worker, &priorDepends, &priorKind, &callback, &priorOrigin, &priorTask)
			require(err != sql.ErrNoRows, 403, "collaboration access denied")
			must(err)
			require(to == "" || to == originalBot, 409, "follow-up must keep original Pai")
			require(priorOrigin == call.origin(), 403, "不同来源的来信请新建协作，不得提升原始授权")
			require(kind == priorKind && (depends == "" || depends == priorDepends), 409, "follow-up must keep original collaboration route")
			require(task == "" || task == priorTask, 409, "follow-up must keep original task")
			to, task = originalBot, priorTask
			if expectReply == nil {
				expectReply = &callback
			}
			if originalTask != "" {
				require(targetTaskID == "" || targetTaskID == originalTask, 409, "follow-up must keep original target task")
				require(exists(ctx, t, `SELECT 1 FROM items i JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
					WHERE i.user_id=$1 AND i.id=$2 AND i.bot_id=$3 AND i.session_id=$4 AND s.deleting_at IS NULL`, user, originalTask, originalBot, target), 409, "original target task unavailable")
				targetTaskID = originalTask
			}
		}
		if targetTask := i.str("target_task_id"); targetTask != "" {
			var targetBot string
			err := t.QueryRowContext(ctx, `SELECT bot_id FROM items WHERE user_id=$1 AND id=$2`, user, safeID(targetTask)).Scan(&targetBot)
			require(err != sql.ErrNoRows, 403, "target task unavailable")
			must(err)
			require(to == "" || to == targetBot, 403, "target task Pai mismatch")
			to = targetBot
		}
		safeID(to)
		require(to != call.Bot, 409, "cannot send a collaboration to yourself")
		require(exists(ctx, t, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL", user, to), 403, "target Pai access denied")
		directed := i["target_session_id"] != nil || i["target_worker_id"] != nil || i["target_task_id"] != nil
		if directed {
			selected, selectedWorker := resolveActiveTaskTarget(ctx, t, user, to, call.Session, i)
			require(key == "" || target == selected, 409, "follow-up must keep original collaboration route")
			target, worker = selected, selectedWorker
			if targetTaskID != "" && worker != "" {
				require(exists(ctx, t, "SELECT 1 FROM workers WHERE user_id=$1 AND id=$2 AND task_id=$3", user, worker, targetTaskID), 409, "follow-up worker must match original target task")
			}
		} else if key != "" {
			directed = targetTaskID != "" || worker != "" || !pass.internal
		}
		if depends != "" {
			require(exists(ctx, t, "SELECT 1 FROM task_cards WHERE user_id=$1 AND id=$2", user, safeID(depends)), 403, "dependency access denied")
		}
		{
			key = id()
			root, parent, depth := validateCollaborationParents(ctx, t, user, call.delegationParent(ctx, t), to)
			origin := call.origin()
			if root == "" {
				root = key
			} else {
				// Keep the chain's root immutable; if this input came from a
				// different channel do not append to an owner-authorized chain.
				var inherited string
				must(t.QueryRowContext(ctx, "SELECT origin FROM task_cards WHERE user_id=$1 AND id=$2", user, root).Scan(&inherited))
				require(inherited == origin, 403, "不同来源不可加入已有协作链")
			}
			if depends != "" && parent != "" {
				// A parent waits for its children, so a child cannot wait on a
				// live ancestor's receipt, even via other queued dependencies.
				require(!exists(ctx, t, `WITH RECURSIVE waits(id) AS (
					SELECT $2::text UNION SELECT unnest(array_remove(ARRAY[c.depends_on_id,k.id],NULL)) FROM waits w
					JOIN task_cards c ON c.user_id=$1 AND c.id=w.id LEFT JOIN task_cards k ON k.user_id=c.user_id AND k.parent_id=c.id AND k.status IN `+cardActive+`
					WHERE c.status IN `+cardActive+`) SELECT 1 FROM waits WHERE id=$3`, user, depends, parent), 409, "cyclic collaboration dependency")
			}
			if directed {
				require(exists(ctx, t, `SELECT FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND id=$3 AND closed_at IS NULL AND deleting_at IS NULL`, user, to, target), 409, "target conversation unavailable")
			} else if pass.internal {
				target = a.collaborationTarget(ctx, t, call, to)
			} else {
				target = id()
				exec(ctx, t, `INSERT INTO bot_sessions(id,user_id,bot_id,title,source_bot_id,collaboration_id) VALUES($1,$2,$3,$4,$5,$6)`, target, user, to, textPreview(title, sessionTitleLimit), call.Bot, key)
			}
			if task == "" && targetTaskID != "" {
				task = targetTaskID
				checkCollaborationParent(ctx, t, user, task)
			}
			if task == "" {
				task = a.insertTask(ctx, t, user, call.Bot, call.Session, "doing", input{"title": mustJSON(textPreview(title, 120))})
			}
			message := id()
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at) VALUES($1,$2,'assistant','',jsonb_build_object('activity_turn_id',$3::text),clock_timestamp())`, message, call.Session, call.Turn)
			exec(ctx, t, `INSERT INTO task_cards(id,user_id,purpose,from_bot_id,origin_session_id,origin_message_id,to_bot_id,target_session_id,depends_on_id,root_id,parent_id,depth,title,description,origin,task_id,need_callback,target_task_id,target_worker_id,attachments,grant_ref)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,nullif($9,''),$10,nullif($11,''),$12,$13,$14,$15,nullif($16,''),coalesce($17,true),nullif($18,''),nullif($19,''),$20,nullif($21,''))`, key, user, kind, call.Bot, call.Session, message, to, target, depends, root, parent, depth, title, body, origin, task, expectReply, targetTaskID, worker, cardAttachments(ctx, t, call, i), call.IngressID)
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input) VALUES($1,$2,'assistant','',clock_timestamp(),jsonb_strip_nulls(jsonb_build_object('card_id',$1::text,'image_delivery',$3::jsonb)))`, key, target, string(mustJSON(call.images)))
		}
		touchTask(ctx, t, user, task, call.Session)
		setResult(key)
		receipt.save(ctx, t, key)
	})
	a.collaborationDispatcher().signal()
	return result
}

func requireCardBudget(ctx context.Context, t *sql.Tx, user, root string) {
	require(exists(ctx, t, `SELECT FROM task_cards WHERE user_id=$1 AND id=$2 AND created_at>=now()-interval '24 hours'
 AND NOT EXISTS(SELECT FROM task_cards WHERE user_id=$1 AND root_id=$2 AND kind='request' OFFSET 15)`, user, root), 409, "CARD_BUDGET_EXCEEDED: this request reached its card or time limit; no further work can be attached")
}

func (c callContext) delegationParent(ctx context.Context, t *sql.Tx) string {
	return turnCollaboration(ctx, t, c.Actor.UserID, c.Session, c.Turn)
}

func validateCollaborationParents(ctx context.Context, t *sql.Tx, user, owner, to string) (root, parent string, depth int) {
	var status string
	err := t.QueryRowContext(ctx, `SELECT root_id,id,depth,status FROM task_cards WHERE user_id=$1 AND id=$2`, user, owner).Scan(&root, &parent, &depth, &status)
	if err == sql.ErrNoRows {
		return "", "", 1
	}
	must(err)
	require(status == "running", 409, "parent collaboration is closed")
	requireCardBudget(ctx, t, user, root)
	require(depth < 3, 409, "collaboration depth limit")
	require(!exists(ctx, t, `WITH RECURSIVE path AS (
		SELECT id,coalesce(reply_to_card_id,parent_id) AS parent_id,to_bot_id,from_bot_id FROM task_cards WHERE user_id=$1 AND id=$2 UNION ALL
		SELECT c.id,coalesce(c.reply_to_card_id,c.parent_id),c.to_bot_id,c.from_bot_id FROM path x JOIN task_cards c ON c.user_id=$1 AND c.id=x.parent_id)
		SELECT 1 FROM path WHERE to_bot_id=$3 OR from_bot_id=$3`, user, parent, to), 409, "collaboration cycle")
	return root, parent, depth + 1
}

func collaborationBlocked(ctx context.Context, t *sql.Tx, user, key, session string) bool {
	return exists(ctx, t, `SELECT 1 FROM `+deliveryCards+` c JOIN bot_sessions s ON (s.user_id,s.id)=(c.user_id,c.delivery_session_id)
		WHERE c.user_id=$1 AND c.id=$2 AND s.id=$3 AND `+collaborationHasPending, user, key, session)
}

// The same CAS is used by cards.finish and a natural model return.
func completeCollaboration(ctx context.Context, t *sql.Tx, user, key, status, summary, source string) {
	if status == "completed" {
		status = "done"
	}
	var task string
	var callback, paired bool
	err := t.QueryRowContext(ctx, `UPDATE task_cards SET status=$3,result_summary=$4
 WHERE user_id=$1 AND id=$2 AND status='running' AND to_kind='pai'
 RETURNING coalesce(task_id,''),need_callback,from_kind='pai' AND origin='owner_workbench' AND grant_ref IS NULL`,
		user, key, status, summary).Scan(&task, &callback, &paired)
	mustUnlessNoRows(err)
	if callback {
		refreshEndedCards(ctx, t, user, "id=$2", key)
	}
	if err == nil && status == "done" {
		returnResults(ctx, t, user, key)
	} else if err == nil && status == "failed" {
		// cards.finish can explicitly report a business failure. Record the
		// source on the recipient's private request, never infer it from prose.
		exec(ctx, t, `UPDATE session_messages SET queue_input=queue_input||jsonb_build_object('receipt_source',$3::text)
 WHERE id=$2 AND queue_input->>'card_id'=$2 AND session_id=(SELECT target_session_id FROM task_cards WHERE user_id=$1 AND id=$2)`, user, key, source)
	}
	if callback && paired && (status == "done" || source == "reply") {
		// The return already exists. Anchor that same edge in its sender's
		// private topic without a second delivery, model turn or notification.
		exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,created_at,queue_input)
 SELECT c.id,c.origin_session_id,'assistant','',c.created_at,jsonb_build_object('card_id',c.id)
 FROM task_cards c JOIN session_messages m ON m.id=c.origin_message_id
 WHERE c.user_id=$1 AND c.reply_to_card_id=$2 AND c.origin_session_id IS NOT NULL`, user, key)
	}
	retireImages(ctx, t, user)
	cancelDispatchTask(ctx, t, user, task)
}
