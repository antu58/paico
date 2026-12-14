package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

type workspaceAction struct {
	ID          string   `json:"proposal_id"`
	Action      string   `json:"action"`
	Target      string   `json:"target_id"`
	Node        string   `json:"node_id,omitempty"`
	Engine      string   `json:"engine,omitempty"`
	Summary     string   `json:"summary"`
	Fingerprint string   `json:"fingerprint"`
	Args        input    `json:"args,omitempty"`
	Affected    []string `json:"affected_members,omitempty"`
}

func (p workspaceAction) card() map[string]any {
	// The generic existing decision renderer can display this card in old
	// clients. The correlation ID is NOT an actual Worker or a task grant.
	return map[string]any{
		"kind": "worker-decision", "title": "确认工作台配置", "description": p.Summary,
		"workspace_action": map[string]any{"proposal_id": p.ID, "action": p.Action, "target_id": p.Target, "affected_members": p.Affected},
		"worker_decision": map[string]any{"worker_id": p.ID, "question_id": p.ID, "kind": "decision", "node_id": p.Node,
			"title": "确认工作台配置", "summary": p.Summary, "options": []protocol.WorkerOption{{ID: "confirm", Label: "确认", Style: "primary"}, {ID: "cancel", Label: "取消", Style: "danger"}}},
	}
}

