package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

type executionNode struct {
	UpdateRequired      bool     `json:"update_required,omitempty"`
	Draining            bool     `json:"draining,omitempty"`
	ID                  string   `json:"id"`
	Name                string   `json:"name"`
	Online              bool     `json:"online"`
	Engines             []string `json:"engines"`
	DeviceType          string   `json:"device_type,omitempty"`
	DefaultWorkerEngine *string  `json:"default_worker_engine,omitempty"`
	Recommended         bool     `json:"recommended,omitempty"`
}
type executionCandidate struct {
	Engine string `json:"engine"`
	Name   string `json:"name"`
}
type executionRoute struct {
	piAccount    *accountRecord
	Status       string               `json:"status"`
	NodeID       string               `json:"node_id,omitempty"`
	NodeName     string               `json:"node_name,omitempty"`
	Engine       string               `json:"engine,omitempty"`
	Model        string               `json:"model,omitempty"`
	Thinking     string               `json:"thinking,omitempty"`
	Message      string               `json:"message"`
	Options      []executionNode      `json:"options"`
	Candidates   []executionCandidate `json:"candidates,omitempty"`
	CanAssociate bool                 `json:"can_associate,omitempty"`
}

type executionRouteError struct {
	route   executionRoute
	failure *protocol.WorkerFailure
}

// Prefer the node's own default. A single ready engine is unambiguous.
func readyExecutionEngine(node executionNode) string {
	var preferred string
	if node.DefaultWorkerEngine != nil {
		preferred = *node.DefaultWorkerEngine
	}
	if slices.Contains(node.Engines, preferred) {
		return preferred
	}
	if len(node.Engines) == 1 {
		return node.Engines[0]
	}
	return preferred
}

func firstConfigured(values ...string) string {
	for _, value := range values {
		if value != "" {
			return value
		}
	}
	return ""
}

func selectExecutionNode(nodes []executionNode, explicit, remembered string) (executionNode, string) {
	if explicit != "" {
		var matches []executionNode
		for _, n := range nodes {
			if n.ID == explicit {
				return n, "ready"
			}
		}
		for _, n := range nodes {
			if strings.EqualFold(n.Name, explicit) {
				matches = append(matches, n)
			}
		}
		if len(matches) == 1 {
			return matches[0], "ready"
		}
		if len(matches) > 1 {
			return executionNode{}, "select_node"
		}
		for _, n := range nodes {
			if strings.Contains(strings.ToLower(n.Name), strings.ToLower(explicit)) {
				matches = append(matches, n)
			}
		}
		if len(matches) == 1 {
			return matches[0], "ready"
		}
		return executionNode{}, "select_node"
	}
	if len(nodes) == 1 {
		return nodes[0], "ready"
	}
	for _, n := range nodes {
		if n.ID == remembered {
			return n, "ready"
		}
	}
	return executionNode{}, "select_node"
}
func (a *app) resolveExecution(ctx context.Context, q querier, p actor, bot, project, explicit string) executionRoute {
	return a.routeExecution(ctx, q, p, bot, project, explicit, a.prepareExecution(ctx, p.UserID, explicit, ""))
}

