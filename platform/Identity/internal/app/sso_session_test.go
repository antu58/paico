package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestSSOSessionCookieSecurityAttributes(t *testing.T) {
	t.Run("development", func(t *testing.T) {
		identity := &App{config: Config{}}
		response := httptest.NewRecorder()
		identity.setSSOSessionCookie(response, "session-token", time.Hour)

		cookies := response.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("cookie count = %d, want 1", len(cookies))
		}
		cookie := cookies[0]
		if cookie.Name != "identity_sso" || cookie.Path != "/" || !cookie.HttpOnly || cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
			t.Fatalf("unexpected development SSO cookie: %+v", cookie)
		}
	})

	t.Run("production", func(t *testing.T) {
		identity := &App{config: Config{Environment: "production"}}
		response := httptest.NewRecorder()
		identity.setSSOSessionCookie(response, "session-token", time.Hour)

		cookies := response.Result().Cookies()
		if len(cookies) != 1 {
			t.Fatalf("cookie count = %d, want 1", len(cookies))
		}
		cookie := cookies[0]
		if cookie.Name != "__Host-identity_sso" || cookie.Path != "/" || !cookie.HttpOnly || !cookie.Secure || cookie.SameSite != http.SameSiteLaxMode {
			t.Fatalf("unexpected production SSO cookie: %+v", cookie)
		}
	})
}

func TestRevokeSSOSessionsByUserInvalidatesEveryBrowserSession(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	now := time.Now()
	user, err := identity.store.FindOrCreateUserByIdentifier("sso-revoke-"+randomDigits(8)+"@example.com", now, true)
	if err != nil {
		t.Fatalf("create SSO user: %v", err)
	}
	session := SSOSession{
		UserID:           user.ID,
		IdentityProvider: "self",
		AMR:              []string{"otp"},
		ACR:              "urn:identity:acr:otp",
		AuthTime:         now,
		CreatedAt:        now,
		LastUsedAt:       now,
		ExpiresAt:        now.Add(time.Hour),
	}
	tokens := []string{randomToken(32), randomToken(32)}
	for _, token := range tokens {
		if err := identity.store.SaveSSOSession(token, session); err != nil {
			t.Fatalf("save SSO session: %v", err)
		}
	}
	if err := identity.store.RevokeSSOSessionsByUser(user.ID); err != nil {
		t.Fatalf("revoke user SSO sessions: %v", err)
	}
	for _, token := range tokens {
		if _, err := identity.store.SSOSession(token, time.Now()); !errors.Is(err, ErrNotFound) {
			t.Fatalf("SSO session after user revoke error = %v, want ErrNotFound", err)
		}
	}
}

