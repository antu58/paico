package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

func (a *app) me(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	v := map[string]any{"subject": p.Subject, "user_id": p.UserID}
	if seat := currentSeat(r.Context()); seat != nil {
		v["seat"] = seat
	}
	jsonOut(w, 200, v)
}

const botMCP = `COALESCE((SELECT json_agg(m.id ORDER BY m.id) FROM bot_mcp_servers bm JOIN mcp_servers m ON (m.user_id,m.id)=(bm.user_id,bm.server_id) WHERE bm.user_id=x.user_id AND bm.bot_id=x.id AND m.enabled),'[]') AS mcp_server_ids`
const botColumns = botMCP + `,x.setup_status,x.setup_error,x.summary AS description,x.description_zh,x.description_en,x.host_node_id,x.host_epoch,x.memory_updated_at,NULL AS chat,x.chat_engine,x.chat_provider,x.chat_model,x.chat_thinking,x.chat_speed,x.user_id,x.id,x.kind,x.role_type,x.name,x.persona,x.avatar,x.avatar_file_id,x.avatar_filename,
 x.last_node_id,x.deleted_at,x.last_engine,x.summary,x.deleting_at,` + temporaryPaiSQL + ` AS temporary`
const temporaryPaiSQL = `coalesce(starts_with(x.setup_hash,'` + temporarySetup + `'),false)`
const botSelect = "SELECT " + botColumns + " FROM bots x WHERE x.user_id=$1"
const skillSelect = `SELECT s.user_id,s.id AS skill_id,s.id,s.name,s.description,s.scope,s.builtin,s.builtin_mountable,s.recommended_roles,s.tags,s.recommended_skill_id,v.version,v.content_hash,v.source_type,v.source_ref,v.references_manifest AS references,jsonb_array_length(v.references_manifest) AS reference_count,v.created_at FROM skills s JOIN LATERAL (SELECT * FROM skill_versions WHERE user_id=s.user_id AND skill_id=s.id ORDER BY version DESC LIMIT 1) v ON true WHERE s.user_id=$1 AND s.deleted_at IS NULL AND (NOT s.builtin OR s.builtin_mountable)`

func skillSearch(param string) string {
	return " AND (" + param + "='' OR strpos(lower(concat_ws(' ',s.name,s.description,array_to_string(s.tags,' '))),lower(" + param + "))>0)"
}

