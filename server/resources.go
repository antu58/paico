package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

func (a *app) me(w http.ResponseWriter, r *http.Request) {
	p, ctx := who(r), r.Context()
	jsonOut(w, 200, map[string]any{"subject": p.Subject, "user_id": p.UserID, "cloud_storage": a.cloudStorage(ctx, a.db, p.UserID)})
}

const projectMembers = `COALESCE((SELECT json_agg(json_build_object('bot_id',b.id,'name',b.name,'summary',b.summary,'relation_description',pb.relation_description,'updated_at',pb.updated_at) ORDER BY b.name,b.id) FROM project_bots pb JOIN bots b ON (b.user_id,b.id)=(pb.user_id,pb.bot_id) WHERE pb.user_id=x.user_id AND pb.project_id=x.id AND b.deleted_at IS NULL),'[]')`
const projectNodeRelationProjection = `COALESCE((SELECT json_agg(json_build_object('project_id',pn.project_id,'node_id',pn.node_id,'node_name',coalesce(nullif(n.alias,''),n.name),'relation_description',pn.relation_description) ORDER BY pn.node_id) FROM project_nodes pn JOIN agent_nodes n ON (n.user_id,n.id)=(pn.user_id,pn.node_id) WHERE pn.user_id=x.user_id AND pn.project_id=x.id),'[]')`
const projectSelect = `SELECT x.*,COALESCE((SELECT json_agg(b.bot_id ORDER BY b.bot_id) FROM project_bots b WHERE b.user_id=x.user_id AND b.project_id=x.id),'[]') AS bot_ids,` + projectMembers + ` AS members,` + projectNodeRelationProjection + ` AS node_relations FROM projects x WHERE x.user_id=$1`

// The event ring is bounded. Prefer its explicit source, then use personal
// revisions for older workspaces. Legacy upkeep also covered device changes:
// count a withdrawal only with a tombstone from the very same transaction.
const memoryChange = `coalesce(
 (SELECT json_build_object('at',created_at,'source',change_refs->>'source')
  FROM bot_memory_events WHERE (user_id,bot_id)=(x.user_id,x.id)
  AND change_refs->>'source' IN ('chat','upkeep') ORDER BY id DESC LIMIT 1),
 (SELECT json_build_object('at',m.at,'source',m.source) FROM (
  SELECT created_at AS at,CASE WHEN source_kind='upkeep' THEN 'upkeep' ELSE 'chat' END AS source
  FROM memory_revisions WHERE (user_id,bot_id)=(x.user_id,x.id)
  AND source_kind IN ('owner_dialog','owner_pinned','device_receipt','upkeep')
  UNION ALL
  SELECT e.created_at,CASE WHEN e.action='forget' THEN 'chat' ELSE 'upkeep' END
  FROM bot_memory_events e WHERE (e.user_id,e.bot_id)=(x.user_id,x.id)
  AND (e.action='forget' OR (e.action='upkeep' AND EXISTS (SELECT FROM memory_tombstones d
    WHERE (d.user_id,d.bot_id)=(x.user_id,x.id) AND d.xmin=e.xmin AND d.withdrawn_at<=e.created_at)))
 ) m ORDER BY m.at DESC LIMIT 1))`

const botColumns = `x.host_node_id,x.host_epoch,CASE WHEN x.chat_engine ~ '^(oauth|key)_' THEN jsonb_strip_nulls(jsonb_build_object('account_id',x.chat_engine,'model',x.chat_model,'thinking',nullif(x.chat_thinking,''))) END AS chat,x.chat_engine,x.chat_model,x.chat_thinking,x.user_id,x.id,x.kind,x.role_type,x.name,x.persona,x.avatar,x.avatar_file_id,x.avatar_filename,
 x.last_node_id,x.deleted_at,x.last_engine,x.summary,x.deleting_at`
