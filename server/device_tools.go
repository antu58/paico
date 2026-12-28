package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const toolUnavailable = "DEVICE_TOOL_UNAVAILABLE: 暂时无法连接第三方工具"

// Called under the node connection fence. Store only
// the public snapshot; the existing node trigger publishes a small invalidation
// (not the contents of metrics). No challenge travels through the database.
func storeDeviceTools(ctx context.Context, q querier, user, node string, tools []protocol.DeviceTool) {
	if len(tools) == 0 {
		return
	}
	exec(ctx, q, `UPDATE agent_nodes SET metrics=jsonb_set(COALESCE(metrics,'{}'),'{tools}',$3::jsonb)
		WHERE user_id=$1 AND id=$2 AND device_type IN ('desktop','server','cloud') AND metrics->'tools' IS DISTINCT FROM $3::jsonb`, user, node, string(mustJSON(protocol.PublicTools(tools, true))))
}

func (n *nodeConn) forwardToolResult(m protocol.Message) {
	n.sessionMu.Lock()
	defer n.sessionMu.Unlock()
	p := n.probePending[m.RequestID]
	if p == nil || p.received || p.ctx.Err() != nil || p.kind == protocol.ProbeAgentsRequest ||
		(p.kind == protocol.DeviceSecrets) != (m.Type == protocol.DeviceSecretsResult) ||
		(p.kind == protocol.ManageCLI) != (m.Type == protocol.ManageCLIResult) ||
		(p.kind == protocol.ResourceRequest) != (m.Type == protocol.ResourceResult) {
		return
	}
	p.received = true
	p.replies <- m
}

