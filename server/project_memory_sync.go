package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"os"
	"path/filepath"
	"sort"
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

// replaceProjectMemory only rewrites the server-owned block. Ordinary notes,
// even ones mentioning a project code, are retained byte for byte.
func replaceProjectMemory(lang, old string, active map[string]string, deleted string) string {
	entries := map[string]string{}
	start := strings.Index(old, projectMemoryStart)
	end := -1
	if start >= 0 {
		if n := strings.Index(old[start+len(projectMemoryStart):], projectMemoryEnd); n >= 0 {
			end = start + len(projectMemoryStart) + n
			for _, line := range strings.Split(old[start+len(projectMemoryStart):end], "\n") {
				if head, ok := strings.CutPrefix(line, "- ["); ok {
					if code, _, ok := strings.Cut(head, "]"); ok {
						entries[code] = line
					}
				}
			}
		}
	}
	if deleted != "" {
		if _, ok := entries[deleted]; ok {
			entries[deleted] = "- [" + deleted + localized(lang, "] 已删除（历史归档，不再有效）", "] Deleted (archived)")
			delete(active, deleted)
		}
	}
	for code, line := range entries {
		if _, ok := active[code]; !ok && line != "- ["+code+"] 已删除（历史归档，不再有效）" && line != "- ["+code+"] Deleted (archived)" {
			entries[code] = "- [" + code + localized(lang, "] 已不再参与", "] No longer participating")
		}
	}
	for code, line := range active {
		entries[code] = line
	}
	if len(entries) == 0 && end < 0 {
		return old
	}
	keys := make([]string, 0, len(entries))
	for key := range entries {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	var block strings.Builder
	block.WriteString(projectMemoryStart)
	for _, key := range keys {
		block.WriteString(entries[key] + "\n")
	}
	block.WriteString(projectMemoryEnd)
	if end >= 0 {
		return old[:start] + block.String() + old[end+len(projectMemoryEnd):]
	}
	return old + "\n" + block.String() + "\n"
}

// Every project mutation serializes with userLock, then updates all affected
// member memories. A group summary includes its direct and aggregated members.
// Call with deleted set after deleting the entity, retaining the history.
func (a *app) syncProjectMemory(ctx context.Context, t *sql.Tx, user, deleted string) {
	lang := userLanguage(ctx, t, user)
	var entries []projectMemoryEntry
	must(json.Unmarshal(many(ctx, t, `SELECT p.code,p.name,p.description,COALESCE(g.code,'') AS group_code,COALESCE(g.name,'') AS group_name,pb.bot_id,'' AS children,pb.relation_description
	 FROM projects p JOIN project_bots pb ON (pb.user_id,pb.project_id)=(p.user_id,p.id) LEFT JOIN project_groups g ON (g.user_id,g.id)=(p.user_id,p.group_id) WHERE p.user_id=$1
	 UNION ALL
	 SELECT g.code,g.name,g.description,'','',b.bot_id,COALESCE((SELECT string_agg('['||p.code||']', ', ' ORDER BY p.code) FROM projects p WHERE p.user_id=g.user_id AND p.group_id=g.id),''),COALESCE(gb.relation_description,'')
	 FROM project_groups g JOIN LATERAL (SELECT bot_id FROM project_group_bots gb WHERE gb.user_id=g.user_id AND gb.group_id=g.id UNION SELECT pb.bot_id FROM projects p JOIN project_bots pb ON (pb.user_id,pb.project_id)=(p.user_id,p.id) WHERE p.user_id=g.user_id AND p.group_id=g.id) b ON true LEFT JOIN project_group_bots gb ON (gb.user_id,gb.group_id,gb.bot_id)=(g.user_id,g.id,b.bot_id) WHERE g.user_id=$1`, user), &entries))
	byBot := map[string]map[string]string{}
	for _, e := range entries {
		if byBot[e.BotID] == nil {
			byBot[e.BotID] = map[string]string{}
		}
		byBot[e.BotID][e.Code] = e.line(lang)
	}
	var bots []struct {
		ID      string `json:"id"`
		Name    string `json:"name"`
		Persona string `json:"persona"`
		Summary string `json:"summary"`
	}
	must(json.Unmarshal(many(ctx, t, "SELECT id,name,persona,summary FROM bots WHERE user_id=$1 AND deleted_at IS NULL", user), &bots))
	defer a.fileLocks.lock(user)()
	type memoryUpdate struct {
		path, bot string
		old, next []byte
		missing   bool
	}
	var updates []memoryUpdate
	var incoming int64
	for _, b := range bots {
		path := filepath.Join(a.root, user, "bots", b.ID, "MEMORY.md")
		old, err := os.ReadFile(path)
		missing := os.IsNotExist(err)
		base := string(old)
		if missing {
			// Recover a missing projection from the authoritative bot record.
			base = botFiles(b.Name, b.Persona, "")["MEMORY.md"]
			soul := filepath.Join(filepath.Dir(path), "SOUL.md")
			if _, e := os.Stat(soul); os.IsNotExist(e) {
				body := []byte(botFiles(b.Name, b.Persona, "", b.Summary)["SOUL.md"])
				incoming += int64(len(body))
				updates = append(updates, memoryUpdate{soul, b.ID, nil, body, true})
			}
		} else {
			must(err)
		}
		next := replaceProjectMemory(lang, base, byBot[b.ID], deleted)
		if !missing && next == string(old) {
			continue
		}
		incoming += int64(len(next) - len(old))
		updates = append(updates, memoryUpdate{path, b.ID, old, []byte(next), missing})
	}
	if len(updates) == 0 {
		return
	}
	// One net-byte admission check covers every affected member before any
	// file is changed. All mutation entry points hold the writer lease.
	a.checkQuota(ctx, t, user, incoming)
	var written []memoryUpdate
	onTransactionRollback(t, func() {
		defer a.fileLocks.lock(user)()
		for _, u := range written {
			var err error
			if u.missing {
				err = os.Remove(u.path)
			} else {
				err = replaceMemoryFile(u.path, u.old)
			}
			if err != nil && !os.IsNotExist(err) {
				log.Printf("project memory restore failed for member %s", u.bot)
			}
		}
	})
	for _, u := range updates {
		if u.missing {
			must(os.MkdirAll(filepath.Dir(u.path), 0700))
		}
		must(replaceMemoryFile(u.path, u.next))
		written = append(written, u)
		exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('bot.updated',$1,'bot',$2,'{}')`, user, u.bot)
	}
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
	a.syncProjectMemory(ctx, t, p.UserID, "")
}

func replaceMemoryFile(path string, body []byte) error {
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer dir.Close()
	return writeMemoryFile(dir, filepath.Base(path), memoryFile{body: string(body), exists: true})
}
