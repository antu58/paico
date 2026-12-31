package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"path"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

const nodeHeartbeatTimeout = protocol.WorkerLease

type deviceUsage struct {
	Owner     string `json:"owner"`
	Kind      string `json:"kind"`
	Operation string `json:"operation"`
	Model     string `json:"model"`
	protocol.TokenUsage
}

type nodeConn struct {
	seatID                string
	resolveModels         bool
	piWebAccess           bool
	TrustedCloud          bool
	host                  *hostLink
	workerImages          bool
	storageRequests       atomic.Int32
	sessionArtifacts      bool
	chatUploads           bool
	messageResources      bool
	secretPublicKey       []byte
	ws                    *websocket.Conn
	mu                    sync.Mutex
	generation            string
	commandMu             sync.Mutex
	loadingAnswers        map[string]bool // command IDs, guarded by commandMu
	registered            bool
	registrationDone      chan struct{}
	expiresAt             atomic.Int64
	paused                atomic.Bool
	name                  string
	pendingReconcile      []protocol.WorkerReconcileItem // guarded by registerMu
	sessionMu             sync.Mutex
	sessions              map[string]*deviceSession
	resetPending          map[string]chan protocol.Message
	progressPending       map[string]workerProgressPending
	progressSending       int
	probePending          map[string]*agentProbePending
	probeSending          int
	toolSupported         bool
	workerPermissions     bool
	nativeExecution       bool
	managedCLISupported   bool
	probeAgentsSupported  bool
	reportedEngines       map[string]bool
	liveProgressSupported bool
	steerSupported        bool
	disconnected          bool
	engines               map[string]bool
	// The socket read loop owns both baselines for this generation.
	catalogRevision string
	missingWorkers  []string
	recovering      map[string]string
	workerRuntime   bool
}

func (n *nodeConn) send(m any, valid ...func() bool) error {
	if len(valid) == 0 {
		n.mu.Lock()
	} else {
		// Waiting for another writer invalidates the earlier authorization.
		// Recheck outside the socket lock and only write without another wait.
		for {
			if !valid[0]() {
				return context.Canceled
			}
			if n.mu.TryLock() {
				break
			}
			n.mu.Lock()
			n.mu.Unlock()
		}
	}
	defer n.mu.Unlock()
	return n.writeWorkLocked(m)
}
func (n *nodeConn) writeWorkLocked(m any) error {
	if n.paused.Load() {
		return errDevicePaused
	}
	return n.writeLocked(m)
}
func (n *nodeConn) sendControl(m any) error {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.writeLocked(m)
}
func (n *nodeConn) writeLocked(m any) error {
	_ = n.ws.SetWriteDeadline(time.Now().Add(5 * time.Second))
	if frame, ok := m.([]byte); ok {
		return n.ws.WriteMessage(websocket.TextMessage, frame)
	}
	return n.ws.WriteJSON(m)
}

// A fresh Gateway-validated token extends the exact existing WS generation.
// The generation nonce never authorizes a different device or account.
func (a *app) renewNodeConnection(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	node := r.PathValue("nodeId")
	i := readInput(w, r)
	gen := safeID(i.str("connection_id"))
	require(validNode.MatchString(node), 400, "invalid device")
	a.extendConnection(w, r.Context(), who(r), node, gen, false)
}

func (a *app) extendConnection(w http.ResponseWriter, ctx context.Context, p actor, node, gen string, managed bool) {
	a.registerMu.Lock()
	defer a.registerMu.Unlock()
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, node)]
	a.nodesMu.Unlock()
	require(n != nil && n.generation == gen, 409, "connection no longer active")
	require(n.TrustedCloud == managed, 403, "managed host mismatch")
	if n.seatID != "" {
		v := currentSeat(ctx)
		require(v != nil && v.AttemptID == n.seatID, 403, "seat mismatch")
	}
	require(time.Unix(0, n.expiresAt.Load()).After(time.Now()), 409, "connection expired")
	if p.Expires.After(time.Unix(0, n.expiresAt.Load())) {
		res, err := a.db.ExecContext(ctx, "UPDATE agent_nodes SET connection_expires_at=$4 WHERE user_id=$1 AND id=$2 AND connection_id=$3 AND owner_subject=$5 AND online", p.UserID, node, gen, p.Expires, p.Subject)
		must(err)
		count, err := res.RowsAffected()
		must(err)
		require(count == 1, 409, "connection no longer active")
		n.expiresAt.Store(p.Expires.UnixNano())
	}
	w.WriteHeader(204)
}
func nodeKey(userID, node string) string { return userID + "/" + node }

var allowedEngine = func() map[string]bool {
	allowed := map[string]bool{}
	for _, id := range protocol.ExternalEngines() {
		allowed[id] = true
	}
	return allowed
}()

func (a *app) nodeSocket(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	a.serveNode(w, r, who(r), "")
}

