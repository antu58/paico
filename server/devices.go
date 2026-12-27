package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func deviceCapabilities(c *protocol.DeviceCapabilities, engines []string) protocol.DeviceCapabilities {
	if c == nil {
		return protocol.DeviceCapabilities{DeviceType: "server", SupportsAgents: len(engines) > 0, MCPCapabilities: json.RawMessage("[]")}
	}
	result := *c
	if result.DeviceType != "desktop" && result.DeviceType != "server" && result.DeviceType != "ios" && result.DeviceType != "android" {
		fail(400, "invalid device type")
	}
	if result.DeviceType == "ios" || result.DeviceType == "android" {
		require(!result.SupportsAgents && len(engines) == 0 && !result.SupportsTerminal && !result.SupportsRemoteDesktop, 400, "unsupported mobile device capabilities")
	}
	require(result.SupportsAgents || len(engines) == 0, 400, "agents disabled")
	if len(result.MCPCapabilities) == 0 {
		result.MCPCapabilities = json.RawMessage("[]")
	}
	var mcp []json.RawMessage
	require(len(result.MCPCapabilities) <= 32<<10 && strings.HasPrefix(strings.TrimSpace(string(result.MCPCapabilities)), "[") && json.Unmarshal(result.MCPCapabilities, &mcp) == nil, 400, "invalid MCP capabilities")
	return result
}

const nodeColumns = `user_id,id AS node_id,name,alias,accepting_work,online,last_seen,created_at,device_type,CASE WHEN device_type='cloud' THEN 'cloud' ELSE 'device' END AS kind,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities,metrics,default_worker_engine,agent_probes,os_version`

