package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"
	"time"
)

func renewalFixture(t *testing.T) (*App, string, SSOSession) {
	t.Helper()
	a, _, _ := newTestServer(t, Config{Issuer: "http://identity.test", SSOSessionTTL: 12 * time.Hour})
	now := time.Now()
	user, err := a.store.FindOrCreateUserByIdentifier("renew-"+randomDigits(8)+"@example.com", now, true)
	if err != nil {
		t.Fatal(err)
	}
	id, err := a.store.newBrowserSession(user.ID, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	// The authentication is older than 30 days, but the browser was recently active.
	session := SSOSession{BrowserSessionID: id, UserID: user.ID, IdentityProvider: "self", AMR: []string{"otp"}, ACR: "urn:identity:acr:otp", AuthTime: now.Add(-40 * 24 * time.Hour), CreatedAt: now.Add(-40 * 24 * time.Hour), LastUsedAt: now, ExpiresAt: now.Add(time.Minute)}
	token := randomToken(32)
	if err := a.store.SaveSSOSession(token, session); err != nil {
		t.Fatal(err)
	}
	return a, token, session
}

func requestSessionRenewal(a *App, cookie, origin string) *httptest.ResponseRecorder {
	r := httptest.NewRequest(http.MethodPost, "/oauth2/browser-session", nil)
	r.Header.Set("Origin", origin)
	if cookie != "" {
		r.AddCookie(&http.Cookie{Name: a.ssoSessionCookieName(), Value: cookie})
	}
	w := httptest.NewRecorder()
	a.handleRenewBrowserSession(w, r)
	return w
}

func TestBrowserActivityRenewsIdleDeadlineWithoutChangingAuthentication(t *testing.T) {
	a, token, original := renewalFixture(t)
	w := requestSessionRenewal(a, token, "http://identity.test")
	if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("renewal status = %d", w.Code)
	}
	session, err := a.store.SSOSession(token, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if !session.AuthTime.Equal(original.AuthTime) || !session.CreatedAt.Equal(original.CreatedAt) || session.ACR != original.ACR || session.AMR[0] != "otp" {
		t.Fatal("renewal changed original authentication context")
	}
	ttl, err := a.store.browserSessionTTL(original.BrowserSessionID, original.UserID)
	if err != nil || ttl < 12*time.Hour-time.Second || ttl > 12*time.Hour {
		t.Fatalf("shared idle ttl = %v, error = %v", ttl, err)
	}
	if time.Until(session.ExpiresAt) < 12*time.Hour-time.Second {
		t.Fatal("SSO deadline was not renewed with browser authority")
	}
	cookies := w.Result().Cookies()
	if len(cookies) != 1 || !cookies[0].HttpOnly || cookies[0].MaxAge != 43200 {
		t.Fatal("browser SSO cookie was not renewed")
	}
	// Reauthentication remains necessary even though the idle deadline was renewed.
	zero := 0
	r := httptest.NewRequest("GET", "/oauth2/authorize", nil)
	r.AddCookie(&http.Cookie{Name: a.ssoSessionCookieName(), Value: token})
	_, _, reusable, err := a.reusableSSOSession(httptest.NewRecorder(), r, authorizeRequest{ClientID: testClientID, MaxAge: &zero})
	if err != nil || reusable {
		t.Fatal("renewal bypassed max_age=0")
	}
}

func TestBrowserRenewalRequiresOriginAndAnExistingLiveSession(t *testing.T) {
	a, token, original := renewalFixture(t)
	for _, origin := range []string{"", "https://untrusted.test"} {
		if w := requestSessionRenewal(a, token, origin); w.Code != 403 {
			t.Fatalf("untrusted renewal status = %d", w.Code)
		}
	}
	if w := requestSessionRenewal(a, "", "http://identity.test"); w.Code != 401 {
		t.Fatal("missing cookie accepted")
	}
	// Simulate the shared idle timer expiring while a browser still sends its cookie.
	if err := a.store.redis.Del(context.Background(), a.store.redisKey(browserSessionKeyKind, original.BrowserSessionID)).Err(); err != nil {
		t.Fatal(err)
	}
	if w := requestSessionRenewal(a, token, "http://identity.test"); w.Code != 401 {
		t.Fatalf("expired renewal status = %d", w.Code)
	}
	if err := a.store.CheckBrowserSession(original.BrowserSessionID, original.UserID); !errors.Is(err, ErrNotFound) {
		t.Fatal("expired authority was recreated")
	}
}

func TestStaleRenewalCannotUndoLogout(t *testing.T) {
	a, token, stale := renewalFixture(t)
	if err := a.store.revokeBrowserSession(stale.BrowserSessionID, stale.UserID); err != nil {
		t.Fatal(err)
	}
	if err := a.store.RenewSSOSession(token, stale, time.Now(), 12*time.Hour); !errors.Is(err, ErrExpired) {
		t.Fatalf("late renewal error = %v", err)
	}
	if err := a.store.CheckBrowserSession(stale.BrowserSessionID, stale.UserID); !errors.Is(err, ErrNotFound) {
		t.Fatal("logout was undone")
	}
}

func TestBrowserRefreshFollowsRenewedIdleDeadlineInsteadOfOriginalFamilyLimit(t *testing.T) {
	a, token, session := renewalFixture(t)
	user, _ := a.store.User(session.UserID)
	now := time.Now()
	plain, old := a.newRefreshToken(testClientID, user.ID, []string{"openid", "profile"}, testClientID, "", now, "", "")
	old.BrowserSessionID = session.BrowserSessionID
	old.CreatedAt = now.Add(-40 * 24 * time.Hour)
	old.FamilyExpiresAt = now.Add(time.Minute)
	old.ExpiresAt = old.FamilyExpiresAt
	if err := a.store.SaveRefreshToken(old); err != nil {
		t.Fatal(err)
	}
	if w := requestSessionRenewal(a, token, "http://identity.test"); w.Code != 200 {
		t.Fatal("renewal failed")
	}
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {testClientID}, "client_secret": {testClientSecret}, "refresh_token": {plain}}
	r := httptest.NewRequest("POST", "/oauth2/token", nil)
	r.PostForm = form
	w := httptest.NewRecorder()
	a.handleRefreshTokenGrant(w, r)
	if w.Code != 200 {
		t.Fatalf("refresh status = %d, response = %s", w.Code, w.Body.String())
	}
	var payload testTokenPayload
	if err := json.Unmarshal(w.Body.Bytes(), &payload); err != nil {
		t.Fatal(err)
	}
	var expiresAt, familyExpiresAt time.Time
	if err := a.store.db.QueryRow(`SELECT expires_at,family_expires_at FROM refresh_tokens WHERE token_hash=$1`, tokenHash(payload.RefreshToken)).Scan(&expiresAt, &familyExpiresAt); err != nil {
		t.Fatal(err)
	}
	if !familyExpiresAt.After(old.FamilyExpiresAt.Add(11*time.Hour)) || !expiresAt.Equal(familyExpiresAt) {
		t.Fatal("refresh remained capped by original family lifetime")
	}
	if err := a.store.revokeBrowserSession(session.BrowserSessionID, user.ID); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.authenticatedAccessToken(payload.AccessToken, time.Now()); err == nil {
		t.Fatal("access token survived shared logout")
	}
}

