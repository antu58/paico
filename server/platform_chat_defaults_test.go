package main

import (
	"context"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestProviderAdminContract(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	a.loadCloudPolicy(ctx)
	const defaultsPath = providerRoot + "/defaults"
	const agentsPath = providerRoot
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
		{"PATCH", defaultsPath, write, 400},
	} {
		r := httptest.NewRequest(tc.method, tc.path, strings.NewReader(`{"engine":"unknown"}`))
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
}

func TestProviderDefaultThinking(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	const adjustable = `{"account_id":"oauth_google","model":"adjustable"`
	const fixed = `{"account_id":"oauth_google","model":"fixed"`
	exec(ctx, a.db, `UPDATE users SET cloud_preferences=$2 WHERE id=$1`, providerPool,
		`{"google_binding":"verified","chat_selection":`+adjustable+`,"thinking":""}}`)
	user := a.initUser(ctx, "platform-owner")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", user).Scan(&bot))
	var offline atomic.Bool
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			w.WriteHeader(503)
			return
		}
		io.WriteString(w, `{"binding":"verified","google":{"engine":"agy","found":true,"available":true,"logged_in":true,"models":[{"id":"adjustable","supported_thinking_levels":["low","high"]},{"id":"fixed"}]}}`)
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	patch := func(body string, status int) string {
		t.Helper()
		return callPlatform(t, a, "PATCH", providerRoot+"/defaults", "", body, true, status).Body.String()
	}
	for _, role := range []string{"chat", "exec"} {
		prefix := `{"` + role + `":`
		for _, suffix := range []string{`}}`, `,"thinking":""}}`, `,"thinking":null}}`} {
			if body := patch(prefix+adjustable+suffix, 400); !strings.Contains(body, "思考强度") {
				t.Fatal(body)
			}
		}
		patch(prefix+adjustable+`,"thinking":"medium"}}`, 400)
		patch(prefix+fixed+`,"thinking":"off"}}`, 400)
		patch(prefix+fixed+`,"thinking":""}}`, 400)
	}
	patch(`{"chat":`+fixed+`},"exec":`+adjustable+`}}`, 400)
	offline.Store(true)
	patch(`{"chat":`+adjustable+`,"thinking":"high"}}`, 503)
	offline.Store(false)
	patch(`{"exec":`+fixed+`}}`, 204)
	v := platformObject(t, callPlatform(t, a, "GET", providerRoot, "", "", true, 200))
	if v["chat"].(map[string]any)["model"] != "adjustable" || v["exec"].(map[string]any)["model"] != "fixed" ||
		!exists(ctx, a.db, `SELECT FROM users WHERE id=$1 AND cloud_preferences#>>'{chat_selection,thinking}'=''`, providerPool) {
		t.Fatal("legacy default changed", v)
	}
	patch(`{"chat":`+adjustable+`,"thinking":"high"},"exec":`+adjustable+`,"thinking":"low"}}`, 204)
	if p := readCLI(ctx, a.db, providerPool); p.Chat.Thinking != "high" || p.Exec.Thinking != "low" {
		t.Fatal("missing explicit levels")
	}
	callPlatform(t, a, "PATCH", "/api/v1/bots/"+bot, "update_bots", `{"chat":`+adjustable+`}}`, false, 200)
	callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", `{"exec":`+adjustable+`,"thinking":""}}`, false, 204)
}

func configureTestProvider(a *app, model, thinking string) {
	ctx := context.Background()
	a.loadCloudPolicy(ctx)
	exec(ctx, a.db, `UPDATE users SET cloud_preferences=$2 WHERE id=$1`, providerPool,
		string(mustJSON(map[string]any{"google_binding": "verified", "chat_selection": chatChoice{googleID, model, thinking}})))
}

func (a *app) currentCloudChatTarget() (cloudChatTarget, error) {
	ctx := context.Background()
	p := readCLI(ctx, a.db, providerPool)
	return a.personalChat(ctx, a.db, providerPool, p, *p.Chat)
}
