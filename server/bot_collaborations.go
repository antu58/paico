package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

const collaborationActive = "('queued','running','waiting_user')"

const collaborationSelect = `SELECT c.id,c.kind,c.from_bot_id,f.name AS from_bot_name,c.origin_session_id,c.origin_message_id,
	c.to_bot_id,b.name AS to_bot_name,c.target_session_id,c.project_id,p.code AS project_code,c.depends_on_id,c.parent_id,c.root_id,c.depth,c.root_origin,
	c.status,c.title,c.request_body,c.progress_note,c.result_summary,c.error_message,c.created_at,c.started_at,c.updated_at,c.completed_at,c.task_id,c.expect_reply,
	greatest(0, floor(extract(epoch from coalesce(c.completed_at,clock_timestamp())-coalesce(c.started_at,c.created_at))))::bigint AS elapsed_seconds,
	CASE WHEN c.status='queued' AND d.status IN ` + collaborationActive + ` THEN 'dependency'
	     WHEN c.status='waiting_user' THEN 'waiting_user' ELSE '' END AS blocked_reason
	FROM bot_collaborations c JOIN bots f ON (f.user_id,f.id)=(c.user_id,c.from_bot_id)
	JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id)
	LEFT JOIN projects p ON (p.user_id,p.id)=(c.user_id,c.project_id)
	LEFT JOIN bot_collaborations d ON (d.user_id,d.id)=(c.user_id,c.depends_on_id)
	WHERE c.user_id=$1`

var collabSecretPattern = regexp.MustCompile(`(?i)\b(?:sk-[a-z0-9_-]{12,}|gh[pousr]_[a-z0-9_]{16,}|eyJ[a-zA-Z0-9_-]+\.eyJ[a-zA-Z0-9_-]+\.[a-zA-Z0-9_-]+)\b`)

var collabCredentialField = regexp.MustCompile(`(?i)(["']?\b(?:access[_-]?token|refresh[_-]?token|client[_-]?secret|api[_-]?key|token|password|passwd|secret|authorization|cookie)\b["']?\s*[:=]\s*)(?:"[^"]*"|'[^']*'|[^\s,;&}]+)`)

func (a *app) receiptSafeText(s string) string {
	s = collabSecretPattern.ReplaceAllString(redactWebhookText(s, a.runtimeSecret), "[redacted]")
	return collabCredentialField.ReplaceAllString(s, "${1}[redacted]")
}

func (a *app) collaborationSummary(s string, limit int) string {
	return textPreview(strings.Join(strings.Fields(a.receiptSafeText(s)), " "), limit)
}

func collaborationRow(ctx context.Context, q querier, user, key string) json.RawMessage {
	return one(ctx, q, collaborationSelect+" AND c.id=$2", user, key)
}

func collaborationList(ctx context.Context, q querier, user, bot, direction, project, key string, active bool) json.RawMessage {
	require(direction == "" || direction == "sent" || direction == "received" || direction == "all", 400, "invalid direction")
	require(bot != "" || direction == "" || direction == "all", 400, "bot_id required for direction")
	if key != "" {
		safeID(key)
		require(exists(ctx, q, "SELECT 1 FROM bot_collaborations WHERE user_id=$1 AND id=$2", user, key), 403, "collaboration access denied")
	}
	return many(ctx, q, collaborationSelect+`
		AND ($2='' OR ($3<>'received' AND c.from_bot_id=$2) OR ($3<>'sent' AND c.to_bot_id=$2))
		AND ($4='' OR p.code=$4) AND ($5='' OR c.id=$5) AND (NOT $6 OR c.status IN `+collaborationActive+`)
		ORDER BY c.created_at DESC,c.id`, user, bot, direction, strings.ToUpper(project), key, active)
}

func (a *app) listCollaborations(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	q := r.URL.Query()
	jsonOut(w, 200, map[string]any{"items": collaborationList(r.Context(), a.db, who(r).UserID, q.Get("bot_id"), q.Get("direction"), q.Get("project_code"), q.Get("collaboration_id"), q.Get("active_only") == "true")})
}

