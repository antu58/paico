package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

func TestPlatformChatDefaultsAdminContract(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	a.loadPlatformChatDefaults(ctx)
	const defaultsPath = "/api/v1/admin/cloud-chat-defaults"
	const agentsPath = "/api/v1/admin/cloud-agents"
	// The route itself, not just the auth helper, must reject unauthenticated
	// and non-admin requests. A read-only administrator cannot PATCH.
	read := "fixture." + base64.RawURLEncoding.EncodeToString(mustJSON(map[string]string{"iss": a.issuer, "scope": "admin:read"})) + ".signature"
	write := "fixture." + base64.RawURLEncoding.EncodeToString(mustJSON(map[string]string{"iss": a.issuer, "scope": "admin:read admin:write"})) + ".signature"
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		jsonOut(w, 200, map[string]bool{"is_admin": token == read || token == write})
	}))
	defer identity.Close()
	t.Setenv("IDENTITY_INTERNAL_URL", identity.URL)
	for _, tc := range []struct {
		method, path, token string
		status              int
	}{
		{"GET", agentsPath, "", 401}, {"GET", agentsPath, "ordinary", 403},
		{"PATCH", defaultsPath, "", 401}, {"PATCH", defaultsPath, "ordinary", 403}, {"PATCH", defaultsPath, read, 403},
		{"PATCH", defaultsPath, write, 409},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"engine":"pi"}`))
		r.RemoteAddr = a.gatewayIP + ":42"
		if tc.token != "" {
			r.Header.Set("Authorization", "Bearer "+tc.token)
		}
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != tc.status {
			t.Fatalf("%s %s expected %d got %d: %s", tc.method, tc.path, tc.status, w.Code, w.Body)
		}
	}
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/cloud-agents/probe" {
			t.Errorf("unexpected probe path %s", r.URL)
			w.WriteHeader(404)
			return
		}
		jsonOut(w, 200, map[string]any{"scanned_at": time.Now(), "probes": []protocol.AgentProbeStatus{
			{Engine: "agy", Found: true, Available: true, Runnable: true, DefaultModel: "alpha", DefaultThinking: "high", Models: []protocol.AgentModelCapability{
				{ID: "alpha", DefaultThinking: "high", SupportedThinkingLevels: []string{"high"}},
				{ID: "beta", DefaultThinking: "low", SupportedThinkingLevels: []string{"low"}},
				{ID: "gemini-4-neon", Name: "Gemini 4 Neon", DefaultThinking: "medium", SupportedThinkingLevels: []string{"low", "medium", "high"}},
				{ID: "gemini-pro-orchestrator-high", Name: "Orchestrator"},
			}},
			{Engine: "codex", Found: true, Available: false},
			{Engine: "zcode", Found: true, Available: true, Runnable: true, DefaultModel: "fixture"},
		}})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	get := func() platformChatDefaultsView {
		t.Helper()
		w := callPlatform(t, a, "GET", agentsPath, "", "", true, 200)
		var out struct {
			Defaults platformChatDefaultsView `json:"chat_defaults"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out.Defaults
	}
	patch := func(body string, status int) platformChatDefaultsView {
		t.Helper()
		w := callPlatform(t, a, "PATCH", defaultsPath, "", body, true, status)
		var out struct {
			Defaults platformChatDefaultsView `json:"chat_defaults"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &out))
		return out.Defaults
	}
	if got := get(); got.Engine != "pi" || got.Available {
		t.Fatal(got)
	}
	patch(`{"engine":"other"}`, 400)
	patch(`{"engine":"pi"}`, 409)
	patch(`{"engine":"codex"}`, 409)
	patch(`{"engine":"agy","model":"absent"}`, 400)
	patch(`{"engine":"agy","model":"gemini-4-neon-max"}`, 400)
	patch(`{"engine":"agy","model":"gemini-4-neon-high","thinking":"xhigh"}`, 400)
	patch(`{"engine":"agy","model":"gemini-pro-orchestrator-high","thinking":"high"}`, 400)
	// Simulate a pre-upgrade database value; reads and dispatch must agree
	// without a data migration or a user resaving the configuration.
	exec(ctx, a.db, `INSERT INTO platform_settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=excluded.value`, platformChatDefaultsKey, `{"engine":"agy","model":"gemini-4-neon-high","thinking":"high"}`)
	a.loadPlatformChatDefaults(ctx)
	if got := get(); got.Model != "gemini-4-neon" || got.Thinking != "high" || got.EffectiveModel != got.Model || got.EffectiveThinking != got.Thinking || !got.Available {
		t.Fatal("stored Agy variant was not normalized", got)
	}
	if target, err := a.currentCloudChatTarget(); err != nil || target.Model != "gemini-4-neon" || target.Thinking != "high" {
		t.Fatal(target, err)
	}
	if got := patch(`{"engine":"agy","model":"gemini-4-neon-high"}`, 200); got.Model != "gemini-4-neon" || got.Thinking != "high" {
		t.Fatal(got)
	}
	if got := patch(`{"engine":"agy","model":"gemini-4-neon-high","thinking":"low"}`, 200); got.Model != "gemini-4-neon" || got.Thinking != "low" {
		t.Fatal(got)
	}
	if got := patch(`{"engine":"agy","model":"gemini-4-neon"}`, 200); got.EffectiveThinking != "medium" {
		t.Fatal(got)
	}
	patch(`{"engine":"agy","model":"beta","thinking":"high"}`, 400)
	patch(`{"engine":"agy","thinking":"low"}`, 400)
	patch(`{"engine":"zcode","model":"custom","thinking":"low"}`, 400)
	patch(`{"engine":"zcode","model":"/root/private"}`, 400)
	if got := patch(`{"engine":"zcode","model":"custom"}`, 200); !got.Available || got.EffectiveModel != "custom" {
		t.Fatal(got)
	}
	if got := patch(`{"engine":"agy","model":"beta"}`, 200); !got.Available || got.EffectiveThinking != "low" || got.Thinking != "" {
		t.Fatal(got)
	}
	if a.cloudAgentSnapshot().enabled["agy"] {
		t.Fatal("chat enabled the cloud computer policy")
	}
	for _, action := range []struct{ method, path, body string }{
		{"POST", agentsPath + "/rescan", ""},
		{"PATCH", agentsPath + "/agy", "{\"enabled\":true}"},
		{"PATCH", agentsPath + "/agy", "{\"enabled\":false}"},
	} {
		response := platformObject(t, callPlatform(t, a, action.method, action.path, "", action.body, true, 200))
		d := response["chat_defaults"].(map[string]any)
		if d["engine"] != "agy" || d["model"] != "beta" || d["available"] != true || d["effective_thinking"] != "low" {
			t.Fatal("device policy or rescan changed platform chat defaults", d)
		}
	}

	persisted := &app{db: a.db}
	persisted.loadPlatformChatDefaults(ctx)
	if persisted.platformChatDefaults() != (platformChatDefaults{Engine: "agy", Model: "beta"}) {
		t.Fatal(persisted.platformChatDefaults())
	}
	user := a.initUser(ctx, "platform-owner")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1 AND kind='secretary' AND chat_engine='agy' AND chat_model='beta'", user).Scan(&bot))
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	// Older member/session snapshots normalize on reads and background target
	// resolution, without modifying the stored history or switching engines.
	exec(ctx, a.db, "UPDATE bots SET chat_engine='agy',chat_model='gemini-4-neon-high',chat_thinking='' WHERE id=$1", bot)
	legacy := a.createBackgroundChatSession(ctx, a.db, p, bot, "Legacy Agy")
	exec(ctx, a.db, "UPDATE bot_sessions SET chat_model='gemini-4-neon-high',chat_thinking='high' WHERE id=$1", legacy)
	if target, err := a.resolveBackgroundChatTarget(ctx, a.db, user, bot, legacy); err != nil || target.Model != "gemini-4-neon" || target.Thinking != "high" {
		t.Fatal(target, err)
	}
	for _, table := range []string{"bots", "bot_sessions"} {
		key := bot
		if table == "bot_sessions" {
			key = legacy
		}
		var got platformChatDefaults
		raw := a.chatPreferenceRow(one(ctx, a.db, "SELECT chat_engine,chat_model,chat_thinking FROM "+table+" WHERE id=$1", key))
		var row map[string]string
		must(json.Unmarshal(raw, &row))
		got = platformChatDefaults{Engine: row["chat_engine"], Model: row["chat_model"], Thinking: row["chat_thinking"]}
		if got != (platformChatDefaults{Engine: "agy", Model: "gemini-4-neon", Thinking: "high"}) {
			t.Fatal(table, got)
		}
		if !exists(ctx, a.db, "SELECT 1 FROM "+table+" WHERE id=$1 AND chat_model='gemini-4-neon-high'", key) {
			t.Fatal("read rewrote history", table)
		}
	}
	// Both new explicit members and sessions ignore the prior Bot defaults.
	exec(ctx, a.db, "UPDATE bots SET chat_engine='pi',chat_model='',chat_thinking='' WHERE id=$1", bot)
	session := a.createChatSession(ctx, a.db, p, bot, "")
	if !exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE id=$1 AND chat_engine='agy' AND chat_model='beta'", session) {
		t.Fatal("session did not snapshot platform defaults")
	}
	newBot := platformObject(t, callPlatform(t, a, "POST", "/api/v1/bots", "create_bots", `{"name":"New Bot"}`, false, 201))["id"]
	if !exists(ctx, a.db, "SELECT 1 FROM bots WHERE id=$1 AND chat_engine='agy' AND chat_model='beta'", newBot) {
		t.Fatal("new member did not snapshot platform defaults")
	}
	if got := platformObject(t, callPlatform(t, a, "PATCH", "/api/v1/bots/"+bot+"/chat-defaults", "updateBotChatDefaults", `{"chat_engine":"pi"}`, false, 409)); got["code"] != "CHAT_DEFAULTS_PLATFORM_MANAGED" {
		t.Fatal(got)
	}
	for _, route := range []struct{ path, op string }{{"/api/v1/chat-resources", "listChatResources"}, {"/api/v1/chat/resources", "listChatResourcesAlias"}} {
		got := platformObject(t, callPlatform(t, a, "GET", route.path, route.op, "", false, 200))
		if got["agents"] == nil || got["llm_usage"] == nil || got["chat_defaults"].(map[string]any)["engine"] != "agy" {
			t.Fatal(got)
		}
	}
	configureModelFixture(t, a, "http://127.0.0.1:1/v1", "fixture-key")
	patch(`{"engine":"pi","model":"absent"}`, 400)
	patch(`{"engine":"pi","thinking":"high"}`, 400)
	if got := patch(`{"engine":"builtin_pi"}`, 200); got.Engine != "pi" || got.Model != "" || got.EffectiveModel != "fixture/two" || got.EffectiveThinking != "off" {
		t.Fatal(got)
	}
	// Change the real resource-service default model and refresh the Core
	// catalogue. A follow-default policy must not freeze the old model.
	var modelID string
	must(a.db.QueryRow("SELECT id FROM platform_llm_models WHERE upstream_id='one'").Scan(&modelID))
	callPlatform(t, a, "PATCH", "/api/v1/admin/llm/models/"+modelID, "", `{"is_default":true}`, true, 200)
	if got := get(); got.Model != "" || got.EffectiveModel != "fixture/one" || !got.Available {
		t.Fatal(got)
	}
	target, err := a.currentCloudChatTarget()
	if err != nil || target.Model != "fixture/one" {
		t.Fatal(target, err)
	}
	// Repeated invalid changes do not mutate the persisted policy.
	persisted.loadPlatformChatDefaults(ctx)
	if persisted.platformChatDefaults() != (platformChatDefaults{Engine: "pi"}) {
		t.Fatal(persisted.platformChatDefaults())
	}
}
