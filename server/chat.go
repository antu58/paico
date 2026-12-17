package main

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

func (a *app) runtimeRequest(ctx context.Context, path string, payload any, streams ...*liveChatStream) (json.RawMessage, error) {
	if a.runtimeURL == "" {
		return nil, fmt.Errorf("runtime not configured")
	}
	if data, ok := payload.(map[string]any); ok && path != "/chat/abort" && a.db != nil {
		if user, _ := data["user_id"].(string); user != "" {
			var cancel context.CancelFunc
			ctx, cancel = context.WithCancel(ctx)
			handle := &runtimeRequestHandle{cancel}
			a.runtimeRequests.Store(handle, user)
			defer a.runtimeRequests.Delete(handle)
			defer cancel()
			// Register first so deletion either cancels us or is visible here.
			var active bool
			if err := a.db.QueryRowContext(ctx, "SELECT deleted_at IS NULL FROM users WHERE id=$1", user).Scan(&active); err != nil || !active {
				return nil, sessionUnavailable
			}
		}
	}
	b, err := json.Marshal(payload)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", strings.TrimRight(a.runtimeURL, "/")+path, bytes.NewReader(b))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
	req.Header.Set("Content-Type", "application/json")
	var stream *liveChatStream
	if len(streams) > 0 {
		stream = streams[0]
	}
	if stream != nil {
		req.Header.Set("Accept", "application/x-ndjson")
	}
	client := &http.Client{Timeout: 10 * time.Minute, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	resp, err := client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if e, ok := err.(interface{ Timeout() bool }); ok && e.Timeout() {
			return nil, modelTimeout
		}
		return nil, runtimeUnavailable
	}
	defer resp.Body.Close()
	status := resp.StatusCode
	var body []byte
	if stream != nil && status == http.StatusOK && strings.HasPrefix(resp.Header.Get("Content-Type"), "application/x-ndjson") {
		status, body, err = readRuntimeChatStream(resp.Body, stream)
	} else {
		// A runtime deployed before this feature still returns authoritative
		// JSON. No fabricated intermediate text is emitted.
		body, err = io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	}
	if err != nil {
		return nil, err
	}
	if status < 200 || status >= 300 {
		if status == http.StatusRequestEntityTooLarge {
			var detail struct {
				Code string `json:"code"`
				cloudStorage
			}
			if json.Unmarshal(body, &detail) == nil && detail.Code == quotaExceededCode {
				return nil, quotaExceeded{detail.cloudStorage}
			}
		}
		return nil, runtimeFailure(status, body)
	}
	if !json.Valid(body) {
		return nil, fmt.Errorf("invalid runtime response")
	}
	return body, nil
}

// The internal runtime may emit one NDJSON object per CLI text update.
// A final frame is mandatory; partial content must never become a persisted
// reply if the runtime connection ends unexpectedly.
func readRuntimeChatStream(r io.Reader, stream *liveChatStream) (int, []byte, error) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 16<<10), chatStreamMax+4096)
	for scanner.Scan() {
		var frame struct {
			Type   string          `json:"type"`
			Delta  string          `json:"delta"`
			Text   string          `json:"text"`
			Status int             `json:"status"`
			Body   json.RawMessage `json:"body"`
		}
		if err := json.Unmarshal(scanner.Bytes(), &frame); err != nil {
			return 0, nil, fmt.Errorf("invalid runtime stream record")
		}
		switch frame.Type {
		case "delta":
			stream.append(frame.Delta, false)
		case "snapshot":
			stream.append(frame.Text, true)
		case "result":
			if json.Valid(frame.Body) && len(frame.Body) <= chatStreamMax {
				return http.StatusOK, frame.Body, nil
			}
			return 0, nil, fmt.Errorf("invalid runtime result record")
		case "error":
			if frame.Status >= 400 && frame.Status <= 599 && json.Valid(frame.Body) {
				return frame.Status, frame.Body, nil
			}
			return 0, nil, fmt.Errorf("invalid runtime error record")
		default:
			return 0, nil, fmt.Errorf("unexpected runtime stream record")
		}
	}
	if err := scanner.Err(); err != nil {
		return 0, nil, err
	}
	return 0, nil, fmt.Errorf("runtime stream ended without a result")
}
func truncate(s string, n int) string {
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "�")
	}
	return s
}
func (a *app) chat(w http.ResponseWriter, r *http.Request) {
	p, ctx, bot := who(r), r.Context(), safeID(r.PathValue("id"))
	i := readInput(w, r)
	permission := "read_only"
	if a.owner(ctx, a.db, p) {
		permission = "full"
	}
	result, err := a.chatRun(ctx, p, bot, i.raw("message"), permission, i.str("project_id"))
	if err != nil {
		if quota, ok := err.(quotaExceeded); ok {
			quotaErrorResponse(w, quota)
			return
		}
		category := failureClass(err)
		if category.cliCode() != "" {
			jsonOut(w, http.StatusConflict, map[string]string{"code": category.cliCode(), "error": category.reason()})
			return
		}
		jsonOut(w, 503, map[string]string{"code": strings.ToUpper(string(category)), "error": category.reason()})
		return
	}
	jsonOut(w, 200, result)
}