func (a *app) serveNode(w http.ResponseWriter, r *http.Request, p actor, managedNode string) {
	up := websocket.Upgrader{CheckOrigin: func(r *http.Request) bool { return r.Header.Get("Origin") == "" }}
	ws, err := up.Upgrade(w, r, nil)
	if err != nil {
		return
	}
	defer ws.Close()
	ws.SetReadLimit(2 << 20) // Bounded multi-provider CLI catalogs.
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	var m protocol.Message
	if ws.ReadJSON(&m) != nil {
		return
	}
	trusted := managedNode != ""
	if m.HostProtocol < 1 && (trusted || m.Capabilities == nil || hardwareDevice(m.Capabilities.DeviceType)) {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "HOST_PROTOCOL_UPGRADE_REQUIRED"), time.Now().Add(time.Second))
		return
	}
	cloud := m.Capabilities != nil && m.Capabilities.DeviceType == "cloud"
	if trusted && (!cloud || m.NodeID != managedNode || m.UserID != p.UserID || m.HostProtocol != protocol.HostProtocol ||
		!m.Capabilities.SupportsAgents || m.Engines == nil || !managedReport(m) || !p.Expires.After(time.Now())) ||
		!trusted && (m.ManagedModels || cloud || m.NodeID == "cloud" || slices.Contains(m.Engines, protocol.ManagedEngine)) {
		_ = ws.WriteControl(websocket.CloseMessage, websocket.FormatCloseMessage(websocket.ClosePolicyViolation, "403 invalid managed registration"), time.Now().Add(time.Second))
		return
	}
	if !validWorkerSnapshot(m) || m.Type != "register" || !validNode.MatchString(m.NodeID) || strings.HasPrefix(m.NodeID, "browser-") || m.UserID != p.UserID || len(m.Engines) > len(allowedEngine) || len(m.Name) > 128 {
		return
	}
	var caps protocol.DeviceCapabilities
	if trusted {
		caps = protocol.DeviceCapabilities{DeviceType: "cloud", SupportsAgents: true, SupportsFileTransfer: m.Capabilities.SupportsFileTransfer, MCPCapabilities: json.RawMessage("[]")}
	} else {
		caps = deviceCapabilities(m.Capabilities, m.Engines)
	}
	detected, valid := detectedEngines(m.DetectedEngines)
	if !valid {
		return
	}
	seen := map[string]bool{}
	for _, e := range m.Engines {
		if !trusted && !allowedEngine[e] {
			return
		}
		seen[e] = true
	}
	reported := seen
	personal := !trusted && caps.SupportsAgents && hardwareDevice(caps.DeviceType)
	if personal && m.AgentProbes == nil {
		// Legacy runners could advertise only configured execution engines.
		detected = legacyPersonalDetection(detected, reported)
	}
	probes, valid := nodeAgentProbes(m.AgentProbes, detected, seen)
	if !valid {
		return
	}
	if personal {
		seen = probeReadyEngines(probes)
	}
	nid := m.NodeID
	update := versionSnapshot(m.NodeVersion, caps.DeviceType)
	key := nodeKey(p.UserID, nid)
	n := &nodeConn{
		name: firstConfigured(m.Name, nid),
		ws:   ws, generation: id(), engines: seen, secretPublicKey: m.DeviceSecretKey, TrustedCloud: trusted, resolveModels: trusted && m.ManagedModels && m.ResolveModels,
		piWebAccess:           m.PiWebAccess,
		liveProgressSupported: m.WorkerLiveProgressSupported,
		steerSupported:        m.WorkerSteerSupported,
		workerRuntime:         m.WorkerRuntimeV1,
		workerImages:          m.WorkerImages && m.SessionCache && m.ChatUploads && m.HostProtocol == protocol.HostProtocol && (personal || trusted),
		sessionArtifacts:      m.SessionArtifacts,
		chatUploads:           m.SessionCache && m.ChatUploads && m.HostProtocol == 1 && (personal || trusted),
		messageResources:      m.MessageResources && (personal || trusted) && caps.SupportsFileTransfer,
		workerPermissions:     personal && m.WorkerPermissions,
		nativeExecution:       personal && m.NativeExecution,
		managedCLISupported:   personal && m.ManagedCLISupported,
		probeAgentsSupported:  personal && m.ProbeAgentsSupported,
		toolSupported:         hardwareDevice(caps.DeviceType) && len(m.Tools) > 0,
		reportedEngines:       reported,
		registrationDone:      make(chan struct{}),
		catalogRevision:       protocol.CatalogRevision(probes),
	}
	if n.resolveModels {
		n.catalogRevision = m.CatalogRevision
	} else if m.AgentProbes == nil {
		n.catalogRevision = "legacy:" + n.catalogRevision
	}
	if m.HostProtocol != 0 {
		if m.HostProtocol != protocol.HostProtocol || !personal && !trusted {
			return
		}
		n.host = &hostLink{done: make(chan struct{}), actor: p, node: nid, pending: map[string]*hostWait{}, turns: map[string]*hostTurn{}}
		ws.SetPongHandler(func(key string) error {
			if ch, ok := n.host.pings.LoadAndDelete(key); ok {
				close(ch.(chan struct{}))
			}
			return nil
		})
	}
	n.expiresAt.Store(p.Expires.UnixNano())
	ctx := context.Background()
	// Register under the user lock, and fence the previous connection.
	var old *nodeConn
	var drop []protocol.WorkerReconcileItem
	blocked, revoked := false, false
	func() {
		a.registerMu.Lock()
		defer a.registerMu.Unlock()
		var failures []string
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			require(a.owner(ctx, t, p), 403, "user access revoked")
			// Automatic reconnects of the deleted WS login cannot resurrect
			// it. A fresh login or explicit register-device clears the fence.
			if !p.Expires.After(time.Now()) || exists(ctx, t, `SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND
				(host_protocol=1 AND (device_type<>$3 OR $4<>1) OR $3='cloud' AND host_protocol<>1)`, p.UserID, nid, caps.DeviceType, m.HostProtocol) {
				blocked = true
				return
			}
			if exists(ctx, t, "SELECT 1 FROM deleted_node_sessions WHERE user_id=$1 AND node_id=$2 AND expires_at>now() AND expires_at>=$3", p.UserID, nid, p.Expires) {
				blocked, revoked = true, true
				return
			}
			if v := currentSeat(r.Context()); v != nil {
				n.seatID = v.AttemptID
				if !bindSeat(ctx, t, n.seatID, nid, m.Name, caps.DeviceType == "ios" || caps.DeviceType == "android") {
					blocked, revoked = true, true
					return
				}
			}
			exec(ctx, t, "DELETE FROM deleted_node_sessions WHERE user_id=$1 AND node_id=$2", p.UserID, nid)
			wasOnline := exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND online", p.UserID, nid)
			var paused bool
			err := t.QueryRowContext(ctx, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,online,connection_id,device_type,supports_agents,supports_file_transfer,supports_terminal,supports_remote_desktop,mcp_capabilities,connection_expires_at,metrics,os_version)
			 VALUES($1,$2,$3,$4,true,$5,$6,$7,$8,$9,$10,$11,$12,CASE WHEN $15::jsonb IS NULL THEN $13::jsonb ELSE COALESCE($13::jsonb,'{}') || jsonb_build_object('node_update',$15::jsonb) END,$14) ON CONFLICT(user_id,id) DO UPDATE SET name=excluded.name,online=true,last_seen=now(),connection_id=excluded.connection_id,connection_expires_at=excluded.connection_expires_at,
			 device_type=excluded.device_type,supports_agents=excluded.supports_agents,supports_file_transfer=excluded.supports_file_transfer,supports_terminal=excluded.supports_terminal,
			 supports_remote_desktop=excluded.supports_remote_desktop,mcp_capabilities=excluded.mcp_capabilities,metrics=CASE
			 WHEN excluded.device_type IN ('desktop','server') THEN COALESCE(excluded.metrics,'{}') ||
			 jsonb_build_object('node_update', $15::jsonb || CASE WHEN agent_nodes.metrics->>'update_status'='installing' THEN
			    jsonb_build_object('result',CASE WHEN (agent_nodes.metrics->'node_update')-'result'=$15::jsonb THEN 'rolled_back' ELSE 'updated' END)
			    ELSE '{}'::jsonb END)
			 ELSE excluded.metrics END,
			 os_version=COALESCE(NULLIF(excluded.os_version,''),agent_nodes.os_version) WHERE agent_nodes.owner_subject=excluded.owner_subject RETURNING NOT accepting_work`,
				p.UserID, nid, p.Subject, m.Name, n.generation, caps.DeviceType, caps.SupportsAgents, caps.SupportsFileTransfer, caps.SupportsTerminal, caps.SupportsRemoteDesktop, string(caps.MCPCapabilities), p.Expires, telemetryJSON(cleanMetrics(m.Metrics, caps.DeviceType)), protocol.CleanOSVersion(m.OSVersion), update).Scan(&paused)
			require(err != sql.ErrNoRows, 403, "device owner mismatch")
			must(err)
			n.paused.Store(paused)
			exec(ctx, t, "UPDATE agent_nodes SET agent_probes=$3::jsonb,host_protocol=$4,managed_models=$5 WHERE user_id=$1 AND id=$2", p.UserID, nid, probeJSON(probes), m.HostProtocol, m.ManagedModels)
			if n.toolSupported {
				storeDeviceTools(ctx, t, p.UserID, nid, m.Tools)
			}
			if personal && m.AgentProbes != nil {
				registerReadyAgents(ctx, t, p.UserID, nid, seen)
			}
			if trusted && !m.ManagedModels {
				exec(ctx, t, `INSERT INTO node_agents(user_id,node_id,id,engine,name) VALUES($1,$2,$3,'managed','平台智能体')
					ON CONFLICT(user_id,node_id,engine) DO NOTHING`, p.UserID, nid, id())
			} else if !trusted {
				storeAgentQuotas(ctx, t, p.UserID, nid, seen, m.AgentQuotas, true)
			}
			refreshExternalAgentReadiness(ctx, t, p.UserID, nid, seen)
			if personal && n.host != nil {
				a.reconcileDefaults(ctx, t, p, a.hosts(ctx, t, p, nid)[nid])
			}
			if m.AgentProbes != nil || caps.DeviceType == "ios" || caps.DeviceType == "android" {
				notifyDeviceJoined(ctx, t, p.UserID, nid)
			}
			if !wasOnline {
				enqueueDeviceEvent(ctx, t, p.UserID, nid, "device.online")
			}

			cancelLivePermissions(ctx, t, p.UserID, nid)
			failures, drop, _ = n.reconcileWorkers(ctx, t, p.UserID, nid, m, true)
			if personal {
				// Pending resumes can predate the handshake. An ACK clears the payload;
				// the runner still checks its durable copy before starting it.
				var stale []struct{ ID string }
				must(json.Unmarshal(many(ctx, t, `SELECT DISTINCT w.id FROM workers w JOIN worker_commands c ON (w.user_id,w.node_id,w.id)=(c.user_id,c.node_id,c.worker_id)
                    WHERE w.user_id=$1 AND w.node_id=$2 AND w.status IN ('queued','running') AND c.command_type='worker_resume' AND c.started_at IS NULL
                    AND (NOT $3 OR (w.permission<>'' AND NOT $4) OR (c.delivered_at IS NULL AND c.payload #> '{job,native_execution_v1}' IS DISTINCT FROM 'true'::jsonb)
                    OR EXISTS (SELECT FROM task_events e WHERE e.user_id=w.user_id AND e.activity_id=w.id AND e.event_type='review.requested'))`, p.UserID, nid, n.nativeExecution, n.workerPermissions), &stale))
				for _, w := range stale {
					job := workerJob{Job: protocol.Job{ID: w.ID, NodeID: nid, UserID: p.UserID}}
					stopWorkerTx(ctx, t, job, "", id(), "device_update_required", "执行协议已变更，请更新设备后重新发起。", "Execution protocol changed. Update the device and start a new request.")
					failures = append(failures, w.ID)
				}
			}
		})
		a.finalizeFailedWorkers(p.UserID, failures)
		if blocked {
			return
		}
		a.failNodeTransfers(p.UserID, nid)
		a.nodesMu.Lock()
		old = a.nodes[key]
		a.nodes[key] = n
		a.nodesMu.Unlock()
	}()
	if blocked {
		if revoked {
			revokeDevice(ws)
		}
		return
	}
	if old != nil {
		old.closeSessions()
		old.ws.Close()
	}
	defer func() {
		n.closeSessions()
		if n.host != nil {
			close(n.host.done)
		}
		a.nodesMu.Lock()
		if a.nodes[key] == n {
			delete(a.nodes, key)
		}
		a.nodesMu.Unlock()
		// Never let an older connection mark a newly registered device offline.
		func() {
			defer func() {
				if recover() != nil {
					log.Print("node disconnect DB update failed")
				}
			}()
			a.registerMu.Lock()
			defer a.registerMu.Unlock()
			disconnected := false
			var failures []string
			tx(ctx, a.db, func(t *sql.Tx) {
				userLock(ctx, t, p.UserID)
				if n.host != nil {
					a.loseHost(ctx, t, p, n)
				}
				res, err := t.ExecContext(ctx, "UPDATE agent_nodes SET online=false WHERE user_id=$1 AND id=$2 AND connection_id=$3 AND online", p.UserID, nid, n.generation)
				must(err)
				count, err := res.RowsAffected()
				must(err)
				if count > 0 {
					exec(ctx, t, "UPDATE node_agents SET ready=false WHERE user_id=$1 AND node_id=$2", p.UserID, nid)
					cancelLivePermissions(ctx, t, p.UserID, nid)
					failures = expireDisconnected(ctx, t, p.UserID, nid)
					enqueueDeviceEvent(ctx, t, p.UserID, nid, "device.offline")
					disconnected = true
				}
			})
			a.finalizeFailedWorkers(p.UserID, failures)
			if disconnected {
				a.failNodeTransfers(p.UserID, nid)
			}
		}()
	}()
	if n.sendControl(protocol.Message{Type: "registered", WorkerRuntimeV1: n.workerRuntime, Reconcile: drop, NativeExecution: n.nativeExecution, HostProtocol: m.HostProtocol, WorkerProgress: true, SupportsWorkerUsage: a.deviceUsage != nil && !trusted, UserID: p.UserID, NodeID: nid, ConnectionID: n.generation}) != nil {
		return
	}
	n.commandMu.Lock()
	n.registered = true
	n.commandMu.Unlock()
	close(n.registrationDone)
	if n.seatID != "" && caps.DeviceType != "ios" && caps.DeviceType != "android" {
		a.signalFence(n, "seat_drain", "")
	}
	if n.host != nil {
		a.syncHost(ctx, n)
		if n.chatUploads {
			go a.cleanupUploads(ctx, p.UserID, nid)
		}
	}
	if !a.deliverWorkerCommands(ctx, p.UserID, nid, n) {
		return
	}
	// Reconcile retirement notifications missed while this device was offline.
	rows, e := a.db.QueryContext(ctx, `SELECT s.id,0 FROM skills s WHERE s.user_id=$1 AND NOT s.builtin AND s.retired_at IS NOT NULL
        UNION ALL SELECT s.id,v.version FROM skills s JOIN skill_versions v ON (s.user_id,s.id)=(v.user_id,v.skill_id)
        WHERE s.user_id=$1 AND NOT s.builtin AND s.deleted_at IS NULL AND EXISTS(SELECT 1 FROM skill_versions newer WHERE newer.user_id=v.user_id AND newer.skill_id=v.skill_id AND newer.version>v.version)`, p.UserID)
	if e != nil {
		return
	}
	var retirements []protocol.Message
	for rows.Next() {
		m := protocol.Message{Type: "retire_skill", UserID: p.UserID}
		if rows.Scan(&m.SkillID, &m.Version) != nil {
			rows.Close()
			return
		}
		retirements = append(retirements, m)
	}
	e = rows.Err()
	rows.Close()
	if e != nil {
		return
	}
	for _, retirement := range retirements {
		if n.sendControl(retirement) != nil {
			return
		}
	}
	uploads := make(reportUploads)
	defer uploads.close()
	heartbeatDeadline := time.Now().Add(nodeHeartbeatTimeout)
	for {
		deadline := heartbeatDeadline
		if expires := time.Unix(0, n.expiresAt.Load()); expires.Before(deadline) {
			deadline = expires
		}
		_ = ws.SetReadDeadline(deadline)
		var wire workerMessage
		if ws.ReadJSON(&wire) != nil {
			return
		}
		if !deadline.After(time.Now()) {
			return
		}
		m = wire.Message
		m.DecisionID = wire.DecisionID
		a.nodesMu.Lock()
		current := a.nodes[key] == n
		a.nodesMu.Unlock()
		if !current {
			return
		}
		if n.host != nil && a.hostFrame(ctx, n, m) {
			continue
		}
		switch m.Type {
		case "seat_health":
			if n.seatID != "" && m.ConnectionID == n.generation && m.RequestID != "" {
				res, err := a.db.ExecContext(ctx, `UPDATE device_seats SET runner_busy=$3,runner_idle=NOT $3 WHERE id=$1 AND reservation_id=$2 AND seat_state='draining' AND EXISTS(SELECT FROM agent_nodes WHERE user_id=$4 AND id=$5 AND connection_id=$6)`, n.seatID, m.RequestID, m.Status != "idle", p.UserID, nid, n.generation)
				must(err)
				count, err := res.RowsAffected()
				must(err)
				if count == 1 && m.Status == "idle" {
					a.decideSeat(ctx, p, nil, "seatReady", nil, m.RequestID)
				}
			}
		case protocol.SessionFiles:
			if caps.DeviceType != "desktop" || !n.chatUploads || n.host == nil || m.ConnectionID != n.generation ||
				!validID.MatchString(m.RequestID) || !validID.MatchString(m.SessionID) || m.NodeID != "" || m.UserID != "" || m.BotID != "" || len(m.Payload) > 128 {
				continue
			}
			if n.storageRequests.Add(1) > 4 {
				n.storageRequests.Add(-1)
				_ = n.sendControl(protocol.Message{Type: protocol.SessionFilesResult, ConnectionID: n.generation, RequestID: m.RequestID, Payload: mustJSON(protocol.SessionFileInfo{Error: "BUSY"})})
				continue
			}
			go a.sessionFiles(ctx, n, m)
		case "update_status":
			if caps.DeviceType == "desktop" {
				a.updateProgress(ctx, p, nid, n, m)
			}
		case protocol.CodexResetCreditsResult:
			a.forwardCodexResetResult(ctx, p.UserID, nid, n, m)
		case protocol.WorkerSkill:
			if trusted && validID.MatchString(m.RequestID) && n.send(a.managedSkill(ctx, p, nid, n.generation, m)) != nil {
				return
			}
		case protocol.WorkerProgressResult:
			n.forwardWorkerProgress(m)
		case protocol.DeviceSecretsResult, protocol.ToolResult, protocol.ResourceResult, protocol.ManageCLIResult:
			n.forwardToolResult(m)
		case protocol.ProbeAgentsResult:
			a.forwardAgentProbeResult(p, nid, n, m)
		case "worker_progress":
			lang := userLanguage(ctx, a.db, p.UserID)
			summary := map[string]string{"skills": localized(lang, "正在准备任务技能", "Preparing task skills"), "launch": localized(lang, "正在启动执行器", "Starting execution"), "output": localized(lang, "正在生成任务结果", "Generating results")}[m.Status]
			if summary != "" && validID.MatchString(m.WorkerID) {
				exec(ctx, a.db, `UPDATE workers w SET log_summary=$4,updated_at=now() FROM agent_nodes n
					WHERE (w.user_id,w.node_id,w.id,w.status)=($1,$2,$3,'running')
					AND (n.user_id,n.id,n.connection_id)=(w.user_id,w.node_id,$5) AND n.online AND `+workerEpoch+`
					AND (`+branchAttempt+`=$6 OR $7 AND $6='' AND NOT (w.resume_history->-1 ? 'guidance'))
					AND w.log_summary IS DISTINCT FROM $4`, p.UserID, nid, m.WorkerID, summary, n.generation, m.DecisionID, !n.workerRuntime)
			}
		case "worker_usage":
			u := m.Usage
			if trusted || a.deviceUsage == nil || u == nil || !u.Final || u.Seq < 1 || u.ResumeIndex < 0 || !validID.MatchString(m.WorkerID) {
				continue
			}
			counts := protocol.TokenUsage{Input: u.Input, Output: u.Output, Cached: u.Cached}
			if !counts.Valid() {
				continue
			}
			var model, engine string
			// A steer can already be durable while the previous process is finishing.
			if a.db.QueryRowContext(ctx, `SELECT w.model,w.engine FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
 WHERE w.user_id=$1 AND w.node_id=$2 AND w.id=$3 AND w.status='running' AND n.connection_id=$4 AND jsonb_array_length(w.resume_history)>=$5`, p.UserID, nid, m.WorkerID, n.generation, u.ResumeIndex).Scan(&model, &engine) != nil {
				continue
			}
			if model == "" && protocol.ValidAgentModelID(u.Model) {
				model = u.Model
			}
			if model == "" {
				model = engine
			}
			a.deviceUsage(ctx, deviceUsage{p.UserID, "worker", fmt.Sprintf("worker:%s:%d", m.WorkerID, u.ResumeIndex), model, counts})
		case "log", "worker_log":
			// Older runners may send telemetry before the terminal result.
			continue
		case "heartbeat":
			if !a.nodeHeartbeat(ctx, p.UserID, nid, n, caps, m) {
				return
			}
			heartbeatDeadline = time.Now().Add(nodeHeartbeatTimeout)
			if n.sendControl(protocol.Message{Type: "heartbeat"}) != nil {
				return
			}
		case "terminal_output", "terminal_close", "desktop_output", "desktop_close":
			if !exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$3", p.UserID, nid, n.generation) {
				return
			}
			n.forwardSession(m)
		case "transfer_signal", "transfer_status":
			if !exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$3", p.UserID, nid, n.generation) {
				return
			}
			a.nodeTransferMessage(ctx, p.UserID, nid, m)
		case "worker_command_ack":
			a.acknowledgeWorkerCommand(ctx, p.UserID, nid, n.generation, m.WorkerID, wire.CommandID)
		case protocol.WorkerReconcile:
			if !a.reconcileWorkerCommands(ctx, p.UserID, nid, n, m.Reconcile) {
				return
			}
		case protocol.WorkerReportChunk:
			uploads.accept(ctx, a, p.UserID, nid, n.generation, m)
		case protocol.WorkerQuestion:
			if wire.Question == nil || wire.Question.LiveRequest != "" && !n.workerPermissions {
				continue
			}
			if !a.workerQuestion(ctx, p.UserID, nid, n.generation, m.WorkerID, m.DecisionID, !n.workerRuntime, &wire.Question.WorkerQuestionPayload, firstConfigured(wire.SessionRef, wire.Question.SessionRef)) && wire.Question.LiveRequest != "" {
				if n.sendControl(protocol.Message{Type: protocol.WorkerPermissionResult, WorkerID: m.WorkerID, RequestID: wire.Question.LiveRequest, Status: "deny"}) != nil {
					return
				}
			}
			if n.workerRuntime && wire.Question.LiveRequest == "" && n.ackWorker(m) != nil {
				return
			}
		case protocol.WorkerRunning, protocol.WorkerResult, "running", "result":
			if !validID.MatchString(m.WorkerID) {
				return
			}
			status, summary := "running", ""
			var failure *protocol.WorkerFailure
			terminal := m.Type == protocol.WorkerResult || m.Type == "result"
			if terminal {
				if m.Status != "succeeded" && m.Status != "failed" && m.Status != "canceled" {
					return
				}
				status = m.Status
				summary = protocol.BoundWorkerSummary(m.Log)
				if m.Failure != nil && status == "succeeded" {
					status = "failed"
				} else {
					status, summary = normalizeWorkerResult(status, summary)
				}
				if status == "failed" || status == "canceled" {
					failure = terminalFailure(m, summary, userLanguage(ctx, a.db, p.UserID))
					failure.Reason = a.receiptSafeText(failure.Reason)
					summary = failure.Reason
					// Older devices put the conclusion in a single success line.
					// Preserve it for existing clients while retaining the typed cause.
					if m.Status != "succeeded" || m.Failure != nil {
						summary += "\n" + failure.SuggestedAction
					}
				}
			}
			var preference nodePreference
			var session string
			var accepted bool

			tx(ctx, a.db, func(t *sql.Tx) {
				userLock(ctx, t, p.UserID)
				if !currentWorkerAttempt(ctx, t, p.UserID, nid, n.generation, m.WorkerID, m.DecisionID, !terminal && !n.workerRuntime) {
					return
				}
				verified := terminal && uploads.finish(m)
				if failure == nil {
					summary = protocol.BoundWorkerSummary(a.receiptSafeText(summary))
				}
				reportUnavailable := (status == "succeeded" || status == "failed") && (m.ReportUnavailable || m.ReportBytes != 0 && (!verified || !commitReport(ctx, t, p.UserID, nid, n.generation, m)))
				if reportUnavailable {
					// An unavailable attachment must not rewrite the execution outcome.
					note := localized(userLanguage(ctx, t, p.UserID), "完整报告未保存，请检查存储空间或设备连接。", "Full report not saved. Check storage or the device connection.")
					if status == "succeeded" {
						summary = protocol.BoundWorkerSummary(note + "\n" + summary)
					} else {
						failure.SuggestedAction += " " + note
						summary += "\n" + note
					}
				}
				// Only a definitive failure/cancellation from the assigned connection
				// can retire a live question. A late success never implies approval.
				retire := m.Type == protocol.WorkerResult && (status == "failed" || status == "canceled")
				if retire {
					var sid, activity, closure string
					err := t.QueryRowContext(ctx, `SELECT w.session_id,d.id,CASE WHEN d.expires_at<=clock_timestamp() THEN 'expired' ELSE 'canceled' END FROM workers w JOIN decisions d ON `+pendingWorkerDecision+`
                         JOIN agent_nodes n ON n.user_id=w.user_id AND n.id=w.node_id
                         WHERE w.user_id=$1 AND w.node_id=$2 AND w.id=$3 AND w.status='waiting_user' AND n.connection_id=$4 FOR UPDATE OF d`, p.UserID, nid, m.WorkerID, n.generation).Scan(&sid, &activity, &closure)
					if err != sql.ErrNoRows {
						must(err)
						settleDecision(ctx, t, p.UserID, sid, activity, closure, nil)
					}
				}
				var task string
				var detail any
				if failure != nil {
					// A redacted device_blocked reason or a legacy business
					// conclusion can share the generic execution_failed code.
					conclusion := failure.Code == "execution_failed" && failure.ExitCode == 0 &&
						(m.Failure != nil && m.Failure.Code == protocol.DeviceBlocked || m.Failure == nil && m.Status == "succeeded" ||
							failure.Diagnostics != nil && failure.Diagnostics.TerminalFrameSeen && failure.Diagnostics.SummaryPresent)
					detail = string(mustJSON(recordedFailure{failure, "reply", conclusion}))
				}
				err := t.QueryRowContext(ctx, `UPDATE workers SET status=$4,failure=$8,log_summary=CASE WHEN $4='running' THEN log_summary ELSE $5 END,
                    pending_question_id=NULL,updated_at=clock_timestamp()
                    WHERE user_id=$1 AND node_id=$2 AND id=$3 AND (status IN ('queued','running') OR ($7 AND status='waiting_user'))
                    AND EXISTS(SELECT FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$6)
                    RETURNING coalesce(session_id,''),coalesce(task_id,''),bot_id,engine,updated_at`,
					p.UserID, nid, m.WorkerID, status, summary, n.generation, retire, detail).
					Scan(&session, &task, &preference.bot, &preference.engine, &preference.completed)
				if err == sql.ErrNoRows {
					return // Late result or replaced connection. No side effects.
				}
				must(err)
				accepted = true
				if !terminal {
					markWorkerResumeStarted(ctx, t, p.UserID, nid, m.WorkerID, wire.CommandID, wire.DecisionID)
				}
				syncWorkerActivity(ctx, t, p.UserID, m.WorkerID, session, status, task, reportUnavailable)
				if failure != nil && (failure.Code == "approval_expired" || failure.Code == "execution_timeout") {
					a.stopWorkers(ctx, t, p.UserID, "upstream_timeout", sameWorkerTask, m.WorkerID)
				}
			})
			if terminal && n.workerRuntime && n.ackWorker(m) != nil {
				return
			}
			if !terminal || !accepted {
				continue
			}
			a.flushImageCleanup(ctx, p.UserID)
			a.cleanupDeletedSkills(ctx, p.UserID)
			if session != "" {
				a.collaborationDispatcher().signal()
			}
			if status == "succeeded" {
				preference.user, preference.node, preference.worker = p.UserID, nid, m.WorkerID
				a.queuePreference(preference)
			}
		default:
			return
		}
	}
}

// Failure transitions replace any previous summary and publish the committed
// worker.updated event (via the table trigger) and completion notification.
func (a *app) finalizeFailedWorkers(user string, failures []string) {
	if len(failures) > 0 {
		a.flushImageCleanup(context.Background(), user)
		a.cleanupDeletedSkills(context.Background(), user)
		a.collaborationDispatcher().signal()
	}
}

func (n *nodeConn) ackWorker(m protocol.Message) error {
	if !validID.MatchString(m.WorkerID) || m.DecisionID != "" && !validID.MatchString(m.DecisionID) {
		return fmt.Errorf("invalid result identity")
	}
	return n.sendControl(protocol.Message{Type: protocol.WorkerResultAck, WorkerID: m.WorkerID, DecisionID: m.DecisionID})
}

func (a *app) nodeHeartbeat(ctx context.Context, user, node string, n *nodeConn, caps protocol.DeviceCapabilities, m protocol.Message) bool {
	if n.TrustedCloud && (!managedReport(m) || m.NodeID != "" && m.NodeID != node || m.UserID != "" && m.UserID != user ||
		m.Capabilities != nil && m.Capabilities.DeviceType != "cloud") ||
		!n.TrustedCloud && (slices.Contains(m.Engines, protocol.ManagedEngine) || m.Capabilities != nil && m.Capabilities.DeviceType == "cloud") {
		return false
	}
	a.nodesMu.Lock()
	engines := n.engines
	a.nodesMu.Unlock()
	personal := !n.TrustedCloud && caps.SupportsAgents && hardwareDevice(caps.DeviceType)
	var probes []protocol.AgentProbeStatus
	revision := n.catalogRevision
	if n.resolveModels {
		// The managed catalog stays with its owner. A new revision only
		// invalidates client projections and never grants an engine.
		if m.CatalogRevision != "" {
			revision = m.CatalogRevision
		}
	} else if m.AgentProbes != nil || m.DetectedEngines != nil {
		detected, valid := detectedEngines(m.DetectedEngines)
		if !valid {
			return false
		}
		configured := engines
		if personal && m.AgentProbes == nil && n.reportedEngines != nil {
			configured = n.reportedEngines
			detected = legacyPersonalDetection(detected, configured)
		}
		probes, valid = nodeAgentProbes(m.AgentProbes, detected, configured)
		if !valid {
			return false
		}
		// A supplied hash is never proof of availability. Compare only what
		// the server validated, including replies from older runners.
		revision = protocol.CatalogRevision(probes)
		if m.AgentProbes == nil {
			revision = "legacy:" + revision
		}
	}
	catalogChanged := revision != n.catalogRevision
	cloudChanged := n.TrustedCloud && m.Engines != nil && engines[protocol.ManagedEngine] != (len(m.Engines) > 0)
	if !validWorkerSnapshot(m) || n.workerRuntime && m.ActiveWorkerIDs == nil {
		return false
	}
	updated := false
	var failures []string
	var retry bool
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		if n.seatID != "" {
			res, err := t.ExecContext(ctx, `UPDATE device_seats SET last_used_at=now(),runner_busy=$2,runner_idle=runner_idle AND NOT $2 WHERE id=$1 AND seat_state<>'released' AND EXISTS(SELECT FROM agent_nodes WHERE user_id=$3 AND id=$4 AND connection_id=$5)`, n.seatID, m.RunnerBusy, user, node, n.generation)
			must(err)
			count, err := res.RowsAffected()
			must(err)
			if count == 0 {
				return
			}
		}
		metrics := hardwareDevice(caps.DeviceType) && m.Metrics != nil
		res, err := t.ExecContext(ctx, `UPDATE agent_nodes SET last_seen=now(),metrics=CASE WHEN $4 THEN CASE WHEN metrics ?| array['tools','node_update'] THEN COALESCE($5::jsonb,'{}') || jsonb_strip_nulls(jsonb_build_object('tools',metrics->'tools','node_update',metrics->'node_update','update_status',metrics->'update_status')) ELSE $5::jsonb END ELSE metrics END,os_version=COALESCE(NULLIF($6,''),os_version) WHERE user_id=$1 AND id=$2 AND connection_id=$3`, user, node, n.generation, metrics, telemetryJSON(cleanMetrics(m.Metrics, caps.DeviceType)), protocol.CleanOSVersion(m.OSVersion))
		must(err)
		count, err := res.RowsAffected()
		must(err)
		if count == 0 {
			return
		}
		updated = true
		if n.toolSupported {
			storeDeviceTools(ctx, t, user, node, m.Tools)
		}
		if cloudChanged || n.resolveModels && catalogChanged {
			exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) SELECT 'node.updated',$1,'node',$2,'{}' FROM agent_nodes WHERE user_id=$1 AND id=$2 AND managed_models`, user, node)
		}
		if catalogChanged && !n.resolveModels {
			exec(ctx, t, "UPDATE agent_nodes SET agent_probes=$3::jsonb WHERE user_id=$1 AND id=$2", user, node, probeJSON(probes))
		}
		if cloudChanged || personal && catalogChanged {
			// Explicit probes replace external readiness; legacy discovery
			// augments the advertised startup capability on personal devices.
			next := probeReadyEngines(probes)
			if n.TrustedCloud {
				if len(m.Engines) != 0 {
					next[protocol.ManagedEngine] = true
				}
			}
			if personal && m.AgentProbes != nil {
				registerReadyAgents(ctx, t, user, node, next)
			}
			refreshExternalAgentReadiness(ctx, t, user, node, next)
			a.nodesMu.Lock()
			n.engines = next
			a.nodesMu.Unlock()
			if n.host != nil {
				a.markHostReady(ctx, t, n.host.actor, node)
			}
			engines = next
		}
		if personal && len(m.AgentQuotas) > 0 {
			storeAgentQuotas(ctx, t, user, node, engines, m.AgentQuotas, false)
		}
		if catalogChanged && !n.resolveModels && m.AgentProbes != nil || caps.DeviceType == "ios" || caps.DeviceType == "android" {
			notifyDeviceJoined(ctx, t, user, node)
		}
		failures, _, retry = n.reconcileWorkers(ctx, t, user, node, m, false)
	})
	if updated {
		n.catalogRevision = revision
	}
	a.finalizeFailedWorkers(user, failures)
	return updated && (!retry || a.deliverWorkerCommands(ctx, user, node, n))
}

