package main

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestDeviceToolsWebSocket(t *testing.T) {
	f := newAgentProbeFixture(t)
	tool := protocol.DeviceTool{ID: "github", Installed: true, Manageable: true, Name: "private-diagnostic", Version: "private-version"}
	ws := f.connect("computer", true, nil, nil, nil, tool)
	checkDeviceTools(t, f, ws, "computer", tool)
}

func checkDeviceTools(t *testing.T, f *agentProbeFixture, ws *websocket.Conn, node string, tool protocol.DeviceTool) {
	t.Helper()
	base := "/nodes/" + node + "/tools"
	owner := f.p.Subject
	check := func(w *httptest.ResponseRecorder, code int) {
		t.Helper()
		if w.Code != code || strings.Contains(w.Body.String(), "private-") || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("unexpected or unfiltered response (%d)", w.Code)
		}
	}
	check(f.call(owner, "GET", base, "listDeviceTools", ""), 200)
	check(f.call(owner, "POST", base+"/shell/login/start", "startDeviceToolLogin", ""), 404)
	check(f.call("other-subject", "POST", base+"/github/login/start", "startDeviceToolLogin", ""), 404)
	sid := id()
	view := protocol.DeviceToolLogin{SessionID: sid, Tool: "github", Status: "pending", Flow: "device_code", AuthURL: protocol.GitHubDeviceURL, UserCode: "ABCD-1234", ExpiresAt: time.Now().Add(5 * time.Minute)}
	var toolError string
	rpc := func(method, path, op, kind string, code int) string {
		t.Helper()
		ch := make(chan *httptest.ResponseRecorder, 1)
		go func() { ch <- f.call(owner, method, base+path, op, "") }()
		m := readAgentProbeFrame(t, ws)
		if m.Type != kind || m.Tool != "github" || kind == protocol.ToolManage && path != "/github/"+m.Status || !validID.MatchString(m.RequestID) {
			t.Fatal("unexpected command")
		}
		must(ws.WriteJSON(protocol.Message{Type: protocol.ToolResult, RequestID: id(), Error: "private-diagnostic"}))
		must(ws.WriteJSON(protocol.Message{Type: protocol.ToolResult, RequestID: m.RequestID, Tool: m.Tool, Error: toolError, ToolLogin: &view, Tools: []protocol.DeviceTool{tool}}))
		w := <-ch
		check(w, code)
		return w.Body.String()
	}
	check(f.call(owner, "POST", base+"/github/update", "manageDeviceTool", ""), 400)
	check(f.call("other-subject", "POST", base+"/github/install", "manageDeviceTool", ""), 404)
	if tool.Manageable {
		toolError = "busy"
		if !strings.Contains(rpc("POST", "/github/uninstall", "manageDeviceTool", protocol.ToolManage, 409), "DEVICE_TOOL_BUSY") {
			t.Fatal("missing busy code")
		}
		toolError = "unavailable"
		if !strings.Contains(rpc("POST", "/github/uninstall", "manageDeviceTool", protocol.ToolManage, 502), "DEVICE_TOOL_UNAVAILABLE") {
			t.Fatal("missing failure code")
		}
		toolError = ""
		for _, op := range []string{"install", "uninstall"} {
			rpc("POST", "/github/"+op, "manageDeviceTool", protocol.ToolManage, 200)
		}
	} else {
		check(f.call(owner, "POST", base+"/github/install", "manageDeviceTool", ""), 409)
	}
	if !strings.Contains(rpc("POST", "/github/login/start", "startDeviceToolLogin", protocol.ToolLoginStart, 200), "ABCD-1234") {
		t.Fatal("missing challenge")
	}
	if !strings.Contains(rpc("GET", "/login/current", "getDeviceToolLogin", protocol.ToolLoginStatus, 200), sid) {
		t.Fatal("session not recovered")
	}
	view.Status = "failed"
	for _, code := range []string{"DEVICE_TOOL_NETWORK", "DEVICE_TOOL_AUTH", "DEVICE_TOOL_RATE_LIMIT", "DEVICE_TOOL_NO_CODE", "private-diagnostic"} {
		view.ErrorCode = code
		got := rpc("GET", "/login/"+sid, "getDeviceToolLogin", protocol.ToolLoginStatus, 200)
		if code == "private-diagnostic" {
			code = "DEVICE_TOOL_LOGIN_FAILED"
		}
		if !strings.Contains(got, code) || strings.Contains(got, "ABCD-") || strings.Contains(got, "login/device") {
			t.Fatal("unsafe failure")
		}
	}
	view.Status = "pending"
	if strings.Contains(rpc("POST", "/github/login/start", "startDeviceToolLogin", protocol.ToolLoginStart, 200), "error_code") {
		t.Fatal("failure on pending session")
	}
	view.AuthURL += "?code=private-code"
	rpc("GET", "/login/"+sid, "getDeviceToolLogin", protocol.ToolLoginStatus, 502)
	view.Status = "canceled"
	if strings.Contains(rpc("POST", "/login/"+sid+"/cancel", "cancelDeviceToolLogin", protocol.ToolLoginCancel, 200), "ABCD-") {
		t.Fatal("canceled login exposed")
	}
	check(f.call(owner, "GET", base+"/login/current", "getDeviceToolLogin", ""), 404)
	tool.LoggedIn = true
	tool.AccountLabel = "sample"
	tool.AccountSource = "gh"
	view.Status = "completed"
	view.Tools = []protocol.DeviceTool{tool}
	if !strings.Contains(rpc("GET", "/login/"+sid, "getDeviceToolLogin", protocol.ToolLoginStatus, 200), `"account_label":"sample"`) {
		t.Fatal("missing completed snapshot")
	}
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", Tools: []protocol.DeviceTool{tool}}))
	readAgentProbeFrame(t, ws)
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", Metrics: &protocol.NodeMetrics{}}))
	readAgentProbeFrame(t, ws)
	rows := string(f.a.nodeProjection(t.Context(), f.p, ""))
	if !strings.Contains(rows, `"account_label":"sample"`) || strings.Contains(rows, "private-") || strings.Contains(rows, "ABCD-") {
		t.Fatal("incorrect projection")
	}
	if exists(t.Context(), f.a.db, `SELECT 1 FROM event_outbox WHERE user_id=$1 AND (payload::text LIKE '%ABCD-%' OR payload::text LIKE '%private-%' OR payload::text LIKE '%login/device%')`, f.p.UserID) {
		t.Fatal("unsafe event")
	}
	tool.LoggedIn = false
	rpc("DELETE", "/github", "logoutDeviceTool", protocol.ToolLogout, 200)
}
