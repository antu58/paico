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
)

func TestCloudAgentsLifecycle(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	a.initRecommendedSkills(ctx)
	a.loadCloudPolicy(ctx)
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
		case "/internal/user-cli/probe":
			jsonOut(w, 200, cliCatalog{})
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
		if !slices.Equal(engines, cloudExternalEngines) || value.ScannedAt.IsZero() || !value.Reachable {
			t.Fatalf("invalid admin list: %s", w.Body)
		}
		return value.Agents
	}
	initial := list(admin("GET", "", "", 200))
	for _, agent := range initial {
		if !agent.Found && (agent.Status != "not_installed" || agent.Enabled || agent.Available) {
			t.Fatalf("unexpected uninstalled agent: %+v", agent)
		}
	}
	if initial[2].Enabled || !initial[2].Available || initial[2].Version != "1.5.25" || initial[2].ModelCount != 2 ||
		initial[2].Quota == nil || initial[2].Quota.Scope != "shared" || len(initial[2].Quota.Windows) != 2 ||
		initial[2].Quota.Windows[0].Group != "Alpha" || initial[2].Quota.Windows[1].Group != "Beta" {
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
	for _, body := range []string{`{}`, `{"enabled":null}`, `{"enabled":"true"}`, `{"enabled":1}`} {
		admin("PATCH", "/agy", body, 400)
	}
	admin("PATCH", "/unknown", `{"enabled":true}`, 400)
	assertCode(admin("PATCH", "/codex", `{"enabled":true}`, 409), "CLOUD_AGENT_UNAVAILABLE")
	for _, request := range []struct{ method, suffix, body string }{
		{"GET", "", ""}, {"POST", "/rescan", ""}, {"PATCH", "/agy", `{"enabled":true}`}, {"PATCH", "/claude", `{"enabled":false}`},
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
	if strings.Contains(catalogue.Body.String(), "group/alpha") || strings.Contains(catalogue.Body.String(), "engine") {
		t.Fatal("worker metadata leaked into the chat directory")
	}
	if strings.Contains(catalogue.Body.String(), "shared_quota") || strings.Contains(catalogue.Body.String(), "token-plan") {
		t.Fatal("operator quota attached to user resources", catalogue.Body)
	}
	nodes := platformArray(t, callUser("cloud-alice", "GET", nodeBase+"/agents", "listNodeAgents", "", 200))
	if len(nodes) != 0 {
		t.Fatal("Bot runtime registered a worker engine", nodes)
	}
	admin("PATCH", "/agy", `{"enabled":false}`, 200)
	catalogue = callUser("cloud-alice", "GET", "/api/v1/chat-resources", "listChatResources", "", 200)
	if strings.Contains(catalogue.Body.String(), `"engine":"agy"`) {
		t.Fatal("disabled engine remains in Bot catalog")
	}
	reachable.Store(false)
	failed := platformObject(t, admin("POST", "/rescan", "", 200))
	if failed["runtime_reachable"] != false {
		t.Fatal(failed)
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
		{"PATCH", "/claude", read, `{"enabled":false}`, 403},
		{"DELETE", "/agy", read, "", 405},
		{"POST", "/rescan", write, "", 200},
		{"PATCH", "/agy", write, `{"enabled":false}`, 200},
		{"DELETE", "/claude", write, "", 405},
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