func workspaceSessionTurn(ctx context.Context, t *sql.Tx, call callContext) {
	// Legacy stateless owner chat cannot create confirmations. For active
	// conversations, recheck the precise lease under the account lock.
	if call.Session != "" || call.Turn != "" {
		require(exists(ctx, t, `SELECT 1 FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND id=$3 AND active_turn_id=$4 AND deleting_at IS NULL`,
			call.Actor.UserID, call.Bot, call.Session, call.Turn), 403, "conversation access expired")
	}
	require(exists(ctx, t, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL", call.Actor.UserID, call.Bot), 403, "Pai access revoked")
}

func (a *app) proposeWorkspaceAction(ctx context.Context, t *sql.Tx, call callContext, p workspaceAction) map[string]any {
	require(call.workspaceMode() == "direct" && call.Session != "" && call.Turn != "", 403, "需要在主人工作台当前会话确认")
	workspaceSessionTurn(ctx, t, call)
	require(exists(ctx, t, `SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND active_turn_id=$3 AND workspace_action_state IS NULL
		AND project_relation_state IS NULL AND execution_state IS NULL AND bootstrap_state IS NULL AND group_state IS NULL AND NOT needs_you AND close_after_turn_id IS NULL`,
		call.Actor.UserID, call.Session, call.Turn), 409, "请先处理当前待确认事项")
	p.ID = id()
	card := p.card()
	a.checkQuota(ctx, t, call.Actor.UserID, int64(len(mustJSON(p))))
	changed(ctx, t, `UPDATE bot_sessions SET workspace_action_state=$3,needs_you=true,updated_at=now(),unread_count=unread_count+1,
		has_unread=true,last_message_at=now(),last_message_preview=$4 WHERE user_id=$1 AND id=$2`, call.Actor.UserID, call.Session, string(mustJSON(p)), textPreview(p.Summary, 160))
	var bound json.RawMessage
	must(t.QueryRowContext(ctx, `INSERT INTO session_messages(id,session_id,role,content,question_card) VALUES($1,$2,'assistant',$3,$4) RETURNING question_card`, id(), call.Session, p.Summary, string(mustJSON(card))).Scan(&bound))
	return map[string]any{"status": "needs_you", "proposal_id": p.ID, "question_card": bound}
}

type skillMount struct {
	ID   string `json:"id"`
	Name string `json:"name"`
}

func skillState(ctx context.Context, t *sql.Tx, user, key string) (string, string, []skillMount) {
	require(exists(ctx, t, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND NOT builtin", user, key), 404, "skill not found")
	var name string
	must(t.QueryRowContext(ctx, "SELECT name FROM skills WHERE user_id=$1 AND id=$2", user, key).Scan(&name))
	raw := many(ctx, t, `SELECT b.id,b.name FROM bot_skills bs JOIN bots b ON (b.user_id,b.id)=(bs.user_id,bs.bot_id)
		WHERE bs.user_id=$1 AND bs.skill_id=$2 AND b.deleted_at IS NULL ORDER BY b.id`, user, key)
	var mounts []skillMount
	must(json.Unmarshal(raw, &mounts))
	return name, digest(string(one(ctx, t, skillSelect+" AND s.id=$2", user, key)) + string(raw)), mounts
}
func skillEditFields(i input, create bool) {
	scheduleFields(i, "name", "description", "scope", "content")
	require(len(i) > 0, 400, "skill fields required")
	for k, v := range i {
		var value string
		require(string(v) != "null" && json.Unmarshal(v, &value) == nil, 400, "invalid skill "+k)
	}
	if _, ok := i["scope"]; ok {
		require(i.str("scope") == "bot" || i.str("scope") == "worker" || i.str("scope") == "both", 400, "invalid skill scope")
	}
	if _, ok := i["name"]; ok || create {
		require(i.str("name") != "" && len([]rune(i.str("name"))) <= 120, 400, "invalid skill name")
	}
	if _, ok := i["content"]; ok || create {
		require(i.raw("content") != "" && len(i.raw("content")) <= maxSkill && !strings.ContainsRune(i.raw("content"), 0), 400, "valid skill content required")
	}
	require(len(i.raw("description")) <= 32<<10, 400, "skill description too long")
}

func (a *app) workspaceSkillTool(ctx context.Context, call callContext, tool string, i input) (any, int) {
	p := call.Actor
	require(call.workspaceMode() != "none" && a.owner(ctx, a.db, p), 403, "owner workbench conversation required")
	switch tool {
	case "list_skill_library":
		scheduleFields(i, "query")
		return many(ctx, a.db, skillSelect+skillSearch("$2")+" ORDER BY s.name,s.id", p.UserID, i.str("query")), 200
	case "create_skill":
		skillEditFields(i, true)
		key := id()
		a.createSkill(ctx, p, key, i)
		return one(ctx, a.db, skillSelect+" AND s.id=$2", p.UserID, key), 201
	}
	key := safeID(i.str("skill_id"))
	delete(i, "skill_id")
	if tool == "mount_skill" || tool == "unmount_skill" {
		require(len(i) == 0, 400, "unexpected skill mount field")
		var result any = map[string]any{"bot_id": call.Bot, "skill_id": key, "mounted": false}
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			workspaceSessionTurn(ctx, t, call)
			require(exists(ctx, t, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND (NOT builtin OR builtin_mountable) AND deleted_at IS NULL", p.UserID, key), 404, "skill not found")
			if tool == "mount_skill" {
				exec(ctx, t, "INSERT INTO bot_skills(user_id,bot_id,skill_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", p.UserID, call.Bot, key)
				result = one(ctx, t, `SELECT $3::text AS bot_id,s.id AS skill_id,true AS mounted,s.name,s.description,v.version,v.content
				 FROM skills s JOIN skill_versions v ON (v.user_id,v.skill_id)=(s.user_id,s.id)
				 WHERE s.user_id=$1 AND s.id=$2 ORDER BY v.version DESC LIMIT 1`, p.UserID, key, call.Bot)
			} else {
				exec(ctx, t, "DELETE FROM bot_skills WHERE user_id=$1 AND bot_id=$2 AND skill_id=$3", p.UserID, call.Bot, key)
			}
		})
		return result, 200
	}
	if tool == "update_skill" {
		skillEditFields(i, false)
	} else {
		require(len(i) == 0, 400, "unexpected skill delete field")
	}
	var result any
	var retired int
	var cleanup func()
	status := 200
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		workspaceSessionTurn(ctx, t, call)
		name, fp, mounts := skillState(ctx, t, p.UserID, key)
		others := []string{}
		for _, m := range mounts {
			if m.ID != call.Bot {
				others = append(others, m.Name)
			}
		}
		if tool == "delete_skill" || len(others) > 0 {
			verb := "修改"
			if tool == "delete_skill" {
				verb = "删除"
			}
			summary := "确认" + verb + "技能「" + name + "」？"
			if len(others) > 0 {
				summary += "该技能同时挂载在 " + strings.Join(others, "、") + " 上。"
			}
			if tool == "delete_skill" {
				summary += "删除后将从所有派派移除，已开始的任务保留其版本。"
			}
			result = a.proposeWorkspaceAction(ctx, t, call, workspaceAction{Action: tool, Target: key, Summary: summary, Fingerprint: fp, Args: i, Affected: others})
			status = 202
			return
		}
		_, hasBody := i["content"]
		retired, cleanup = a.updateSkillTx(ctx, t, p, key, i, i.raw("content"), "manual", "", hasBody, false)
		result = one(ctx, t, skillSelect+" AND s.id=$2", p.UserID, key)
	})
	a.finishSkillUpdate(p.UserID, key, retired, cleanup)
	return result, status
}

func (a *app) deviceDisableTarget(ctx context.Context, t *sql.Tx, p actor, node, engine string) (key, name string, enabled bool) {
	require(validNode.MatchString(node) && !strings.HasPrefix(node, "browser-"), 400, "invalid device")
	require(exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, node, p.Subject), 404, "device not found")
	require(node != "cloud", 409, cloudAgentManaged)
	err := t.QueryRowContext(ctx, "SELECT id,name,enabled FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine=$3", p.UserID, node, engine).Scan(&key, &name, &enabled)
	require(err != sql.ErrNoRows, 404, "agent not found")
	must(err)
	require(!exists(ctx, t, "SELECT 1 FROM workers WHERE user_id=$1 AND node_id=$2 AND engine=$3 AND status IN "+collaborationActive, p.UserID, node, engine), 409, "ACTIVE_WORKERS_EXIST: 该智能体仍有任务正在执行，不能关闭")
	return
}

func (a *app) workspaceDeviceTool(ctx context.Context, call callContext, tool string, i input) (any, int) {
	p := call.Actor
	node := i.str("node_id")
	require(validNode.MatchString(node) && !strings.HasPrefix(node, "browser-"), 400, "invalid device")
	delete(i, "node_id")
	var result any
	status := 200
	a.cloudAgentTx(ctx, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		workspaceSessionTurn(ctx, t, call)
		require(exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, node, p.Subject), 404, "device not found")
		switch tool {
		case "rename_device":
			scheduleFields(i, "alias")
			require(i["alias"] != nil, 400, "alias required")
			a.updateNodeTx(ctx, t, p, node, i)
		case "set_device_defaults":
			scheduleFields(i, "default_worker_engine", "engine", "model", "thinking")
			require(i["default_worker_engine"] != nil || i["model"] != nil || i["thinking"] != nil, 400, "device preferences required")
			a.updateNodeTx(ctx, t, p, node, i)
			if i["model"] != nil || i["thinking"] != nil {
				engine := configString(i, "engine")
				if engine == "" {
					must(t.QueryRowContext(ctx, "SELECT coalesce(default_worker_engine,'') FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node).Scan(&engine))
				}
				var key, model, thinking string
				err := t.QueryRowContext(ctx, "SELECT id,model,thinking FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine=$3 AND enabled", p.UserID, node, engine).Scan(&key, &model, &thinking)
				require(err != sql.ErrNoRows, 404, "enabled agent not found")
				must(err)
				if node == "cloud" {
					require(a.cloudAgentSnapshot().enabled[engine] && exists(ctx, t, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3 AND enabled AND ready", p.UserID, node, key), 409, cloudAgentUnavailable)
				}
				a.updateNodeAgentPreferencesTx(ctx, t, p, node, key, engine, model, thinking, i)
			}
		case "disable_device_agent":
			scheduleFields(i, "engine")
			engine := configString(i, "engine")
			key, name, enabled := a.deviceDisableTarget(ctx, t, p, node, engine)
			if !enabled {
				result = map[string]any{"status": "disabled", "node_id": node, "engine": engine}
				return
			}
			var device string
			must(t.QueryRowContext(ctx, "SELECT coalesce(nullif(alias,''),name) FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node).Scan(&device))
			result = a.proposeWorkspaceAction(ctx, t, call, workspaceAction{Action: tool, Target: key, Node: node, Engine: engine, Fingerprint: key, Summary: "确认关闭设备「" + device + "」上的「" + name + "」？关闭可能影响其他派派或定时任务在该设备上使用此智能体。"})
			status = 202
			return
		}
		probe, _, _ := agentProbeFor(ctx, t, p.UserID, node, "agy")
		agents := cleanTelemetryRows(many(ctx, t, "SELECT engine,name,enabled,model,thinking FROM node_agents WHERE user_id=$1 AND node_id=$2 ORDER BY engine", p.UserID, node), func(row map[string]json.RawMessage) { normalizePreferenceRow(row, probe, "") })
		result = map[string]any{"device": one(ctx, t, "SELECT id AS node_id,name,alias,default_worker_engine FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node), "agents": agents}
	})
	return result, status
}

func sessionCanClose(ctx context.Context, t *sql.Tx, user, session, ownTurn string) bool {
	return exists(ctx, t, `SELECT 1 FROM bot_sessions s WHERE s.user_id=$1 AND s.id=$2 AND s.deleting_at IS NULL
		AND (s.active_turn_id IS NULL OR s.active_turn_id=nullif($3,''))
		AND NOT s.needs_you AND NOT skiff_session_pending(s.id)
		AND NOT EXISTS(SELECT 1 FROM items i WHERE i.user_id=$1 AND i.session_id=s.id AND i.status IN `+taskActive+`)
		AND NOT EXISTS(SELECT 1 FROM workers w WHERE w.user_id=$1 AND w.session_id=s.id AND w.status IN `+collaborationActive+`)
		AND NOT EXISTS(SELECT 1 FROM bot_collaborations c WHERE c.user_id=$1 AND (c.target_session_id=s.id OR c.origin_session_id=s.id) AND c.status IN `+collaborationActive+`)
		AND NOT EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.status='queued')
		AND NOT EXISTS(`+pendingWorkerReceipt+`)
		AND NOT EXISTS(SELECT 1 FROM bot_collaboration_turns q WHERE q.session_id=s.id AND q.turn_id IS NULL)
		AND NOT EXISTS(SELECT 1 FROM connector_inbox i WHERE i.session_id=s.id AND i.state IN ('queued','running'))`, user, session, ownTurn)
}
func closeSessionTx(ctx context.Context, t *sql.Tx, user, session string) {
	exec(ctx, t, "UPDATE bot_sessions SET closed_at=clock_timestamp(),updated_at=now() WHERE user_id=$1 AND id=$2 AND closed_at IS NULL", user, session)
	exec(ctx, t, "DELETE FROM connector_conversations WHERE user_id=$1 AND session_id=$2", user, session)
}
func (a *app) workspaceSessionTool(ctx context.Context, call callContext, tool string, i input) (any, int) {
	p := call.Actor
	session := call.Session
	if _, ok := i["session_id"]; ok {
		scheduleString(i, "session_id", &session)
		require(session != "", 400, "session_id must be explicit and non-empty")
	}
	safeID(session)
	var status string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		workspaceSessionTurn(ctx, t, call)
		require(exists(ctx, t, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND id=$3 AND deleting_at IS NULL", p.UserID, call.Bot, session), 403, "只能管理自己的会话")
		if tool == "rename_session" {
			scheduleFields(i, "session_id", "title")
			var title string
			scheduleString(i, "title", &title)
			require(title != "", 400, "title required")
			changed(ctx, t, "UPDATE bot_sessions SET title=$3,title_customized=true,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, session, sessionTitle(title))
			status = "renamed"
			return
		}
		scheduleFields(i, "session_id")
		ownTurn := ""
		if session == call.Session {
			ownTurn = call.Turn
		}
		require(sessionCanClose(ctx, t, p.UserID, session, ownTurn), 409, "会话仍有回复、在途任务或待确认事项，不能关闭")
		if ownTurn != "" {
			// Do not interrupt the reply completing this very request.
			changed(ctx, t, "UPDATE bot_sessions SET close_after_turn_id=$3 WHERE user_id=$1 AND id=$2", p.UserID, session, ownTurn)
			status = "closing_after_reply"
		} else {
			closeSessionTx(ctx, t, p.UserID, session)
			status = "closed"
		}
	})
	return map[string]any{"status": status, "session_id": session}, 200
}

func finishWorkspaceClose(ctx context.Context, t *sql.Tx, user, session, turn string, succeeded bool) {
	if !exists(ctx, t, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND close_after_turn_id=$3", user, session, turn) {
		return
	}
	exec(ctx, t, "UPDATE bot_sessions SET close_after_turn_id=NULL WHERE user_id=$1 AND id=$2", user, session)
	if !succeeded {
		return
	}
	if sessionCanClose(ctx, t, user, session, "") {
		closeSessionTx(ctx, t, user, session)
	} else {
		const notice = "会话出现新的在途任务或待处理事项，未关闭。"
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), session, notice)
		exec(ctx, t, "UPDATE bot_sessions SET last_message_at=now(),last_message_preview=$3,unread_count=unread_count+1,has_unread=true,updated_at=now() WHERE user_id=$1 AND id=$2", user, session, notice)
	}
}

func (a *app) workspaceProjectTool(ctx context.Context, call callContext, tool string, i input) (any, int) {
	p := call.Actor
	if tool == "create_project_group" {
		scheduleFields(i, "name", "description", "context_note")
		data := parseGroup(i)
		key := id()
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			workspaceSessionTurn(ctx, t, call)
			a.insertGroup(ctx, t, p, key, data)
		})
		return one(ctx, a.db, groupSelect+" AND g.id=$2", p.UserID, key), 201
	}
	code := strings.ToUpper(i.str("project_code"))
	require(strings.HasPrefix(code, "P-"), 400, "project code required")
	var result any
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		workspaceSessionTurn(ctx, t, call)
		project, _, group := resolveProjectCode(ctx, t, p.UserID, code)
		require(!group && a.projectAccess(ctx, t, p, project, call.Bot), 403, "Pai project access required")
		switch tool {
		case "move_project_to_group":
			scheduleFields(i, "project_code", "group_code")
			var target any
			var groupCode string
			scheduleString(i, "group_code", &groupCode)
			if groupCode = strings.ToUpper(groupCode); groupCode != "" {
				key, _, isGroup := resolveProjectCode(ctx, t, p.UserID, groupCode)
				require(isGroup, 400, "group code required")
				target = key
			}
			exec(ctx, t, "UPDATE projects SET group_id=$3 WHERE user_id=$1 AND id=$2", p.UserID, project, target)
			a.syncProjectMemory(ctx, t, p.UserID, "")
			result = one(ctx, t, projectSelect+" AND x.id=$2", p.UserID, project)
		case "list_project_node_relations":
			scheduleFields(i, "project_code")
			result = many(ctx, t, projectNodeRelations+" ORDER BY pn.node_id", p.UserID, project)
		case "update_project_node_relation":
			scheduleFields(i, "project_code", "node_id", "relation_description")
			node := i.str("node_id")
			a.setProjectNodeRelation(ctx, t, p, project, node, a.deviceRelationDescription(i["relation_description"]))
			result = one(ctx, t, projectNodeRelations+" AND pn.node_id=$3", p.UserID, project, node)
		}
	})
	return result, 200
}

func (a *app) workspaceConfigTool(ctx context.Context, w http.ResponseWriter, call callContext, tool string, i input) bool {
	if tool != "list_skill_library" && tool != "list_project_node_relations" && !workspaceWriteTool(tool) {
		return false
	}
	// Old handlers still serve the existing limited project/profile/schedule
	// tools. None of the new tool methods accepts another member's identity.
	switch tool {
	case "list_skill_library", "mount_skill", "unmount_skill", "create_skill", "update_skill", "delete_skill",
		"rename_device", "set_device_defaults", "disable_device_agent", "rename_session", "close_session",
		"create_project_group", "move_project_to_group", "list_project_node_relations", "update_project_node_relation":
		require(call.Project == "" && a.owner(ctx, a.db, call.Actor) && call.workspaceMode() != "none", 403, "owner workbench conversation required")
		require(i["bot_id"] == nil && i["current_bot_id"] == nil && i["member_relations"] == nil, 403, "不能修改其他派派")
	default:
		return false
	}
	switch tool {
	case "create_skill", "update_skill", "create_project_group", "move_project_to_group", "update_project_node_relation":
		defer a.quotaWriteLock(ctx, call.Actor.UserID)()
	}
	var result any
	var status int
	switch tool {
	case "list_skill_library", "mount_skill", "unmount_skill", "create_skill", "update_skill", "delete_skill":
		result, status = a.workspaceSkillTool(ctx, call, tool, i)
	case "rename_device", "set_device_defaults", "disable_device_agent":
		result, status = a.workspaceDeviceTool(ctx, call, tool, i)
	case "rename_session", "close_session":
		result, status = a.workspaceSessionTool(ctx, call, tool, i)
	default:
		result, status = a.workspaceProjectTool(ctx, call, tool, i)
	}
	jsonOut(w, status, result)
	return true
}

func (a *app) answerWorkspaceActionHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	i := readInput(w, r)
	scheduleFields(i, "proposal_id", "choice", "task_id", "activity_id")
	checkDecision(r.Context(), a.db, r.PathValue("id"), "worker-decision", i.str("proposal_id"), i)
	a.answerWorkspaceAction(w, r, who(r), safeID(r.PathValue("id")), safeID(i.str("proposal_id")), i.str("choice"))
}

func (a *app) answerWorkspaceAction(w http.ResponseWriter, r *http.Request, p actor, session, proposalID, choice string) {
	ctx := r.Context()
	require(choice == "confirm" || choice == "cancel", 400, "invalid confirmation choice")
	var actionType string
	err := a.db.QueryRowContext(ctx, "SELECT workspace_action_state->>'action' FROM bot_sessions WHERE user_id=$1 AND id=$2 AND active_turn_id IS NULL AND workspace_action_state->>'proposal_id'=$3", p.UserID, session, proposalID).Scan(&actionType)
	require(err != sql.ErrNoRows, 409, "no pending workspace action")
	must(err)
	// Human confirmation is outside the runtime lease. Serialize filesystem
	// writes, and validate the proposal again inside the same account tx.
	if choice == "confirm" && actionType == "update_skill" {
		defer a.quotaWriteLock(ctx, p.UserID)()
	}
	var retired int
	var cleanup func()
	var action workspaceAction
	var stale bool
	result := "已取消工作台配置变更。"
	cardStatus := "canceled"
	a.cloudAgentTx(ctx, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.chatSessionBot(ctx, t, p, session)
		var raw sql.NullString
		var active bool
		must(t.QueryRowContext(ctx, "SELECT workspace_action_state::text,active_turn_id IS NOT NULL FROM bot_sessions WHERE user_id=$1 AND id=$2 FOR UPDATE", p.UserID, session).Scan(&raw, &active))
		require(!active && raw.Valid, 409, "no pending workspace action")
		must(json.Unmarshal([]byte(raw.String), &action))
		require(action.ID == proposalID, 409, "workspace action changed")
		if choice == "confirm" {
			cardStatus = "confirmed"
			result = "已完成工作台配置变更。"
			switch action.Action {
			case "update_skill", "delete_skill":
				if !exists(ctx, t, "SELECT 1 FROM skills WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND NOT builtin", p.UserID, action.Target) {
					stale = true
					break
				}
				_, fp, _ := skillState(ctx, t, p.UserID, action.Target)
				if fp != action.Fingerprint {
					stale = true
					break
				}
				if action.Action == "delete_skill" {
					exec(ctx, t, "DELETE FROM bot_skills WHERE user_id=$1 AND skill_id=$2", p.UserID, action.Target)
					changed(ctx, t, "UPDATE skills SET deleted_at=now() WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL", p.UserID, action.Target)
				} else {
					_, hasBody := action.Args["content"]
					retired, cleanup = a.updateSkillTx(ctx, t, p, action.Target, action.Args, action.Args.raw("content"), "manual", "", hasBody, false)
				}
			case "disable_device_agent":
				if !exists(ctx, t, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine=$3 AND id=$4", p.UserID, action.Node, action.Engine, action.Target) {
					stale = true
					break
				}
				key, _, enabled := a.deviceDisableTarget(ctx, t, p, action.Node, action.Engine)
				if key != action.Fingerprint {
					stale = true
					break
				}
				if enabled {
					changed(ctx, t, "UPDATE node_agents SET enabled=false,ready=false,quota=NULL WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, action.Node, key)
					exec(ctx, t, "UPDATE agent_nodes SET default_worker_engine=NULL WHERE user_id=$1 AND id=$2 AND default_worker_engine=$3", p.UserID, action.Node, action.Engine)
				}
			default:
				fail(409, "unknown pending workspace action")
			}
			if stale {
				cardStatus = "expired"
				result = "配置或受影响派派已变化，原确认已失效，请重新提出。"
			}
		}
		changed(ctx, t, `UPDATE session_messages SET card_status=$3 WHERE session_id=$1 AND question_card->'workspace_action'->>'proposal_id'=$2 AND card_status IS NULL`, session, proposalID, cardStatus)
		changed(ctx, t, `UPDATE bot_sessions SET workspace_action_state=NULL,unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, p.UserID, session, result)
		refreshSessionNeedsYou(ctx, t, p.UserID, session)
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), session, result)
	})
	a.finishSkillUpdate(p.UserID, action.Target, retired, cleanup)
	if choice == "confirm" && !stale && action.Action == "delete_skill" {
		a.cleanupDeletedSkills(context.WithoutCancel(ctx), p.UserID)
	}
	a.collaborationDispatcher().signal()
	a.foregroundDispatcher().signal()
	status := 200
	if stale {
		status = 409
	}
	jsonOut(w, status, map[string]any{"session_id": session, "proposal_id": proposalID, "status": cardStatus, "text": result})
}
