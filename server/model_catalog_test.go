package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestModelCatalogFlights(t *testing.T) {
	answers := make(chan int, 8)
	var probes atomic.Int32
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		probes.Add(1)
		var in map[string]string
		must(json.NewDecoder(r.Body).Decode(&in))
		select {
		case code := <-answers:
			jsonOut(w, code, map[string]any{"models": []modelOption{{ID: "public", Thinking: []string{"high", "private"}}, {ID: "provider/" + in["lease"]}, {ID: "../bad"}}})
		case <-time.After(3 * time.Second):
			t.Error("unexpected blocked request")
		}
	}))
	defer rt.Close()
	a := &app{runtimeURL: rt.URL, runtimeSecret: strings.Repeat("r", 32)}
	var r accountRecord
	r.Owner, r.ID, r.Provider, r.Binding, r.Version = id(), "oauth_anthropic", "anthropic", id(), 1
	key := cloudRevision(r.Owner, r.ID, r.Binding, r.Version)
	finish := func(f *modelFlight, code int) {
		t.Helper()
		answers <- code
		<-f.done
		a.modelLeases.Range(func(_, _ any) bool { t.Fatal("catalog kept a lease"); return false })
	}
	_, first := a.modelCatalog(r, false)
	for range 10 {
		if _, f := a.modelCatalog(r, true); f != first {
			t.Fatal("parallel cold probes")
		}
	}
	finish(first, 200)
	age := func(duration time.Duration) {
		c := &a.modelCatalogs
		c.mu.Lock()
		defer c.mu.Unlock()
		entry := c.entries[key]
		entry.at = time.Now().Add(-duration)
		c.entries[key] = entry
	}
	age(9 * time.Minute)
	for range 2 {
		models, f := a.modelCatalog(r, false)
		if f != nil || string(mustJSON(models)) != `[{"id":"public","thinking":["high"],"chat_thinking":{"state":"unknown"},"exec_thinking":{"state":"unknown"}}]` {
			t.Fatal("SWR blocked or cached private fields")
		}
	}
	_, background := a.modelCatalog(r, true)
	finish(background, 503)
	if len(a.modelCatalogs.entries[key].models) != 1 {
		t.Fatal("failed background probe replaced a valid catalog")
	}
	age(30 * time.Minute)
	if models, f := a.modelCatalog(r, false); models != nil || f == nil {
		t.Fatal("served expired models")
	} else {
		finish(f, 200)
	}
	if probes.Load() != 3 {
		t.Fatal("unexpected probe count", probes.Load())
	}
	r.ID, r.Provider = "key_"+id(), "openai"
	answers <- 200
	a.models(t.Context(), r, false)
	r.Owner, r.ID = id(), "key_"+id()
	a.models(t.Context(), r, false)
	if probes.Load() != 4 {
		t.Fatal("preset catalog not shared by provider")
	}
}

func TestPresetCatalogSave(t *testing.T) {
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("f", 64))
	a := platformTestApp(t)
	a.loadCloudPolicy(t.Context())
	var probes atomic.Int32
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		models := []modelOption{{ID: "first"}}
		if probes.Add(1) > 1 {
			models = append(models, modelOption{ID: "new"})
		}
		jsonOut(w, 200, map[string]any{"models": models})
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	const root = "/api/v1/cloud/agents"
	created := callPlatform(t, a, "POST", providerRoot, "createCloudAccount", `{"name":"test","provider":"deepseek","model":"first","api_key":"fixture-only"}`, true, 201)
	key := platformObject(t, created)["id"].(string)
	for _, model := range []string{"first", "new"} {
		callPlatform(t, a, "PATCH", providerRoot+"/"+key, "updateCloudAccount", `{"model":"`+model+`"}`, true, 204)
	}
	callPlatform(t, a, "PATCH", providerRoot+"/"+key, "updateCloudAccount", `{"enabled":false}`, true, 204)
	callPlatform(t, a, "GET", root+"?account_id="+key, "listUserCloudAgents", "", false, 409)
	if probes.Load() != 2 {
		t.Fatal("preset save missed cache or did not refresh exactly once")
	}
}

