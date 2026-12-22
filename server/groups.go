package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

type groupData struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	ContextNote string   `json:"context_note,omitempty"`
	ProjectIDs  []string `json:"project_ids"`
}

const groupSelect = `SELECT g.user_id,g.id,g.name,g.description,g.created_at,g.updated_at,g.code,g.context_note,COALESCE((SELECT json_agg(p.id ORDER BY p.name,p.id) FROM projects p WHERE p.user_id=g.user_id AND p.group_id=g.id),'[]') AS project_ids FROM project_groups g WHERE g.user_id=$1`

func parseGroup(i input) groupData {
	b, err := json.Marshal(i)
	must(err)
	var data groupData
	require(json.Unmarshal(b, &data) == nil, 400, "invalid project group")
	data.Name = strings.TrimSpace(data.Name)
	data.Description = strings.TrimSpace(data.Description)
	require(len(data.Description) <= 32<<10, 400, "group description too long")
	var ids []string
	for _, project := range data.ProjectIDs {
		ids = appendUnique(ids, safeID(project))
	}
	data.ProjectIDs = ids
	require(len(ids) <= 100, 400, "too many projects")
	require(len(ids) > 0 || data.Name != "", 400, "请填写项目组名称")
	require(len([]rune(data.Name)) <= 80, 400, "name too long")
	require(len(data.ContextNote) <= 1<<20, 400, "shared context too long")
	return data
}
func (a *app) insertGroup(ctx context.Context, t *sql.Tx, p actor, key string, data groupData) {
	var names, descriptions []string
	for _, project := range data.ProjectIDs {
		var name, desc string
		err := t.QueryRowContext(ctx, "SELECT name,description FROM projects WHERE user_id=$1 AND id=$2 AND group_id IS NULL", p.UserID, project).Scan(&name, &desc)
		require(err != sql.ErrNoRows, 400, "请选择当前账户未入组的项目")
		must(err)
		names = append(names, name)
		if desc == "" {
			descriptions = append(descriptions, name)
		} else {
			descriptions = append(descriptions, name+"："+textPreview(desc, 100))
		}
	}
	if data.Name == "" {
		base := textPreview(strings.Join(names, " · "), 30)
		data.Name = localized(userLanguage(ctx, t, p.UserID), strings.TrimSuffix(base, "项目")+"项目组", base+" group")
	}
	if data.Description == "" && len(descriptions) > 0 {
		data.Description = strings.Join(descriptions, "；")
	}
	a.checkProjectText(ctx, t, p.UserID, data.Name, data.Description, data.ContextNote)
	exec(ctx, t, "INSERT INTO project_groups(user_id,id,name,description,context_note) VALUES($1,$2,$3,$4,$5)", p.UserID, key, data.Name, data.Description, data.ContextNote)
	for _, project := range data.ProjectIDs {
		changed(ctx, t, "UPDATE projects SET group_id=$3 WHERE user_id=$1 AND id=$2 AND group_id IS NULL", p.UserID, project, key)
	}
}

func (a *app) updateProjectEntity(ctx context.Context, t *sql.Tx, p actor, key string, group bool, i input) {
	table := "projects"
	if group {
		table = "project_groups"
	}
	require(exists(ctx, t, "SELECT 1 FROM "+table+" WHERE user_id=$1 AND id=$2", p.UserID, key), 404, "project not found")
	updateText := func(field, value string) {
		a.checkProjectText(ctx, t, p.UserID, value)
		set := field + "=$3"
		// Only groups have an updated_at column in the immutable baseline.
		// Keep it current for search relevance when searchable text changes.
		if group {
			set += ",updated_at=clock_timestamp()"
		}
		exec(ctx, t, "UPDATE "+table+" SET "+set+" WHERE user_id=$1 AND id=$2 AND "+field+" IS DISTINCT FROM $3", p.UserID, key, value)
	}
	if _, ok := i["name"]; ok {
		name := required(i.str("name"))
		require(len([]rune(name)) <= 80, 400, "name too long")
		updateText("name", name)
	}
	if _, ok := i["description"]; ok {
		desc := i.raw("description")
		require(len(desc) <= 32<<10, 400, "description too long")
		updateText("description", desc)
	}
	if _, ok := i["context_note"]; ok {
		note := i.raw("context_note")
		require(len(note) <= 1<<20, 400, "shared context too long")
		updateText("context_note", note)
	}
	if _, ok := i["group_id"]; ok && !group {
		g := i.str("group_id")
		if g != "" {
			require(exists(ctx, t, "SELECT 1 FROM project_groups WHERE user_id=$1 AND id=$2", p.UserID, safeID(g)), 404, "group not found")
		}
		exec(ctx, t, "UPDATE projects SET group_id=$3 WHERE user_id=$1 AND id=$2", p.UserID, key, i.nullable("group_id"))
	}
}

func (a *app) projectGroups(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), r.PathValue("id")
	if key != "" {
		safeID(key)
	}
	switch r.Method {
	case "GET":
		if key == "" {
			jsonOut(w, 200, many(ctx, a.db, groupSelect, p.UserID))
		} else {
			jsonOut(w, 200, one(ctx, a.db, groupSelect+" AND g.id=$2", p.UserID, key))
		}
	case "POST":
		data := parseGroup(readInput(w, r))
		key = id()
		tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, p.UserID); a.insertGroup(ctx, t, p, key, data) })
		jsonOut(w, 201, one(ctx, a.db, groupSelect+" AND g.id=$2", p.UserID, key))
	case "PATCH":
		i := readInput(w, r)
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			a.updateProjectEntity(ctx, t, p, key, true, i)
		})
		jsonOut(w, 200, one(ctx, a.db, groupSelect+" AND g.id=$2", p.UserID, key))
	case "DELETE":
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			exec(ctx, t, "UPDATE projects SET group_id=NULL WHERE user_id=$1 AND group_id=$2", p.UserID, key)
			changed(ctx, t, "DELETE FROM project_groups WHERE user_id=$1 AND id=$2", p.UserID, key)
		})
		w.WriteHeader(204)
	}
}
