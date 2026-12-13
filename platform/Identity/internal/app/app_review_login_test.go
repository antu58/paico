package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"
)

const testAppReviewCode = "482619"

func TestConfigAppReviewLogin(t *testing.T) {
	valid := Config{SelfLoginEnabled: true, AppReviewUserID: "review-user", AppReviewClientID: "review-client", AppReviewCode: testAppReviewCode}
	for _, tc := range []struct {
		name   string
		config Config
		valid  bool
	}{
		{"disabled", Config{}, true},
		{"enabled", valid, true},
		{"missing user", Config{SelfLoginEnabled: true, AppReviewClientID: "review-client", AppReviewCode: testAppReviewCode}, false},
		{"missing client", Config{SelfLoginEnabled: true, AppReviewUserID: "review-user", AppReviewCode: testAppReviewCode}, false},
		{"missing code", Config{SelfLoginEnabled: true, AppReviewUserID: "review-user", AppReviewClientID: "review-client"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := tc.config.validateAppReviewLogin(); (err == nil) != tc.valid {
				t.Fatalf("configuration validity = %t, want %t", err == nil, tc.valid)
			}
		})
	}
	for _, code := range []string{"12345", "1234567", "１２３４５６", "12345a"} {
		config := valid
		config.AppReviewCode = code
		if err := config.validateAppReviewLogin(); err == nil || strings.Contains(err.Error(), code) {
			t.Fatal("invalid review code must be rejected without exposing it")
		}
	}
	valid.SelfLoginEnabled = false
	if err := valid.validateAppReviewLogin(); err == nil {
		t.Fatal("review login must not enable disabled self login")
	}
}

func TestConfigFromEnvAppReviewLogin(t *testing.T) {
	t.Setenv("IDENTITY_APP_REVIEW_USER_ID", " review-user ")
	t.Setenv("IDENTITY_APP_REVIEW_CLIENT_ID", " review-client ")
	t.Setenv("IDENTITY_APP_REVIEW_CODE", " "+testAppReviewCode+" ")
	t.Setenv("IDENTITY_SELF_LOGIN_ENABLED", "true")
	config := ConfigFromEnv().withDefaults()
	if config.AppReviewUserID != "review-user" || config.AppReviewClientID != "review-client" || config.AppReviewCode != testAppReviewCode {
		t.Fatal("review login configuration was not loaded and normalized")
	}
	if err := config.validateAppReviewLogin(); err != nil {
		t.Fatal(err)
	}
}

func newAppReviewTestServer(t *testing.T) (*App, *httptest.Server, *testSMTPServer, User) {
	t.Helper()
	user := newUser(time.Now())
	user.Name = "App Review"
	user.Email = "review-" + randomDigits(12) + "@example.test"
	identity, server, smtp := newTestServer(t, Config{
		Issuer: "http://identity.test", AppReviewUserID: user.ID,
		AppReviewClientID: testClientID, AppReviewCode: testAppReviewCode,
	})
	created, err := identity.store.CreateUser(user)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if _, err := identity.store.db.Exec(`DELETE FROM users WHERE id=$1 OR email=$2`, user.ID, user.Email); err != nil {
			t.Errorf("delete review test user: %v", err)
		}
	})
	return identity, server, smtp, created
}