func TestCookieLogoutRevokesAccountSessionWhenSSOCookieIsAbsent(t *testing.T) {
	a, _, session := renewalFixture(t)
	now := time.Now()
	plain, refresh := a.newRefreshToken(a.config.AccountFrontendClientID, session.UserID, []string{"openid"}, testClientID, "", now, "", "")
	refresh.BrowserSessionID = session.BrowserSessionID
	// A concurrently rotated cookie must still be sufficient to revoke its browser.
	refresh.UsedAt = &now
	if err := a.store.SaveRefreshToken(refresh); err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest("POST", "/api/logout", nil)
	r.Header.Set("Origin", "http://identity.test")
	r.AddCookie(&http.Cookie{Name: a.accountRefreshCookieName(), Value: plain})
	w := httptest.NewRecorder()
	a.handleLogout(w, r)
	if w.Code != 200 {
		t.Fatalf("cookie logout status = %d", w.Code)
	}
	if err := a.store.CheckBrowserSession(session.BrowserSessionID, session.UserID); !errors.Is(err, ErrNotFound) {
		t.Fatal("account-only logout left browser session alive")
	}
}

func TestLegacyBrowserAuthorityCannotBypassUnifiedIdlePolicy(t *testing.T) {
	a, token, original := renewalFixture(t)
	ctx := context.Background()
	// Reproduce a pre-upgrade group with the old 30-day independent lifetime.
	if err := a.store.redis.Del(ctx, a.store.redisKey(browserSessionKeyKind, original.BrowserSessionID)).Err(); err != nil {
		t.Fatal(err)
	}
	if err := a.store.redis.Set(ctx, a.store.redisKey("browser_session", original.BrowserSessionID), original.UserID, 30*24*time.Hour).Err(); err != nil {
		t.Fatal(err)
	}
	if err := a.store.CheckBrowserSession(original.BrowserSessionID, original.UserID); !errors.Is(err, ErrNotFound) {
		t.Fatal("legacy authority remained active")
	}
	if w := requestSessionRenewal(a, token, "http://identity.test"); w.Code != 401 {
		t.Fatalf("legacy renewal = %d", w.Code)
	}
	if err := a.store.renewBrowserSession(original.BrowserSessionID, original.UserID, time.Now().Add(12*time.Hour)); !errors.Is(err, ErrExpired) {
		t.Fatal("legacy authority was adopted without fresh authentication")
	}
}

func TestMultipleAccountSurfacesUseExplicitCallbackOrigins(t *testing.T) {
	a := &App{config: Config{AccountFrontendURL: "https://account.example.com/account", AdditionalAccountFrontendURLs: []string{"https://ops.example.com/operations"}, AccountFrontendClientID: "account"}}
	client := Client{ID: "account"}
	for origin, want := range map[string]bool{"https://account.example.com": true, "https://ops.example.com": true, "https://evil.example.com": false, "https://ops.example.com.evil.test": false} {
		r := httptest.NewRequest("POST", "https://identity.example.com/oauth2/token", nil)
		r.Header.Set("Origin", origin)
		if got := a.isAccountBrowserTokenRequest(r, client); got != want {
			t.Fatalf("origin %q accepted=%t", origin, got)
		}
	}
}
