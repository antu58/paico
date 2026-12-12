package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

func TestCloudAgentsLifecycle(t *testing.T) {
	a := platformTestApp(t)
	a.llm = newCatalog(protocol.FuelCatalog{LLMModelList: protocol.LLMModelList{DefaultModel: "bailian/override", DefaultThinking: "xhigh", Data: []protocol.LLMModel{{ID: "bailian/override", DefaultThinking: "xhigh", SupportedThinkingLevels: []string{"low", "xhigh"}}}}})
	ctx := context.Background()
	a.initRecommendedSkills(ctx)
	a.initUser(ctx, "cloud-alice")

	var available, reachable atomic.Bool
	available.Store(true)
	reachable.Store(true)
	var scans, rescans atomic.Int32
	reset := time.Now().Add(4 * time.Hour).UTC().Truncate(time.Second)
	const privatePath = "/root/private/cli"
	const privateKey = "sk-private-cloud-fixture"
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+a.runtimeSecret || r.Method != "POST" {
			t.Error("runtime credential/method mismatch")
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case "/cloud-agents/probe":
			var input struct {
				Rescan *bool `json:"rescan"`
			}
			if json.NewDecoder(r.Body).Decode(&input) != nil || input.Rescan == nil {
				t.Error("invalid probe request")
				w.WriteHeader(400)
				return
			}
			scans.Add(1)
			if *input.Rescan {
				rescans.Add(1)
			}
			if !reachable.Load() {
				jsonOut(w, 503, map[string]string{"error": privatePath + privateKey})
				return
			}
			jsonOut(w, 200, map[string]any{
				"scanned_at": time.Now().UTC(),
				"probes": []any{
					map[string]any{"engine": "codex", "found": false, "available": true, "runnable": true},
					map[string]any{"engine": "agy", "found": true, "available": available.Load(), "runnable": true,
						"reason": privatePath, "path": privatePath, "api_key": privateKey, "version": "agy 1.5.25 " + privatePath,
						"default_model": "group/alpha", "default_thinking": "high",
						"models": []any{
							map[string]any{"id": "group/alpha", "name": "Alpha", "is_default": true, "supported_thinking_levels": []string{"low", "high", "bad"}, "default_thinking": "high"},
							map[string]any{"id": "beta", "name": privateKey, "supported_thinking_levels": []string{"medium"}, "default_thinking": "medium"},
							map[string]any{"id": privatePath, "name": "bad"},
							map[string]any{"id": privateKey, "name": "bad"},
						}},
					map[string]any{"engine": "zcode", "found": true, "available": true, "runnable": true},
					map[string]any{"engine": "unknown", "found": true, "available": true},
				},
				"quotas": map[string]any{"agy": map[string]any{
					"scope": "user", "updated_at": time.Now().UTC(), "label": privatePath, "summary": "Bearer " + privateKey, "credential": privateKey,
					"windows": []any{
						map[string]any{"group": "Alpha", "name": "5小时窗口", "used_percent": 22, "resets_at": reset},
						map[string]any{"group": "Beta", "name": "7天窗口", "used_percent": 40, "resets_at": reset},
						map[string]any{"group": privatePath, "name": "5小时窗口", "used_percent": 10},
						map[string]any{"group": "Expired", "name": "weekly", "used_percent": 20, "resets_at": time.Now().Add(-time.Hour)},
						map[string]any{"group": "Bad", "name": "weekly", "used_percent": 123},
					},
				}},
				"managed_quota": []map[string]any{{
					"provider": "bailian", "plan": "token-plan", "status": "available", "updated_at": time.Now().UTC(),
					"expires_at": time.Now().Add(5 * time.Minute).UTC(), "credential": privateKey, "account": privatePath,
					"windows": []any{
						map[string]any{"name": "5小时窗口", "window_minutes": 300, "used_percent": 0, "resets_at": reset},
						map[string]any{"name": privatePath, "used_percent": 10},
					},
				}},
			})
		default:
			t.Errorf("unexpected runtime path %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	h := a.handler()
	const adminBase = "/api/v1/admin/cloud-agents"
	const nodeBase = "/api/v1/nodes/cloud"
	assertSafe := func(w *httptest.ResponseRecorder) {
		t.Helper()
		for _, bad := range []string{privatePath, privateKey, a.runtimeSecret, "fixture-key", "\"reason\"", "\"api_key\"", "\"credential\""} {
			if strings.Contains(w.Body.String(), bad) {
				t.Fatalf("response exposed private metadata %q: %s", bad, w.Body)
			}
		}
	}
	admin := func(method, suffix, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := callPlatform(t, a, method, adminBase+suffix, "", body, true, status)
		assertSafe(w)
		return w
	}
	callUser := func(subject, method, path, op, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.RemoteAddr = a.gatewayIP + ":1234"
		r.Header.Set("X-Gateway-Authenticated", "true")
		r.Header.Set("X-Gateway-Service", "skiff")
		r.Header.Set("X-Gateway-Operation-ID", op)
		r.Header.Set("X-Gateway-Context-Version", "1")
		r.Header.Set("X-Gateway-Principal-Type", "user")
		r.Header.Set("X-Gateway-Issuer", a.issuer)
		r.Header.Set("X-User-Subject", subject)
		r.Header.Set("X-User-Token-Expires-At", time.Now().Add(time.Hour).Format(time.RFC3339Nano))
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s (%s) expected %d, got %d: %s", method, path, subject, status, w.Code, w.Body)
		}
		assertSafe(w)
		return w
	}
	assertCode := func(w *httptest.ResponseRecorder, code string) {
		t.Helper()
		if platformObject(t, w)["code"] != code {
			t.Fatalf("expected %s: %s", code, w.Body)
		}
	}
	list := func(w *httptest.ResponseRecorder) []adminCloudAgent {
		t.Helper()
		var value struct {
			ScannedAt time.Time         `json:"scanned_at"`
			Reachable bool              `json:"runtime_reachable"`
			Agents    []adminCloudAgent `json:"agents"`
		}
		must(json.Unmarshal(w.Body.Bytes(), &value))
		var engines []string
		for _, agent := range value.Agents {
			engines = append(engines, agent.Engine)
		}
		if !slices.Equal(engines, []string{"pi", "codex", "claude", "agy", "zcode"}) || value.ScannedAt.IsZero() || !value.Reachable {
			t.Fatalf("invalid admin list: %s", w.Body)
		}
		return value.Agents
	}
	initial := list(admin("GET", "", "", 200))
	if !initial[0].IsBuiltin || !initial[0].Protected || !initial[0].Enabled || !initial[0].Available ||
		initial[0].Name != "默认" || initial[0].ModelCount != len(a.llm.models) ||
		len(initial[0].SharedQuota) != 1 || initial[0].SharedQuota[0].Status != "available" || len(initial[0].SharedQuota[0].Windows) != 1 ||
		initial[3].Enabled || !initial[3].Available || initial[3].Version != "1.5.25" || initial[3].ModelCount != 2 ||
		initial[3].Quota == nil || initial[3].Quota.Scope != "shared" || len(initial[3].Quota.Windows) != 2 ||
		initial[3].Quota.Windows[0].Group != "Alpha" || initial[3].Quota.Windows[1].Group != "Beta" {
		t.Fatalf("unexpected sanitized admin list: %+v", initial)
	}
	list(admin("GET", "", "", 200))
	if scans.Load() != 1 || rescans.Load() != 0 {
		t.Fatal("fresh GET needlessly queried runtime")
	}
	a.cloudAgentsMu.Lock()
	a.cloudAgents.checkedAt = time.Now().Add(-61 * time.Second)
	a.cloudAgentsMu.Unlock()
	list(admin("GET", "", "", 200))
	if scans.Load() != 2 {
		t.Fatal("stale cache was not refreshed")
	}
	for _, engine := range []string{"pi", "builtin_pi", "default"} {
		assertCode(admin("DELETE", "/"+engine, "", 409), "BUILTIN_AGENT_PROTECTED")
	}
	assertCode(admin("PATCH", "/pi", `{"enabled":false}`, 409), "DEFAULT_CHAT_ENGINE_IN_USE")
	admin("PATCH", "/pi", `{"enabled":true}`, 200)
	admin("PATCH", "/pi", `{}`, 400)
	admin("DELETE", "/agy", "", 409)
	for _, body := range []string{`{}`, `{"enabled":null}`, `{"enabled":"true"}`, `{"enabled":1}`} {
		admin("PATCH", "/agy", body, 400)
	}
	admin("PATCH", "/unknown", `{"enabled":true}`, 400)
	assertCode(admin("PATCH", "/codex", `{"enabled":true}`, 409), "CLOUD_AGENT_UNAVAILABLE")
	for _, request := range []struct{ method, suffix, body string }{
		{"GET", "", ""}, {"POST", "/rescan", ""}, {"PATCH", "/agy", `{"enabled":true}`}, {"PATCH", "/pi", `{"enabled":false}`}, {"DELETE", "/agy", ""},
	} {
		callPlatform(t, a, request.method, adminBase+request.suffix, "", request.body, false, 403)
		r := httptest.NewRequest(request.method, adminBase+request.suffix, strings.NewReader(request.body))
		r.RemoteAddr = a.gatewayIP + ":1234"
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != 401 {
			t.Fatalf("unauthenticated %s -> %d", request.method, w.Code)
		}
	}
	admin("PATCH", "/agy", `{"enabled":true}`, 200)
	catalogue := callUser("cloud-alice", "GET", "/api/v1/chat-resources", "listChatResources", "", 200)
	if !strings.Contains(catalogue.Body.String(), `"engine":"agy"`) || !strings.Contains(catalogue.Body.String(), "group/alpha") {
		t.Fatal(catalogue.Body)
	}
	if strings.Contains(catalogue.Body.String(), "shared_quota") || strings.Contains(catalogue.Body.String(), "token-plan") {
		t.Fatal("operator quota attached to user resources", catalogue.Body)
	}
	nodes := platformArray(t, callUser("cloud-alice", "GET", nodeBase+"/agents", "listNodeAgents", "", 200))
	if len(nodes) != 1 || nodes[0]["engine"] != "pi" {
		t.Fatal("Bot runtime registered a worker engine", nodes)
	}
	admin("PATCH", "/agy", `{"enabled":false}`, 200)
	catalogue = callUser("cloud-alice", "GET", "/api/v1/chat-resources", "listChatResources", "", 200)
	if strings.Contains(catalogue.Body.String(), `"engine":"agy"`) {
		t.Fatal("disabled engine remains in Bot catalog")
	}
	reachable.Store(false)
	failed := platformObject(t, admin("POST", "/rescan", "", 200))
	groups := failed["agents"].([]any)[0].(map[string]any)["shared_quota"].([]any)
	if failed["runtime_reachable"] != false || groups[0].(map[string]any)["status"] != "stale" {
		t.Fatal(failed)
	}
}

func TestBuiltinCloudAgentPolicyRestoresAcrossSnapshots(t *testing.T) {
	a := platformTestApp(t)
	a.llm = exampleCatalog()
	ctx := context.Background()
	user := a.initUser(ctx, "platform-owner")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", user).Scan(&bot))
	p := actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}
	session := a.createChatSession(ctx, a.db, p, bot, "Existing Pi session")
	exec(ctx, a.db, "UPDATE bot_sessions SET chat_model='fixture/one',chat_thinking='off' WHERE id=$1", session)
	exec(ctx, a.db, "UPDATE node_agents SET model='fixture/one',thinking='off',auth_status='authenticated',ready=true WHERE user_id=$1 AND node_id='cloud' AND engine='pi'", user)
	exec(ctx, a.db, "UPDATE agent_nodes SET online=true WHERE user_id=$1 AND id='cloud'", user)
	a.nodes[nodeKey(user, "cloud")] = &nodeConn{engines: map[string]bool{"pi": true}}
	for _, raw := range []json.RawMessage{a.lookupNodes(ctx, a.db, p, "", true), a.agentList(ctx, p, bot)} {
		if !strings.Contains(string(raw), `"shell":false`) || !strings.Contains(string(raw), "不支持执行 Shell 命令或脚本") {
			t.Fatal("missing cloud Pi file-only capability")
		}
	}

	var externalReady atomic.Bool
	externalReady.Store(true)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jsonOut(w, 200, map[string]any{"scanned_at": time.Now(), "probes": []protocol.AgentProbeStatus{
			{Engine: "agy", Found: true, Available: externalReady.Load(), DefaultModel: "alpha", DefaultThinking: "high",
				Models: []protocol.AgentModelCapability{{ID: "alpha", DefaultThinking: "high", SupportedThinkingLevels: []string{"high"}}}},
		}})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	admin := func(method, route, body string, status int) map[string]any {
		t.Helper()
		return platformObject(t, callPlatform(t, a, method, "/api/v1/admin/"+route, "", body, true, status))
	}
	patch := func(enabled bool, status int) map[string]any {
		t.Helper()
		return admin("PATCH", "cloud-agents/pi", string(mustJSON(map[string]bool{"enabled": enabled})), status)
	}
	replace := func(status int) {
		t.Helper()
		admin("PATCH", "cloud-chat-defaults", `{"engine":"agy","model":"alpha","thinking":"high"}`, status)
	}
	assertPolicy := func(open bool) {
		t.Helper()
		var stored, enabled, ready bool
		must(a.db.QueryRow("SELECT enabled FROM platform_cloud_agents WHERE engine='pi'").Scan(&stored))
		must(a.db.QueryRow("SELECT enabled,ready FROM node_agents WHERE user_id=$1 AND node_id='cloud' AND engine='pi'", user).Scan(&enabled, &ready))
		if stored != open || enabled != open || ready != open || a.cloudAgentSnapshot().builtinOpen() != open {
			t.Fatalf("invalid policy storage/projection, expected open=%t got %t/%t/%t", open, stored, enabled, ready)
		}
		nodes := platformArray(t, callPlatform(t, a, "GET", "/api/v1/nodes/cloud/agents", "listNodeAgents", "", false, 200))
		if (len(nodes) == 1 && nodes[0]["engine"] == "pi") != open {
			t.Fatal(nodes)
		}
		route := a.resolveExecution(ctx, a.db, p, bot, "", "cloud", "pi", "", "")
		if open && (route.Status != "ready" || route.Engine != "pi" || route.Model != "fixture/one" || route.Thinking != "off") ||
			!open && (route.Status != "agent_unavailable" || !strings.Contains(route.Message, "托管已关闭")) {
			t.Fatal(route)
		}
	}
	assertPolicy(true)
	if got := patch(false, 409)["code"]; got != "DEFAULT_CHAT_ENGINE_IN_USE" {
		t.Fatal(got)
	}
	replace(200)
	externalReady.Store(false)
	admin("POST", "cloud-agents/rescan", "", 200)
	patch(false, 409)
	assertPolicy(true)
	externalReady.Store(true)
	admin("POST", "cloud-agents/rescan", "", 200)
	patch(false, 200)
	assertPolicy(false)

	if got := admin("PATCH", "cloud-chat-defaults", `{"engine":"pi"}`, 409)["code"]; got != "CLOUD_BUILTIN_CLOSED" {
		t.Fatal(got)
	}
	if d := a.platformChatDefaults(); d != (platformChatDefaults{"agy", "alpha", "high"}) {
		t.Fatal(d)
	}
	if target, err := a.resolveBackgroundChatTarget(ctx, a.db, user, bot, session); err != nil || target.Engine != "pi" || target.Model != "fixture/one" {
		t.Fatalf("explicit internal target changed: %+v, %v", target, err)
	}
	if target, err := a.currentCloudChatTarget(); err != nil || target.Engine != "agy" || target.Thinking != "high" {
		t.Fatalf("foreground target changed: %+v, %v", target, err)
	}
	restarted := &app{db: a.db}
	restarted.loadPlatformChatDefaults(ctx)
	if restarted.cloudAgentSnapshot().builtinOpen() || restarted.platformChatDefaults() != a.platformChatDefaults() {
		t.Fatal("restart lost the policy/default")
	}
	newUser := a.initUser(ctx, "owner-joined-while-closed")
	if !exists(ctx, a.db, "SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='cloud' AND engine='pi' AND NOT enabled", newUser) {
		t.Fatal("new user gained access while closed")
	}
	admin("POST", "cloud-agents/rescan", "", 200)
	assertPolicy(false)
	patch(true, 200)
	assertPolicy(true)
	if a.platformChatDefaults().Engine != "agy" {
		t.Fatal("reopening implicitly changed the platform default")
	}
}