func (a *app) retireSkill(userID, skill string, version int) {
	a.nodesMu.Lock()
	var nodes []*nodeConn
	for key, n := range a.nodes {
		if strings.HasPrefix(key, userID+"/") {
			nodes = append(nodes, n)
		}
	}
	a.nodesMu.Unlock()
	for _, n := range nodes {
		if n.sendControl(protocol.Message{Type: "retire_skill", UserID: userID, SkillID: skill, Version: version}) != nil {
			_ = n.ws.Close()
		}
	}
}
func (a *app) nodeProjection(ctx context.Context, p actor, bot string) json.RawMessage {
	return a.projectNodesWithHosts(ctx, a.db, p, bot, a.hosts(ctx, a.db, p))
}
func (a *app) projectNodesWithHosts(ctx context.Context, q querier, p actor, bot string, hosts hostRoster) json.RawMessage {
	rows := cleanTelemetryRows(many(ctx, q, `SELECT n.user_id,n.id AS node_id,n.name,n.alias,n.accepting_work,(n.online AND (n.device_type NOT IN ('ios','android') OR n.last_seen > now()-interval '90 seconds')) AS online,n.last_seen,n.created_at,n.device_type,CASE WHEN n.device_type='cloud' THEN 'cloud' ELSE 'device' END AS kind,n.supports_agents,n.supports_file_transfer,n.supports_terminal,n.supports_remote_desktop,n.mcp_capabilities,n.default_worker_engine,n.agent_probes,n.os_version,n.owner_subject=$2 AS owned,
 n.metrics,
 COALESCE((SELECT json_agg(na.engine ORDER BY na.engine) FROM node_agents na WHERE na.user_id=n.user_id AND na.node_id=n.id AND na.enabled AND na.ready),'[]') AS engines,
 COALESCE((SELECT json_agg(na ORDER BY na.name,na.engine,na.id) FROM node_agents na WHERE na.user_id=n.user_id AND na.node_id=n.id),'[]') AS agents
 FROM agent_nodes n WHERE n.user_id=$1 AND ($3='' OR EXISTS(SELECT 1 FROM bots b WHERE b.user_id=n.user_id AND b.id=$3 AND b.deleted_at IS NULL)) ORDER BY n.id`, p.UserID, p.Subject, bot), func(row map[string]json.RawMessage) {
		cleanNodeRow(row)
		if bot != "" || string(row["owned"]) != "true" {
			delete(row, "tools")
		}
		hosts.node(row)
	})
	if bot != "" {
		return rows
	}
	return a.appendBrowserPresence(p, rows)
}
func (a *app) agents(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	var rows []input
	must(json.Unmarshal(a.nodeProjection(r.Context(), who(r), ""), &rows))
	node := r.PathValue("nodeId")
	out := []input{}
	for _, row := range rows {
		if node != "" && row.str("node_id") == node {
			jsonOut(w, 200, row)
			return
		}
		if r.URL.Query().Get("hosts_only") != "true" || row.yes("host_attached") {
			out = append(out, row)
		}
	}
	require(node == "", 404, "device not found")
	jsonOut(w, 200, out)
}

