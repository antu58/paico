package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

const activeProjectTaskError = "请先完成或取消仍在推进的项目任务"

const taskActive = "('todo','doing','needs-you','blocked')"

// Activities are a projection of the existing execution records, not a second
// lifecycle. Terminal linked activities remain visible as recent history.
const taskActivities = `SELECT w.id,w.project_id,w.task_id,w.bot_id,w.session_id,'device_run' AS activity_type,w.status,
	coalesce(nullif(w.log_summary,''),nullif(w.task_description,''),nullif(w.task_title,''),w.task) AS summary,
	w.node_id,n.name AS node_name,n.alias AS node_alias,NULL::text AS target_bot_id,NULL::text AS target_bot_name,w.updated_at
	FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id) WHERE w.user_id=$1
	UNION ALL SELECT c.id,c.project_id,c.task_id,c.from_bot_id,c.origin_session_id,'collaboration',c.status,
	coalesce(nullif(c.result_summary,''),nullif(c.error_message,''),nullif(c.progress_note,''),c.title),
	NULL,NULL,NULL,c.to_bot_id,b.name,c.updated_at FROM bot_collaborations c
	JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.to_bot_id) WHERE c.user_id=$1`

const taskSelect = `SELECT i.id,p.id AS project_id,p.code AS project_code,p.name AS project_name,
	i.bot_id,coalesce(b.name,'') AS bot_name,i.session_id,coalesce(s.title,'') AS session_title,
	i.title,i.description,i.summary,i.status,i.created_at,i.updated_at,i.closed_at,
	coalesce((SELECT json_agg(a ORDER BY a.updated_at DESC,a.id) FROM (
	 SELECT id,activity_type,status,summary,node_id,node_name,node_alias,target_bot_id,target_bot_name,updated_at,bot_id,session_id
	 FROM (` + taskActivities + `) a WHERE a.task_id=i.id AND a.project_id=i.project_id
	 UNION ALL SELECT s.id,'needs_you','needs-you','需要主人确认',NULL,NULL,NULL,NULL,NULL,s.updated_at,s.bot_id,s.id
	 WHERE s.needs_you AND i.status IN ` + taskActive + ` AND (i.status='needs-you' OR (
	   NOT EXISTS (SELECT 1 FROM items other WHERE other.user_id=i.user_id AND other.session_id=i.session_id AND other.id<>i.id AND other.status IN ` + taskActive + `)))
	 ORDER BY updated_at DESC,id LIMIT 50) a),'[]') AS activities
	FROM items i JOIN projects p ON (p.user_id,p.id)=(i.user_id,i.project_id)
	LEFT JOIN bots b ON (b.user_id,b.id)=(i.user_id,i.bot_id)
	LEFT JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
	WHERE i.user_id=$1`

func taskStatusFilter(status string) string {
	switch status {
	case "", "active":
		return " AND i.status IN " + taskActive
	case "all":
		return ""
	case "done", "canceled":
		return " AND i.status='" + status + "'"
	default:
		fail(400, "invalid task status filter")
		return ""
	}
}

func (a *app) sanitizeTaskActivities(rows json.RawMessage) json.RawMessage {
	var tasks []map[string]json.RawMessage
	must(json.Unmarshal(rows, &tasks))
	for _, task := range tasks {
		var activities []map[string]json.RawMessage
		must(json.Unmarshal(task["activities"], &activities))
		for _, activity := range activities {
			var summary string
			must(json.Unmarshal(activity["summary"], &summary))
			activity["summary"] = mustJSON(a.collaborationSummary(summary, 1200))
		}
		task["activities"] = mustJSON(activities)
	}
	return mustJSON(tasks)
}

func (a *app) projectTasks(ctx context.Context, q querier, user, project, bot, session, status string) json.RawMessage {
	for _, key := range []string{project, bot, session} {
		if key != "" {
			safeID(key)
		}
	}
	return a.sanitizeTaskActivities(many(ctx, q, taskSelect+` AND ($2='' OR i.project_id=$2) AND ($3='' OR i.bot_id=$3)
	 AND ($4='' OR i.session_id=$4)`+taskStatusFilter(status)+` ORDER BY i.updated_at DESC,i.id`, user, project, bot, session))
}

