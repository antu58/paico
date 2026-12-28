package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

type executionNode struct {
	Paused              bool                     `json:"paused,omitempty"`
	SelectionRevision   string                   `json:"selection_revision,omitempty"`
	UpdateRequired      bool                     `json:"update_required,omitempty"`
	Draining            bool                     `json:"draining,omitempty"`
	ID                  string                   `json:"id"`
	Name                string                   `json:"name"`
	Online              bool                     `json:"online"`
	Engines             []string                 `json:"engines"`
	DeviceType          string                   `json:"device_type,omitempty"`
	DefaultWorkerEngine *string                  `json:"default_worker_engine,omitempty"`
	DefaultWorkerModel  *protocol.ModelSelection `json:"default_worker_model,omitempty"`
	Recommended         bool                     `json:"recommended,omitempty"`
	Selection           *protocol.ModelSelection `json:"selection,omitempty"`

	facts  hostFacts
	status string
	conn   *nodeConn
}
type executionCandidate struct {
	Engine string `json:"engine"`
	Name   string `json:"name"`
}
type executionRoute struct {
	SelectionRevision string               `json:"selection_revision,omitempty"`
	Reasoning         string               `json:"reasoning,omitempty"`
	InheritedFrom     string               `json:"inherited_from,omitempty"`
	Provider          string               `json:"provider,omitempty"`
	Permission        string               `json:"permission,omitempty"`
	Speed             string               `json:"speed,omitempty"`
	Status            string               `json:"status"`
	NodeID            string               `json:"node_id,omitempty"`
	NodeName          string               `json:"node_name,omitempty"`
	Engine            string               `json:"engine,omitempty"`
	Model             string               `json:"model,omitempty"`
	Thinking          string               `json:"thinking,omitempty"`
	Message           string               `json:"message"`
	Options           []executionNode      `json:"options"`
	Candidates        []executionCandidate `json:"candidates,omitempty"`
	CanAssociate      bool                 `json:"can_associate,omitempty"`
	conn              *nodeConn
}

type executionRouteError struct {
	route   executionRoute
	failure *protocol.WorkerFailure
}

// Keep a binding even when unavailable, so the owner can repair or change it.
func readyExecutionEngine(node executionNode) string {
	if node.DefaultWorkerModel != nil {
		return node.DefaultWorkerModel.Engine
	}
	if node.DefaultWorkerEngine != nil {
		return *node.DefaultWorkerEngine
	}
	if !node.facts.WorkerSelectionRequired && len(node.Engines) == 1 {
		return node.Engines[0]
	}
	return ""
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
	if remembered == "" && len(nodes) == 1 {
		return nodes[0], "ready"
	}
	for _, n := range nodes {
		if n.ID == remembered {
			return n, "ready"
		}
	}
	return executionNode{}, "select_node"
}

// Ask before taking the account write lock. Bind the answer to the exact
// transport: a reconnect cannot inherit a previous connection's authority.
func (a *app) managedWorkers(ctx context.Context, p actor, explicit string, override protocol.ModelSelection) map[*nodeConn]*protocol.ModelResolution {
	var level *protocol.ModelSelection
	if override != (protocol.ModelSelection{}) {
		if !override.ThinkingOnly() {
			return nil
		}
		level = &override
	}
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, explicit)]
	a.nodesMu.Unlock()
	if n != nil {
		if !n.resolveModels {
			return nil
		}
		return map[*nodeConn]*protocol.ModelResolution{n: n.managedResolution(ctx, "worker", level)}
	}
	var choices map[*nodeConn]*protocol.ModelResolution
	for _, h := range a.userHosts(p) {
		if h.resolveModels {
			if choices == nil {
				choices = make(map[*nodeConn]*protocol.ModelResolution)
			}
			choices[h] = h.managedResolution(ctx, "worker", level)
		}
	}
	return choices
}

func (a *app) routeExecution(ctx context.Context, q querier, p actor, bot, explicit string) executionRoute {
	return a.routeWorker(ctx, q, p, bot, explicit, protocol.ModelSelection{}, a.managedWorkers(ctx, p, explicit, protocol.ModelSelection{}))
}

func workerOverride(i input) protocol.ModelSelection {
	var c protocol.ModelSelection
	for key, dest := range map[string]*string{"engine": &c.Engine, "provider": &c.Provider, "model": &c.Model, "thinking": &c.Thinking} {
		if i[key] != nil {
			*dest = configString(i, key)
			require(*dest != "", 400, "invalid "+key)
		}
	}
	require((c.Engine == "" || validAgentKind(c.Engine)) && (c.Provider == "" || protocol.ValidProvider(c.Provider)) && (c.Model == "" || protocol.ValidAgentModelID(c.Model)), 400, "invalid execution model")
	validateThinking(c.Thinking)
	return c
}

