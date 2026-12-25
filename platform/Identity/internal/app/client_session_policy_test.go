package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type policyTokenPayload struct {
	testTokenPayload
	Renewal        string `json:"session_renewal"`
	RefreshExpires int    `json:"refresh_expires_in"`
}

func policyGrant(t *testing.T, a *App, clientID string, source SSOSession) policyTokenPayload {
	t.Helper()
	return policyGrantForAudience(t, a, clientID, source, clientID)
}

func policyGrantForAudience(t *testing.T, a *App, clientID string, source SSOSession, audience string) policyTokenPayload {
	t.Helper()
	code := AuthCode{Code: randomToken(32), ClientID: clientID, UserID: source.UserID,
		BrowserSessionID: source.BrowserSessionID, RedirectURI: testClientRedirectURI,
		Scope: []string{"openid", "profile"}, Audience: audience, AuthTime: time.Now(),
		ExpiresAt: time.Now().Add(time.Minute), CodeChallenge: pkceS256Challenge(testCodeVerifier), CodeChallengeMethod: "S256"}
	if err := a.store.SaveAuthCode(code); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/oauth2/token", nil)
	r.PostForm = url.Values{"client_id": {clientID}, "client_secret": {testClientSecret}, "code": {code.Code}, "redirect_uri": {testClientRedirectURI}, "code_verifier": {testCodeVerifier}}
	w := httptest.NewRecorder()
	a.handleAuthorizationCodeGrant(w, r)
	if w.Code != 200 {
		t.Fatalf("grant failed: %d %s", w.Code, w.Body.String())
	}
	var p policyTokenPayload
	if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func policyRefresh(a *App, clientID, token string) *httptest.ResponseRecorder {
	r := httptest.NewRequest("POST", "/oauth2/token", nil)
	r.PostForm = url.Values{"client_id": {clientID}, "client_secret": {testClientSecret}, "refresh_token": {token}}
	w := httptest.NewRecorder()
	a.handleRefreshTokenGrant(w, r)
	return w
}

func policyAccess(t *testing.T, a *App, p policyTokenPayload) AccessToken {
	t.Helper()
	record, err := a.store.AccessToken(p.AccessToken, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	return record
}

func TestIndependentClientSessionRenewsWithoutExtendingBrowserOrOtherClient(t *testing.T) {
	a, cookie, source := renewalFixture(t)
	// Even a shorter global refresh token limit cannot truncate an explicit policy.
	a.config.RefreshTokenTTL = time.Hour
	mobile := testClient("policy-mobile", testClientSecret)
	mobile.SessionIdleTimeoutSeconds = 7 * 24 * 60 * 60
	registerTestClient(t, a, mobile)
	other := testClient("policy-other", testClientSecret)
	other.SessionIdleTimeoutSeconds = 2 * 60 * 60
	registerTestClient(t, a, other)
	first := policyGrant(t, a, mobile.ID, source)
	second := policyGrant(t, a, other.ID, source)
	record := policyAccess(t, a, first)
	otherRecord := policyAccess(t, a, second)
	if record.BrowserSessionID == source.BrowserSessionID || record.BrowserSessionID == otherRecord.BrowserSessionID {
		t.Fatal("client sessions share authority")
	}
	if first.Renewal != "refresh_token" || first.RefreshExpires < 604795 || second.RefreshExpires < 7195 || second.RefreshExpires > 7200 {
		t.Fatalf("incorrect independent lifetime: %d / %d", first.RefreshExpires, second.RefreshExpires)
	}
	originalOtherTTL, _ := a.store.browserSessionTTL(otherRecord.BrowserSessionID, source.UserID)
	// Simulate a session close to its rolling idle deadline without waiting days.
	if err := a.store.redis.PExpire(context.Background(), a.store.redisKey(browserSessionKeyKind, record.BrowserSessionID), time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	if _, err := a.store.db.Exec(`UPDATE refresh_tokens SET expires_at=$2,family_expires_at=$2,created_at=$3 WHERE token_hash=$1`, tokenHash(first.RefreshToken), time.Now().Add(time.Minute), time.Now().Add(-90*24*time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Metadata changes apply to the next login, not to live grants.
	if _, err := a.store.UpdateClient(mobile.ID, func(c Client) (Client, error) { c.SessionIdleTimeoutSeconds = 3600; return c, nil }); err != nil {
		t.Fatal(err)
	}
	w := policyRefresh(a, mobile.ID, first.RefreshToken)
	if w.Code != 200 {
		t.Fatalf("refresh failed: %d %s", w.Code, w.Body.String())
	}
	var next policyTokenPayload
	if err := json.Unmarshal(w.Body.Bytes(), &next); err != nil {
		t.Fatal(err)
	}
	if next.Renewal != "refresh_token" || next.RefreshExpires < 604795 {
		t.Fatalf("rotation did not renew seven days: %d", next.RefreshExpires)
	}
	browser, err := a.store.SSOSession(cookie, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !browser.ExpiresAt.Equal(source.ExpiresAt) || !browser.AuthTime.Equal(source.AuthTime) {
		t.Fatal("mobile refresh changed browser SSO")
	}
	otherTTL, err := a.store.browserSessionTTL(otherRecord.BrowserSessionID, source.UserID)
	if err != nil || otherTTL > originalOtherTTL {
		t.Fatal("mobile refresh extended another client")
	}
	later := policyGrant(t, a, mobile.ID, source)
	if later.RefreshExpires < 3595 || later.RefreshExpires > 3600 {
		t.Fatal("new login did not use updated policy")
	}
	r := httptest.NewRequest("POST", "/api/logout", nil)
	r.Header.Set("Authorization", "Bearer "+next.AccessToken)
	logout := httptest.NewRecorder()
	a.handleLogout(logout, r)
	if logout.Code != 200 {
		t.Fatalf("logout status=%d", logout.Code)
	}
	if policyRefresh(a, mobile.ID, next.RefreshToken).Code != 400 {
		t.Fatal("logout allowed renewal")
	}
	if err := a.store.CheckBrowserSession(source.BrowserSessionID, source.UserID); err != nil {
		t.Fatal("app logout ended browser")
	}
	if _, err := a.store.AccessToken(second.AccessToken, time.Now()); err != nil {
		t.Fatal("app logout ended other client")
	}
}

func TestExistingSharedGrantsKeepPolicyAfterClientOverride(t *testing.T) {
	a, _, source := renewalFixture(t)
	token := policyGrant(t, a, testClientID, source)
	if policyAccess(t, a, token).BrowserSessionID != source.BrowserSessionID || token.Renewal != "browser_session" {
		t.Fatal("default policy changed")
	}
	before, _ := a.store.browserSessionTTL(source.BrowserSessionID, source.UserID)
	if _, err := a.store.UpdateClient(testClientID, func(c Client) (Client, error) { c.SessionIdleTimeoutSeconds = 604800; return c, nil }); err != nil {
		t.Fatal(err)
	}
	w := policyRefresh(a, testClientID, token.RefreshToken)
	if w.Code != 200 {
		t.Fatal(w.Body.String())
	}
	var next policyTokenPayload
	_ = json.Unmarshal(w.Body.Bytes(), &next)
	after, _ := a.store.browserSessionTTL(source.BrowserSessionID, source.UserID)
	if next.Renewal != "browser_session" || after > before || next.RefreshExpires > 60 {
		t.Fatal("existing browser grant adopted client override")
	}
}

func TestIndependentClientCannotRenewExpiredRevokedOrMismatchedGrant(t *testing.T) {
	for _, cause := range []string{"authority_expired", "token_expired", "logout", "replay", "wrong_client", "disabled_user"} {
		t.Run(cause, func(t *testing.T) {
			a, _, source := renewalFixture(t)
			c := testClient("expiry-mobile", testClientSecret)
			c.SessionIdleTimeoutSeconds = 604800
			registerTestClient(t, a, c)
			p := policyGrant(t, a, c.ID, source)
			record := policyAccess(t, a, p)
			clientID := c.ID
			switch cause {
			case "authority_expired":
				if err := a.store.redis.Del(context.Background(), a.store.redisKey(browserSessionKeyKind, record.BrowserSessionID)).Err(); err != nil {
					t.Fatal(err)
				}
			case "token_expired":
				if _, err := a.store.db.Exec(`UPDATE refresh_tokens SET expires_at=$2 WHERE token_hash=$1`, tokenHash(p.RefreshToken), time.Now().Add(-time.Second)); err != nil {
					t.Fatal(err)
				}
			case "logout":
				if err := a.store.revokeBrowserSession(record.BrowserSessionID, source.UserID); err != nil {
					t.Fatal(err)
				}
			case "replay":
				if policyRefresh(a, c.ID, p.RefreshToken).Code != 200 {
					t.Fatal("initial rotation failed")
				}
			case "wrong_client":
				clientID = testClientID
			case "disabled_user":
				if _, err := a.store.db.Exec(`UPDATE users SET disabled=true WHERE id=$1`, source.UserID); err != nil {
					t.Fatal(err)
				}
			}
			if policyRefresh(a, clientID, p.RefreshToken).Code != 400 {
				t.Fatal("invalid grant renewed")
			}
			if cause == "authority_expired" || cause == "logout" {
				if err := a.store.CheckBrowserSession(record.BrowserSessionID, source.UserID); !errors.Is(err, ErrNotFound) {
					t.Fatal("dead authority resurrected")
				}
			}
		})
	}
}

func TestClientSessionPolicyValidationAndPersistence(t *testing.T) {
	a, _, _ := renewalFixture(t)
	for _, seconds := range []int{-1, 1, 59, 31536001} {
		if err := validateSessionIdleTimeout(seconds, clientRoleInteractive); err == nil {
			t.Fatalf("accepted %d", seconds)
		}
	}
	if err := validateSessionIdleTimeout(604800, clientRoleWorkload); err == nil {
		t.Fatal("machine session override accepted")
	}
	admin := directAdminAccessToken(t, a)
	create := httptest.NewRequest("POST", "/admin/clients", strings.NewReader(`{"client_id":"policy-config","name":"Policy","redirect_uris":["com.example.app:/callback"],"allowed_scopes":["openid"],"token_endpoint_auth_methods":["none"],"session_idle_timeout_seconds":604800}`))
	create.Header.Set("Authorization", "Bearer "+admin)
	w := httptest.NewRecorder()
	a.handleCreateClient(w, create)
	if w.Code != 201 {
		t.Fatal(w.Body.String())
	}
	for _, step := range []struct {
		body   string
		want   int
		status int
	}{
		{`{"name":"renamed"}`, 604800, 200},
		{`{"session_idle_timeout_seconds":59}`, 604800, 400},
		{`{"session_idle_timeout_seconds":86400}`, 86400, 200},
		{`{"session_idle_timeout_seconds":null}`, 0, 200},
		{`{"session_idle_timeout_seconds":604800}`, 604800, 200},
		{`{"session_idle_timeout_seconds":0}`, 0, 200},
	} {
		r := httptest.NewRequest("PATCH", "/admin/clients/policy-config", strings.NewReader(step.body))
		r.SetPathValue("client_id", "policy-config")
		r.Header.Set("Authorization", "Bearer "+admin)
		out := httptest.NewRecorder()
		a.handleUpdateClient(out, r)
		if out.Code != step.status {
			t.Fatalf("patch %s: %d %s", step.body, out.Code, out.Body.String())
		}
		c, ok := a.store.Client("policy-config")
		if !ok || c.SessionIdleTimeoutSeconds != step.want {
			t.Fatal("client policy not persisted")
		}
	}
}

func TestClientSessionPolicyBootstrap(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clients.json")
	if err := os.WriteFile(path, []byte(`{"clients":[{"client_id":"mobile-policy","redirect_uris":["com.example.app:/callback"],"allowed_scopes":["openid"],"session_idle_timeout_seconds":604800}]}`), 0600); err != nil {
		t.Fatal(err)
	}
	clients, err := bootstrapPublicClientSpecs(Config{BootstrapPublicClientsFile: path}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 1 || clients[0].SessionIdleTimeoutSeconds != 604800 {
		t.Fatal("bootstrap lost policy")
	}
	old := clients[0]
	old.SessionIdleTimeoutSeconds = 0
	if clientsEquivalent(old, clients[0]) {
		t.Fatal("bootstrap ignored policy change")
	}
}