func (a *app) independentTaskActivities(ctx context.Context, q querier, user, project, bot string, sessions ...string) json.RawMessage {
	session := ""
	if len(sessions) > 0 {
		session = sessions[0]
	}
	rows := many(ctx, q, `SELECT a.* FROM (`+taskActivities+`) a WHERE a.task_id IS NULL AND a.project_id IS NOT NULL AND ($2='' OR a.project_id=$2)
	 AND a.status IN `+collaborationActive+` AND ($3='' OR a.bot_id=$3) AND ($4='' OR a.session_id=$4) ORDER BY a.updated_at DESC,a.id`, user, project, bot, session)
	var activities []map[string]json.RawMessage
	must(json.Unmarshal(rows, &activities))
	for _, activity := range activities {
		var summary string
		must(json.Unmarshal(activity["summary"], &summary))
		activity["summary"] = mustJSON(a.collaborationSummary(summary, 1200))
	}
	return mustJSON(activities)
}

func (a *app) taskRow(ctx context.Context, q querier, user, key string) json.RawMessage {
	rows := a.sanitizeTaskActivities(many(ctx, q, taskSelect+" AND i.id=$2", user, key))
	var records []json.RawMessage
	must(json.Unmarshal(rows, &records))
	require(len(records) == 1, 404, "task not found")
	return records[0]
}

func (a *app) listTasks(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p, q := r.Context(), who(r), r.URL.Query()
	project := firstConfigured(r.PathValue("id"), q.Get("project_id"))
	if project != "" {
		require(a.projectAccess(ctx, a.db, p, safeID(project), ""), 404, "project not found")
	}
	jsonOut(w, 200, map[string]any{"tasks": a.projectTasks(ctx, a.db, p.UserID, project, q.Get("bot_id"), q.Get("session_id"), q.Get("status")),
		"activities": a.independentTaskActivities(ctx, a.db, p.UserID, project, q.Get("bot_id"), q.Get("session_id"))})
}

func (a *app) listTasksTool(ctx context.Context, call callContext, i input) map[string]any {
	require(call.Permission == "plain_chat" || call.Permission == "full" || call.Permission == "read_only", 403, "task read access denied")
	scheduleFields(i, "project_code", "project_id", "bot_id", "status", "session_id", "current_session_only")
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
	if call.Project == "" && externalTaskOrigin(call) {
		require(bot == "" || bot == call.Bot, 403, "external conversation can only read this Pai's tasks")
		bot = call.Bot
	}
	return map[string]any{"tasks": a.projectTasks(ctx, a.db, call.Actor.UserID, project, bot, session, status), "activities": a.independentTaskActivities(ctx, a.db, call.Actor.UserID, project, bot, session)}
}

func externalTaskOrigin(call callContext) bool {
	return call.External || call.IM || call.Webhook.ID != "" || call.origin() == originIM || call.origin() == originWebhook
}

func taskWriteAllowed(call callContext) bool {
	// Owner-origin collaboration/worker receipts are controlled continuations.
	// Forwarded external inputs, even into an owner session, are not grants.
	return call.origin() == originOwner && !call.External && !call.IM && call.Webhook.ID == "" && call.Project == "" && call.Permission == "plain_chat" && call.Session != "" && call.Turn != "" && ((!call.Scheduled && call.workspaceMode() == "direct") || call.Collaboration)
}
func taskWriteCapability(ctx context.Context, t *sql.Tx, call callContext) {
	require(taskWriteAllowed(call), 403, "owner task turn required")
	collaborationCapability(ctx, t, call)
}

func taskText(a *app, i input, key string, limit int) string {
	var s string
	scheduleString(i, key, &s)
	require(len([]rune(s)) <= limit, 400, "task "+key+" too long")
	return a.connectorText(s, "")
}

func (a *app) createTaskTool(ctx context.Context, call callContext, i input) json.RawMessage {
	scheduleFields(i, "project_code", "title", "description", "summary")
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, call.Actor.UserID)
		taskWriteCapability(ctx, t, call)
		project := taskProjectID(ctx, t, call.Actor.UserID, i)
		require(project != "" && a.projectAccess(ctx, t, call.Actor, project, call.Bot), 403, "project access denied")
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			result = a.taskRow(ctx, t, call.Actor.UserID, saved)
			return
		}
		key := id()
		exec(ctx, t, `INSERT INTO items(user_id,id,project_id,bot_id,session_id,title,description,summary,status) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'doing')`, call.Actor.UserID, key, project, call.Bot, call.Session, required(taskText(a, i, "title", 120)), taskText(a, i, "description", 8000), taskText(a, i, "summary", 4000))
		result = a.taskRow(ctx, t, call.Actor.UserID, key)
		receipt.save(ctx, t, key)
	})
	return result
}