func (a *app) deviceToolsAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a.requireOwner(r)
	p, ctx, node := who(r), r.Context(), r.PathValue("nodeId")
	require(validNode.MatchString(node), 404, "device not found")
	require(r.URL.RawQuery == "", 400, "invalid request")
	var owner, kind, generation string
	var online bool
	var raw []byte
	err := a.db.QueryRowContext(ctx, `SELECT owner_subject,device_type,online,COALESCE(connection_id,''),metrics->'tools' FROM agent_nodes WHERE user_id=$1 AND id=$2 AND (device_type<>'cloud' OR host_protocol=1)`, p.UserID, node).Scan(&owner, &kind, &online, &generation, &raw)
	require(!errors.Is(err, sql.ErrNoRows), 404, "device not found")
	must(err)
	require(owner == p.Subject, 403, "device owner mismatch")
	require(hardwareDevice(kind), 409, toolUnavailable)
	tool, sid := r.PathValue("tool"), r.PathValue("session_id")
	const missing = "DEVICE_TOOL_LOGIN_NOT_FOUND: 登录会话不存在"
	if r.Method == "GET" && sid == "current" {
		err := a.db.QueryRowContext(ctx, "SELECT session_id FROM device_tool_logins WHERE user_id=$1 AND node_id=$2 AND expires_at>now()", p.UserID, node).Scan(&sid)
		require(!errors.Is(err, sql.ErrNoRows), 404, missing)
		must(err)
	}
	list := func(tools []protocol.DeviceTool) { jsonOut(w, 200, map[string]any{"node_id": node, "tools": tools}) }
	if r.Method == "GET" && sid == "" {
		var tools []protocol.DeviceTool
		_ = json.Unmarshal(raw, &tools)
		if len(tools) == 0 {
			list([]protocol.DeviceTool{})
		} else {
			list(protocol.PublicTools(tools, online))
		}
		return
	}
	var action, frame string
	if sid != "" {
		safeID(sid)
		tool = "github"
		if r.Method == "POST" {
			action, frame = "cancel", protocol.ToolLoginCancel
		} else {
			action, frame = "status", protocol.ToolLoginStatus
		}
	} else {
		require(protocol.RegisteredTool(tool), 404, "DEVICE_TOOL_NOT_FOUND: 未找到工具")
		if op := r.PathValue("operation"); op != "" {
			require(op == "install" || op == "uninstall", 400, "invalid tool action")
			var tools []protocol.DeviceTool
			_ = json.Unmarshal(raw, &tools)
			require(slices.ContainsFunc(tools, func(t protocol.DeviceTool) bool { return t.ID == tool && t.Manageable }), 409, toolUnavailable)
			action, frame = op, protocol.ToolManage
		} else if r.Method == "DELETE" {
			action, frame = "logout", protocol.ToolLogout
		} else {
			action, frame = "start", protocol.ToolLoginStart
		}
	}
	require(online, 409, "DEVICE_TOOL_OFFLINE: 设备离线")
	var result protocol.DeviceToolLogin
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, node)]
	a.nodesMu.Unlock()
	require(n != nil && n.generation == generation && n.expiresAt.Load() > time.Now().UnixNano(), 409, "DEVICE_TOOL_OFFLINE: 设备离线")
	require(n.toolSupported && (kind != "cloud" || n.TrustedCloud), 409, toolUnavailable)
	m := n.deviceRPC(ctx, protocol.Message{Type: frame, Tool: tool, SessionID: sid, Status: r.PathValue("operation")}, 20*time.Second, "DEVICE_TOOL")
	require(m.Error != "not_found", 404, missing)
	require(m.Error != "busy", 409, "DEVICE_TOOL_BUSY: 该工具正在操作中，请稍后重试")
	require(m.Error == "" && m.Tool == tool, 502, toolUnavailable)
	if frame == protocol.ToolManage || frame == protocol.ToolLogout {
		require(len(m.Tools) > 0, 502, toolUnavailable)
		if action != "install" {
			exec(ctx, a.db, "DELETE FROM device_tool_logins WHERE user_id=$1 AND node_id=$2", p.UserID, node)
		}
		list(protocol.PublicTools(m.Tools, online))
		return
	}
	require(m.ToolLogin != nil, 502, toolUnavailable)
	result = *m.ToolLogin
	require(validID.MatchString(result.SessionID) && (sid == "" || result.SessionID == sid) && result.Tool == tool && result.Flow == "device_code" && !result.ExpiresAt.IsZero() && result.ExpiresAt.Before(time.Now().Add(6*time.Minute)) && slices.Contains([]string{"pending", "completed", "failed", "expired", "canceled"}, result.Status), 502, toolUnavailable)
	result.NodeID = node
	if result.Status != "failed" {
		result.ErrorCode = ""
	} else if !slices.Contains([]string{protocol.ToolNetwork, protocol.ToolRateLimit, protocol.ToolAuth, protocol.ToolNoCode}, result.ErrorCode) {
		result.ErrorCode = protocol.ToolLoginFailed
	}
	if result.Status == "pending" && !result.ExpiresAt.After(time.Now()) {
		result.Status = "expired"
	}
	if result.Status != "pending" {
		result.UserCode, result.AuthURL = "", ""
	} else if result.UserCode != "" || result.AuthURL != "" {
		require(protocol.ValidToolChallenge(result.Tool, result.AuthURL, result.UserCode), 502, toolUnavailable)
	}
	if result.Status == "completed" {
		result.Tools = protocol.PublicTools(result.Tools, online)
		require(slices.ContainsFunc(result.Tools, func(t protocol.DeviceTool) bool { return t.ID == tool && t.LoggedIn }), 502, toolUnavailable)
	} else {
		result.Tools = nil
	}
	if action == "start" && result.Status == "pending" {
		exec(ctx, a.db, `INSERT INTO device_tool_logins SELECT user_id,id,$4,$5 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$3 AND online
			ON CONFLICT(user_id,node_id) DO UPDATE SET session_id=excluded.session_id,expires_at=excluded.expires_at WHERE device_tool_logins.expires_at<=excluded.expires_at`, p.UserID, node, generation, result.SessionID, result.ExpiresAt)
	} else if result.Status != "pending" {
		exec(ctx, a.db, "DELETE FROM device_tool_logins WHERE user_id=$1 AND node_id=$2 AND session_id=$3", p.UserID, node, result.SessionID)
	}
	jsonOut(w, 200, result)
}
