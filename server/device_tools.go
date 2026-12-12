package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

const toolUnavailable = "DEVICE_TOOL_UNAVAILABLE: 暂时无法连接第三方工具"

// Called under the physical connection fence or the cloud account lock. Store only
// the public snapshot; the existing node trigger publishes a small invalidation
// (not the contents of metrics). No challenge travels through the database.
func storeDeviceTools(ctx context.Context, q querier, user, node string, tools []protocol.DeviceTool) {
	if len(tools) == 0 {
		return
	}
	exec(ctx, q, `UPDATE agent_nodes SET metrics=jsonb_set(COALESCE(metrics,'{}'),'{tools}',$3::jsonb)
		WHERE user_id=$1 AND id=$2 AND device_type IN ('desktop','server','cloud') AND metrics->'tools' IS DISTINCT FROM $3::jsonb`, user, node, string(mustJSON(protocol.PublicTools(tools, true))))
}

func jsonEqualTools(raw []byte, tools []protocol.DeviceTool) bool {
	var snapshot []protocol.DeviceTool
	return json.Unmarshal(raw, &snapshot) == nil && slices.Equal(snapshot, protocol.PublicTools(tools, true))
}

func (a *app) runtimeToolsUpdated(w http.ResponseWriter, r *http.Request) {
	a.requireRuntimeCredential(r)
	user := safeID(readInput(w, r).str("user_id"))
	require(len(a.cloudTools(r.Context(), user, true)) > 0, 503, toolUnavailable)
	w.WriteHeader(204)
}

func (a *app) cloudTools(ctx context.Context, user string, online bool) []protocol.DeviceTool {
	defer a.toolLocks.lock(user)()
	probeCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	var res struct {
		Tools []protocol.DeviceTool `json:"tools"`
	}
	if a.cliCall(probeCtx, user, "POST", "/device-tools", map[string]string{"action": "list"}, &res) != 200 || len(res.Tools) == 0 {
		return []protocol.DeviceTool{}
	}
	storeDeviceTools(ctx, a.db, user, "cloud", res.Tools)
	return protocol.PublicTools(res.Tools, online)
}

