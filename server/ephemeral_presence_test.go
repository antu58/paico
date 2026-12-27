package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

func TestBrowserPresenceAndEphemeralTransfers(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	a := platformTestApp(t)
	db := a.db
	subject := "presence-test"
	user := a.initUser(ctx, subject)
	must(migrate(db))
	if exists(ctx, db, "SELECT 1 FROM information_schema.tables WHERE table_schema=current_schema() AND table_name IN ('file_transfers','transfer_signals')") {
		t.Fatal("persistent transfer tables remain")
	}
	if exists(ctx, db, "SELECT FROM agent_nodes WHERE user_id=$1", user) {
		t.Fatal("login created a device")
	}
	bus := &eventbus.Memory{}
	a.liveBus = bus
	hub := &notification.Hub{}
	go hub.Run(ctx, bus)
	go a.runBrowserPresence(ctx)
	until := time.Now().Add(time.Second)
	for !hub.Ready() && time.Now().Before(until) {
		time.Sleep(time.Millisecond)
	}
	service := notification.Service{Hub: hub, PresenceBus: bus, Heartbeat: 25 * time.Millisecond, Authenticate: func(*http.Request) (string, time.Time, bool) { return user, time.Now().Add(time.Minute), true }}
	srv := httptest.NewServer(service.Handler())
	defer srv.Close()
	request, _ := http.NewRequestWithContext(ctx, "GET", srv.URL+"/notifications/stream", nil)
	bid := id()
	request.Header.Set("X-Skiff-Browser-Id", bid)
	request.Header.Set("X-Skiff-Browser-Name", "Chrome / macOS")
	const browserOS = "macOS 26.2 <b>fixture</b>"
	request.Header.Set("X-Skiff-Browser-OS", "  "+browserOS+"  ")
	stream, err := srv.Client().Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer stream.Body.Close()
	person := actor{UserID: user, Subject: subject}
	check := func(want bool, osVersion string) {
		t.Helper()
		until := time.Now().Add(5 * time.Second)
		for time.Now().Before(until) {
			var rows []map[string]any
			raw := a.nodeProjection(ctx, person, "")
			if strings.Contains(string(raw), "<b>") {
				t.Fatal("browser OS version was not JSON escaped")
			}
			if json.Unmarshal(raw, &rows) != nil {
				t.Fatal("invalid list")
			}
			present := false
			for _, r := range rows {
				if r["node_id"] == "browser-"+bid {
					present = true
					if r["device_type"] != "browser" || r["is_cloud_pc"] != false || r["ready_for_bots"] != false || r["has_configured_agent"] != false || r["ephemeral"] != true || r["online"] != true || r["supports_file_transfer"] != false || r["supports_agents"] != false || (want && r["os_version"] != osVersion) {
						t.Fatal(r)
					}
				}
			}
			if present == want {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("browser present != %t", want)
	}
	check(true, browserOS)
	for _, endpoint := range []struct {
		path    string
		handler http.HandlerFunc
	}{
		{"/api/v1/nodes", a.agents},
		{"/api/v1/workspace", a.workspaceSnapshot},
	} {
		req := httptest.NewRequest("GET", endpoint.path, nil).WithContext(context.WithValue(ctx, contextKey{}, person))
		w := httptest.NewRecorder()
		recoverHTTP(endpoint.handler).ServeHTTP(w, req)
		if w.Code != http.StatusOK || w.Header().Get("Content-Type") != "application/json" || strings.Contains(w.Body.String(), "<b>") {
			t.Fatalf("%s: %d %s", endpoint.path, w.Code, w.Body.String())
		}
		var raw json.RawMessage = w.Body.Bytes()
		if endpoint.path == "/api/v1/workspace" {
			var snapshot map[string]json.RawMessage
			must(json.Unmarshal(raw, &snapshot))
			raw = snapshot["nodes"]
		}
		var rows []map[string]any
		must(json.Unmarshal(raw, &rows))
		found := false
		for _, row := range rows {
			if row["node_id"] == "browser-"+bid && row["os_version"] == browserOS {
				found = true
			}
		}
		if !found {
			t.Fatalf("%s missing browser OS version: %s", endpoint.path, raw)
		}
	}
	if exists(ctx, db, "SELECT 1 FROM agent_nodes WHERE id LIKE 'browser-%'") || exists(ctx, db, "SELECT 1 FROM event_outbox WHERE resource_id LIKE 'browser-%'") {
		t.Fatal("browser state persisted")
	}
	stream.Body.Close()
	check(false, "")
	raw, _ := json.Marshal(map[string]any{"name": "Safari · iPad", "generation": "fixture", "created_at": time.Now()})
	a.applyBrowserPresence(eventbus.Event{UserID: user, Type: "presence.browser.connected", ResourceID: "browser-" + bid, Payload: raw})
	check(true, "")
	a.cleanBrowserPresence(time.Now().Add(browserTTL + time.Second))
	check(false, "")
}

func TestBrowserPresenceOSVersionChange(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bus := &eventbus.Memory{}
	events, err := bus.Subscribe(ctx)
	if err != nil {
		t.Fatal(err)
	}
	a := &app{liveBus: bus}
	user, node := id(), "browser-"+id()
	person := actor{UserID: user}
	created := time.Now()
	apply := func(osVersion string) {
		raw, _ := json.Marshal(map[string]any{"name": "Safari", "generation": "fixture", "created_at": created, "os_version": osVersion})
		a.applyBrowserPresence(eventbus.Event{UserID: user, Type: "presence.browser.heartbeat", ResourceID: node, Payload: raw})
	}
	check := func(want string) {
		t.Helper()
		raw := a.appendBrowserPresence(person, json.RawMessage("[]"))
		var rows []map[string]any
		if err := json.Unmarshal(raw, &rows); err != nil || len(rows) != 1 || rows[0]["os_version"] != want {
			t.Fatalf("browser rows: %s %v", raw, err)
		}
		select {
		case event := <-events:
			var payload map[string]any
			if err := json.Unmarshal(event.Payload, &payload); err != nil || event.Type != "node.updated" || event.ResourceID != node || payload["os_version"] != want {
				t.Fatalf("node event: %+v %v", event, err)
			}
		default:
			t.Fatal("missing browser node.updated")
		}
	}
	apply(" macOS 26.2\x00\r\n ")
	check("macOS 26.2")
	apply(strings.Repeat("界", 50))
	check(strings.Repeat("界", 42))
	apply(strings.Repeat("界", 50))
	select {
	case event := <-events:
		t.Fatalf("unchanged OS emitted event: %+v", event)
	default:
	}
}