func appReviewRequest(t *testing.T, identity *App, path, challenge, identifier, code string) *httptest.ResponseRecorder {
	t.Helper()
	payload := map[string]string{"login_challenge": challenge, "identifier": identifier}
	if path == "/login" {
		payload["verification_code"] = code
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("Accept", "application/json")
	w := httptest.NewRecorder()
	identity.Routes().ServeHTTP(w, r)
	return w
}

func appReviewAuthCode(t *testing.T, response *httptest.ResponseRecorder) string {
	t.Helper()
	if response.Code != http.StatusOK {
		t.Fatalf("review login status = %d: %s", response.Code, response.Body.String())
	}
	var payload struct {
		ResponseParameters map[string]string `json:"response_parameters"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &payload); err != nil || payload.ResponseParameters["code"] == "" {
		t.Fatal("review login did not return an authorization code")
	}
	return payload.ResponseParameters["code"]
}

func TestAppReviewLoginIssuesNormalTokensWithoutContactVerificationOrSharedSSO(t *testing.T) {
	identity, server, smtp, user := newAppReviewTestServer(t)
	challenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid profile email")
	issued := appReviewRequest(t, identity, "/login/codes", challenge, strings.ToUpper(user.Email), "")
	if issued.Code != http.StatusOK || strings.Contains(issued.Body.String(), testAppReviewCode) {
		t.Fatal("review code must be accepted without returning its value")
	}
	select {
	case <-smtp.codes:
		t.Fatal("review login must not send email")
	default:
	}
	if identity.store.VerifyCode(user.Email, "login", challenge, testClientID, testAppReviewCode, time.Now()) {
		t.Fatal("review code must not become an ordinary contact verification code")
	}
	login := appReviewRequest(t, identity, "/login", challenge, user.Email, testAppReviewCode)
	code := appReviewAuthCode(t, login)
	if len(login.Result().Cookies()) != 0 {
		t.Fatal("review login must not create a cross-client SSO cookie")
	}
	tokens := exchangeAuthorizationCode(t, server.URL, code, testClientRedirectURI, testClientID, testClientSecret)
	_, claims, _, _, err := parseJWT(tokens.IDToken)
	if err != nil || claims["sub"] != user.Subject || claims["email_verified"] != false || claims["acr"] != appReviewLoginACR || !reflect.DeepEqual(claims["amr"], []any{"pwd"}) {
		t.Fatal("review token must identify the existing user and static credential without verifying the contact")
	}
	after, found, err := identity.store.UserByIdentifier(user.Email)
	if err != nil || !found || after.ID != user.ID || after.EmailVerified {
		t.Fatal("review login changed the user or contact verification status")
	}
	refreshed := postForm(t, server.URL+"/oauth2/token", url.Values{
		"grant_type": {"refresh_token"}, "client_id": {testClientID},
		"client_secret": {testClientSecret}, "refresh_token": {tokens.RefreshToken},
	})
	var refreshedTokens testTokenPayload
	if err := json.Unmarshal(refreshed, &refreshedTokens); err != nil || refreshedTokens.AccessToken == "" || refreshedTokens.RefreshToken == "" {
		t.Fatal("review login must support normal refresh-token rotation")
	}
}

func TestAppReviewLoginMobilePublicClientWithPKCEAndLogout(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		autoRegistrationEnabled bool
	}{
		{"public registration", true},
		{"private registration", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			identity, server, _, user := newAppReviewTestServer(t)
			identity.config.AutoRegistrationEnabled = tc.autoRegistrationEnabled
			phone := "138" + randomDigits(8)
			if _, err := identity.store.UpdateUser(user.ID, func(u User) (User, error) {
				u.Phone = phone
				return u, nil
			}); err != nil {
				t.Fatal(err)
			}
			clientID := "example-review-" + randomDigits(8)
			redirectURI := "com.example.music:/auth/callback"
			resource := "https://app.paico.example.com/example"
			client := testClient(clientID, "", redirectURI)
			client.AllowedScopes = []string{"openid", "profile", "email"}
			client.AllowedResources = []string{resource}
			client.TokenEndpointAuthMethods = []string{clientAuthMethodNone}
			registerTestClient(t, identity, client)
			identity.config.AppReviewClientID = clientID

			params := url.Values{
				"response_type": {"code"}, "client_id": {clientID}, "redirect_uri": {redirectURI},
				"scope": {"openid profile email"}, "resource": {resource}, "state": {"mobile-review-state"},
				"identity_provider": {"self"}, "code_challenge": {pkceS256Challenge(testCodeVerifier)},
				"code_challenge_method": {pkceMethodS256},
			}
			r := httptest.NewRequest(http.MethodGet, "/oauth2/authorize?"+params.Encode(), nil)
			r.Header.Set("Accept", "application/json")
			w := httptest.NewRecorder()
			identity.Routes().ServeHTTP(w, r)
			var authorization struct {
				LoginChallenge string `json:"login_challenge"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &authorization); err != nil || w.Code != http.StatusOK || authorization.LoginChallenge == "" {
				t.Fatalf("mobile authorization status = %d: %s", w.Code, w.Body.String())
			}
			if issued := appReviewRequest(t, identity, "/login/codes", authorization.LoginChallenge, "+86"+phone, ""); issued.Code != http.StatusOK {
				t.Fatalf("mobile review code issuance status = %d", issued.Code)
			}
			form := url.Values{
				"login_challenge": {authorization.LoginChallenge}, "identifier": {phone}, "verification_code": {testAppReviewCode},
			}
			r = httptest.NewRequest(http.MethodPost, "/login", strings.NewReader(form.Encode()))
			r.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			w = httptest.NewRecorder()
			identity.Routes().ServeHTTP(w, r)
			if w.Code != http.StatusFound {
				t.Fatalf("mobile login status = %d: %s", w.Code, w.Body.String())
			}
			callback, err := url.Parse(w.Header().Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			callbackParams := callback.Query()
			callback.RawQuery = ""
			if callback.String() != redirectURI || callbackParams.Get("code") == "" || callbackParams.Get("state") != "mobile-review-state" {
				t.Fatal("mobile login must return the authorization code and original state to the registered native callback")
			}
			if len(w.Result().Cookies()) != 0 {
				t.Fatal("mobile review login must not create a shared SSO cookie")
			}

			body := postForm(t, server.URL+"/oauth2/token", url.Values{
				"grant_type": {"authorization_code"}, "client_id": {clientID}, "redirect_uri": {redirectURI},
				"code": {callbackParams.Get("code")}, "code_verifier": {testCodeVerifier}, "resource": {resource},
			})
			var tokens testTokenPayload
			if err := json.Unmarshal(body, &tokens); err != nil || tokens.AccessToken == "" || tokens.IDToken == "" || tokens.RefreshToken == "" {
				t.Fatal("mobile public client must receive tokens without a client secret")
			}
			_, claims, _, _, err := parseJWT(tokens.AccessToken)
			if err != nil || claims["sub"] != user.Subject || !reflect.DeepEqual(audienceList(claims["aud"]), []string{resource}) {
				t.Fatal("mobile access token must identify the review user and requested business resource")
			}
			userJSON(t, http.MethodGet, server.URL+"/api/me", tokens.AccessToken, nil, http.StatusForbidden)
			body = postForm(t, server.URL+"/oauth2/token", url.Values{
				"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {tokens.RefreshToken}, "resource": {resource},
			})
			var refreshed testTokenPayload
			if err := json.Unmarshal(body, &refreshed); err != nil || refreshed.AccessToken == "" || refreshed.RefreshToken == "" || refreshed.RefreshToken == tokens.RefreshToken {
				t.Fatal("mobile public client must refresh and rotate tokens without a client secret")
			}
			userJSON(t, http.MethodPost, server.URL+"/api/logout", refreshed.AccessToken, nil, http.StatusOK)
			userJSON(t, http.MethodGet, server.URL+"/api/me", refreshed.AccessToken, nil, http.StatusUnauthorized)
			response, err := http.Post(server.URL+"/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(url.Values{
				"grant_type": {"refresh_token"}, "client_id": {clientID}, "refresh_token": {refreshed.RefreshToken}, "resource": {resource},
			}.Encode()))
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var denied map[string]string
			if err := json.NewDecoder(response.Body).Decode(&denied); err != nil || response.StatusCode != http.StatusBadRequest || denied["error"] != "invalid_grant" {
				t.Fatal("mobile refresh token must be rejected after logout")
			}
		})
	}
}

