package main

import (
	"bufio"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

func TestDeviceAliasLifecycle(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	call := func(method, path, op, subject string, body any, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "/api/v1"+path, strings.NewReader(string(mustJSON(body))))
		r.RemoteAddr = a.gatewayIP + ":1234"
		for k, v := range map[string]string{
			"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op,
			"X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1",
			"X-Gateway-Principal-Type": "user", "X-Gateway-Issuer": a.issuer,
			"X-User-Subject": subject, "X-User-Token-Expires-At": time.Now().Add(time.Hour).Format(time.RFC3339Nano),
		} {
			r.Header.Set(k, v)
		}
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s: %d want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w
	}
	patch := func(node string, body map[string]any, status int) map[string]any {
		t.Helper()
		return platformObject(t, call("PATCH", "/nodes/"+node, "updateNode", p.Subject, body, status))
	}
	register := func(node, name, kind string) map[string]any {
		t.Helper()
		return platformObject(t, call("POST", "/nodes/register-device", "registerDevice", p.Subject, map[string]any{
			"node_id": node, "name": name, "device_type": kind, "supports_agents": kind == "desktop" || kind == "server",
		}, 200))
	}
	assertNames := func(row map[string]any, name, alias string) {
		t.Helper()
		if row["name"] != name || row["alias"] != alias {
			t.Fatalf("wrong node names: %v, want name=%q, alias=%q", row, name, alias)
		}
	}

	const node = "alias-desk"
	assertNames(register(node, "Registered", "desktop"), "Registered", "")
	assertNames(patch(node, map[string]any{"alias": "　工作电脑  "}, 200), "Registered", "工作电脑")
	assertNames(register(node, "Renamed OS", "desktop"), "Renamed OS", "工作电脑")
	exec(ctx, a.db, "INSERT INTO node_agents(user_id,node_id,id,engine,name) VALUES($1,$2,$3,'claude','Claude')", p.UserID, node, id())
	combined := patch(node, map[string]any{"alias": strings.Repeat("界", 60), "default_worker_engine": "claude"}, 200)
	assertNames(combined, "Renamed OS", strings.Repeat("界", 60))
	if combined["default_worker_engine"] != "claude" {
		t.Fatal("combined update lost default engine", combined)
	}
	for _, invalid := range []any{nil, 23, true, []any{}, strings.Repeat("界", 61), "bad\nname", "\tname", "name\r", "bad\u0085name", "bad\u2028name", "bad\u0000name"} {
		patch(node, map[string]any{"alias": invalid}, 400)
	}
	// Both fields are optional and an invalid default rolls back an alias edit.
	assertNames(patch(node, map[string]any{"default_worker_engine": nil}, 200), "Renamed OS", strings.Repeat("界", 60))
	patch(node, map[string]any{"alias": "rolled back", "default_worker_engine": "nonexistent"}, 400)
	assertNames(patch(node, map[string]any{}, 200), "Renamed OS", strings.Repeat("界", 60))
	assertNames(patch(node, map[string]any{"alias": "工作电脑"}, 200), "Renamed OS", "工作电脑")

	connect, closeSocket := reauditSocket(t, a, p, "codex")
	ws := connect(node)
	assertNames(patch(node, map[string]any{}, 200), "Device", "工作电脑")
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", Name: "Runner report"}))
	var heartbeat protocol.Message
	must(ws.ReadJSON(&heartbeat))
	if heartbeat.Type != "heartbeat" {
		t.Fatal(heartbeat)
	}
	assertNames(patch(node, map[string]any{}, 200), "Device", "工作电脑")
	closeSocket(ws, node)
	ws = connect(node)
	defer closeSocket(ws, node)
	assertNames(patch(node, map[string]any{}, 200), "Device", "工作电脑")

	for _, device := range []struct{ id, kind, name, alias string }{
		{"cloud", "cloud", "云电脑", "云端工作站"},
		{"apple", "ios", "iPhone", "随身手机"},
		{"android-phone", "android", "Pixel", "安卓手机"},
		{"linux", "server", "Linux", "服务器"},
	} {
		if device.kind != "cloud" {
			assertNames(register(device.id, device.name, device.kind), device.name, "")
		}
		assertNames(patch(device.id, map[string]any{"alias": device.alias}, 200), device.name, device.alias)
	}
	call("PATCH", "/nodes/"+node, "updateNode", "other-user", map[string]any{"alias": "not mine"}, 404)
	assertNames(patch(node, map[string]any{}, 200), "Device", "工作电脑")
	patch("browser-"+strings.Repeat("a", 32), map[string]any{"alias": "Browser"}, 400)

	var rows []map[string]any
	must(json.Unmarshal(call("GET", "/nodes", "listAgents", p.Subject, nil, 200).Body.Bytes(), &rows))
	find := func(rows []map[string]any, key string) map[string]any {
		t.Helper()
		for _, row := range rows {
			if row["node_id"] == key {
				return row
			}
		}
		t.Fatalf("missing device %s: %v", key, rows)
		return nil
	}
	assertNames(find(rows, node), "Device", "工作电脑")
	snapshot := platformObject(t, call("GET", "/workspace", "workspaceSnapshot", p.Subject, nil, 200))
	must(json.Unmarshal(mustJSON(snapshot["nodes"]), &rows))
	assertNames(find(rows, node), "Device", "工作电脑")
	session, turn := a.createChatSession(ctx, a.db, p, bot, "Alias"), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", session, turn)
	f := collaborationFixture{t: t, a: a, ctx: ctx, p: p}
	r := httptest.NewRequest("POST", "/internal/tools/lookup_nodes", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer "+f.cap(p, bot, session, turn))
	w := httptest.NewRecorder()
	a.handler().ServeHTTP(w, r)
	if w.Code != 200 {
		t.Fatal(w.Body)
	}
	must(json.Unmarshal(w.Body.Bytes(), &rows))
	found := find(rows, node)
	assertNames(found, "工作电脑", "工作电脑")
	if found["original_name"] != "Device" {
		t.Fatal(found)
	}
	for _, row := range rows {
		if row["node_id"] == "apple" || row["node_id"] == "android-phone" {
			t.Fatal("mobile device appeared as an execution node", row)
		}
	}
	options := []questionOption{{ID: node, Label: "工作电脑", OriginalName: "Device"}}
	for _, message := range []string{"在工作电脑执行", "在 Device 执行"} {
		if matched := matchNodes(message, options); len(matched) != 1 || matched[0] != node {
			t.Fatal(message, matched)
		}
	}
	route := a.resolveExecution(ctx, a.db, p, bot, "", node, "", "", "")
	if route.NodeName != "工作电脑" {
		t.Fatal(route)
	}
	assertNames(patch(node, map[string]any{"alias": "   "}, 200), "Device", "")
	assertNames(patch("cloud", map[string]any{"alias": ""}, 200), "云电脑", "")
}

func TestDeviceAliasProjectSSE(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	project, worker := id(), id()
	exec(ctx, a.db, "INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Alias project')", p.UserID, project)
	exec(ctx, a.db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'desk',$2,'Original','desktop')", p.UserID, p.Subject)
	exec(ctx, a.db, "INSERT INTO workers(user_id,id,bot_id,user_subject,project_id,node_id,engine,task) VALUES($1,$2,$3,$4,$5,'desk','claude','task')", p.UserID, worker, bot, p.Subject, project)
	// Discard fixture setup events before the live subscribers connect.
	exec(ctx, a.db, "DELETE FROM event_outbox")
	get := func(path, op string) map[string]any {
		return platformObject(t, callPlatform(t, a, "GET", path, op, "", false, 200))
	}
	cursor := get("/api/v1/workspace", "workspaceSnapshot")["cursor"].(string)
	var bus eventbus.Bus = &eventbus.Memory{}
	if addr := os.Getenv("SKIFF_TEST_REDIS_ADDR"); addr != "" {
		bus = eventbus.Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: "skiff:test-device-alias:" + id()}
	}
	hub := &notification.Hub{}
	go hub.Run(ctx, bus)
	for !hub.Ready() {
		select {
		case <-ctx.Done():
			t.Fatal("notification hub not ready")
		case <-time.After(10 * time.Millisecond):
		}
	}
	service := notification.Service{Hub: hub, Authenticate: func(r *http.Request) (string, time.Time, bool) {
		return p.UserID, time.Now().Add(time.Minute), true
	}}
	srv := httptest.NewServer(service.Handler())
	defer srv.Close()
	readers := make([]*bufio.Scanner, 2)
	for i := range readers {
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/notifications/stream", nil)
		must(err)
		res, err := http.DefaultClient.Do(req)
		must(err)
		defer res.Body.Close()
		readers[i] = bufio.NewScanner(res.Body)
		if !readers[i].Scan() || readers[i].Text() != "event: ready" {
			t.Fatal("missing SSE ready", readers[i].Err())
		}
	}
	go eventbus.RunOutbox(ctx, a.db, bus)
	callPlatform(t, a, "PATCH", "/api/v1/nodes/desk", "updateNode", `{"alias":"New alias"}`, false, 200)
	for _, reader := range readers {
		seen := map[string]bool{}
		for len(seen) < 2 && reader.Scan() {
			line := reader.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var e eventbus.Event
			must(json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e))
			switch e.Type {
			case "node.updated":
				if e.UserID != p.UserID || e.ResourceID != "desk" || !strings.Contains(string(e.Payload), "New alias") {
					t.Fatal(e)
				}
				seen[e.Type] = true
			case "project.updated":
				if e.UserID != p.UserID || e.ResourceID != project {
					t.Fatal(e)
				}
				seen[e.Type] = true
			}
		}
		if len(seen) != 2 {
			t.Fatal("missing alias SSE events", seen, reader.Err())
		}
	}
	for _, alias := range []string{"New alias", ""} {
		if alias == "" {
			callPlatform(t, a, "PATCH", "/api/v1/nodes/desk", "updateNode", `{"alias":""}`, false, 200)
		}
		want := firstConfigured(alias, "Original")
		cards := get("/api/v1/projects/"+project+"/active-tasks", "listProjectActiveTasks")["active_tasks"].([]any)
		workspace := get("/api/v1/workspace", "workspaceSnapshot")
		projects := workspace["projects"].([]any)
		delta := get("/api/v1/workspace/delta?since="+url.QueryEscape(cursor), "workspaceDelta")
		cursor = delta["cursor"].(string)
		deltaProjects := delta["projects"].([]any)
		for _, projection := range [][]any{cards, projects[0].(map[string]any)["active_tasks"].([]any), deltaProjects[0].(map[string]any)["active_tasks"].([]any)} {
			if len(projection) != 1 || projection[0].(map[string]any)["node_name"] != want {
				t.Fatal("stale project label", projection)
			}
		}
	}
}
