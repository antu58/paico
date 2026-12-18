package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
)

type groupData struct {
	Name            string           `json:"name"`
	Description     string           `json:"description"`
	ContextNote     string           `json:"context_note,omitempty"`
	ProjectIDs      []string         `json:"project_ids"`
	BotIDs          []string         `json:"bot_ids"`
	MemberRelations []memberRelation `json:"member_relations,omitempty"`
}

const groupMembers = `COALESCE((SELECT json_agg(json_build_object('bot_id',b.id,'name',b.name,'summary',b.summary,'relation_description',COALESCE(gb.relation_description,''),'updated_at',gb.updated_at,'direct',gb.bot_id IS NOT NULL) ORDER BY b.name,b.id) FROM bots b LEFT JOIN project_bots gb ON (gb.user_id,gb.group_id,gb.bot_id)=(g.user_id,g.id,b.id) WHERE b.user_id=g.user_id AND b.deleted_at IS NULL AND (gb.bot_id IS NOT NULL OR EXISTS(SELECT 1 FROM projects p JOIN project_bots pb ON (pb.user_id,pb.project_id)=(p.user_id,p.id) WHERE p.user_id=g.user_id AND p.group_id=g.id AND pb.bot_id=b.id))),'[]')`
const groupSelect = `SELECT g.user_id,g.id,g.name,g.description,g.created_at,g.updated_at,g.code,g.context_note,COALESCE((SELECT json_agg(p.id ORDER BY p.name,p.id) FROM projects p WHERE p.user_id=g.user_id AND p.group_id=g.id),'[]') AS project_ids,
 COALESCE((SELECT json_agg(bot_id ORDER BY bot_id) FROM project_bots gb WHERE gb.user_id=g.user_id AND gb.group_id=g.id),'[]') AS direct_bot_ids,
 COALESCE((SELECT json_agg(bot_id ORDER BY bot_id) FROM (SELECT bot_id FROM project_bots gb WHERE gb.user_id=g.user_id AND gb.group_id=g.id UNION SELECT pb.bot_id FROM projects p JOIN project_bots pb ON (pb.user_id,pb.project_id)=(p.user_id,p.id) WHERE p.user_id=g.user_id AND p.group_id=g.id) b),'[]') AS bot_ids,` + groupMembers + ` AS members FROM project_groups g WHERE g.user_id=$1`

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
	data.BotIDs = idList(i, "bot_ids")
	data.MemberRelations = memberRelations(i)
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
	b, err := json.Marshal(data.BotIDs)
	must(err)
	a.changeProjectMembers(ctx, t, p, key, true, input{"link_bot_ids": b, "member_relations": relationPayload(data.MemberRelations)})
	for _, project := range data.ProjectIDs {
		changed(ctx, t, "UPDATE projects SET group_id=$3 WHERE user_id=$1 AND id=$2 AND group_id IS NULL", p.UserID, project, key)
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
