package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
)

const activeProjectTaskError = "请先完成或取消仍在推进的项目任务"

const taskActive = "('planned','todo','doing','needs-you','blocked')"
const taskInProgress = "('doing','needs-you','blocked')"

var taskCodePattern = regexp.MustCompile(`^[Tt]-[0-9]+$`)

// Resolve inside the account; this never grants project or Pai permissions.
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

// Activities are a projection of the existing execution records, not a second
// lifecycle. Terminal linked activities remain visible as recent history.
const taskActivities = `SELECT w.id,w.project_id,w.task_id,w.bot_id,w.session_id,'device_run' AS activity_type,w.status,
	coalesce(nullif(w.log_summary,''),nullif(w.task_description,''),w.task_title) AS summary,
	w.node_id,n.name AS node_name,n.alias AS node_alias,NULL::text AS target_bot_id,NULL::text AS target_bot_name,w.updated_at,w.message_id,w.task_title AS action_title
	FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id) WHERE w.user_id=$1
	UNION ALL SELECT c.id,c.project_id,c.task_id,c.from_bot_id,c.origin_session_id,'collaboration',c.status,
	coalesce(nullif(c.result_summary,''),nullif(c.error_message,''),nullif(c.progress_note,''),c.title),
	NULL,NULL,NULL,c.to_bot_id,b.name,c.updated_at,c.origin_message_id,c.title FROM bot_collaborations c
	JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id) WHERE c.user_id=$1`

const taskSelect = `SELECT i.id,i.code,p.id AS project_id,p.code AS project_code,p.name AS project_name,
	i.bot_id,coalesce(b.name,'') AS bot_name,i.session_id,coalesce(s.title,'') AS session_title,
	i.title,i.description,i.summary,i.status,i.created_at,i.updated_at,i.closed_at,
	coalesce((SELECT json_agg(a ORDER BY a.updated_at DESC,a.id) FROM (
	 SELECT id,id AS activity_id,task_id,activity_type,status,summary,node_id,node_name,node_alias,target_bot_id,target_bot_name,updated_at,bot_id,session_id,message_id,action_title,
        NULL::text AS approval_id,NULL::text AS expires_at,NULL::text AS decision_kind
	 FROM (` + taskActivities + `) a WHERE a.task_id=i.id
	 UNION ALL SELECT m.id,m.id,i.id,'needs_you',coalesce(m.card_status,'needs-you'),
        coalesce(m.question_card->>'description',m.question_card->>'title','需要主人确认'),
        NULL,NULL,NULL,NULL,NULL,m.created_at,owner.bot_id,m.session_id,m.id,NULL,
        m.question_card->>'approval_id',m.question_card->>'expires_at',m.question_card->>'kind'
     FROM session_messages m JOIN bot_sessions owner ON owner.id=m.session_id
     WHERE owner.user_id=i.user_id AND m.question_card->>'task_id'=i.id AND m.question_card->>'kind'<>'bot-collaboration'
     UNION ALL SELECT i.id,i.id,i.id,'needs_you','needs-you',coalesce(nullif(i.summary,''),'需要主人确认'),
        NULL,NULL,NULL,NULL,NULL,i.updated_at,i.bot_id,i.session_id,NULL,NULL,NULL,NULL,NULL
     WHERE i.status='needs-you' AND NOT EXISTS (SELECT 1 FROM session_messages m
         WHERE m.question_card->>'task_id'=i.id AND m.card_status IS NULL AND m.question_card->>'kind'<>'bot-collaboration')
	 ORDER BY updated_at DESC,id LIMIT 50) a),'[]') AS activities
	FROM items i LEFT JOIN projects p ON (p.user_id,p.id)=(i.user_id,i.project_id)
	LEFT JOIN bots b ON (b.user_id,b.id)=(i.user_id,i.bot_id)
	LEFT JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
	WHERE i.user_id=$1`

func taskStatusFilter(status string) string {
	switch status {
	case "", "active":
		return " AND i.status IN " + taskActive
	case "all":
		return ""
	case "in_progress":
		return " AND i.status IN " + taskInProgress
	case "planned", "todo", "doing", "needs-you", "blocked", "done", "canceled":
		return " AND i.status='" + status + "'"
	default:
		fail(400, "invalid task status filter")
		return ""
	}
}

func (a *app) projectTasks(ctx context.Context, q querier, user, project, bot, session, status string) json.RawMessage {
	return a.filteredTasks(ctx, q, user, project, bot, session, status, "")
}