func (n *nodeConn) forwardToolResult(m protocol.Message) {
	n.sessionMu.Lock()
	defer n.sessionMu.Unlock()
	p := n.probePending[m.RequestID]
	if p == nil || p.kind == protocol.ProbeAgentsRequest || p.received || p.ctx.Err() != nil {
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
	err := a.db.QueryRowContext(ctx, `SELECT owner_subject,device_type,online,COALESCE(connection_id,''),metrics->'tools' FROM agent_nodes WHERE user_id=$1 AND id=$2`, p.UserID, node).Scan(&owner, &kind, &online, &generation, &raw)
	require(!errors.Is(err, sql.ErrNoRows), 404, "device not found")
	must(err)
	require(owner == p.Subject, 403, "device owner mismatch")
	require(hardwareDevice(kind) && (node == "cloud") == (kind == "cloud"), 409, toolUnavailable)
	tool, sid := r.PathValue("tool"), r.PathValue("session_id")
	list := func(tools []protocol.DeviceTool) { jsonOut(w, 200, map[string]any{"node_id": node, "tools": tools}) }
	if r.Method == "GET" && sid == "" {
		if node == "cloud" {
			tools := a.cloudTools(ctx, p.UserID, online)
			require(len(tools) > 0, 503, toolUnavailable)
			list(tools)
		} else {
			var tools []protocol.DeviceTool
			_ = json.Unmarshal(raw, &tools)
			if len(tools) == 0 {
				list([]protocol.DeviceTool{})
			} else {
				list(protocol.PublicTools(tools, online))
			}
		}
		return
	}
	var action, frame string
	if sid != "" {
		safeID(sid)
		// Device-code flows have no redirect input. Never read or forward
		// arbitrary stdin, OAuth URLs or a code to gh.
		require(!strings.HasSuffix(r.URL.Path, "/callback"), 409, "DEVICE_TOOL_CALLBACK_UNSUPPORTED: 请在官方授权页输入设备码")
		tool = "github"
		if r.Method == "POST" {
			action, frame = "cancel", protocol.ToolLoginCancel
		} else {
			action, frame = "status", protocol.ToolLoginStatus
		}
	} else {
		require(protocol.RegisteredTool(tool), 404, "DEVICE_TOOL_NOT_FOUND: 未找到工具")
		if r.Method == "DELETE" {
			action, frame = "logout", protocol.ToolLogout
		} else {
			action, frame = "start", protocol.ToolLoginStart
		}
	}
	require(online || node == "cloud" && action != "start", 409, "DEVICE_TOOL_OFFLINE: 设备离线")
	var result protocol.DeviceToolLogin
	if node == "cloud" {
		if action == "logout" {
			defer a.toolLocks.lock(p.UserID)()
		}
		code := a.cliCall(ctx, p.UserID, "POST", "/device-tools", map[string]string{"action": action, "tool": tool, "session_id": sid}, &result)
		require(code != 404, 404, "DEVICE_TOOL_LOGIN_NOT_FOUND: 登录会话不存在")
		require(code != 409, 409, "DEVICE_TOOL_BUSY: 请检查登录状态后再试")
		require(code == 200, 503, toolUnavailable)
	} else {
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(p.UserID, node)]
		a.nodesMu.Unlock()
		require(n != nil && n.generation == generation && n.expiresAt.Load() > time.Now().UnixNano(), 409, "DEVICE_TOOL_OFFLINE: 设备离线")
		require(n.toolSupported, 409, toolUnavailable)
		m := n.deviceRPC(ctx, protocol.Message{Type: frame, Tool: tool, SessionID: sid}, 20*time.Second, "DEVICE_TOOL")
		require(m.Error != "not_found", 404, "DEVICE_TOOL_LOGIN_NOT_FOUND: 登录会话不存在")
		require(m.Error != "busy", 409, "DEVICE_TOOL_BUSY: 请稍后重试")
		require(m.Error == "" && m.Tool == tool, 502, toolUnavailable)
		if action == "logout" {
			result.Tools = m.Tools
		} else {
			require(m.ToolLogin != nil, 502, toolUnavailable)
			result = *m.ToolLogin
		}
	}
	if action == "logout" {
		require(len(result.Tools) > 0, 502, toolUnavailable)
		if node == "cloud" {
			storeDeviceTools(ctx, a.db, p.UserID, node, result.Tools)
		}
		list(protocol.PublicTools(result.Tools, online))
		return
	}
	require(validID.MatchString(result.SessionID) && (sid == "" || result.SessionID == sid) && result.Tool == tool && result.Flow == "device_code" && !result.ExpiresAt.IsZero() && result.ExpiresAt.Before(time.Now().Add(6*time.Minute)) && slices.Contains([]string{"pending", "completed", "failed", "expired", "canceled"}, result.Status), 502, toolUnavailable)
	result.NodeID = node
	if result.Status == "pending" && !result.ExpiresAt.After(time.Now()) {
		result.Status = "expired"
	}
	if result.Status != "pending" {
		result.UserCode, result.AuthURL = "", ""
	} else if result.UserCode != "" || result.AuthURL != "" {
		require(protocol.ValidToolChallenge(result.Tool, result.AuthURL, result.UserCode), 502, toolUnavailable)
	}
	if result.Status == "completed" {
		// The runtime also notifies on completion without an open browser.
		// Reconcile a missed callback from the current account, never an old session.
		if node == "cloud" && len(result.Tools) > 0 && !jsonEqualTools(raw, result.Tools) {
			a.cloudTools(ctx, p.UserID, online)
		}
		result.Tools = protocol.PublicTools(result.Tools, online)
		require(slices.ContainsFunc(result.Tools, func(t protocol.DeviceTool) bool { return t.ID == tool && t.LoggedIn }), 502, toolUnavailable)
	} else {
		result.Tools = nil
	}
	jsonOut(w, 200, result)
}