func (a *app) cancelCollaborationHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	jsonOut(w, 200, a.cancelCollaboration(r.Context(), who(r), nil, safeID(r.PathValue("id"))))
}

func collaborationCapability(ctx context.Context, q querier, call callContext) {
	if call.IngressID != "" {
		require(ingressLive(ctx, q, call), 403, "request no longer active")
	}
	if call.workspaceMode() == "continuation" {
		require(liveContinuation(ctx, q, call), 403, "continuation expired")
	}
	require(call.Permission == "plain_chat" && (!call.External || call.IM || call.Webhook.ID != "") && call.Project == "" && call.Session != "" && call.Turn != "", 403, "active owner conversation required")
	if call.Webhook.ID != "" {
		require(webhookTurnValid(ctx, q, call.Webhook, call.Actor, call.Bot, call.Session, call.Turn, true), 403, "writable webhook turn required")
	}
	require(exists(ctx, q, `SELECT 1 FROM bot_sessions s JOIN users u ON u.id=s.user_id JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
		WHERE s.user_id=$1 AND u.subject=$2 AND s.id=$3 AND s.bot_id=$4 AND s.active_turn_id=$5 AND s.deleting_at IS NULL
		AND b.deleted_at IS NULL AND b.deleting_at IS NULL
		AND (NOT $6 OR EXISTS(SELECT 1 FROM connector_inbox i JOIN connectors c ON (c.user_id,c.id,c.bot_id,c.app_id)=(i.user_id,i.connector_id,i.bot_id,i.source_app_id)
			WHERE i.session_id=s.id AND i.turn_id=s.active_turn_id AND i.state='running' AND c.enabled))`, call.Actor.UserID, call.Actor.Subject, call.Session, call.Bot, call.Turn, call.IM), 403, "conversation access expired")
}

func (a *app) collaborationTool(w http.ResponseWriter, ctx context.Context, tool string, call callContext, i input) {
	user := call.Actor.UserID
	collaborationCapability(ctx, a.db, call)
	switch tool {
	case "send_to_bot":
		jsonOut(w, http.StatusAccepted, a.sendCollaboration(ctx, call, i))
	case "inspect_worker_progress":
		a.inspectWorkerProgress(w, ctx, call, safeID(i.str("worker_id")))
	case "list_workers":
		session, worker := i.str("session_id"), i.str("worker_id")
		if session != "" {
			require(session == call.Session || call.IM && exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND id=$3", user, call.Bot, session), 403, "task session access denied")
		}
		if worker != "" {
			require(exists(ctx, a.db, "SELECT 1 FROM workers WHERE user_id=$1 AND bot_id=$2 AND id=$3", user, call.Bot, safeID(worker)), 403, "task access denied")
		}
		items := many(ctx, a.db, `SELECT w.id AS worker_id,w.node_id,COALESCE(NULLIF(n.alias, ''), n.name) AS node_name,w.session_id,w.engine,w.status,left(w.task,240) AS task_summary,CASE WHEN w.session_id=$6 AND w.status IN ('succeeded','failed','canceled') THEN left(w.log_summary,1600) END AS log_summary,
			greatest(0, floor(extract(epoch from (CASE WHEN w.status IN ('queued','running','waiting_user') THEN clock_timestamp() ELSE w.updated_at END)-w.created_at)))::bigint AS elapsed_seconds,
			w.status='waiting_user' AS needs_you,w.pending_question_id FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
			WHERE w.user_id=$1 AND w.bot_id=$2 AND ($3='' OR w.session_id=$3) AND ($4='' OR w.id=$4) AND (NOT $5 OR w.status IN ('queued','running','waiting_user')) ORDER BY w.created_at DESC,w.id`, user, call.Bot, session, worker, i.yes("active_only"), call.Session)
		var observed []map[string]any
		must(json.Unmarshal(items, &observed))
		var terminal []string
		for _, row := range observed {
			if row["session_id"] == call.Session && (row["status"] == "succeeded" || row["status"] == "failed" || row["status"] == "canceled") {
				terminal = append(terminal, row["worker_id"].(string))
				if s, ok := row["log_summary"].(string); ok {
					row["log_summary"] = a.receiptSafeText(s)
				}
			}
		}
		a.observeWorkers(ctx, call, terminal)
		jsonOut(w, 200, map[string]any{"items": observed})
	case "list_collaborations":
		jsonOut(w, 200, map[string]any{"items": collaborationList(ctx, a.db, user, call.Bot, i.str("direction"), i.str("project_code"), i.str("collaboration_id"), i.yes("active_only"))})
	case "cancel_collaboration":
		jsonOut(w, 200, a.cancelCollaboration(ctx, call.Actor, &call, safeID(i.str("collaboration_id"))))
	case "reply_collaboration", "update_collaboration_progress":
		key := safeID(i.str("collaboration_id"))
		var result json.RawMessage
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, user)
			collaborationCapability(ctx, t, call)
			require(exists(ctx, t, `SELECT 1 FROM bot_collaborations WHERE user_id=$1 AND id=$2 AND to_bot_id=$3 AND target_session_id=$4`, user, key, call.Bot, call.Session), 403, "only the receiving conversation can reply")
			require(exists(ctx, t, "SELECT 1 FROM bot_collaborations WHERE user_id=$1 AND id=$2 AND status IN ('running','waiting_user')", user, key), 409, "collaboration is not running")
			if tool == "reply_collaboration" {
				status, summary := i.str("status"), a.collaborationSummary(i.str("summary"), 1200)
				require((status == "completed" || status == "failed") && summary != "", 400, "status and summary required")
				require(!hasQueuedCollaborationRequest(ctx, t, user, key), 409, "a follow-up request is queued")
				if status == "failed" {
					require(!collaborationBlocked(ctx, t, user, key, call.Session), 409, "请等待下游结果后再报告失败")
				}
				completeCollaboration(ctx, t, user, key, status, summary)
			} else {
				note := i.str("progress_note")
				require(note != "" && len([]rune(note)) <= 240, 400, "progress note must be 1 to 240 characters")
				exec(ctx, t, "UPDATE bot_collaborations SET progress_note=$3,updated_at=now() WHERE user_id=$1 AND id=$2", user, key, a.collaborationSummary(note, 240))
				syncCollaboration(ctx, t, user, key, orderChange)
			}
			result = collaborationRow(ctx, t, user, key)
		})
		a.collaborationDispatcher().signal()
		jsonOut(w, 200, result)
	}
}