// Read registrations and capabilities in the same snapshot. A live socket
// must still own the exact generation before those facts can admit a job.
func (a *app) executionNodes(ctx context.Context, q querier, p actor) []executionNode {
	rows, err := q.QueryContext(ctx, `SELECT n.id,NOT n.accepting_work,coalesce(nullif(n.alias,''),n.name),n.device_type,n.default_worker_engine,
 n.default_worker_model,n.worker_selection_required,n.online,n.connection_id,n.managed_models,n.agent_probes,
 coalesce(n.metrics#>>'{node_update,compatibility}'='update_required',false),
 coalesce(n.metrics->>'update_status' IN ('draining','installing'),false),
 coalesce((SELECT json_agg(json_build_object('engine',engine,'name',name,'model',model,'thinking',thinking,
   'enabled',enabled,'ready',ready,'authorized',auth_status<>'unauthenticated') ORDER BY engine)
   FROM node_agents WHERE user_id=n.user_id AND node_id=n.id),'[]')
 FROM agent_nodes n WHERE n.user_id=$1 AND (n.supports_agents OR NOT n.accepting_work) AND n.device_type IN ('cloud','desktop','server')
 ORDER BY n.name,n.id`, p.UserID)
	must(err)
	defer rows.Close()
	var nodes []executionNode
	for rows.Next() {
		var node executionNode
		h := &node.facts
		var model, probes, agents []byte
		must(rows.Scan(&node.ID, &node.Paused, &node.Name, &node.DeviceType, &node.DefaultWorkerEngine, &model, &h.WorkerSelectionRequired,
			&node.Online, &h.ConnectionID, &h.ManagedModels, &probes, &node.UpdateRequired, &node.Draining, &agents))
		h.DeviceType = node.DeviceType
		if h.ManagedModels {
			node.DefaultWorkerEngine, model, h.WorkerSelectionRequired = nil, nil, false
		}
		if node.DefaultWorkerEngine != nil {
			h.DefaultWorkerEngine = *node.DefaultWorkerEngine
		}
		must(json.Unmarshal(agents, &h.Agents))
		must(json.Unmarshal(probes, &h.Probes))
		if model != nil {
			must(json.Unmarshal(model, &h.DefaultWorkerModel))
			h.nativeModel(h.DefaultWorkerModel)
			node.DefaultWorkerModel = h.DefaultWorkerModel
		}
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(p.UserID, node.ID)]
		live := node.Online && n != nil && n.generation == h.ConnectionID && n.expiresAt.Load() > time.Now().UnixNano()
		cloud := live && n.TrustedCloud && n.engines[protocol.ManagedEngine]
		a.nodesMu.Unlock()
		if live && node.DeviceType != "cloud" && !n.nativeExecution {
			node.UpdateRequired = true
		}
		node.Engines = []string{}
		if !live || node.Paused || node.Draining || node.UpdateRequired {
			nodes = append(nodes, node)
			continue
		}
		node.conn = n
		switch {
		case node.DeviceType == "cloud":
			enabled := h.ManagedModels || slices.ContainsFunc(h.Agents, func(v hostAgent) bool {
				return v.Engine == protocol.ManagedEngine && v.Enabled && v.Ready && v.Authorized
			})
			if cloud && enabled {
				node.Engines = []string{protocol.ManagedEngine}
			}
		case !n.TrustedCloud:
			for _, v := range h.Agents {
				if !v.Enabled || !v.Ready || !v.Authorized || !allowedEngine[v.Engine] {
					continue
				}
				for _, probe := range h.Probes {
					if probe.Engine == v.Engine && probe.Found && (probe.Available || probe.Runnable) {
						node.Engines = append(node.Engines, v.Engine)
						break
					}
				}
			}
		}
		nodes = append(nodes, node)
	}
	must(rows.Err())
	return nodes
}

