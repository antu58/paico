package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"unicode"
)

type bootstrapData struct {
	BotIDs          []string         `json:"bot_ids"`
	MemberRelations []memberRelation `json:"member_relations,omitempty"`
	GroupID         string           `json:"group_id,omitempty"`
	Name            string           `json:"name"`
	Description     string           `json:"description"`
	ContextNote     string           `json:"context_note,omitempty"`
	BotTemplates    []string         `json:"bot_templates"`
	CustomBots      string           `json:"custom_bots"`
	NodeIDs         []string         `json:"node_ids"`
	MembersKnown    bool             `json:"members_known,omitempty"`
	NodesKnown      bool             `json:"nodes_known,omitempty"`
	NodeAmbiguous   bool             `json:"node_ambiguous,omitempty"`
}
type questionOption struct {
	ID           string `json:"id"`
	Label        string `json:"label"`
	OriginalName string `json:"original_name,omitempty"`
	Recommended  bool   `json:"recommended,omitempty"`
	Reason       string `json:"reason,omitempty"`
	Online       *bool  `json:"online,omitempty"`
	AgentCount   *int   `json:"agent_count,omitempty"`
}
type questionField struct {
	ID          string           `json:"id"`
	Label       string           `json:"label"`
	Mode        string           `json:"mode"`
	Options     []questionOption `json:"options,omitempty"`
	Default     []string         `json:"default,omitempty"`
	CustomInput bool             `json:"custom_input,omitempty"`
}
type questionCard struct {
	Kind        string                   `json:"kind"`
	Title       string                   `json:"title"`
	Name        string                   `json:"name"`
	Description string                   `json:"description"`
	Fields      []questionField          `json:"fields"`
	Selections  *bootstrapData           `json:"selections,omitempty"`
	Relation    *projectRelationProposal `json:"relation,omitempty"`
}

func validatedQuestion(i input) any {
	raw, ok := i["question_card"]
	if !ok || string(raw) == "null" {
		return nil
	}
	var card questionCard
	require(json.Unmarshal(raw, &card) == nil && card.Title != "" && len(card.Fields) > 0 && len(card.Fields) <= 20, 400, "invalid question card")
	for _, f := range card.Fields {
		require(f.ID != "" && f.Label != "" && (f.Mode == "single" || f.Mode == "multiple") && len(f.Options) <= 100, 400, "invalid question field")
	}
	return string(raw)
}

