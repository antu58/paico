package app

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func refreshForAccountTest(t *testing.T, endpoint, id, refresh, resource, scope, wantError string) policyTokenPayload {
	t.Helper()
	form := url.Values{"grant_type": {"refresh_token"}, "client_id": {id}, "refresh_token": {refresh}}
	if resource != "" {
		form.Set("resource", resource)
		form.Set("scope", scope)
	}
	resp, err := http.PostForm(endpoint+"/oauth2/token", form)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var result struct {
		policyTokenPayload
		Error string `json:"error"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		t.Fatal(err)
	}
	if result.Error != wantError || resp.Header.Get("Cache-Control") != "no-store" || len(resp.Cookies()) != 0 {
		t.Fatalf("refresh status=%d error=%q", resp.StatusCode, result.Error)
	}
	if wantError != "" {
		if resp.StatusCode != 400 {
			t.Fatalf("refresh status=%d", resp.StatusCode)
		}
	} else if resp.StatusCode != 200 || result.AccessToken == "" || result.RefreshToken == "" || result.RefreshToken == refresh {
		t.Fatal("missing rotated credentials")
	}
	return result.policyTokenPayload
}

func TestAccountCenterTrustedPublicClient(t *testing.T) {
	isolateTestDatabase(t)
	for _, id := range []string{"skiff-client", "skiff-local-cli"} {
		t.Run(id, func(t *testing.T) {
			const origin = "https://skiff.example.test"
			const business = origin + "/api/skiff"
			const account = origin + "/api/me"
			const scopes = "account:read account:write"
			const redirect = origin + "/skiff/callback"
			smsURL, sms := contactTestSMS(t)
			c := testClient(id, "", redirect)
			c.TokenEndpointAuthMethods = []string{"none"}
			c.AllowedScopes = []string{"openid", "profile", "skiff.access"}
			c.AllowedResources = []string{business}
			c.SessionIdleTimeoutSeconds = 2592000
			a, server, mail := newTestServer(t, Config{Issuer: origin, AccountFrontendClientID: "identity-account-frontend",
				SMSAccessKeyID: "test", SMSAccessKeySecret: "test", SMSSignName: "Identity", SMSTemplateCode: "SMS_TEST", SMSEndpoint: smsURL}, c)
			email := "embed-" + randomDigits(8) + "@example.test"
			code := loginAndGetCode(t, mail, server.URL, id, redirect, "openid profile skiff.access", email, business)
			initial := exchangeAuthorizationCode(t, server.URL, code, redirect, id, "")
			refreshForAccountTest(t, server.URL, id, initial.RefreshToken, account, scopes, "invalid_target")

			config := a.config
			config.AccountFrontendURL = origin + "/account/"
			config.BootstrapPublicClientsFile = filepath.Join(t.TempDir(), "clients.json")
			document := `{"clients":[{"client_id":"` + id + `","redirect_uris":["` + redirect + `"],"allowed_scopes":["openid","profile","skiff.access","account:read","account:write"],"allowed_resources":["` + business + `"],"session_idle_timeout_seconds":2592000,"allow_account_center_self_service":true}]}`
			if err := os.WriteFile(config.BootstrapPublicClientsFile, []byte(document), 0600); err != nil {
				t.Fatal(err)
			}
			config.BootstrapConfidentialClientsFile = filepath.Join(t.TempDir(), "confidential.json")
			t.Setenv("ACCOUNT_CENTER_TEST_SECRET", "isolated-first-party-test-secret")
			if err := os.WriteFile(config.BootstrapConfidentialClientsFile, []byte(`{"clients":[{"client_id":"account-confidential-`+id+`","redirect_uris":["`+redirect+`"],"client_secret_env":"ACCOUNT_CENTER_TEST_SECRET","allow_account_center_self_service":true}]}`), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := Bootstrap(config); err != nil {
				t.Fatal(err)
			}
			confidential, ok := a.store.Client("account-confidential-" + id)
			if !ok || !confidential.AccountCenterSelfService || !verifyClientSecret(confidential.Secret, os.Getenv("ACCOUNT_CENTER_TEST_SECRET")) {
				t.Fatal("confidential bootstrap failed")
			}
			results, err := Bootstrap(config)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range results {
				if row.Action != "unchanged" {
					t.Fatalf("bootstrap changed %s: %s", row.ID, row.Action)
				}
			}
			again, _ := a.store.Client(confidential.ID)
			if again.Secret != confidential.Secret || !again.UpdatedAt.Equal(confidential.UpdatedAt) {
				t.Fatal("bootstrap rewrote the existing credential")
			}

			userJSON(t, "GET", server.URL+"/api/me", initial.AccessToken, nil, 403)
			refreshForAccountTest(t, server.URL, id, initial.RefreshToken, account, "admin:write", "invalid_scope")
			read := refreshForAccountTest(t, server.URL, id, initial.RefreshToken, account, "account:read", "")
			userJSON(t, "GET", server.URL+"/api/me", read.AccessToken, nil, 200)
			userJSON(t, "PATCH", server.URL+"/api/me", read.AccessToken, map[string]string{"name": "x"}, 403)
			full := refreshForAccountTest(t, server.URL, id, read.RefreshToken, account, scopes, "")
			token := full.AccessToken
			current := policyAccess(t, a, full)
			original := policyAccess(t, a, policyTokenPayload{testTokenPayload: initial})
			if current.Audience != account || current.SessionFamilyID != original.SessionFamilyID || current.BrowserSessionID != original.BrowserSessionID ||
				full.Scope != scopes || full.Renewal != "refresh_token" || full.RefreshExpires < 2591995 || full.RefreshExpires > 2592000 {
				t.Fatal("account access changed the grant or expiry")
			}
			back := refreshForAccountTest(t, server.URL, id, full.RefreshToken, "", "", "")
			if record := policyAccess(t, a, back); record.Audience != business || !slices.Equal(record.Scope, original.Scope) {
				t.Fatal("business refresh grant changed")
			}
			call := func(method, path string, payload any, status int) []byte {
				t.Helper()
				return userJSON(t, method, server.URL+path, token, payload, status)
			}
			preflight := httptest.NewRequest("OPTIONS", "/api/me", nil)
			preflight.Header.Set("Origin", origin)
			preflight.Header.Set("Access-Control-Request-Method", "PATCH")
			preflight.Header.Set("Access-Control-Request-Headers", "authorization,content-type")
			rec := httptest.NewRecorder()
			a.Routes().ServeHTTP(rec, preflight)
			if rec.Code != 204 || rec.Header().Get("Access-Control-Allow-Origin") != origin || !strings.Contains(rec.Header().Get("Access-Control-Allow-Headers"), "Authorization") {
				t.Fatal("CORS preflight failed")
			}

			call("PATCH", "/api/me", map[string]string{"name": "PaiCo昵称"}, 200)
			var profile userResponse
			if err := json.Unmarshal(call("GET", "/api/me", nil, 200), &profile); err != nil || profile.Name != "PaiCo昵称" || profile.Email != email {
				t.Fatal("updated profile mismatch")
			}
			call("GET", "/api/sessions", nil, 200)
			call("GET", "/api/login-history", nil, 200)
			call("POST", "/api/me/contact-changes", map[string]string{"action": "unbind", "contact_type": "email"}, 409)
			codeFor := func(kind string) string {
				t.Helper()
				if kind == "email" {
					return mail.nextCode(t)
				}
				select {
				case code := <-sms:
					return code
				case <-time.After(3 * time.Second):
					t.Fatal("missing SMS code")
					return ""
				}
			}
			change := func(action, kind, proof, target string) {
				t.Helper()
				flow := startContactTest(t, server.URL, token, action, kind, proof)
				contactStep(t, server.URL, token, flow, "verify-existing", map[string]string{"verification_code": codeFor(proof)}, 200)
				payload := map[string]string{}
				if action == "bind" {
					contactStep(t, server.URL, token, flow, "target-code", map[string]string{"identifier": target}, 200)
					payload["verification_code"] = codeFor(kind)
				}
				body := contactStep(t, server.URL, token, flow, "confirm", payload, 200)
				var changed userResponse
				if err := json.Unmarshal(body, &changed); err != nil || changed.Subject != profile.Subject || changed.ID != profile.ID {
					t.Fatal("subject changed")
				}
			}
			change("bind", "phone", "email", "139"+randomDigits(8))
			change("bind", "phone", "email", "138"+randomDigits(8))
			change("unbind", "email", "email", "")
			email = "added-" + randomDigits(8) + "@example.test"
			change("bind", "email", "phone", email)
			email = "replaced-" + randomDigits(8) + "@example.test"
			change("bind", "email", "email", email)
			change("unbind", "phone", "phone", "")
			call("POST", "/api/me/verification-codes", map[string]string{}, 409)
			call("PUT", "/api/me/email", map[string]string{}, 409)
			call("PUT", "/api/me/phone", map[string]string{}, 409)
			otherCode := loginAndGetCode(t, mail, server.URL, id, redirect, "openid account:read", email)
			other := exchangeAuthorizationCode(t, server.URL, otherCode, redirect, id, "")
			refreshForAccountTest(t, server.URL, id, other.RefreshToken, account, scopes, "invalid_scope")
			otherSession := policyAccess(t, a, policyTokenPayload{testTokenPayload: other})
			call("DELETE", "/api/sessions/"+otherSession.SessionFamilyID, nil, 200)
			userJSON(t, "GET", server.URL+"/api/me", other.AccessToken, nil, 401)
			patPath := "/api/me/personal-access-tokens"
			call("GET", patPath, nil, 200)
			if err := a.store.redis.Del(context.Background(), a.store.redisKey("recent_authentication", current.UserID, current.SessionFamilyID)).Err(); err != nil {
				t.Fatal(err)
			}
			patRequest := map[string]any{"name": "desktop"}
			call("POST", patPath, patRequest, 428)
			call("POST", "/api/reauth/verification-codes", nil, 200)
			call("POST", "/api/reauth", map[string]string{"verification_code": mail.nextCode(t)}, 200)
			var pat personalAccessTokenResponse
			if err := json.Unmarshal(call("POST", patPath, patRequest, 201), &pat); err != nil || pat.Token == "" {
				t.Fatal("PAT creation failed")
			}
			if _, err := a.store.UpdateUser(current.UserID, func(u User) (User, error) { u.IsAdmin = true; return u, nil }); err != nil {
				t.Fatal(err)
			}
			call("GET", "/admin/clients", nil, 403)
			call("POST", patPath, map[string]any{"name": "admin", "admin_enabled": true}, 403)
			derived := postForm(t, server.URL+"/oauth2/token", url.Values{"client_id": {id}, "grant_type": {personalAccessTokenGrantType}, "personal_access_token": {pat.Token}, "scope": {scopes}})
			var patAccess testTokenPayload
			if err := json.Unmarshal(derived, &patAccess); err != nil {
				t.Fatal(err)
			}
			userJSON(t, "GET", server.URL+"/api/me", patAccess.AccessToken, nil, 403)
			call("DELETE", patPath+"/"+pat.ID, nil, 200)
			if _, err := a.store.UpdateClient(id, func(c Client) (Client, error) { c.AccountCenterSelfService = false; return c, nil }); err != nil {
				t.Fatal(err)
			}
			call("GET", "/api/me", nil, 403)
			refreshForAccountTest(t, server.URL, id, back.RefreshToken, account, scopes, "invalid_target")
			if _, err := Bootstrap(config); err != nil {
				t.Fatal(err)
			}
			createBackupAdmin(t, a.store)
			payload := map[string]string{"identifier": email, "confirmation": accountDeletionConfirmation}
			call("POST", "/api/me/deletion/verification-codes", map[string]string{"identifier": email, "confirmation": "wrong"}, 400)
			call("POST", "/api/me/deletion/verification-codes", payload, 200)
			payload["verification_code"] = "wrong"
			call("POST", "/api/me/deletion", payload, 400)
			payload["verification_code"] = mail.nextCode(t)
			call("POST", "/api/me/deletion", payload, 200)
			call("GET", "/api/me", nil, 401)
			userJSON(t, "GET", server.URL+"/oauth2/userinfo", back.AccessToken, nil, 401)
			refreshForAccountTest(t, server.URL, id, back.RefreshToken, "", "", "invalid_grant")
		})
	}
}

func TestAccountCenterClientBoundary(t *testing.T) {
	isolateTestDatabase(t)
	const official = "identity-account-frontend"
	const ordinary = "ordinary-account-test"
	a, server, mail := newTestServer(t, Config{Issuer: "https://identity.test", AccountFrontendClientID: official},
		testClient(official, testClientSecret), testClient(ordinary, testClientSecret))
	login := func(id string) string {
		code := loginAndGetCode(t, mail, server.URL, id, testClientRedirectURI, "openid account:read account:write", id+"@example.test")
		return exchangeAuthorizationCode(t, server.URL, code, testClientRedirectURI, id, testClientSecret).AccessToken
	}
	userJSON(t, "GET", server.URL+"/api/me", login(official), nil, 200)
	token := login(ordinary)
	for _, route := range []string{"GET /api/me", "PATCH /api/me", "GET /api/sessions", "DELETE /api/sessions/id", "GET /api/login-history",
		"POST /api/me/contact-changes", "POST /api/me/contact-changes/id/verify-existing", "POST /api/me/contact-changes/id/target-code", "POST /api/me/contact-changes/id/confirm",
		"POST /api/me/verification-codes", "PUT /api/me/email", "PUT /api/me/phone", "POST /api/reauth/verification-codes", "POST /api/reauth", "GET /api/me/personal-access-tokens",
		"POST /api/me/personal-access-tokens", "DELETE /api/me/personal-access-tokens/id", "POST /api/me/deletion/verification-codes", "POST /api/me/deletion"} {
		method, path, _ := strings.Cut(route, " ")
		userJSON(t, method, server.URL+path, token, nil, 403)
	}
	if _, err := a.store.UpdateClient(ordinary, func(c Client) (Client, error) { c.AccountCenterSelfService = true; return c, nil }); err != nil {
		t.Fatal(err)
	}
	userJSON(t, "GET", server.URL+"/api/me", token, nil, 200)
	for _, role := range []string{clientRoleResource, clientRoleWorkload} {
		if validateInteractiveClientPolicy(0, true, role) == nil {
			t.Fatalf("accepted %s", role)
		}
	}
}

func TestAccountCenterAdminRegistration(t *testing.T) {
	isolateTestDatabase(t)
	a, server, _ := newTestServer(t, Config{Issuer: "https://identity.test"})
	admin := directAdminAccessToken(t, a)
	post := map[string]any{"client_id": "account-registration", "redirect_uris": []string{testClientRedirectURI},
		"allowed_scopes": []string{"openid", "account:read"}, "allow_account_center_self_service": true}
	var created clientResponse
	if err := json.Unmarshal(userJSON(t, "POST", server.URL+"/admin/clients", admin, post, 201), &created); err != nil ||
		!created.AccountCenterSelfService || created.ClientSecret == "" {
		t.Fatal("admin registration did not persist account access")
	}
	endpoint := server.URL + "/admin/clients/" + created.ClientID
	for _, patch := range []map[string]any{{"name": "updated"}, {"allow_account_center_self_service": false}} {
		userJSON(t, "PATCH", endpoint, admin, patch, 200)
		var got clientResponse
		if err := json.Unmarshal(userJSON(t, "GET", endpoint, admin, nil, 200), &got); err != nil ||
			got.AccountCenterSelfService != (patch["name"] != nil) || got.ClientSecret != "" {
			t.Fatal("unexpected stored policy")
		}
	}
	userJSON(t, "PATCH", endpoint, admin, map[string]any{"allow_account_center_self_service": "true"}, 400)
}