const botSelect = "SELECT " + botColumns + "," + botProjectRelations + " AS project_relations FROM bots x WHERE x.user_id=$1"
const botProjectRelations = `COALESCE((SELECT json_agg(r ORDER BY r.code) FROM (SELECT p.id AS entity_id,'project'::text AS kind,p.id AS project_id,NULL::text AS group_id,p.code,p.name,pb.relation_description,pb.updated_at FROM project_bots pb JOIN projects p ON (p.user_id,p.id)=(pb.user_id,pb.project_id) WHERE pb.user_id=x.user_id AND pb.bot_id=x.id UNION ALL SELECT g.id,'project_group',NULL::text,g.id,g.code,g.name,gb.relation_description,gb.updated_at FROM project_bots gb JOIN project_groups g ON (g.user_id,g.id)=(gb.user_id,gb.group_id) WHERE gb.user_id=x.user_id AND gb.bot_id=x.id) r),'[]')`
const skillSelect = `SELECT s.user_id,s.id AS skill_id,s.id,s.name,s.description,s.scope,s.builtin,s.builtin_mountable,s.recommended_roles,s.tags,s.recommended_skill_id,v.version,v.content_hash,v.source_type,v.source_ref,v.references_manifest AS references,jsonb_array_length(v.references_manifest) AS reference_count,v.created_at FROM skills s JOIN LATERAL (SELECT * FROM skill_versions WHERE user_id=s.user_id AND skill_id=s.id ORDER BY version DESC LIMIT 1) v ON true WHERE s.user_id=$1 AND s.deleted_at IS NULL AND (NOT s.builtin OR s.builtin_mountable)`

func skillSearch(param string) string {
	return " AND (" + param + "='' OR strpos(lower(concat_ws(' ',s.name,s.description,array_to_string(s.tags,' '))),lower(" + param + "))>0)"
}