func TestGoogleCatalogAPI(t *testing.T) {
	a := platformTestApp(t)
	a.loadCloudPolicy(t.Context())
	user := providerPool
	exec(t.Context(), a.db, `UPDATE users SET cloud_preferences='{"google_binding":"verified"}' WHERE id=$1`, user)
	var mode atomic.Value
	mode.Store("")
	var ordinary, refresh atomic.Int32
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		must(json.NewDecoder(r.Body).Decode(&in))
		if in["engine"] != "agy" || in["user_id"] != user {
			t.Error("wrong probe target")
		}
		p := protocol.AgentProbeStatus{Engine: "agy", Found: true, Available: true, Models: []protocol.AgentModelCapability{{ID: "first"}}}
		if in["validate"] == "true" {
			refresh.Add(1)
			p.Models[0].SupportedThinkingLevels = []string{"high"}
		} else {
			ordinary.Add(1)
		}
		v := mode.Load().(string)
		if v == "empty" {
			p.Models = nil
		}
		if v == "logout" {
			p.Available = false
		}
		out := map[string]any{"binding": "verified", "google": cliEngine{p, p.Available}, "incomplete": v == "timeout"}
		if v == "mismatch" {
			out["binding"] = id()
		}
		jsonOut(w, 200, out)
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	const account = "account_id=oauth_google"
	get := func(query string, code int) {
		t.Helper()
		w := callPlatform(t, a, "GET", "/api/v1/cloud/agents?"+query, "listUserCloudAgents", "", false, code)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("cacheable response")
		}
	}
	for _, bad := range []string{"refresh=1", account + "&", account + "&extra=x", account + "&refresh=0", account + "&refresh=true", account + "&refresh=1&refresh=1", account + "&" + account, "refresh=1&" + account + "&" + account} {
		get(bad, 400)
	}
	owner := a.initUser(t.Context(), "platform-owner")
	events := func() int {
		var n int
		must(a.db.QueryRow("SELECT count(*) FROM event_outbox WHERE user_id=$1 AND resource_id='cloud' AND type='node.updated'", owner).Scan(&n))
		return n
	}
	get(account, 200)
	before := events()
	get(account+"&refresh=1", 200)
	get("refresh=1&"+account, 200)
	if events() != before+1 {
		t.Fatal("changed Google directory should notify once")
	}
	patch := func(thinking string, code int) {
		callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", `{"exec":{"account_id":"oauth_google","model":"first","thinking":"`+thinking+`"}}`, false, code)
	}
	patch("", 204)
	patch("high", 204)
	patch("low", 400)
	if ordinary.Load() != 4 || refresh.Load() != 4 {
		t.Fatal("wrong validation path", ordinary.Load(), refresh.Load())
	}
	for kind, code := range map[string]int{"timeout": 503, "empty": 503, "mismatch": 409, "logout": 409} {
		mode.Store(kind)
		get(account, code)
	}
	exec(t.Context(), a.db, `UPDATE users SET cloud_preferences='{"google_binding":"disconnected"}' WHERE id=$1`, user)
	get(account, 409)
}

func TestPiCatalogAPI(t *testing.T) {
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("f", 64))
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	user := providerPool
	const key = "oauth_anthropic"
	var probes atomic.Int32
	warmed := make(chan struct{})
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var in map[string]string
		must(json.NewDecoder(r.Body).Decode(&in))
		if in["provider"] != "anthropic" || len(in["lease"]) != 64 {
			t.Error("wrong provider or missing lease")
		}
		n := probes.Add(1)
		if n == 1 {
			close(warmed)
		}
		if n == 5 {
			exec(ctx, a.db, "UPDATE cloud_model_accounts SET enabled=false WHERE user_id=$1", user)
			w.WriteHeader(503)
			return
		}
		models := []modelOption{{ID: "first"}}
		if n > 1 {
			models = append(models, modelOption{ID: "new"})
		}
		jsonOut(w, 200, map[string]any{"models": models})
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	ticket := a.issueModelLease(&modelLease{User: user, Account: key, Login: true})
	packet := a.modelPacket(ticket, "login").Seal(nil, nil, []byte(`{"type":"oauth","access":"synthetic"}`), nil)
	req := httptest.NewRequest("POST", "/internal/v1/cloud-model/login", bytes.NewReader(mustJSON(packet)))
	req.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
	req.Header.Set("X-Model-Lease", ticket)
	w := httptest.NewRecorder()
	a.handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal("login", w.Code)
	}
	select {
	case <-warmed:
	case <-time.After(3 * time.Second):
		t.Fatal("missing login prewarm")
	}
	get := func(query string, code int) {
		t.Helper()
		callPlatform(t, a, "GET", "/api/v1/cloud/agents?account_id="+key+query, "listUserCloudAgents", "", false, code)
	}
	get("", 200)
	get("", 200)
	for _, model := range []string{"first", "new"} {
		callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", `{"exec":{"account_id":"oauth_anthropic","model":"`+model+`"}}`, false, 204)
	}
	if probes.Load() != 2 {
		t.Fatal("hit or fallback missed", probes.Load())
	}
	exec(ctx, a.db, "UPDATE cloud_model_accounts SET version=version+1 WHERE user_id=$1", user)
	get("", 200)
	exec(ctx, a.db, "UPDATE cloud_model_accounts SET binding=$2 WHERE user_id=$1", user, id())
	get("", 200)
	get("&refresh=1", 409)
	get("", 409)
	exec(ctx, a.db, "DELETE FROM cloud_model_accounts WHERE user_id=$1", user)
	get("", 404)
	if probes.Load() != 5 {
		t.Fatal("stale revision or invalid account probed")
	}
}