func (a *app) registerDevice(w http.ResponseWriter, r *http.Request) {
	p, i, ctx := who(r), readInput(w, r), r.Context()
	require(i["accepting_work"] == nil, 403, "device owner operation required")
	nid := i.str("node_id")
	name := required(i.str("name"))
	require(i["user_id"] == nil || i.str("user_id") == p.UserID, 403, "device owner mismatch")
	require(validNode.MatchString(nid) && nid != "cloud" && !strings.HasPrefix(nid, "browser-") && len(name) <= 128, 400, "invalid device registration")
	c := deviceCapabilities(&protocol.DeviceCapabilities{
		DeviceType: i.str("device_type"), SupportsAgents: i.yes("supports_agents"),
		SupportsFileTransfer: i.yes("supports_file_transfer"), SupportsTerminal: i.yes("supports_terminal"),
		SupportsRemoteDesktop: i.yes("supports_remote_desktop"), MCPCapabilities: i["mcp_capabilities"],
	}, nil)
	mobile := c.DeviceType == "ios" || c.DeviceType == "android"
	osVersion := protocol.CleanOSVersion(configString(i, "os_version"))
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		var owner, kind string
		var version int
		var wasOnline bool
		err := t.QueryRowContext(ctx, "SELECT owner_subject,device_type,host_protocol,online FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, nid).Scan(&owner, &kind, &version, &wasOnline)
		if err != sql.ErrNoRows {
			must(err)
			require(owner == p.Subject, 403, "device owner mismatch")
			require(kind == c.DeviceType, 409, "HOST_CHANGED: device type")
			if version != 0 {
				// Desktop preflight may read an existing host. Only its WS can update it.
				require(version == 1 && kind == "desktop" && i["host_protocol"] == nil, 409, "HOST_CHANGED: registered host")
				return
			}
		}
		exec(ctx, t, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities,online,os_version)
		 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
		 ON CONFLICT(user_id,id) DO UPDATE SET name=excluded.name,last_seen=now(),
		 device_type=excluded.device_type,supports_agents=excluded.supports_agents,supports_file_transfer=excluded.supports_file_transfer,
		 supports_terminal=excluded.supports_terminal,supports_remote_desktop=excluded.supports_remote_desktop,
		 mcp_capabilities=excluded.mcp_capabilities,online=excluded.online,
		 os_version=COALESCE(NULLIF(excluded.os_version,''),agent_nodes.os_version),
		 metrics=CASE WHEN excluded.device_type IN ('ios','android') THEN NULL ELSE agent_nodes.metrics END
		 WHERE agent_nodes.owner_subject=excluded.owner_subject AND (NOT agent_nodes.online OR agent_nodes.device_type IN ('ios','android'))`,
			p.UserID, nid, p.Subject, name, c.DeviceType, c.SupportsAgents, c.SupportsFileTransfer, c.SupportsTerminal, c.SupportsRemoteDesktop, string(c.MCPCapabilities), mobile, osVersion)
		require(exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, nid, p.Subject), 403, "device owner mismatch")
		// An active runner retains its connection and capabilities, but
		// authenticated device registration may refresh its OS metadata.
		if osVersion != "" {
			exec(ctx, t, "UPDATE agent_nodes SET os_version=$4 WHERE user_id=$1 AND id=$2 AND owner_subject=$3 AND os_version IS DISTINCT FROM $4", p.UserID, nid, p.Subject, osVersion)
		}
		exec(ctx, t, "DELETE FROM deleted_node_sessions WHERE user_id=$1 AND node_id=$2", p.UserID, nid)
		if mobile {
			if v := currentSeat(ctx); v != nil {
				require(bindSeat(ctx, t, v.AttemptID, nid, name, true), 409, "device login changed")
			}
			notifyDeviceJoined(ctx, t, p.UserID, nid)
			if !wasOnline {
				enqueueDeviceEvent(ctx, t, p.UserID, nid, "device.online")
			}
		}
	})
	jsonOut(w, 200, cleanTelemetryRow(one(ctx, a.db, "SELECT "+nodeColumns+" FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, nid, p.Subject), cleanNodeRow))
}

// Parse optional configuration as a string or explicit null (reset), not a
// loosely coerced value. Empty strings always mean inherit defaults.
func configString(i input, field string) string {
	raw, ok := i[field]
	if !ok || string(raw) == "null" {
		return ""
	}
	var value string
	require(json.Unmarshal(raw, &value) == nil, 400, "invalid "+field)
	if field == "engine" || field == "default_worker_engine" || field == "default_engine" {
		return strings.TrimSpace(value)
	}
	return strings.TrimSpace(value)
}

func validateWorkerModel(model string) {
	require(len(model) <= 512 && !strings.ContainsAny(model, "\x00\r\n"), 400, "invalid model")
}

func agentProbeFor(ctx context.Context, q querier, user, node, engine string) (protocol.AgentProbeStatus, bool, bool) {
	var raw []byte
	var online, supported bool
	must(q.QueryRowContext(ctx, "SELECT agent_probes,online,supports_agents FROM agent_nodes WHERE user_id=$1 AND id=$2", user, node).Scan(&raw, &online, &supported))
	var probes []protocol.AgentProbeStatus
	if json.Unmarshal(raw, &probes) == nil {
		for _, p := range probes {
			if p.Engine == engine {
				return cleanAgentProbe(p), online, supported
			}
		}
	}
	return protocol.AgentProbeStatus{}, online, supported
}

func requireAgentAvailable(ctx context.Context, q querier, user, node, engine string) {
	p, online, supported := agentProbeFor(ctx, q, user, node, engine)
	require(p.Found, 409, "AGENT_NOT_INSTALLED: 本机未检测到该 Agent")
	require(online && supported && p.Available, 409, "AGENT_UNAVAILABLE: 该 Agent 暂不可用")
}

func (a *app) agentThinkingAllowed(ctx context.Context, q querier, user, node, engine, model, thinking string) bool {
	if thinking == "" {
		return true
	}
	p, _, _ := agentProbeFor(ctx, q, user, node, engine)
	if model == "" {
		model = p.DefaultModel
	}
	for _, cap := range p.Models {
		if cap.ID == model && (len(cap.SupportedThinkingLevels) > 0 || engine == "agy" && protocol.AgyOrchestrator(model)) {
			return slices.Contains(cap.SupportedThinkingLevels, thinking)
		}
	}
	if engine == "agy" {
		family, level := protocol.AgyVariant(model)
		if protocol.AgyOrchestrator(model) || level != "" && slices.ContainsFunc(p.Models, func(m protocol.AgentModelCapability) bool { return m.ID == family }) {
			return false
		}
	}
	if node == "cloud" {
		return false
	}
	levels := protocol.AgentThinkingLevels(engine)
	return slices.Contains(levels, thinking)
}

func (a *app) validateAgentModel(node, engine, model string) {
	validateWorkerModel(model)
	if model == "" {
		return
	}
	require(protocol.ValidAgentModelID(model), 400, "invalid model")
}

var externalAgentNames = map[string]string{"codex": "Codex", "claude": "Claude Code", "agy": "Agy", "zcode": "ZCode", "gemini": "Gemini CLI", "copilot": "GitHub Copilot CLI", "cursor": "Cursor CLI", "kimi": "Kimi Code CLI", "pi-agent": "Pi Agent", "opencode": "OpenCode", "qwen": "Qwen Code"}

func validatedNodeAlias(raw json.RawMessage) string {
	var alias *string
	require(json.Unmarshal(raw, &alias) == nil && alias != nil, 400, "invalid device alias")
	require(!strings.ContainsFunc(*alias, func(r rune) bool {
		return unicode.IsControl(r) || r == '\u2028' || r == '\u2029'
	}), 400, "invalid device alias: control characters and line breaks are not allowed")
	value := strings.TrimSpace(*alias)
	require(utf8.RuneCountInString(value) <= 60, 400, "invalid device alias: maximum 60 characters")
	return value
}

func (a *app) updateNode(w http.ResponseWriter, r *http.Request) {
	p, ctx, node := who(r), r.Context(), r.PathValue("nodeId")
	require(validNode.MatchString(node) && !strings.HasPrefix(node, "browser-"), 400, "invalid device")
	i := readInput(w, r)
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.updateNodeTx(ctx, t, p, node, i)
	})
	if i["default_chat_model"] != nil {
		a.invalidateHost(p, node, "", "")
	}
	if exists(ctx, a.db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND host_protocol=1", p.UserID, node) {
		a.agents(w, r)
		return
	}
	jsonOut(w, 200, cleanTelemetryRow(one(ctx, a.db, "SELECT "+nodeColumns+" FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node), cleanNodeRow))
}

func ownedDeviceType(ctx context.Context, q querier, p actor, node string) string {
	var kind string
	err := q.QueryRowContext(ctx, "SELECT device_type FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, node, p.Subject).Scan(&kind)
	require(err != sql.ErrNoRows, 404, "device not found")
	must(err)
	return kind
}

// Caller holds account lock.
func (a *app) updateNodeTx(ctx context.Context, t *sql.Tx, p actor, node string, i input) {
	require(i["accepting_work"] == nil, 403, "device owner operation required")
	deviceType := ownedDeviceType(ctx, t, p, node)
	models := i["default_chat_model"] != nil || i["default_worker_model"] != nil
	if models || i["default_worker_engine"] != nil {
		requireDeviceWork(ctx, t, p.UserID, node)
		if models {
			a.updateModels(ctx, t, p, node, i)
		}
		defer a.markHostReady(ctx, t, p, node)
	}
	if i["default_worker_engine"] != nil {
		requireUnmanaged(deviceType, node)
	}
	if raw, ok := i["auto_update"]; ok { // Legacy preference: validate but never enable.
		require(string(raw) == "true" || string(raw) == "false", 400, "invalid update preference")
		require(a.owner(ctx, t, p), 403, "owner required")
		require(exists(ctx, t, `SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND device_type='desktop' AND metrics#>>'{node_update,self_update}'='true'`, p.UserID, node), 409, "remote update unsupported")
	}
	if raw, ok := i["alias"]; ok {
		alias := validatedNodeAlias(raw)
		exec(ctx, t, "UPDATE agent_nodes SET alias=$3 WHERE user_id=$1 AND id=$2 AND alias IS DISTINCT FROM $3", p.UserID, node, alias)
	}
	if _, ok := i["default_worker_engine"]; !ok {
		return
	}
	engine := configString(i, "default_worker_engine")
	if engine == "" {
		exec(ctx, t, "UPDATE agent_nodes SET default_worker_engine=NULL,default_worker_model=NULL WHERE user_id=$1 AND id=$2 AND default_worker_engine IS NOT NULL", p.UserID, node)
		return
	}
	require(validAgentKind(engine), 400, "invalid default execution agent")
	require(exists(ctx, t, `SELECT 1 FROM node_agents a JOIN agent_nodes n ON (a.user_id,a.node_id)=(n.user_id,n.id)
		WHERE a.user_id=$1 AND a.node_id=$2 AND a.engine=$3 AND a.enabled AND n.supports_agents`, p.UserID, node, engine), 400, "default execution agent must be registered and enabled")
	exec(ctx, t, "UPDATE agent_nodes SET default_worker_engine=$3,default_worker_model=NULL WHERE user_id=$1 AND id=$2 AND default_worker_engine IS DISTINCT FROM $3", p.UserID, node, engine)
}
func (a *app) agentReady(ctx context.Context, q querier, user, node, engine string, enabled bool) bool {
	if !enabled {
		return false
	}
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(user, node)]
	ready := n != nil && n.engines[engine]
	a.nodesMu.Unlock()
	if n == nil || n.expiresAt.Load() <= time.Now().UnixNano() {
		return false
	}
	if n.TrustedCloud {
		return engine == protocol.ManagedEngine && ready && exists(ctx, q, `SELECT FROM agent_nodes n
 WHERE n.user_id=$1 AND n.id=$2 AND n.connection_id=$3 AND n.online AND n.device_type='cloud' AND (n.managed_models OR EXISTS (SELECT FROM node_agents a WHERE a.user_id=n.user_id AND a.node_id=n.id AND a.engine='managed' AND a.enabled AND a.ready))`, user, node, n.generation)
	}
	if !allowedEngine[engine] {
		return false
	}
	// Personal device discovery is independent of the startup enable
	// switches. Read the latest probes in the caller's transaction, fenced
	// to the currently connected generation.
	return exists(ctx, q, `SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$3
		AND online AND supports_agents AND device_type IN ('desktop','server')
		AND (agent_probes @> jsonb_build_array(jsonb_build_object('engine',$4::text,'found',true,'available',true))
			OR agent_probes @> jsonb_build_array(jsonb_build_object('engine',$4::text,'found',true,'runnable',true)))`, user, node, n.generation, engine)
}

