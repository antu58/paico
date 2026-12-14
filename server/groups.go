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

const groupMembers = `COALESCE((SELECT json_agg(json_build_object('bot_id',b.id,'name',b.name,'summary',b.summary,'relation_description',COALESCE(gb.relation_description,''),'updated_at',gb.updated_at,'direct',gb.bot_id IS NOT NULL) ORDER BY b.name,b.id) FROM bots b LEFT JOIN project_group_bots gb ON (gb.user_id,gb.group_id,gb.bot_id)=(g.user_id,g.id,b.id) WHERE b.user_id=g.user_id AND b.deleted_at IS NULL AND (gb.bot_id IS NOT NULL OR EXISTS(SELECT 1 FROM projects p JOIN project_bots pb ON (pb.user_id,pb.project_id)=(p.user_id,p.id) WHERE p.user_id=g.user_id AND p.group_id=g.id AND pb.bot_id=b.id))),'[]')`
const groupSelect = `SELECT g.*,COALESCE((SELECT json_agg(p.id ORDER BY p.name,p.id) FROM projects p WHERE p.user_id=g.user_id AND p.group_id=g.id),'[]') AS project_ids,
 COALESCE((SELECT json_agg(bot_id ORDER BY bot_id) FROM project_group_bots gb WHERE gb.user_id=g.user_id AND gb.group_id=g.id),'[]') AS direct_bot_ids,
 COALESCE((SELECT json_agg(bot_id ORDER BY bot_id) FROM (SELECT bot_id FROM project_group_bots gb WHERE gb.user_id=g.user_id AND gb.group_id=g.id UNION SELECT pb.bot_id FROM projects p JOIN project_bots pb ON (pb.user_id,pb.project_id)=(p.user_id,p.id) WHERE p.user_id=g.user_id AND p.group_id=g.id) b),'[]') AS bot_ids,` + groupMembers + ` AS members FROM project_groups g WHERE g.user_id=$1`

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
func (a *app) insertGroup(ctx context.Context, t *sql.Tx, p actor, key string, data groupData) groupData {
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
		data.Name = strings.TrimSuffix(textPreview(strings.Join(names, " · "), 30), "项目") + "项目组"
	}
	if data.Description == "" && len(descriptions) > 0 {
		data.Description = strings.Join(descriptions, "；")
	}
	exec(ctx, t, "INSERT INTO project_groups(user_id,id,name,description,context_note) VALUES($1,$2,$3,$4,$5)", p.UserID, key, data.Name, data.Description, data.ContextNote)
	b, err := json.Marshal(data.BotIDs)
	must(err)
	a.changeProjectMembers(ctx, t, p, key, true, input{"link_bot_ids": b, "member_relations": relationPayload(data.MemberRelations)})
	for _, project := range data.ProjectIDs {
		changed(ctx, t, "UPDATE projects SET group_id=$3 WHERE user_id=$1 AND id=$2 AND group_id IS NULL", p.UserID, project, key)
	}
	a.syncProjectMemory(ctx, t, p.UserID, "")
	return data
}