type dispatchOrigin struct {
	autoImageTask           bool
	Session, Turn, Activity string
	expected                *executionRoute
	historyAudience         string
	replayed                *bool
}

func (a *app) taskCardText(title, description, task string) (string, string) {
	description = a.connectorText(firstConfigured(strings.TrimSpace(description), task), "")
	description = strings.Join(strings.Fields(protocol.TextPreview(a.receiptSafeText(description), 360)), " ")
	if strings.TrimSpace(title) == "" {
		title = description
	} else {
		title = a.connectorText(title, "")
	}
	title = a.collaborationSummary(firstConfigured(title, description), 72)
	return title, description
}

func (a *app) dispatch(ctx context.Context, p actor, bot string, i input, permission string, origins ...dispatchOrigin) protocol.Job {
	call, issued := ctx.Value(workspaceCallContextKey{}).(callContext)
	pass := call.pass()
	if issued {
		require(pass.execute && call.Actor.UserID == p.UserID && call.Actor.Subject == p.Subject && call.Bot == bot &&
			len(origins) == 1 && call.Session == origins[0].Session && call.Turn == origins[0].Turn, 403, "active owner conversation required")
	}
	require(permission == "full" || permission == "plain_chat" && issued, 403, "read-only context cannot submit tasks")
	require(p.Expires.After(time.Now()), 401, "expired initiating user")
	started := time.Now()
	job := protocol.Job{ID: id(), UserID: p.UserID, BotID: safeID(bot)}
	defer logWorkerFailure("worker_dispatch", job.ID, started)
	// Long task text is allowed within a bounded payload.
	require(i["delivery_mode"] == nil && i["lease_id"] == nil && i["permission"] == nil, 400, "unsupported delivery option")
	refs := secretReferences(i)
	if len(refs) > 0 {
		require(permission == "full" || pass.internal && call.RootOrigin == originOwner, 403, "owner approval required to use secrets")
		job.SecretRefs = refs
	}
	var node *nodeConn
	receipt := toolIntent(ctx)
	choice := workerOverride(i)
	var bindings map[*nodeConn]*protocol.ModelResolution
	if !issued || pass.direct || call.images != nil || choice == (protocol.ModelSelection{}) {
		bindings = a.managedWorkers(ctx, p, i.str("node_id"), choice)
	}
	var supplement string
	if g := call.images; g != nil {
		route := a.routeWorker(ctx, a.db, p, bot, g.Target, choice, bindings)
		require(route.Status == "ready" && route.conn != nil && route.conn.generation == g.Generation && route.NodeID == g.Target, 409, "image_target_unavailable")
		supplement = a.workerDocuments(ctx, p, g.Documents)
		if len(g.Images) > 0 && g.Source != g.Target {
			a.deliverImages(ctx, call, *g)
		}
	}
	replayed, stale := false, false
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if issued {
			requireWorkspaceTurn(ctx, t, call)
		} else {
			require(a.owner(ctx, t, p) && a.botAccess(ctx, t, p, bot), 403, "Pai access denied")
		}
		if saved := receipt.lookup(ctx, t); saved != "" {
			must(t.QueryRowContext(ctx, `SELECT id,coalesce(task_id,''),node_id,engine,local_path,model,thinking,provider,speed,permission FROM workers WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND session_id IS NOT DISTINCT FROM nullif($4,'')`, p.UserID, saved, bot, receipt.session).Scan(&job.ID, &job.TaskID, &job.NodeID, &job.Engine, &job.Path, &job.Model, &job.Thinking, &job.Provider, &job.Speed, &job.Permission))
			if job.Provider != "" {
				job.Speed = protocol.ModelSpeed(job.Speed)
			}
			call.checkIngressTarget(job.TaskID)
			must(json.Unmarshal(many(ctx, t, `SELECT ws.skill_id,ws.version,sv.content_hash,s.name,s.description,sv.references_manifest AS "references" FROM worker_skills ws JOIN skill_versions sv ON (sv.user_id,sv.skill_id,sv.version)=(ws.user_id,ws.skill_id,ws.version) JOIN skills s ON (s.user_id,s.id)=(ws.user_id,ws.skill_id) WHERE ws.user_id=$1 AND ws.worker_id=$2 ORDER BY ws.skill_id,ws.version`, p.UserID, saved), &job.Skills))
			replayed = true
			return
		}
		var origin dispatchOrigin
		if len(origins) > 0 {
			origin = origins[0]
		}
		sourceSession := origin.Session
		explicit := i.str("node_id")
		job.Task = i.raw("task")
		if origin.Activity != "" {
			var proposal executionState
			lockProposal(ctx, t, p.UserID, sourceSession, "execution-route", i, &proposal)
			job.Task = proposal.Task
			origin.expected = &proposal.Route
			explicit = firstConfigured(explicit, proposal.Route.NodeID)
			require(explicit != "", 400, "select a device")
		}
		route := a.routeWorker(ctx, t, p, bot, explicit, choice, bindings)
		if origin.expected != nil && !origin.expected.approves(explicit, route) {
			if origin.Activity != "" {
				settleDecision(ctx, t, p.UserID, sourceSession, origin.Activity, "expired", nil)
			}
			stale = true
			return
		}
		if route.Status == devicePausedCode {
			panic(devicePaused(route.NodeName))
		}
		if route.Status != "ready" {
			panic(executionRouteError{route, dispatchFailure(ctx, t, p.UserID, route)})
		}
		require(strings.TrimSpace(job.Task) != "" && len(job.Task) <= protocol.MaxHostFrameBytes && !strings.ContainsRune(job.Task, 0), 400, "invalid task")
		title, description := a.taskCardText(firstConfigured(i.str("title"), i.str("task_title")), i.str("task_description"), job.Task)
		job.TaskID = a.resolveTaskAttachment(ctx, t, p.UserID, bot, i, &call)
		call.checkIngressTarget(job.TaskID)
		job.NodeID = route.NodeID
		job.Engine = route.Engine
		job.SelectionRevision = route.SelectionRevision
		job.ThinkingOnce = route.Engine == protocol.ManagedEngine && choice.ThinkingOnly()
		job.Model, job.Thinking, job.Provider, job.Speed = route.Model, route.Thinking, route.Provider, route.Speed
		node = route.conn
		job.NativeExecution = node.nativeExecution
		job.Permission = route.Permission
		require(job.Permission == "" || node.workerPermissions, 409, "update the device for native permissions")
		require(node.TrustedCloud || job.NativeExecution, 409, "update the device for native execution")
		job.Path = executionDirectory(ctx, t, p, node, job.NodeID, i.str("local_path"))
		autoTask := job.TaskID == ""
		if autoTask {
			job.TaskID = a.insertTask(ctx, t, p.UserID, bot, sourceSession, "doing", input{"title": mustJSON(title), "description": mustJSON(description)})
		}
		var sessionID, messageID any
		if len(origins) > 0 {
			message := id()
			// Publish the initiating message before the Worker can run. The
			// worker/session association and pending-state change commit together.
			if permission == "plain_chat" {
				changed(ctx, t, "UPDATE bot_sessions SET updated_at=now() WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND active_turn_id=$4 AND deleting_at IS NULL", p.UserID, origin.Session, bot, origin.Turn)
				a.sealCardStream(t, p.UserID, origin.Session, origin.Turn)
			} else {
				changed(ctx, t, "UPDATE bot_sessions SET status='running',active_turn_id=NULL,active_turn_expires_at=NULL,last_message_at=now(),last_message_preview=$5,unread_count=unread_count+1,updated_at=now() WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND (active_turn_id=$4 OR ($6 AND active_turn_id IS NULL)) AND deleting_at IS NULL", p.UserID, origin.Session, bot, origin.Turn, localized(userLanguage(ctx, t, p.UserID), "任务已提交", "Task submitted"), origin.Activity != "")
				exec(ctx, t, "UPDATE session_messages SET status='sent' WHERE session_id=$1 AND turn_id=$2 AND role='user' AND status='sending'", origin.Session, origin.Turn)
				if origin.Activity != "" {
					settleDecision(ctx, t, p.UserID, origin.Session, origin.Activity, "confirmed", nil)
				}
			}
			// Keep the turn's audience with the durable dispatch. A reaper or a
			// restarted Core has neither the runtime reply nor its in-memory grant.
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at,history_audience)
				VALUES($1,$2,'assistant','',jsonb_build_object('activity_turn_id',$3::text,'device_dispatch',true),clock_timestamp(),$4)`,
				message, origin.Session, origin.Turn, origin.historyAudience)
			sessionID, messageID = origin.Session, message
		}
		var parent, grant string
		source := originOwner
		callback := len(origins) > 0 && scheduleBool(i, "need_callback", true)
		if len(origins) > 0 {
			if issued {
				parent = call.delegationParent(ctx, t)
			} else {
				parent = turnCollaboration(ctx, t, p.UserID, sourceSession, origins[0].Turn)
			}
			if parent != "" {
				var root string
				must(t.QueryRowContext(ctx, "SELECT root_id FROM task_cards WHERE user_id=$1 AND id=$2", p.UserID, parent).Scan(&root))
				requireCardBudget(ctx, t, p.UserID, root)
			}
			if issued {
				source, grant = call.origin(), call.IngressID
			}
		}
		var images []turnImage
		if g := call.images; g != nil {
			require(g.Recipient == "" && g.Bot == bot && g.Session == sourceSession && g.Target == job.NodeID && (len(g.Images) == 0 || node.workerImages) && node.generation == g.Generation && (pass.direct || call.SourceTaskID == job.TaskID), 409, "image_target_changed")
			g.check(ctx, t, p)
			images = g.Images
			if g.Source != g.Target {
				images = g.copies()
				for _, im := range images {
					changed(ctx, t, `UPDATE session_intent_receipts SET result_id=$5 WHERE user_id=$1 AND session_id=$2 AND intent_key=$3 AND result_id=$4 AND scope='image-copy'`, p.UserID, sourceSession, im.ID, call.SourceMessageID, job.ID)
				}
			}
			if len(g.Documents) > 0 {
				changed(ctx, t, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{document_inputs}',$2) WHERE id=$1`, messageID, string(mustJSON(g.Documents)))
			}
		} else if call.host != nil && call.host.n.host.node == job.NodeID && node.workerImages {
			if i["attachments"] == nil && pass.direct {
				images = call.host.images
			} else {
				images = call.selectedImages(ctx, t, i, true)
			}
			if len(images) > 0 {
				imageDelivery{Bot: bot, Session: sourceSession, Message: call.SourceMessageID, Source: job.NodeID, Cache: call.host.imageCache, Images: images}.check(ctx, t, p)
			}
		} else if raw := i["attachments"]; raw != nil {
			var selected []string
			require(json.Unmarshal(raw, &selected) == nil && selected != nil && len(selected) == 0, 409, "image_unavailable")
		}
		if grant == "" && sourceSession != "" && node.chatUploads && (job.NativeExecution || len(images) > 0) {
			job.SessionID = sourceSession
			job.CacheID = sessionDirectory(ctx, t, job.UserID, job.BotID, sourceSession, job.NodeID)
		}
		var attachments []json.RawMessage
		if g := call.images; g != nil {
			for _, d := range g.Documents {
				attachments = append(attachments, d.publicRef())
			}
		}
		if len(images) > 0 {
			job.Images = imageResources(ctx, t, job.UserID, job.BotID, job.SessionID, job.NodeID, job.CacheID, images)
			for _, image := range images {
				attachments = append(attachments, image.publicRef())
			}
			changed(ctx, t, `UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{image_inputs}',$2) WHERE id=$1`, messageID, string(mustJSON(images)))
		}
		if len(attachments) > 0 {
			exec(ctx, t, "SELECT set_config('paico.attachments',$1,true)", string(mustJSON(attachments)))
		}
		if refs == nil {
			refs = []string{}
		}
		exec(ctx, t, "SELECT set_config('paico.grant',$1,true),set_config('paico.callback',$2,true),set_config('paico.refs',$3,true)", grant, fmt.Sprint(callback), string(mustJSON(refs)))
		exec(ctx, t, "INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,local_path,model,thinking,session_id,message_id,task_title,task_description,task_id,collaboration_id,root_origin,provider,speed,permission) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,nullif($14,''),nullif($15,''),$16,$17,$18,$19)", p.UserID, job.ID, bot, job.NodeID, job.Engine, job.Task, job.Path, job.Model, job.Thinking, sessionID, messageID, title, description, job.TaskID, parent, source, job.Provider, job.Speed, job.Permission)
		if (autoTask || origin.autoImageTask) && sourceSession != "" && source == originOwner && grant == "" {
			exec(ctx, t, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,event_type)
 SELECT user_id,task_id,task_epoch,id,'system','dispatch.auto' FROM workers WHERE user_id=$1 AND id=$2`, p.UserID, job.ID)
		}
		touchTask(ctx, t, p.UserID, job.TaskID, sourceSession)
		syncWorkerActivity(ctx, t, p.UserID, job.ID, sourceSession, "queued", job.TaskID, false)
		job.Skills = bindWorkerSkills(ctx, t, p.UserID, bot, job.ID)
		if supplement != "" {
			require(len(mustJSON(job))+len(mustJSON(supplement)) < protocol.MaxHostFrameBytes-1024, 413, "TOO_LARGE: device attachment frame")
		}
		requireNotDraining(ctx, t, p.UserID, job.NodeID, job.NodeID)
		require(len(refs) == 0 || node.host != nil && len(node.secretPublicKey) == 32, 409, "update the device to use secrets")
		receipt.save(ctx, t, job.ID)
	})
	if stale {
		fail(409, "ROUTE_CHANGED: "+localized(userLanguage(ctx, a.db, p.UserID), "设备或执行配置已变化，请重新选择后发起。", "Device or execution settings changed. Choose again and resubmit."))
	}
	if len(origins) == 1 {
		o := origins[0]
		if o.replayed != nil {
			*o.replayed = replayed
		}
	}
	if replayed {
		return job
	}
	var sendErr error
	if call.IngressID != "" && !ingressLive(ctx, a.db, call) {
		sendErr = context.Canceled
	} else if !exists(ctx, a.db, `SELECT FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id) WHERE w.user_id=$1 AND w.id=$2 AND w.status='queued' AND n.online AND n.connection_id=$3`, p.UserID, job.ID, node.generation) {
		sendErr = context.Canceled
	} else {
		wire := job
		wire.Task += supplement
		sendErr = node.send(protocol.Message{Type: "dispatch", Job: &wire})
	}
	if err := sendErr; err != nil {
		log.Printf("event=worker_dispatch class=delivery_failed worker_id=%s elapsed_ms=%d attempt=1", job.ID, time.Since(started).Milliseconds())
		failed := false
		tx(context.WithoutCancel(ctx), a.db, func(t *sql.Tx) {
			userLock(context.WithoutCancel(ctx), t, p.UserID)
			lang := userLanguage(ctx, t, p.UserID)
			summary := localized(lang, "设备连接中断，任务未送达", "The device disconnected before receiving the task.")
			res, err := t.ExecContext(context.WithoutCancel(ctx), "UPDATE workers SET status='failed',log_summary=$3,failure=$4,updated_at=now() WHERE user_id=$1 AND id=$2 AND status='queued'", p.UserID, job.ID, summary, workerFailureJSON("device_offline", summary, lang))
			must(err)
			count, err := res.RowsAffected()
			must(err)
			if count > 0 {
				syncWorker(context.WithoutCancel(ctx), t, p.UserID, job.ID)
				failed = true
			}
		})
		if failed {
			a.cleanupDeletedSkills(context.WithoutCancel(ctx), p.UserID)
		}
		if failed && len(origins) > 0 {
			a.collaborationDispatcher().signal()
		}
		if err == errDevicePaused {
			panic(devicePaused(node.name))
		}
		if len(origins) == 0 {
			fail(503, "task delivery failed")
		}
	}
	return job
}

// The exact versions we send are the ones pinned by this statement. A
// concurrent edit cannot change a reference manifest after selection.
func bindWorkerSkills(ctx context.Context, t *sql.Tx, user, bot, worker string) []protocol.Skill {
	rows, err := t.QueryContext(ctx, `WITH selected AS MATERIALIZED (
        SELECT s.id,s.name,s.description,v.version,v.content_hash,v.references_manifest FROM skills s
        JOIN bot_skills b ON (b.user_id,b.skill_id)=(s.user_id,s.id)
        JOIN LATERAL (SELECT version,content_hash,references_manifest FROM skill_versions
            WHERE user_id=s.user_id AND skill_id=s.id ORDER BY version DESC LIMIT 1) v ON true
        WHERE s.user_id=$1 AND b.bot_id=$2 AND s.deleted_at IS NULL AND NOT s.builtin AND s.scope IN ('worker','both')
    ), pinned AS (
        INSERT INTO worker_skills(user_id,worker_id,skill_id,version)
        SELECT $1,$3,id,version FROM selected RETURNING skill_id)
    SELECT s.* FROM selected s JOIN pinned p ON p.skill_id=s.id ORDER BY s.id`, user, bot, worker)
	must(err)
	defer rows.Close()
	skills := []protocol.Skill{}
	for rows.Next() {
		var s protocol.Skill
		var refs []byte
		must(rows.Scan(&s.ID, &s.Name, &s.Description, &s.Version, &s.Hash, &refs))
		must(json.Unmarshal(refs, &s.References))
		skills = append(skills, s)
	}
	must(rows.Err())
	return skills
}

func (a *app) dispatchHTTP(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	a.requireOwner(r)
	i := readInput(w, r)
	scheduleFields(i, "task", "task_id", "task_code", "title", "task_title", "task_description", "node_id", "account_id", "engine", "provider", "model", "thinking", "local_path", "secret_refs")
	job := a.dispatch(r.Context(), p, safeID(r.PathValue("id")), i, "full")
	jsonOut(w, 202, map[string]any{"worker_id": job.ID, "user_id": p.UserID, "bot_id": job.BotID, "task_id": job.TaskID, "node_id": job.NodeID, "engine": job.Engine, "model": job.Model, "thinking": job.Thinking, "provider": job.Provider, "speed": job.Speed, "permission": job.Permission})
}

// The path belongs to the device, not to Core's operating system.
// Check syntax here; existence and system permissions are still checked by the node.
func deviceDirectoryPath(value string) (string, bool) {
	if value == "" || strings.ContainsRune(value, 0) {
		return "", false
	}
	if len(value) >= 3 && ((value[0] >= 'A' && value[0] <= 'Z') || (value[0] >= 'a' && value[0] <= 'z')) &&
		value[1] == ':' && (value[2] == '\\' || value[2] == '/') {
		tail := strings.ReplaceAll(value[2:], "\\", "/")
		if strings.Contains(tail, ":") || tail == "/" || path.Clean(tail) != tail {
			return "", false
		}
		return value[:2] + strings.ReplaceAll(tail, "/", "\\"), true
	}
	return value, strings.HasPrefix(value, "/") && value != "/" && path.Clean(value) == value
}

const workerSelect = `SELECT w.user_id,w.id,w.bot_id,w.node_id,w.engine,w.task,w.local_path,w.status,w.log_summary,w.failure,
 w.created_at,w.updated_at,w.provider,w.model,w.thinking,w.session_id,w.message_id,w.collaboration_id,w.task_id,w.started_at,
 CASE WHEN w.status IN ('queued','running') THEN ` + workerStopID + ` END AS stop_id,
 COALESCE((SELECT json_agg(ws.skill_id||'@'||ws.version::text ORDER BY ws.skill_id,ws.version) FROM worker_skills ws JOIN skills s ON (s.user_id,s.id)=(ws.user_id,ws.skill_id) WHERE ws.user_id=w.user_id AND ws.worker_id=w.id AND NOT s.builtin),'[]') AS skills FROM workers w WHERE w.user_id=$1`

func (a *app) workers(w http.ResponseWriter, r *http.Request) {
	p, ctx := who(r), r.Context()
	args := []any{p.UserID}
	q := workerSelect
	if k := r.PathValue("id"); k != "" {
		jsonOut(w, 200, one(ctx, a.db, q+" AND w.id=$2", append(args, safeID(k))...))
		return
	}
	jsonOut(w, 200, many(ctx, a.db, q+" ORDER BY created_at DESC LIMIT 500", args...))
}
func (a *app) downloadSkill(w http.ResponseWriter, r *http.Request) {
	v, err := strconv.Atoi(r.PathValue("version"))
	require(err == nil && v > 0, 400, "invalid version")
	m := protocol.Message{WorkerID: safeID(r.PathValue("id")), SkillID: safeID(r.PathValue("skill")), Version: v, Path: r.URL.Query().Get("file")}
	body, hash := a.workerSkillFile(r.Context(), who(r), "", "", m)
	contentType := "text/plain; charset=utf-8"
	if m.Path != "" {
		contentType = "application/octet-stream"
	}
	w.Header().Set("Content-Type", contentType)
	w.Header().Set("X-Content-SHA256", hash)
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(body))
}

func (a *app) managedSkill(ctx context.Context, p actor, node, generation string, m protocol.Message) (reply protocol.Message) {
	reply = protocol.Message{Type: protocol.WorkerSkill, RequestID: m.RequestID, WorkerID: m.WorkerID}
	// A missing or corrupt file fails this worker, not the shared connection.
	defer func() {
		if recover() != nil {
			reply.Error = "skill_unavailable"
		}
	}()
	body, _ := a.workerSkillFile(ctx, p, node, generation, m)
	reply.Data = []byte(body)
	return reply
}

func (a *app) workerSkillFile(ctx context.Context, p actor, node, generation string, m protocol.Message) (body, hash string) {
	var raw []byte
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		err := t.QueryRowContext(ctx, `SELECT sv.content,sv.content_hash,sv.references_manifest FROM worker_skills ws
			JOIN skill_versions sv ON (ws.user_id,ws.skill_id,ws.version)=(sv.user_id,sv.skill_id,sv.version)
			JOIN skills s ON (s.user_id,s.id)=(ws.user_id,ws.skill_id) AND NOT s.builtin
			JOIN workers w ON (w.user_id,w.id)=(ws.user_id,ws.worker_id)
			JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
			WHERE ws.user_id=$1 AND ws.worker_id=$2 AND ws.skill_id=$3 AND ws.version=$4
			AND n.owner_subject=$5 AND w.status IN ('queued','running','waiting_user')
			AND ($6='' OR (w.node_id=$6 AND n.connection_id=$7 AND n.online AND w.engine='managed' AND w.status='running'))`, p.UserID, m.WorkerID, m.SkillID, m.Version, p.Subject, node, generation).Scan(&body, &hash, &raw)
		require(err != sql.ErrNoRows, 404, "skill version not available to this task")
		must(err)
		if name := m.Path; name != "" {
			require(skillRelativePath(name), 400, "invalid skill file path")
			var refs []protocol.SkillReference
			must(json.Unmarshal(raw, &refs))
			found := false
			for _, ref := range refs {
				if ref.Path == name {
					files := readSkillFiles(skillDirectory(a.root, p.UserID, "skill-files", m.SkillID, strconv.Itoa(m.Version)), []protocol.SkillReference{ref})
					body = string(files[name])
					hash = ref.Hash
					found = true
					break
				}
			}
			require(found, 404, "skill file not found")
		}
	})
	return body, hash
}

func deviceFailure(lang, reason string) string {
	switch reason {
	case "执行器报告任务失败，未完成交付":
		return localized(lang, reason, "The device reported that the task failed.")
	case "DEVICE_SANDBOX_FAILED", "设备执行环境无法启动沙箱，请联系管理员检查运行环境":
		return localized(lang, "设备执行环境无法启动沙箱，请联系管理员检查运行环境", "Could not start the device sandbox. Contact the administrator.")
	case "DEVICE_APPROVAL_REQUIRED", "设备执行器无法在非交互模式下完成工具审批":
		return localized(lang, "设备执行器无法在非交互模式下完成工具审批", "The device cannot approve tool access in non-interactive mode.")
	case "DEVICE_WRITE_FAILED", "设备未能写入目标文件":
		return localized(lang, "设备未能写入目标文件", "The device could not write the target file.")
	}
	// Do not machine-translate free-form model output.
	if en, ok := messageEN[reason]; ok {
		return localized(lang, reason, en)
	}
	if zh, ok := messageZH[reason]; ok {
		return localized(lang, zh, reason)
	}
	return reason
}
func normalizeWorkerResult(status, summary string) (string, string) {
	if status == "succeeded" {
		if failure := protocol.WorkerSummaryFailure(summary); failure != "" {
			// The summary is sanitized again at the storage boundary. Preserve
			// the device's evidence, including any original process exit code.
			return "failed", failure
		}
	}
	return status, summary
}

func detectedEngines(input *[]string) ([]string, bool) {
	detected := []string{}
	if input == nil {
		return detected, true
	}
	seen := map[string]bool{}
	for _, e := range *input {
		if seen[e] {
			continue
		}
		if !validAgentKind(e) {
			return nil, false
		}
		seen[e] = true
		detected = append(detected, e)
	}
	return detected, true
}