// The selection on a choice card is also the exact selection the owner can
// later approve. Bare legacy adapters have no provider or model directory.
func (n executionNode) worker(override protocol.ModelSelection) (protocol.ModelSelection, string) {
	engine := firstConfigured(override.Engine, readyExecutionEngine(n))
	c := protocol.ModelSelection{Engine: engine}
	h := n.facts
	var probe protocol.AgentProbeStatus
	for _, p := range h.Probes {
		if p.Engine == engine {
			probe = p
			break
		}
	}
	if n.DefaultWorkerModel != nil && n.DefaultWorkerModel.Engine == engine {
		c = *n.DefaultWorkerModel
	} else {
		for _, agent := range h.Agents {
			if agent.Engine == engine {
				c.Model, c.Thinking = protocol.NormalizeAgyPreference(probe, agent.Model, agent.Thinking)
				break
			}
		}
	}
	if !slices.Contains(n.Engines, engine) {
		return c, "agent_unavailable"
	}
	if override != (protocol.ModelSelection{}) {
		if h.ManagedModels || n.DeviceType == "cloud" {
			return c, "override_unsupported"
		}
		override.Engine = engine
		chosen, why := h.workerSelection(override)
		if why != "" {
			return c, why
		}
		c = *chosen
	} else if c.Provider == "" && len(probe.Models) > 0 {
		h.DefaultWorkerEngine = engine
		chosen := h.resolveDefault(nil, false)
		if chosen == nil {
			return c, "model_unavailable"
		}
		c = *chosen
	}
	if c.Provider != "" && !h.supports(c, false) || c.Provider == "" && c.Thinking != "" {
		return c, "agent_unavailable"
	}
	return c, "ready"
}

func (a *app) routeWorker(ctx context.Context, q querier, p actor, bot, explicit string, override protocol.ModelSelection, managed map[*nodeConn]*protocol.ModelResolution) executionRoute {
	lang := userLanguage(ctx, q, p.UserID)
	var last sql.NullString
	must(q.QueryRowContext(ctx, "SELECT last_node_id FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL", p.UserID, bot).Scan(&last))
	nodes := a.executionNodes(ctx, q, p)
	options := make([]executionNode, 0, len(nodes))
	for idx := range nodes {
		n := &nodes[idx]
		choice := override
		// Only the current managed host can resolve a one-job effort. An
		// older or mismatched host still rejects the override in worker().
		if m := managed[n.conn]; n.facts.ManagedModels && m != nil && override.ThinkingOnly() && m.Thinking == override.Thinking {
			choice = protocol.ModelSelection{}
		}
		c, status := n.worker(choice)
		if status == "ready" && n.facts.ManagedModels {
			m := managed[n.conn]
			if m == nil {
				status = "cloud_agent_setup_required"
			} else {
				c = m.ModelSelection
				c.Engine = protocol.ManagedEngine
				n.SelectionRevision = m.SelectionRevision
			}
		}
		n.Selection = &c
		n.status = status
		if status == "ready" {
			options = append(options, *n)
		}
	}
	candidates := nodes
	if explicit == "" && last.String == "" {
		candidates = options
		if len(options) == 0 {
			if len(nodes) != 1 {
				return executionRoute{Status: "agent_unavailable", Message: localized(lang, "当前没有在线且执行引擎就绪的设备。", "No device is online with a ready execution engine."), Options: options}
			}
			candidates = nodes
		}
	}
	selected, status := selectExecutionNode(candidates, explicit, last.String)
	if status != "ready" {
		return executionRoute{Status: status, Message: localized(lang, "请选择本次设备，成功执行后将记住该选择。", "Select a device. Your choice will be saved after a successful run."), Options: options}
	}
	if selected.Paused {
		return executionRoute{Status: devicePausedCode, NodeID: selected.ID, NodeName: selected.Name, Message: devicePaused(selected.Name).message(lang), Options: options}
	}
	c, status := *selected.Selection, selected.status
	route := executionRoute{Status: status, NodeID: selected.ID, NodeName: selected.Name, Engine: c.Engine, Provider: c.Provider, Model: c.Model,
		Thinking: c.Thinking, Speed: c.Speed, Permission: c.Permission, Options: options, conn: selected.conn, SelectionRevision: selected.SelectionRevision}
	if m := managed[selected.conn]; m != nil && selected.SelectionRevision != "" {
		route.InheritedFrom = m.Source
	}
	switch {
	case !selected.Online:
		route.Status = "node_offline"
		route.Message = localized(lang, "设备 ", "Device ") + selected.Name + localized(lang, " 不在线，请检查设备或明确选择其他设备。", " is offline. Check the device or choose another.")
	case selected.UpdateRequired:
		route.Status = "update_required"
		route.Message = localized(lang, "设备版本过低，请先更新。", "Update this device before starting new work.")
	case selected.Draining:
		route.Status = "updating"
		route.Message = localized(lang, "设备正在更新。", "Device updating.")
	case status == "cloud_agent_setup_required":
		route.Message = protocol.ExecutionFailure("cloud_provider_unavailable", 0, lang == "en").SuggestedAction
	case status == "agent_unavailable":
		name := c.Engine
		for _, agent := range selected.facts.Agents {
			if agent.Engine == c.Engine {
				name = agent.Name
			} else if slices.Contains(selected.Engines, agent.Engine) {
				route.Candidates = append(route.Candidates, executionCandidate{agent.Engine, agent.Name})
			}
		}
		if c.Engine != "" {
			route.Message = localized(lang, "设备 ", "Device ") + selected.Name + localized(lang, " 上选择的 ", ": ") + name + localized(lang, " 不可用，请检查配置或重新选择。", " is unavailable. Check settings or choose again.")
		} else {
			route.Message = localized(lang, "请先在设备设置中选择执行引擎。", "Select an execution engine in device settings.")
		}
	case status != "ready":
		route.Message = protocol.ExecutionFailure(status, 0, lang == "en").Reason
	default:
		validateWorkerModel(c.Model)
		validateThinking(c.Thinking)
		route.Options = nil
		route.Message = localized(lang, "已锁定设备 ", "Selected device: ") + selected.Name + " · " + c.Engine
	}
	return route
}