func (a *app) groupResult(ctx context.Context, t *sql.Tx, p actor, key, session string, data groupData) string {
	data = a.insertGroup(ctx, t, p, key, data)
	content := "已创建项目组：" + data.Name + "。"
	exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content,created_group_id,created_at) VALUES($1,$2,'assistant',$3,$4,clock_timestamp())", id(), session, content, key)
	changed(ctx, t, "UPDATE bot_sessions SET group_state=NULL,last_message_at=now(),last_message_preview=$3,unread_count=unread_count+1,has_unread=true,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, session, content)
	markSessionCards(ctx, t, session, "group-bootstrap", "confirmed")
	refreshSessionNeedsYou(ctx, t, p.UserID, session)
	return content
}
func (a *app) groupBootstrapHTTP(w http.ResponseWriter, r *http.Request) {
	p, ctx := who(r), r.Context()
	i := readInput(w, r)
	if i.str("name") == "" && len(idList(i, "project_ids")) == 0 && meaningfulDescription(i.str("description")) {
		i["name"] = jsonString(projectName(i.str("description")))
	}
	data := parseGroup(i)
	defer a.quotaWriteLock(ctx, p.UserID)()
	key, session := id(), ""
	var bot, content string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		must(t.QueryRowContext(ctx, "SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", p.UserID).Scan(&bot))
		session = a.createChatSession(ctx, t, p, bot, firstConfigured(data.Name, "新建项目组"))
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content,created_at) VALUES($1,$2,'user',$3,clock_timestamp())", id(), session, "创建项目组："+data.Name+" "+data.Description)
		content = a.groupResult(ctx, t, p, key, session, data)
		exec(ctx, t, "UPDATE bot_sessions SET title=(SELECT name FROM project_groups WHERE user_id=$1 AND id=$3) WHERE user_id=$1 AND id=$2", p.UserID, session, key)
	})
	var result map[string]any
	must(json.Unmarshal(one(ctx, a.db, groupSelect+" AND g.id=$2", p.UserID, key), &result))
	result["session_id"], result["bot_id"], result["group_id"], result["text"] = session, bot, key, content
	jsonOut(w, 201, result)
}
func (a *app) projectGroups(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), r.PathValue("id")
	if key != "" {
		safeID(key)
	}
	if r.Method != "GET" {
		defer a.quotaWriteLock(ctx, p.UserID)()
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
			var code string
			must(t.QueryRowContext(ctx, "SELECT code FROM project_groups WHERE user_id=$1 AND id=$2", p.UserID, key).Scan(&code))
			exec(ctx, t, "UPDATE projects SET group_id=NULL WHERE user_id=$1 AND group_id=$2", p.UserID, key)
			changed(ctx, t, "DELETE FROM project_groups WHERE user_id=$1 AND id=$2", p.UserID, key)
			a.syncProjectMemory(ctx, t, p.UserID, code)
		})
		w.WriteHeader(204)
	}
}
func (a *app) groupTurn(ctx context.Context, p actor, bot, key, turn, message string) (bool, map[string]any) {
	if !exists(ctx, a.db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='secretary'", p.UserID, bot) {
		return false, nil
	}
	var raw sql.NullString
	must(a.db.QueryRowContext(ctx, "SELECT group_state::text FROM bot_sessions WHERE user_id=$1 AND id=$2", p.UserID, key).Scan(&raw))
	lower := strings.ToLower(message)
	intent := (strings.Contains(message, "项目组") && (strings.Contains(message, "创建") || strings.Contains(message, "新建") || strings.Contains(message, "组成") || strings.Contains(message, "组建") || strings.Contains(message, "建立"))) || (strings.Contains(lower, "project group") && (strings.Contains(lower, "create") || strings.Contains(lower, "group together")))
	if !raw.Valid && !intent {
		return false, nil
	}
	var data groupData
	if raw.Valid {
		must(json.Unmarshal([]byte(raw.String), &data))
	}
	if data.Name == "" {
		data.Name = "项目组"
		data.Description = message
	}
	var options []questionOption
	must(json.Unmarshal(many(ctx, a.db, "SELECT id,name AS label FROM projects WHERE user_id=$1 AND group_id IS NULL ORDER BY name", p.UserID), &options))
	for _, project := range options {
		if strings.Contains(strings.ToLower(message), strings.ToLower(project.Label)) || strings.Contains(message, project.ID) {
			data.ProjectIDs = appendUnique(data.ProjectIDs, project.ID)
		}
	}
	content := "请确认项目组名称及要纳入的独立项目。"
	card := questionCard{Kind: "group-bootstrap", Title: "确认创建项目组", Name: data.Name, Description: data.Description, Fields: []questionField{{ID: "project_ids", Label: "选择要合并的项目（可留空）", Mode: "multiple", Options: options, Default: data.ProjectIDs, CustomInput: true}}}
	b, err := json.Marshal(data)
	must(err)
	c, err := json.Marshal(card)
	must(err)
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		changed(ctx, t, "UPDATE bot_sessions SET group_state=$4,status='idle',needs_you=true,active_turn_id=NULL,active_turn_expires_at=NULL,unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$5,updated_at=now() WHERE user_id=$1 AND id=$2 AND active_turn_id=$3", p.UserID, key, turn, string(b), content)
		exec(ctx, t, "UPDATE session_messages SET status='sent' WHERE session_id=$1 AND turn_id=$2 AND status='sending'", key, turn)
		must(t.QueryRowContext(ctx, "INSERT INTO session_messages(id,session_id,role,content,question_card,turn_id,reply_to_message_id,created_at) VALUES($1,$2,'assistant',$3,$4,$5,(SELECT id FROM session_messages WHERE session_id=$2 AND role='user' AND turn_id=$5),clock_timestamp()) RETURNING question_card", id(), key, content, string(c), turn).Scan(&c))
	})
	return true, map[string]any{"text": content, "session_id": key, "question_card": json.RawMessage(c)}
}
func (a *app) answerGroup(w http.ResponseWriter, r *http.Request) {
	p, ctx, session := who(r), r.Context(), safeID(r.PathValue("id"))
	i := readInput(w, r)
	if cancelConfirmation(i) {
		a.cancelSessionConfirmation(w, r, p, session, "group_state", "group-bootstrap", "已取消创建项目组。", i)
		return
	}
	require(i.yes("confirm"), 400, "explicit confirmation required")
	defer a.quotaWriteLock(ctx, p.UserID)()
	key := id()
	var content string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		var raw sql.NullString
		var active bool
		must(t.QueryRowContext(ctx, "SELECT group_state::text,active_turn_id IS NOT NULL FROM bot_sessions WHERE user_id=$1 AND id=$2 FOR UPDATE", p.UserID, session).Scan(&raw, &active))
		require(raw.Valid && !active, 409, "no pending group question")
		checkDecision(ctx, t, session, "group-bootstrap", "", i)
		data := parseGroup(i)
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content,created_at) VALUES($1,$2,'user','确认创建项目组',clock_timestamp())", id(), session)
		content = a.groupResult(ctx, t, p, key, session, data)
	})
	jsonOut(w, 201, map[string]any{"session_id": session, "group_id": key, "text": content})
}