func (a *app) filteredTasks(ctx context.Context, q querier, user, project, bot, session, status, ref string) json.RawMessage {
	for _, key := range []string{project, bot, session} {
		if key != "" {
			safeID(key)
		}
	}
	return many(ctx, q, taskSelect+` AND ($2='' OR i.project_id=$2) AND ($3='' OR i.bot_id=$3)
	 AND ($4='' OR i.session_id=$4) AND ($5='' OR i.id=$5 OR i.code=$5)`+taskStatusFilter(status)+` ORDER BY i.updated_at DESC,i.id`, user, project, bot, session, ref)
}

func (a *app) taskRow(ctx context.Context, q querier, user, key string) json.RawMessage {
	return one(ctx, q, taskSelect+" AND i.id=$2", user, key)
}

func (a *app) listTasks(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p, q := r.Context(), who(r), r.URL.Query()
	project := firstConfigured(r.PathValue("id"), q.Get("project_id"))
	if project != "" {
		require(a.projectAccess(ctx, a.db, p, safeID(project), ""), 404, "project not found")
	}
	i := input{}
	for _, key := range []string{"task_id", "task_code"} {
		if q.Has(key) {
			i[key] = mustJSON(q.Get(key))
		}
	}
	jsonOut(w, 200, a.taskList(ctx, p.UserID, project, q.Get("bot_id"), q.Get("session_id"), q.Get("status"), i))
}

func (a *app) taskList(ctx context.Context, user, project, bot, session, status string, i input) map[string]any {
	ref := taskReference(ctx, a.db, user, i, true)
	tasks := a.filteredTasks(ctx, a.db, user, project, bot, session, status, ref)
	return map[string]any{"tasks": tasks, "activities": json.RawMessage("[]")}
}

func (a *app) listTasksTool(ctx context.Context, call callContext, i input) map[string]any {
	require(call.Permission == "plain_chat" || call.Permission == "full" || call.Permission == "read_only", 403, "task read access denied")
	scheduleFields(i, "project_code", "project_id", "bot_id", "status", "session_id", "current_session_only", "task_id", "task_code")
	// A shared conversation is not an account directory. Resolve even paired
	// identifiers inside the binding, without probing unrelated projects or tasks.
	if call.Permission == "read_only" {
		user, project := call.Actor.UserID, call.Project
		require(project != "" && a.projectAccess(ctx, a.db, call.Actor, project, call.Bot), 403, "shared project required")
		require((i.str("project_id") == "" || i.str("project_id") == project) && exists(ctx, a.db,
			"SELECT FROM projects WHERE user_id=$1 AND id=$2 AND ($3='' OR code=upper($3))", user, project, i.str("project_code")), 403, "project scope mismatch")
		require(i["session_id"] == nil && !scheduleBool(i, "current_session_only", false), 403, "session filter unavailable")
		rows := many(ctx, a.db, `SELECT i.id,i.code,i.status FROM items i WHERE i.user_id=$1 AND i.project_id=$2
			AND ($3='' OR i.id=$3) AND ($4='' OR i.code=upper($4)) AND ($5='' OR i.bot_id=$5)`+taskStatusFilter(i.str("status"))+
			" ORDER BY i.code", user, project, i.str("task_id"), i.str("task_code"), i.str("bot_id"))
		return map[string]any{"tasks": rows, "activities": []any{}}
	}
	require(!externalTaskOrigin(call), 403, "private task access denied")
	project := taskProjectID(ctx, a.db, call.Actor.UserID, i)
	var bot, status, session string
	scheduleString(i, "bot_id", &bot)
	scheduleString(i, "status", &status)
	scheduleString(i, "session_id", &session)
	if scheduleBool(i, "current_session_only", false) {
		require(call.Session != "", 400, "current session unavailable")
		require(session == "" || session == call.Session, 400, "task session mismatch")
		session = call.Session
	}
	if call.Project != "" {
		require(project == "" || project == call.Project, 403, "project scope mismatch")
		project = call.Project
		require(a.projectAccess(ctx, a.db, call.Actor, project, call.Bot), 403, "project access denied")
	} else {
		require(a.owner(ctx, a.db, call.Actor), 403, "owner conversation required")
	}
	if call.Project == "" && call.Collaboration {
		require(bot == "" || bot == call.Bot, 403, "external conversation can only read this Pai's tasks")
		bot = call.Bot
	}
	return a.taskList(ctx, call.Actor.UserID, project, bot, session, status, i)
}

