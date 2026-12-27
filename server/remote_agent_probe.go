package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"slices"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const agentProbeTimeout = 15 * time.Second

type agentProbePending struct {
	kind     string
	ctx      context.Context
	replies  chan protocol.Message
	received bool
}

func (a *app) personalAgentNode(r *http.Request) *nodeConn {
	a.requireOwner(r)
	p, ctx, node := who(r), r.Context(), r.PathValue("nodeId")
	require(validNode.MatchString(node), 404, "device not found")
	var owner, generation, deviceType string
	var online, supported bool
	err := a.db.QueryRowContext(ctx, `SELECT owner_subject,COALESCE(connection_id,''),device_type,online,supports_agents
		FROM agent_nodes WHERE user_id=$1 AND id=$2`, p.UserID, node).Scan(&owner, &generation, &deviceType, &online, &supported)
	require(!errors.Is(err, sql.ErrNoRows), 404, "device not found")
	must(err)
	require(owner == p.Subject, 403, "device owner mismatch")
	requireUnmanaged(deviceType, node)
	require(supported && (deviceType == "desktop" || deviceType == "server"), 409, "AGENT_PROBE_UNAVAILABLE: 该设备不支持 Agent")
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, node)]
	a.nodesMu.Unlock()
	require(online && n != nil && n.generation == generation && n.expiresAt.Load() > time.Now().UnixNano(), 409, "AGENT_PROBE_OFFLINE: 设备离线")
	return n
}

func (a *app) manageNodeCLI(w http.ResponseWriter, r *http.Request) {
	n := a.personalAgentNode(r)
	require(n.managedCLISupported, 409, "CLI_UNSUPPORTED: 请更新电脑端")
	p, ctx, node, tool := who(r), r.Context(), r.PathValue("nodeId"), r.PathValue("tool")
	require(protocol.ManagedCLI(tool) && r.URL.RawQuery == "", 400, "invalid CLI")
	w.Header().Set("Cache-Control", "no-store")
	if r.Method == "GET" {
		probe, _, _ := agentProbeFor(ctx, a.db, p.UserID, node, tool)
		require(probe.Managed, 409, "CLI_UNSUPPORTED")
		jsonOut(w, 200, probe)
		return
	}
	i := readInputLimit(w, r, 256)
	action := configString(i, "action")
	require(len(i) == 1 && protocol.CLIAction(action), 400, "invalid CLI action")
	if action == "uninstall" || action == "logout" {
		require(!exists(ctx, a.db, "SELECT 1 FROM workers WHERE user_id=$1 AND node_id=$2 AND engine=$3 AND status IN "+collaborationActive, p.UserID, node, tool), 409, "ACTIVE_WORKERS_EXIST: 该智能体仍有任务正在执行")
		if action == "logout" {
			probe, _, _ := agentProbeFor(ctx, a.db, p.UserID, node, tool)
			require(probe.Managed && probe.Available, 409, "CLI_UNAVAILABLE")
		} else if n.host == nil {
			require(!exists(ctx, a.db, "SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND (default_worker_engine=$3 OR default_chat_model->>'engine'=$3)", p.UserID, node, tool), 409, "CLI_DEFAULT: 请先更改默认智能体")
		} else {
			tx(ctx, a.db, func(t *sql.Tx) { userLock(ctx, t, p.UserID); guardAgent(ctx, t, p.UserID, node, "", tool) })
		}
	}
	m := n.deviceRPC(ctx, protocol.Message{Type: protocol.ManageCLI, Tool: tool, Status: action}, 5*time.Second, "CLI")
	require(m.Error != "busy", 409, "CLI_BUSY: 正在处理该工具")
	require(m.Error == "", 409, "CLI_UNAVAILABLE: 设备暂不支持此操作")
	jsonOut(w, 202, map[string]string{"action": action})
}