func TestSSOSessionSupportsCrossClientReuseReauthenticationAndLogout(t *testing.T) {
	const (
		secondClientID          = "identity-second-client"
		secondClientSecret      = "identity-second-secret"
		secondClientRedirectURI = "https://second-client.test/callback"
	)
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer:        "http://identity.test",
		SSOSessionTTL: time.Hour,
	},
		testClient(testClientID, testClientSecret, testClientRedirectURI),
		testClient(secondClientID, secondClientSecret, secondClientRedirectURI),
	)

	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatalf("create cookie jar: %v", err)
	}
	client := &http.Client{
		Jar: jar,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}

	identifier := "sso-" + randomDigits(8) + "@example.com"
	loginChallenge := ssoLoginChallenge(t, client, server.URL, testClientID, testClientRedirectURI, "")
	verificationCode := requestVerificationCode(t, server.URL, smtpServer, identifier, loginChallenge)
	loginRequest, err := http.NewRequest(http.MethodPost, server.URL+"/login", strings.NewReader(url.Values{
		"login_challenge":   {loginChallenge},
		"identifier":        {identifier},
		"verification_code": {verificationCode},
	}.Encode()))
	if err != nil {
		t.Fatalf("create login request: %v", err)
	}
	loginRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	loginResponse, err := client.Do(loginRequest)
	if err != nil {
		t.Fatalf("complete login: %v", err)
	}
	defer loginResponse.Body.Close()
	if loginResponse.StatusCode != http.StatusFound {
		t.Fatalf("login status = %d, want %d", loginResponse.StatusCode, http.StatusFound)
	}
	loginRedirect, err := url.Parse(loginResponse.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse login redirect: %v", err)
	}
	firstCode := loginRedirect.Query().Get("code")
	if firstCode == "" {
		t.Fatal("expected authorization code after login")
	}
	serverURL, err := url.Parse(server.URL)
	if err != nil {
		t.Fatalf("parse test server URL: %v", err)
	}
	var ssoCookie *http.Cookie
	for _, cookie := range jar.Cookies(serverURL) {
		if cookie.Name == identity.ssoSessionCookieName() {
			ssoCookie = cookie
			break
		}
	}
	if ssoCookie == nil || ssoCookie.Value == "" {
		t.Fatal("expected SSO session cookie after interactive login")
	}
	initialSSOSession, err := identity.store.SSOSession(ssoCookie.Value, time.Now())
	if err != nil {
		t.Fatalf("read SSO session: %v", err)
	}

	secondAuthorizeResponse := ssoAuthorize(t, client, server.URL, secondClientID, secondClientRedirectURI, url.Values{
		"prompt": {"none"},
	})
	defer secondAuthorizeResponse.Body.Close()
	if secondAuthorizeResponse.StatusCode != http.StatusFound {
		t.Fatalf("SSO authorize status = %d, want %d", secondAuthorizeResponse.StatusCode, http.StatusFound)
	}
	secondRedirect, err := url.Parse(secondAuthorizeResponse.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse second client redirect: %v", err)
	}
	secondCode := secondRedirect.Query().Get("code")
	if secondCode == "" {
		t.Fatalf("expected SSO authorization code, redirect = %s", secondRedirect)
	}
	secondAuthCode, err := identity.store.ConsumeAuthCode(secondCode, time.Now())
	if err != nil {
		t.Fatalf("consume second authorization code: %v", err)
	}
	if secondAuthCode.ClientID != secondClientID || secondAuthCode.IdentityProvider != "self" {
		t.Fatalf("unexpected reused authorization code: %+v", secondAuthCode)
	}
	if len(secondAuthCode.AMR) != 1 || secondAuthCode.AMR[0] != "otp" {
		t.Fatalf("reused AMR = %v, want [otp]", secondAuthCode.AMR)
	}
	if secondAuthCode.ACR != initialSSOSession.ACR || !secondAuthCode.AuthTime.Equal(initialSSOSession.AuthTime) {
		t.Fatalf("reused authentication context = (%q, %v), want (%q, %v)", secondAuthCode.ACR, secondAuthCode.AuthTime, initialSSOSession.ACR, initialSSOSession.AuthTime)
	}

	if secondAuthCode.BrowserSessionID == "" || secondAuthCode.BrowserSessionID != initialSSOSession.BrowserSessionID {
		t.Fatal("clients are not bound to the same browser session")
	}
	if err := identity.store.SaveAuthCode(secondAuthCode); err != nil {
		t.Fatal(err)
	}
	secondTokens := exchangeAuthorizationCode(t, server.URL, secondCode, secondClientRedirectURI, secondClientID, secondClientSecret)
	otherBrowserID, err := identity.store.newBrowserSession(initialSSOSession.UserID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	forcedLoginResponse := ssoAuthorizeJSON(t, client, server.URL, secondClientID, secondClientRedirectURI, url.Values{
		"prompt": {"login"},
	})
	defer forcedLoginResponse.Body.Close()
	if forcedLoginResponse.StatusCode != http.StatusOK {
		t.Fatalf("prompt=login status = %d, want %d", forcedLoginResponse.StatusCode, http.StatusOK)
	}
	var forcedLoginPayload struct {
		LoginChallenge string `json:"login_challenge"`
	}
	if err := json.NewDecoder(forcedLoginResponse.Body).Decode(&forcedLoginPayload); err != nil {
		t.Fatalf("decode prompt=login payload: %v", err)
	}
	if forcedLoginPayload.LoginChallenge == "" {
		t.Fatal("prompt=login should require a fresh login challenge")
	}

	staleResponse := ssoAuthorize(t, client, server.URL, secondClientID, secondClientRedirectURI, url.Values{
		"prompt":  {"none"},
		"max_age": {"0"},
	})
	defer staleResponse.Body.Close()
	assertAuthorizeErrorRedirect(t, staleResponse, "login_required")

	tokenPayload := exchangeAuthorizationCode(t, server.URL, firstCode, testClientRedirectURI, testClientID, testClientSecret)
	logoutRequest, err := http.NewRequest(http.MethodPost, server.URL+"/api/logout", nil)
	if err != nil {
		t.Fatalf("create logout request: %v", err)
	}
	logoutRequest.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	logoutResponse, err := client.Do(logoutRequest)
	if err != nil {
		t.Fatalf("logout: %v", err)
	}
	defer logoutResponse.Body.Close()
	if logoutResponse.StatusCode != http.StatusOK {
		t.Fatalf("logout status = %d, want %d", logoutResponse.StatusCode, http.StatusOK)
	}

	if _, _, err := identity.authenticatedAccessToken(secondTokens.AccessToken, time.Now()); err == nil {
		t.Fatal("another client access token survived browser logout")
	}
	if err := identity.store.CheckBrowserSession(otherBrowserID, initialSSOSession.UserID); err != nil {
		t.Fatal("logout affected another browser")
	}
	refreshResponse, err := http.PostForm(server.URL+"/oauth2/token", url.Values{"grant_type": {"refresh_token"}, "client_id": {secondClientID}, "client_secret": {secondClientSecret}, "refresh_token": {secondTokens.RefreshToken}})
	if err != nil {
		t.Fatal(err)
	}
	defer refreshResponse.Body.Close()
	if refreshResponse.StatusCode != http.StatusBadRequest {
		t.Fatal("another client refresh token survived browser logout")
	}
	afterLogoutResponse := ssoAuthorize(t, client, server.URL, secondClientID, secondClientRedirectURI, url.Values{
		"prompt": {"none"},
	})
	defer afterLogoutResponse.Body.Close()
	assertAuthorizeErrorRedirect(t, afterLogoutResponse, "login_required")
}