func externalTaskOrigin(call callContext) bool {
	return call.External || call.IM || call.Webhook.ID != "" || call.Webhook.Permission != "" || call.origin() == originIM || call.origin() == originWebhook
}

func taskWriteAllowed(call callContext) bool {
	// Owner-origin collaboration/worker receipts are controlled continuations.
	// Forwarded external inputs, even into an owner session, are not grants.
	return call.workspaceMode() != "none" && call.Permission == "plain_chat" && call.Session != "" && call.Turn != ""
}
func taskWriteCapability(ctx context.Context, t *sql.Tx, call callContext) {
	require(taskWriteAllowed(call), 403, "owner task turn required")
	collaborationCapability(ctx, t, call)
}

func taskText(a *app, i input, key string, limit int) string {
	var s string
	scheduleString(i, key, &s)
	require(len([]rune(s)) <= limit, 400, "task "+key+" too long")
	if key == "summary" {
		return a.collaborationSummary(a.connectorText(s, ""), 1200)
	}
	return a.connectorText(s, "")
}

func (a *app) insertTask(ctx context.Context, t *sql.Tx, user, project, bot, session, status string, i input) string {
	scheduleString(i, "status", &status)
	require(status == "planned" || status == "doing" || status == "todo", 400, "invalid initial task status")
	key := id()

	exec(ctx, t, `INSERT INTO items(user_id,id,project_id,bot_id,session_id,title,description,summary,status,source_turn_id)
        VALUES($1,$2,nullif($3,''),$4,$5,$6,$7,$8,$9,(SELECT active_turn_id FROM bot_sessions WHERE user_id=$1 AND bot_id=$4 AND id=$5))`, user, key, project, bot, session,
		required(taskText(a, i, "title", 120)), taskText(a, i, "description", 8000), taskText(a, i, "summary", 4000), status)
	return key
}

func (a *app) createOwnerTask(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p, project := r.Context(), who(r), r.PathValue("id")
	i := readInput(w, r)
	scheduleFields(i, "title", "description", "status")
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		require(project == "" || a.projectAccess(ctx, t, p, safeID(project), ""), 404, "project not found")
		key := a.insertTask(ctx, t, p.UserID, project, "", "", "planned", i)
		result = a.taskRow(ctx, t, p.UserID, key)
	})
	jsonOut(w, 201, result)
}

func (a *app) createTaskTool(ctx context.Context, call callContext, i input) json.RawMessage {
	scheduleFields(i, "project_code", "title", "description", "summary", "status")
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, call.Actor.UserID)
		taskWriteCapability(ctx, t, call)
		project := taskProjectID(ctx, t, call.Actor.UserID, i)
		require(project == "" || a.projectAccess(ctx, t, call.Actor, project, call.Bot), 403, "project access denied")
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			result = a.taskRow(ctx, t, call.Actor.UserID, saved)
			return
		}
		key := a.insertTask(ctx, t, call.Actor.UserID, project, call.Bot, call.Session, "doing", i)
		result = a.taskRow(ctx, t, call.Actor.UserID, key)
		receipt.save(ctx, t, key)
	})
	return result
}

func (a *app) changeTask(ctx context.Context, t *sql.Tx, p actor, key, bot, status string, i input) json.RawMessage {
	user := p.UserID
	var current string
	err := t.QueryRowContext(ctx, `SELECT status FROM items WHERE user_id=$1 AND id=$2 AND ($3='' OR bot_id=$3) FOR UPDATE`, user, key, bot).Scan(&current)
	require(err != sql.ErrNoRows, 404, "task not found")
	must(err)
	if status != "" {
		switch status {
		case "planned", "todo", "doing", "needs-you", "done", "canceled":
		default:
			fail(400, "invalid task status")
		}
		// Closed tasks can return to any active state; switching directly
		// between terminal states still requires an intervening reopen.
		if status == "done" || status == "canceled" {
			require(current != "done" && current != "canceled" || current == status, 409, "task already closed")
		}
		if status != "done" && status != "canceled" {
			require(!exists(ctx, t, `SELECT 1 FROM items i WHERE i.user_id=$1 AND i.id=$2 AND i.bot_id<>'' AND i.session_id<>'' AND NOT EXISTS (
				SELECT 1 FROM bot_sessions s JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
				WHERE (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id) AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL)`, user, key), 409, "原任务会话已删除，无法重新打开")
		}
		exec(ctx, t, `UPDATE items SET status=$3 WHERE user_id=$1 AND id=$2 AND status<>$3`, user, key, status)
		if status == "canceled" {
			a.cancelScheduledOccurrence(ctx, t, p, key)
		}
	}
	for _, field := range []string{"title", "description", "summary"} {
		if _, ok := i[field]; !ok {
			continue
		}
		limit := map[string]int{"title": 120, "description": 8000, "summary": 4000}[field]
		value := taskText(a, i, field, limit)
		if field == "title" {
			required(value)
		}
		exec(ctx, t, "UPDATE items SET "+field+"=$3 WHERE user_id=$1 AND id=$2 AND "+field+"<>$3", user, key, value)
	}
	return a.taskRow(ctx, t, user, key)
}