func TestAppReviewLoginRequiresIssuedUnexpiredChallengeBoundCode(t *testing.T) {
	identity, server, _, user := newAppReviewTestServer(t)
	challenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid email")
	other := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid email")
	if w := appReviewRequest(t, identity, "/login", challenge, user.Email, testAppReviewCode); w.Code != http.StatusBadRequest {
		t.Fatal("review code was accepted without issuance")
	}
	if w := appReviewRequest(t, identity, "/login/codes", challenge, user.Email, ""); w.Code != http.StatusOK {
		t.Fatal("review code issuance failed")
	}
	for _, attempt := range []struct{ challenge, code string }{{other, testAppReviewCode}, {challenge, "000000"}} {
		if w := appReviewRequest(t, identity, "/login", attempt.challenge, user.Email, attempt.code); w.Code != http.StatusBadRequest {
			t.Fatal("review login accepted a wrong code or different challenge")
		}
	}
	appReviewAuthCode(t, appReviewRequest(t, identity, "/login", challenge, user.Email, testAppReviewCode))
	if w := appReviewRequest(t, identity, "/login", challenge, user.Email, testAppReviewCode); w.Code != http.StatusBadRequest {
		t.Fatal("review login challenge was replayed")
	}
	if w := appReviewRequest(t, identity, "/login/codes", other, user.Email, ""); w.Code != http.StatusOK {
		t.Fatal("review account cannot request a new challenge-bound copy of its code")
	}
	key := identity.store.redisKey("verification_code", appReviewLoginPurpose, other, testClientID, user.Email)
	if err := identity.store.redis.PExpire(context.Background(), key, time.Millisecond).Err(); err != nil {
		t.Fatal(err)
	}
	time.Sleep(10 * time.Millisecond)
	if w := appReviewRequest(t, identity, "/login", other, user.Email, testAppReviewCode); w.Code != http.StatusBadRequest {
		t.Fatal("expired review code was accepted")
	}
	challenge = beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid email")
	if w := appReviewRequest(t, identity, "/login/codes", challenge, user.Email, ""); w.Code != http.StatusOK {
		t.Fatal("review code issuance failed")
	}
	for range 5 {
		if w := appReviewRequest(t, identity, "/login", challenge, user.Email, "000000"); w.Code != http.StatusBadRequest {
			t.Fatal("incorrect review code was accepted")
		}
	}
	if w := appReviewRequest(t, identity, "/login", challenge, user.Email, testAppReviewCode); w.Code != http.StatusBadRequest {
		t.Fatal("review code survived five incorrect attempts")
	}
}

