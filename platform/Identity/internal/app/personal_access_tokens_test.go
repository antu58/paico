package app

import (
	"encoding/json"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestPersonalAccessTokenLifecycleAndExchange(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	user, interactiveToken := directInteractiveUserAccessToken(t, identity, false)

	createdBody := userJSON(t, http.MethodPost, server.URL+"/api/me/personal-access-tokens", interactiveToken, map[string]any{
		"name":            "local-cli",
		"expires_in_days": 90,
		"admin_enabled":   false,
	}, http.StatusCreated)
	var created personalAccessTokenResponse
	if err := json.Unmarshal(createdBody, &created); err != nil {
		t.Fatalf("decode personal access token: %v", err)
	}
	if created.ID == "" || !strings.HasPrefix(created.Token, "id_pat_") || created.TokenPrefix == "" {
		t.Fatalf("created personal access token = %#v", created)
	}
	if created.UserID != "" {
		t.Fatalf("self-created token exposed user_id = %q", created.UserID)
	}

	listBody := userJSON(t, http.MethodGet, server.URL+"/api/me/personal-access-tokens", interactiveToken, nil, http.StatusOK)
	if strings.Contains(string(listBody), created.Token) {
		t.Fatal("personal access token plaintext was returned by list endpoint")
	}
	var listed struct {
		Tokens []personalAccessTokenResponse `json:"personal_access_tokens"`
	}
	if err := json.Unmarshal(listBody, &listed); err != nil || len(listed.Tokens) != 1 {
		t.Fatalf("listed personal access tokens = %#v, err = %v", listed, err)
	}

	exchanged := exchangePersonalAccessToken(t, server.URL, created.Token,
		"openid profile email account:read account:write", http.StatusOK)
	if exchanged.AccessToken == "" || exchanged.RefreshToken != "" || exchanged.IDToken != "" {
		t.Fatalf("personal access token exchange = %#v", exchanged)
	}
	accessState, err := identity.store.AccessToken(exchanged.AccessToken, time.Now())
	if err != nil {
		t.Fatalf("load exchanged access token: %v", err)
	}
	if accessState.UserID != user.ID || accessState.CredentialType != personalAccessTokenCredentialType ||
		accessState.CredentialID != created.ID || accessState.SessionFamilyID != "" {
		t.Fatalf("exchanged access token state = %#v", accessState)
	}
	rs := Client{ID: "rs-" + randomDigits(8), IntrospectionResources: []string{testClientID}}
	plain := registerMachineClient(t, identity, rs)
	info := introspectTestToken(t, server.URL, rs.ID, plain, exchanged.AccessToken)
	if info["active"] != true || info["credential_type"] != "pat" || info["sid"] != nil || info["browser_session_id"] != nil {
		t.Error("PAT introspection must identify the credential without a session")
	}
	userinfo := userJSON(t, http.MethodGet, server.URL+"/oauth2/userinfo", exchanged.AccessToken, nil, http.StatusOK)
	var claims map[string]any
	if err := json.Unmarshal(userinfo, &claims); err != nil || claims["sub"] != user.Subject || claims["name"] != user.Name {
		t.Fatalf("userinfo claims = %#v, err = %v", claims, err)
	}

	userJSON(t, http.MethodGet, server.URL+"/api/me/personal-access-tokens", exchanged.AccessToken, nil, http.StatusBadRequest)
	userJSON(t, http.MethodDelete, server.URL+"/api/me/personal-access-tokens/"+created.ID, interactiveToken, nil, http.StatusOK)
	userJSON(t, http.MethodGet, server.URL+"/oauth2/userinfo", exchanged.AccessToken, nil, http.StatusUnauthorized)
	exchangePersonalAccessToken(t, server.URL, created.Token, "openid profile", http.StatusBadRequest)

	listBody = userJSON(t, http.MethodGet, server.URL+"/api/me/personal-access-tokens", interactiveToken, nil, http.StatusOK)
	if err := json.Unmarshal(listBody, &listed); err != nil || len(listed.Tokens) != 0 {
		t.Fatalf("tokens after revocation = %#v, err = %v", listed, err)
	}
}

func TestPersonalAccessTokenAdminAutomationIsDynamic(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	admin, interactiveToken := directInteractiveUserAccessToken(t, identity, true)

	createdBody := userJSON(t, http.MethodPost, server.URL+"/api/me/personal-access-tokens", interactiveToken, map[string]any{
		"name":            "admin-cli",
		"expires_in_days": 30,
		"admin_enabled":   true,
	}, http.StatusCreated)
	var created personalAccessTokenResponse
	if err := json.Unmarshal(createdBody, &created); err != nil {
		t.Fatalf("decode admin personal access token: %v", err)
	}

	exchanged := exchangePersonalAccessToken(t, server.URL, created.Token,
		"openid account:read account:write admin:read admin:write", http.StatusOK)
	accessState, err := identity.store.AccessToken(exchanged.AccessToken, time.Now())
	if err != nil || !accessState.AdminAutomation {
		t.Fatalf("admin automation access token = %#v, err = %v", accessState, err)
	}
	userJSON(t, http.MethodGet, server.URL+"/admin/users?limit=1", exchanged.AccessToken, nil, http.StatusOK)
	userJSON(t, http.MethodPost, server.URL+"/admin/users", exchanged.AccessToken, map[string]any{
		"name":  "Created by PAT",
		"email": "pat-created-" + randomDigits(8) + "@example.com",
	}, http.StatusCreated)

	createBackupAdmin(t, identity.store)
	if _, err := identity.store.UpdateUser(admin.ID, func(user User) (User, error) {
		user.IsAdmin = false
		return user, nil
	}); err != nil {
		t.Fatalf("demote admin: %v", err)
	}
	userJSON(t, http.MethodGet, server.URL+"/admin/users?limit=1", exchanged.AccessToken, nil, http.StatusUnauthorized)
}

func TestAdminCannotAddAdminAccessToNonAdminPersonalToken(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	_, adminToken := directInteractiveUserAccessToken(t, identity, true)
	target, _ := directInteractiveUserAccessToken(t, identity, false)

	userJSON(t, http.MethodPost, server.URL+"/admin/users/"+target.ID+"/personal-access-tokens", adminToken, map[string]any{
		"name":            "must-not-elevate",
		"expires_in_days": 30,
		"admin_enabled":   true,
	}, http.StatusBadRequest)
}

func TestAdminCanManageAnotherAdminPersonalAccessToken(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	_, actorToken := directInteractiveUserAccessToken(t, identity, true)
	target, _ := directInteractiveUserAccessToken(t, identity, true)

	createdBody := userJSON(t, http.MethodPost, server.URL+"/admin/users/"+target.ID+"/personal-access-tokens", actorToken, map[string]any{
		"name":            "managed-admin-cli",
		"expires_in_days": 30,
		"admin_enabled":   true,
	}, http.StatusCreated)
	var created personalAccessTokenResponse
	if err := json.Unmarshal(createdBody, &created); err != nil {
		t.Fatalf("decode managed personal access token: %v", err)
	}
	if created.UserID != target.ID || !created.AdminEnabled || created.Token == "" {
		t.Fatalf("managed personal access token = %#v", created)
	}

	listBody := userJSON(t, http.MethodGet, server.URL+"/admin/users/"+target.ID+"/personal-access-tokens", actorToken, nil, http.StatusOK)
	if strings.Contains(string(listBody), created.Token) {
		t.Fatal("managed personal access token plaintext was returned by list endpoint")
	}

	exchanged := exchangePersonalAccessToken(t, server.URL, created.Token, "openid admin:read", http.StatusOK)
	userJSON(t, http.MethodGet, server.URL+"/admin/users?limit=1", exchanged.AccessToken, nil, http.StatusOK)
	userJSON(t, http.MethodDelete, server.URL+"/admin/users/"+target.ID+"/personal-access-tokens/"+created.ID, actorToken, nil, http.StatusOK)
	userJSON(t, http.MethodGet, server.URL+"/admin/users?limit=1", exchanged.AccessToken, nil, http.StatusUnauthorized)
}

func directInteractiveUserAccessToken(t *testing.T, identity *App, isAdmin bool) (User, string) {
	t.Helper()
	now := time.Now()
	user := newUser(now)
	user.Name = "PAT User"
	user.Email = "pat-user-" + randomDigits(8) + "@example.com"
	user.EmailVerified = true
	user.IsAdmin = isAdmin
	created, err := identity.store.CreateUser(user)
	if err != nil {
		t.Fatalf("create PAT test user: %v", err)
	}
	scopes := []string{"openid", "profile", "email", scopeAccountRead, scopeAccountWrite}
	if isAdmin {
		scopes = append(scopes, scopeAdminRead, scopeAdminWrite)
	}
	familyID := "rtf_pat_test_" + randomToken(8)
	accessToken, jti, err := identity.issueAccessTokenForAudience(testClientID, created, scopes, testClientID,
		identity.config.AccessTokenTTL, now, familyID)
	if err != nil {
		t.Fatalf("issue interactive access token: %v", err)
	}
	if err := identity.store.SaveAccessToken(AccessToken{
		Token:            accessToken,
		JTI:              jti,
		ClientID:         testClientID,
		UserID:           created.ID,
		BrowserSessionID: testBrowserSession(t, identity, user.ID),
		SessionFamilyID:  familyID,
		Scope:            scopes,
		Audience:         testClientID,
		ExpiresAt:        now.Add(identity.config.AccessTokenTTL),
	}); err != nil {
		t.Fatalf("save interactive access token: %v", err)
	}
	if err := identity.store.MarkRecentAuthentication(created.ID, familyID, recentAuthenticationTTL); err != nil {
		t.Fatalf("mark recent authentication: %v", err)
	}
	return created, accessToken
}

func exchangePersonalAccessToken(t *testing.T, baseURL, token, scope string, wantStatus int) testTokenPayload {
	t.Helper()
	response, err := http.Post(baseURL+"/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(url.Values{
		"grant_type":            {personalAccessTokenGrantType},
		"personal_access_token": {token},
		"client_id":             {testClientID},
		"client_secret":         {testClientSecret},
		"scope":                 {scope},
	}.Encode()))
	if err != nil {
		t.Fatalf("exchange personal access token: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != wantStatus {
		var payload map[string]any
		_ = json.NewDecoder(response.Body).Decode(&payload)
		t.Fatalf("personal access token exchange status = %d, want %d, payload = %#v", response.StatusCode, wantStatus, payload)
	}
	var payload testTokenPayload
	if response.StatusCode == http.StatusOK {
		if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
			t.Fatalf("decode personal access token exchange: %v", err)
		}
	}
	return payload
}
