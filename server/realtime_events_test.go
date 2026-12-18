package main

import (
	"context"
	"database/sql"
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
	"github.com/gorilla/websocket"
)

// Uses an isolated temporary schema, never the running workspace's data.
// Run with SKIFF_TEST_DATABASE_URL pointing to a disposable test PostgreSQL DB.
func TestDeleteGroupedProjectEvents(t *testing.T) {
	f := newCollaborationFixture(t)
	user, group := f.p.UserID, id()
	exec(f.ctx, f.a.db, "INSERT INTO project_groups(user_id,id,name) VALUES($1,$2,'Group')", user, group)
	exec(f.ctx, f.a.db, "UPDATE projects SET group_id=$3 WHERE user_id=$1 AND id=$2", user, f.project, group)
	exec(f.ctx, f.a.db, "DELETE FROM projects WHERE user_id=$1 AND id=$2", user, f.project)
	f.fact(`SELECT FROM event_outbox p JOIN event_outbox g USING(user_id,transaction_id)
		WHERE p.user_id=$1 AND p.type='project.deleted' AND p.resource_id=$2
		AND g.type='project_group.updated' AND g.resource_id=$3 HAVING count(*)=1`, user, f.project, group)
}

func TestCommittedWorkspaceEvents(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL to exercise real PostgreSQL triggers")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	admin, err := sql.Open("postgres", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer admin.Close()
	schema := "notify_test_" + id()
	if _, err = admin.ExecContext(ctx, "CREATE SCHEMA "+schema); err != nil {
		t.Fatal(err)
	}
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	if err != nil {
		t.Fatal(err)
	}
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err = migrate(db); err != nil {
		t.Fatal(err)
	}
	user, subject, project, bot, group, manager, session, msg := id(), "test-subject", id(), id(), id(), id(), id(), id()
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", user, subject)
	exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,online,device_type) VALUES($1,'cloud',$2,'Cloud',true,'cloud')", user, subject)
	app := &app{db: db, root: t.TempDir(), nodes: map[string]*nodeConn{}}

	person := actor{Subject: subject, UserID: user, Expires: time.Now().Add(time.Hour)}
	call := func(handler http.HandlerFunc, method, body, node string, status int) map[string]any {
		t.Helper()
		req := httptest.NewRequest(method, "/", strings.NewReader(body)).WithContext(context.WithValue(ctx, contextKey{}, person))
		req.SetPathValue("nodeId", node)
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		recoverHTTP(handler).ServeHTTP(w, req)
		if w.Code != status {
			t.Fatalf("expected %d got %d: %s", status, w.Code, w.Body.String())
		}
		var data map[string]any
		if status != 204 {
			if err := json.Unmarshal(w.Body.Bytes(), &data); err != nil {
				t.Fatal(err)
			}
		}
		return data
	}
	reg := `{"node_id":"device","name":"Test desktop","allowed_repos":["/fixture/Desktop","/fixture/Desktop","/fixture/Disk"],"device_type":"desktop","supports_agents":true,"supports_file_transfer":true,"os_version":" macOS 15.4\r\n\u0000 "}`
	first := call(app.registerDevice, "POST", reg, "", 200)
	assertRepos := func(row map[string]any) {
		t.Helper()
		if _, ok := row["allowed_repos"]; ok {
			t.Fatalf("legacy field exposed: %v", row["allowed_repos"])
		}
	}
	assertRepos(first)
	assertOS := func(row map[string]any, want string) {
		t.Helper()
		if row["os_version"] != want {
			t.Fatalf("os_version: %q want %q", row["os_version"], want)
		}
	}
	assertOS(first, "macOS 15.4")
	legacy := strings.Replace(reg, `,"os_version":" macOS 15.4\r\n\u0000 "`, "", 1)
	assertOS(call(app.registerDevice, "POST", legacy, "", 200), "macOS 15.4")
	assertOS(call(app.registerDevice, "POST", strings.Replace(reg, "macOS 15.4", "", 1), "", 200), "macOS 15.4")
	assertOS(call(app.registerDevice, "POST", strings.Replace(reg, "macOS 15.4", "macOS 15.5", 1), "", 200), "macOS 15.5")
	call(app.registerDevice, "POST", strings.Replace(legacy, "true}", `true,"os_version":123}`, 1), "", 400)

	// The actual node WS remains contract-compatible. Deletion closes it and
	// rejects old-token reconnects, but explicit login can recreate the node.
	wsServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		app.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, person)))
	}))
	defer wsServer.Close()
	connect := func(osVersion string) *websocket.Conn {
		t.Helper()
		socket, _, err := websocket.DefaultDialer.Dial(strings.Replace(wsServer.URL, "http", "ws", 1), nil)
		if err != nil {
			t.Fatal(err)
		}
		_ = socket.SetReadDeadline(time.Now().Add(time.Second))
		if err := socket.WriteJSON(protocol.Message{Type: "register", UserID: user, NodeID: "device", Name: "Test desktop", OSVersion: osVersion, AllowedRepos: &[]string{"/fixture/Socket", "/fixture/Socket", "", "bad\npath"}, Capabilities: &protocol.DeviceCapabilities{DeviceType: "desktop", SupportsAgents: true, SupportsFileTransfer: true, MCPCapabilities: json.RawMessage(`[]`)}}); err != nil {
			t.Fatal(err)
		}
		return socket
	}
	socket := connect(" macOS 26.2\r\n\x00 ")
	defer socket.Close()
	var registered protocol.Message
	if err := socket.ReadJSON(&registered); err != nil || registered.Type != "registered" {
		t.Fatalf("WS registration failed: %v %+v", err, registered)
	}
	checkNode := func(osVersion string) {
		t.Helper()
		checkRows := func(rows []map[string]any) {
			t.Helper()
			for _, row := range rows {
				if row["node_id"] == "device" {
					assertRepos(row)
					assertOS(row, osVersion)
					return
				}
			}
			t.Fatal("device missing from node list")
		}
		snapshot := call(app.workspaceSnapshot, "GET", "", "", 200)
		var rows []map[string]any
		raw, _ := json.Marshal(snapshot["nodes"])
		must(json.Unmarshal(raw, &rows))
		checkRows(rows)
		req := httptest.NewRequest("GET", "/api/v1/nodes", nil).WithContext(context.WithValue(ctx, contextKey{}, person))
		w := httptest.NewRecorder()
		recoverHTTP(http.HandlerFunc(app.agents)).ServeHTTP(w, req)
		if w.Code != 200 {
			t.Fatalf("nodes returned %d: %s", w.Code, w.Body.String())
		}
		must(json.Unmarshal(w.Body.Bytes(), &rows))
		checkRows(rows)
		rows = nil
		must(json.Unmarshal(app.lookupNodes(ctx, db, person, false), &rows))
		for _, row := range rows {
			if _, ok := row["allowed_repos"]; ok {
				t.Fatal("legacy paths exposed")
			}
		}
	}
	checkNode("macOS 26.2")
	// Reconnecting an older runner must not erase known system metadata.
	socket.Close()
	socket = connect("")
	defer socket.Close()
	if err := socket.ReadJSON(&registered); err != nil || registered.Type != "registered" {
		t.Fatalf("legacy WS registration failed: %v %+v", err, registered)
	}
	checkNode("macOS 26.2")
	heartbeat := func(repos *[]string, osVersion string) {
		t.Helper()
		_ = socket.SetReadDeadline(time.Now().Add(3 * time.Second))
		if err := socket.WriteJSON(protocol.Message{Type: "heartbeat", AllowedRepos: repos, OSVersion: osVersion}); err != nil {
			t.Fatal(err)
		}
		var response protocol.Message
		if err := socket.ReadJSON(&response); err != nil || response.Type != "heartbeat" {
			t.Fatalf("heartbeat: %+v %v", response, err)
		}
	}
	var previousUpdates int
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM event_outbox WHERE user_id=$1 AND resource_id='device' AND type='node.updated'", user).Scan(&previousUpdates))
	heartbeat(&[]string{"/fixture/External"}, "")
	var currentUpdates int
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM event_outbox WHERE user_id=$1 AND resource_id='device' AND type='node.updated'", user).Scan(&currentUpdates))
	if currentUpdates != previousUpdates {
		t.Fatal("ignored directory update emitted node.updated invalidation")
	}
	checkNode("macOS 26.2")
	previousUpdates = currentUpdates
	heartbeat(nil, "  macOS 26.3\r\n ")
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM event_outbox WHERE user_id=$1 AND resource_id='device' AND type='node.updated'", user).Scan(&currentUpdates))
	if currentUpdates != previousUpdates+1 {
		t.Fatal("OS-only update did not emit node.updated invalidation")
	}
	checkNode("macOS 26.3")
	previousUpdates = currentUpdates
	heartbeat(nil, "")
	heartbeat(nil, "\x00\r\n")
	heartbeat(nil, "macOS 26.3")
	must(db.QueryRowContext(ctx, "SELECT count(*) FROM event_outbox WHERE user_id=$1 AND resource_id='device' AND type='node.updated'", user).Scan(&currentUpdates))
	if currentUpdates != previousUpdates {
		t.Fatal("unchanged or empty OS version emitted an unnecessary event")
	}
	checkNode("macOS 26.3")
	// Updating metadata by REST must not clobber a live WS registration.
	assertOS(call(app.registerDevice, "POST", strings.Replace(reg, "macOS 15.4", "macOS 26.4", 1), "", 200), "macOS 26.4")
	checkNode("macOS 26.4")
	heartbeat(&[]string{}, strings.Repeat("界", 50))
	checkNode(strings.Repeat("界", 42))
	exec(ctx, db, "INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Project')", user, project)
	exec(ctx, db, "INSERT INTO project_nodes VALUES($1,$2,'device')", user, project)
	call(app.deleteNode, "DELETE", "", "device", 204)
	if err := socket.ReadJSON(&registered); err == nil {
		t.Fatal("deleted node WS still open")
	}
	stale := connect("")
	defer stale.Close()
	if err := stale.ReadJSON(&registered); err == nil {
		t.Fatal("old token automatically resurrected deleted node")
	}
	if exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='device'", user) {
		t.Fatal("old WS recreated the deleted device")
	}
	if exists(ctx, db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='device'", user) {
		t.Fatal("node agents did not cascade")
	}
	again := call(app.registerDevice, "POST", reg, "", 200)
	oldCreated, _ := time.Parse(time.RFC3339Nano, first["created_at"].(string))
	newCreated, _ := time.Parse(time.RFC3339Nano, again["created_at"].(string))
	if !newCreated.After(oldCreated) {
		t.Fatal("device was not recreated with new created_at")
	}
	if exists(ctx, db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='device'", user) {
		t.Fatal("agent restored without consent")
	}
	exec(ctx, db, "INSERT INTO node_agents(user_id,node_id,id,engine,name) VALUES($1,'device',$2,'codex','Codex')", user, id())
	exec(ctx, db, "UPDATE node_agents SET auth_status='authenticated' WHERE user_id=$1 AND node_id='device'", user)
	exec(ctx, db, "UPDATE projects SET name='Updated' WHERE user_id=$1 AND id=$2", user, project)
	tx(ctx, db, func(tx *sql.Tx) {
		exec(ctx, tx, "INSERT INTO project_groups(user_id,id,name) VALUES($1,$2,'Group')", user, group)
		exec(ctx, tx, "INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Manager','file','avatar.webp')", user, manager)
	})
	exec(ctx, db, "UPDATE project_groups SET name='Updated group' WHERE user_id=$1 AND id=$2", user, group)
	exec(ctx, db, "INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Bot','file','avatar.webp')", user, bot)
	exec(ctx, db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", user, project, bot)
	exec(ctx, db, "UPDATE bots SET avatar='mascot:scallop' WHERE user_id=$1 AND id=$2", user, bot)
	exec(ctx, db, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", session, user, bot)
	tx(ctx, db, func(t *sql.Tx) {
		task := id()
		exec(ctx, t, `INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,'private task','doing')`, user, task, bot, session)
		insertDecision(ctx, t, user, session, "", task, msg, "private message", map[string]any{"kind": "project-relation"}, map[string]any{}, nil)
		settleDecision(ctx, t, user, session, msg, "confirmed", nil)
	})
	exec(ctx, db, "DELETE FROM bots WHERE user_id=$1 AND id=$2", user, bot)
	exec(ctx, db, "DELETE FROM project_groups WHERE user_id=$1 AND id=$2", user, group)
	exec(ctx, db, "DELETE FROM projects WHERE user_id=$1 AND id=$2", user, project)
	rollback, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	exec(ctx, rollback, "INSERT INTO agent_nodes(user_id,id,owner_subject,name) VALUES($1,'rolledback',$2,'Never committed')", user, subject)
	must(rollback.Rollback())
	bus := &eventbus.Memory{}
	events, err := bus.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = eventbus.DispatchBatch(ctx, db, bus); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for len(events) > 0 {
		e := <-events
		if e.UserID != user || e.ResourceID == "rolledback" || strings.Contains(string(e.Payload), "private message") {
			t.Fatalf("invalid event: %+v", e)
		}
		seen[e.Type]++
	}
	for _, kind := range []string{"node.registered", "node.updated", "node.deleted", "node.agent.updated",
		"project.created", "project.updated", "project.deleted", "project_group.created", "project_group.updated", "project_group.deleted",
		"bot.created", "bot.updated", "bot.deleted", "session.updated", "message.created", "question.updated"} {
		if seen[kind] == 0 {
			t.Errorf("missing committed event %s", kind)
		}
	}
	if seen["node.deleted"] != 1 || seen["node.registered"] != 3 {
		t.Fatalf("unexpected node/transfer event counts: %v", seen)
	}
	if exists(ctx, db, "SELECT FROM event_outbox WHERE payload IS NOT NULL OR transaction_id IS NULL") ||
		!exists(ctx, db, "SELECT FROM event_outbox WHERE type='message.created' AND delta_session_id IS NOT NULL") {
		t.Fatal("ACK must retire publication without losing the delta route")
	}
}
