package main

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/lib/pq"
)

type compactActiveTask struct {
	WorkerID    string  `json:"worker_id"`
	BotID       string  `json:"bot_id"`
	BotName     string  `json:"bot_name"`
	NodeName    string  `json:"node_name"`
	SessionID   *string `json:"session_id"`
	Title       string  `json:"title"`
	Description string  `json:"description"`
	Status      string  `json:"status"`
}

type projectActiveTask struct {
	compactActiveTask
	ProjectID    string  `json:"project_id"`
	ProjectCode  string  `json:"project_code"`
	ProjectName  string  `json:"project_name"`
	NodeID       string  `json:"node_id"`
	SessionTitle *string `json:"session_title"`
	CreatedAt    string  `json:"created_at"`
	StartedAt    *string `json:"started_at"`
	UpdatedAt    string  `json:"updated_at"`
}

func (a *app) taskCardText(title, description, task string) (string, string) {
	description = a.connectorText(firstConfigured(strings.TrimSpace(description), task), "")
	description = textPreview(strings.Join(strings.Fields(description), " "), 360)
	if strings.TrimSpace(title) == "" {
		title = description
	} else {
		title = strings.Join(strings.Fields(a.connectorText(title, "")), " ")
	}
	title = textPreview(firstConfigured(title, description), 72)
	return title, description
}

// Keep older workers visible. Their original task is sanitized before any
// projection is returned, using the same policy as newly dispatched tasks.
func (a *app) activeTaskCards(ctx context.Context, q querier, user string, projects []string, bot, session string) []projectActiveTask {
	rows := many(ctx, q, `SELECT w.id AS worker_id,p.id AS project_id,p.code AS project_code,p.name AS project_name,
		w.bot_id,b.name AS bot_name,w.node_id,COALESCE(NULLIF(n.alias, ''), n.name) AS node_name,s.id AS session_id,s.title AS session_title,
		w.task_title AS title,coalesce(nullif(w.task_description,''),w.task) AS description,
		w.task_description='' AS fallback,
		w.status,w.created_at,w.started_at,w.updated_at
		FROM workers w JOIN projects p ON (p.user_id,p.id)=(w.user_id,w.project_id)
		JOIN bots b ON (b.user_id,b.id)=(w.user_id,w.bot_id)
		JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
		LEFT JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(w.user_id,w.bot_id,w.session_id)
		WHERE w.user_id=$1 AND w.project_id IS NOT NULL AND w.status IN `+collaborationActive+`
			AND ($2::text[] IS NULL OR w.project_id=ANY($2)) AND ($3='' OR w.bot_id=$3) AND ($4='' OR w.session_id=$4)
		ORDER BY w.created_at DESC,w.id`, user, pq.Array(projects), bot, session)
	var records []struct {
		projectActiveTask
		Fallback bool `json:"fallback"`
	}
	must(json.Unmarshal(rows, &records))
	cards := make([]projectActiveTask, len(records))
	for i, record := range records {
		card := record.projectActiveTask
		if record.Fallback || card.Title == "" {
			card.Title, card.Description = a.taskCardText(card.Title, card.Description, "")
		}
		cards[i] = card
	}
	return cards
}

func (a *app) projectActiveTasks(ctx context.Context, q querier, user, project, bot, session string) json.RawMessage {
	var projects []string
	if project != "" {
		projects = []string{project}
	}
	return mustJSON(a.activeTaskCards(ctx, q, user, projects, bot, session))
}

// Batch each projection across the project list. Groups have no directly
// dispatched activities. The compatibility lookup uses compact worker cards.
func (a *app) attachProjectTasks(ctx context.Context, q querier, user string, rows json.RawMessage, bot string, compact bool) json.RawMessage {
	var projects []map[string]json.RawMessage
	must(json.Unmarshal(rows, &projects))
	ids := make([]string, len(projects))
	for i, project := range projects {
		must(json.Unmarshal(project["id"], &ids[i]))
	}
	if len(ids) == 0 {
		return rows
	}
	byProject := map[string][]any{}
	for _, card := range a.activeTaskCards(ctx, q, user, ids, bot, "") {
		if compact {
			byProject[card.ProjectID] = append(byProject[card.ProjectID], card.compactActiveTask)
		} else {
			byProject[card.ProjectID] = append(byProject[card.ProjectID], card)
		}
	}
	byTaskProject := taskProjectionByProject(a.projectTasks(ctx, q, user, "", bot, "", "active"))
	byActivityProject := taskProjectionByProject(a.independentTaskActivities(ctx, q, user, "", bot))
	for i, project := range projects {
		cards := byProject[ids[i]]
		project["active_tasks"] = json.RawMessage("[]")
		if len(cards) > 0 {
			project["active_tasks"] = mustJSON(cards)
		}
		project["tasks"] = mustJSON(byTaskProject[ids[i]])
		project["activities"] = mustJSON(byActivityProject[ids[i]])
		if byTaskProject[ids[i]] == nil {
			project["tasks"] = json.RawMessage("[]")
		}
		if byActivityProject[ids[i]] == nil {
			project["activities"] = json.RawMessage("[]")
		}
		if compact {
			project["active_task_count"] = mustJSON(len(cards))
		}
	}
	return mustJSON(projects)
}

func taskProjectionByProject(rows json.RawMessage) map[string][]json.RawMessage {
	var entries []json.RawMessage
	must(json.Unmarshal(rows, &entries))
	result := map[string][]json.RawMessage{}
	for _, entry := range entries {
		var key struct {
			Project string `json:"project_id"`
		}
		must(json.Unmarshal(entry, &key))
		result[key.Project] = append(result[key.Project], entry)
	}
	return result
}

func taskProjectID(ctx context.Context, q querier, user string, i input) string {
	project := i.str("project_id")
	if project != "" {
		safeID(project)
	}
	var code string
	scheduleString(i, "project_code", &code)
	if code = strings.ToUpper(code); code != "" {
		require(len(code) <= 64 && !strings.HasPrefix(code, "PG-"), 400, "a project code is required")
		resolved, _, _ := resolveProjectCode(ctx, q, user, code)
		require(project == "" || project == resolved, 400, "project identity mismatch")
		return resolved
	}
	return project
}

func (a *app) listProjectActiveTasks(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	ctx, p, project := r.Context(), who(r), safeID(r.PathValue("id"))
	require(a.projectAccess(ctx, a.db, p, project, ""), 404, "project not found")
	jsonOut(w, 200, map[string]any{"active_tasks": a.projectActiveTasks(ctx, a.db, p.UserID, project, "", "")})
}

func (a *app) listProjectActiveTasksTool(ctx context.Context, call callContext, i input) map[string]any {
	require(call.Project == "" && a.owner(ctx, a.db, call.Actor) && (call.Permission == "plain_chat" || call.Permission == "full"), 403, "owner conversation required")
	project := taskProjectID(ctx, a.db, call.Actor.UserID, i)
	var bot string
	scheduleString(i, "bot_id", &bot)
	if bot != "" {
		safeID(bot)
	}
	if externalTaskOrigin(call) {
		require(bot == "" || bot == call.Bot, 403, "external conversation can only read this Pai's tasks")
		bot = call.Bot
	}
	return map[string]any{"active_tasks": a.projectActiveTasks(ctx, a.db, call.Actor.UserID, project, bot, "")}
}