func (a *app) updateTaskTool(ctx context.Context, call callContext, i input) json.RawMessage {
	scheduleFields(i, "task_id", "task_code", "title", "description", "summary", "status", "project_code", "unlink_project")
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, call.Actor.UserID)
		taskWriteCapability(ctx, t, call)
		key := required(taskReference(ctx, t, call.Actor.UserID, i, false))
		require(exists(ctx, t, "SELECT 1 FROM items WHERE user_id=$1 AND id=$2 AND bot_id=$3", call.Actor.UserID, key, call.Bot), 403, "only task owner can update")
		var status string
		scheduleString(i, "status", &status)
		if _, link := i["project_code"]; link || scheduleBool(i, "unlink_project", false) {
			require(link != scheduleBool(i, "unlink_project", false), 400, "choose link or unlink")
			project := taskProjectID(ctx, t, call.Actor.UserID, i)
			require(!link || project != "" && a.projectAccess(ctx, t, call.Actor, project, call.Bot), 403, "project access denied")
			exec(ctx, t, "UPDATE items SET project_id=nullif($3,'') WHERE user_id=$1 AND id=$2", call.Actor.UserID, key, project)
		}
		touchTask(ctx, t, call.Actor.UserID, key, call.Session)
		result = a.changeTask(ctx, t, call.Actor, key, call.Bot, status, i)
	})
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
	if status == "" {
		scheduleFields(i, "title", "description", "summary", "status", "project_id")
		if _, ok := i["status"]; ok {
			scheduleString(i, "status", &status)
			required(status)
		}
	} else {
		scheduleFields(i, "summary")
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
		if raw, ok := i["project_id"]; ok {
			var project string
			if string(raw) != "null" {
				scheduleString(i, "project_id", &project)
				require(a.projectAccess(ctx, t, p, safeID(project), ""), 404, "project not found")
			}
			exec(ctx, t, "UPDATE items SET project_id=nullif($3,'') WHERE user_id=$1 AND id=$2", p.UserID, key, project)
		}
		result = a.changeTask(ctx, t, p, key, "", status, i)
		running = exists(ctx, t, "SELECT 1 FROM workers WHERE user_id=$1 AND task_id=$2 AND status IN "+collaborationActive, p.UserID, key)
	})
	var row map[string]any
	must(json.Unmarshal(result, &row))
	row["has_active_workers"] = running
	jsonOut(w, 200, row)
}

func requireDoing(status string) {
	require(status == "doing", 409, "start task before attaching work")
}

// A queued plan is never a source of work. Starting it requires an authorized
// status update, not an implicit promotion by an external dispatch.
// Explicit attachments must match both account and project; the caller's
// device route still independently enforces project permissions.
func resolveTaskAttachment(ctx context.Context, t *sql.Tx, user, bot, project string, i input) (string, string) {
	key := taskReference(ctx, t, user, i, false)
	if key != "" {
		var resolved, status string
		err := t.QueryRowContext(ctx, `SELECT coalesce(project_id,''),status FROM items WHERE user_id=$1 AND id=$2 AND (bot_id='' OR bot_id=$3) AND status IN `+taskActive, user, key, bot).Scan(&resolved, &status)
		require(err != sql.ErrNoRows, 403, "active task access denied")
		must(err)
		require(project == "" || project == resolved, 400, "task project mismatch")
		requireDoing(status)
		return key, resolved
	}
	return key, project
}

func touchTask(ctx context.Context, t *sql.Tx, user, key, session string) {
	// An explicit reference from the active turn, not just a chat match.
	exec(ctx, t, `UPDATE items i SET updated_at=clock_timestamp(), source_turn_id=CASE WHEN i.session_id=$3 THEN
      (SELECT active_turn_id FROM bot_sessions WHERE user_id=$1 AND id=$3) ELSE source_turn_id END
      WHERE user_id=$1 AND id=$2`, user, key, session)
}