func ssoLoginChallenge(t *testing.T, client *http.Client, baseURL, clientID, redirectURI, prompt string) string {
	t.Helper()
	extra := url.Values{}
	if prompt != "" {
		extra.Set("prompt", prompt)
	}
	response := ssoAuthorizeJSON(t, client, baseURL, clientID, redirectURI, extra)
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("authorize status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	var payload struct {
		LoginChallenge string `json:"login_challenge"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode authorize response: %v", err)
	}
	if payload.LoginChallenge == "" {
		t.Fatal("expected login challenge")
	}
	return payload.LoginChallenge
}

func ssoAuthorizeJSON(t *testing.T, client *http.Client, baseURL, clientID, redirectURI string, extra url.Values) *http.Response {
	t.Helper()
	requestURL := ssoAuthorizeURL(baseURL, clientID, redirectURI, extra)
	request, err := http.NewRequest(http.MethodGet, requestURL, nil)
	if err != nil {
		t.Fatalf("create authorize request: %v", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	return response
}

func ssoAuthorize(t *testing.T, client *http.Client, baseURL, clientID, redirectURI string, extra url.Values) *http.Response {
	t.Helper()
	request, err := http.NewRequest(http.MethodGet, ssoAuthorizeURL(baseURL, clientID, redirectURI, extra), nil)
	if err != nil {
		t.Fatalf("create authorize request: %v", err)
	}
	response, err := client.Do(request)
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	return response
}

func ssoAuthorizeURL(baseURL, clientID, redirectURI string, extra url.Values) string {
	values := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {"openid profile email"},
		"state":                 {"sso-state"},
		"nonce":                 {"sso-nonce"},
		"code_challenge":        {pkceS256Challenge(testCodeVerifier)},
		"code_challenge_method": {pkceMethodS256},
	}
	for key, items := range extra {
		values[key] = append([]string(nil), items...)
	}
	return baseURL + "/oauth2/authorize?" + values.Encode()
}

func assertAuthorizeErrorRedirect(t *testing.T, response *http.Response, errorCode string) {
	t.Helper()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("authorize error status = %d, want %d", response.StatusCode, http.StatusFound)
	}
	redirectURL, err := url.Parse(response.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse authorize error redirect: %v", err)
	}
	if got := redirectURL.Query().Get("error"); got != errorCode {
		t.Fatalf("authorize error = %q, want %q", got, errorCode)
	}
}

func testBrowserSession(t *testing.T, identity *App, userID string) string {
	t.Helper()
	id, err := identity.store.newBrowserSession(userID, time.Hour)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