func (a *app) changeTask(ctx context.Context, t *sql.Tx, user, key, bot, status string, i input) json.RawMessage {
	var current string
	err := t.QueryRowContext(ctx, `SELECT status FROM items WHERE user_id=$1 AND id=$2 AND project_id IS NOT NULL AND ($3='' OR bot_id=$3) FOR UPDATE`, user, key, bot).Scan(&current)
	require(err != sql.ErrNoRows, 404, "task not found")
	must(err)
	if status != "" {
		switch status {
		case "todo", "doing", "needs-you", "blocked", "done", "canceled":
		default:
			fail(400, "invalid task status")
		}
		// Closed tasks can return to any active state; switching directly
		// between terminal states still requires an intervening reopen.
		if status == "done" || status == "canceled" {
			require(current != "done" && current != "canceled" || current == status, 409, "task already closed")
		}
		if status != "done" && status != "canceled" {
			require(!exists(ctx, t, `SELECT 1 FROM items i WHERE i.user_id=$1 AND i.id=$2 AND i.bot_id<>'' AND NOT EXISTS (
				SELECT 1 FROM bot_sessions s JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
				WHERE (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id) AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL)`, user, key), 409, "原任务会话已删除，无法重新打开")
		}
		exec(ctx, t, `UPDATE items SET status=$3 WHERE user_id=$1 AND id=$2 AND status<>$3`, user, key, status)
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
	scheduleFields(i, "task_id", "title", "description", "summary", "status")
	key := safeID(i.str("task_id"))
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, call.Actor.UserID)
		taskWriteCapability(ctx, t, call)
		require(exists(ctx, t, "SELECT 1 FROM items WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND project_id IS NOT NULL", call.Actor.UserID, key, call.Bot), 403, "only task owner can update")
		var status string
		scheduleString(i, "status", &status)
		result = a.changeTask(ctx, t, call.Actor.UserID, key, call.Bot, status, i)
	})
	return result
}

func (a *app) taskHTTP(w http.ResponseWriter, r *http.Request, status string) {
	a.requireOwner(r)
	ctx, p, key := r.Context(), who(r), safeID(r.PathValue("id"))
	i := input{}
	if r.Body != nil && r.Body != http.NoBody && r.ContentLength != 0 {
		i = readInput(w, r)
	}
	if status == "" {
		scheduleFields(i, "title", "description", "summary")
	} else {
		scheduleFields(i, "summary")
	}
	var result json.RawMessage
	var running bool
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		result = a.changeTask(ctx, t, p.UserID, key, "", status, i)
		running = exists(ctx, t, "SELECT 1 FROM workers WHERE user_id=$1 AND task_id=$2 AND status IN "+collaborationActive, p.UserID, key)
	})
	var row map[string]any
	must(json.Unmarshal(result, &row))
	row["has_active_workers"] = running
	jsonOut(w, 200, row)
}

// A task ID is never guessed when a session hosts multiple active tasks.
// Explicit attachments must match both account and project; the caller's
// device route still independently enforces project permissions.
func resolveTaskAttachment(ctx context.Context, t *sql.Tx, user, session, project string, i input, auto bool) (string, string) {
	var key string
	scheduleString(i, "task_id", &key)
	if key != "" {
		var resolved string
		err := t.QueryRowContext(ctx, `SELECT project_id FROM items WHERE user_id=$1 AND id=$2 AND project_id IS NOT NULL AND status IN `+taskActive, user, safeID(key)).Scan(&resolved)
		require(err != sql.ErrNoRows, 403, "active task access denied")
		must(err)
		require(project == "" || project == resolved, 400, "task project mismatch")
		return key, resolved
	}
	if auto && session != "" && project != "" && strings.TrimSpace(i.str("project_code")) != "" {
		must(t.QueryRowContext(ctx, `SELECT CASE WHEN count(*)=1 THEN min(id) ELSE '' END FROM items WHERE user_id=$1 AND session_id=$2 AND project_id=$3 AND status IN `+taskActive, user, session, project).Scan(&key))
	}
	return key, project
}

func touchTask(ctx context.Context, t *sql.Tx, user, key string) {
	if key != "" {
		exec(ctx, t, "UPDATE items SET updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2", user, key)
	}
}
