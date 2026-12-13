package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func TestLoginContextResumesEachOriginalTransactionAfterAnotherTabSignsIn(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"}, testClient(testClientID, testClientSecret, testClientRedirectURI))
	client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	first := ssoLoginChallenge(t, client, server.URL, testClientID, testClientRedirectURI, "")
	second := ssoLoginChallenge(t, client, server.URL, testClientID, testClientRedirectURI, "")
	if first == second {
		t.Fatal("tabs share a transaction")
	}
	check := func(challenge, cookie string) (int, map[string]any) {
		t.Helper()
		r := httptest.NewRequest("GET", "/oauth2/login-context?login_challenge="+url.QueryEscape(challenge), nil)
		if cookie != "" {
			r.AddCookie(&http.Cookie{Name: identity.ssoSessionCookieName(), Value: cookie})
		}
		w := httptest.NewRecorder()
		identity.handleLoginContext(w, r)
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("login context must not be cached")
		}
		var payload map[string]any
		if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
			t.Fatal(err)
		}
		return w.Code, payload
	}
	if code, payload := check(second, ""); code != 200 || payload["status"] != "login_required" {
		t.Fatalf("before login: %d %v", code, payload)
	}
	now := time.Now()
	user, err := identity.store.FindOrCreateUserByIdentifier("context-"+randomDigits(8)+"@example.com", now, true)
	if err != nil {
		t.Fatal(err)
	}
	token := randomToken(32)
	browserID, err := identity.store.newBrowserSession(user.ID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	if err := identity.store.SaveSSOSession(token, SSOSession{BrowserSessionID: browserID, UserID: user.ID, IdentityProvider: "self", AMR: []string{"otp"}, AuthTime: now, CreatedAt: now, LastUsedAt: now, ExpiresAt: now.Add(time.Hour)}); err != nil {
		t.Fatal(err)
	}
	for _, challenge := range []string{first, second} {
		saved, err := identity.store.LoginRequest(challenge, now)
		if err != nil {
			t.Fatal(err)
		}
		for range 2 {
			code, payload := check(challenge, token)
			if code != 200 || payload["status"] != "continue" || payload["continue_url"] != identity.authorizeURL(saved.AuthRequest) {
				t.Fatalf("resume: %d %v", code, payload)
			}
		}
		if _, err := identity.store.LoginRequest(challenge, now); err != nil {
			t.Fatal("observing context consumed authorization transaction")
		}
	}
	if err := identity.store.DeleteSSOSession(token); err != nil {
		t.Fatal(err)
	}
	if code, payload := check(second, token); code != 200 || payload["status"] != "login_required" {
		t.Fatalf("revoked: %d %v", code, payload)
	}
	if code, payload := check("missing", token); code != 409 || payload["error"] != "login_context_expired" {
		t.Fatalf("expired: %d %v", code, payload)
	}
}
