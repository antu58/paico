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
	"time"
)

func (a *app) me(w http.ResponseWriter, r *http.Request) {
	p, ctx := who(r), r.Context()
	jsonOut(w, 200, map[string]any{"subject": p.Subject, "user_id": p.UserID, "cloud_storage": a.cloudStorage(ctx, a.db, p.UserID)})
}

const projectMembers = `COALESCE((SELECT json_agg(json_build_object('bot_id',b.id,'name',b.name,'summary',b.summary,'relation_description',pb.relation_description,'updated_at',pb.updated_at) ORDER BY b.name,b.id) FROM project_bots pb JOIN bots b ON (b.user_id,b.id)=(pb.user_id,pb.bot_id) WHERE pb.user_id=x.user_id AND pb.project_id=x.id AND b.deleted_at IS NULL),'[]')`
const projectNodeRelationProjection = `COALESCE((SELECT json_agg(json_build_object('project_id',pn.project_id,'node_id',pn.node_id,'node_name',coalesce(nullif(n.alias,''),n.name),'relation_description',pn.relation_description) ORDER BY pn.node_id) FROM project_nodes pn JOIN agent_nodes n ON (n.user_id,n.id)=(pn.user_id,pn.node_id) WHERE pn.user_id=x.user_id AND pn.project_id=x.id),'[]')`
const projectSelect = `SELECT x.*,'[]'::json AS node_ids,NULL::text AS default_node_id,COALESCE((SELECT json_agg(b.bot_id ORDER BY b.bot_id) FROM project_bots b WHERE b.user_id=x.user_id AND b.project_id=x.id),'[]') AS bot_ids,` + projectMembers + ` AS members,` + projectNodeRelationProjection + ` AS node_relations FROM projects x WHERE x.user_id=$1`
const botProjectRelations = `COALESCE((SELECT json_agg(r ORDER BY r.code) FROM (SELECT p.id AS entity_id,'project'::text AS kind,p.id AS project_id,NULL::text AS group_id,p.code,p.name,pb.relation_description,pb.updated_at FROM project_bots pb JOIN projects p ON (p.user_id,p.id)=(pb.user_id,pb.project_id) WHERE pb.user_id=x.user_id AND pb.bot_id=x.id UNION ALL SELECT g.id,'project_group',NULL::text,g.id,g.code,g.name,gb.relation_description,gb.updated_at FROM project_group_bots gb JOIN project_groups g ON (g.user_id,g.id)=(gb.user_id,gb.group_id) WHERE gb.user_id=x.user_id AND gb.bot_id=x.id) r),'[]')`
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
		query = "SELECT x.*," + botProjectRelations + " AS project_relations FROM bots x WHERE x.user_id=$1 AND x.deleted_at IS NULL"
	case "items":
		query = "SELECT x.* FROM items x WHERE x.user_id=$1"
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
	if t == "connectors" {
		a.requireOwner(r)
		jsonOut(w, 200, a.connectorsFor(r.Context(), a.db, who(r).UserID, ""))
		return
	}
	q, args := a.listQuery(r, t, "")
	rows := many(r.Context(), a.db, q, args...)
	if t == "projects" {
		rows = a.attachProjectTasks(r.Context(), a.db, who(r).UserID, rows, "", false)
	}
	if t == "bots" {
		rows = a.chatPreferenceRows(rows)
	}
	jsonOut(w, 200, rows)
}
func (a *app) get(w http.ResponseWriter, r *http.Request, t string) {
	if t == "connectors" {
		a.requireOwner(r)
		jsonOut(w, 200, a.connectorFor(r.Context(), a.db, who(r).UserID, safeID(r.PathValue("id"))))
		return
	}
	if t == "bots" {
		p, ctx, bot := who(r), r.Context(), safeID(r.PathValue("id"))
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			require(a.botAccess(ctx, t, p, bot), 404, "Pai not found")
			a.syncSoulProfile(ctx, t, p.UserID, bot, false)
		})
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
	if t == "bots" {
		row = a.chatPreferenceRow(row)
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
	must(os.MkdirAll(filepath.Join(path, "memory"), 0700))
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
func (a *app) insertBot(ctx context.Context, t *sql.Tx, p actor, key, project string, i input) {
	if project != "" {
		require(a.projectAccess(ctx, t, p, safeID(project), ""), 404, "project not found")
	}
	name, persona := i.str("name"), i.raw("persona")
	if persona == "" {
		persona = i.raw("description")
	}
	roleType := i.def("role_type", inferRole(name+" "+persona))
	if name == "" {
		name = map[string]string{"developer": "开发派派", "project_manager": "项目派派", "group_manager": "协调派派", "design": "设计派派", "product": "产品派派", "qa": "测试派派", "ops": "运维派派", "growth": "增长派派"}[roleType]
		if name == "" {
			name = textPreview(strings.TrimSpace(persona), 16)
		}
	}
	require(name != "" && len([]rune(name)) <= 60, 400, "invalid Pai name")
	summary := memberSummary(i.str("summary"), roleType, persona)
	if persona == "" {
		persona = "我是派派协作（PaiCo）中的一位派派（Pai）。" + summary
	}
	requestedAvatar := i.str("avatar")
	if _, supplied := i["avatar"]; supplied {
		require(validAvatar(requestedAvatar), 400, "invalid avatar")
	}
	avatar := a.projectAvatar(ctx, t, p.UserID, "", requestedAvatar)
	asset := a.avatarAsset(avatar)
	a.checkQuota(ctx, t, p.UserID, botFileBytes(name, persona, "", summary))
	d := a.platformChatDefaults()
	exec(ctx, t, `INSERT INTO bots(user_id,id,name,persona,role_type,avatar,avatar_file_id,avatar_filename,summary,chat_engine,chat_model,chat_thinking) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, p.UserID, key, name, persona, roleType, asset.ID, asset.FileID, asset.Filename, summary, d.Engine, d.Model, d.Thinking)
	a.mountRecommended(ctx, t, p.UserID, key, roleType, name+" "+persona)
	onTransactionRollback(t, func() { _ = os.RemoveAll(filepath.Join(a.root, p.UserID, "bots", key)) })
	a.ensureBotFiles(p.UserID, key, name, persona, "", summary)
	if project != "" {
		exec(ctx, t, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", p.UserID, project, key)
		a.syncProjectMemory(ctx, t, p.UserID, "")
	}
}

func (a *app) create(w http.ResponseWriter, r *http.Request, t string) {
	if t == "connectors" {
		a.saveConnector(w, r, true)
		return
	}
	p, i, ctx := who(r), readInput(w, r), r.Context()
	key := id()
	name := i.str("name")
	if t == "projects" || t == "bots" || t == "skills" {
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
	case "items":
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			exec(ctx, t, "INSERT INTO items(user_id,id,project_id,title,description,status,decision,question_card) VALUES($1,$2,$3,$4,$5,$6,$7,$8)", p.UserID, key, i.nullable("project_id"), required(i.str("title")), i.raw("description"), i.def("status", "todo"), i.raw("decision"), validatedQuestion(i))
			a.syncItemSession(ctx, t, p, key, "")
		})
	}
	q, args := a.listQuery(r, t, key)
	row := one(ctx, a.db, q, args...)
	if t == "bots" {
		row = a.chatPreferenceRow(row)
	}
	jsonOut(w, 201, row)
}
func validateThinking(v string) {
	require(v == "" || strings.Contains("|off|minimal|low|medium|high|xhigh|max|", "|"+v+"|") && !strings.Contains(v, "|"), 400, "invalid thinking level")
}
func (a *app) update(w http.ResponseWriter, r *http.Request, t string) {
	if t == "connectors" {
		a.saveConnector(w, r, false)
		return
	}
	p, i, ctx, key := who(r), readInput(w, r), r.Context(), safeID(r.PathValue("id"))
	if t == "bots" || t == "skills" || t == "projects" {
		defer a.quotaWriteLock(ctx, p.UserID)()
	}
	allowed := map[string][]string{"projects": {"name", "description", "group_id"}, "bots": {"name", "summary", "persona", "avatar"}, "items": {"title", "description", "status", "decision", "project_id", "question_card"}}
	if t == "projects" {
		tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, p.UserID); a.updateProjectEntity(ctx, t, p, key, false, i) })
	} else if t == "skills" {
		a.updateSkill(ctx, p, key, i)
	} else {
		tx(ctx, a.db, func(tx *sql.Tx) {
			userLock(ctx, tx, p.UserID)
			require(exists(ctx, tx, "SELECT 1 FROM "+t+" WHERE user_id=$1 AND id=$2", p.UserID, key), 404, "not found")
			if t == "bots" {
				a.updateBotProfileTx(ctx, tx, p, key, i)
				return
			}
			if t == "items" && i["decision"] != nil {
				require(i.str("task_id") == key && exists(ctx, tx, `SELECT FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
                WHERE s.user_id=$1 AND m.item_id=$2 AND m.id=$3 AND m.card_status IS NULL`, p.UserID, key, safeID(i.str("activity_id"))), 409, "item decision no longer active")
			}
			for _, f := range allowed[t] {
				if _, ok := i[f]; !ok {
					continue
				}
				var value any = i.raw(f)
				if f == "name" || f == "title" {
					value = required(i.str(f))
					if t == "bots" {
						require(len([]rune(value.(string))) <= 60, 400, "name too long")
					}
				}
				if f == "avatar" {
					canonical := validateAvatarChoice(i.str(f), false)
					asset := a.avatarAsset(canonical)
					exec(ctx, tx, "UPDATE bots SET avatar=$3,avatar_file_id=$4,avatar_filename=$5 WHERE user_id=$1 AND id=$2", p.UserID, key, asset.ID, asset.FileID, asset.Filename)
					continue
				}
				if f == "summary" {
					value = strings.TrimSpace(i.raw(f))
					require(len([]rune(value.(string))) <= 120, 400, "summary too long")
				}
				if t == "items" && f == "project_id" {
					require(!exists(ctx, tx, "SELECT 1 FROM items WHERE user_id=$1 AND id=$2 AND (bot_id<>'' OR EXISTS(SELECT 1 FROM workers w WHERE (w.user_id,w.task_id)=(items.user_id,items.id)) OR EXISTS(SELECT 1 FROM bot_collaborations c WHERE (c.user_id,c.task_id)=(items.user_id,items.id)))", p.UserID, key), 409, "cannot move a managed task")
				}
				if f == "project_id" || f == "group_id" || f == "default_node_id" {
					value = i.nullable(f)
				}
				if f == "enabled" {
					value = i.yes(f)
				}
				if f == "question_card" {
					value = validatedQuestion(i)
				}
				if f == "default_engine" {
					engine := configString(i, f)
					require(engine == "" || validAgentKind(engine), 400, "invalid default engine")
					value = engine
				}
				if f == "thinking" || f == "worker_thinking" {
					level := configString(i, f)
					validateThinking(level)
					value = level
				}
				if f == "worker_model" {
					model := configString(i, f)
					validateWorkerModel(model)
					value = model
				}
				exec(ctx, tx, "UPDATE "+t+" SET "+f+"=$3 WHERE user_id=$1 AND id=$2", p.UserID, key, value)
			}
			if t == "items" {
				a.syncItemSession(ctx, tx, p, key, "")
			}
		})
	}
	q, args := a.listQuery(r, t, key)
	row := one(ctx, a.db, q, args...)
	if t == "bots" {
		row = a.chatPreferenceRow(row)
	}
	jsonOut(w, 200, row)
}
func (a *app) deleteBotRows(ctx context.Context, t *sql.Tx, user, bot string) {
	var removed []scheduleCandidate
	must(json.Unmarshal(many(ctx, t, `SELECT user_id,id FROM scheduled_tasks WHERE user_id=$1 AND executor_bot_id=$2`, user, bot), &removed))
	for _, s := range removed {
		resolveScheduleNotifications(ctx, t, user, s.ID)
	}
	exec(ctx, t, `DELETE FROM scheduled_tasks WHERE user_id=$1 AND executor_bot_id=$2`, user, bot)
	exec(ctx, t, `UPDATE scheduled_tasks SET creator_bot_id=NULL,updated_at=now() WHERE user_id=$1 AND creator_bot_id=$2`, user, bot)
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
		UNION ALL SELECT 1 FROM bot_collaborations WHERE user_id=$1 AND (from_bot_id=$2 OR to_bot_id=$2) AND status IN ` + collaborationActive
	require(!exists(ctx, a.db, activeMemberTasks, p.UserID, key), 409, activeWorkersError)
	require(!exists(ctx, a.db, "SELECT 1 FROM items WHERE user_id=$1 AND bot_id=$2 AND status IN "+taskActive, p.UserID, key), 409, activeProjectTaskError)
	defer a.quotaWriteLock(ctx, p.UserID)()
	conn, release := a.attachmentDeletionConn(ctx, p.UserID)
	defer release()
	validate := func(q querier) {
		var kind string
		var deleting bool
		must(q.QueryRowContext(ctx, `SELECT kind,deleting_at IS NOT NULL FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL`, p.UserID, key).Scan(&kind, &deleting))
		require(kind != "secretary", 409, "SECRETARY_PROTECTED: 艾拉是受保护的默认派派，无法删除")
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
	// Retain bounded regular topic notes as well if recursive deletion fails.
	if info, err := os.Lstat(filepath.Join(dir, "memory")); err == nil && info.IsDir() {
		notes, err := os.OpenRoot(filepath.Join(dir, "memory"))
		must(err)
		defer notes.Close()
		entries, err := os.ReadDir(filepath.Join(dir, "memory"))
		must(err)
		for _, entry := range entries {
			slug, ok := strings.CutSuffix(entry.Name(), ".md")
			if ok && topicSlug.MatchString(slug) && entry.Type().IsRegular() {
				files[topicPath(slug)] = []byte(loadMemoryFile(notes, entry.Name(), memoryTopicBytes).body)
			}
		}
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
	if t == "connectors" {
		a.deleteBotConnector(w, r)
		return
	}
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
	if t == "projects" {
		// Check before waiting for a cloud worker's quota lease, and recheck
		// below under the authorization lock to fence concurrent dispatch.
		require(!exists(ctx, a.db, "SELECT 1 FROM workers WHERE user_id=$1 AND project_id=$2 AND status IN ('queued','running','waiting_user')", p.UserID, key), 409, activeWorkersError)
		defer a.quotaWriteLock(ctx, p.UserID)()
	}
	tx(ctx, a.db, func(tx *sql.Tx) {
		userLock(ctx, tx, p.UserID)
		switch t {
		case "projects":
			require(a.projectAccess(ctx, tx, p, key, ""), 404, "project not found")
			require(!exists(ctx, tx, "SELECT 1 FROM workers WHERE user_id=$1 AND project_id=$2 AND status IN ('queued','running','waiting_user')", p.UserID, key), 409, activeWorkersError)
			require(!exists(ctx, tx, "SELECT 1 FROM items WHERE user_id=$1 AND project_id=$2 AND status IN "+taskActive, p.UserID, key), 409, activeProjectTaskError)
			var code string
			must(tx.QueryRowContext(ctx, "SELECT code FROM projects WHERE user_id=$1 AND id=$2", p.UserID, key).Scan(&code))
			exec(ctx, tx, "UPDATE workers SET project_id=NULL WHERE user_id=$1 AND project_id=$2", p.UserID, key)
			exec(ctx, tx, "UPDATE items SET project_id=NULL WHERE user_id=$1 AND project_id=$2", p.UserID, key)
			changed(ctx, tx, "DELETE FROM projects WHERE user_id=$1 AND id=$2", p.UserID, key)
			a.syncProjectMemory(ctx, tx, p.UserID, code)
		default:
			changed(ctx, tx, "DELETE FROM "+t+" WHERE user_id=$1 AND id=$2", p.UserID, key)
		}
	})
	func() {
		defer a.fileLocks.lock(p.UserID)()
		if t == "projects" {
			must(os.RemoveAll(filepath.Join(a.root, p.UserID, "projects", key)))
		}
	}()
	if t == "projects" {
		a.storageCleanupEvent(p.UserID)
	}
	w.WriteHeader(204)
}
func (a *app) projectNodes(w http.ResponseWriter, r *http.Request) {
	p, ctx, project := who(r), r.Context(), safeID(r.PathValue("id"))
	require(a.projectAccess(ctx, a.db, p, project, ""), 404, "project not found")
	if r.Method == "GET" {
		jsonOut(w, 200, many(ctx, a.db, projectNodeRelations+" ORDER BY pn.node_id", p.UserID, project))
		return
	}
	if r.Method == "PATCH" {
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
		return
	}
	fail(http.StatusGone, "PROJECT_NODES_REMOVED: 项目已解绑设备，请在执行确认时选择设备")
}

func (a *app) memory(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, bot := who(r), r.Context(), safeID(r.PathValue("id"))
	require(a.botAccess(ctx, a.db, p, bot), 404, "Pai not found")
	path := filepath.Join(a.root, p.UserID, "bots", bot, "MEMORY.md")
	if r.Method != "GET" {
		i := readInput(w, r)
		ctx, release := a.memoryWrite(ctx, p.UserID)
		defer release()
		var content string
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			require(a.botAccess(ctx, t, p, bot), 404, "Pai not found")
			defer a.fileLocks.lock(p.UserID)()
			b, err := os.ReadFile(path)
			must(err)
			var backup string
			replaced := false
			defer func() {
				if backup != "" && !replaced {
					_ = os.Remove(backup)
				}
			}()
			content = i.raw("content")
			require(len(content) > 0 && len(content) < 1<<20, 400, "non-empty memory content required")
			if r.Method == "POST" {
				require(!strings.Contains(content, "<!-- skiff:project-memory:") && !strings.Contains(content, nodePreferencePrefix) && !strings.Contains(content, legacyNodePreferencePrefix) && !strings.Contains(content, devicePreferencePrefix), 400, "受控记忆由服务端维护")
				m := memoryEdit{core: memoryFile{body: string(b), exists: true}, idx: parsePersonalIndex(string(b)), date: time.Now().In(memoryZone).Format("2006-01-02")}
				m.remember(a.safeMemoryText(content, ""), "", "", false)
				if len(m.changes) == 0 {
					content = string(b)
					return
				}
				content = m.changes[0].next.body
				a.checkQuota(ctx, t, p.UserID, int64(len(content)-len(b)))
			} else {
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
				// The retained backup replaces the old original's storage.
				a.checkQuota(ctx, t, p.UserID, int64(len(content)))
				backup = path + ".backup-" + id()
				must(os.WriteFile(backup, b, 0600))
			}
			must(replaceMemoryFile(path, []byte(content)))
			replaced = true
			onTransactionRollback(t, func() {
				if err := replaceMemoryFile(path, b); err != nil {
					log.Print("member memory restore failed")
				}
				if backup != "" {
					_ = os.Remove(backup)
				}
			})
			a.recordMemoryEvent(ctx, t, p.UserID, bot, "", "replace", "主人更新了核心记忆")
		})
		jsonOut(w, 200, map[string]string{"content": content, "content_hash": digest(content)})
		return
	}
	defer a.fileLocks.lock(p.UserID)()
	b, err := os.ReadFile(path)
	must(err)
	jsonOut(w, 200, map[string]string{"content": string(b), "content_hash": digest(string(b))})
}