func TestAppReviewLoginSupportsPhoneWithoutSMSOrContactVerification(t *testing.T) {
	identity, server, _, user := newAppReviewTestServer(t)
	phone := "138" + randomDigits(8)
	if _, err := identity.store.UpdateUser(user.ID, func(u User) (User, error) {
		u.Phone = phone
		return u, nil
	}); err != nil {
		t.Fatal(err)
	}
	challenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid phone")
	if w := appReviewRequest(t, identity, "/login/codes", challenge, "+86"+phone, ""); w.Code != http.StatusOK {
		t.Fatal("phone review code issuance failed")
	}
	appReviewAuthCode(t, appReviewRequest(t, identity, "/login", challenge, phone, testAppReviewCode))
	after, found, err := identity.store.UserByIdentifier(phone)
	if err != nil || !found || after.ID != user.ID || after.PhoneVerified {
		t.Fatal("review login must preserve the phone ownership verification status")
	}
}

func TestAppReviewLoginDoesNotIssueUsableCodesForPrivilegedOrDisabledUsers(t *testing.T) {
	for _, kind := range []string{"administrator", "disabled"} {
		t.Run(kind, func(t *testing.T) {
			identity, server, smtp, user := newAppReviewTestServer(t)
			if _, err := identity.store.UpdateUser(user.ID, func(u User) (User, error) {
				u.IsAdmin = kind == "administrator"
				u.Disabled = kind == "disabled"
				return u, nil
			}); err != nil {
				t.Fatal(err)
			}
			challenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid email")
			if w := appReviewRequest(t, identity, "/login/codes", challenge, user.Email, ""); w.Code != http.StatusOK {
				t.Fatal("review code request must retain its generic accepted response")
			}
			if w := appReviewRequest(t, identity, "/login", challenge, user.Email, testAppReviewCode); w.Code != http.StatusBadRequest {
				t.Fatal("review credential authenticated an administrator or disabled user")
			}
			select {
			case <-smtp.codes:
				t.Fatal("ineligible review account unexpectedly received email")
			default:
			}
		})
	}
}

