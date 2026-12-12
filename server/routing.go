package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/antu58/skiff/packages/protocol"
)

type executionNode struct {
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

type executionRouteError struct{ route executionRoute }

// The selected engine remains a node-owned preference.
func selectExecutionEngine(node executionNode, explicit, preferred, lastNode, lastEngine string) string {
	if explicit != "" {
		return explicit
	}
	if preferred != "" {
		return preferred
	}
	if lastNode == node.ID && lastEngine != "" {
		return lastEngine
	}
	if node.DefaultWorkerEngine != nil && *node.DefaultWorkerEngine != "" {
		return *node.DefaultWorkerEngine
	}
	switch node.DeviceType {
	case "desktop", "server":
		return "pi"
	case "cloud":
		return "pi"
	}
	return ""
}

// Use only an enabled and ready engine from this same node. A built-in
// executor is the fallback; an external engine is selected automatically
// only if it is the sole ready option.
func readyExecutionEngine(node executionNode) string {
	preferred := selectExecutionEngine(node, "", "", "", "")
	fallback := "pi"
	if node.DeviceType == "cloud" {
		if slices.Contains(node.Engines, preferred) {
			return preferred
		}
		return "pi"
	}
	for _, desired := range []string{preferred, fallback} {
		for _, available := range node.Engines {
			if desired == available {
				return desired
			}
		}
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
				return n, "ready"
			}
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
func (a *app) resolveExecution(ctx context.Context, q querier, p actor, bot, project, explicit, engine, model, thinking string) executionRoute {
	var last sql.NullString
	must(q.QueryRowContext(ctx, "SELECT last_node_id FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL", p.UserID, bot).Scan(&last))
	if project != "" {
		require(a.projectAccess(ctx, q, p, project, bot), 403, "project access denied")
	}
	var nodes []executionNode
	must(json.Unmarshal(many(ctx, q, `SELECT n.id,COALESCE(NULLIF(n.alias, ''), n.name) AS name,n.device_type,n.default_worker_engine,n.online,(n.id='cloud') AS recommended,COALESCE((SELECT json_agg(a.engine ORDER BY (a.engine='pi') DESC,a.engine) FROM node_agents a WHERE a.user_id=n.user_id AND a.node_id=n.id AND a.enabled AND a.ready AND n.supports_agents),'[]') AS engines FROM agent_nodes n WHERE n.user_id=$1 AND n.supports_agents AND n.device_type IN ('cloud','desktop','server') ORDER BY (n.id='cloud') DESC,n.name,n.id`, p.UserID), &nodes))
	// The live connection is authoritative; an enabled registration alone
	// cannot make an external engine (or the hosted built-in) runnable.
	var cloud *platformChatDefaults
	for idx := range nodes {
		if nodes[idx].ID == "cloud" && a.cloudPolicy.Load() != nil {
			nodes[idx].Engines = []string{}
			nodes[idx].DefaultWorkerEngine = nil
			if a.userManaged() {
				pref := readCLI(ctx, q, p.UserID)
				if pref.Completed {
					cloud = pref.Exec
				}
			} else {
				cloud = a.platformView().Exec
			}
			if cloud != nil {
				nodes[idx].DefaultWorkerEngine = &cloud.Engine
				ready := false
				if a.userManaged() {
					ready = a.personalWorkerReady(ctx, q, p.UserID, cloud.Engine)
				} else {
					ready = a.agentReady(ctx, q, p.UserID, "cloud", cloud.Engine, true)
				}
				if ready && nodes[idx].Online {
					nodes[idx].Engines = []string{cloud.Engine}
				}
			}
			continue
		}
		available := []string{}
		for _, kind := range nodes[idx].Engines {
			if allowedEngine[kind] && nodes[idx].Online && a.agentReady(ctx, q, p.UserID, nodes[idx].ID, kind, true) {
				available = append(available, kind)
			}
		}
		nodes[idx].Engines = available
		if nodes[idx].ID == "cloud" && nodes[idx].DefaultWorkerEngine != nil &&
			*nodes[idx].DefaultWorkerEngine != "pi" && !slices.Contains(available, *nodes[idx].DefaultWorkerEngine) {
			nodes[idx].DefaultWorkerEngine = nil
		}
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
	selected, status := selectExecutionNode(nodes, explicit, last.String)
	if status != "ready" {
		return executionRoute{Status: status, Message: "请选择本次设备；成功执行后将记住该选择。", Options: options}
	}
	if selected.ID == "cloud" && a.cloudPolicy.Load() != nil {
		route := executionRoute{NodeID: selected.ID, NodeName: selected.Name, Options: options}
		if a.userManaged() {
			if _, ok := a.cloudPreference(ctx, q, p.UserID); !ok || cloud == nil {
				route.Status = "cloud_agent_setup_required"
				route.Message = setupRequired
				return route
			}
		}
		if !selected.Online {
			route.Status = "node_offline"
			route.Message = "云电脑不在线"
			return route
		}
		ready := cloud != nil && slices.Contains(selected.Engines, cloud.Engine)
		if ready {
			route.Engine, route.Model, route.Thinking = cloud.Engine, cloud.Model, cloud.Thinking
		}
		if !ready {
			route.Status = "agent_unavailable"
			route.Message = "云电脑执行智能体不可用"
			return route
		}
		route.Options = nil
		route.Status = "ready"
		route.Message = "已锁定设备 " + selected.Name + " · " + route.Engine
		return route
	}
	selectedEngine := readyExecutionEngine(selected)
	builtinClosed := selected.ID == "cloud" && !a.cloudAgentSnapshot().builtinOpen()
	if builtinClosed && protocol.CanonicalEngine(engine) == "pi" {
		selectedEngine = "pi"
	}
	// Legacy/requested external choices cannot block hosted execution when
	// the platform has withdrawn their engine. Node preferences still own
	// the model and thinking selection.
	if selected.ID == "cloud" && slices.Contains(cloudExternalEngines, engine) && !slices.Contains(selected.Engines, engine) {
		selectedEngine = "pi"
	}
	route := executionRoute{Status: "ready", NodeID: selected.ID, NodeName: selected.Name, Engine: selectedEngine}
	if !selected.Online {
		route.Status = "node_offline"
		route.Options = options
		route.Message = "设备 " + selected.Name + " 不在线；请检查设备或明确选择其他设备。"
		return route
	}
	var agents []struct {
		Engine   string `json:"engine"`
		Name     string `json:"name"`
		Model    string `json:"model"`
		Thinking string `json:"thinking"`
	}
	must(json.Unmarshal(many(ctx, q, `SELECT engine,name,model,thinking FROM node_agents WHERE user_id=$1 AND node_id=$2 ORDER BY (engine='pi') DESC,engine`, p.UserID, selected.ID), &agents))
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
		if selectedEngine == "" {
			route.Message = "设备 " + selected.Name + " 尚未配置默认智能体，请先配置设备。"
		} else {
			if selectedName != selectedEngine {
				selectedName += "（" + selectedEngine + "）"
			}
			route.Message = "设备 " + selected.Name + " 的目标智能体 " + selectedName + " 不可用。请选择其他设备，或检查当前设备配置。"
			if selectedEngine == "pi" && builtinClosed {
				route.Message = "内置托管已关闭，请配置已开放的执行引擎或选择其他设备。"
			} else if selectedEngine == "pi" && !a.llmReady() {
				route.Message = "设备 " + selected.Name + " 的默认智能体云端托管模型暂不可用。请选择其他已就绪智能体 或联系管理员。"
			}
		}
		return route
	}
	validateWorkerModel(route.Model)
	validateThinking(route.Thinking)
	if selectedEngine == "pi" {
		route.Model, route.Thinking = a.managedWorkerPreference(selectedEngine, route.Model, route.Thinking)
	} else if selectedEngine == "agy" {
		route.Model, route.Thinking = normalizeNodePreference(ctx, q, p.UserID, selected.ID, selectedEngine, route.Model, route.Thinking)
	}
	route.Candidates = nil
	route.Message = "已锁定设备 " + selected.Name + " · " + route.Engine
	return route
}

func (a *app) managedWorkerPreference(engine, model, thinking string) (string, string) {
	if model != "" && !a.llmManagedModel(model) {
		proxy := a.llmSnapshot()
		if proxy != nil && proxy.list.DefaultModel != "" {
			model = proxy.list.DefaultModel
			fallback := proxy.models[model]
			if !slices.Contains(fallback.SupportedThinkingLevels, thinking) {
				thinking = fallback.DefaultThinking
			}
		} else if engine == "pi" {
			fail(400, "model is not available in the managed catalog")
		}
	}
	return model, thinking
}

func (a *app) executionRouteHTTP(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	q := r.URL.Query()
	jsonOut(w, 200, a.resolveExecution(r.Context(), a.db, p, safeID(r.PathValue("id")), q.Get("project_id"), q.Get("node_id"), q.Get("engine"), q.Get("model"), q.Get("thinking")))
}

func executionIntent(s string) bool {
	m := strings.ToLower(strings.TrimSpace(s))
	for _, phrase := range []string{"帮我执行", "执行任务", "开始工作", "帮我开发", "帮我实现", "帮我编写", "运行任务", "继续开发", "execute the task", "run the task", "implement the"} {
		if strings.Contains(m, phrase) {
			return true
		}
	}
	return false
}

type executionState struct {
	Task     string         `json:"task"`
	Route    executionRoute `json:"route"`
	Engine   string         `json:"engine,omitempty"`
	Model    string         `json:"model,omitempty"`
	Thinking string         `json:"thinking,omitempty"`
}

func (a *app) executionTurn(ctx context.Context, p actor, bot, key, turn, message string, i input) (bool, map[string]any) {
	if !i.yes("execute") {
		return false, nil
	}
	if !exists(ctx, a.db, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL", p.UserID, bot) {
		return false, nil
	}
	explicit := i.str("node_id")
	if explicit == "" {
		var options []questionOption
		must(json.Unmarshal(many(ctx, a.db, `SELECT n.id,COALESCE(NULLIF(n.alias, ''), n.name) AS label,n.name AS original_name FROM agent_nodes n JOIN bots b ON b.user_id=n.user_id WHERE b.user_id=$1 AND b.id=$2 AND n.supports_agents AND n.device_type IN ('cloud','desktop','server')`, p.UserID, bot), &options))
		if matched := matchNodes(message, options); len(matched) == 1 {
			explicit = matched[0]
		}
	}
	engine, model, thinking := configString(i, "engine"), configString(i, "model"), configString(i, "thinking")
	route := a.resolveExecution(ctx, a.db, p, bot, "", explicit, engine, model, thinking)
	content := route.Message
	if route.Status == "ready" {
		content += "。请确认提交本次任务。"
	}
	encoded, err := json.Marshal(executionState{Task: message, Route: route, Engine: engine, Model: model, Thinking: thinking})
	must(err)
	routeJSON, err := json.Marshal(route)
	must(err)
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		changed(ctx, t, "UPDATE bot_sessions SET execution_state=$4,status='idle',needs_you=true,active_turn_id=NULL,active_turn_expires_at=NULL,unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$5,updated_at=now() WHERE user_id=$1 AND id=$2 AND active_turn_id=$3", p.UserID, key, turn, string(encoded), content)
		exec(ctx, t, "UPDATE session_messages SET status='sent' WHERE session_id=$1 AND turn_id=$2 AND status='sending'", key, turn)
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content,execution_route,turn_id,reply_to_message_id,created_at) VALUES($1,$2,'assistant',$3,$4,$5,(SELECT id FROM session_messages WHERE session_id=$2 AND role='user' AND turn_id=$5),clock_timestamp())", id(), key, content, string(routeJSON), turn)
	})
	return true, map[string]any{"text": content, "session_id": key, "execution_route": route}
}
func (a *app) confirmExecution(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	i := readInput(w, r)
	if cancelConfirmation(i) {
		a.cancelSessionConfirmation(w, r, p, key, "execution_state", "execution_route", "已取消本次执行。")
		return
	}
	require(i.yes("confirm"), 400, "explicit execution confirmation required")
	var state executionState
	var bot string
	turn := id()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		var raw sql.NullString
		var active bool
		must(t.QueryRowContext(ctx, "SELECT execution_state::text,bot_id,active_turn_id IS NOT NULL FROM bot_sessions WHERE user_id=$1 AND id=$2 FOR UPDATE", p.UserID, key).Scan(&raw, &bot, &active))
		require(raw.Valid && !active, 409, "no pending execution")
		must(json.Unmarshal([]byte(raw.String), &state))
		changed(ctx, t, "UPDATE bot_sessions SET status='running',active_turn_id=$3 WHERE user_id=$1 AND id=$2", p.UserID, key, turn)
	})
	finished := false
	defer func() {
		if !finished {
			a.finishPlainChat(p, key, turn, "", "", false)
		}
	}()
	explicit := i.def("node_id", state.Route.NodeID)
	route := a.resolveExecution(ctx, a.db, p, bot, "", explicit, "", "", "")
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
			job = a.dispatch(context.WithValue(ctx, workspaceOriginContextKey{}, originOwner), p, bot, input{"task": jsonString(state.Task), "node_id": jsonString(route.NodeID), "local_path": jsonString(i.str("local_path"))}, "full", "", dispatchOrigin{Session: key, Turn: turn})
		}()
	}
	if route.Status != "ready" {
		// A user choosing a node or confirming after an Agent disconnect sees
		// the actual unavailable target and fresh alternatives in the conversation.
		state.Route, state.Engine, state.Model, state.Thinking = route, "", "", ""
		encoded, err := json.Marshal(state)
		must(err)
		routeJSON, err := json.Marshal(route)
		must(err)
		tx(ctx, a.db, func(t *sql.Tx) {
			changed(ctx, t, "UPDATE bot_sessions SET execution_state=$4,status='idle',needs_you=true,active_turn_id=NULL,active_turn_expires_at=NULL,unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$5,updated_at=now() WHERE user_id=$1 AND id=$2 AND active_turn_id=$3", p.UserID, key, turn, string(encoded), route.Message)
			markSessionCards(ctx, t, key, "execution_route", "expired")
			exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content,execution_route,created_at) VALUES($1,$2,'assistant',$3,$4,clock_timestamp())", id(), key, route.Message, string(routeJSON))
		})
		finished = true
		jsonOut(w, 409, map[string]any{"error": route.Message, "code": strings.ToUpper(route.Status), "execution_route": route})
		return
	}
	finished = true
	jsonOut(w, 202, map[string]any{"session_id": key, "worker_id": job.ID, "worker_ids": []string{job.ID}, "text": "已提交任务，设备：" + route.NodeName + "。"})
}
