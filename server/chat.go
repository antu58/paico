package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

// Snapshot discovery facts for the grant. Live resource checks still run on callbacks.
func runtimeToolHints(ctx context.Context, t querier, payload map[string]any, user, bot, session, turn string) {
	var connectors, received bool
	var main sql.NullBool
	must(t.QueryRowContext(ctx, `SELECT EXISTS(SELECT FROM connectors WHERE user_id=$1 AND bot_id=$2 AND enabled),
		EXISTS(SELECT FROM task_cards WHERE user_id=$1 AND to_bot_id=$2 AND target_session_id=$3 AND turn_id=$4 AND kind='request' AND from_kind='pai' AND status='running'),
		(SELECT s.is_main FROM bot_sessions s WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND `+internalTopic+`)`,
		user, bot, session, turn).Scan(&connectors, &received, &main))
	payload["internal_chat"], payload["is_main"] = main.Valid, main.Bool
	payload["has_connectors"], payload["has_received_collaborations"] = connectors, received
}

func (a *app) handleTool(w http.ResponseWriter, r *http.Request, call callContext, token string, i input, tool string) {
	require(call.RootOrigin != originWebhook || call.IngressID != "", 403, "webhook admission required")
	p, ctx, bot := call.Actor, r.Context(), call.Bot
	taskResult := func(status int, v any) {
		if action := hostActions[tool]; action != "" {
			log.Printf("event=workspace_tool turn_id=%s action=%s status=%d", call.Turn, action, status)
		}
		if mask := a.sourceMask(ctx, a.db, p.UserID); mask != nil {
			v = mask.json(mustJSON(v))
		}
		jsonOut(w, status, v)
	}
	pass := call.pass()
	const taskLinkHint = "引用任务：[任务标题](task:T-xxx)，用实际编号。"

	if tool == "schedule_turn_valid" || tool == "collaboration_turn_valid" {
		require(call.Scheduled && call.Collaboration == (tool == "collaboration_turn_valid"), 403, "invalid background turn")
		commit := pass.internal && call.RootOrigin == originSchedule && i.yes("commit")
		require(exists(ctx, a.db, "SELECT"+cardBinding+`
            AND (`+openCard+` OR $8 AND `+scheduleConclusion+`)
            AND j.id=$6 AND (`+runningCard+` OR j.status='done' AND j.kind='request' AND j.from_kind='pai' AND $7)
            AND (j.grant_ref IS NULL OR EXISTS(SELECT FROM `+executableIngress+` g WHERE (g.user_id,g.grant_id)=(j.user_id,j.grant_ref)))`,
			append(call.liveArgs(), call.SourceMessageID, pass.internal, commit)...), 403, "background turn expired")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	var approvedDestination string
	var remoteVersion int64
	// Privacy-only callback for saves rejected before use_action (including
	// denied native confirmations). It cannot write a credential or grant.
	if tool == "protect_secret_source" {
		require(pass.direct, 403, "owner required")
		ctx = a.authorizeTool(ctx, call, "save_secret")
		var hint secretTag
		require(json.Unmarshal(i["tag"], &hint) == nil && hint.Size >= 6 && hint.Size <= 32768 && len(hint.Full) == 64 && len(hint.Prefix) == 64, 400, "invalid source marker")
		a.protectSecretSource(ctx, call, "", token, hint)
		jsonOut(w, 200, map[string]any{})
		return
	}
	if action := hostActions[tool]; action != "" {
		i, tool = input{"action": jsonString(action), "input": mustJSON(i)}, "use_action"
	}
	modelAction := tool == "use_action"
	envelope := i
	if modelAction {
		action := i.raw("action")
		if call.host != nil && strings.HasPrefix(action, "mcp.") {
			require(json.Unmarshal(i["version"], &remoteVersion) == nil && remoteVersion > 0, 400, "MCP version required")
			delete(i, "version")
		}
		if action == "secrets.save" {
			defer clear(envelope["input"])
			require(pass.direct, 403, "direct owner request required")
			var args struct{ Value string }
			_ = json.Unmarshal(i["input"], &args)
			a.protectSecretSource(ctx, call, args.Value, "", secretTag{})
		}
		ctx, tool, i = a.authorizeAction(ctx, call, i)
		require(tool != "create_pai" && tool != "delete_pai", 403, "host proposal required")
		if tool != "manage_topics" {
			approvedDestination = consumeApproval(ctx, a.db, call, envelope, r)
			if tool != "trigger_update" && tool != "save_secret" && tool != "list_secrets" { // Require the exact device ID, never a matching alias.
				resolveActionTarget(ctx, a.db, call, i)
			}
		}
	}
	if pass.mode == "wait_once" {
		require((i["task_id"] == nil || i.str("task_id") == call.SourceTaskID) && i["task_code"] == nil && i["secret_refs"] == nil, 403, "wait scope")
		i["task_id"] = jsonString(call.SourceTaskID)
	} else if call.IngressID != "" {
		switch tool {
		case "ask_task", "update_task", "dispatch_worker", "send_to_bot", "run_on_node":
			require(i["task_id"] == nil || i.str("task_id") == call.SourceTaskID, 403, "request task mismatch")
			for _, k := range []string{"task_code", "target_task_id", "target_session_id", "target_worker_id", "depends_on_id", "collaboration_id"} {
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
	case "wait_once", "manage_topics", "send_topic", "steer_worker", "send_to_bot", "dispatch_worker", "run_on_node", "create_task", "ask_task", "create_skill", "create_mcp_server", "reference_files", "publish_artifact", "propose_transfer", "trigger_update":
		name := tool
		if name == "run_on_node" {
			name = "dispatch_worker"
		}
		operation := r.Header.Get("X-Skiff-Tool-Operation")
		require(!modelAction || operation != "", 400, "missing tool operation ID")
		ctx = withToolIntent(ctx, call, name, operation, i)
	}
	if !modelAction {
		ctx = a.authorizeTool(ctx, call, tool)
	}
	require(!protocol.IsMemoryTool(tool) && tool != "create_pai" && tool != "delete_pai", 403, "host tool required")

	// A lost response must not replay an attempted side effect.
	if pass.mode != "wait_once" && (call.Collaboration || call.Scheduled || call.IngressID != "") && !readOnlyCollaborationTool(tool) {
		changed(ctx, a.db, `UPDATE task_cards SET effect_attempted=true WHERE id IN (SELECT id FROM `+deliveryCards+` c WHERE user_id=$3 AND delivery_session_id=$1 AND turn_id=$2) AND turn_id=$2 AND user_id=$3 AND status='running' AND lease_until>clock_timestamp()`, call.Session, call.Turn, p.UserID)
	}

	switch tool {
	case "relink_resource":
		require(modelAction, 403, "use_action required")
		jsonOut(w, 200, a.relinkResource(ctx, call, i))
		return
	case "reference_files", "publish_artifact", "propose_transfer":
		require(modelAction, 403, "use_action required")
		jsonOut(w, 200, a.createResource(ctx, call, tool, i))
		return
	case "update_self_profile":
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			recheckWorkspaceTurn(ctx, t)
			a.updateBotProfileTx(ctx, t, p, bot, i, token)
		})
		// Sync before replying; invalidating a live Pi process would abort this turn.
		a.syncHosts(p)
		taskResult(200, map[string]string{"id": bot})
		return
	case "list_skills", "list_recommended_skills", "install_recommended_skill", "create_skill", "update_skill", "mount_skill", "unmount_skill":
		status, result := a.skillAction(ctx, call, tool, i)
		taskResult(status, result)
		return
	case "list_mcp_servers", "create_mcp_server", "update_mcp_server", "delete_mcp_server":
		status, result := a.mcpServerAction(ctx, call, tool, i)
		taskResult(status, result)
		return
	case "list_mcp_actions":
		jsonOut(w, 200, a.findMCPActions(ctx, p.UserID, i))
		return
	case "call_mcp_tool":
		require(modelAction, 403, "use_action required")
		jsonOut(w, 200, a.useMCPAction(ctx, call, token, i, approvedDestination, remoteVersion))
		return
	case "read_mcp_result":
		require(modelAction, 403, "use_action required")
		jsonOut(w, 200, a.readMCPResult(ctx, call, i))
		return
	case "read_skill":
		require(modelAction, 403, "use_action required")
		taskResult(200, a.readChatSkill(ctx, call, i))
		return
	case "read_context":
		require(modelAction, 403, "use_action required")
		jsonOut(w, 200, a.readContext(ctx, call, i))
		return
	case "manage_topics":
		require(modelAction, 403, topicDenied)
		taskResult(200, a.manageTopics(ctx, call, r, envelope, i))
		return
	case "suggest_topic_split", "list_topics", "read_topic", "send_topic":
		require(modelAction, 403, topicDenied)
		taskResult(200, a.topicTool(ctx, call, tool, i))
		return
	case "search_workspace":
		jsonOut(w, 200, a.searchWorkspaceTool(ctx, call, i))
		return
	case "list_tasks":
		if i["report_id"] != nil {
			jsonOut(w, 200, a.readTaskReport(ctx, call, i))
			return
		}
		result := a.listTasksTool(ctx, call, i)
		if pass.internal {
			result["link_hint"] = taskLinkHint
		}
		taskResult(200, result)
		return
	case "wait_once":
		require(modelAction, 403, "use_action required")
		taskResult(200, a.waitOnce(ctx, call, i))
		return
	case "ask_task":
		scheduleFields(i, "task_id", "task_code", "question", "options", "recommended", "expected_version")
		argument(i.str("question") != "", 400, argInvalidField, "description: expected a question")
		i["status"] = mustJSON("needs-you")
		taskResult(200, a.updateTaskTool(ctx, call, i))
		return
	case "create_task", "update_task":
		var result json.RawMessage
		status := 200
		if tool == "create_task" {
			result = a.createTaskTool(ctx, call, i)
			status = 201
		} else {
			result = a.updateTaskTool(ctx, call, i)
		}
		// A successful, explicit task operation selects the context of
		// subsequent decisions on this capability, never on another turn.
		var selected input
		must(json.Unmarshal(result, &selected))
		selected["task_code"] = selected["code"]
		if pass.internal {
			selected["link_hint"] = jsonString(taskLinkHint)
		}
		a.callsMu.Lock()
		if current, live := a.calls[token]; live {
			current.TaskID = selected.str("id")
			a.calls[token] = current
		}
		a.callsMu.Unlock()
		taskResult(status, selected)
		return
	case "list_connectors", "send_connector_message":
		a.connectorTool(ctx, w, tool, call, i, token, approvedDestination)
		return
	case "cancel_worker", "steer_worker":
		if tool == "cancel_worker" && i["activities"] != nil {
			jsonOut(w, 200, a.stopSelectedWorkers(ctx, p, call.Session, i["activities"], &call))
			return
		}
		var guidance string
		if tool == "steer_worker" {
			guidance = required(i.str("guidance"))
		}
		jsonOut(w, 200, a.controlMemberWorker(ctx, p, safeID(i.str("worker_id")), &call, guidance))
		return
	case "list_workers":
		i["session_id"], i["active_only"] = jsonString(call.Session), mustJSON(true)
		a.collaborationTool(w, ctx, tool, call, i)
		return
	case "inspect_worker_progress":
		worker := safeID(i.str("worker_id"))
		require(exists(ctx, a.db, "SELECT FROM workers WHERE user_id=$1 AND bot_id=$2 AND session_id=$3 AND id=$4", p.UserID, bot, call.Session, worker), 403, "task access denied")
		a.inspectWorkerProgress(w, ctx, call, worker)
		return
	case "send_to_bot", "list_collaborations", "reply_collaboration":
		if tool == "send_to_bot" && i["attachments"] != nil {
			if question := a.prepareAttachments(ctx, &call, i, false); question != "" {
				jsonOut(w, 202, map[string]any{"status": "image_approval_required", "question_id": question})
				return
			}
		}
		a.collaborationTool(w, ctx, tool, call, i)
		return
	}
	if tool == "run_on_node" {
		tool = "dispatch_worker"
	}
	switch tool {
	case "list_schedules", "create_schedule", "update_schedule", "delete_schedule":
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
	case "lookup_bots":
		if call.IngressID != "" {
			jsonOut(w, 200, collaboratorResult{"global", many(ctx, a.db, `SELECT id AS bot_id,name,summary,kind FROM bots WHERE user_id=$1 AND id<>$2 AND deleted_at IS NULL
    AND strpos(lower(name),lower($3))>0 AND strpos(lower(summary),lower($4))>0 ORDER BY name,id`, p.UserID, bot, i.str("query"), i.str("role"))})
			return
		}
		jsonOut(w, 200, a.lookupBots(ctx, a.db, p, bot, i.str("query"), i.str("role")))
	case "save_secret", "list_secrets":
		require(modelAction, 403, "use_action required")
		a.secretAction(ctx, w, call, tool, i)
	case "trigger_update":
		require(modelAction && pass.direct, 403, "direct owner request required")
		jsonOut(w, 202, a.triggerUpdate(ctx, call, i.str("node_id")))
	case "lookup_nodes":
		scheduleFields(i, "online_only")
		jsonOut(w, 200, a.lookupNodes(ctx, a.db, p, i.yes("online_only"), pass.direct))
	case "dispatch_worker":
		argument(!overlong(i.raw("goal")), 400, argInvalidLength, protocol.ChatTextCorrection)
		if modelAction || call.host != nil {
			defer modelDispatchError(w)
		}
		if i["attachments"] != nil {
			if question := a.prepareAttachments(ctx, &call, i, true); question != "" {
				jsonOut(w, 202, map[string]any{"status": "image_approval_required", "question_id": question})
				return
			}
		}
		if call.images != nil {
			ctx = context.WithValue(ctx, workspaceCallContextKey{}, call)
		}
		var replayed bool
		job := a.dispatch(ctx, p, bot, i, call.Permission, dispatchOrigin{Session: call.Session, Turn: call.Turn, historyAudience: call.historyAudience, replayed: &replayed})
		if modelAction || call.host != nil || call.IngressID != "" {
			var state, summary, taskCode string
			var failure []byte
			var wake bool
			err := a.db.QueryRowContext(ctx, `SELECT w.status,i.code,
                CASE WHEN w.failure IS NULL AND w.status IN ('failed','canceled') THEN w.log_summary ELSE '' END,
                w.failure,c.need_callback AND c.status<>'canceled'
                FROM workers w JOIN task_cards c USING(user_id,id) JOIN items i ON (i.user_id,i.id)=(w.user_id,w.task_id)
                WHERE w.user_id=$1 AND w.id=$2`, p.UserID, job.ID).Scan(&state, &taskCode, &summary, &failure, &wake)
			if err != nil {
				// Dispatch has committed. Do not make a failed status read an invitation to resubmit.
				log.Printf("worker status unavailable after dispatch: %T", err)
				state, wake, failure = "", false, nil
			}
			message := "Submitted to device. Execution may pause for owner confirmation or permission."
			if err != nil {
				message += " Current device status unavailable."
			}
			if wake {
				message += " Completion starts a new turn automatically."
			}
			receipt := map[string]any{"accepted": true, "replayed": replayed, "activity": job.ID, "device": job.NodeID, "task_id": job.TaskID, "engine": job.Engine, "provider": job.Provider, "model": job.Model, "thinking": job.Thinking, "handoff": message}
			if err == nil {
				receipt["task_code"], receipt["automatic_receipt"] = taskCode, wake
			}
			dispatchProgress(receipt, state, summary, failure)
			jsonOut(w, 202, receipt)
		} else {
			jsonOut(w, 202, job)
		}
	default:
		fail(404, "unknown tool")
	}
}

// A replay reads the current device state, even when the task is still queued.
func dispatchProgress(receipt map[string]any, state, summary string, failure []byte) {
	switch state {
	case "queued", "running", "waiting_user", "succeeded", "failed", "canceled":
		receipt["status"] = state
		if f := readWorkerFailure(failure, state, summary); f != nil {
			receipt["failure"] = f
		}
	}
}
