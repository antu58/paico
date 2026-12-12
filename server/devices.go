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

	"github.com/antu58/skiff/packages/protocol"
	"github.com/lib/pq"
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

const nodeColumns = `user_id,id AS node_id,name,alias,online,last_seen,created_at,device_type,CASE WHEN id='cloud' THEN 'cloud' ELSE 'device' END AS kind,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities,metrics,default_worker_engine,agent_probes,os_version`

func cleanOSVersion(v string) string { return protocol.CleanOSVersion(v) }

func (a *app) registerDevice(w http.ResponseWriter, r *http.Request) {
	p, i, ctx := who(r), readInput(w, r), r.Context()
	nid := i.str("node_id")
	name := required(i.str("name"))
	require(validNode.MatchString(nid) && nid != "cloud" && !strings.HasPrefix(nid, "browser-") && len(name) <= 128, 400, "invalid device registration")
	c := deviceCapabilities(&protocol.DeviceCapabilities{
		DeviceType: i.str("device_type"), SupportsAgents: i.yes("supports_agents"),
		SupportsFileTransfer: i.yes("supports_file_transfer"), SupportsTerminal: i.yes("supports_terminal"),
		SupportsRemoteDesktop: i.yes("supports_remote_desktop"), MCPCapabilities: i["mcp_capabilities"],
	}, nil)
	mobile := c.DeviceType == "ios" || c.DeviceType == "android"
	osVersion := cleanOSVersion(configString(i, "os_version"))
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		wasOnline := exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND online", p.UserID, nid)
		exec(ctx, t, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities,online,allowed_repos,os_version)
		 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,'{}',$12)
		 ON CONFLICT(user_id,id) DO UPDATE SET name=excluded.name,last_seen=now(),
		 device_type=excluded.device_type,supports_agents=excluded.supports_agents,supports_file_transfer=excluded.supports_file_transfer,
		 supports_terminal=excluded.supports_terminal,supports_remote_desktop=excluded.supports_remote_desktop,
		 mcp_capabilities=excluded.mcp_capabilities,online=excluded.online,
		 allowed_repos='{}',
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
		if c.DeviceType == "desktop" {
			a.ensureDesktopAgent(ctx, t, p.UserID, nid, a.agentReady(ctx, t, p.UserID, nid, "pi", true))
		}
		if mobile {
			notifyDeviceJoined(ctx, t, p.UserID, nid)
			if !wasOnline {
				enqueueDeviceEvent(ctx, t, p.UserID, nid, "device.online")
			}
		}
	})
	jsonOut(w, 200, cleanTelemetryRow(one(ctx, a.db, "SELECT "+nodeColumns+" FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, nid, p.Subject), cleanNodeRow))
}

// Only an authenticated connected runner advertising the built-in adapter,
// together with a configured managed model catalog, establishes readiness.
func (a *app) ensureDesktopAgent(ctx context.Context, q querier, user, node string, ready bool) {
	status := "unauthenticated"
	if ready {
		status = "authenticated"
	}
	exec(ctx, q, `INSERT INTO node_agents(user_id,node_id,id,engine,name,is_builtin,auth_status,ready)
	VALUES($1,$2,md5($1||':'||$2||':pi'),'pi','默认',true,$3,$4)
	ON CONFLICT(user_id,node_id,engine) DO UPDATE SET auth_status=excluded.auth_status,ready=node_agents.enabled AND excluded.ready`, user, node, status, ready)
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
		return protocol.CanonicalEngine(strings.TrimSpace(value))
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
	if engine == "pi" {
		proxy := a.llmSnapshot()
		if proxy == nil || len(proxy.models) == 0 {
			return true
		}
		if model == "" {
			model = proxy.list.DefaultModel
		}
		if m, ok := proxy.models[model]; ok && len(m.SupportedThinkingLevels) > 0 {
			return slices.Contains(m.SupportedThinkingLevels, thinking)
		}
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
	return len(levels) == 0 || slices.Contains(levels, thinking)
}

func (a *app) validateAgentModel(node, engine, model string) {
	validateWorkerModel(model)
	if model == "" {
		return
	}
	if engine == "pi" {
		require(a.llmManagedModel(model), 400, "model is not available in the managed catalog")
	} else {
		require(protocol.ValidAgentModelID(model), 400, "invalid model")
	}
}

var externalAgentNames = map[string]string{"codex": "Codex", "claude": "Claude Code", "agy": "Agy", "pi": "Pi", "zcode": "ZCode", "gemini": "Gemini CLI"}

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
	if node == "cloud" {
		a.cloudAgentSyncMu.RLock()
		defer a.cloudAgentSyncMu.RUnlock()
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.updateNodeTx(ctx, t, p, node, i)
	})
	jsonOut(w, 200, cleanTelemetryRow(one(ctx, a.db, "SELECT "+nodeColumns+" FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node), func(row map[string]json.RawMessage) {
		cleanNodeRow(row)
		cleanCloudNodeRow(row, a.cloudAgentSnapshot())
		a.projectSelection(ctx, a.db, p.UserID, row)
	}))
}

// Caller holds account lock and cloud projection gate when required.
func (a *app) updateNodeTx(ctx context.Context, t *sql.Tx, p actor, node string, i input) {
	require(exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3", p.UserID, node, p.Subject), 404, "device not found")
	if raw, ok := i["alias"]; ok {
		alias := validatedNodeAlias(raw)
		exec(ctx, t, "UPDATE agent_nodes SET alias=$3 WHERE user_id=$1 AND id=$2 AND alias IS DISTINCT FROM $3", p.UserID, node, alias)
	}
	if _, ok := i["default_worker_engine"]; !ok {
		return
	}
	require(node != "cloud" || a.cloudPolicy.Load() == nil, 409, "请在云电脑模型设置中修改")
	engine := configString(i, "default_worker_engine")
	if node == "cloud" && engine == "pi" {
		require(a.cloudAgentSnapshot().builtinOpen(), 409, cloudWorkerBuiltinClosed)
	}
	if engine == "" || (node == "cloud" && engine == "pi") {
		exec(ctx, t, "UPDATE agent_nodes SET default_worker_engine=NULL WHERE user_id=$1 AND id=$2 AND default_worker_engine IS NOT NULL", p.UserID, node)
		return
	}
	require(validAgentKind(engine) || engine == "pi", 400, "invalid default execution agent")
	if node == "cloud" {
		require(a.cloudAgentSnapshot().enabled[engine] && exists(ctx, t, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='cloud' AND engine=$2 AND enabled AND ready", p.UserID, engine), 400, "default execution agent must be available")
	}
	require(exists(ctx, t, `SELECT 1 FROM node_agents a JOIN agent_nodes n ON (a.user_id,a.node_id)=(n.user_id,n.id)
		WHERE a.user_id=$1 AND a.node_id=$2 AND a.engine=$3 AND a.enabled AND n.supports_agents`, p.UserID, node, engine), 400, "default execution agent must be registered and enabled")
	exec(ctx, t, "UPDATE agent_nodes SET default_worker_engine=$3 WHERE user_id=$1 AND id=$2 AND default_worker_engine IS DISTINCT FROM $3", p.UserID, node, engine)
}
func (a *app) agentReady(ctx context.Context, q querier, user, node, engine string, enabled bool) bool {
	if !enabled || (engine == "pi" && !a.llmReady()) {
		return false
	}
	if node == "cloud" {
		s := a.cloudAgentSnapshot()
		if (engine == "pi" && !s.builtinOpen()) || (engine != "pi" && !s.enabled[engine]) {
			return false
		}
	}
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(user, node)]
	reported := n != nil && n.engines[engine]
	a.nodesMu.Unlock()
	if node == "cloud" || engine == "pi" {
		return reported
	}
	if n == nil || !allowedEngine[engine] || n.expiresAt.Load() <= time.Now().UnixNano() {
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
	require(validNode.MatchString(node) && node != "cloud", 400, "invalid device")
	require(exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3 AND "+capability, p.UserID, node, p.Subject), 403, "device capability unavailable")
}

func (a *app) nodeAgents(w http.ResponseWriter, r *http.Request) {
	p, ctx, node := who(r), r.Context(), r.PathValue("nodeId")
	if node == "cloud" {
		if a.cloudPolicy.Load() != nil {
			require(r.Method == "GET", 409, "请在云电脑模型设置中修改")
			row := map[string]json.RawMessage{"node_id": jsonString("cloud"), "online": mustJSON(exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='cloud' AND online", p.UserID))}
			a.projectSelection(ctx, a.db, p.UserID, row)
			jsonOut(w, 200, row["agents"])
			return
		}
		require(r.Method == "GET" || r.Method == "PATCH", 409, cloudAgentManaged)
		a.cloudAgentSyncMu.RLock()
		defer a.cloudAgentSyncMu.RUnlock()
	}
	require(validNode.MatchString(node) && exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node), 404, "device not found")
	var deviceType string
	must(a.db.QueryRowContext(ctx, "SELECT device_type FROM agent_nodes WHERE user_id=$1 AND id=$2", p.UserID, node).Scan(&deviceType))
	clean := func(row map[string]json.RawMessage) {
		if node == "cloud" {
			cloudAgentCapabilities(row)
		}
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
		scope := "user"
		if node == "cloud" {
			scope = "shared"
		}
		cleanAgentRow(row, scope)
	}
	if r.Method == "GET" {
		snapshot := a.cloudAgentSnapshot()
		jsonOut(w, 200, cleanTelemetryRows(many(ctx, a.db, `SELECT * FROM node_agents WHERE user_id=$1 AND node_id=$2
		 AND ($2<>'cloud' OR (is_builtin AND $4) OR (enabled AND ready AND engine=ANY($3::text[])))
		 ORDER BY CASE WHEN $2='cloud' THEN is_builtin END DESC,name,engine,id`, p.UserID, node, pq.Array(snapshot.activeEngines()), snapshot.builtinOpen()), clean))
		return
	}
	key := r.PathValue("agentId")
	created := false
	if r.Method == "POST" {
		key = id()
	} else {
		safeID(key)
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if r.Method == "DELETE" {
			require(!exists(ctx, t, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3 AND is_builtin", p.UserID, node, key), 409, "BUILTIN_AGENT_PROTECTED: 内置 Agent 不可删除")
			changed(ctx, t, "DELETE FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key)
			return
		}
		i := readInput(w, r)
		if r.Method == "POST" {
			engine := protocol.CanonicalEngine(i.str("engine"))
			require(validAgentKind(engine), 400, "invalid agent type")
			enabled := true
			if _, ok := i["enabled"]; ok {
				enabled = i.yes("enabled")
			}
			var existing, name, model, thinking string
			var protected bool
			err := t.QueryRowContext(ctx, "SELECT id,name,model,thinking,is_builtin FROM node_agents WHERE user_id=$1 AND node_id=$2 AND engine=$3", p.UserID, node, engine).Scan(&existing, &name, &model, &thinking, &protected)
			if err == sql.ErrNoRows {
				created = true
				name = externalAgentNames[engine]
			} else {
				must(err)
				key = existing
				require(!protected, 409, "BUILTIN_AGENT_PROTECTED: 内置 Agent 不可停用")
			}
			if enabled || created {
				requireAgentAvailable(ctx, t, p.UserID, node, engine)
			}
			if v := i.str("name"); v != "" {
				name = v
			}
			model, thinking = a.nodeAgentPreferences(ctx, t, p.UserID, node, engine, model, thinking, i)
			if created {
				exec(ctx, t, "INSERT INTO node_agents(user_id,node_id,id,engine,name,command,enabled,ready,model,thinking) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)", p.UserID, node, key, engine, name, i.raw("command"), enabled, a.agentReady(ctx, t, p.UserID, node, engine, enabled), model, thinking)
			} else {
				exec(ctx, t, "UPDATE node_agents SET name=$4,enabled=$5,ready=$6,model=$7,thinking=$8,quota=CASE WHEN $5 THEN quota ELSE NULL END WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key, name, enabled, a.agentReady(ctx, t, p.UserID, node, engine, enabled), model, thinking)
			}
		} else {
			if node == "cloud" {
				for f := range i {
					require(f == "model" || f == "thinking", 409, cloudAgentManaged)
				}
			}
			require(exists(ctx, t, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key), 404, "agent not found")
			protected := exists(ctx, t, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3 AND is_builtin", p.UserID, node, key)
			if protected {
				for f := range i {
					require(f == "model" || f == "thinking", 409, "BUILTIN_AGENT_PROTECTED: 内置 Agent 仅可配置模型和思考强度")
				}
			}
			var currentEngine, model, thinking string
			must(t.QueryRowContext(ctx, "SELECT engine,model,thinking FROM node_agents WHERE user_id=$1 AND node_id=$2 AND id=$3", p.UserID, node, key).Scan(&currentEngine, &model, &thinking))
			if node == "cloud" && currentEngine == "pi" {
				require(a.cloudAgentSnapshot().builtinOpen(), 409, cloudWorkerBuiltinClosed)
			}
			if node == "cloud" && currentEngine != "pi" {
				require(a.cloudAgentSnapshot().enabled[currentEngine] && exists(ctx, t, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='cloud' AND id=$2 AND enabled AND ready", p.UserID, key), 409, cloudAgentUnavailable)
			}
			a.updateNodeAgentPreferencesTx(ctx, t, p, node, key, currentEngine, model, thinking, i)
			for _, f := range []string{"name", "engine", "command", "enabled"} {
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
	})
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
	if modelChanged && node == "cloud" && engine != "pi" && model != "" {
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
	return kind == "pi" || kind == "codex" || kind == "claude" || kind == "agy" || kind == "zcode" || kind == "gemini"
}
func (a *app) deleteNode(w http.ResponseWriter, r *http.Request) {
	p, ctx, node := who(r), r.Context(), r.PathValue("nodeId")
	require(validNode.MatchString(node) && node != "cloud" && !strings.HasPrefix(node, "browser-"), 409, "CLOUD_NODE_PROTECTED: 云电脑不可删除")
	require(!exists(ctx, a.db, "SELECT 1 FROM workers WHERE user_id=$1 AND node_id=$2 AND status IN ('queued','running','waiting_user')", p.UserID, node), 409, "NODE_BUSY: 设备有活动任务")
	defer a.quotaWriteLock(ctx, p.UserID)()
	// Serialize deletion with WS registration, and close the old connection
	// only after the hard delete commits.
	a.registerMu.Lock()
	defer a.registerMu.Unlock()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		require(!exists(ctx, t, "SELECT 1 FROM workers WHERE user_id=$1 AND node_id=$2 AND status IN ('queued','running','waiting_user')", p.UserID, node), 409, "NODE_BUSY: 设备有活动任务")
		require(!a.nodeHasTransfers(p.UserID, node), 409, "NODE_BUSY: 设备有未完成传输")
		exec(ctx, t, "DELETE FROM workers WHERE user_id=$1 AND node_id=$2", p.UserID, node)
		exec(ctx, t, `UPDATE bots b SET default_node_id=NULL,default_engine='' WHERE b.user_id=$1 AND b.default_node_id=$2`, p.UserID, node)
		// Rebuild the preference projection before removing the registration.
		// This also removes legacy appended entries for the deleted node.
		a.removeNodePreferences(ctx, t, p.UserID, node)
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
			RETURNING user_id,id,device_type,name,alias,os_version,detected_engines
		) SELECT skiff_publish_domain_event(gen_random_uuid()::text,'device.offline',n.user_id,clock_timestamp(),
			jsonb_build_object('node_id',n.id,'device_type',n.device_type,'name',COALESCE(NULLIF(n.alias,''),n.name),'os_version',n.os_version,'discovered',n.detected_engines,'enabled','[]'::jsonb))
			FROM expired n;
			DELETE FROM deleted_node_sessions WHERE expires_at<=now()`)
	}
}
