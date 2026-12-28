package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"time"

	"github.com/lib/pq"

	"github.com/antu58/paico/packages/protocol"
)

type hostError struct {
	code, node string
	send       bool
}

func (e hostError) write(w http.ResponseWriter) {
	status := 409
	switch e.code {
	case devicePausedCode, "HOST_FORBIDDEN":
		status = 403
	case "HOST_TIMEOUT":
		status = 504
	case "HOST_NOT_FOUND":
		status = 404
	case "INVALID_INPUT", "INVALID_CLIENT_MESSAGE_ID":
		status = 400
	}
	body := map[string]any{"code": e.code, "error": e.code, "host_node_id": e.node}
	if e.code == devicePausedCode {
		body["error"] = devicePaused(e.node).message(w.Header().Get("Content-Language"))
		body["message"] = body["error"]
	}
	if e.send {
		body["accepted"] = false
	}
	jsonOut(w, status, body)
}

type hostSnapshot struct {
	hostFacts
	conn  *nodeConn
	state protocol.HostStatePayload
	ids   []string
}
type hostRoster map[string]*hostSnapshot

// A workspace reads its roster. Turn admission and edits load only the
// named host. SQL registration alone never establishes a live lease.
func (a *app) hosts(ctx context.Context, q querier, p actor, nodes ...string) hostRoster {
	query := `SELECT n.id,n.device_type,NOT n.accepting_work,n.host_protocol,n.host_configured_at,coalesce(n.connection_id,''),n.owner_subject=$2,
 coalesce(n.online AND n.connection_expires_at>clock_timestamp(),false),coalesce(n.default_worker_engine,''),n.agent_probes,n.supports_agents,n.default_chat_model,n.default_worker_model,n.worker_selection_required,n.managed_models,
 coalesce((SELECT json_agg(json_build_object('engine',engine,'model',model,'thinking',thinking,'enabled',enabled,'ready',ready,'authorized',auth_status<>'unauthenticated') ORDER BY engine) FROM node_agents WHERE user_id=n.user_id AND node_id=n.id),'[]'),
 coalesce((SELECT json_agg(id ORDER BY id) FROM bots WHERE user_id=n.user_id AND host_node_id=n.id AND deleted_at IS NULL),'[]')
 FROM agent_nodes n WHERE n.user_id=$1 AND n.host_protocol=1`
	args := []any{p.UserID, p.Subject}
	if len(nodes) > 0 {
		query += " AND n.id=ANY($3)"
		args = append(args, pq.Array(nodes))
	}
	rows, err := q.QueryContext(ctx, query, args...)
	must(err)
	defer rows.Close()
	out := hostRoster{}
	for rows.Next() {
		h := &hostSnapshot{}
		var at sql.NullTime
		var probes, agents, bots, chat, worker []byte
		var supports bool
		must(rows.Scan(&h.NodeID, &h.DeviceType, &h.Paused, &h.Protocol, &at, &h.ConnectionID, &h.Owned, &h.Online, &h.DefaultWorkerEngine, &probes, &supports, &chat, &worker, &h.WorkerSelectionRequired, &h.ManagedModels, &agents, &bots))
		if h.ManagedModels {
			chat, worker, h.DefaultWorkerEngine, h.WorkerSelectionRequired = nil, nil, "", false
		}
		if chat != nil {
			must(json.Unmarshal(chat, &h.DefaultChatModel))
		}
		if worker != nil {
			must(json.Unmarshal(worker, &h.DefaultWorkerModel))
		}
		h.ConfiguredAt = at.Time
		must(json.Unmarshal(agents, &h.Agents))
		must(json.Unmarshal(bots, &h.ids))
		if len(probes) > 0 {
			must(json.Unmarshal(probes, &h.Probes))
			for _, p := range h.Probes {
				for i := range p.Models {
					p.Models[i].NormalizeSpeed()
				}
			}
		}
		h.nativeModel(h.DefaultChatModel)
		h.nativeModel(h.DefaultWorkerModel)
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(p.UserID, h.NodeID)]
		h.ManagedReady = h.ManagedModels && n != nil && n.TrustedCloud && n.engines[protocol.ManagedEngine]
		a.nodesMu.Unlock()
		h.Online = h.Online && h.Owned && n != nil && n.host != nil && n.generation == h.ConnectionID && time.Now().UnixNano() < n.expiresAt.Load()
		if h.DeviceType == "cloud" {
			// Only a signed registration can persist a cloud v1 host. Keep
			// attachment offline, but never infer a live lease from SQL.
			h.TrustedCloud = h.ManagedModels || len(h.Agents) == 1 && h.Agents[0].Engine == protocol.ManagedEngine
			h.Online = h.Online && h.TrustedCloud && n.TrustedCloud
		}
		if h.Online {
			select {
			case <-n.host.done:
				h.Online = false
			default:
			}
		}
		if h.Online {
			h.conn = n
			if s := n.host.state.Load(); s != nil {
				h.state = *s
				h.RuntimeReady = s.RuntimeReady
			}
		}
		configurable := supports && h.DeviceType != "cloud"
		h.Capabilities = hostCapabilities{Chat: supports, MemoryRead: h.Owned, Worker: supports, ManageCLI: configurable, ProbeAgents: configurable, ConfigureAgents: configurable, ConfigureChat: configurable || h.ManagedModels}
		out[h.NodeID] = h
	}
	must(rows.Err())
	return out
}
func (a *app) markHostReady(ctx context.Context, t *sql.Tx, p actor, node string) {
	h := a.hosts(ctx, t, p, node)[node]
	if h == nil {
		return
	}
	if h.Online {
		a.reconcileDefaults(ctx, t, p, h)
	}
	if !h.ConfiguredAt.IsZero() || !h.project().Ready {
		return
	}
	exec(ctx, t, `UPDATE agent_nodes SET host_configured_at=clock_timestamp() WHERE user_id=$1 AND id=$2 AND host_configured_at IS NULL`, p.UserID, node)
	exec(ctx, t, `UPDATE users SET first_host_ready_at=clock_timestamp() WHERE id=$1 AND first_host_ready_at IS NULL`, p.UserID)
}
func (r hostRoster) onboarding(ctx context.Context, q querier, p actor) onboarding {
	var ever, complete bool
	var first, session string
	must(q.QueryRowContext(ctx, `SELECT first_host_ready_at IS NOT NULL,onboarding_complete OR EXISTS(SELECT FROM bots WHERE user_id=u.id AND deleted_at IS NULL),coalesce(b.id,''),coalesce((SELECT m.session_id FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE m.id=$2 AND s.user_id=u.id AND s.bot_id=b.id AND s.deleting_at IS NULL),'') FROM users u LEFT JOIN LATERAL (SELECT id FROM bots WHERE user_id=u.id AND deleted_at IS NULL ORDER BY (kind='secretary') DESC,id LIMIT 1) b ON true WHERE u.id=$1`, p.UserID, welcomeMessageID(p.UserID)).Scan(&ever, &complete, &first, &session))
	var all []hostFacts
	for _, h := range r {
		all = append(all, h.hostFacts)
	}
	o := projectOnboarding(true, ever, first, session, all)
	// Dismissing the guide before any host is ready must not fabricate a
	// completed host setup (legacy clients validate complete => ever_configured).
	if complete && ever {
		o.Stage = "complete"
		o.CanCreateFirst = false
	}
	return o
}
func (r hostRoster) node(row map[string]json.RawMessage) {
	var node string
	must(json.Unmarshal(row["node_id"], &node))
	h := r[node]
	if h == nil {
		h = &hostSnapshot{ids: []string{}}
	} else {
		row["online"] = mustJSON(h.Online)
	}
	var fields map[string]json.RawMessage
	must(json.Unmarshal(mustJSON(h.project()), &fields))
	for k, v := range fields {
		row[k] = v
	}
	row["host_protocol"] = mustJSON(h.Protocol)
	row["host_bot_ids"] = mustJSON(h.ids)
	row["is_cloud_pc"] = mustJSON(h.DeviceType == "cloud" && h.TrustedCloud)
	configured := h.TrustedCloud || h.DefaultChatModel != nil && h.DefaultWorkerModel != nil
	row["has_configured_agent"] = mustJSON(configured)
	row["ready_for_bots"] = mustJSON(h.readyForBots())
	if h.WorkerSelectionRequired {
		row["worker_selection_required"] = mustJSON(true)
	}
	if !configured && h.Owned {
		row["agent_status"] = mustJSON("no_configured_agent")
	}
	row["default_chat_model"] = mustJSON(publicModel(h.DefaultChatModel))
	row["default_worker_model"] = mustJSON(publicModel(h.DefaultWorkerModel))
	row["effective_chat_model"] = nil
	row["effective_worker_model"] = nil
	if h.DefaultChatModel != nil && h.supports(*h.DefaultChatModel, true) {
		row["effective_chat_model"] = mustJSON(h.effectiveModel(h.DefaultChatModel, ""))
	}
	if h.DefaultWorkerModel != nil && h.supports(*h.DefaultWorkerModel, false) {
		row["effective_worker_model"] = mustJSON(h.effectiveModel(h.DefaultWorkerModel, ""))
	}
	row["model_catalog"] = mustJSON(h.catalog())
	if h.ManagedModels {
		row["managed_models"] = mustJSON(true)
		delete(row, "agents")
		delete(row, "engines")
		delete(row, "agent_probes")
		delete(row, "default_worker_engine")
	}
	c := h.Capabilities
	caps := map[string]bool{"chat": c.Chat, "worker": c.Worker, "memory_read": c.MemoryRead, "manage_cli": c.ManageCLI, "configure_chat": c.ConfigureChat, "probe_agents": c.ProbeAgents, "configure_agents": c.ConfigureAgents, "move": false}
	if c.ConfigureAgents && h.conn != nil && h.conn.registerModels {
		caps["register_models"] = true
	}
	row["capabilities"] = mustJSON(caps)
}
func (h *hostSnapshot) storage(bot string, epoch int64) string {
	if h != nil && h.Paused {
		return devicePausedCode
	}
	if h == nil || !h.Online {
		return "host_offline"
	}
	for _, b := range h.state.Bots {
		if b.ID == bot && b.HostEpoch == epoch {
			if b.State == "ready" || b.State == "storage_unavailable" {
				return b.State
			}
		}
	}
	return "host_initializing"
}