func enqueueCollaborationTurn(ctx context.Context, t *sql.Tx, user, key, session, kind, body, worker string, targetTasks ...string) {
	queueID := id()
	exec(ctx, t, `INSERT INTO bot_collaboration_turns(id,user_id,collaboration_id,session_id,kind,body) VALUES($1,$2,$3,$4,$5,$6)`, queueID, user, key, session, kind, body)
	if kind == "request" {
		storeTargetedRequest(ctx, t, queueID, worker, "")
		if len(targetTasks) > 0 && targetTasks[0] != "" {
			exec(ctx, t, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{source,target_task_id}',to_jsonb($2::text)) WHERE id=$1`, queueID, targetTasks[0])
		}
	}
}

// Publish a targeted request as soon as it is accepted, even while the
// original conversation is busy. Its collaboration row controls admission.
func storeTargetedRequest(ctx context.Context, t *sql.Tx, queueID, worker, previousTurn string) {
	exec(ctx, t, `WITH added AS (INSERT INTO session_messages(id,session_id,role,content,status,queue_input,created_at)
		SELECT q.id,q.session_id,'user',q.body,'queued',
		    jsonb_build_object('source',coalesce(previous.queue_input->'source',jsonb_strip_nulls(jsonb_build_object(
		        'kind','collaboration','channel','session','session_id',c.origin_session_id,
		        'bot_id',c.from_bot_id,'bot_name',b.name,'collaboration_id',c.id,'project_id',c.project_id,'worker_id',nullif($2,''),'root_origin',c.root_origin)))),q.created_at
		FROM bot_collaboration_turns q JOIN bot_collaborations c ON (c.user_id,c.id)=(q.user_id,q.collaboration_id)
		JOIN bot_sessions s ON (s.user_id,s.id)=(q.user_id,q.session_id)
		JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.from_bot_id)
		LEFT JOIN session_messages previous ON previous.session_id=q.session_id AND previous.turn_id=nullif($3,'') AND previous.role='user'
		WHERE q.id=$1 AND q.kind='request' AND s.collaboration_id IS DISTINCT FROM c.id ON CONFLICT(id) DO NOTHING RETURNING session_id,content,created_at)
		UPDATE bot_sessions s SET last_message_at=added.created_at,last_message_preview=left(added.content,160),updated_at=clock_timestamp() FROM added WHERE s.id=added.session_id`, queueID, worker, previousTurn)
}

func (a *app) sendCollaboration(ctx context.Context, call callContext, i input) map[string]any {
	require(taskWriteAllowed(call), 403, "owner task turn required")
	require(i["root_origin"] == nil, 403, "协作来源由平台维护")
	user, to, key := call.Actor.UserID, i.str("to_bot_id"), i.str("collaboration_id")
	title, body, kind := i.str("title"), i.str("body"), i.str("kind")
	require(kind == "ask" || kind == "delegate", 400, "invalid collaboration kind")
	require(title != "" && len([]rune(title)) <= 120 && body != "" && len([]rune(body)) <= 32000, 400, "invalid collaboration title or body")
	title = a.collaborationSummary(title, 120)
	var expectReply *bool
	if raw := i["expect_reply"]; raw != nil {
		require(json.Unmarshal(raw, &expectReply) == nil, 400, "expect_reply must be a boolean")
	}
	var result, inFlight json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		collaborationCapability(ctx, t, call)
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			var project string
			err := t.QueryRowContext(ctx, `SELECT coalesce(c.project_id,''),c.to_bot_id FROM bot_collaborations c JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id)
              WHERE c.user_id=$1 AND c.id=$2 AND c.from_bot_id=$3 AND c.origin_session_id=$4 AND b.deleted_at IS NULL AND b.deleting_at IS NULL`, user, saved, call.Bot, call.Session).Scan(&project, &to)
			require(err != sql.ErrNoRows, 403, "collaboration access denied")
			must(err)
			if project != "" && (i.str("task_id") != "" || i.str("task_code") != "" || i.str("target_task_id") != "") {
				require(a.projectAccess(ctx, t, call.Actor, project, call.Bot), 403, "Pai project access required")
			}
			result = collaborationRow(ctx, t, user, saved)
			inFlight = many(ctx, t, collaborationSelect+` AND c.id<>$2 AND c.status IN `+collaborationActive+` AND (c.to_bot_id=$3 OR ($4<>'' AND c.project_id=$4)) ORDER BY c.created_at,c.id`, user, saved, to, project)
			return
		}
		targetTaskID := i.str("target_task_id")
		if key != "" {
			var originalBot, originalTask, originalSession string
			err := t.QueryRowContext(ctx, `SELECT c.to_bot_id,c.target_session_id,coalesce((SELECT m.queue_input->'source'->>'target_task_id'
				FROM session_messages m WHERE m.session_id=c.target_session_id AND m.queue_input->'source'->>'collaboration_id'=c.id
				AND coalesce(m.queue_input->'source'->>'target_task_id','')<>'' ORDER BY m.created_at,m.id LIMIT 1),'')
				FROM bot_collaborations c WHERE c.user_id=$1 AND c.id=$2 AND c.from_bot_id=$3 AND c.origin_session_id=$4`,
				user, safeID(key), call.Bot, call.Session).Scan(&originalBot, &originalSession, &originalTask)
			require(err != sql.ErrNoRows, 403, "collaboration access denied")
			must(err)
			require(to == "" || to == originalBot, 409, "follow-up must keep original Pai")
			to = originalBot
			if originalTask != "" {
				require(targetTaskID == "" || targetTaskID == originalTask, 409, "follow-up must keep original target task")
				require(exists(ctx, t, `SELECT 1 FROM items i JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
					WHERE i.user_id=$1 AND i.id=$2 AND i.bot_id=$3 AND i.session_id=$4 AND s.deleting_at IS NULL`, user, originalTask, originalBot, originalSession), 409, "original target task unavailable")
				targetTaskID = originalTask
			}
		}
		if targetTask := i.str("target_task_id"); targetTask != "" {
			var targetBot string
			err := t.QueryRowContext(ctx, `SELECT bot_id FROM items WHERE user_id=$1 AND id=$2 AND status IN `+taskActive, user, safeID(targetTask)).Scan(&targetBot)
			require(err != sql.ErrNoRows, 403, "target task unavailable")
			must(err)
			require(to == "" || to == targetBot, 403, "target task Pai mismatch")
			to = targetBot
		}
		safeID(to)
		require(to != call.Bot, 409, "cannot send a collaboration to yourself")
		require(exists(ctx, t, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL", user, to), 403, "target Pai access denied")
		project, depends, target := "", i.str("depends_on_id"), ""
		if code := i.str("project_code"); code != "" {
			err := t.QueryRowContext(ctx, "SELECT id FROM projects WHERE user_id=$1 AND code=$2", user, strings.ToUpper(code)).Scan(&project)
			require(err != sql.ErrNoRows, 403, "project access denied")
			must(err)
		}
		directed := i["target_session_id"] != nil || i["target_worker_id"] != nil || i["target_task_id"] != nil
		selected, worker := "", ""
		if directed {
			selected, project, worker = resolveActiveTaskTarget(ctx, t, user, to, call.Session, i, true)
			if targetTaskID != "" && worker != "" {
				require(exists(ctx, t, "SELECT 1 FROM workers WHERE user_id=$1 AND id=$2 AND task_id=$3", user, worker, targetTaskID), 409, "follow-up worker must match original target task")
			}
		}
		var task string
		task, project = resolveTaskAttachment(ctx, t, user, call.Bot, project, i)
		if project != "" && (task != "" || i.str("target_task_id") != "") {
			require(a.projectAccess(ctx, t, call.Actor, project, call.Bot), 403, "Pai project access required")
		}
		if depends != "" {
			require(exists(ctx, t, "SELECT 1 FROM bot_collaborations WHERE user_id=$1 AND id=$2", user, safeID(depends)), 403, "dependency access denied")
		}
		if key != "" {
			var priorProject, priorDepends, priorKind, priorStatus, priorOrigin, priorTask string
			err := t.QueryRowContext(ctx, `SELECT target_session_id,coalesce(project_id,''),coalesce(depends_on_id,''),kind,status,root_origin,coalesce(task_id,'') FROM bot_collaborations
				WHERE user_id=$1 AND id=$2 AND from_bot_id=$3 AND origin_session_id=$4 AND to_bot_id=$5 FOR UPDATE`, user, safeID(key), call.Bot, call.Session, to).Scan(&target, &priorProject, &priorDepends, &priorKind, &priorStatus, &priorOrigin, &priorTask)
			require(err != sql.ErrNoRows, 403, "collaboration access denied")
			must(err)
			require(priorOrigin == call.downstreamOrigin(), 403, "不同来源的来信请新建协作，不得提升原始授权")
			require((!directed || target == selected) && kind == priorKind && (project == "" || project == priorProject) && (depends == "" || depends == priorDepends), 409, "follow-up must keep original collaboration route")
			project = priorProject
			require(task == "" || task == priorTask, 409, "follow-up must keep original task")
			task = priorTask
			// A completed request can receive another turn.
			// An in-progress request preserves the active claim and confirmation.
			if priorStatus == "completed" || priorStatus == "failed" || priorStatus == "canceled" {
				if task != "" {
					checkCollaborationParent(ctx, t, user, task)
				}
				validateCollaborationParents(ctx, t, user, call.Session, call.Turn, to)
				exec(ctx, t, `UPDATE bot_collaborations SET status=CASE WHEN EXISTS(
					SELECT 1 FROM bot_sessions s WHERE (s.user_id,s.id)=(bot_collaborations.user_id,bot_collaborations.target_session_id) AND s.collaboration_id=bot_collaborations.id AND s.needs_you
				) THEN 'waiting_user' ELSE 'queued' END,started_at=NULL,completed_at=NULL,result_summary='',error_message='',progress_note='',fallback_summary=NULL,
					expect_reply=coalesce($3,expect_reply),updated_at=now() WHERE user_id=$1 AND id=$2`, user, key, expectReply)
				syncCollaboration(ctx, t, user, key, orderReopened)
			} else if expectReply != nil {
				exec(ctx, t, `UPDATE bot_collaborations SET expect_reply=$3,updated_at=now()
					WHERE user_id=$1 AND id=$2 AND expect_reply<>$3`, user, key, *expectReply)
				syncCollaboration(ctx, t, user, key, orderChange)
			}
			if expectReply != nil && !*expectReply {
				// Drop a previous round's undelivered receipts, but do not interrupt
				// an already claimed turn (which may itself be sending this follow-up).
				exec(ctx, t, `DELETE FROM bot_collaboration_turns WHERE user_id=$1 AND collaboration_id=$2 AND kind='receipt' AND turn_id IS NULL`, user, key)
			}
		} else {
			key = id()
			root, parent, depth := validateCollaborationParents(ctx, t, user, call.Session, call.Turn, to)
			origin := call.downstreamOrigin()
			if root == "" {
				root = key
			} else {
				// Keep the chain's root immutable; if this input came from a
				// different channel do not append to an owner-authorized chain.
				var inherited string
				must(t.QueryRowContext(ctx, "SELECT root_origin FROM bot_collaborations WHERE user_id=$1 AND id=$2", user, root).Scan(&inherited))
				require(inherited == origin, 403, "不同来源不可加入已有协作链")
			}
			if depends != "" && parent != "" {
				// A parent waits for its children, so a child cannot wait on a
				// live ancestor's receipt, even via other queued dependencies.
				require(!exists(ctx, t, `WITH RECURSIVE waits(id) AS (
					SELECT $2::text UNION SELECT unnest(array_remove(ARRAY[c.depends_on_id,k.id],NULL)) FROM waits w
					JOIN bot_collaborations c ON c.user_id=$1 AND c.id=w.id LEFT JOIN bot_collaborations k ON k.user_id=c.user_id AND k.parent_id=c.id AND k.status IN `+collaborationActive+`
					WHERE c.status IN `+collaborationActive+`) SELECT 1 FROM waits WHERE id=$3`, user, depends, parent), 409, "cyclic collaboration dependency")
			}
			target = selected
			if !directed {
				target = id()
				d := a.platformChatDefaults()
				exec(ctx, t, `INSERT INTO bot_sessions(id,user_id,bot_id,title,source_bot_id,collaboration_id,chat_engine,chat_model,chat_thinking) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)`, target, user, to, title, call.Bot, key, d.Engine, d.Model, d.Thinking)
			}
			if task == "" && targetTaskID != "" {
				task = targetTaskID
				checkCollaborationParent(ctx, t, user, task)
			}
			if task == "" {
				task = a.insertTask(ctx, t, user, project, call.Bot, call.Session, "doing", input{"title": mustJSON(textPreview(title, 120))})
			}
			message := id()
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at) VALUES($1,$2,'assistant','',jsonb_build_object('activity_turn_id',$3::text),clock_timestamp())`, message, call.Session, call.Turn)
			exec(ctx, t, `INSERT INTO bot_collaborations(id,user_id,kind,from_bot_id,origin_session_id,origin_message_id,to_bot_id,target_session_id,project_id,depends_on_id,root_id,parent_id,depth,status,title,request_body,root_origin,task_id,expect_reply)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,nullif($9,''),nullif($10,''),$11,nullif($12,''),$13,'queued',$14,$15,$16,nullif($17,''),coalesce($18,true))`, key, user, kind, call.Bot, call.Session, message, to, target, project, depends, root, parent, depth, title, body, origin, task, expectReply)
			syncCollaboration(ctx, t, user, key, orderNew)
		}
		tagReceiptGroup(ctx, t, call, key)
		touchTask(ctx, t, user, task, call.Session)
		inFlight = many(ctx, t, collaborationSelect+` AND c.id<>$2 AND c.status IN `+collaborationActive+` AND (c.to_bot_id=$3 OR ($4<>'' AND c.project_id=$4)) ORDER BY c.created_at,c.id`, user, key, to, project)
		enqueueCollaborationTurn(ctx, t, user, key, target, "request", body, worker, targetTaskID)
		result = collaborationRow(ctx, t, user, key)
		receipt.save(ctx, t, key)
	})
	a.collaborationDispatcher().signal()
	return map[string]any{"collaboration": result, "in_flight": inFlight}
}

func validateCollaborationParents(ctx context.Context, t *sql.Tx, user, session, turn, to string) (root, parent string, depth int) {
	var status string
	owner := turnCollaboration(ctx, t, user, session, turn)
	err := t.QueryRowContext(ctx, `SELECT root_id,id,depth,status FROM bot_collaborations WHERE user_id=$1 AND id=$2`, user, owner).Scan(&root, &parent, &depth, &status)
	if err == sql.ErrNoRows {
		return "", "", 1
	}
	must(err)
	require(status == "running" || status == "waiting_user", 409, "parent collaboration is closed")
	require(depth < 3, 409, "collaboration depth limit")
	require(!exists(ctx, t, `WITH RECURSIVE path AS (
		SELECT id,parent_id,to_bot_id,from_bot_id FROM bot_collaborations WHERE user_id=$1 AND id=$2 UNION ALL
		SELECT c.id,c.parent_id,c.to_bot_id,c.from_bot_id FROM path x JOIN bot_collaborations c ON c.user_id=$1 AND c.id=x.parent_id)
		SELECT 1 FROM path WHERE to_bot_id=$3 OR from_bot_id=$3`, user, parent, to), 409, "collaboration cycle")
	return root, parent, depth + 1
}

func collaborationBlocked(ctx context.Context, t *sql.Tx, user, key, session string) bool {
	return exists(ctx, t, `SELECT 1 FROM bot_collaborations c JOIN bot_sessions s ON (s.user_id,s.id)=(c.user_id,c.target_session_id)
		WHERE c.user_id=$1 AND c.id=$2 AND s.id=$3 AND `+collaborationHasPending, user, key, session)
}

func (a *app) finishCollaborationResponse(ctx context.Context, t *sql.Tx, user, session, key, reply string) {
	if key == "" || !exists(ctx, t, `SELECT 1 FROM bot_collaborations WHERE user_id=$1 AND id=$2 AND target_session_id=$3 AND status IN ('running','waiting_user')`, user, key, session) {
		return
	}
	summary := a.collaborationSummary(reply, 1200)
	if collaborationBlocked(ctx, t, user, key, session) {
		exec(ctx, t, "UPDATE bot_collaborations SET fallback_summary=$3 WHERE user_id=$1 AND id=$2", user, key, summary)
		return
	}
	completeCollaboration(ctx, t, user, key, "completed", summary)
}

func hasQueuedCollaborationRequest(ctx context.Context, t *sql.Tx, user, key string) bool {
	return exists(ctx, t, "SELECT 1 FROM bot_collaboration_turns WHERE user_id=$1 AND collaboration_id=$2 AND kind='request' AND turn_id IS NULL", user, key)
}

// Publish the terminal card and release dependencies, with an origin turn only when requested.
func completeCollaboration(ctx context.Context, t *sql.Tx, user, key, status, summary string) {
	var session, title string
	var expectReply bool
	err := t.QueryRowContext(ctx, `UPDATE bot_collaborations SET status=$3,result_summary=$4,error_message=CASE WHEN $3='failed' THEN $4 ELSE '' END,
		fallback_summary=NULL,completed_at=now(),updated_at=now() WHERE user_id=$1 AND id=$2 AND status IN `+collaborationActive+`
		RETURNING origin_session_id,title,expect_reply`, user, key, status, summary).Scan(&session, &title, &expectReply)
	if err == sql.ErrNoRows {
		return
	}
	must(err)
	syncCollaboration(ctx, t, user, key, orderReceipt)
	if expectReply {
		enqueueCollaborationTurn(ctx, t, user, key, session, "receipt", localized(userLanguage(ctx, t, user), "协作回执 · ", "Collaboration result · ")+title+" ("+status+")\n"+summary, "")
	}
}