// Device capabilities are available only to the owning human principal.
func (a *app) requireDevice(ctx context.Context, p actor, node, capability string) {
	require(validNode.MatchString(node), 400, "invalid device")
	requireDeviceWork(ctx, a.db, p.UserID, node)
	require(exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3 AND (device_type<>'cloud' OR host_protocol=1 AND $4) AND "+capability, p.UserID, node, p.Subject, capability == "supports_file_transfer"), 403, "device capability unavailable")
}

func (a *app) nodeAgents(w http.ResponseWriter, r *http.Request) {
	p, ctx, node := who(r), r.Context(), r.PathValue("nodeId")
	require(validNode.MatchString(node), 404, "device not found")
	var deviceType string
	clean := func(row map[string]json.RawMessage) {
		var engine string
		_ = json.Unmarshal(row["engine"], &engine)
		if engine == "agy" {
			probe, _, _ := agentProbeFor(ctx, a.db, p.UserID, node, engine)
			normalizePreferenceRow(row, probe, "")
		}
		if !hardwareDevice(deviceType) {
			delete(row, "quota")
			return
		}
		cleanAgentRow(row, "user")
	}
	if r.Method == "GET" {
		deviceType = ownedDeviceType(ctx, a.db, p, node)
		jsonOut(w, 200, cleanTelemetryRows(many(ctx, a.db, `SELECT * FROM node_agents WHERE user_id=$1 AND node_id=$2 ORDER BY name,engine,id`, p.UserID, node), clean))
		return
	}
	key := r.PathValue("agentId")
	created := false
	if r.Method == "POST" {
		key = id()
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		deviceType = ownedDeviceType(ctx, t, p, node)
		requireUnmanaged(deviceType, node)
		safeID(key)
		defer a.markHostReady(ctx, t, p, node)
		if r.Method == "DELETE" {
			guardAgent(ctx, t, p.UserID, node, key, "")
			changed(ctx, t, "UPDATE node_agents SET enabled=false,ready=false,quota=NULL WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key)
			return
		}
		i := readInput(w, r)
		if v := i["command"]; v != nil {
			require(string(v) == `""` || string(v) == "null", 400, "agent command is not supported")
		}
		if r.Method == "POST" {
			engine := i.str("engine")
			require(validAgentKind(engine), 400, "invalid agent type")
			enabled := true
			if _, ok := i["enabled"]; ok {
				enabled = i.yes("enabled")
			}
			var existing, name, model, thinking string
			err := t.QueryRowContext(ctx, "SELECT id,name,model,thinking FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine=$3", p.UserID, node, engine).Scan(&existing, &name, &model, &thinking)
			if err == sql.ErrNoRows {
				created = true
				name = externalAgentNames[engine]
			} else {
				must(err)
				key = existing
			}
			if !enabled && !created {
				guardAgent(ctx, t, p.UserID, node, key, engine)
			}
			if enabled || created {
				requireAgentAvailable(ctx, t, p.UserID, node, engine)
			}
			if v := i.str("name"); v != "" {
				name = v
			}
			model, thinking = a.nodeAgentPreferences(ctx, t, p.UserID, node, engine, model, thinking, i)
			if created {
				exec(ctx, t, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready,model,thinking) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9)", p.UserID, node, key, engine, name, enabled, a.agentReady(ctx, t, p.UserID, node, engine, enabled), model, thinking)
			} else {
				exec(ctx, t, "UPDATE node_agents SET name=$4,enabled=$5,ready=$6,model=$7,thinking=$8,quota=CASE WHEN $5 THEN quota ELSE NULL END WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key, name, enabled, a.agentReady(ctx, t, p.UserID, node, engine, enabled), model, thinking)
			}
		} else {
			require(exists(ctx, t, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key), 404, "agent not found")
			var currentEngine, model, thinking string
			must(t.QueryRowContext(ctx, "SELECT engine,model,thinking FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key).Scan(&currentEngine, &model, &thinking))
			a.updateNodeAgentPreferencesTx(ctx, t, p, node, key, currentEngine, model, thinking, i)
			for _, f := range []string{"name", "engine", "enabled"} {
				if _, ok := i[f]; !ok {
					continue
				}
				var value any = i.raw(f)
				if f == "name" {
					value = required(i.str(f))
				}
				if f == "engine" {
					require(exists(ctx, t, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3 AND engine=$4", p.UserID, node, key, i.str(f)), 400, "Agent engine cannot be changed")
					exec(ctx, t, "UPDATE node_agents SET quota=NULL WHERE user_id=$1 AND node_id=$2 AND id=$3 AND engine<>$4", p.UserID, node, key, value)
				}
				if f == "enabled" {
					value = i.yes(f)
					if i.yes(f) {
						requireAgentAvailable(ctx, t, p.UserID, node, currentEngine)
					}
					if !i.yes(f) {
						guardAgent(ctx, t, p.UserID, node, key, currentEngine)
						exec(ctx, t, "UPDATE node_agents SET quota=NULL WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key)
					}
				}
				exec(ctx, t, "UPDATE node_agents SET "+f+"=$4 WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key, value)
			}
			var engine string
			var enabled bool
			must(t.QueryRowContext(ctx, "SELECT engine,enabled FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key).Scan(&engine, &enabled))
			exec(ctx, t, "UPDATE node_agents SET ready=$4 WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key, a.agentReady(ctx, t, p.UserID, node, engine, enabled))
		}
		if i["model"] != nil || i["thinking"] != nil {
			exec(ctx, t, `UPDATE agent_nodes n SET default_worker_model=NULL FROM node_agents a WHERE n.user_id=$1 AND n.id=$2 AND a.user_id=n.user_id AND a.node_id=n.id AND a.id=$3 AND a.engine=n.default_worker_engine AND NOT (n.default_worker_model ? 'permission')`, p.UserID, node, key)
		}
	})
	if exists(ctx, a.db, "SELECT FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3 AND engine='pi-agent'", p.UserID, node, key) {
		a.invalidateHost(p, node, "", "")
	}
	if r.Method == "DELETE" {
		w.WriteHeader(204)
		return
	}
	status := 200
	if created {
		status = 201
	}
	jsonOut(w, status, cleanTelemetryRow(one(ctx, a.db, "SELECT * FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key), clean))
}

// Caller holds account lock and cloud projection gate when required.
func (a *app) updateNodeAgentPreferencesTx(ctx context.Context, t *sql.Tx, p actor, node, key, currentEngine, model, thinking string, i input) {
	_, modelChanged := i["model"]
	_, thinkingChanged := i["thinking"]
	if modelChanged || thinkingChanged {
		model, thinking = a.nodeAgentPreferences(ctx, t, p.UserID, node, currentEngine, model, thinking, i)
		exec(ctx, t, "UPDATE node_agents SET model=$4,thinking=$5 WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key, model, thinking)
	}
}

// Only explicit ready probes from paired personal hardware qualify. A user's
// previous selection, including an explicit disable, always wins.
func registerReadyAgents(ctx context.Context, t *sql.Tx, user, node string, ready map[string]bool) {
	if node == "cloud" {
		return
	}
	for engine, available := range ready {
		if !available || !allowedEngine[engine] {
			continue
		}
		exec(ctx, t, `INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready)
        SELECT user_id,id,$3,$4,$5,true,true FROM agent_nodes WHERE user_id=$1 AND id=$2 AND online AND supports_agents AND device_type IN ('desktop','server')
        ON CONFLICT(user_id,node_id,engine) DO NOTHING`, user, node, id(), engine, externalAgentNames[engine])
	}
}

func (a *app) nodeAgentPreferences(ctx context.Context, q querier, user, node, engine, model, thinking string, i input) (string, string) {
	model, thinking = normalizeNodePreference(ctx, q, user, node, engine, model, thinking)
	_, modelChanged := i["model"]
	_, thinkingChanged := i["thinking"]
	if modelChanged {
		model = configString(i, "model")
		a.validateAgentModel(node, engine, model)
		if !thinkingChanged {
			if family, level := normalizeNodePreference(ctx, q, user, node, engine, model, ""); family != model {
				model, thinking = family, level
			}
		}
	}
	if thinkingChanged {
		thinking = configString(i, "thinking")
		validateThinking(thinking)
	}
	model, thinking = normalizeNodePreference(ctx, q, user, node, engine, model, thinking)
	if modelChanged && node == "cloud" && model != "" {
		probe, _, _ := agentProbeFor(ctx, q, user, node, engine)
		require(slices.ContainsFunc(probe.Models, func(cap protocol.AgentModelCapability) bool { return cap.ID == model }), 400, "model is not available on this cloud agent")
	}
	if thinkingChanged {
		require(a.agentThinkingAllowed(ctx, q, user, node, engine, model, thinking), 400, "thinking level is not supported by the model")
	} else if modelChanged && !a.agentThinkingAllowed(ctx, q, user, node, engine, model, thinking) {
		thinking = ""
	}
	return model, thinking
}
func validAgentKind(kind string) bool {
	return allowedEngine[kind]
}
func revokeDevice(ws *websocket.Conn) {
	_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "DEVICE_REVOKED"), time.Now().Add(time.Second))
}

func (a *app) deleteNode(w http.ResponseWriter, r *http.Request) {
	p, ctx, node := who(r), r.Context(), r.PathValue("nodeId")
	require(validNode.MatchString(node) && !strings.HasPrefix(node, "browser-"), 400, "invalid device")
	require(!exists(ctx, a.db, "SELECT 1 FROM workers WHERE user_id=$1 AND node_id=$2 AND status IN ('queued','running','waiting_user')", p.UserID, node), 409, "NODE_BUSY: 设备有活动任务")

	// Serialize deletion with WS registration, and close the old connection
	// only after the hard delete commits.
	a.registerMu.Lock()
	defer a.registerMu.Unlock()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		require(!exists(ctx, t, "SELECT 1 FROM workers WHERE user_id=$1 AND node_id=$2 AND status IN ('queued','running','waiting_user')", p.UserID, node), 409, "NODE_BUSY: 设备有活动任务")
		if exists(ctx, t, "SELECT FROM bots WHERE user_id=$1 AND host_node_id=$2", p.UserID, node) {
			panic(hostError{"HOST_IN_USE", node, false})
		}
		require(!a.nodeHasTransfers(p.UserID, node), 409, "NODE_BUSY: 设备有未完成传输")
		exec(ctx, t, "DELETE FROM workers WHERE user_id=$1 AND node_id=$2", p.UserID, node)
		exec(ctx, t, "UPDATE bots SET last_node_id=NULL,last_engine=NULL WHERE user_id=$1 AND last_node_id=$2", p.UserID, node)
		exec(ctx, t, `INSERT INTO deleted_node_sessions(user_id,node_id,expires_at)
			SELECT user_id,id,connection_expires_at FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_expires_at>now()
			ON CONFLICT(user_id,node_id) DO UPDATE SET expires_at=excluded.expires_at`, p.UserID, node)
		changed(ctx, t, "DELETE FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node)
	})
	a.nodesMu.Lock()
	key := nodeKey(p.UserID, node)
	old := a.nodes[key]
	delete(a.nodes, key)
	a.nodesMu.Unlock()
	if old != nil {
		old.closeSessions()
		revokeDevice(old.ws)
		_ = old.ws.Close()
	}
	w.WriteHeader(204)
}

// Materialize the existing 90-second mobile presence rule so that an idle
// device also produces a live offline transition without a client request.
func (a *app) expireMobileNodes() {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		_, _ = a.db.Exec(`WITH expired AS (
			UPDATE agent_nodes SET online=false WHERE online AND device_type IN ('ios','android') AND last_seen<=now()-interval '90 seconds'
			RETURNING user_id,id,device_type,name,alias,os_version,agent_probes
		) SELECT skiff_publish_domain_event(gen_random_uuid()::text,'device.offline',n.user_id,clock_timestamp(),
			jsonb_build_object('node_id',n.id,'device_type',n.device_type,'name',COALESCE(NULLIF(n.alias,''),n.name),'os_version',n.os_version,'discovered',` + discoveredEngines + `,'enabled','[]'::jsonb))
			FROM expired n;
			DELETE FROM deleted_node_sessions WHERE expires_at<=now()`)
	}
}