type hostChat struct {
	protocol.ModelSelection
	Source string `json:"source,omitempty"`
}

func (h *hostSnapshot) effective(c hostChat) (hostChat, string) {
	if !h.RuntimeReady {
		return c, "host_initializing"
	}
	c.Source = "bot"
	if c.Engine == "" && c.Provider == "" {
		c.Source = "host_default"
		if h.ManagedModels {
			c.Source = "platform"
		} else if h.DefaultChatModel != nil {
			c.ModelSelection = *h.DefaultChatModel
		}
	}
	if c.Provider != "" {
		c.Speed = protocol.ModelSpeed(c.Speed)
		if c.Speed != "standard" && c.Speed != "fast" {
			return c, "model_unavailable"
		}
	}
	if h.ManagedModels && h.TrustedCloud {
		if !h.ManagedReady {
			return c, "model_unavailable"
		}
		c.Engine = protocol.ManagedEngine
		return c, "ready"
	}
	if c.Provider != "" {
		if !h.supports(c.ModelSelection, true) {
			return c, "model_unavailable"
		}
		return c, "ready"
	}
	if c.Engine == "" {
		d := h.project().DefaultChatEngine
		if d == nil {
			return c, "agent_unavailable"
		}
		c.Engine = *d
	}
	for _, v := range h.Agents {
		if v.Engine != c.Engine || !v.Enabled || !h.usable(v) {
			continue
		}
		if h.TrustedCloud {
			return c, "ready"
		}
		for _, p := range h.Probes {
			if p.Engine != v.Engine {
				continue
			}
			c.Model = firstConfigured(c.Model, v.Model, p.DefaultModel)
			c.Thinking = firstConfigured(c.Thinking, v.Thinking)
			if c.Model == "" && c.Thinking == "" {
				return c, "ready"
			}
			var match *protocol.AgentModelCapability
			for i := range p.Models {
				m := &p.Models[i]
				if m.ID != c.Model || m.Engine != "" && !m.SupportsChat {
					continue
				}
				if match != nil {
					return c, "model_unavailable"
				}
				match = m
			}
			if match == nil || !match.Matches("", c.Model, c.Thinking, c.Speed) {
				return c, "model_unavailable"
			}
			if match.Provider != "" {
				c.Provider, c.Model = match.Provider, match.Model
			}
			return c, "ready"
		}
	}
	return c, "agent_unavailable"
}
func (r hostRoster) decorate(b map[string]any) {
	node, _ := b["host_node_id"].(string)
	if node == "" {
		return
	}
	h := r[node]
	epoch := int64(b["host_epoch"].(float64))
	s := h.storage(b["id"].(string), epoch)
	c := hostChat{ModelSelection: protocol.ModelSelection{Engine: b["chat_engine"].(string), Provider: b["chat_provider"].(string), Model: b["chat_model"].(string), Thinking: b["chat_thinking"].(string), Speed: protocol.ModelSpeed(b["chat_speed"].(string))}}
	b["chat_model"] = nil
	if c.Provider != "" {
		b["chat_speed"] = c.Speed
		b["chat_model"] = c.ModelSelection
	}
	if c.Engine != "" {
		b["chat"] = c
	}
	b["effective_chat"] = nil
	if h != nil && !h.ManagedModels && h.DefaultChatModel != nil && c.Provider == "" && c.Engine == "" && h.supports(*h.DefaultChatModel, true) {
		b["inherited"] = true
		b["effective_chat_model"] = h.effectiveModel(h.DefaultChatModel, "device")
	}
	if s == "ready" {
		var effective hostChat
		effective, s = h.effective(c)
		// The managed service, not Core, resolves the actual model. Legacy chat fields require an engine.
		if s == "ready" && !h.ManagedModels {
			b["effective_chat"] = effective
			b["inherited"] = effective.Source == "host_default"
			b["effective_chat_model"] = h.effectiveModel(&effective.ModelSelection, effective.Source)
		}
	}
	if status, _ := b["setup_status"].(string); s == "ready" && status != "" && status != "ready" {
		s = "host_initializing"
	}
	// Existing clients validate a closed availability enum. The device row
	// carries the more specific reason, independently of the connection.
	if s == devicePausedCode {
		s = "agent_unavailable"
		if !h.Online {
			s = "host_offline"
		}
	}
	b["availability"], b["host_online"], b["online"] = s, h != nil && h.Online, s == "ready"
}
func (a *app) hostBot(ctx context.Context, q querier, p actor, bot string) map[string]any {
	var b map[string]any
	must(json.Unmarshal(one(ctx, q, botSelect+" AND x.id=$2 AND x.deleted_at IS NULL", p.UserID, bot), &b))
	node, _ := b["host_node_id"].(string)
	a.hosts(ctx, q, p, node).decorate(b)
	return b
}
func (a *app) patchHost(w http.ResponseWriter, r *http.Request, p actor, bot string, i input) {
	ctx := r.Context()
	a.requireOwner(r)
	var b map[string]any
	var resolved *protocol.ModelResolution
	raw, modern := i["chat_model"]
	if modern {
		require(i["chat"] == nil, 400, "duplicate chat selection")
	} else {
		raw = i["chat"]
	}
	// HostState and ModelResolved share an ordered socket. Never wait on it
	// under userLock: the preceding state frame may need the same lock.
	target := func(q querier, lock string) *hostSnapshot {
		var node, kind string
		var epoch int64
		err := q.QueryRowContext(ctx, `SELECT b.host_node_id,b.host_epoch,n.device_type FROM bots b
				JOIN agent_nodes n ON (n.user_id,n.id)=(b.user_id,b.host_node_id) WHERE b.user_id=$1 AND b.id=$2 AND b.deleted_at IS NULL `+lock, p.UserID, bot).Scan(&node, &epoch, &kind)
		require(err != sql.ErrNoRows, 404, "Pai not found")
		must(err)
		requireDeviceWork(ctx, q, p.UserID, node)
		h := a.hosts(ctx, q, p, node)[node]
		if kind == "cloud" && (!modern || h == nil || !h.ManagedModels) {
			panic(hostError{"HOST_MANAGED", node, false})
		}
		if h == nil || !h.Online {
			panic(hostError{"PAI_HOST_OFFLINE", node, false})
		}
		require(h.Capabilities.ConfigureChat, 403, "host configuration denied")
		e, v := r.Header.Get("X-Pai-Host-Epoch"), r.Header.Get("X-Pai-Host-Revision")
		if e == "" || v == "" {
			panic(hostError{"INVALID_INPUT", node, false})
		}
		if e != strconv.FormatInt(epoch, 10) || v != h.project().Revision {
			panic(hostError{"HOST_CHANGED", node, false})
		}
		return h
	}
	var choice hostChat
	var h *hostSnapshot
	if raw != nil {
		h = target(a.db, "")
		node := h.NodeID

		if string(raw) != "null" {
			if modern {
				choice.ModelSelection = *parseSelection(raw, h.ManagedModels)
				require(choice.Permission == "", 400, "invalid chat selection")
				h.nativeModel(&choice.ModelSelection)
			} else {
				var fields input
				mustInput := json.Unmarshal(raw, &fields) == nil && json.Unmarshal(raw, &choice) == nil && choice.Engine != ""
				for k, v := range fields {
					mustInput = mustInput && (k == "engine" || k == "model" || k == "thinking") && string(v) != "null"
				}
				if !mustInput {
					panic(hostError{"INVALID_INPUT", node, false})
				}
			}
			if _, s := h.effective(choice); s != "ready" {
				panic(hostError{hostCode(s), node, false})
			}
		}
		if h.ManagedModels {
			var override *protocol.ModelSelection
			if choice.Provider != "" {
				override = &choice.ModelSelection
			}
			resolved = h.conn.managedResolution(ctx, "chat", override)
			if override != nil && resolved == nil {
				panic(hostError{"HOST_MODEL_UNAVAILABLE", node, false})
			}
		}
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if h != nil {
			current := target(t, "FOR UPDATE OF b")
			if current.conn != h.conn || current.NodeID != h.NodeID {
				panic(hostError{"HOST_CHANGED", h.NodeID, false})
			}
			changed(ctx, t, `UPDATE bots SET chat_engine=$3,chat_model=$4,chat_thinking=$5,chat_provider=$6,chat_speed=$7 WHERE user_id=$1 AND id=$2 AND deleting_at IS NULL`, p.UserID, bot, choice.Engine, choice.Model, choice.Thinking, choice.Provider, choice.Speed)
			delete(i, "chat_model")
			delete(i, "chat")
		} else {
			require(a.botAccess(ctx, t, p, bot), 404, "Pai not found")
		}
		if len(i) > 0 {
			a.updateBotProfileTx(ctx, t, p, bot, i, "")
		}
		b = a.hostBot(ctx, t, p, bot)
	})
	if resolved != nil {
		b["inherited"] = resolved.Source != "bot"
		b["effective_chat_model"] = effectiveModel(*resolved)
	}
	a.invalidateHost(p, "", bot, "")
	a.syncHosts(p)
	jsonOut(w, 200, b)
}
func hostCode(s string) string {
	switch s {
	case devicePausedCode:
		return s
	case "ready":
		return ""
	case "host_initializing":
		return "HOST_INITIALIZING"
	case "storage_unavailable":
		return "HOST_STORAGE_UNAVAILABLE"
	case "agent_unavailable":
		return "HOST_AGENT_UNAVAILABLE"
	case "model_unavailable":
		return "HOST_MODEL_UNAVAILABLE"
	}
	return "PAI_HOST_OFFLINE"
}
