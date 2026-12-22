package main

import (
	"database/sql"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestWorkspaceCLINonblocking(t *testing.T) {
	a := platformTestApp(t)
	a.gatewayIP = "127.0.0.1"
	ctx := t.Context()

	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	d := &platformChatDefaults{Engine: "agy", Model: "balanced"}
	prefs := cliPreferences{GoogleBinding: "verified", Chat: d, Exec: d, ExecBinding: digest("verified")}
	exec(ctx, a.db, `UPDATE users SET cloud_preferences=$2::jsonb WHERE id=$1`, providerPool, string(mustJSON(prefs)))
	var calls atomic.Int32
	var unavailable, partial atomic.Bool
	started, release := make(chan struct{}), make(chan struct{})
	unblock := sync.OnceFunc(func() { close(release) })
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/internal/user-cli/probe" {
			t.Error("unexpected runtime request")
		}
		if calls.Add(1) == 1 {
			close(started)
		}
		select {
		case <-release:
		case <-time.After(2500 * time.Millisecond):
			t.Error("workspace waited for the probe")
		}
		if unavailable.Load() {
			w.WriteHeader(503)
			return
		}
		if partial.Load() {
			jsonOut(w, 200, map[string]any{"incomplete": true})
			return
		}
		p := protocol.AgentProbeStatus{Engine: d.Engine, Found: true, Available: true, Runnable: true, Models: []protocol.AgentModelCapability{{ID: d.Model}}}
		jsonOut(w, 200, cliCatalog{Binding: "verified", Google: &cliEngine{AgentProbeStatus: p, LoggedIn: true}})
	}))
	defer runtime.Close()
	defer unblock()
	a.runtimeURL = runtime.URL
	f := agentProbeFixture{a: a, h: a.handler(), p: actor{Expires: time.Now().Add(time.Hour)}}
	notifications := func() int {
		var n int
		must(a.db.QueryRow(`SELECT count(*) FROM event_outbox WHERE user_id=$1 AND type='node.updated' AND resource_id='cloud'`, user).Scan(&n))
		return n
	}
	before := notifications()
	// Only committed projections may start a flight.
	func() {
		defer func() {
			if recover() != "rollback" {
				t.Fatal("expected rollback")
			}
		}()
		tx(ctx, a.db, func(tx *sql.Tx) {
			userLock(ctx, tx, user)
			a.workspaceCloudSetup(ctx, tx, user)
			panic("rollback")
		})
	}()
	if calls.Load() != 0 {
		t.Fatal("rolled back projection probed")
	}
	read := func(method, path, op, body string) map[string]any {
		start := time.Now()
		w := f.call("platform-owner", method, path, op, body)
		elapsed := time.Since(start)
		t.Logf("%s %v", op, elapsed)
		if w.Code != 200 || elapsed >= 200*time.Millisecond {
			t.Errorf("%s status %d after %v", op, w.Code, elapsed)
			return nil
		}
		if method != "GET" {
			return nil
		}
		v := platformObject(t, w)
		s, ok := v["cloud_setup"].(map[string]any)
		if !ok || s["setup_required"] != false || s["chat_selection"] != nil || s["exec_selection"] != nil || s["logged_in_count"] == nil {
			t.Error("configured workspace lost setup or selections")
		}
		return v
	}
	full := read("GET", "/workspace", "workspaceSnapshot", "")
	if full == nil {
		return
	}
	select {
	case <-started:
	case <-time.After(time.Second):
		t.Fatal("no post-commit probe")
	}
	delta := "/workspace/delta?domains=cloud_setup&since=" + full["cursor"].(string)
	var wg sync.WaitGroup
	wg.Go(func() { read("GET", "/workspace", "workspaceSnapshot", "") })
	wg.Go(func() { read("GET", delta, "workspaceDelta", "") })
	wg.Go(func() {
		read("POST", "/nodes/register-device", "registerDevice", `{"node_id":"phone","name":"Phone","device_type":"ios"}`)
	})
	wg.Wait()
	if calls.Load() != 1 || notifications() != before {
		t.Fatal("duplicate flight or premature notification")
	}
	unblock()
	queueEventually(t, func() bool { return notifications() == before+1 })
	changed := read("GET", "/workspace/delta?since="+full["cursor"].(string), "workspaceDelta", "")
	if setup, _ := changed["cloud_setup"].(map[string]any); setup["logged_in_count"] != float64(1) || calls.Load() != 1 {
		t.Fatal("event-triggered delta did not reuse the summary")
	}
	cache := &a.workspaceCLI
	expire := func() {
		cache.mu.Lock()
		cache.users[user].updated = time.Now().Add(-2 * workspaceCLITTL)
		cache.mu.Unlock()
	}
	idle := func() bool {
		cache.mu.Lock()
		defer cache.mu.Unlock()
		return !cache.users[user].inFlight
	}
	expire()
	read("GET", delta, "workspaceDelta", "")
	queueEventually(t, idle)
	if calls.Load() != 2 || notifications() != before+1 {
		t.Fatal("unchanged summary notified")
	}
	// Settings require runtime validation. Dispatch only needs saved preferences.
	unavailable.Store(true)
	callPlatform(t, a, "GET", "/api/v1/cloud/agents", "listUserCloudAgents", "", false, 200)
	// A legacy chat-only write must neither probe nor publish a node change.
	callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", `{"chat":{"account_id":"oauth_google","model":"old"}}`, false, 204)
	if notifications() != before+1 {
		t.Fatal("ignored chat patch published a node change")
	}
	body := string(mustJSON(map[string]any{"exec": a.publicChoice(d)}))
	callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", body, false, 503)
	if _, ok := a.cloudPreference(ctx, a.db, user); !ok || calls.Load() != 4 {
		t.Fatal("dispatch probed or settings skipped validation")
	}
	expire()
	read("GET", delta, "workspaceDelta", "")
	queueEventually(t, idle)
	read("GET", delta, "workspaceDelta", "")
	if calls.Load() != 5 || notifications() != before+1 {
		t.Fatal("probe outage caused retries or a spurious logout")
	}
	unavailable.Store(false)
	partial.Store(true)
	cache.invalidate(user)
	read("GET", delta, "workspaceDelta", "")
	queueEventually(t, idle)
	read("GET", delta, "workspaceDelta", "")
	if calls.Load() != 6 || notifications() != before+1 {
		t.Fatal("partial catalog was interpreted as a logout")
	}
}