// Snapshot discovery facts for the grant. Live resource checks still run on callbacks.
func runtimeToolHints(ctx context.Context, t querier, payload map[string]any, user, bot, session, turn string) {
	var connectors, received bool
	must(t.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM connectors WHERE user_id=$1 AND bot_id=$2 AND enabled),
		EXISTS(SELECT FROM task_cards WHERE user_id=$1 AND to_bot_id=$2 AND target_session_id=$3 AND turn_id=$4 AND kind='request' AND from_kind='pai' AND status='running')`,
		user, bot, session, turn).Scan(&connectors, &received))
	payload["has_connectors"], payload["has_received_collaborations"] = connectors, received
}

func (a *app) chatRun(ctx context.Context, p actor, bot, message, permission, project string, external ...bool) (json.RawMessage, error) {
	require(len(message) > 0 && len(message) <= 32<<10, 400, "invalid message")
	require(a.botAccess(ctx, a.db, p, bot), 403, "Pai access denied")
	a.checkQuota(ctx, a.db, p.UserID, int64(len(message)))
	if project != "" {
		safeID(project)
		require(a.projectAccess(ctx, a.db, p, project, bot), 403, "user and Pai project access required")
	}
	if permission == "read_only" {
		require(project != "", 403, "read-only chat must specify shared project")
	}
	var name, persona string
	must(a.db.QueryRowContext(ctx, "SELECT name,persona FROM bots WHERE user_id=$1 AND id=$2", p.UserID, bot).Scan(&name, &persona))
	target, err := a.accountChat(ctx, a.db, p.UserID)
	if err != nil {
		return nil, err
	}
	key := p.Subject + "|" + permission + "|" + project + "|" + target.Engine
	token := id() + id()
	expiry := time.Now().Add(10 * time.Minute)
	if p.Expires.Before(expiry) {
		expiry = p.Expires
	}
	call := callContext{Actor: p, Bot: bot, Permission: permission, Project: project, SourceMessageID: id(), Until: expiry, External: len(external) > 0 && external[0]}
	call.RootOrigin = call.origin()
	call.WorkspaceWriteMode = call.workspaceMode()

	skills := json.RawMessage("[]")
	if permission == "full" && a.owner(ctx, a.db, p) {
		skills = many(ctx, a.db, `SELECT s.name,s.id AS skill_id,v.version,v.content_hash,v.content,v.references_manifest AS references FROM skills s JOIN bot_skills bs ON (s.user_id,s.id)=(bs.user_id,bs.skill_id) JOIN LATERAL(SELECT version,content_hash,content,references_manifest FROM skill_versions WHERE user_id=s.user_id AND skill_id=s.id ORDER BY version DESC LIMIT 1)v ON true WHERE s.user_id=$1 AND bs.bot_id=$2 AND s.deleted_at IS NULL AND s.scope IN ('bot','both') AND NOT(s.builtin AND s.name IN ('project-bootstrap','device-onboarding'))`, p.UserID, bot)
	}
	payload := map[string]any{"user_id": p.UserID, "bot_id": bot, "name": name, "persona": persona, "engine": target.Engine, "model": target.Model, "thinking": target.Thinking, "message": message, "token": token, "permission": permission, "session_key": digest(key), "skills": skills}
	target.apply(payload, "")
	payload["root_origin"], payload["workspace_write_mode"] = call.origin(), call.workspaceMode()
	payload["external"], payload["project_id"] = call.External, call.Project
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.projectMemoryView(ctx, t, call, payload)
		currentName, summary, soul, _ := a.syncSoulProfile(ctx, t, p.UserID, bot, false)
		payload["name"], payload["summary"], payload["soul"] = currentName, summary, soul
		payload["profile_notes"] = profileNotes(currentName, summary, soul)
		payload["is_secretary"] = isSecretary(ctx, t, p.UserID, bot)
		runtimeToolHints(ctx, t, payload, p.UserID, bot, "", "")
	})
	call.issueTools(payload)
	a.callsMu.Lock()
	a.calls[token] = call
	a.callsMu.Unlock()
	defer func() { a.callsMu.Lock(); delete(a.calls, token); a.callsMu.Unlock() }()
	return a.runtimeRequest(ctx, "/chat", payload)
}
func (a *app) internalTool(w http.ResponseWriter, r *http.Request) {
	token, hasBearer := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	require(hasBearer && len(token) == 64, 401, "invalid callback capability")
	a.callsMu.Lock()
	call, ok := a.calls[token]
	a.callsMu.Unlock()
	require(ok && call.Until.After(time.Now()), 401, "invalid callback capability")
	p, ctx, bot := call.Actor, r.Context(), call.Bot
	require(activeUser(ctx, a.db, p.UserID) && a.botAccess(ctx, a.db, p, bot), 403, "Pai access revoked")
	if call.Permission == "plain_chat" && call.Session != "" && call.Turn != "" {
		require(exists(ctx, a.db, `SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND active_turn_id=$4 AND deleting_at IS NULL`, p.UserID, call.Session, bot, call.Turn), 403, "conversation access expired")
	}
	if call.Project != "" {
		require(a.projectAccess(ctx, a.db, p, call.Project, bot), 403, "project access revoked")
	}
	i := readInput(w, r)
	tool := r.PathValue("tool")
	var approvedDestination string
	// Privacy-only callback for saves rejected before use_action (including
	// denied native confirmations). It cannot write a credential or grant.
	if tool == "protect_secret_source" {
		require(call.secretWriteAllowed(), 403, "owner required")
		ctx = a.authorizeTool(ctx, call, "save_secret")
		var hint secretTag
		require(json.Unmarshal(i["tag"], &hint) == nil && hint.Size >= 6 && hint.Size <= 32768 && len(hint.Full) == 64 && len(hint.Prefix) == 64, 400, "invalid source marker")
		a.protectSecretSource(ctx, call, "", token, hint)
		jsonOut(w, 200, map[string]any{})
		return
	}
	modelAction := tool == "use_action"
	if call.workspaceMode() == "none" {
		if tool == "dispatch_worker" || tool == "run_on_node" || modelAction && i.raw("action") == "cards.send" {
			args := i
			if modelAction {
				args = nil
				_ = json.Unmarshal(i["input"], &args)
			}
			require(args["secret_refs"] == nil, 403, "owner approval required to use secrets")
		}
	}
	if modelAction {
		envelope := i
		action := i.raw("action")
		if action == "secrets.save" || action == "secrets.export_card" {
			defer clear(envelope["input"])
			require(call.secretWriteAllowed(), 403, "owner approval required for secrets")
			if action == "secrets.save" {
				var args struct{ Value string }
				_ = json.Unmarshal(i["input"], &args)
				a.protectSecretSource(ctx, call, args.Value, "", secretTag{})
			}
		}
		require(actionCatalog[action].Upkeep == (call.Permission == "memory_upkeep"), 403, "action unavailable")
		tool, i = actionInput(i)
		if action == "cards.send" && tool == "ask_project_task" && call.workspaceMode() == "none" {
			tool = "request_external_admission"
			i = input{"task": i["question"]}
		}
		// Authorize before any lookup, including error paths for ambiguous names.
		ctx = a.authorizeTool(ctx, call, tool)
		approvedDestination = a.consumeApproval(ctx, call, envelope, r)
		resolveActionTarget(ctx, a.db, call, i)
	}
	if call.IngressID != "" {
		switch tool {
		case "ask_project_task", "update_project_task", "dispatch_worker", "send_to_bot", "run_on_node":
			require(i["task_id"] == nil || i.str("task_id") == call.SourceTaskID, 403, "request task mismatch")
			for _, k := range []string{"task_code", "target_task_id", "target_session_id", "target_worker_id", "depends_on_id", "collaboration_id", "project_code", "project_id", "unlink_project"} {
				require(i[k] == nil, 403, "request target mismatch")
			}
			i["task_id"] = mustJSON(call.SourceTaskID)
		}
	} else if call.SourceTaskID != "" && (tool == "dispatch_worker" || tool == "send_to_bot") &&
		i["task_id"] == nil && i["task_code"] == nil && i["collaboration_id"] == nil && i["target_task_id"] == nil &&
		exists(ctx, a.db, "SELECT FROM items WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND status IN "+taskActive, p.UserID, call.SourceTaskID, bot) {
		// An internal receipt may close its source and start new work in the same turn.
		i["task_id"] = mustJSON(call.SourceTaskID)
	}
	switch tool {
	case "send_to_bot", "forward_to_session", "route_to_active_task_session", "dispatch_worker", "run_on_node", "create_project_task", "ask_project_task":
		name := tool
		if name == "route_to_active_task_session" {
			name = "forward_to_session"
		}
		if name == "run_on_node" {
			name = "dispatch_worker"
		}
		operation := r.Header.Get("X-Skiff-Tool-Operation")
		require(!modelAction || operation != "", 400, "missing tool operation ID")
		ctx = withToolIntent(ctx, call, name, operation, i)
	}
	if call.Webhook.ID != "" {
		a.checkWebhookLease(ctx, call, tool)
	}
	if !modelAction {
		ctx = a.authorizeTool(ctx, call, tool)
	}
	if call.Permission == "memory_upkeep" {
		if tool == "update_session_title" {
			a.updateUpkeepSessionTitle(ctx, call, i)
			jsonOut(w, 200, map[string]string{"status": "updated"})
			return
		}
		require(isMemoryTool(tool), 403, "后台整理仅可使用个人记忆工具")
	}

	if call.IM {
		collaborationCapability(ctx, a.db, call)
		ctx = context.WithValue(ctx, imDispatchContextKey{}, call)
	}
	if call.Collaboration || call.Scheduled || call.IngressID != "" {
		collaborationCapability(ctx, a.db, call)
		// A lost response after a mutation must never replay its business
		// action. Fence before entering a potentially side-effecting tool.
		if !readOnlyCollaborationTool(tool) {
			changed(ctx, a.db, `UPDATE task_cards SET effect_attempted=true WHERE target_session_id=$1 AND turn_id=$2 AND user_id=$3 AND status='running' AND lease_until>now()`, call.Session, call.Turn, p.UserID)
		}
	}
	if call.Webhook.ID != "" {
		ctx = context.WithValue(ctx, webhookTurnContextKey{}, call.Webhook)
		if tool == "webhook_needs_attention" {
			exec(ctx, a.db, "UPDATE bot_webhook_deliveries SET needs_attention=true WHERE id=$1 AND status='running'", call.Webhook.DeliveryID)
			w.WriteHeader(204)
			return
		}
	}
	if tool == "request_external_admission" {
		a.requestExternalAdmission(ctx, call, i)
		jsonOut(w, 202, map[string]string{"status": "pending"})
		return
	}
	if isMemoryTool(tool) {
		a.memoryTool(w, r, call, tool, token, i)
		return
	}

	if a.workspaceConfigTool(ctx, w, call, tool, i) {
		return
	}
	switch tool {
	case "create_pai":
		jsonOut(w, http.StatusCreated, a.createPaiTool(ctx, call, i))
		return
	case "search_workspace":
		jsonOut(w, 200, a.searchWorkspaceTool(ctx, call, i))
		return
	case "route_to_active_task_session", "forward_to_session":
		jsonOut(w, http.StatusAccepted, a.routeToActiveTaskSession(ctx, call, i, token))
		return
	case "list_project_tasks":
		if i["report_id"] != nil {
			jsonOut(w, 200, a.readTaskReport(ctx, call, i))
			return
		}
		jsonOut(w, 200, a.listTasksTool(ctx, call, i))
		return
	case "ask_project_task":
		scheduleFields(i, "task_id", "task_code", "question", "options", "expected_version")
		required(i.str("question"))
		i["status"] = mustJSON("needs-you")
		jsonOut(w, 200, a.updateTaskTool(ctx, call, i))
		return
	case "create_project_task", "update_project_task":
		var result json.RawMessage
		status := 200
		if tool == "create_project_task" {
			result = a.createTaskTool(ctx, call, i)
			status = 201
		} else {
			result = a.updateTaskTool(ctx, call, i)
		}
		// A successful, explicit task operation selects the context of
		// subsequent decisions on this capability, never on another turn.
		var selected struct{ ID string }
		must(json.Unmarshal(result, &selected))
		a.callsMu.Lock()
		if current, live := a.calls[token]; live {
			current.TaskID = selected.ID
			a.calls[token] = current
		}
		a.callsMu.Unlock()
		jsonOut(w, status, result)
		return
	case "list_project_active_tasks":
		jsonOut(w, 200, a.listProjectActiveTasksTool(ctx, call, i))
		return
	case "list_connectors", "send_connector_message":
		a.connectorTool(ctx, w, tool, call, i, token, approvedDestination)
		return
	case "cancel_worker":
		key := safeID(i.str("worker_id"))
		jsonOut(w, 200, a.cancelMemberWorker(ctx, call.Actor, key, &call))
		return
	case "collaboration_turn_valid":
		require(call.Collaboration, 403, "collaboration turn required")
		collaborationCapability(ctx, a.db, call)
		w.WriteHeader(http.StatusNoContent)
		return
	case "send_to_bot", "list_collaborations", "cancel_collaboration", "reply_collaboration", "update_collaboration_progress", "list_workers", "inspect_worker_progress":
		a.collaborationTool(w, ctx, tool, call, i)
		return
	}
	if tool == "read_skill" {
		jsonOut(w, 200, one(ctx, a.db, `SELECT s.id AS skill_id,s.name,v.content,v.version FROM skills s JOIN skill_versions v ON (v.user_id,v.skill_id)=(s.user_id,s.id)
   WHERE s.user_id=$1 AND s.id=$2 AND s.deleted_at IS NULL AND (NOT s.builtin OR s.builtin_mountable) ORDER BY v.version DESC LIMIT 1`, p.UserID, safeID(i.str("skill_id"))))
		return
	}
	if tool == "list_recommended_skills" {
		jsonOut(w, 200, a.recommendedToolList(ctx, p.UserID, i.str("query"), call.Permission == "read_only" || externalTaskOrigin(call)))
		return
	}
	if tool == "install_recommended_skill" {
		require(!call.External && (call.Permission == "plain_chat" || call.Permission == "full") && call.Project == "" && a.owner(ctx, a.db, p), 403, "owner workbench conversation required")
		key, slug := i.str("recommended_skill_id"), i.str("slug")
		require((key != "") != (slug != ""), 400, "provide recommended_skill_id or slug")
		if key != "" {
			safeID(key)
		}
		defer a.quotaWriteLock(ctx, p.UserID)()
		var mount string // Legacy clients may still send their own ID.
		scheduleString(i, "bot_id", &mount)
		require(mount == "" || mount == bot, 403, "只能给自己挂载技能")
		if scheduleBool(i, "mount_self", false) {
			mount = bot
		}
		result, status := a.copyRecommended(ctx, p, key, slug, i, mount)
		jsonOut(w, status, result)
		return
	}
	if tool == "run_on_node" {
		tool = "dispatch_worker"
	}
	if tool == "schedule_turn_valid" {
		if call.workspaceMode() == "continuation" {
			require(liveContinuation(ctx, a.db, call), 409, "scheduled turn ended")
		}
		require(call.Scheduled && a.owner(ctx, a.db, p) && exists(ctx, a.db, `SELECT 1 FROM bot_sessions s JOIN bots b ON (s.user_id,s.bot_id)=(b.user_id,b.id) WHERE s.user_id=$1 AND s.id=$2 AND s.bot_id=$3 AND s.active_turn_id=$4 AND s.status='running' AND s.deleting_at IS NULL AND b.deleting_at IS NULL AND b.deleted_at IS NULL`, p.UserID, call.Session, bot, call.Turn), 409, "scheduled turn ended")
		w.WriteHeader(204)
		return
	}
	if call.Permission == "read_only" {
		require(call.Project != "", 403, "read-only chat must specify shared project")
		switch tool {
		case "lookup_bots":
			jsonOut(w, 200, a.lookupBoundProjectBots(ctx, a.db, p, bot, call.Project, i.str("query"), i.str("role")))
		case "lookup_projects", "list_projects":
			jsonOut(w, 200, a.lookupBoundProject(ctx, a.db, p, call.Project, i.str("query"), i.str("code")))
		case "lookup_nodes", "list_agents":
			fail(403, "read-only context cannot query execution nodes")
		case "list_schedules":
			// Project-scoped external conversations cannot read personal task
			// instructions: schedules have no shared project scope.
			jsonOut(w, 200, map[string]any{"schedules": []any{}, "limits": a.scheduler().config.scheduleLimits})
		case "list_skills":
			jsonOut(w, 200, []any{})
		default:
			fail(403, "只读项目会话不能修改项目、派派或派发任务，请前往个人工作台操作")
		}
		return
	}

	switch tool {
	case "list_schedules", "create_schedule", "update_schedule", "delete_schedule":
		require(call.Permission == "plain_chat" && call.Project == "" && a.owner(ctx, a.db, p), 403, "owner workbench conversation required")
		switch tool {
		case "list_schedules":
			scheduleFields(i, "executor_bot_id", "include_completed")
			var executor string
			scheduleString(i, "executor_bot_id", &executor)
			if executor != "" {
				safeID(executor)
			}
			jsonOut(w, 200, map[string]any{"schedules": schedulesFor(ctx, a.db, p.UserID, executor, scheduleBool(i, "include_completed", false)), "limits": a.scheduler().config.scheduleLimits})
		case "create_schedule":
			jsonOut(w, 201, a.createSchedule(ctx, p, bot, i))
		case "update_schedule":
			key := safeID(i.str("schedule_id"))
			delete(i, "schedule_id")
			jsonOut(w, 200, a.updateSchedule(ctx, p, key, i))
		case "delete_schedule":
			scheduleFields(i, "schedule_id")
			a.deleteSchedule(ctx, p, safeID(i.str("schedule_id")))
			jsonOut(w, 200, map[string]string{"status": "deleted"})
		}
	case "propose_project_relation":
		jsonOut(w, 200, a.proposeProjectRelation(ctx, call, i))
	case "lookup_projects", "create_project", "update_project", "update_self_profile":
		require((call.Permission == "full" || call.Permission == "plain_chat") && call.Project == "" && a.owner(ctx, a.db, p), 403, "owner conversation required")
		// Inference never owns the account writer. Acquire it only for
		// the tool's filesystem transaction, never for read-only inspection.
		if tool == "update_self_profile" {
			defer a.quotaWriteLock(ctx, p.UserID)()
		}
		switch tool {
		case "lookup_projects":
			require(!externalTaskOrigin(call), 403, "private project access denied")
			jsonOut(w, 200, a.lookupProjects(ctx, a.db, p, i.str("query"), i.str("code"), ""))
		case "create_project":
			jsonOut(w, 201, a.createProjectTool(ctx, p, bot, i))
		case "update_project":
			if call.workspaceMode() == "continuation" {
				scheduleFields(i, "code", "project_id", "context_note", "append_context_note", "relation_description")
			}
			jsonOut(w, 200, a.updateProjectTool(ctx, p, bot, i))
		case "update_self_profile":
			jsonOut(w, 200, a.updateSelfProfile(ctx, p, bot, i))
		}
	case "lookup_bots":
		jsonOut(w, 200, a.lookupBots(ctx, a.db, p, bot, i.str("query"), i.str("role"), i.str("scope")))
	case "save_secret", "export_secret_card":
		require(modelAction, 403, "use_action required")
		a.secretAction(ctx, w, call, tool, i)
	case "list_secrets":
		require(a.owner(ctx, a.db, p), 403, "owner required")
		jsonOut(w, 200, many(ctx, a.db, "SELECT s.handle,s.kind,s.description"+grantedSecrets+" ORDER BY s.handle", p.UserID, bot))
	case "lookup_nodes":
		project := i.str("project_id")
		if project == "" {
			project = call.Project
		}
		if project != "" {
			require(a.projectAccess(ctx, a.db, p, safeID(project), "") && (call.Project == "" || call.Project == project), 403, "project access denied")
		}
		jsonOut(w, 200, a.lookupNodes(ctx, a.db, p, project, i.yes("online_only")))
	case "list_projects":
		jsonOut(w, 200, many(ctx, a.db, projectSelect+` AND ($2='' OR x.id=$2) AND EXISTS(SELECT 1 FROM bots b WHERE b.user_id=x.user_id AND b.id=$3 AND (b.kind='secretary' OR EXISTS(SELECT 1 FROM project_bots pb WHERE (pb.user_id,pb.project_id,pb.bot_id)=(x.user_id,x.id,b.id)) OR EXISTS(SELECT 1 FROM project_group_bots gb WHERE (gb.user_id,gb.group_id,gb.bot_id)=(x.user_id,x.group_id,b.id))))`, p.UserID, call.Project, bot))
	case "list_skills":
		if call.Permission == "read_only" {
			jsonOut(w, 200, []any{})
			return
		}
		require(a.owner(ctx, a.db, p), 403, "skill access denied")
		jsonOut(w, 200, many(ctx, a.db, skillSelect+" AND EXISTS(SELECT 1 FROM bot_skills bs WHERE bs.user_id=s.user_id AND bs.skill_id=s.id AND bs.bot_id=$2)"+skillSearch("$3"), p.UserID, bot, i.str("query")))
	case "list_agents":
		jsonOut(w, 200, a.agentList(ctx, p, bot))
	case "dispatch_worker":
		if call.Permission == "plain_chat" {
			require(call.Session != "" && call.Turn != "", 403, "active owner conversation required")
			ctx = context.WithValue(ctx, workspaceOriginContextKey{}, call.downstreamOrigin())
			var replayed bool
			job := a.dispatch(ctx, p, bot, i, call.Permission, call.Project, dispatchOrigin{Session: call.Session, Turn: call.Turn, historyAudience: call.historyAudience, handoff: call.handoff, replayed: &replayed})
			if modelAction {
				var state string
				var wake bool
				must(a.db.QueryRowContext(ctx, `SELECT w.status,c.need_callback AND c.status<>'canceled' FROM workers w JOIN task_cards c USING(user_id,id) WHERE w.user_id=$1 AND w.id=$2`, p.UserID, job.ID).Scan(&state, &wake))
				message := "Async dispatch. No waiting or polling."
				if wake {
					message += " Completion starts a new turn automatically."
				}
				jsonOut(w, 202, map[string]any{"accepted": true, "replayed": replayed, "activity": job.ID, "device": job.NodeID, "task_id": job.TaskID, "status": state, "automatic_receipt": wake, "handoff": message})
			} else {
				jsonOut(w, 202, job)
			}
		} else {
			jsonOut(w, 202, a.dispatch(ctx, p, bot, i, call.Permission, call.Project))
		}
	case "update_item":
		require(call.Permission == "full", 403, "read-only context cannot update item")
		key := safeID(i.str("item_id"))
		status := i.str("status")
		require(status != "", 400, "status required")
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			var project sql.NullString
			// An owner-created plan also has no Pai. Only legacy decision
			// cards may use this path to mutate a project item.
			var decision bool
			must(t.QueryRowContext(ctx, `SELECT project_id,question_card IS NOT NULL OR EXISTS (
				SELECT 1 FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
				WHERE m.item_id=items.id AND s.user_id=items.user_id)
				FROM items WHERE user_id=$1 AND id=$2 AND bot_id=''`, p.UserID, key).Scan(&project, &decision))
			if project.Valid {
				require(decision, 403, "project task update denied")
				require(a.projectAccess(ctx, t, p, project.String, bot) && (call.Project == "" || call.Project == project.String), 403, "project access denied")
			} else {
				require(call.Project == "" && a.owner(ctx, t, p), 403, "item access denied")
			}
			a.changeTask(ctx, t, p, key, "", status, input{"decision": i["decision"], "status": i["status"]})
		})
		jsonOut(w, 200, one(ctx, a.db, "SELECT * FROM items WHERE user_id=$1 AND id=$2", p.UserID, key))
	default:
		fail(404, "unknown tool")
	}
}