func (a *app) routeExecution(ctx context.Context, q querier, p actor, bot, project, explicit string, plan *executionPlan) executionRoute {
	lang := userLanguage(ctx, q, p.UserID)
	var last sql.NullString
	must(q.QueryRowContext(ctx, "SELECT last_node_id FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL", p.UserID, bot).Scan(&last))
	if project != "" {
		require(a.projectAccess(ctx, q, p, project), 403, "project access denied")
	}
	var nodes []executionNode
	must(json.Unmarshal(many(ctx, q, `SELECT n.id,COALESCE(NULLIF(n.alias, ''), n.name) AS name,n.device_type,n.default_worker_engine,n.online,n.metrics#>>'{node_update,compatibility}'='update_required' AS update_required,n.metrics->>'update_status' IN ('draining','installing') AS draining,(n.id='cloud') AS recommended,COALESCE((SELECT json_agg(a.engine ORDER BY a.engine) FROM node_agents a WHERE a.user_id=n.user_id AND a.node_id=n.id AND a.enabled AND a.ready AND n.supports_agents),'[]') AS engines FROM agent_nodes n WHERE n.user_id=$1 AND n.supports_agents AND n.device_type IN ('cloud','desktop','server') ORDER BY (n.id='cloud') DESC,n.name,n.id`, p.UserID), &nodes))
	// The live connection is authoritative; an enabled registration alone
	// cannot make an external engine runnable.
	var cloud *platformChatDefaults
	var piAccount *accountRecord
	for idx := range nodes {
		if nodes[idx].ID == "cloud" {
			nodes[idx].Engines = []string{}
			nodes[idx].DefaultWorkerEngine = nil
			if pref, ok := a.plannedExecution(ctx, q, p.UserID, plan); ok {
				cloud, piAccount = pref.Exec, pref.piAccount
				nodes[idx].DefaultWorkerEngine = &cloud.Engine
				ready := a.personalWorkerReady(ctx, q, p.UserID, cloud.Engine)
				if ready && nodes[idx].Online {
					nodes[idx].Engines = []string{cloud.Engine}
				}
			}
			continue
		}
		if nodes[idx].UpdateRequired || nodes[idx].Draining {
			nodes[idx].Engines = nil
			continue
		}
		available := []string{}
		for _, kind := range nodes[idx].Engines {
			if allowedEngine[kind] && nodes[idx].Online && a.agentReady(ctx, q, p.UserID, nodes[idx].ID, kind, true) {
				available = append(available, kind)
			}
		}
		nodes[idx].Engines = available
	}
	// Offer only online nodes with a ready engine.
	options := make([]executionNode, 0, len(nodes))
	for _, n := range nodes {
		for _, engine := range n.Engines {
			if engine == readyExecutionEngine(n) {
				options = append(options, n)
				break
			}
		}
	}
	candidates := nodes
	if explicit == "" {
		candidates = options
		if len(options) == 0 {
			if len(nodes) == 1 {
				candidates = nodes
			} else {
				return executionRoute{Status: "agent_unavailable", Message: localized(lang, "当前没有在线且执行引擎就绪的设备。", "No device is online with a ready execution engine."), Options: options}
			}
		}
	}
	selected, status := selectExecutionNode(candidates, explicit, last.String)
	if explicit == "cloud" && selected.ID != "cloud" {
		return executionRoute{NodeID: "cloud", Status: "cloud_agent_setup_required", Message: setupRequired, Options: options}
	}
	if status != "ready" {
		return executionRoute{Status: status, Message: localized(lang, "请选择本次设备；成功执行后将记住该选择。", "Select a device. Your choice will be saved after a successful run."), Options: options}
	}
	if selected.Online && selected.UpdateRequired {
		return executionRoute{Status: "update_required", NodeID: selected.ID, Message: localized(lang, "设备版本过低，请先更新。", "Update this device before starting new work."), Options: options}
	}
	if selected.Online && selected.Draining {
		return executionRoute{Status: "updating", NodeID: selected.ID, Message: localized(lang, "设备正在更新。", "Device updating."), Options: options}
	}
	if selected.ID == "cloud" {
		route := executionRoute{NodeID: selected.ID, NodeName: selected.Name, Options: options}
		if cloud == nil || plan == nil && selected.Online {
			route.Status = "cloud_agent_setup_required"
			route.Message = setupRequired
			if plan != nil && plan.disabled {
				route.Message = localized(lang, "请先启用云电脑智能体。", "Enable a cloud agent first.")
			}
			return route
		}
		if !selected.Online {
			route.Status = "node_offline"
			route.Message = localized(lang, "派派引擎不在线", "Pai Engine is offline.")
			return route
		}
		ready := cloud != nil && slices.Contains(selected.Engines, cloud.Engine)
		if ready {
			route.Engine, route.Model, route.Thinking = cloud.Engine, cloud.Model, cloud.Thinking
			route.piAccount = piAccount
		}
		if !ready {
			route.Status = "agent_unavailable"
			route.Message = localized(lang, "派派引擎暂不可用", "Pai Engine is unavailable.")
			return route
		}
		route.Options = nil
		route.Status = "ready"
		route.Message = localized(lang, "已锁定设备 ", "Selected device: ") + selected.Name + " · " + route.Engine
		return route
	}
	selectedEngine := readyExecutionEngine(selected)
	route := executionRoute{Status: "ready", NodeID: selected.ID, NodeName: selected.Name, Engine: selectedEngine}
	if !selected.Online {
		route.Status = "node_offline"
		route.Options = options
		route.Message = localized(lang, "设备 ", "Device ") + selected.Name + localized(lang, " 不在线；请检查设备或明确选择其他设备。", " is offline. Check the device or choose another.")
		return route
	}
	var agents []struct {
		Engine   string `json:"engine"`
		Name     string `json:"name"`
		Model    string `json:"model"`
		Thinking string `json:"thinking"`
	}
	must(json.Unmarshal(many(ctx, q, `SELECT engine,name,model,thinking FROM node_agents WHERE user_id=$1 AND node_id=$2 ORDER BY engine`, p.UserID, selected.ID), &agents))
	ready := map[string]bool{}
	for _, kind := range selected.Engines {
		ready[kind] = true
	}
	selectedName := selectedEngine
	for _, agent := range agents {
		if agent.Engine == selectedEngine {
			selectedName = agent.Name
			route.Model = agent.Model
			route.Thinking = agent.Thinking
			continue
		}
		if ready[agent.Engine] {
			route.Candidates = append(route.Candidates, executionCandidate{agent.Engine, agent.Name})
		}
	}
	if !ready[selectedEngine] {
		route.Status = "agent_unavailable"
		route.Options = options
		if len(selected.Engines) == 0 {
			route.Message = localized(lang, "设备 ", "Device ") + selected.Name + localized(lang, " 没有已启用且就绪的执行引擎。", " has no enabled and ready execution engine.")
		} else if selectedEngine == "" {
			route.Message = localized(lang, "设备 ", "Device ") + selected.Name + localized(lang, " 尚未配置默认智能体，请先配置设备。", " has no default agent. Configure one first.")
		} else {
			if selectedName != selectedEngine {
				selectedName += "（" + selectedEngine + "）"
			}
			route.Message = localized(lang, "设备 ", "Device ") + selected.Name + localized(lang, " 的目标智能体 ", ": agent ") + selectedName + localized(lang, " 不可用。请选择其他设备，或检查当前设备配置。", " is unavailable. Check settings or choose another device.")
		}
		return route
	}
	validateWorkerModel(route.Model)
	validateThinking(route.Thinking)
	if selectedEngine == "agy" {
		route.Model, route.Thinking = normalizeNodePreference(ctx, q, p.UserID, selected.ID, selectedEngine, route.Model, route.Thinking)
	}
	route.Candidates = nil
	route.Message = localized(lang, "已锁定设备 ", "Selected device: ") + selected.Name + " · " + route.Engine
	return route
}