// Register preferences only after a fresh, owner-bound local scan. The
// device never accepts endpoints, credentials or client-supplied capabilities.
func (a *app) registerNodeModel(w http.ResponseWriter, r *http.Request) {
	p, ctx, node := who(r), r.Context(), r.PathValue("nodeId")
	reject := func(code string) { panic(hostError{code, node, false}) }
	if !a.owner(ctx, a.db, p) {
		reject("HOST_FORBIDDEN")
	}
	h := a.hosts(ctx, a.db, p, node)[node]
	if h == nil {
		reject("HOST_NOT_FOUND")
	}
	if !h.Owned {
		reject("HOST_FORBIDDEN")
	}
	if h.DeviceType == "cloud" {
		reject("HOST_MANAGED")
	}
	if !h.Capabilities.ConfigureAgents || !hardwareDevice(h.DeviceType) {
		reject("HOST_FORBIDDEN")
	}
	if !h.Online {
		reject("PAI_HOST_OFFLINE")
	}
	if !h.conn.registerModels {
		reject("HOST_MODEL_UNSUPPORTED")
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 4096))
	var i input
	var v protocol.ModelRegistration
	if err != nil || json.Unmarshal(raw, &i) != nil || i == nil {
		reject("INVALID_INPUT")
	}
	for k, val := range i {
		if !slices.Contains([]string{"engine", "provider", "provider_name", "model", "thinking", "speed"}, k) || string(val) == "null" {
			reject("INVALID_INPUT")
		}
	}
	if json.Unmarshal(raw, &v) != nil || !validAgentKind(v.Engine) || !protocol.ValidProvider(v.Provider) || !protocol.ValidAgentModelID(v.Model) || !protocol.PublicLabel(v.ProviderName) {
		reject("INVALID_INPUT")
	}
	if !slices.ContainsFunc(h.Agents, func(a hostAgent) bool { return a.Engine == v.Engine && a.Enabled && a.Authorized }) {
		reject("HOST_MODEL_UNAVAILABLE")
	}
	v.Speed = protocol.ModelSpeed(v.Speed)
	if v.Speed != "standard" && v.Speed != "fast" {
		reject("INVALID_INPUT")
	}
	reply := h.conn.deviceRPC(ctx, protocol.Message{Type: protocol.ProbeAgentsRequest, Payload: mustJSON(v)}, agentProbeTimeout, "AGENT_PROBE")
	if reply.Error == "" {
		if now := a.hosts(ctx, a.db, p, node)[node]; now != nil && now.conn == h.conn {
			for _, m := range now.catalog() {
				if m.Accepts(v) && m.ProviderLabel == v.ProviderName && (v.Speed == "" || v.Speed == m.Speed) && (v.Thinking == "" || v.Thinking == m.Thinking) {
					jsonOut(w, 200, m)
					return
				}
			}
		}
	}
	reject("HOST_MODEL_UNAVAILABLE")
}

func (a *app) probeNodeAgents(w http.ResponseWriter, r *http.Request) {
	n := a.personalAgentNode(r)
	ctx, node := r.Context(), r.PathValue("nodeId")
	require(n.probeAgentsSupported, 409, "AGENT_PROBE_UNSUPPORTED: 设备当前版本暂不支持远程扫描")

	m := n.deviceRPC(ctx, protocol.Message{Type: protocol.ProbeAgentsRequest}, agentProbeTimeout, "AGENT_PROBE")
	switch m.Error {
	case protocol.AgentProbeBusy:
		fail(409, "AGENT_PROBE_BUSY: 正在扫描，请稍后重试")
	case protocol.AgentProbeTimeout:
		fail(504, "AGENT_PROBE_TIMEOUT: 设备未及时返回扫描结果")
	case "AGENT_PROBE_OFFLINE":
		fail(409, "AGENT_PROBE_OFFLINE: 设备连接已变更")
	case "":
	default:
		fail(502, "AGENT_PROBE_UNAVAILABLE: 未能获取设备扫描结果")
	}
	require(m.AgentProbes != nil, 502, "AGENT_PROBE_UNAVAILABLE: 设备返回无效扫描结果")
	jsonOut(w, 200, map[string]any{"node_id": node, "agent_probes": *m.AgentProbes, "tools": protocol.PublicTools(m.Tools, true)})
}

// Share the bounded, connection-scoped request queue, never a session or
// response payload. Each reply kind must match the initiating operation.
func (n *nodeConn) deviceRPC(ctx context.Context, request protocol.Message, timeout time.Duration, prefix string) protocol.Message {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	request.RequestID = id()
	pending := &agentProbePending{kind: request.Type, ctx: ctx, replies: make(chan protocol.Message, 1)}
	n.sessionMu.Lock()
	connected := !n.disconnected
	busy := len(n.probePending) >= 4 || n.probeSending >= 4
	if connected && !busy {
		if n.probePending == nil {
			n.probePending = make(map[string]*agentProbePending)
		}
		n.probePending[request.RequestID] = pending
		n.probeSending++
	}
	n.sessionMu.Unlock()
	require(connected, 409, prefix+"_OFFLINE: 设备连接已断开")
	require(!busy, 409, prefix+"_BUSY: 正在扫描，请稍后重试")
	defer func() {
		n.sessionMu.Lock()
		delete(n.probePending, request.RequestID)
		n.sessionMu.Unlock()
	}()

	// Bound the entire RPC, including time spent waiting for the socket
	// writer. Expired queued requests never reach the device.
	sent := make(chan error, 1)
	go func() {
		defer func() { n.sessionMu.Lock(); n.probeSending--; n.sessionMu.Unlock() }()
		// The connection becomes visible at registration commit, but the
		// runner must receive its registered acknowledgement first.
		select {
		case <-n.registrationDone:
		case <-ctx.Done():
			sent <- ctx.Err()
			return
		}
		n.mu.Lock()
		defer n.mu.Unlock()
		if err := ctx.Err(); err != nil {
			sent <- err
			return
		}
		sent <- n.writeWorkLocked(request)
	}()
	for {
		select {
		case <-ctx.Done():
			fail(504, prefix+"_TIMEOUT: 设备未及时响应")
		case err := <-sent:
			if ctx.Err() != nil {
				fail(504, prefix+"_TIMEOUT: 设备未及时响应")
			}
			if err == errDevicePaused {
				panic(devicePaused(n.name))
			}
			require(err == nil, 409, prefix+"_OFFLINE: 设备连接已断开")
			sent = nil
		case m, ok := <-pending.replies:
			require(ctx.Err() == nil, 504, prefix+"_TIMEOUT: 设备未及时响应")
			require(ok, 409, prefix+"_OFFLINE: 设备连接已断开")
			return m
		}
	}
}

