package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestDeviceToolsWebSocket(t *testing.T) {
	f := newAgentProbeFixture(t)
	tool := protocol.DeviceTool{ID: "github", Installed: true, Name: "private-diagnostic", Version: "private-version"}
	ws := f.connect("computer", true, nil, nil, nil, tool)
	base := "/nodes/computer/tools"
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
	rpc := func(method, path, op, kind string, code int) string {
		t.Helper()
		ch := make(chan *httptest.ResponseRecorder, 1)
		go func() { ch <- f.call(owner, method, base+path, op, "") }()
		m := readAgentProbeFrame(t, ws)
		if m.Type != kind || m.Tool != "github" || !validID.MatchString(m.RequestID) {
			t.Fatal("unexpected command")
		}
		must(ws.WriteJSON(protocol.Message{Type: protocol.ToolResult, RequestID: id(), Error: "private-diagnostic"}))
		must(ws.WriteJSON(protocol.Message{Type: protocol.ToolResult, RequestID: m.RequestID, Tool: m.Tool, ToolLogin: &view, Tools: []protocol.DeviceTool{tool}}))
		w := <-ch
		check(w, code)
		return w.Body.String()
	}
	if !strings.Contains(rpc("POST", "/github/login/start", "startDeviceToolLogin", protocol.ToolLoginStart, 200), "ABCD-1234") {
		t.Fatal("missing challenge")
	}
	view.AuthURL += "?code=private-code"
	rpc("GET", "/login/"+sid, "getDeviceToolLogin", protocol.ToolLoginStatus, 502)
	check(f.call(owner, "POST", base+"/login/"+sid+"/callback", "submitDeviceToolLogin", `{"callback":"private-code"}`), 409)
	view.Status = "canceled"
	if strings.Contains(rpc("POST", "/login/"+sid+"/cancel", "cancelDeviceToolLogin", protocol.ToolLoginCancel, 200), "ABCD-") {
		t.Fatal("canceled login exposed")
	}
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

func TestCloudToolsOwnerAndProjection(t *testing.T) {
	f := newAgentProbeFixture(t)
	exec(t.Context(), f.a.db, `INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,online) VALUES($1,'cloud',$2,'Cloud','cloud',true)`, f.p.UserID, f.p.Subject)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]string
		if r.URL.Path != "/internal/user-cli/device-tools" || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "Bearer "+f.a.runtimeSecret || json.NewDecoder(r.Body).Decode(&body) != nil || body["user_id"] != f.p.UserID {
			t.Error("unscoped request")
			w.WriteHeader(400)
			return
		}
		if body["action"] == "start" {
			jsonOut(w, 200, protocol.DeviceToolLogin{SessionID: id(), Tool: "github", Flow: "device_code", Status: "pending", ExpiresAt: time.Now().Add(time.Minute)})
			return
		}
		jsonOut(w, 200, map[string]any{"tools": []protocol.DeviceTool{{ID: "github", Installed: true, LoggedIn: true, AccountLabel: "cloud-owner", AccountSource: "gh"}}})
	}))
	defer runtime.Close()
	f.a.runtimeURL = runtime.URL
	f.a.cloudTools(t.Context(), f.p.UserID, true)
	if !strings.Contains(string(f.a.nodeProjection(t.Context(), f.p, "")), "cloud-owner") {
		t.Fatal("missing cloud tool")
	}
	for _, op := range []struct{ method, path, name string }{{"GET", "", "listDeviceTools"}, {"POST", "/github/login/start", "startDeviceToolLogin"}, {"DELETE", "/github", "logoutDeviceTool"}} {
		if w := f.call(f.p.Subject, op.method, "/nodes/cloud/tools"+op.path, op.name, ""); w.Code != 200 {
			t.Fatal(w.Code)
		}
	}
}