func (a *app) listQuery(r *http.Request, t, onlyID string) (string, []any) {
	args := []any{who(r).UserID}
	var query string
	alias := "x"
	switch t {
	case "projects":
		query = projectSelect
	case "bots":
		query = botSelect + " AND x.deleted_at IS NULL"
	case "skills":
		query = skillSelect
		alias = "s"
	}
	if onlyID != "" {
		query += " AND " + alias + ".id=$2"
		args = append(args, onlyID)
	} else if t == "skills" {
		query += skillSearch("$2")
		args = append(args, r.URL.Query().Get("query"))
	}
	return query, args
}
func (a *app) list(w http.ResponseWriter, r *http.Request, t string) {
	q, args := a.listQuery(r, t, "")
	rows := many(r.Context(), a.db, q, args...)
	if t == "bots" {
		var bots []map[string]any
		must(json.Unmarshal(rows, &bots))
		hosts := a.hosts(r.Context(), a.db, who(r))
		for _, b := range bots {
			hosts.decorate(b)
		}
		jsonOut(w, 200, bots)
		return
	}
	if t == "projects" {
		rows = a.attachProjectTasks(r.Context(), a.db, who(r).UserID, rows, "", false)
	}
	jsonOut(w, 200, rows)
}
func (a *app) get(w http.ResponseWriter, r *http.Request, t string) {
	if t == "bots" {
		p, ctx, bot := who(r), r.Context(), safeID(r.PathValue("id"))
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			require(a.botAccess(ctx, t, p, bot), 404, "Pai not found")
			a.syncSoulProfile(ctx, t, p.UserID, bot, false)
		})
	}
	if t == "bots" {
		jsonOut(w, 200, a.hostBot(r.Context(), a.db, who(r), safeID(r.PathValue("id"))))
		return
	}
	q, args := a.listQuery(r, t, safeID(r.PathValue("id")))
	row := one(r.Context(), a.db, q, args...)
	if t == "projects" {
		var projects []json.RawMessage
		must(json.Unmarshal(a.attachProjectTasks(r.Context(), a.db, who(r).UserID, mustJSON([]json.RawMessage{row}), "", false), &projects))
		if len(projects) == 1 {
			row = projects[0]
		}
	}
	jsonOut(w, 200, row)
}
func botFiles(name, persona, background string, summaries ...string) map[string]string {
	summary := ""
	if len(summaries) > 0 {
		summary = summaries[0]
	}
	return map[string]string{"SOUL.md": profileSoul(name, summary, "\n"+persona+"\n"), "MEMORY.md": "# Memory\n\n" + background + "\n"}
}
func botFileBytes(name, persona, background string, summaries ...string) int64 {
	var total int64
	for _, content := range botFiles(name, persona, background, summaries...) {
		total += int64(len(content))
	}
	return total
}
func (a *app) ensureBotFiles(user, bot, name, persona, background string, summaries ...string) {
	path := filepath.Join(a.root, user, "bots", bot)
	must(os.MkdirAll(path, 0700))
	for file, content := range botFiles(name, persona, background, summaries...) {
		f, err := os.OpenFile(filepath.Join(path, file), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if os.IsExist(err) {
			continue
		}
		must(err)
		_, err = f.WriteString(content)
		must(err)
		must(f.Close())
	}
}
func (a *app) insertBot(ctx context.Context, t *sql.Tx, p actor, key, project string, i input, host ...string) {
	if project != "" {
		require(a.projectAccess(ctx, t, p, safeID(project)), 404, "project not found")
	}
	name, persona := i.str("name"), i.raw("persona")
	if persona == "" {
		persona = i.raw("description")
	}
	lang := userLanguage(ctx, t, p.UserID)
	roleType := i.def("role_type", inferRole(name+" "+persona))
	if name == "" {
		name = map[string]string{"developer": localized(lang, "开发派派", "Developer Pai"), "project_manager": localized(lang, "项目派派", "Project Pai"), "group_manager": localized(lang, "协调派派", "Coordinator Pai"), "design": localized(lang, "设计派派", "Design Pai"), "product": localized(lang, "产品派派", "Product Pai"), "qa": localized(lang, "测试派派", "QA Pai"), "ops": localized(lang, "运维派派", "Operations Pai"), "growth": localized(lang, "增长派派", "Growth Pai")}[roleType]
		if name == "" {
			name = textPreview(strings.TrimSpace(persona), 16)
		}
	}
	require(name != "" && len([]rune(name)) <= 60, 400, "invalid Pai name")
	summary := memberSummaryIn(lang, i.str("summary"), roleType, persona)
	if persona == "" {
		persona = localized(lang, "我是派派协作（PaiCo）中的一位派派（Pai）。", "I’m a Pai in PaiCo. ") + summary
	}
	requestedAvatar := i.str("avatar")
	if _, supplied := i["avatar"]; supplied {
		require(requestedAvatar != "", 400, "invalid avatar")
	}
	avatar := a.projectAvatar(ctx, t, p.UserID, "", requestedAvatar)
	asset := a.avatarAsset(avatar)
	var node *string
	if len(host) > 0 {
		node = &host[0]
	} else {
		a.checkQuota(ctx, t, p.UserID, botFileBytes(name, persona, "", summary))
	}
	exec(ctx, t, `INSERT INTO bots(user_id,id,name,persona,role_type,avatar,avatar_file_id,avatar_filename,summary,host_node_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, p.UserID, key, name, persona, roleType, asset.ID, asset.FileID, asset.Filename, summary, node)
	a.mountRecommended(ctx, t, p.UserID, key, roleType, name+" "+persona)
	if node == nil {
		onTransactionRollback(t, func() { _ = os.RemoveAll(filepath.Join(a.root, p.UserID, "bots", key)) })
		a.ensureBotFiles(p.UserID, key, name, persona, "", summary)
	}
	if project != "" {
		exec(ctx, t, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", p.UserID, project, key)
	}
}

func (a *app) create(w http.ResponseWriter, r *http.Request, t string) {
	p, i, ctx := who(r), readInput(w, r), r.Context()
	if t == "bots" && (a.hostLogin || i["host_node_id"] != nil || !exists(ctx, a.db, "SELECT FROM bots WHERE user_id=$1 AND kind='secretary' AND host_node_id IS NULL", p.UserID)) {
		a.createHosted(w, r, i, false)
		return
	}
	key := id()
	name := i.str("name")
	if t == "bots" || t == "skills" {
		defer a.quotaWriteLock(ctx, p.UserID)()
	}
	switch t {
	case "projects":
		data := parseBootstrap(i)
		if name != "" {
			data.Name = name
		}
		tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, p.UserID); a.insertProject(ctx, t, p, key, data) })
	case "bots":
		tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, p.UserID); a.insertBot(ctx, t, p, key, i.str("project_id"), i) })
	case "skills":
		a.createSkill(ctx, p, key, i)
	}
	q, args := a.listQuery(r, t, key)
	row := one(ctx, a.db, q, args...)
	jsonOut(w, 201, row)
}
func validateThinking(v string) {
	require(v == "" || strings.Contains("|off|minimal|low|medium|high|xhigh|max|", "|"+v+"|") && !strings.Contains(v, "|"), 400, "invalid thinking level")
}
func (a *app) update(w http.ResponseWriter, r *http.Request, t string) {
	p, i, ctx, key := who(r), readInput(w, r), r.Context(), safeID(r.PathValue("id"))
	if t == "bots" {
		if i["host_node_id"] != nil || i["host_epoch"] != nil {
			panic(hostError{"HOST_MOVE_REQUIRED", "", false})
		}
		if a.hosted(ctx, a.db, p.UserID, key) {
			a.patchHost(w, r, p, key, i)
			return
		}
	}
	var choice *chatChoice
	var binding string
	if t == "bots" && i["chat"] != nil {
		for k := range i {
			require(k == "chat" || k == "name" || k == "persona" || k == "summary" || k == "avatar", 400, "invalid bot configuration")
		}
		w.Header().Set("Cache-Control", "no-store")
		a.requireOwner(r)
		a.cloudAgentSyncMu.RLock()
		defer a.cloudAgentSyncMu.RUnlock()
		defer a.cliSettingsLocks.lock(p.UserID)()
		choice = a.chatChoice(ctx, i["chat"], &binding, false)
	}
	if t == "bots" || t == "skills" {
		defer a.quotaWriteLock(ctx, p.UserID)()
	}
	if t == "projects" {
		tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, p.UserID); a.updateProjectEntity(ctx, t, p, key, false, i) })
	} else if t == "skills" {
		a.updateSkill(ctx, p, key, i)
	} else {
		tx(ctx, a.db, func(tx *sql.Tx) {
			if choice != nil {
				providerReadLock(ctx, tx)
				checkSelection(ctx, tx, choice.defaults(), binding)
			}
			userLock(ctx, tx, p.UserID)
			require(exists(ctx, tx, "SELECT 1 FROM "+t+" WHERE user_id=$1 AND id=$2", p.UserID, key), 404, "not found")
			if i["chat"] != nil {
				var d platformChatDefaults
				if choice != nil {
					d = choice.defaults()
				}
				changed(ctx, tx, `UPDATE bots SET chat_engine=$3,chat_model=$4,chat_thinking=$5 WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL`, p.UserID, key, d.Engine, d.Model, d.Thinking)
				delete(i, "chat")
				if len(i) == 0 {
					return
				}
			}
			a.updateBotProfileTx(ctx, tx, p, key, i)
		})
	}
	q, args := a.listQuery(r, t, key)
	row := one(ctx, a.db, q, args...)
	jsonOut(w, 200, row)
}
func (a *app) deleteBotRows(ctx context.Context, t *sql.Tx, user, bot string) {
	var removed []scheduleCandidate
	must(json.Unmarshal(many(ctx, t, `SELECT user_id,id FROM scheduled_tasks WHERE user_id=$1 AND executor_bot_id=$2`, user, bot), &removed))
	for _, s := range removed {
		resolveScheduleNotifications(ctx, t, user, s.ID)
	}
	exec(ctx, t, `DELETE FROM scheduled_tasks WHERE user_id=$1 AND executor_bot_id=$2`, user, bot)
	exec(ctx, t, "DELETE FROM workers WHERE user_id=$1 AND bot_id=$2", user, bot)
	changed(ctx, t, "DELETE FROM bots WHERE user_id=$1 AND id=$2", user, bot)
}

// The account lock fences dispatch and attachment uploads throughout deletion.
// Keep the member row until all explicit cleanup has succeeded.
func (a *app) deleteMember(ctx context.Context, p actor, key string, op *asyncOperation) {
	if op == nil {
		require(!exists(ctx, a.db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", p.UserID, key), 409, deletionInProgress)
	}
	const activeMemberTasks = `SELECT 1 FROM workers WHERE user_id=$1 AND bot_id=$2 AND status IN ` + collaborationActive + `
		UNION ALL SELECT 1 FROM task_cards WHERE user_id=$1 AND (from_bot_id=$2 OR to_bot_id=$2) AND status IN ('pending','running')`
	require(!exists(ctx, a.db, activeMemberTasks, p.UserID, key), 409, activeWorkersError)
	require(!exists(ctx, a.db, "SELECT 1 FROM items WHERE user_id=$1 AND bot_id=$2 AND status IN "+taskActive, p.UserID, key), 409, activeProjectTaskError)
	defer a.quotaWriteLock(ctx, p.UserID)()
	conn, release := a.attachmentDeletionConn(ctx, p.UserID)
	defer release()
	validate := func(q querier) {
		var kind string
		var deleting bool
		must(q.QueryRowContext(ctx, `SELECT kind,deleting_at IS NOT NULL FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL`, p.UserID, key).Scan(&kind, &deleting))
		require(kind != "secretary", 409, "SECRETARY_PROTECTED: 默认派派无法删除")
		require(op != nil || !deleting, 409, deletionInProgress)
		require(!exists(ctx, q, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND deleting_at IS NOT NULL", p.UserID, key), 409, deletionInProgress)
		require(!exists(ctx, q, activeMemberTasks, p.UserID, key), 409, activeWorkersError)
		require(!exists(ctx, q, "SELECT 1 FROM items WHERE user_id=$1 AND bot_id=$2 AND status IN "+taskActive, p.UserID, key), 409, activeProjectTaskError)
	}
	validate(conn)
	a.deleteAttachmentFiles(ctx, conn, p.UserID, key, true)
	tx(ctx, conn, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		notificationLock(ctx, t, p.UserID)
		validate(t)
		a.deleteBotRows(ctx, t, p.UserID, key)
		if op != nil {
			op.complete(ctx, t, p.UserID)
		}
		exec(ctx, t, storageEventSQL, p.UserID)
		// Validate any deferred foreign keys before deleting disk content.
		exec(ctx, t, "SET CONSTRAINTS ALL IMMEDIATE")
		func() {
			defer a.fileLocks.lock(p.UserID)()
			a.removeMemberDirectory(t, p.UserID, filepath.Join(a.root, p.UserID, "bots", key))
		}()
	})
	a.imManager().Wake()
	a.chatStreams.cancelBot(p.UserID, key)
	a.syncHosts(p)
}

// A recursive removal can partially succeed before an I/O failure. Preserve
// the member's core files for a rolled-back DB deletion, so its workspace can
// still load and the remaining cleanup can be retried.
func (a *app) removeMemberDirectory(t *sql.Tx, user, dir string) {
	files := map[string][]byte{}
	for _, name := range []string{"SOUL.md", "MEMORY.md"} {
		body, err := os.ReadFile(filepath.Join(dir, name))
		if os.IsNotExist(err) {
			continue
		}
		require(err == nil, 500, "STORAGE_CLEANUP_FAILED: 本地文件清理失败，请重试")
		files[name] = body
	}
	onTransactionRollback(t, func() {
		defer a.fileLocks.lock(user)()
		for name, body := range files {
			path := filepath.Join(dir, name)
			if _, err := os.Stat(path); os.IsNotExist(err) {
				if err = os.MkdirAll(filepath.Dir(path), 0700); err == nil {
					err = replaceMemoryFile(path, body)
				}
				if err != nil {
					log.Print("could not restore member file after deletion rollback")
				}
			}
		}
	})
	removeOperationPath(dir)
}

func removeOperationPath(path string) {
	if err := os.RemoveAll(path); err != nil {
		fail(500, "STORAGE_CLEANUP_FAILED: 本地文件清理失败，请重试")
	}
}

func (a *app) remove(w http.ResponseWriter, r *http.Request, t string) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	if t == "skills" {
		a.removeSkill(w, r, key)
		return
	}
	if t == "bots" {
		if asyncRequested(r) {
			a.acceptDeletion(w, r, "bot", key)
			return
		}
		a.deleteMember(ctx, p, key, nil)
		w.WriteHeader(204)
		return
	}
	tx(ctx, a.db, func(tx *sql.Tx) {
		userLock(ctx, tx, p.UserID)
		require(a.projectAccess(ctx, tx, p, key), 404, "project not found")
		require(!exists(ctx, tx, "SELECT 1 FROM workers WHERE user_id=$1 AND project_id=$2 AND status IN ('queued','running','waiting_user')", p.UserID, key), 409, activeWorkersError)
		require(!exists(ctx, tx, "SELECT 1 FROM items WHERE user_id=$1 AND project_id=$2 AND status IN "+taskActive, p.UserID, key), 409, activeProjectTaskError)
		exec(ctx, tx, "UPDATE workers SET project_id=NULL WHERE user_id=$1 AND project_id=$2", p.UserID, key)
		exec(ctx, tx, "UPDATE items SET project_id=NULL WHERE user_id=$1 AND project_id=$2", p.UserID, key)
		changed(ctx, tx, "DELETE FROM projects WHERE user_id=$1 AND id=$2", p.UserID, key)
	})
	func() {
		defer a.fileLocks.lock(p.UserID)()
		must(os.RemoveAll(filepath.Join(a.root, p.UserID, "projects", key)))
	}()
	a.storageCleanupEvent(p.UserID)
	w.WriteHeader(204)
}
func (a *app) projectNodes(w http.ResponseWriter, r *http.Request) {
	p, ctx, project := who(r), r.Context(), safeID(r.PathValue("id"))
	require(a.projectAccess(ctx, a.db, p, project), 404, "project not found")
	if r.Method == "GET" {
		jsonOut(w, 200, many(ctx, a.db, projectNodeRelations+" ORDER BY pn.node_id", p.UserID, project))
		return
	}
	a.requireOwner(r)
	i := readInput(w, r)
	scheduleFields(i, "relation_description")
	description := a.deviceRelationDescription(i["relation_description"])
	node := r.PathValue("nodeId")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.setProjectNodeRelation(ctx, t, p, project, node, description)
	})
	jsonOut(w, 200, one(ctx, a.db, projectNodeRelations+" AND pn.node_id=$3", p.UserID, project, node))
}

func (a *app) memory(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, bot := who(r), r.Context(), safeID(r.PathValue("id"))
	require(a.botAccess(ctx, a.db, p, bot), 404, "Pai not found")
	w.Header().Set("Cache-Control", "private, no-store")
	if a.hosted(ctx, a.db, p.UserID, bot) {
		a.readHostMemory(w, r, p, bot)
		return
	}
	var change *json.RawMessage
	if r.Method == "GET" {
		must(a.db.QueryRowContext(ctx, "SELECT "+memoryChange+" FROM bots x WHERE x.user_id=$1 AND x.id=$2", p.UserID, bot).Scan(&change))
	}
	if entry := r.URL.Query().Get("entry_id"); r.Method == "GET" && entry != "" {
		store := revisionStore{ctx, a.db, p.UserID, bot, a}
		result := store.search(input{"id": mustJSON(safeID(entry))}, "")
		result["memory_change"] = change
		jsonOut(w, 200, result)
		return
	}
	root := openMemoryRoot(a.root, p.UserID, bot)
	defer root.Close()
	if r.Method != "GET" {
		i := readInput(w, r)
		ctx, release := a.memoryWrite(ctx, p.UserID)
		defer release()
		var content string
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			require(a.botAccess(ctx, t, p, bot), 404, "Pai not found")
			content = i.raw("content")
			a.checkSourceText(ctx, t, p.UserID, content)
			require(len(content) > 0 && len(content) < 1<<20, 400, "non-empty memory content required")
			defer a.fileLocks.lock(p.UserID)()
			old := loadMemoryFile(root)
			require(old.exists, 409, "核心记忆文件缺失")
			store := revisionStore{ctx, t, p.UserID, bot, a}
			idx := parsePersonalIndex(old.body)
			store.ensure(idx)
			if r.Method == "POST" {
				point := memorySavePoint{Action: "remember", Note: a.memoryNote(content, "")}
				content = old.body
				if changed, _ := store.change(&point, "", "owner"); changed {
					content, _ = store.page(idx)
					a.publishPage(ctx, t, root, p.UserID, bot, "", "remember", "owner", old, content)
				}
				return
			}
			b := old.body
			a.checkMemoryContent(b, "")
			require(i.yes("confirm") && i.str("content_hash") == digest(string(b)), 409, "explicit confirmation and current content hash required")
			managed := managedProjectMemory(string(b))
			if strings.Contains(content, "<!-- skiff:project-memory:") {
				require(managed != "" && managedProjectMemory(content) == managed && strings.Count(content, "<!-- skiff:project-memory:") == 2, 409, "project memory block is managed by the server")
			} else if managed != "" {
				content += "\n" + managed + "\n"
			}
			var node, engine string
			must(t.QueryRowContext(ctx, "SELECT COALESCE(last_node_id,''),COALESCE(last_engine,'') FROM bots WHERE user_id=$1 AND id=$2", p.UserID, bot).Scan(&node, &engine))
			content = replaceNodePreference(content, node, engine)
			content = a.checkedMemoryReplacement(string(b), content)
			content = store.replacePage(idx, parsePersonalIndex(content))
			a.checkMemoryContent(content, "")
			if b == content {
				return
			}
			a.checkQuota(ctx, t, p.UserID, int64(len(content)))
			backup := "MEMORY.md.backup-" + id()
			must(writeMemoryFile(root, backup, old))
			onTransactionRollback(t, func() {
				defer a.fileLocks.lock(p.UserID)()
				if err := writeMemoryFile(root, "MEMORY.md", old); err != nil {
					log.Print("member memory restore failed")
					return
				}
				_ = root.Remove(backup)
			})
			must(writeMemoryFile(root, "MEMORY.md", memoryFile{body: content, exists: true}))
			a.recordMemoryEvent(ctx, t, p.UserID, bot, "", "replace", nil)
		})
		jsonOut(w, 200, map[string]string{"content": content, "content_hash": digest(content)})
		return
	}
	defer a.fileLocks.lock(p.UserID)()
	b := loadMemoryFile(root).body
	(revisionStore{ctx, a.db, p.UserID, bot, a}).verify(parsePersonalIndex(b))
	a.checkMemoryContent(b, "")
	jsonOut(w, 200, map[string]any{"content": b, "content_hash": digest(b), "memory_change": change})
}