func TestAppReviewLoginRechecksUserAndConfiguration(t *testing.T) {
	for _, change := range []string{"disabled", "administrator", "deleted and replaced", "configuration disabled", "code rotated", "client changed"} {
		t.Run(change, func(t *testing.T) {
			identity, server, _, user := newAppReviewTestServer(t)
			challenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid email")
			if w := appReviewRequest(t, identity, "/login/codes", challenge, user.Email, ""); w.Code != http.StatusOK {
				t.Fatal("review code issuance failed")
			}
			switch change {
			case "disabled", "administrator":
				_, err := identity.store.UpdateUser(user.ID, func(u User) (User, error) {
					u.Disabled = change == "disabled"
					u.IsAdmin = change == "administrator"
					return u, nil
				})
				if err != nil {
					t.Fatal(err)
				}
			case "deleted and replaced":
				if _, err := identity.store.db.Exec(`DELETE FROM users WHERE id=$1`, user.ID); err != nil {
					t.Fatal(err)
				}
				replacement := newUser(time.Now())
				replacement.Email = user.Email
				if _, err := identity.store.CreateUser(replacement); err != nil {
					t.Fatal(err)
				}
			case "configuration disabled":
				identity.config.AppReviewUserID, identity.config.AppReviewClientID, identity.config.AppReviewCode = "", "", ""
			case "code rotated":
				identity.config.AppReviewCode = "739251"
			case "client changed":
				identity.config.AppReviewClientID = "other-client"
			}
			if w := appReviewRequest(t, identity, "/login", challenge, user.Email, testAppReviewCode); w.Code != http.StatusBadRequest {
				t.Fatalf("review credential survived %s: %d", change, w.Code)
			}
		})
	}
}

func TestAppReviewLoginDoesNotReplaceOrdinaryCodesOrRegisterUsers(t *testing.T) {
	identity, server, smtp, user := newAppReviewTestServer(t)
	unknown := "unknown-review-" + randomDigits(12) + "@example.test"
	t.Cleanup(func() {
		if _, err := identity.store.db.Exec(`DELETE FROM users WHERE email=$1`, unknown); err != nil {
			t.Errorf("delete ordinary login test user: %v", err)
		}
	})
	challenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid email")
	if w := appReviewRequest(t, identity, "/login", challenge, unknown, testAppReviewCode); w.Code != http.StatusBadRequest {
		t.Fatal("review credential was accepted for another identifier")
	}
	if _, found, err := identity.store.UserByIdentifier(unknown); err != nil || found {
		t.Fatal("review credential created an account")
	}
	_ = loginAndGetCode(t, smtp, server.URL, testClientID, testClientRedirectURI, "openid email", unknown)
	otherClientID, otherSecret, otherRedirect := "other-review-client", "other-review-secret", "https://other.test/callback"
	registerTestClient(t, identity, testClient(otherClientID, otherSecret, otherRedirect))
	otherChallenge := beginLoginAndGetChallenge(t, server.URL, otherClientID, otherRedirect, "openid email")
	if w := appReviewRequest(t, identity, "/login", otherChallenge, user.Email, testAppReviewCode); w.Code != http.StatusBadRequest {
		t.Fatal("review credential was accepted for another client")
	}
	_ = loginAndGetCode(t, smtp, server.URL, otherClientID, otherRedirect, "openid email", user.Email)
}

func TestAppReviewLoginKeepsCooldownAndRequestLimits(t *testing.T) {
	for _, kind := range []string{"cooldown", "identifier quota", "login quota"} {
		t.Run(kind, func(t *testing.T) {
			identity, server, _, user := newAppReviewTestServer(t)
			if kind == "cooldown" {
				identity.config.VerificationCodeCooldown = time.Minute
			}
			if kind == "identifier quota" {
				identity.config.VerificationCodeRateLimit = 1
			}
			challenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid email")
			if w := appReviewRequest(t, identity, "/login/codes", challenge, user.Email, ""); w.Code != http.StatusOK {
				t.Fatal("review code issuance failed")
			}
			path := "/login/codes"
			if kind == "login quota" {
				identity.config.LoginRateLimit = 1
				if w := appReviewRequest(t, identity, "/login", challenge, user.Email, "000000"); w.Code != http.StatusBadRequest {
					t.Fatal("incorrect review code was accepted")
				}
				path = "/login"
			}
			w := appReviewRequest(t, identity, path, challenge, user.Email, testAppReviewCode)
			if w.Code != http.StatusTooManyRequests || w.Header().Get("Retry-After") == "" {
				t.Fatalf("review login bypassed %s: %d", kind, w.Code)
			}
		})
	}
}
