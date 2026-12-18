package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"

	"github.com/lib/pq"
)

const projectMemoryStart = "<!-- skiff:project-memory:start -->\n"
const projectMemoryEnd = "<!-- skiff:project-memory:end -->"

func managedProjectMemory(content string) string {
	start := strings.Index(content, projectMemoryStart)
	if start < 0 {
		return ""
	}
	end := strings.Index(content[start+len(projectMemoryStart):], projectMemoryEnd)
	if end < 0 {
		return ""
	}
	return content[start : start+len(projectMemoryStart)+end+len(projectMemoryEnd)]
}

type projectMemoryEntry struct {
	Code                string `json:"code"`
	Name                string `json:"name"`
	Description         string `json:"description"`
	GroupCode           string `json:"group_code"`
	GroupName           string `json:"group_name"`
	Children            string `json:"children"`
	BotID               string `json:"bot_id"`
	RelationDescription string `json:"relation_description"`
}

func memoryQuoted(s string) string {
	b, err := json.Marshal(s)
	must(err)
	return string(b)
}

func (e projectMemoryEntry) line(lang string) string {
	e.Name = textPreview(e.Name, 48)
	e.Description = textPreview(strings.Join(strings.Fields(e.Description), " "), 80)
	e.RelationDescription = textPreview(e.RelationDescription, 48)
	e.Children = textPreview(e.Children, 72)
	e.GroupName = textPreview(e.GroupName, 48)
	line := "- [" + e.Code + localized(lang, "] 名称：", "] Name: ") + memoryQuoted(e.Name) + localized(lang, "；描述：", "; description: ") + memoryQuoted(e.Description)
	if e.RelationDescription != "" {
		line += localized(lang, "；本派派职责：", "; role: ") + memoryQuoted(e.RelationDescription)
	}
	if strings.HasPrefix(e.Code, "PG-") {
		return line + localized(lang, "；子项目：", "; projects: ") + e.Children
	}
	if e.GroupCode != "" {
		return line + localized(lang, "；所属项目组：[", "; group: [") + e.GroupCode + "] " + memoryQuoted(e.GroupName)
	}
	return line + localized(lang, "；当前独立项目", "; independent project")
}

// Project context is a live query, not part of the durable personal page.
func (a *app) projectNotes(ctx context.Context, q querier, user, bot string) []string {
	var entries []projectMemoryEntry
	must(json.Unmarshal(many(ctx, q, `WITH member AS (
 SELECT p.code,p.name,p.description,p.group_id,coalesce(pb.relation_description,'') relation_description FROM projects p
 LEFT JOIN project_bots pb ON (pb.user_id,pb.project_id,pb.bot_id)=(p.user_id,p.id,$2)
 WHERE p.user_id=$1 AND (pb.bot_id IS NOT NULL OR EXISTS(SELECT FROM project_group_bots gb WHERE (gb.user_id,gb.group_id,gb.bot_id)=(p.user_id,p.group_id,$2))))
 SELECT p.code,p.name,p.description,coalesce(g.code,'') group_code,coalesce(g.name,'') group_name,'' children,p.relation_description
 FROM member p LEFT JOIN project_groups g ON g.user_id=$1 AND g.id=p.group_id
 UNION ALL
 SELECT g.code,g.name,g.description,'','',coalesce((SELECT string_agg('['||p.code||']',', ' ORDER BY p.code) FROM member p WHERE p.group_id=g.id),''),coalesce(gb.relation_description,'')
 FROM project_groups g LEFT JOIN project_group_bots gb ON gb.user_id=g.user_id AND gb.group_id=g.id AND gb.bot_id=$2
 WHERE g.user_id=$1 AND (gb.bot_id IS NOT NULL OR EXISTS(SELECT FROM member p WHERE p.group_id=g.id))
 ORDER BY code`, user, bot), &entries))
	lang := userLanguage(ctx, q, user)
	var out []string
	mask := a.sourceMask(ctx, q, user)
	for _, e := range entries {
		e.Name, e.Description, e.GroupName, e.RelationDescription = mask.text(e.Name), mask.text(e.Description), mask.text(e.GroupName), mask.text(e.RelationDescription)
		line := e.line(lang)
		a.checkMemoryContent(line, "")
		out = append(out, line)
	}
	return out
}

func idList(i input, key string) []string {
	var ids []string
	if raw, ok := i[key]; ok {
		require(json.Unmarshal(raw, &ids) == nil, 400, "invalid "+key)
	}
	if ids == nil {
		ids = []string{}
	}
	require(len(ids) <= 100, 400, "too many "+key)
	for _, id := range ids {
		safeID(id)
	}
	return ids
}

type memberRelation struct {
	BotID               string `json:"bot_id"`
	RelationDescription string `json:"relation_description"`
}

func relationDescription(s string) string {
	s = strings.TrimSpace(s)
	require(len([]rune(s)) <= 1000, 400, "relation description too long")
	return s
}
func memberRelations(i input) []memberRelation {
	var relations []memberRelation
	if raw, ok := i["member_relations"]; ok {
		require(json.Unmarshal(raw, &relations) == nil, 400, "invalid member_relations")
	}
	require(len(relations) <= 100, 400, "too many Pai relations")
	seen := map[string]bool{}
	for idx, r := range relations {
		safeID(r.BotID)
		require(!seen[r.BotID], 400, "duplicate Pai relation")
		seen[r.BotID] = true
		relations[idx].RelationDescription = relationDescription(r.RelationDescription)
	}
	return relations
}
func relationPayload(relations []memberRelation) json.RawMessage {
	b, err := json.Marshal(relations)
	must(err)
	return b
}

func (a *app) changeProjectMembers(ctx context.Context, t *sql.Tx, p actor, key string, group bool, i input) {
	table, column := "project_bots", "project_id"
	if group {
		table, column = "project_group_bots", "group_id"
	}
	link, unlink := idList(i, "link_bot_ids"), idList(i, "unlink_bot_ids")
	relations := memberRelations(i)
	if _, ok := i["bot_ids"]; ok {
		link = idList(i, "bot_ids")
		for _, r := range relations {
			link = appendUnique(link, r.BotID)
		}
		exec(ctx, t, "DELETE FROM "+table+" WHERE user_id=$1 AND "+column+"=$2 AND bot_id<>ALL($3::text[])", p.UserID, key, pq.Array(link))
	}
	for _, bot := range append(append([]string{}, link...), unlink...) {
		require(a.botAccess(ctx, t, p, bot), 404, "Pai not found")
	}
	for _, r := range relations {
		a.checkProjectText(ctx, t, p.UserID, r.RelationDescription)
		require(a.botAccess(ctx, t, p, r.BotID), 404, "Pai not found")
	}
	for _, bot := range link {
		exec(ctx, t, "INSERT INTO "+table+"(user_id,"+column+",bot_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", p.UserID, key, bot)
	}
	for _, r := range relations {
		exec(ctx, t, "INSERT INTO "+table+"(user_id,"+column+",bot_id,relation_description) VALUES($1,$2,$3,$4) ON CONFLICT(user_id,"+column+",bot_id) DO UPDATE SET relation_description=excluded.relation_description", p.UserID, key, r.BotID, r.RelationDescription)
	}
	for _, bot := range unlink {
		exec(ctx, t, "DELETE FROM "+table+" WHERE user_id=$1 AND "+column+"=$2 AND bot_id=$3", p.UserID, key, bot)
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
	a.changeProjectMembers(ctx, t, p, key, group, i)
}

func replaceMemoryFile(path string, body []byte) error {
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return writeMemoryFile(dir, filepath.Base(path), memoryFile{body: string(body), exists: true})
}