func (a *app) listQuery(r *http.Request, t, onlyID string) (string, []any) {
	args := []any{who(r).UserID}
	var query string
	alias := "x"
	switch t {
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
	jsonOut(w, 200, rows)
}
func (a *app) get(w http.ResponseWriter, r *http.Request, t string) {
	if t == "bots" {
		row := a.hostBot(r.Context(), a.db, who(r), safeID(r.PathValue("id")))
		var override *protocol.ModelSelection
		if c, ok := row["chat_model"].(protocol.ModelSelection); ok {
			override = &c
		}
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(who(r).UserID, row["host_node_id"].(string))]
		a.nodesMu.Unlock()
		if resolved := n.managedResolution(r.Context(), "chat", override); resolved != nil {
			row["inherited"] = resolved.Source != "bot"
			row["effective_chat_model"] = effectiveModel(*resolved)
		}
		jsonOut(w, 200, row)
		return
	}
	q, args := a.listQuery(r, t, safeID(r.PathValue("id")))
	row := one(r.Context(), a.db, q, args...)
	jsonOut(w, 200, row)
}
func (a *app) insertBot(ctx context.Context, t *sql.Tx, p actor, key string, i input, node string) {
	name, persona := i.str("name"), i.raw("persona")
	if persona == "" {
		persona = i.raw("description")
	}
	lang := userLanguage(ctx, t, p.UserID)
	roleType := i.def("role_type", inferRole(name+" "+persona))
	if name == "" {
		name = map[string]string{"developer": localized(lang, "开发派派", "Developer Pai"), "design": localized(lang, "设计派派", "Design Pai"), "product": localized(lang, "产品派派", "Product Pai"), "qa": localized(lang, "测试派派", "QA Pai"), "ops": localized(lang, "运维派派", "Operations Pai"), "growth": localized(lang, "增长派派", "Growth Pai")}[roleType]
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
	avatar := a.memberAvatar(ctx, t, p.UserID, requestedAvatar)
	asset := a.paiAvatarAsset(avatar, false)
	exec(ctx, t, `INSERT INTO bots(user_id,id,name,persona,role_type,avatar,avatar_file_id,avatar_filename,summary,host_node_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, p.UserID, key, name, persona, roleType, asset.ID, asset.FileID, asset.Filename, summary, node)
	finishPaiOnboarding(ctx, t, p.UserID)
	mountPersonalSkills(ctx, t, p.UserID, key, roleType, name+" "+persona)
}

func (a *app) create(w http.ResponseWriter, r *http.Request, t string) {
	p, i, ctx := who(r), readInput(w, r), r.Context()
	if t == "bots" {
		a.startSetup(w, r, i, "")
		return
	}
	key := id()
	a.createSkill(ctx, p, key, i)
	q, args := a.listQuery(r, t, key)
	row := one(ctx, a.db, q, args...)
	jsonOut(w, 201, row)
}
func validateThinking(v string) {
	require(v == "" || protocol.ValidThinkingLevel(v), 400, "invalid thinking level")
}
func (a *app) update(w http.ResponseWriter, r *http.Request, t string) {
	p, i, ctx, key := who(r), readInput(w, r), r.Context(), safeID(r.PathValue("id"))
	if t == "bots" {
		require(i["temporary"] == nil, 400, "retention cannot be changed")
		if i["host_node_id"] != nil || i["host_epoch"] != nil {
			panic(hostError{"HOST_MOVE_REQUIRED", "", false})
		}
		a.patchHost(w, r, p, key, i)
		return
	}
	a.updateSkill(ctx, p, key, i)
	q, args := a.listQuery(r, t, key)
	row := one(ctx, a.db, q, args...)
	jsonOut(w, 200, row)
}

// The bot event in this transaction also invalidates the workspace guide.
func finishPaiOnboarding(ctx context.Context, t *sql.Tx, user string) {
	exec(ctx, t, "UPDATE users SET onboarding_complete=true WHERE id=$1 AND NOT onboarding_complete", user)
}

func (a *app) deleteBotRows(ctx context.Context, t *sql.Tx, user, bot string) {
	var removed []scheduleCandidate
	must(json.Unmarshal(many(ctx, t, `SELECT user_id,id FROM scheduled_tasks WHERE user_id=$1 AND executor_bot_id=$2`, user, bot), &removed))
	for _, s := range removed {
		resolveScheduleNotifications(ctx, t, user, s.ID)
	}
	exec(ctx, t, `DELETE FROM scheduled_tasks WHERE user_id=$1 AND executor_bot_id=$2`, user, bot)
	retireSessionDirectories(ctx, t, user, bot, "")
	exec(ctx, t, "DELETE FROM workers WHERE user_id=$1 AND bot_id=$2", user, bot)
	exec(ctx, t, "INSERT INTO host_bot_cleanup SELECT user_id,host_node_id,id FROM bots WHERE user_id=$1 AND id=$2", user, bot)
	// Preserve history when deleting a pre-watermark Pai, not a failed setup.
	exec(ctx, t, `UPDATE users SET onboarding_complete=true WHERE id=$1 AND NOT onboarding_complete
		AND EXISTS (SELECT FROM bots WHERE user_id=$1 AND id=$2 AND setup_status='ready')`, user, bot)
	var temporary bool
	must(t.QueryRowContext(ctx, "DELETE FROM bots x WHERE user_id=$1 AND id=$2 RETURNING "+temporaryPaiSQL, user, bot).Scan(&temporary))
	if temporary {
		// Delete after session cascades have released the task cards. Keep
		// ordinary history and never rewind the global task number sequence.
		exec(ctx, t, "DELETE FROM items WHERE user_id=$1 AND bot_id=$2 AND status IN ('done','canceled')", user, bot)
	}
	// A root cascades through both parent and reply edges. Keep the entire
	// chain while any participant, anchor or outside reference survives.
	exec(ctx, t, `DELETE FROM task_cards root WHERE root.user_id=$1 AND root.id=root.root_id
	  AND EXISTS (SELECT FROM task_cards c WHERE c.user_id=$1 AND c.root_id=root.id AND $2 IN (c.from_bot_id,c.to_bot_id))
	  AND NOT EXISTS (SELECT FROM task_cards c WHERE c.user_id=$1 AND c.root_id=root.id AND (
	    c.status IN `+cardActive+` OR c.task_id IS NOT NULL OR c.origin_session_id IS NOT NULL OR c.target_session_id IS NOT NULL
	    OR EXISTS (SELECT FROM bots WHERE user_id=$1 AND id IN (c.from_bot_id,c.to_bot_id))
	    OR EXISTS (SELECT FROM items WHERE user_id=$1 AND id=c.target_task_id)
	    OR EXISTS (SELECT FROM bot_sessions WHERE user_id=$1 AND collaboration_id=c.id)
	    OR EXISTS (SELECT FROM workers WHERE user_id=$1 AND (collaboration_id=c.id OR id=c.target_worker_id))
	    OR EXISTS (SELECT FROM task_cards x WHERE x.user_id=$1 AND x.root_id<>root.id AND c.id IN (x.depends_on_id,x.parent_id,x.reply_to_card_id))))`, user, bot)
}

func checkMemberActivity(ctx context.Context, q querier, user, key string) {
	const activeMemberTasks = `SELECT 1 FROM workers WHERE user_id=$1 AND bot_id=$2 AND status IN ` + collaborationActive + `
 UNION ALL SELECT 1 FROM task_cards WHERE user_id=$1 AND (from_bot_id=$2 OR to_bot_id=$2) AND status IN ('pending','running')`
	require(!exists(ctx, q, activeMemberTasks, user, key), 409, activeWorkersError)
	require(!exists(ctx, q, "SELECT 1 FROM items WHERE user_id=$1 AND bot_id=$2 AND status IN "+taskActive, user, key), 409, activeTaskError)
}

func checkMemberDeletion(ctx context.Context, q querier, user, key string, claimed bool) {
	var deleting bool
	must(q.QueryRowContext(ctx, `SELECT deleting_at IS NOT NULL FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL`, user, key).Scan(&deleting))
	require(claimed || !deleting, 409, deletionInProgress)
	require(!exists(ctx, q, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND deleting_at IS NOT NULL", user, key), 409, deletionInProgress)
	checkMemberActivity(ctx, q, user, key)
}

func (a *app) deleteMember(ctx context.Context, p actor, key string, op *asyncOperation) {
	if op == nil {
		require(!exists(ctx, a.db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", p.UserID, key), 409, deletionInProgress)
	}
	checkMemberActivity(ctx, a.db, p.UserID, key)
	a.withChatDeletion(ctx, p.UserID, func(conn *sql.Conn) {
		a.deleteMemberLocked(ctx, conn, p, key, op, nil)
	})
	a.memberDeleted(p, key)
}

// The account lock fences dispatch, proposal cancellation and attachment uploads.
// Keep the member row until all explicit cleanup has succeeded.
func (a *app) deleteMemberLocked(ctx context.Context, conn *sql.Conn, p actor, key string, op *asyncOperation, settle func(*sql.Tx)) {
	checkMemberDeletion(ctx, conn, p.UserID, key, op != nil)
	a.deleteAttachmentFiles(ctx, conn, p.UserID, key, true)
	tx(ctx, conn, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		notificationLock(ctx, t, p.UserID)
		checkMemberDeletion(ctx, t, p.UserID, key, op != nil)
		if settle != nil {
			settle(t)
		}
		a.deleteBotRows(ctx, t, p.UserID, key)
		if op != nil {
			op.complete(ctx, t, p.UserID)
		}
	})
}

func (a *app) memberDeleted(p actor, key string) {
	a.imManager().Wake()
	a.chatStreams.cancelBot(p.UserID, key)
	a.syncHosts(p)
}

func (a *app) remove(w http.ResponseWriter, r *http.Request, t string) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	if t == "skills" {
		a.removeSkill(w, r, key)
		return
	}
	a.requireOwner(r)
	if asyncRequested(r) {
		a.acceptDeletion(w, r, "bot", key)
		return
	}
	a.deleteMember(ctx, p, key, nil)
	w.WriteHeader(204)
}
