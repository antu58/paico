package app

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestAdminSessionProbe(t *testing.T) {
	a, token, session := renewalFixture(t)
	internal := a.InternalRoutes()
	check := func(cookie string, want int) {
		t.Helper()
		for _, method := range []string{http.MethodGet, http.MethodHead} {
			r := httptest.NewRequest(method, "/internal/admin-session", nil)
			if cookie != "" {
				r.AddCookie(&http.Cookie{Name: a.ssoSessionCookieName(), Value: cookie})
			}
			w := httptest.NewRecorder()
			internal.ServeHTTP(w, r)
			if w.Code != want || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Set-Cookie") != "" || w.Body.Len() != 0 {
				t.Fatalf("%s probe: status %d (want %d), body size %d or unexpected headers", method, w.Code, want, w.Body.Len())
			}
			// Even a Gateway forwarding every path to the public issuer cannot reach the probe.
			public := httptest.NewRecorder()
			a.Routes().ServeHTTP(public, r)
			if public.Code != http.StatusNotFound {
				t.Fatalf("public %s: status %d", method, public.Code)
			}
		}
	}
	check("", 401)
	check(randomToken(32), 401)
	for _, tc := range []struct {
		admin, disabled bool
		status          int
	}{{false, false, 403}, {true, true, 403}, {true, false, 204}, {false, false, 403}} {
		if _, err := a.store.db.Exec(`UPDATE users SET is_admin=$1, disabled=$2 WHERE id=$3`, tc.admin, tc.disabled, session.UserID); err != nil {
			t.Fatal(err)
		}
		check(token, tc.status)
	}
	after, err := a.store.SSOSession(token, time.Now())
	if err != nil || !after.LastUsedAt.Equal(session.LastUsedAt) || !after.ExpiresAt.Equal(session.ExpiresAt) {
		t.Fatal("probe modified session")
	}
	if err := a.store.revokeBrowserSession(session.BrowserSessionID, session.UserID); err != nil {
		t.Fatal(err)
	}
	check(token, 401)
	key := a.store.redisKey("sso_session", tokenHash(token))
	session.ExpiresAt = time.Now().Add(-time.Minute)
	if err := a.store.redis.Set(context.Background(), key, mustJSON(session), time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	check(token, 401)
	if err := a.store.redis.Set(context.Background(), key, "unreadable", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	check(token, 503)
}

func TestAdminSessionDatabaseUnavailable(t *testing.T) {
	a, token, _ := renewalFixture(t)
	if err := a.store.db.Close(); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodGet, "/internal/admin-session", nil)
	r.AddCookie(&http.Cookie{Name: a.ssoSessionCookieName(), Value: token})
	w := httptest.NewRecorder()
	a.InternalRoutes().ServeHTTP(w, r)
	if w.Code != http.StatusServiceUnavailable || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("unavailable database: status %d, cache %q", w.Code, w.Header().Get("Cache-Control"))
	}
}