func meaningfulDescription(s string) bool {
	s = strings.TrimSpace(s)
	normalized := strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.IsPunct(r) {
			return -1
		}
		return unicode.ToLower(r)
	}, s)
	for _, prefix := range []string{"帮我创建一个项目", "帮我建个项目", "帮我创建项目", "新建项目", "创建项目", "建立项目", "我想做一个项目", "我要做一个项目", "createaproject", "newproject", "project", "test", "测试项目"} {
		normalized = strings.TrimPrefix(normalized, prefix)
	}
	return len([]rune(normalized)) >= 4 && normalized != "测试一下" && normalized != "随便一个"
}
func projectName(s string) string {
	s = strings.TrimSpace(s)
	for _, prefix := range []string{"帮我创建一个", "帮我建个", "我想做一个", "我想创建一个", "创建项目：", "新建项目：", "新建项目", "创建项目", "create a project for "} {
		s = strings.TrimSpace(strings.TrimPrefix(s, prefix))
	}
	return textPreview(s, 32)
}
func parseBootstrap(i input) bootstrapData {
	b, err := json.Marshal(i)
	must(err)
	var data bootstrapData
	require(json.Unmarshal(b, &data) == nil, 400, "invalid bootstrap data")
	data.Description = strings.TrimSpace(data.Description)
	data.Name = required(strings.TrimSpace(data.Name))
	require(len([]rune(data.Name)) <= 80 && len(data.Description) <= 32<<10, 400, "invalid project name or description")
	require(len(data.ContextNote) <= 1<<20, 400, "shared context too long")
	data.BotIDs = idList(i, "bot_ids")
	data.MemberRelations = memberRelations(i)
	return data
}
func (a *app) insertProject(ctx context.Context, t *sql.Tx, p actor, key string, data bootstrapData) {
	if data.GroupID != "" {
		require(exists(ctx, t, "SELECT 1 FROM project_groups WHERE user_id=$1 AND id=$2", p.UserID, safeID(data.GroupID)), 404, "group not found")
	}
	exec(ctx, t, "INSERT INTO projects(user_id,id,name,description,group_id,context_note) VALUES($1,$2,$3,$4,NULLIF($5,''),$6)", p.UserID, key, data.Name, data.Description, data.GroupID, data.ContextNote)
	b, err := json.Marshal(data.BotIDs)
	must(err)
	a.changeProjectMembers(ctx, t, p, key, false, input{"link_bot_ids": b, "member_relations": relationPayload(data.MemberRelations)})
	a.syncProjectMemory(ctx, t, p.UserID, "")
}
func jsonString(s string) json.RawMessage { b, err := json.Marshal(s); must(err); return b }
func matchNodes(message string, nodes []questionOption) []string {
	normalized := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(message), " ", ""))
	normalizeName := func(name string) string { return strings.ToLower(strings.ReplaceAll(name, " ", "")) }
	var out []string
	for _, n := range nodes {
		name, original := normalizeName(n.Label), normalizeName(n.OriginalName)
		if (len([]rune(name)) >= 2 && strings.Contains(normalized, name)) || (len([]rune(original)) >= 2 && strings.Contains(normalized, original)) || strings.Contains(normalized, strings.ToLower(n.ID)) || (n.ID == "cloud" && (strings.Contains(normalized, "云电脑") || strings.Contains(normalized, "云节点") || strings.Contains(normalized, "云端"))) {
			out = append(out, n.ID)
		}
	}
	if len(out) == 0 {
		// Partial device names are matched only when unambiguous.
		for _, n := range nodes {
			if len([]rune(normalized)) >= 2 && (strings.Contains(normalizeName(n.Label), normalized) || strings.Contains(normalizeName(n.OriginalName), normalized)) {
				out = append(out, n.ID)
			}
		}
		if len(out) == 1 {
			return out
		}
		out = nil
		for _, token := range regexp.MustCompile(`[a-z0-9_-]{3,}`).FindAllString(strings.ToLower(message), -1) {
			var matched []string
			for _, n := range nodes {
				if strings.Contains(strings.ToLower(n.Label+" "+n.OriginalName+" "+n.ID), token) {
					matched = append(matched, n.ID)
				}
			}
			if len(matched) == 1 {
				out = appendUnique(out, matched[0])
			}
		}
	}
	return out
}
func appendUnique(values []string, value string) []string {
	for _, v := range values {
		if v == value {
			return values
		}
	}
	return append(values, value)
}

func (a *app) projectResult(ctx context.Context, t *sql.Tx, p actor, key, session string, data bootstrapData) string {
	a.insertProject(ctx, t, p, key, data)
	var code string
	must(t.QueryRowContext(ctx, "SELECT code FROM projects WHERE user_id=$1 AND id=$2", p.UserID, key).Scan(&code))
	content := "已创建项目：" + code + " " + data.Name + "。"
	exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content,created_project_id,created_at) VALUES($1,$2,'assistant',$3,$4,clock_timestamp())", id(), session, content, key)
	changed(ctx, t, "UPDATE bot_sessions SET bootstrap_state=NULL,needs_you=false,last_message_at=now(),last_message_preview=$3,unread_count=unread_count+1,has_unread=true,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, session, content)
	return content
}
func (a *app) bootstrapHTTP(w http.ResponseWriter, r *http.Request) {
	p, ctx := who(r), r.Context()
	i := readInput(w, r)
	// Older clients may still send description plus legacy setup slots.
	// They create the same independent entity without provisioning members.
	if i.str("name") == "" && meaningfulDescription(i.str("description")) && (i["bot_templates"] != nil || i["node_ids"] != nil || i["custom_bots"] != nil) {
		i["name"] = jsonString(projectName(i.str("description")))
	}
	data := parseBootstrap(i)
	defer a.quotaWriteLock(ctx, p.UserID)()
	key, session := id(), ""
	var content, bot string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		must(t.QueryRowContext(ctx, "SELECT id FROM bots WHERE user_id=$1 AND kind='secretary'", p.UserID).Scan(&bot))
		session = a.createChatSession(ctx, t, p, bot, data.Name)
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content,created_at) VALUES($1,$2,'user',$3,clock_timestamp())", id(), session, data.Description)
		content = a.projectResult(ctx, t, p, key, session, data)
	})
	var result map[string]any
	must(json.Unmarshal(one(ctx, a.db, projectSelect+" AND x.id=$2", p.UserID, key), &result))
	result["session_id"], result["bot_id"], result["project_id"], result["text"] = session, bot, key, content
	jsonOut(w, 201, result)
}
func (a *app) answerQuestion(w http.ResponseWriter, r *http.Request) {
	fail(http.StatusGone, "PROJECT_BOOTSTRAP_REMOVED: 旧建项向导已停用，请直接创建项目或在对话中确认项目关系")
}