func (a *app) executionRouteHTTP(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	q := r.URL.Query()
	require(!q.Has("account_id") || len(q["account_id"]) == 1 && accountID(q.Get("account_id")), 400, invalidSelection)
	plan := a.prepareExecution(r.Context(), p.UserID, q.Get("node_id"), q.Get("account_id"))
	jsonOut(w, 200, a.routeExecution(r.Context(), a.db, p, safeID(r.PathValue("id")), q.Get("project_id"), q.Get("node_id"), plan))
}

type executionState struct {
	Task  string         `json:"task"`
	Route executionRoute `json:"route"`
}

func (a *app) executionTurn(ctx context.Context, p actor, bot, key, turn, message string, i input) (bool, map[string]any) {
	lang := userLanguage(ctx, a.db, p.UserID)
	if !i.yes("execute") {
		return false, nil
	}
	call := callContext{Actor: p, Bot: bot, Session: key, Turn: turn, Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct"}
	mid, _ := call.directInput(ctx, a.db)
	require(mid != "", 403, "owner workbench conversation required")
	ctx = context.WithValue(ctx, workspaceCallContextKey{}, call)
	explicit := i.str("node_id")
	if explicit == "" {
		var options []questionOption
		must(json.Unmarshal(many(ctx, a.db, `SELECT n.id,COALESCE(NULLIF(n.alias, ''), n.name) AS label,n.name AS original_name FROM agent_nodes n JOIN bots b ON b.user_id=n.user_id WHERE b.user_id=$1 AND b.id=$2 AND n.supports_agents AND n.device_type IN ('cloud','desktop','server')`, p.UserID, bot), &options))
		matched := matchNodes(message, options)
		require(len(matched) <= 1, 409, "设备名称不唯一")
		if len(matched) == 1 {
			explicit = matched[0]
		}
	}
	route := a.routeExecution(ctx, a.db, p, bot, "", explicit, a.prepareExecution(ctx, p.UserID, explicit, i.executionAccount()))
	content := route.Message
	if route.Status == "ready" {
		args := input{"task": mustJSON(message), "node_id": mustJSON(route.NodeID)}
		if i["account_id"] != nil {
			args["account_id"] = i["account_id"]
		}
		job := a.dispatch(ctx, p, bot, args, "full", "", dispatchOrigin{Session: key, Turn: turn})
		return true, map[string]any{"session_id": key, "worker_id": job.ID, "worker_ids": []string{job.ID}, "text": localized(lang, "已提交任务，设备：", "Submitted to ") + route.NodeName + localized(lang, "。", ".")}
	}
	if route.Status != "select_node" || len(route.Options) == 0 {
		a.finishPlainChat(p, key, turn, content, "", true)
		return true, map[string]any{"session_id": key, "text": content, "execution_route": route}
	}
	state := executionState{Task: message, Route: route}
	var routeJSON json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		requireWorkspaceTurn(ctx, t, call)
		changed(ctx, t, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL,active_turn_expires_at=NULL,unread_count=unread_count+1,last_message_at=now(),last_message_preview=$4,updated_at=now() WHERE user_id=$1 AND id=$2 AND active_turn_id=$3", p.UserID, key, turn, content)
		exec(ctx, t, "UPDATE session_messages SET status='sent' WHERE session_id=$1 AND turn_id=$2 AND status='sending'", key, turn)
		card := map[string]any{"kind": "execution-route", "title": localized(lang, "确认执行设备", "Confirm device")}
		task := a.decisionTask(ctx, t, call, localized(lang, "确认执行设备", "Confirm device"), card)
		routeJSON = insertDecision(ctx, t, p.UserID, key, turn, task, id(), content, card, state, route)
	})
	return true, map[string]any{"text": content, "session_id": key, "execution_route": json.RawMessage(routeJSON)}
}
func (a *app) confirmExecution(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	lang := userLanguage(ctx, a.db, p.UserID)
	i := readInput(w, r)
	if cancelConfirmation(i) {
		a.cancelSessionConfirmation(w, r, p, key, "execution-route", localized(lang, "已取消本次执行。", "Execution canceled."), i)
		return
	}
	require(i.yes("confirm"), 400, "explicit execution confirmation required")
	var state executionState
	var bot string
	turn := id()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		bot = a.chatSessionBot(ctx, t, p, key)
		lockProposal(ctx, t, p.UserID, key, "execution-route", i, &state)
		changed(ctx, t, "UPDATE bot_sessions SET status='running',active_turn_id=$3 WHERE user_id=$1 AND id=$2", p.UserID, key, turn)
	})
	finished := false
	defer func() {
		if !finished {
			a.finishPlainChat(p, key, turn, "", "", false)
		}
	}()
	explicit := i.def("node_id", state.Route.NodeID)
	route := a.routeExecution(ctx, a.db, p, bot, "", explicit, a.prepareExecution(ctx, p.UserID, explicit, i.executionAccount()))
	var job protocol.Job
	if route.Status == "ready" {
		func() {
			defer func() {
				if v := recover(); v != nil {
					if changedRoute, ok := v.(executionRouteError); ok {
						route = changedRoute.route
						return
					}
					panic(v)
				}
			}()
			args := input{"task": jsonString(state.Task), "node_id": jsonString(route.NodeID), "local_path": jsonString(i.str("local_path"))}
			args["task_id"] = i["task_id"]
			if i["account_id"] != nil {
				args["account_id"] = i["account_id"]
			}
			job = a.dispatch(ctx, p, bot, args, "full", "", dispatchOrigin{Session: key, Turn: turn, Activity: i.str("activity_id")})
		}()
	}
	if route.Status != "ready" {
		// A user choosing a node or confirming after an Agent disconnect sees
		// the actual unavailable target and fresh alternatives in the conversation.
		state.Route = route
		var routeJSON json.RawMessage
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			changed(ctx, t, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL,active_turn_expires_at=NULL,unread_count=unread_count+1,last_message_at=now(),last_message_preview=$4,updated_at=now() WHERE user_id=$1 AND id=$2 AND active_turn_id=$3", p.UserID, key, turn, route.Message)
			var standalone bool
			must(t.QueryRowContext(ctx, `SELECT coalesce(payload_json#>>'{card,decision_only}'='true',false) FROM decisions WHERE id=$1 AND session_id=$2 AND user_id=$3 AND status='pending'`, i.str("activity_id"), key, p.UserID).Scan(&standalone))
			card := map[string]any{"kind": "execution-route", "title": localized(lang, "确认执行设备", "Confirm device"), "decision_only": standalone}
			routeJSON = insertDecision(ctx, t, p.UserID, key, turn, i.str("task_id"), id(), route.Message, card, state, route)
			settleDecision(ctx, t, p.UserID, key, i.str("activity_id"), "expired", nil)
		})
		finished = true
		jsonOut(w, 409, map[string]any{"error": route.Message, "code": strings.ToUpper(route.Status), "execution_route": json.RawMessage(routeJSON)})
		return
	}
	finished = true
	jsonOut(w, 202, map[string]any{"session_id": key, "worker_id": job.ID, "worker_ids": []string{job.ID}, "text": localized(lang, "已提交任务，设备：", "Submitted to ") + route.NodeName + localized(lang, "。", ".")})
}