// Consume the matched result in socket order, before a later heartbeat can
// supersede it. An unsolicited, duplicate or expired reply cannot write
// telemetry, and a reconnect cannot change the new generation's state.
func (a *app) forwardAgentProbeResult(p actor, node string, n *nodeConn, m protocol.Message) {
	n.sessionMu.Lock()
	pending := n.probePending[m.RequestID]
	if pending == nil || pending.kind != protocol.ProbeAgentsRequest || pending.received || pending.ctx.Err() != nil {
		n.sessionMu.Unlock()
		return
	}
	pending.received = true
	n.sessionMu.Unlock()
	if m.Error == "" {
		detected, valid := detectedEngines(m.DetectedEngines)
		probes, clean := nodeAgentProbes(m.AgentProbes, detected, nil)
		if !valid || !clean || m.DetectedEngines == nil || m.AgentProbes == nil {
			m.Error = protocol.AgentProbeUnavailable
		} else {
			m.Error = a.storeAgentProbeResult(pending.ctx, p, node, n, probes, m.Tools)
			if m.Error == "" {
				m.AgentProbes = &probes
			}
		}
	} else if m.Error != protocol.AgentProbeBusy && m.Error != protocol.AgentProbeTimeout {
		// Never trust arbitrary node-supplied strings as API error codes.
		m.Error = protocol.AgentProbeUnavailable
	}
	n.sessionMu.Lock()
	defer n.sessionMu.Unlock()
	if n.probePending[m.RequestID] == pending && pending.ctx.Err() == nil {
		pending.replies <- m
	}
}

func (a *app) storeAgentProbeResult(ctx context.Context, p actor, node string, n *nodeConn, probes []protocol.AgentProbeStatus, tools []protocol.DeviceTool) (errorCode string) {
	// The waiting HTTP request can expire while the DB transaction is
	// waiting for the account lock. Cancellation rolls it back; it must
	// not terminate the live device socket.
	defer func() {
		if v := recover(); v != nil {
			if ctx.Err() != nil {
				errorCode = protocol.AgentProbeTimeout
			} else {
				// Do not expose a database diagnostic or terminate the
				// socket for a failed optional telemetry update.
				log.Printf("agent probe persistence failed: %T", v)
				errorCode = protocol.AgentProbeUnavailable
			}
		}
	}()
	revision := protocol.CatalogRevision(probes)
	next := probeReadyEngines(probes)
	updated := false
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if !exists(ctx, t, `SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$3 AND online AND supports_agents
 AND id<>'cloud' AND device_type IN ('desktop','server') AND owner_subject=$4 AND connection_expires_at>now()
 AND EXISTS(SELECT FROM users WHERE id=$1 AND subject=$4) FOR UPDATE`, p.UserID, node, n.generation, p.Subject) {
			return
		}
		updated = true
		storeDeviceTools(ctx, t, p.UserID, node, tools)
		if n.catalogRevision == revision {
			return
		}
		exec(ctx, t, `UPDATE agent_nodes SET agent_probes=$3::jsonb WHERE user_id=$1 AND id=$2`, p.UserID, node, probeJSON(probes))
		registerReadyAgents(ctx, t, p.UserID, node, next)
		refreshExternalAgentReadiness(ctx, t, p.UserID, node, next)
		if n.host != nil {
			a.markHostReady(ctx, t, p, node)
		}
		notifyDeviceJoined(ctx, t, p.UserID, node)
	})
	if !updated {
		return "AGENT_PROBE_OFFLINE"
	}
	n.catalogRevision = revision
	a.nodesMu.Lock()
	n.engines = next
	a.nodesMu.Unlock()
	return ""
}
