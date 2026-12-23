package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

func (a *app) lookupProjects(ctx context.Context, q querier, p actor, query, code string) json.RawMessage {
	require(len(query) <= 512 && len(code) <= 64, 400, "invalid project query")
	rows := many(ctx, q, `SELECT * FROM (
 SELECT x.id,x.code,x.name,x.description,x.context_note,g.code AS group_code,g.name AS group_name FROM projects x LEFT JOIN project_groups g ON (g.user_id,g.id)=(x.user_id,x.group_id) WHERE x.user_id=$1
 UNION ALL SELECT g.id,g.code,g.name,g.description,g.context_note,NULL,NULL FROM project_groups g WHERE g.user_id=$1
 ) e WHERE ($2='' OR strpos(lower(e.code||' '||e.name||' '||e.description),lower($2))>0) AND ($3='' OR e.code=$3) ORDER BY e.code`, p.UserID, strings.TrimSpace(query), strings.ToUpper(strings.TrimSpace(code)))
	return a.sourceMask(ctx, q, p.UserID).json(a.attachProjectTasks(ctx, q, p.UserID, rows, "", true))
}

func (a *app) createProjectTool(ctx context.Context, p actor, i input) json.RawMessage {
	scheduleFields(i, "name", "description", "group_code", "context_note")
	data := parseBootstrap(i)
	key := id()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		require(!exists(ctx, t, "SELECT 1 FROM projects WHERE user_id=$1 AND lower(trim(name))=lower(trim($2))", p.UserID, data.Name), 409, "已有同名项目，请核实项目编号")
		if code := i.str("group_code"); code != "" {
			must(t.QueryRowContext(ctx, "SELECT id FROM project_groups WHERE user_id=$1 AND code=$2", p.UserID, strings.ToUpper(code)).Scan(&data.GroupID))
		}
		a.insertProject(ctx, t, p, key, data)
	})
	return a.sourceMask(ctx, a.db, p.UserID).json(one(ctx, a.db, projectSelect+" AND x.id=$2", p.UserID, key))
}

func (a *app) updateProjectTool(ctx context.Context, p actor, i input) json.RawMessage {
	scheduleFields(i, "code", "project_id", "name", "description", "context_note", "append_context_note")
	code, key := strings.ToUpper(i.str("code")), i.str("project_id")
	require(code != "" || key != "", 400, "project code required")
	group := strings.HasPrefix(code, "PG-")
	if key != "" {
		safeID(key)
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		recheckWorkspaceTurn(ctx, t)
		if code != "" {
			provided := key
			table := "projects"
			if group {
				table = "project_groups"
			}
			must(t.QueryRowContext(ctx, "SELECT id FROM "+table+" WHERE user_id=$1 AND code=$2", p.UserID, code).Scan(&key))
			require(provided == "" || provided == key, 400, "project identity mismatch")
		} else if !exists(ctx, t, "SELECT 1 FROM projects WHERE user_id=$1 AND id=$2", p.UserID, key) {
			group = true
		}
		if i.yes("append_context_note") {
			require(!group && strings.TrimSpace(i.raw("context_note")) != "", 400, "appending context requires a project and non-empty context_note")
			a.appendProjectContextNote(ctx, t, p.UserID, key, i.raw("context_note"))
			delete(i, "context_note")
		}
		a.updateProjectEntity(ctx, t, p, key, group, i)
	})
	if group {
		return a.sourceMask(ctx, a.db, p.UserID).json(one(ctx, a.db, groupSelect+" AND g.id=$2", p.UserID, key))
	}
	return a.sourceMask(ctx, a.db, p.UserID).json(one(ctx, a.db, projectSelect+" AND x.id=$2", p.UserID, key))
}

// The account lock serializes this read/merge with normal project edits.
// Preserve the existing Markdown and avoid duplicate location paragraphs.
func (a *app) appendProjectContextNote(ctx context.Context, t *sql.Tx, user, project, proposed string) {
	note := strings.TrimSpace(proposed)
	if note == "" {
		return
	}
	a.checkProjectText(ctx, t, user, proposed)
	var current string
	must(t.QueryRowContext(ctx, "SELECT context_note FROM projects WHERE user_id=$1 AND id=$2", user, project).Scan(&current))
	if strings.Contains(strings.TrimSpace(current), note) {
		return
	}
	merged := proposed
	if strings.TrimSpace(current) != "" {
		merged = strings.TrimRight(current, "\r\n") + "\n\n" + note
	}
	a.checkSourceText(ctx, t, user, merged)
	require(len(merged) <= 1<<20, 400, "shared context too long")
	exec(ctx, t, "UPDATE projects SET context_note=$3 WHERE user_id=$1 AND id=$2", user, project, merged)
}

func (a *app) lookupBoundProject(ctx context.Context, q querier, p actor, project, query, code string) json.RawMessage {
	require(len(query) <= 512 && len(code) <= 64, 400, "invalid project query")
	return a.sourceMask(ctx, q, p.UserID).json(many(ctx, q, `SELECT x.id,x.code,x.name FROM projects x
        WHERE x.user_id=$1 AND x.id=$2 AND ($3='' OR strpos(lower(x.code||' '||x.name),lower($3))>0)
        AND ($4='' OR x.code=$4)`, p.UserID, project, strings.TrimSpace(query), strings.ToUpper(strings.TrimSpace(code))))
}