func (a *app) executionRouteHTTP(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	q := strictQuery(r, "node_id", "engine", "provider", "model", "thinking")
	fields := input{}
	for k := range q {
		if k != "node_id" {
			fields[k] = mustJSON(q.Get(k))
		}
	}
	node := q.Get("node_id")
	choice := workerOverride(fields)
	route := a.routeWorker(r.Context(), a.db, p, safeID(r.PathValue("id")), node, choice, a.managedWorkers(r.Context(), p, node, choice))
	if route.Status == "ready" && route.Provider != "" {
		route.Reasoning = firstConfigured(route.Thinking, "off")
		route.Speed = firstConfigured(route.Speed, "standard")
	}
	jsonOut(w, 200, route)
}

type executionState struct {
	Task  string         `json:"task"`
	Route executionRoute `json:"route"`
}

func (a *app) executionTurn(ctx context.Context, p actor, bot, key, turn, message string, i input, host *hostTurn) (bool, map[string]any) {
	lang := userLanguage(ctx, a.db, p.UserID)
	if !i.yes("execute") {
		return false, nil
	}
	call := callContext{host: host, Actor: p, Bot: bot, Session: key, Turn: turn, Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct"}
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
	route := a.routeExecution(ctx, a.db, p, bot, explicit)
	content := route.Message
	if route.Status == "ready" {
		args := input{"task": mustJSON(message), "node_id": mustJSON(route.NodeID)}
		if i["account_id"] != nil {
			args["account_id"] = i["account_id"]
		}
		job := a.dispatch(ctx, p, bot, args, "full", dispatchOrigin{Session: key, Turn: turn, expected: &route})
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

// A choice may name only one of the devices displayed on the original card.
// Old, unbound options cannot authorize a device chosen by today's defaults.
func (r executionRoute) approves(node string, current executionRoute) bool {
	if current.Status != "ready" || current.NodeID != node || current.Engine == "" {
		return false
	}
	chosen := protocol.ModelSelection{Engine: current.Engine, Provider: current.Provider, Model: current.Model, Thinking: current.Thinking, Speed: current.Speed, Permission: current.Permission}
	switch r.Status {
	case "ready":
		saved := protocol.ModelSelection{Engine: r.Engine, Provider: r.Provider, Model: r.Model, Thinking: r.Thinking, Speed: r.Speed, Permission: r.Permission}
		return node == r.NodeID && saved == chosen && r.SelectionRevision == current.SelectionRevision
	case "select_node":
		for _, opt := range r.Options {
			if opt.ID == node {
				return opt.Selection != nil && *opt.Selection == chosen && opt.SelectionRevision == current.SelectionRevision
			}
		}
	}
	return false
}

func (a *app) confirmExecution(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	lang := userLanguage(ctx, a.db, p.UserID)
	i := readInput(w, r)
	if cancelConfirmation(i) {
		a.cancelSessionConfirmation(w, r, p, key, "execution-route", localized(lang, "已取消本次执行。", "Execution canceled."), i)
		return
	}
	scheduleFields(i, "task_id", "activity_id", "expected_version", "confirm", "node_id", "local_path", "account_id")
	require(i.yes("confirm"), 400, "explicit execution confirmation required")
	bot := a.chatSessionBot(ctx, a.db, p, key)
	job := a.dispatch(ctx, p, bot, i, "full", dispatchOrigin{Session: key, Turn: id(), Activity: safeID(i.str("activity_id"))})
	jsonOut(w, 202, map[string]any{"session_id": key, "worker_id": job.ID, "worker_ids": []string{job.ID}, "text": localized(lang, "任务已提交。", "Task submitted.")})
}
