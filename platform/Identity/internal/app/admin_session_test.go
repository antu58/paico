package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestInternalAdminSession(t *testing.T) {
	isolateTestDatabase(t)
	a, token, session := renewalFixture(t)
	handler := a.Routes()
	check := func(value string, want int) {
		t.Helper()
		for _, method := range []string{"GET", "HEAD"} {
			r := httptest.NewRequest(method, "/internal/admin-session", nil)
			if value != "" {
				r.AddCookie(&http.Cookie{Name: a.ssoSessionCookieName(), Value: value})
			}
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != want || w.Body.Len() != 0 || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Set-Cookie") != "" {
				t.Fatalf("%s status=%d, want %d with empty body, no-store and no Set-Cookie", method, w.Code, want)
			}
		}
	}
	check("", 401)
	check(randomToken(32), 401)
	check(token, 403)
	setUser := func(disabled bool) {
		t.Helper()
		_, err := a.store.UpdateUser(session.UserID, func(u User) (User, error) {
			u.IsAdmin, u.Disabled = true, disabled
			return u, nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	setUser(true)
	check(token, 403)
	setUser(false)
	check(token, 204)
	after, err := a.store.SSOSession(token, time.Now())
	if err != nil || !after.ExpiresAt.Equal(session.ExpiresAt) || !after.LastUsedAt.Equal(session.LastUsedAt) {
		t.Fatal("probe mutated session")
	}
	for _, expired := range []bool{false, true} {
		invalid := session
		if expired {
			invalid.ExpiresAt = time.Now().Add(-time.Hour)
		} else {
			invalid.UserID = randomToken(16)
		}
		data, err := json.Marshal(invalid)
		if err != nil {
			t.Fatal(err)
		}
		key := randomToken(32)
		if err := a.store.redis.Set(context.Background(), a.store.redisKey("sso_session", tokenHash(key)), data, time.Minute).Err(); err != nil {
			t.Fatal(err)
		}
		check(key, 401)
	}
	if err := a.store.db.Close(); err != nil {
		t.Fatal(err)
	}
	check(token, 503)
	if err := a.store.redis.Close(); err != nil {
		t.Fatal(err)
	}
	check(token, 503)
}
