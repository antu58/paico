package main

import (
	"context"
	"encoding/base64"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestProviderAdminContract(t *testing.T) {
	a := platformTestApp(t)
	ctx := context.Background()
	a.loadCloudPolicy(ctx)
	const defaultsPath = providerRoot + "/oauth_google"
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

func (a *app) currentCloudChatTarget() (cloudChatTarget, error) {
	s, defaults := a.chatDefaultsSnapshot()
	target, problem := defaults.resolve(s)
	if problem != nil {
		return target, sessionEngineUnavailable{defaults.Engine}
	}
	return target, nil
}