func TestCloudAgentsAdminScopes(t *testing.T) {
	a := platformTestApp(t)
	token := func(scope string) string {
		return "header." + base64.RawURLEncoding.EncodeToString(mustJSON(map[string]string{"iss": a.issuer, "scope": scope})) + ".fixture"
	}
	read := token("openid admin:read")
	write := token("openid admin:read admin:write")
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Header.Get("Authorization") {
		case "Bearer " + read, "Bearer " + write:
			jsonOut(w, 200, map[string]bool{"is_admin": true})
		default:
			w.WriteHeader(401)
		}
	}))
	defer identity.Close()
	t.Setenv("IDENTITY_INTERNAL_URL", identity.URL)
	h := a.handler()
	for _, tc := range []struct {
		method, suffix, token, body string
		want                        int
	}{
		{"GET", "", read, "", 200},
		{"POST", "/rescan", read, "", 403},
		{"PATCH", "/agy", read, `{"enabled":false}`, 403},
		{"PATCH", "/pi", read, `{"enabled":false}`, 403},
		{"DELETE", "/agy", read, "", 403},
		{"POST", "/rescan", write, "", 200},
		{"PATCH", "/agy", write, `{"enabled":false}`, 200},
		{"DELETE", "/pi", write, "", 409},
	} {
		for _, trusted := range []bool{false, true} {
			r := httptest.NewRequest(tc.method, "/api/v1/admin/cloud-agents"+tc.suffix, strings.NewReader(tc.body))
			r.RemoteAddr = a.gatewayIP + ":1234"
			r.Header.Set("Authorization", "Bearer "+tc.token)
			if trusted {
				r.Header.Set("X-Gateway-Authenticated", "true")
				r.Header.Set("X-User-Is-Admin", "true")
			}
			w := httptest.NewRecorder()
			h.ServeHTTP(w, r)
			if w.Code != tc.want {
				t.Fatalf("%s %s -> %d expected %d: %s", tc.method, tc.suffix, w.Code, tc.want, w.Body)
			}
		}
	}
}
