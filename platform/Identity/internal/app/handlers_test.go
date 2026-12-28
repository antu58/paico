package app

import (
	"bufio"
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

type testTokenPayload struct {
	AccessToken  string `json:"access_token"`
	IDToken      string `json:"id_token"`
	RefreshToken string `json:"refresh_token"`
	TokenType    string `json:"token_type"`
	Scope        string `json:"scope"`
}

const (
	testCodeVerifier      = "test-code-verifier-1234567890123456789012345"
	testClientID          = "identity-test-client"
	testClientSecret      = "identity-test-secret"
	testClientRedirectURI = "https://client.test/callback"
	testUserEmail         = "example-admin@paico.example.com"
)

func TestIndexOnlyServesExactRoot(t *testing.T) {
	app := &App{config: Config{
		ProjectName:        "Identity",
		Issuer:             "https://identity.test",
		AccountFrontendURL: "http://account.test",
	}}

	root := httptest.NewRecorder()
	app.handleIndex(root, httptest.NewRequest(http.MethodGet, "/", nil))
	if root.Code != http.StatusOK {
		t.Fatalf("root status = %d, want %d", root.Code, http.StatusOK)
	}

	browserRequest := httptest.NewRequest(http.MethodGet, "/?from=identity", nil)
	browserRequest.Header.Set("Accept", "text/html,application/xhtml+xml")
	browser := httptest.NewRecorder()
	app.handleIndex(browser, browserRequest)
	if browser.Code != http.StatusOK || !strings.HasPrefix(browser.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("browser root must remain an API response: status=%d", browser.Code)
	}
	if browser.Header().Get("Location") != "" {
		t.Fatal("Identity must not redirect its root to a maintained frontend")
	}

	unknown := httptest.NewRecorder()
	app.handleIndex(unknown, httptest.NewRequest(http.MethodGet, "/unknown", nil))
	if unknown.Code != http.StatusNotFound {
		t.Fatalf("unknown status = %d, want %d", unknown.Code, http.StatusNotFound)
	}
}

func testConfig(t *testing.T, config Config) Config {
	t.Helper()
	config.DatabaseURL = testDatabaseURL(t)
	config.RedisAddr = testEnv("IDENTITY_TEST_REDIS_ADDR", "localhost:26379")
	config.RedisPassword = os.Getenv("IDENTITY_TEST_REDIS_PASSWORD")
	config.RedisDB = 0
	config.RedisKeyPrefix = "PaiCo:test:" + randomToken(8)
	config.SigningKeyEncryptionKey = testEnv("IDENTITY_TEST_SIGNING_KEY_ENCRYPTION_KEY", "PaiCo-dev-signing-key-encryption-secret-change-me")
	config.ProviderSecretEncryptionKey = testEnv("IDENTITY_TEST_PROVIDER_SECRET_ENCRYPTION_KEY", "PaiCo-dev-provider-secret-encryption-secret-change-me")
	if config.AccountFrontendClientID == "" {
		config.AccountFrontendClientID = testClientID
	}
	if config.VerificationCodeCooldown == 0 {
		config.VerificationCodeCooldown = -time.Second
	}
	config.VerificationCodeRateLimit = 100
	config.LoginRateLimit = 100
	config.TokenRateLimit = 1000
	config.AdminRateLimit = 1000
	return config
}

func testDatabaseURL(t *testing.T) string {
	t.Helper()
	databaseURL := os.Getenv("IDENTITY_TEST_DATABASE_URL")
	if strings.TrimSpace(databaseURL) == "" {
		t.Skip("set IDENTITY_TEST_DATABASE_URL to an isolated database with Redis")
	}
	return databaseURL
}

func testEnv(key, fallback string) string {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	return value
}

type testSMTPServer struct {
	listener net.Listener
	codes    chan string
}

func newTestServer(t *testing.T, config Config, clients ...Client) (*App, *httptest.Server, *testSMTPServer) {
	return newTestServerWithModes(t, config, true, true, clients...)
}

func newPrivateTestServer(t *testing.T, config Config, clients ...Client) (*App, *httptest.Server, *testSMTPServer) {
	return newTestServerWithModes(t, config, false, true, clients...)
}

func newSelfLoginDisabledTestServer(t *testing.T, config Config, clients ...Client) (*App, *httptest.Server, *testSMTPServer) {
	return newTestServerWithModes(t, config, true, false, clients...)
}

func newPrivateSelfLoginDisabledTestServer(t *testing.T, config Config, clients ...Client) (*App, *httptest.Server, *testSMTPServer) {
	return newTestServerWithModes(t, config, false, false, clients...)
}

func newTestServerWithModes(t *testing.T, config Config, autoRegistrationEnabled, selfLoginEnabled bool, clients ...Client) (*App, *httptest.Server, *testSMTPServer) {
	t.Helper()
	config.AutoRegistrationEnabled = autoRegistrationEnabled
	config.SelfLoginEnabled = selfLoginEnabled

	smtpServer := startTestSMTPServer(t)
	host, port, err := net.SplitHostPort(smtpServer.listener.Addr().String())
	if err != nil {
		t.Fatalf("parse smtp listener addr: %v", err)
	}
	config.SMTPHost = host
	config.SMTPPort = port
	config.SMTPUsername = "test"
	config.SMTPPassword = "test"
	config.SMTPFrom = "identity@example.test"

	identity, err := New(testConfig(t, config))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	t.Cleanup(func() {
		_ = identity.Close()
	})
	if _, err := identity.store.db.Exec(`DELETE FROM identity_providers`); err != nil {
		t.Fatalf("reset identity providers: %v", err)
	}
	if len(clients) == 0 {
		clients = []Client{testClient(testClientID, testClientSecret, testClientRedirectURI)}
	}
	for _, client := range clients {
		registerTestClient(t, identity, client)
	}
	server := httptest.NewServer(identity.Routes())
	t.Cleanup(server.Close)
	return identity, server, smtpServer
}

func testClient(clientID, clientSecret string, redirectURIs ...string) Client {
	now := time.Now()
	if len(redirectURIs) == 0 {
		redirectURIs = []string{testClientRedirectURI}
	}
	return Client{
		ID:           clientID,
		Secret:       clientSecret,
		Name:         "Test client",
		RedirectURIs: append([]string(nil), redirectURIs...),
		AllowedScopes: append([]string{"openid", "profile", "email", "phone"},
			identityResourceScopes...),
		AllowedLoginWays: []string{"self", "google", "apple", "enterprise_oidc"},
		CreatedAt:        now,
		UpdatedAt:        now,
	}
}

func registerTestClient(t *testing.T, identity *App, client Client) {
	t.Helper()
	if _, err := identity.store.db.Exec(`DELETE FROM clients WHERE id=$1`, client.ID); err != nil {
		t.Fatalf("reset test client: %v", err)
	}
	if err := identity.store.CreateClient(client); err != nil {
		t.Fatalf("register test client: %v", err)
	}
}

func startTestSMTPServer(t *testing.T) *testSMTPServer {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("start smtp listener: %v", err)
	}
	server := &testSMTPServer{
		listener: listener,
		codes:    make(chan string, 16),
	}
	t.Cleanup(func() {
		_ = listener.Close()
	})
	go server.serve()
	return server
}

func (s *testSMTPServer) serve() {
	for {
		conn, err := s.listener.Accept()
		if err != nil {
			return
		}
		go s.handle(conn)
	}
}

func (s *testSMTPServer) handle(conn net.Conn) {
	defer conn.Close()
	reader := bufio.NewReader(conn)
	writer := bufio.NewWriter(conn)
	writeSMTPLine(writer, "220 identity test smtp")
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			return
		}
		command := strings.TrimRight(line, "\r\n")
		upper := strings.ToUpper(command)
		switch {
		case strings.HasPrefix(upper, "EHLO"):
			writeSMTPLine(writer, "250-localhost")
			writeSMTPLine(writer, "250 AUTH PLAIN")
		case strings.HasPrefix(upper, "HELO"):
			writeSMTPLine(writer, "250 localhost")
		case strings.HasPrefix(upper, "AUTH"):
			writeSMTPLine(writer, "235 authentication successful")
		case strings.HasPrefix(upper, "MAIL FROM"):
			writeSMTPLine(writer, "250 ok")
		case strings.HasPrefix(upper, "RCPT TO"):
			writeSMTPLine(writer, "250 ok")
		case strings.HasPrefix(upper, "DATA"):
			writeSMTPLine(writer, "354 end data with <CR><LF>.<CR><LF>")
			var message strings.Builder
			for {
				dataLine, err := reader.ReadString('\n')
				if err != nil {
					return
				}
				if strings.TrimRight(dataLine, "\r\n") == "." {
					break
				}
				message.WriteString(dataLine)
			}
			if code := extractVerificationCode(message.String()); code != "" {
				s.codes <- code
			}
			writeSMTPLine(writer, "250 ok")
		case strings.HasPrefix(upper, "QUIT"):
			writeSMTPLine(writer, "221 bye")
			return
		default:
			writeSMTPLine(writer, "250 ok")
		}
	}
}

func writeSMTPLine(writer *bufio.Writer, line string) {
	_, _ = writer.WriteString(line + "\r\n")
	_ = writer.Flush()
}

func extractVerificationCode(message string) string {
	matches := regexp.MustCompile(`验证码为：([0-9]{6})`).FindStringSubmatch(message)
	if len(matches) != 2 {
		return ""
	}
	return matches[1]
}

func (s *testSMTPServer) nextCode(t *testing.T) string {
	t.Helper()
	select {
	case code := <-s.codes:
		return code
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for verification code email")
		return ""
	}
}

func TestOIDCAuthorizationCodeFlow(t *testing.T) {
	_, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email phone", testUserEmail)

	tokenResponse := postForm(t, server.URL+"/oauth2/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {authCode},
		"redirect_uri":  {testClientRedirectURI},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
		"code_verifier": {testCodeVerifier},
	})
	var tokenPayload struct {
		AccessToken  string `json:"access_token"`
		IDToken      string `json:"id_token"`
		RefreshToken string `json:"refresh_token"`
		TokenType    string `json:"token_type"`
	}
	if err := json.Unmarshal(tokenResponse, &tokenPayload); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if tokenPayload.AccessToken == "" || tokenPayload.IDToken == "" {
		t.Fatal("expected access_token and id_token")
	}
	if tokenPayload.RefreshToken == "" {
		t.Fatal("expected refresh_token")
	}
	if tokenPayload.TokenType != "Bearer" {
		t.Fatalf("token_type = %q, want Bearer", tokenPayload.TokenType)
	}
	_, idTokenClaims, _, _, err := parseJWT(tokenPayload.IDToken)
	if err != nil {
		t.Fatalf("parse id_token: %v", err)
	}
	if idTokenClaims["azp"] != testClientID {
		t.Fatalf("id_token azp = %v, want %s", idTokenClaims["azp"], testClientID)
	}
	if _, ok := idTokenClaims["nbf"]; !ok {
		t.Fatal("expected id_token nbf claim")
	}
	if idTokenClaims["acr"] != "urn:identity:acr:otp" {
		t.Fatalf("id_token acr = %v, want urn:identity:acr:otp", idTokenClaims["acr"])
	}
	if amr, ok := idTokenClaims["amr"].([]any); !ok || len(amr) != 1 || amr[0] != "otp" {
		t.Fatalf("id_token amr = %v, want [otp]", idTokenClaims["amr"])
	}
	_, accessTokenClaims, _, _, err := parseJWT(tokenPayload.AccessToken)
	if err != nil {
		t.Fatalf("parse access_token: %v", err)
	}
	if accessTokenClaims["client_id"] != testClientID {
		t.Fatalf("access_token client_id = %v, want %s", accessTokenClaims["client_id"], testClientID)
	}
	if _, ok := accessTokenClaims["jti"]; !ok {
		t.Fatal("expected access_token jti")
	}
	if _, ok := accessTokenClaims["sid"]; !ok {
		t.Fatal("expected access_token sid")
	}

	userInfoRequest, err := http.NewRequest(http.MethodGet, server.URL+"/oauth2/userinfo", nil)
	if err != nil {
		t.Fatalf("create userinfo request: %v", err)
	}
	userInfoRequest.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	userInfoResponse, err := http.DefaultClient.Do(userInfoRequest)
	if err != nil {
		t.Fatalf("userinfo request: %v", err)
	}
	defer userInfoResponse.Body.Close()
	if userInfoResponse.StatusCode != http.StatusOK {
		t.Fatalf("userinfo status = %d, want %d", userInfoResponse.StatusCode, http.StatusOK)
	}
	var userInfo map[string]any
	if err := json.NewDecoder(userInfoResponse.Body).Decode(&userInfo); err != nil {
		t.Fatalf("decode userinfo response: %v", err)
	}
	if userInfo["email"] != testUserEmail {
		t.Fatalf("email = %v, want %s", userInfo["email"], testUserEmail)
	}
	if userInfo["email_verified"] != true {
		t.Fatalf("email_verified = %v, want true", userInfo["email_verified"])
	}
}

func TestSelfLoginDoesNotEnumerateUnregisteredUserWhenAutoRegistrationDisabled(t *testing.T) {
	identity, server, smtpServer := newPrivateTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	identifier := "closed-registration-" + randomDigits(8) + "@example.com"
	loginChallenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid profile email")
	codeBody := userJSON(t, http.MethodPost, server.URL+"/login/codes", "", map[string]string{
		"login_challenge": loginChallenge,
		"identifier":      identifier,
	}, http.StatusOK)
	var codePayload map[string]string
	if err := json.Unmarshal(codeBody, &codePayload); err != nil {
		t.Fatalf("decode verification code error: %v", err)
	}
	if codePayload["status"] != "accepted" {
		t.Fatalf("verification code response = %#v, want generic accepted response", codePayload)
	}
	select {
	case code := <-smtpServer.codes:
		t.Fatalf("unregistered identifier received verification code %q", code)
	default:
	}

	verificationCode := "246810"
	if err := identity.store.SaveVerificationCode(VerificationCode{
		Identifier:     identifier,
		Purpose:        "login",
		LoginChallenge: loginChallenge,
		ClientID:       testClientID,
		Code:           verificationCode,
		ExpiresAt:      time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatalf("save verification code: %v", err)
	}
	loginForm := url.Values{
		"login_challenge":   {loginChallenge},
		"identifier":        {identifier},
		"verification_code": {verificationCode},
	}
	response, err := http.Post(server.URL+"/login", "application/x-www-form-urlencoded", strings.NewReader(loginForm.Encode()))
	if err != nil {
		t.Fatalf("login request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("login status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
	var payload map[string]string
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode login error: %v", err)
	}
	if payload["error"] != "invalid_grant" || payload["error_description"] != "invalid verification code" {
		t.Fatalf("login error = %#v, want generic invalid verification code", payload)
	}
	if _, found, err := identity.store.UserByIdentifier(identifier); err != nil {
		t.Fatalf("lookup user: %v", err)
	} else if found {
		t.Fatal("unregistered login must not create a user")
	}
}

func TestSelfLoginAutoRegistersUnregisteredUserWhenEnabled(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer:                  "http://PaiCo.test",
		AutoRegistrationEnabled: true,
	})

	identifier := "auto-registration-" + randomDigits(8) + "@example.com"
	loginChallenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid profile email")
	verificationCode := requestVerificationCode(t, server.URL, smtpServer, identifier, loginChallenge)
	body := userJSON(t, http.MethodPost, server.URL+"/login", "", map[string]string{
		"login_challenge":   loginChallenge,
		"identifier":        identifier,
		"verification_code": verificationCode,
	}, http.StatusOK)
	var payload struct {
		ResponseParameters map[string]string `json:"response_parameters"`
	}
	if err := json.Unmarshal(body, &payload); err != nil || payload.ResponseParameters["code"] == "" {
		t.Fatalf("auto-registration login response = %#v, err=%v", payload, err)
	}
	user, found, err := identity.store.UserByIdentifier(identifier)
	if err != nil || !found {
		t.Fatalf("auto-registered user found=%v err=%v", found, err)
	}
	if user.Email != identifier || !user.EmailVerified {
		t.Fatalf("auto-registered user = %#v, want verified email", user)
	}
}

func TestSelfLoginChallengeSurvivesInvalidIdentifier(t *testing.T) {
	_, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	identifier := "challenge-" + randomDigits(8) + "@example.com"
	loginChallenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid profile email")
	verificationCode := requestVerificationCode(t, server.URL, smtpServer, identifier, loginChallenge)

	response, err := http.Post(server.URL+"/login", "application/x-www-form-urlencoded", strings.NewReader(url.Values{
		"login_challenge":   {loginChallenge},
		"identifier":        {"not-an-email"},
		"verification_code": {verificationCode},
	}.Encode()))
	if err != nil {
		t.Fatalf("invalid login request: %v", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid login status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}

	loginRequest, err := http.NewRequest(http.MethodPost, server.URL+"/login", strings.NewReader(url.Values{
		"login_challenge":   {loginChallenge},
		"identifier":        {identifier},
		"verification_code": {verificationCode},
	}.Encode()))
	if err != nil {
		t.Fatalf("create login request: %v", err)
	}
	loginRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	client := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	loginResponse, err := client.Do(loginRequest)
	if err != nil {
		t.Fatalf("login request: %v", err)
	}
	defer loginResponse.Body.Close()
	if loginResponse.StatusCode != http.StatusFound {
		t.Fatalf("login status = %d, want %d", loginResponse.StatusCode, http.StatusFound)
	}
	redirectURL, err := url.Parse(loginResponse.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect location: %v", err)
	}
	if redirectURL.Query().Get("code") == "" {
		t.Fatal("expected authorization code after retrying same challenge")
	}
}

func TestRefreshTokenRotationRejectsReplay(t *testing.T) {
	_, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email", "refresh@example.com")
	tokenPayload := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)
	if tokenPayload.RefreshToken == "" {
		t.Fatal("expected refresh_token")
	}

	refreshResponse := postForm(t, server.URL+"/oauth2/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokenPayload.RefreshToken},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
	})
	var refreshed struct {
		AccessToken  string `json:"access_token"`
		RefreshToken string `json:"refresh_token"`
	}
	if err := json.Unmarshal(refreshResponse, &refreshed); err != nil {
		t.Fatalf("decode refresh response: %v", err)
	}
	if refreshed.AccessToken == "" || refreshed.RefreshToken == "" {
		t.Fatal("expected rotated access_token and refresh_token")
	}
	if refreshed.RefreshToken == tokenPayload.RefreshToken {
		t.Fatal("expected refresh token to rotate")
	}
	_, originalClaims, _, _, err := parseJWT(tokenPayload.AccessToken)
	if err != nil {
		t.Fatalf("parse original access_token: %v", err)
	}
	_, refreshedClaims, _, _, err := parseJWT(refreshed.AccessToken)
	if err != nil {
		t.Fatalf("parse refreshed access_token: %v", err)
	}
	originalSID, ok := originalClaims["sid"].(string)
	if !ok || originalSID == "" {
		t.Fatal("expected original access_token sid")
	}
	refreshedSID, ok := refreshedClaims["sid"].(string)
	if !ok || refreshedSID != originalSID {
		t.Fatalf("refreshed access_token sid = %v, want %v", refreshedClaims["sid"], originalSID)
	}

	response, err := http.Post(server.URL+"/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokenPayload.RefreshToken},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
	}.Encode()))
	if err != nil {
		t.Fatalf("replay refresh token: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("replay status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}

	userInfoRequest, err := http.NewRequest(http.MethodGet, server.URL+"/oauth2/userinfo", nil)
	if err != nil {
		t.Fatalf("create userinfo request: %v", err)
	}
	userInfoRequest.Header.Set("Authorization", "Bearer "+refreshed.AccessToken)
	userInfoResponse, err := http.DefaultClient.Do(userInfoRequest)
	if err != nil {
		t.Fatalf("userinfo after refresh replay: %v", err)
	}
	defer userInfoResponse.Body.Close()
	if userInfoResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("userinfo status after refresh replay = %d, want %d", userInfoResponse.StatusCode, http.StatusUnauthorized)
	}
}

func TestAccountBrowserRefreshTokenUsesHttpOnlyCookie(t *testing.T) {
	_, server, smtpServer := newTestServer(t, Config{
		Issuer:             "http://PaiCo.test",
		AccountFrontendURL: "http://account.test",
	})

	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email", "browser-session@example.com")
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {authCode},
		"redirect_uri":  {testClientRedirectURI},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
		"code_verifier": {testCodeVerifier},
	}
	tokenRequest, err := http.NewRequest(http.MethodPost, server.URL+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("create browser token request: %v", err)
	}
	tokenRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	tokenRequest.Header.Set("Origin", "http://account.test")
	tokenResponse, err := http.DefaultClient.Do(tokenRequest)
	if err != nil {
		t.Fatalf("browser token request: %v", err)
	}
	defer tokenResponse.Body.Close()
	if tokenResponse.StatusCode != http.StatusOK {
		t.Fatalf("browser token status = %d, want %d", tokenResponse.StatusCode, http.StatusOK)
	}
	var tokenPayload map[string]any
	if err := json.NewDecoder(tokenResponse.Body).Decode(&tokenPayload); err != nil {
		t.Fatalf("decode browser token response: %v", err)
	}
	if _, exposed := tokenPayload["refresh_token"]; exposed {
		t.Fatal("browser token response must not expose refresh_token to JavaScript")
	}
	if tokenPayload["browser_session"] != true || tokenPayload["access_token"] == "" {
		t.Fatalf("browser token payload = %#v", tokenPayload)
	}
	cookies := tokenResponse.Cookies()
	if len(cookies) != 1 {
		t.Fatalf("browser token cookies = %d, want 1", len(cookies))
	}
	refreshCookie := cookies[0]
	if refreshCookie.Name != "identity_account_refresh" || refreshCookie.Value == "" || !refreshCookie.HttpOnly || refreshCookie.SameSite != http.SameSiteStrictMode || refreshCookie.Path != "/" {
		t.Fatalf("browser refresh cookie = %#v", refreshCookie)
	}
	if refreshCookie.Secure {
		t.Fatal("development browser refresh cookie should not require HTTPS")
	}
	if tokenResponse.Header.Get("Access-Control-Allow-Credentials") != "true" || tokenResponse.Header.Get("Access-Control-Allow-Origin") != "http://account.test" {
		t.Fatalf("browser CORS headers = %#v", tokenResponse.Header)
	}

	refreshForm := url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
	}
	refreshRequest, err := http.NewRequest(http.MethodPost, server.URL+"/oauth2/token", strings.NewReader(refreshForm.Encode()))
	if err != nil {
		t.Fatalf("create browser refresh request: %v", err)
	}
	refreshRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	refreshRequest.Header.Set("Origin", "http://account.test")
	refreshRequest.AddCookie(refreshCookie)
	refreshResponse, err := http.DefaultClient.Do(refreshRequest)
	if err != nil {
		t.Fatalf("browser refresh request: %v", err)
	}
	defer refreshResponse.Body.Close()
	if refreshResponse.StatusCode != http.StatusOK {
		t.Fatalf("browser refresh status = %d, want %d", refreshResponse.StatusCode, http.StatusOK)
	}
	var refreshedPayload map[string]any
	if err := json.NewDecoder(refreshResponse.Body).Decode(&refreshedPayload); err != nil {
		t.Fatalf("decode browser refresh response: %v", err)
	}
	if _, exposed := refreshedPayload["refresh_token"]; exposed {
		t.Fatal("browser refresh response must not expose refresh_token to JavaScript")
	}
	rotatedCookies := refreshResponse.Cookies()
	if len(rotatedCookies) != 1 || rotatedCookies[0].Value == refreshCookie.Value {
		t.Fatalf("browser refresh cookie was not rotated: %#v", rotatedCookies)
	}
}

func TestRefreshTokenRotationRollsBackWhenIssueFails(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email", "refresh-rollback@example.com")
	tokenPayload := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)
	if tokenPayload.RefreshToken == "" {
		t.Fatal("expected refresh_token")
	}

	oldHash := tokenHash(tokenPayload.RefreshToken)
	failErr := errors.New("simulated access token persist failure")
	var familyID string
	_, err := identity.store.RotateRefreshToken(oldHash, time.Now(), func(old RefreshToken) (RefreshToken, error) {
		familyID = old.FamilyID
		_, next := identity.newRefreshToken(old.ClientID, old.UserID, old.Scope, old.Audience, old.FamilyID, time.Now(), "", "")
		return next, failErr
	})
	if !errors.Is(err, failErr) {
		t.Fatalf("RotateRefreshToken error = %v, want %v", err, failErr)
	}

	var usedAt sql.NullTime
	var replacedBy string
	if err := identity.store.db.QueryRow(`SELECT used_at, replaced_by FROM refresh_tokens WHERE token_hash=$1`, oldHash).Scan(&usedAt, &replacedBy); err != nil {
		t.Fatalf("read original refresh token: %v", err)
	}
	if usedAt.Valid {
		t.Fatal("original refresh token was marked used after failed rotation")
	}
	if replacedBy != "" {
		t.Fatalf("original refresh token replaced_by = %q, want empty", replacedBy)
	}

	var familyCount int
	if err := identity.store.db.QueryRow(`SELECT count(*) FROM refresh_tokens WHERE family_id=$1`, familyID).Scan(&familyCount); err != nil {
		t.Fatalf("count refresh token family: %v", err)
	}
	if familyCount != 1 {
		t.Fatalf("refresh token family count = %d, want 1", familyCount)
	}

	refreshResponse := postForm(t, server.URL+"/oauth2/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokenPayload.RefreshToken},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
	})
	var refreshed testTokenPayload
	if err := json.Unmarshal(refreshResponse, &refreshed); err != nil {
		t.Fatalf("decode refresh response: %v", err)
	}
	if refreshed.AccessToken == "" || refreshed.RefreshToken == "" {
		t.Fatal("expected original refresh token to remain usable after failed rotation")
	}
}

func TestAuthorizationCodeGrantRequiresPKCEVerifier(t *testing.T) {
	_, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email", "pkce@example.com")
	response, err := http.Post(server.URL+"/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {authCode},
		"redirect_uri":  {testClientRedirectURI},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
	}.Encode()))
	if err != nil {
		t.Fatalf("token request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
}

func TestAuthorizeSupportsCommonOIDCParameters(t *testing.T) {
	_, server, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	values := url.Values{
		"response_type":         {"code"},
		"client_id":             {testClientID},
		"redirect_uri":          {testClientRedirectURI},
		"scope":                 {"openid"},
		"state":                 {"state-123"},
		"nonce":                 {"nonce-123"},
		"login_hint":            {"hint@example.com"},
		"max_age":               {"0"},
		"claims":                {`{"id_token":{"email":{"essential":true}}}`},
		"code_challenge":        {pkceS256Challenge(testCodeVerifier)},
		"code_challenge_method": {pkceMethodS256},
	}
	request, err := http.NewRequest(http.MethodGet, server.URL+"/oauth2/authorize?"+values.Encode(), nil)
	if err != nil {
		t.Fatalf("create authorize request: %v", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("authorize status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	var authorizePayload struct {
		LoginChallenge string `json:"login_challenge"`
		LoginHint      string `json:"login_hint"`
	}
	if err := json.NewDecoder(response.Body).Decode(&authorizePayload); err != nil {
		t.Fatalf("decode authorize payload: %v", err)
	}
	if authorizePayload.LoginChallenge == "" {
		t.Fatal("expected login_challenge")
	}
	if authorizePayload.LoginHint != "hint@example.com" {
		t.Fatalf("login_hint = %q, want hint@example.com", authorizePayload.LoginHint)
	}

	values.Set("prompt", "none")
	values.Set("response_mode", responseModeFormPost)
	noRedirectClient := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	promptNoneResponse, err := noRedirectClient.Get(server.URL + "/oauth2/authorize?" + values.Encode())
	if err != nil {
		t.Fatalf("prompt none authorize request: %v", err)
	}
	defer promptNoneResponse.Body.Close()
	if promptNoneResponse.StatusCode != http.StatusOK {
		t.Fatalf("prompt none status = %d, want %d", promptNoneResponse.StatusCode, http.StatusOK)
	}
	body, err := io.ReadAll(promptNoneResponse.Body)
	if err != nil {
		t.Fatalf("read prompt none body: %v", err)
	}
	if !strings.Contains(string(body), `name="error" value="login_required"`) {
		t.Fatal("expected form_post login_required error")
	}
}

func TestAuthorizeSupportsPOST(t *testing.T) {
	client := testClient("post-authorize-client-"+randomDigits(8), testClientSecret, testClientRedirectURI)
	client.AllowedLoginWays = []string{"self"}
	_, server, _ := newTestServer(t, Config{Issuer: "http://PaiCo.test"}, client)
	values := url.Values{
		"response_type": {"code"}, "client_id": {client.ID}, "redirect_uri": {testClientRedirectURI},
		"scope": {"openid"}, "code_challenge": {pkceS256Challenge(testCodeVerifier)},
		"code_challenge_method": {pkceMethodS256},
	}
	request, err := http.NewRequest(http.MethodPost, server.URL+"/oauth2/authorize", strings.NewReader(values.Encode()))
	if err != nil {
		t.Fatalf("create authorize request: %v", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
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
}

func TestMobileSelfLoginJSONFlowWithPublicClient(t *testing.T) {
	mobileClientID := "mobile-client-" + randomDigits(8)
	mobileRedirectURI := "com.example.app:/oauth2redirect"
	mobileClient := testClient(mobileClientID, "", mobileRedirectURI)
	mobileClient.Secret = ""
	mobileClient.TokenEndpointAuthMethods = []string{clientAuthMethodNone}

	_, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	}, mobileClient)

	values := url.Values{
		"response_type":         {"code"},
		"client_id":             {mobileClientID},
		"redirect_uri":          {mobileRedirectURI},
		"scope":                 {"openid profile email"},
		"state":                 {"mobile-state"},
		"nonce":                 {"mobile-nonce"},
		"identity_provider":     {"self"},
		"code_challenge":        {pkceS256Challenge(testCodeVerifier)},
		"code_challenge_method": {pkceMethodS256},
	}
	request, err := http.NewRequest(http.MethodGet, server.URL+"/oauth2/authorize?"+values.Encode(), nil)
	if err != nil {
		t.Fatalf("create authorize request: %v", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("authorize status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	var authorizePayload struct {
		LoginChallenge string `json:"login_challenge"`
	}
	if err := json.NewDecoder(response.Body).Decode(&authorizePayload); err != nil {
		t.Fatalf("decode authorize payload: %v", err)
	}
	if authorizePayload.LoginChallenge == "" {
		t.Fatal("expected login_challenge")
	}

	identifier := "mobile-" + randomDigits(8) + "@example.com"
	verificationCode := requestVerificationCode(t, server.URL, smtpServer, identifier, authorizePayload.LoginChallenge)
	loginBody, err := json.Marshal(map[string]string{
		"login_challenge":   authorizePayload.LoginChallenge,
		"identifier":        identifier,
		"verification_code": verificationCode,
	})
	if err != nil {
		t.Fatalf("marshal login payload: %v", err)
	}
	loginRequest, err := http.NewRequest(http.MethodPost, server.URL+"/login", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("create login request: %v", err)
	}
	loginRequest.Header.Set("Content-Type", "application/json")
	loginResponse, err := http.DefaultClient.Do(loginRequest)
	if err != nil {
		t.Fatalf("login request: %v", err)
	}
	defer loginResponse.Body.Close()
	if loginResponse.StatusCode != http.StatusOK {
		t.Fatalf("login status = %d, want %d", loginResponse.StatusCode, http.StatusOK)
	}
	var loginPayload struct {
		RedirectURI        string            `json:"redirect_uri"`
		ResponseMode       string            `json:"response_mode"`
		ResponseParameters map[string]string `json:"response_parameters"`
	}
	if err := json.NewDecoder(loginResponse.Body).Decode(&loginPayload); err != nil {
		t.Fatalf("decode login payload: %v", err)
	}
	if loginPayload.ResponseParameters["code"] == "" || loginPayload.ResponseParameters["state"] != "mobile-state" || loginPayload.RedirectURI != mobileRedirectURI || loginPayload.ResponseMode != responseModeQuery {
		t.Fatalf("unexpected login payload: %#v", loginPayload)
	}

	tokenResponse := postForm(t, server.URL+"/oauth2/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {loginPayload.ResponseParameters["code"]},
		"redirect_uri":  {mobileRedirectURI},
		"client_id":     {mobileClientID},
		"code_verifier": {testCodeVerifier},
	})
	var tokenPayload testTokenPayload
	if err := json.Unmarshal(tokenResponse, &tokenPayload); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if tokenPayload.AccessToken == "" || tokenPayload.IDToken == "" || tokenPayload.RefreshToken == "" {
		t.Fatal("expected access_token, id_token, and refresh_token")
	}
}

func TestTokenEndpointEnforcesClientAuthMethodPolicy(t *testing.T) {
	client := testClient(testClientID, testClientSecret, testClientRedirectURI)
	client.TokenEndpointAuthMethods = []string{clientAuthMethodBasic}
	_, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	}, client)

	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email", "basic-only@example.com")
	form := url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {authCode},
		"redirect_uri":  {testClientRedirectURI},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
		"code_verifier": {testCodeVerifier},
	}
	postResponse, err := http.Post(server.URL+"/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("post token request: %v", err)
	}
	defer postResponse.Body.Close()
	if postResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("client_secret_post status = %d, want %d", postResponse.StatusCode, http.StatusUnauthorized)
	}

	form.Del("client_id")
	form.Del("client_secret")
	request, err := http.NewRequest(http.MethodPost, server.URL+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("create basic token request: %v", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.SetBasicAuth(testClientID, testClientSecret)
	basicResponse, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("basic token request: %v", err)
	}
	defer basicResponse.Body.Close()
	if basicResponse.StatusCode != http.StatusOK {
		t.Fatalf("client_secret_basic status = %d, want %d", basicResponse.StatusCode, http.StatusOK)
	}
}

func TestAuthorizationCodeGrantFiltersAdminScopesForNonAdmin(t *testing.T) {
	_, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	requestedScope := "openid profile email " + scopeAccountRead + " " + scopeAdminRead + " " + scopeAdminWrite
	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, requestedScope, "unified-user@example.com")
	tokenPayload := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)
	issuedScopes := strings.Fields(tokenPayload.Scope)
	if !slices.Contains(issuedScopes, scopeAccountRead) {
		t.Fatalf("issued scopes missing account scope: %q", tokenPayload.Scope)
	}
	if slices.Contains(issuedScopes, scopeAdminRead) || slices.Contains(issuedScopes, scopeAdminWrite) {
		t.Fatalf("non-admin user received admin scope: %q", tokenPayload.Scope)
	}
}

func TestReadyzDoesNotExposeDependencyError(t *testing.T) {
	identity := &App{}
	request := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	response := httptest.NewRecorder()

	identity.handleReadyz(response, request)

	if response.Code != http.StatusServiceUnavailable {
		t.Fatalf("readyz status = %d, want %d", response.Code, http.StatusServiceUnavailable)
	}
	body := response.Body.String()
	if strings.Contains(body, "store is not initialized") {
		t.Fatalf("readyz leaked dependency error: %s", body)
	}
	if !strings.Contains(body, "service unavailable") {
		t.Fatalf("readyz response = %s, want generic service unavailable error", body)
	}
}

func TestAccountAPIRequiresAccountScope(t *testing.T) {
	_, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email", "business-token@example.com")
	tokenPayload := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)

	userJSON(t, http.MethodGet, server.URL+"/api/me", tokenPayload.AccessToken, nil, http.StatusForbidden)
}

func TestVerificationCodeRejectsInvalidIdentifier(t *testing.T) {
	_, server, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	body, err := json.Marshal(map[string]string{"identifier": "not-an-email-or-phone"})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, server.URL+"/login/codes", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("verification code request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
}

func TestVerificationCodeRequiresCooldown(t *testing.T) {
	_, server, smtpServer := newTestServer(t, Config{
		Issuer:                   "http://PaiCo.test",
		VerificationCodeCooldown: time.Minute,
	})
	identifier := "cooldown-" + randomDigits(8) + "@example.com"
	loginChallenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid email")
	_ = requestVerificationCode(t, server.URL, smtpServer, identifier, loginChallenge)

	body, err := json.Marshal(map[string]string{"identifier": identifier, "login_challenge": loginChallenge})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, server.URL+"/login/codes", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("verification code request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusTooManyRequests {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusTooManyRequests)
	}
	if response.Header.Get("Retry-After") == "" {
		t.Fatal("expected Retry-After header")
	}
}

func TestUserCanListLoginHistoryAndRevokeSession(t *testing.T) {
	_, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	identifier := "session-" + randomDigits(8) + "@example.com"
	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email "+scopeAccountRead+" "+scopeAccountWrite, identifier)
	tokenPayload := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)

	historyResponse := userJSON(t, http.MethodGet, server.URL+"/api/login-history", tokenPayload.AccessToken, nil, http.StatusOK)
	var historyPayload struct {
		LoginEvents []struct {
			ClientID         string `json:"client_id"`
			IdentityProvider string `json:"identity_provider"`
			Success          bool   `json:"success"`
		} `json:"login_events"`
	}
	if err := json.Unmarshal(historyResponse, &historyPayload); err != nil {
		t.Fatalf("decode login history response: %v", err)
	}
	if len(historyPayload.LoginEvents) == 0 || historyPayload.LoginEvents[0].ClientID != testClientID || historyPayload.LoginEvents[0].IdentityProvider != "self" || !historyPayload.LoginEvents[0].Success {
		t.Fatalf("unexpected login history: %+v", historyPayload.LoginEvents)
	}

	sessionsResponse := userJSON(t, http.MethodGet, server.URL+"/api/sessions", tokenPayload.AccessToken, nil, http.StatusOK)
	var sessionsPayload struct {
		Sessions []struct {
			FamilyID string `json:"family_id"`
			ClientID string `json:"client_id"`
			Active   bool   `json:"active"`
		} `json:"sessions"`
	}
	if err := json.Unmarshal(sessionsResponse, &sessionsPayload); err != nil {
		t.Fatalf("decode sessions response: %v", err)
	}
	var activeFamilyID string
	for _, session := range sessionsPayload.Sessions {
		if session.ClientID == testClientID && session.Active {
			activeFamilyID = session.FamilyID
			break
		}
	}
	if activeFamilyID == "" {
		t.Fatalf("unexpected sessions: %+v", sessionsPayload.Sessions)
	}

	refreshResponse := postForm(t, server.URL+"/oauth2/token", url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokenPayload.RefreshToken},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
	})
	var refreshed testTokenPayload
	if err := json.Unmarshal(refreshResponse, &refreshed); err != nil {
		t.Fatalf("decode refresh response: %v", err)
	}
	userJSON(t, http.MethodGet, server.URL+"/api/me", refreshed.AccessToken, nil, http.StatusOK)

	userJSON(t, http.MethodDelete, server.URL+"/api/sessions/"+activeFamilyID, tokenPayload.AccessToken, nil, http.StatusOK)

	userInfoRequest, err := http.NewRequest(http.MethodGet, server.URL+"/oauth2/userinfo", nil)
	if err != nil {
		t.Fatalf("create userinfo request: %v", err)
	}
	userInfoRequest.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	userInfoResponse, err := http.DefaultClient.Do(userInfoRequest)
	if err != nil {
		t.Fatalf("userinfo revoked access token: %v", err)
	}
	defer userInfoResponse.Body.Close()
	if userInfoResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("userinfo status = %d, want %d", userInfoResponse.StatusCode, http.StatusUnauthorized)
	}

	response, err := http.Post(server.URL+"/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokenPayload.RefreshToken},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
	}.Encode()))
	if err != nil {
		t.Fatalf("refresh revoked session: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("refresh status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
}

func TestLogoutRevokesCurrentInteractiveSession(t *testing.T) {
	_, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	identifier := "logout-" + randomDigits(8) + "@example.com"
	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email "+scopeAccountRead, identifier)
	tokenPayload := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)

	userJSON(t, http.MethodPost, server.URL+"/api/logout", tokenPayload.AccessToken, nil, http.StatusOK)

	userInfoRequest, err := http.NewRequest(http.MethodGet, server.URL+"/oauth2/userinfo", nil)
	if err != nil {
		t.Fatalf("create userinfo request: %v", err)
	}
	userInfoRequest.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	userInfoResponse, err := http.DefaultClient.Do(userInfoRequest)
	if err != nil {
		t.Fatalf("userinfo after logout: %v", err)
	}
	defer userInfoResponse.Body.Close()
	if userInfoResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("userinfo status = %d, want %d", userInfoResponse.StatusCode, http.StatusUnauthorized)
	}

	response, err := http.Post(server.URL+"/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokenPayload.RefreshToken},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
	}.Encode()))
	if err != nil {
		t.Fatalf("refresh after logout: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("refresh status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
}

func TestLogoutAcceptsAdminScopedToken(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})
	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)

	userJSON(t, http.MethodPost, server.URL+"/api/logout", adminToken, nil, http.StatusOK)

	request, err := http.NewRequest(http.MethodGet, server.URL+"/admin/clients", nil)
	if err != nil {
		t.Fatalf("create admin request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+adminToken)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("admin request after logout: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("admin status = %d, want %d", response.StatusCode, http.StatusUnauthorized)
	}
}

func TestAdminCanDisableUserAndRevokeSessions(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	identifier := "disabled-user-" + randomDigits(8) + "@example.com"
	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email", identifier)
	tokenPayload := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)
	accessToken, err := identity.store.AccessToken(tokenPayload.AccessToken, time.Now())
	if err != nil {
		t.Fatalf("load access token metadata: %v", err)
	}
	ssoToken := randomToken(32)
	now := time.Now()
	if err := identity.store.SaveSSOSession(ssoToken, SSOSession{
		UserID:           accessToken.UserID,
		IdentityProvider: "self",
		AMR:              []string{"otp"},
		ACR:              "urn:identity:acr:otp",
		AuthTime:         now,
		CreatedAt:        now,
		LastUsedAt:       now,
		ExpiresAt:        now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("save disabled user SSO session: %v", err)
	}

	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)
	userJSON(t, http.MethodPatch, server.URL+"/admin/users/"+accessToken.UserID, adminToken, map[string]any{
		"disabled": true,
	}, http.StatusOK)
	if _, err := identity.store.SSOSession(ssoToken, time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("disabled user SSO session error = %v, want ErrNotFound", err)
	}

	userInfoRequest, err := http.NewRequest(http.MethodGet, server.URL+"/oauth2/userinfo", nil)
	if err != nil {
		t.Fatalf("create userinfo request: %v", err)
	}
	userInfoRequest.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	userInfoResponse, err := http.DefaultClient.Do(userInfoRequest)
	if err != nil {
		t.Fatalf("userinfo request: %v", err)
	}
	defer userInfoResponse.Body.Close()
	if userInfoResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("userinfo status = %d, want %d", userInfoResponse.StatusCode, http.StatusUnauthorized)
	}

	response, err := http.Post(server.URL+"/oauth2/token", "application/x-www-form-urlencoded", strings.NewReader(url.Values{
		"grant_type":    {"refresh_token"},
		"refresh_token": {tokenPayload.RefreshToken},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
	}.Encode()))
	if err != nil {
		t.Fatalf("refresh disabled user session: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("refresh status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
}

func TestAccessTokenRequiresRedisLivenessState(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email", "liveness@example.com")
	tokenPayload := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)
	if err := identity.store.redis.Del(context.Background(), identity.store.redisKey("access_token", tokenHash(tokenPayload.AccessToken))).Err(); err != nil {
		t.Fatalf("delete access token state: %v", err)
	}

	request, err := http.NewRequest(http.MethodGet, server.URL+"/oauth2/userinfo", nil)
	if err != nil {
		t.Fatalf("create userinfo request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+tokenPayload.AccessToken)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("userinfo request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("userinfo status = %d, want %d", response.StatusCode, http.StatusUnauthorized)
	}
}

func TestSigningKeyRotationKeepsRetiringKeyInJWKS(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	initialStatus := identity.signingKeys.Status(time.Now())
	initialKID, _ := initialStatus["active_kid"].(string)
	if initialKID == "" {
		t.Fatal("expected initial active kid")
	}

	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)
	rotateResponse := userJSON(t, http.MethodPost, server.URL+"/admin/signing-keys/rotate", adminToken, nil, http.StatusOK)
	var rotated struct {
		KID string `json:"kid"`
	}
	if err := json.Unmarshal(rotateResponse, &rotated); err != nil {
		t.Fatalf("decode rotate response: %v", err)
	}
	if rotated.KID == "" {
		t.Fatal("expected rotated kid")
	}
	if rotated.KID == initialKID {
		t.Fatal("expected manual rotation to force a new key")
	}

	response, err := http.Get(server.URL + "/oauth2/jwks")
	if err != nil {
		t.Fatalf("jwks request: %v", err)
	}
	defer response.Body.Close()
	var jwks struct {
		Keys []map[string]string `json:"keys"`
	}
	if err := json.NewDecoder(response.Body).Decode(&jwks); err != nil {
		t.Fatalf("decode jwks: %v", err)
	}
	if len(jwks.Keys) < 2 {
		t.Fatalf("jwks keys = %d, want at least 2", len(jwks.Keys))
	}

	userJSON(t, http.MethodPost, server.URL+"/admin/signing-keys/"+initialKID+"/disable", adminToken, nil, http.StatusOK)
	response, err = http.Get(server.URL + "/oauth2/jwks")
	if err != nil {
		t.Fatalf("jwks request after disable: %v", err)
	}
	defer response.Body.Close()
	jwks.Keys = nil
	if err := json.NewDecoder(response.Body).Decode(&jwks); err != nil {
		t.Fatalf("decode jwks after disable: %v", err)
	}
	for _, key := range jwks.Keys {
		if key["kid"] == initialKID {
			t.Fatal("disabled signing key must not be exposed in JWKS")
		}
	}

	if _, err := identity.store.db.Exec(`UPDATE signing_keys SET expires_at=$2 WHERE kid=$1`, initialKID, time.Now().Add(-time.Minute)); err != nil {
		t.Fatalf("expire disabled signing key: %v", err)
	}
	adminToken = adminAccessToken(t, smtpServer, identity, server.URL)
	cleanupResponse := userJSON(t, http.MethodPost, server.URL+"/admin/signing-keys/cleanup", adminToken, nil, http.StatusOK)
	var cleanup struct {
		Deleted int64 `json:"deleted"`
	}
	if err := json.Unmarshal(cleanupResponse, &cleanup); err != nil {
		t.Fatalf("decode cleanup response: %v", err)
	}
	if cleanup.Deleted == 0 {
		t.Fatal("expected cleanup to delete expired signing key")
	}
}

func TestSigningKeyManagerReloadsPeerRotation(t *testing.T) {
	config := testConfig(t, Config{Issuer: "http://PaiCo.test"}).withDefaults()
	store, err := NewStore(config)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	t.Cleanup(func() {
		_ = store.Close()
	})
	if _, err := store.db.Exec(`DELETE FROM signing_keys`); err != nil {
		t.Fatalf("clear signing keys: %v", err)
	}

	issuerKeys, err := NewSigningKeyManager(store, "sk_test_"+randomToken(6), config.SigningKeyTTL, config.SigningKeyRetiringTTL, config.SigningKeyEncryptionKey)
	if err != nil {
		t.Fatalf("issuer NewSigningKeyManager() error = %v", err)
	}
	adminKeys, err := NewSigningKeyManager(store, "sk_unused_"+randomToken(6), config.SigningKeyTTL, config.SigningKeyRetiringTTL, config.SigningKeyEncryptionKey)
	if err != nil {
		t.Fatalf("admin NewSigningKeyManager() error = %v", err)
	}

	initialStatus := issuerKeys.Status(time.Now())
	initialKID, _ := initialStatus["active_kid"].(string)
	if initialKID == "" {
		t.Fatal("expected initial active kid")
	}
	rotated, err := adminKeys.Rotate("", time.Now())
	if err != nil {
		t.Fatalf("peer Rotate() error = %v", err)
	}
	if err := adminKeys.Disable(initialKID, false, time.Now()); err != nil {
		t.Fatalf("peer Disable() error = %v", err)
	}

	// Peer rotation/disable is picked up immediately when an unknown rotated kid arrives,
	// and on ActiveKey/VerificationKey/PublicKeys once the local cache TTL expires.
	afterTTL := time.Now().Add(defaultSigningKeyCacheTTL + time.Second)
	active, err := issuerKeys.ActiveKey(afterTTL)
	if err != nil {
		t.Fatalf("issuer ActiveKey() error = %v", err)
	}
	if active.KID != rotated.KID {
		t.Fatalf("issuer active kid = %q, want peer rotated kid %q", active.KID, rotated.KID)
	}
	if _, err := issuerKeys.VerificationKey(initialKID, afterTTL); err == nil {
		t.Fatal("issuer verifier should reject peer-disabled key")
	}
	publicKeys := issuerKeys.PublicKeys(afterTTL)
	if !slices.ContainsFunc(publicKeys, func(key *SigningKey) bool { return key.KID == rotated.KID }) {
		t.Fatalf("issuer JWKS keys missing peer rotated kid %q", rotated.KID)
	}
	if slices.ContainsFunc(publicKeys, func(key *SigningKey) bool { return key.KID == initialKID }) {
		t.Fatalf("issuer JWKS keys still include peer-disabled kid %q", initialKID)
	}
}

func TestClientRegistrationEnablesAuthorizationCodeFlow(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)
	createPayload := map[string]any{
		"name":               "Business A",
		"redirect_uris":      []string{"https://business-a.test/callback"},
		"allowed_scopes":     []string{"openid", "profile", "email"},
		"allowed_login_ways": []string{"self", "enterprise_oidc"},
	}
	createResponse := adminJSON(t, server.URL+"/admin/clients", adminToken, createPayload)
	var created struct {
		ClientID     string `json:"client_id"`
		ClientSecret string `json:"client_secret"`
	}
	if err := json.Unmarshal(createResponse, &created); err != nil {
		t.Fatalf("decode client response: %v", err)
	}
	if created.ClientID == "" || created.ClientSecret == "" {
		t.Fatal("expected generated client_id and client_secret")
	}
	storedClient, ok := identity.store.Client(created.ClientID)
	if !ok {
		t.Fatal("expected stored client")
	}
	if storedClient.Secret == created.ClientSecret || !isClientSecretHashed(storedClient.Secret) {
		t.Fatal("client secret must be stored as a hash")
	}

	authCode := loginAndGetCode(t, smtpServer, server.URL, created.ClientID, "https://business-a.test/callback", "openid profile email", "bob@example.com")

	tokenResponse := postForm(t, server.URL+"/oauth2/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {authCode},
		"redirect_uri":  {"https://business-a.test/callback"},
		"client_id":     {created.ClientID},
		"client_secret": {created.ClientSecret},
		"code_verifier": {testCodeVerifier},
	})
	var tokenPayload struct {
		AccessToken string `json:"access_token"`
		IDToken     string `json:"id_token"`
	}
	if err := json.Unmarshal(tokenResponse, &tokenPayload); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if tokenPayload.AccessToken == "" || tokenPayload.IDToken == "" {
		t.Fatal("expected access_token and id_token")
	}
}

func TestAdminCanPromotePublicClientToConfidentialWithOneTimeSecret(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{Issuer: "http://PaiCo.test"})
	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)

	createdBody := userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"name":                        "Public client",
		"redirect_uris":               []string{"https://public-client.test/callback"},
		"allowed_scopes":              []string{"openid", "profile"},
		"allowed_login_ways":          []string{"self"},
		"token_endpoint_auth_methods": []string{"none"},
	}, http.StatusCreated)
	var created clientResponse
	if err := json.Unmarshal(createdBody, &created); err != nil {
		t.Fatalf("decode public client: %v", err)
	}
	if created.ClientType != "public" || created.ClientSecret != "" || created.HasClientSecret {
		t.Fatalf("public client response = %#v", created)
	}

	updatedBody := userJSON(t, http.MethodPatch, server.URL+"/admin/clients/"+created.ClientID, adminToken, map[string]any{
		"token_endpoint_auth_methods": []string{"client_secret_post"},
	}, http.StatusOK)
	var updated clientResponse
	if err := json.Unmarshal(updatedBody, &updated); err != nil {
		t.Fatalf("decode confidential client: %v", err)
	}
	if updated.ClientType != "confidential" || updated.ClientSecret == "" || !updated.HasClientSecret {
		t.Fatalf("confidential client response = %#v", updated)
	}
	oneTimeSecret := updated.ClientSecret

	getBody := userJSON(t, http.MethodGet, server.URL+"/admin/clients/"+created.ClientID, adminToken, nil, http.StatusOK)
	var fetched clientResponse
	if err := json.Unmarshal(getBody, &fetched); err != nil {
		t.Fatalf("decode fetched client: %v", err)
	}
	if fetched.ClientSecret != "" || !fetched.HasClientSecret {
		t.Fatalf("fetched client must redact secret: %#v", fetched)
	}

	rotatedBody := userJSON(t, http.MethodPost, server.URL+"/admin/clients/"+created.ClientID+"/secrets/rotate", adminToken, map[string]any{}, http.StatusOK)
	var rotated clientResponse
	if err := json.Unmarshal(rotatedBody, &rotated); err != nil {
		t.Fatalf("decode rotated client: %v", err)
	}
	if rotated.ClientSecret == "" || rotated.ClientSecret == oneTimeSecret {
		t.Fatal("rotated client_secret must be new and returned once")
	}

	publicBody := userJSON(t, http.MethodPatch, server.URL+"/admin/clients/"+created.ClientID, adminToken, map[string]any{
		"token_endpoint_auth_methods": []string{"none"},
	}, http.StatusOK)
	var publicAgain clientResponse
	if err := json.Unmarshal(publicBody, &publicAgain); err != nil {
		t.Fatalf("decode public client after update: %v", err)
	}
	if publicAgain.ClientType != "public" || publicAgain.HasClientSecret {
		t.Fatalf("public client after update = %#v", publicAgain)
	}
	userJSON(t, http.MethodPost, server.URL+"/admin/clients/"+created.ClientID+"/secrets/rotate", adminToken, map[string]any{}, http.StatusBadRequest)
}

func TestClientRegistrationRequiresAdminUser(t *testing.T) {
	_, server, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	payload := []byte(`{"redirect_uris":["http://business-a.test/callback"]}`)
	request, err := http.NewRequest(http.MethodPost, server.URL+"/admin/clients", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Authorization", "Bearer test-admin-token")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("create client request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusUnauthorized {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusUnauthorized)
	}
}

func TestAdminCanDisableEnableAndDeleteClient(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})
	adminToken := directAdminAccessToken(t, identity)
	clientID := "managed-client-" + randomDigits(8)
	now := time.Now()
	if err := identity.store.CreateClient(Client{
		ID:                       clientID,
		Name:                     "Managed Client",
		RedirectURIs:             []string{"https://managed.example/callback"},
		AllowedScopes:            []string{"openid", "profile"},
		AllowedLoginWays:         []string{"self"},
		TokenEndpointAuthMethods: []string{"none"},
		CreatedAt:                now,
		UpdatedAt:                now,
	}); err != nil {
		t.Fatalf("create client: %v", err)
	}
	authCode := loginAndGetCode(t, smtpServer, server.URL, clientID, "https://managed.example/callback", "openid profile", "managed-client-user-"+randomDigits(8)+"@example.com")
	clientTokens := exchangeAuthorizationCode(t, server.URL, authCode, "https://managed.example/callback", clientID, "")
	userJSON(t, http.MethodGet, server.URL+"/oauth2/userinfo", clientTokens.AccessToken, nil, http.StatusOK)

	disableBody := userJSON(t, http.MethodPatch, server.URL+"/admin/clients/"+clientID, adminToken, map[string]bool{"disabled": true}, http.StatusOK)
	var disabled clientResponse
	if err := json.Unmarshal(disableBody, &disabled); err != nil {
		t.Fatalf("decode disabled client: %v", err)
	}
	if !disabled.Disabled {
		t.Fatal("expected client to be disabled")
	}
	userJSON(t, http.MethodGet, server.URL+"/oauth2/userinfo", clientTokens.AccessToken, nil, http.StatusUnauthorized)

	enableBody := userJSON(t, http.MethodPatch, server.URL+"/admin/clients/"+clientID, adminToken, map[string]bool{"disabled": false}, http.StatusOK)
	var enabled clientResponse
	if err := json.Unmarshal(enableBody, &enabled); err != nil {
		t.Fatalf("decode enabled client: %v", err)
	}
	if enabled.Disabled {
		t.Fatal("expected client to be enabled")
	}
	userJSON(t, http.MethodGet, server.URL+"/oauth2/userinfo", clientTokens.AccessToken, nil, http.StatusOK)

	userJSON(t, http.MethodDelete, server.URL+"/admin/clients/"+clientID, adminToken, nil, http.StatusOK)
	if _, ok := identity.store.Client(clientID); ok {
		t.Fatal("expected client to be deleted")
	}
	userJSON(t, http.MethodGet, server.URL+"/oauth2/userinfo", clientTokens.AccessToken, nil, http.StatusUnauthorized)
	userJSON(t, http.MethodDelete, server.URL+"/admin/clients/"+clientID, adminToken, nil, http.StatusNotFound)
}

func TestAdminCannotDisableOrDeleteFirstPartyClient(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})
	adminToken := directAdminAccessToken(t, identity)
	clientID := identity.config.AccountFrontendClientID
	if _, err := identity.store.db.Exec(`DELETE FROM clients WHERE id=$1`, clientID); err != nil {
		t.Fatalf("reset first-party client: %v", err)
	}
	now := time.Now()
	if err := identity.store.CreateClient(Client{
		ID:                       clientID,
		Name:                     "Account Frontend",
		RedirectURIs:             []string{"https://account.example/"},
		AllowedScopes:            []string{"openid", "profile"},
		AllowedLoginWays:         []string{"self"},
		TokenEndpointAuthMethods: []string{"none"},
		CreatedAt:                now,
		UpdatedAt:                now,
	}); err != nil {
		t.Fatalf("create first-party client: %v", err)
	}

	userJSON(t, http.MethodPatch, server.URL+"/admin/clients/"+clientID, adminToken, map[string]bool{"disabled": true}, http.StatusBadRequest)
	userJSON(t, http.MethodDelete, server.URL+"/admin/clients/"+clientID, adminToken, nil, http.StatusBadRequest)
	if client, ok := identity.store.Client(clientID); !ok || client.Disabled {
		t.Fatal("expected first-party client to remain enabled")
	}
}

func TestAdminCanCreateUserWhenAutoRegistrationDisabled(t *testing.T) {
	identity, server, smtpServer := newPrivateTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	adminToken := directAdminAccessToken(t, identity)
	identifier := "admin-created-" + randomDigits(8) + "@example.com"
	body := userJSON(t, http.MethodPost, server.URL+"/admin/users", adminToken, map[string]any{
		"name":  "Admin Created User",
		"email": identifier,
	}, http.StatusCreated)
	var created struct {
		ID            string `json:"id"`
		Email         string `json:"email"`
		EmailVerified bool   `json:"email_verified"`
	}
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode created user: %v", err)
	}
	if created.ID == "" || created.Email != identifier || created.EmailVerified {
		t.Fatalf("created user = %#v, want unverified email user", created)
	}

	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email", identifier)
	tokenPayload := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)
	if tokenPayload.AccessToken == "" {
		t.Fatal("expected admin-created user to log in when auto registration is disabled")
	}
	verified, ok := identity.store.User(created.ID)
	if !ok || !verified.EmailVerified {
		t.Fatal("expected email to become verified after successful code login")
	}

	phone := "139" + randomDigits(8)
	phoneBody := userJSON(t, http.MethodPost, server.URL+"/admin/users", adminToken, map[string]any{
		"name":  "Admin Created Phone User",
		"phone": phone,
	}, http.StatusCreated)
	var phoneCreated struct {
		ID            string `json:"id"`
		Phone         string `json:"phone"`
		PhoneVerified bool   `json:"phone_verified"`
	}
	if err := json.Unmarshal(phoneBody, &phoneCreated); err != nil {
		t.Fatalf("decode phone user: %v", err)
	}
	if phoneCreated.ID == "" || phoneCreated.Phone != phone || phoneCreated.PhoneVerified {
		t.Fatalf("created phone user = %#v, want unverified phone user", phoneCreated)
	}

	phoneChallenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid profile phone")
	phoneCode := randomDigits(6)
	if err := identity.store.SaveVerificationCode(VerificationCode{
		Identifier:     phone,
		Purpose:        "login",
		LoginChallenge: phoneChallenge,
		ClientID:       testClientID,
		Code:           phoneCode,
		ExpiresAt:      time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatalf("save phone verification code: %v", err)
	}
	phoneLogin := userJSON(t, http.MethodPost, server.URL+"/login", "", map[string]any{
		"login_challenge":   phoneChallenge,
		"identifier":        phone,
		"verification_code": phoneCode,
	}, http.StatusOK)
	var phoneLoginPayload map[string]any
	if err := json.Unmarshal(phoneLogin, &phoneLoginPayload); err != nil {
		t.Fatalf("decode phone login: %v", err)
	}
	if phoneLoginPayload["code"] == "" {
		t.Fatal("expected admin-created phone user to log in when auto registration is disabled")
	}
	phoneVerified, ok := identity.store.User(phoneCreated.ID)
	if !ok || !phoneVerified.PhoneVerified {
		t.Fatal("expected phone to become verified after successful code login")
	}
}

func TestAdminListUsersSupportsPagination(t *testing.T) {
	isolateTestDatabase(t)
	identity, server, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})
	adminToken := directAdminAccessToken(t, identity)
	now := time.Now()
	for _, suffix := range []string{"a", "b", "c"} {
		user := newUser(now)
		now = now.Add(time.Second)
		user.Name = "Page " + suffix
		user.Email = "page-" + suffix + "-" + randomDigits(8) + "@example.com"
		user.EmailVerified = true
		if _, err := identity.store.CreateUser(user); err != nil {
			t.Fatalf("create paginated user: %v", err)
		}
	}

	body := userJSON(t, http.MethodGet, server.URL+"/admin/users?limit=2&offset=1", adminToken, nil, http.StatusOK)
	var payload struct {
		Users  []userResponse `json:"users"`
		Limit  int            `json:"limit"`
		Offset int            `json:"offset"`
		Total  int            `json:"total"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode users page: %v", err)
	}
	if payload.Limit != 2 || payload.Offset != 1 {
		t.Fatalf("pagination metadata = limit %d offset %d, want limit 2 offset 1", payload.Limit, payload.Offset)
	}
	if len(payload.Users) != 2 {
		t.Fatalf("users page length = %d, want 2", len(payload.Users))
	}
	if payload.Total != 4 {
		t.Fatalf("total = %d, want 4 accounts including the admin", payload.Total)
	}
	for _, tc := range []struct{ offset, length int }{{0, 2}, {2, 2}, {4, 0}, {100, 0}} {
		body = userJSON(t, http.MethodGet, fmt.Sprintf("%s/admin/users?limit=2&offset=%d", server.URL, tc.offset), adminToken, nil, http.StatusOK)
		if err := json.Unmarshal(body, &payload); err != nil || len(payload.Users) != tc.length || payload.Total != 4 || payload.Offset != tc.offset {
			t.Fatalf("page offset=%d: %s, err=%v", tc.offset, body, err)
		}
	}
}

func TestAdminCanDeleteUserButCannotDeleteCurrentAdmin(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	identifier := "delete-user-" + randomDigits(8) + "@example.com"
	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI, "openid profile email", identifier)
	tokenPayload := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)
	targetAccessToken, err := identity.store.AccessToken(tokenPayload.AccessToken, time.Now())
	if err != nil {
		t.Fatalf("load target access token: %v", err)
	}
	if _, err := identity.store.db.Exec(`INSERT INTO external_identities (issuer, subject, user_id, created_at) VALUES ($1,$2,$3,$4)`,
		"https://delete-upstream.example", "delete-subject-"+randomDigits(8), targetAccessToken.UserID, time.Now()); err != nil {
		t.Fatalf("create target external identity: %v", err)
	}
	loginEventID := "evt_" + randomToken(12)
	if err := identity.store.SaveLoginEvent(LoginEvent{
		ID:               loginEventID,
		UserID:           targetAccessToken.UserID,
		ClientID:         testClientID,
		IdentityProvider: "self",
		Identifier:       identifier,
		IPAddress:        "203.0.113.9",
		UserAgent:        "identity-delete-pii-test",
		Success:          true,
		CreatedAt:        time.Now(),
	}); err != nil {
		t.Fatalf("save target login event: %v", err)
	}
	priorAuditID := "audit_" + randomToken(12)
	if err := identity.store.SaveAdminAuditLog(AdminAuditLog{
		ID:           priorAuditID,
		ActorUserID:  targetAccessToken.UserID,
		Action:       "user.update",
		ResourceType: "user",
		ResourceID:   targetAccessToken.UserID,
		IPAddress:    "203.0.113.10",
		UserAgent:    "identity-delete-audit-pii-test",
		Before:       map[string]any{"email": identifier, "name": "sensitive-before"},
		After:        map[string]any{"email": identifier, "name": "sensitive-after"},
		CreatedAt:    time.Now(),
	}); err != nil {
		t.Fatalf("save target audit log: %v", err)
	}

	adminToken := directAdminAccessToken(t, identity)
	body := userJSON(t, http.MethodDelete, server.URL+"/admin/users/"+targetAccessToken.UserID, adminToken, nil, http.StatusOK)
	var deleted struct {
		Status string `json:"status"`
		UserID string `json:"user_id"`
	}
	if err := json.Unmarshal(body, &deleted); err != nil {
		t.Fatalf("decode deleted user response: %v", err)
	}
	if deleted.Status != "deleted" || deleted.UserID != targetAccessToken.UserID {
		t.Fatalf("deleted response = %#v", deleted)
	}
	if _, ok := identity.store.User(targetAccessToken.UserID); ok {
		t.Fatal("expected user to be deleted")
	}
	if _, err := identity.store.AccessToken(tokenPayload.AccessToken, time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("access token after delete error = %v, want ErrNotFound", err)
	}
	for table, query := range map[string]string{
		"external identities": `SELECT count(*) FROM external_identities WHERE user_id=$1`,
		"refresh tokens":      `SELECT count(*) FROM refresh_tokens WHERE user_id=$1`,
	} {
		var count int
		if err := identity.store.db.QueryRow(query, targetAccessToken.UserID).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("%s count after delete = %d, want 0", table, count)
		}
	}
	var anonymizedUserID sql.NullString
	var anonymizedIdentifier, anonymizedIP, anonymizedUserAgent string
	if err := identity.store.db.QueryRow(`SELECT user_id, identifier, ip_address, user_agent FROM login_events WHERE id=$1`, loginEventID).
		Scan(&anonymizedUserID, &anonymizedIdentifier, &anonymizedIP, &anonymizedUserAgent); err != nil {
		t.Fatalf("load preserved login event: %v", err)
	}
	if anonymizedUserID.Valid {
		t.Fatalf("login event user_id after delete = %q, want NULL", anonymizedUserID.String)
	}
	if anonymizedIdentifier != "" || anonymizedIP != "" || anonymizedUserAgent != "" {
		t.Fatalf("login event retained PII after delete: identifier=%q ip=%q user_agent=%q", anonymizedIdentifier, anonymizedIP, anonymizedUserAgent)
	}
	var scrubbedActor sql.NullString
	var scrubbedIP, scrubbedUserAgent, scrubbedBefore, scrubbedAfter string
	if err := identity.store.db.QueryRow(`SELECT actor_user_id, ip_address, user_agent, before::text, after::text FROM admin_audit_logs WHERE id=$1`, priorAuditID).
		Scan(&scrubbedActor, &scrubbedIP, &scrubbedUserAgent, &scrubbedBefore, &scrubbedAfter); err != nil {
		t.Fatalf("load scrubbed audit log: %v", err)
	}
	if scrubbedActor.Valid || scrubbedIP != "" || scrubbedUserAgent != "" || scrubbedBefore != "{}" || scrubbedAfter != "{}" {
		t.Fatalf("prior user audit retained PII after delete: actor=%v ip=%q user_agent=%q before=%s after=%s",
			scrubbedActor, scrubbedIP, scrubbedUserAgent, scrubbedBefore, scrubbedAfter)
	}

	auditBody := userJSON(t, http.MethodGet, server.URL+"/admin/audit-logs", adminToken, nil, http.StatusOK)
	var auditPayload struct {
		AuditLogs []adminAuditLogResponse `json:"audit_logs"`
	}
	if err := json.Unmarshal(auditBody, &auditPayload); err != nil {
		t.Fatalf("decode delete audit log: %v", err)
	}
	if len(auditPayload.AuditLogs) == 0 || auditPayload.AuditLogs[0].Action != "user.delete" || auditPayload.AuditLogs[0].ResourceID != targetAccessToken.UserID {
		t.Fatalf("delete audit logs = %#v", auditPayload.AuditLogs)
	}
	if encoded, err := json.Marshal(auditPayload.AuditLogs[0]); err != nil || bytes.Contains(encoded, []byte(identifier)) {
		t.Fatalf("delete audit retained deleted-user PII: %s (err=%v)", encoded, err)
	}

	adminAccessToken, err := identity.store.AccessToken(adminToken, time.Now())
	if err != nil {
		t.Fatalf("load admin access token: %v", err)
	}
	userJSON(t, http.MethodDelete, server.URL+"/admin/users/"+adminAccessToken.UserID, adminToken, nil, http.StatusBadRequest)
	if _, ok := identity.store.User(adminAccessToken.UserID); !ok {
		t.Fatal("expected current admin user to remain after rejected self-delete")
	}
	userJSON(t, http.MethodDelete, server.URL+"/admin/users/"+targetAccessToken.UserID, adminToken, nil, http.StatusNotFound)
}

func TestAdminListClientsSupportsPagination(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})
	adminToken := directAdminAccessToken(t, identity)
	now := time.Now()
	for _, suffix := range []string{"a", "b", "c"} {
		if err := identity.store.CreateClient(Client{
			ID:                       "page-client-" + suffix + "-" + randomDigits(8),
			Name:                     "Page Client " + suffix,
			RedirectURIs:             []string{"https://client-" + suffix + ".example/callback"},
			AllowedScopes:            []string{"openid", "profile"},
			AllowedLoginWays:         []string{"self"},
			TokenEndpointAuthMethods: []string{"none"},
			CreatedAt:                now,
			UpdatedAt:                now,
		}); err != nil {
			t.Fatalf("create paginated client: %v", err)
		}
		now = now.Add(time.Second)
	}

	body := userJSON(t, http.MethodGet, server.URL+"/admin/clients?limit=2&offset=1", adminToken, nil, http.StatusOK)
	var payload struct {
		Clients []clientResponse `json:"clients"`
		Limit   int              `json:"limit"`
		Offset  int              `json:"offset"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode clients page: %v", err)
	}
	if payload.Limit != 2 || payload.Offset != 1 {
		t.Fatalf("pagination metadata = limit %d offset %d, want limit 2 offset 1", payload.Limit, payload.Offset)
	}
	if len(payload.Clients) != 2 {
		t.Fatalf("clients page length = %d, want 2", len(payload.Clients))
	}
}

func TestClientRegistrationRejectsNonLocalHTTPRedirectURI(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{Issuer: "http://PaiCo.test"})

	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)
	body, err := json.Marshal(map[string]any{
		"name":          "Unsafe redirect",
		"redirect_uris": []string{"http://business.example/callback"},
	})
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, server.URL+"/admin/clients", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+adminToken)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("create client request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
}

func TestIdentityProviderRegistrationAndLoginOptions(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	}, testClient(testClientID, testClientSecret, testClientRedirectURI, "https://business.test/callback"))

	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)
	createPayload := map[string]any{
		"provider_id":            "apple-" + randomDigits(8),
		"type":                   "apple",
		"name":                   "Apple",
		"upstream_client_id":     "com.example.service",
		"upstream_client_secret": "apple-client-secret",
		"scopes":                 []string{"openid", "email"},
		"config": map[string]string{
			"team_id": "TEAMID1234",
			"key_id":  "KEYID1234",
		},
	}
	createResponse := adminJSON(t, server.URL+"/admin/identity-providers", adminToken, createPayload)
	var created struct {
		ProviderID              string   `json:"provider_id"`
		Type                    string   `json:"type"`
		HasUpstreamClientSecret bool     `json:"has_upstream_client_secret"`
		Scopes                  []string `json:"scopes"`
	}
	if err := json.Unmarshal(createResponse, &created); err != nil {
		t.Fatalf("decode provider response: %v", err)
	}
	if created.ProviderID == "" || created.Type != "apple" {
		t.Fatalf("provider = %s/%s, want non-empty/apple", created.ProviderID, created.Type)
	}
	if !created.HasUpstreamClientSecret {
		t.Fatal("expected provider to record upstream client secret presence")
	}
	var storedProviderSecret string
	if err := identity.store.db.QueryRow(`SELECT upstream_client_secret FROM identity_providers WHERE id=$1`, created.ProviderID).Scan(&storedProviderSecret); err != nil {
		t.Fatalf("read stored provider secret: %v", err)
	}
	if storedProviderSecret == "apple-client-secret" || !strings.HasPrefix(storedProviderSecret, encryptedSecretPrefix) {
		t.Fatal("provider client_secret must be encrypted at rest")
	}

	optionsURL := server.URL + "/oauth2/login-options?client_id=" + testClientID + "&redirect_uri=https%3A%2F%2Fbusiness.test%2Fcallback&scope=openid%20email&state=state-123&nonce=nonce-123&code_challenge=" + url.QueryEscape(pkceS256Challenge(testCodeVerifier)) + "&code_challenge_method=S256"
	response, err := http.Get(optionsURL)
	if err != nil {
		t.Fatalf("login options request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	var payload struct {
		LoginOptions []struct {
			ProviderID   string `json:"provider_id"`
			AuthorizeURL string `json:"authorize_url"`
		} `json:"login_options"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode login options: %v", err)
	}
	var appleURL string
	for _, option := range payload.LoginOptions {
		if option.ProviderID == created.ProviderID {
			appleURL = option.AuthorizeURL
			break
		}
	}
	if appleURL == "" {
		t.Fatal("expected apple login option")
	}
	parsed, err := url.Parse(appleURL)
	if err != nil {
		t.Fatalf("parse apple authorize url: %v", err)
	}
	if parsed.Query().Get("identity_provider") != created.ProviderID {
		t.Fatalf("identity_provider = %q, want %s", parsed.Query().Get("identity_provider"), created.ProviderID)
	}
}

func TestGenericOIDCProviderUsesDiscoveryAndReturnsDisplayMetadata(t *testing.T) {
	var upstream *httptest.Server
	upstream = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{
			"issuer":                 upstream.URL,
			"authorization_endpoint": upstream.URL + "/authorize",
			"token_endpoint":         upstream.URL + "/token",
			"jwks_uri":               upstream.URL + "/jwks",
			"userinfo_endpoint":      upstream.URL + "/userinfo",
		})
	}))
	defer upstream.Close()

	identity, server, smtpServer := newTestServer(t, Config{Issuer: "http://PaiCo.test"})
	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)
	providerID := "generic-oidc-" + randomDigits(8)
	body := userJSON(t, http.MethodPost, server.URL+"/admin/identity-providers", adminToken, map[string]any{
		"provider_id":        providerID,
		"type":               "oidc",
		"name":               "Company Login",
		"issuer":             upstream.URL,
		"upstream_client_id": "company-client",
		"scopes":             []string{"openid", "profile", "email"},
		"config":             map[string]string{"schema_version": "1", "sort_order": "30"},
	}, http.StatusCreated)
	var created identityProviderResponse
	if err := json.Unmarshal(body, &created); err != nil {
		t.Fatalf("decode provider: %v", err)
	}
	if created.AuthorizationURL != upstream.URL+"/authorize" || created.TokenEndpoint != upstream.URL+"/token" || created.JWKSURI != upstream.URL+"/jwks" {
		t.Fatalf("discovered endpoints = %#v", created)
	}
	if created.Icon != "oidc" || created.ButtonVariant != "oidc" || created.SchemaVersion != 1 {
		t.Fatalf("display metadata = %#v", created)
	}
	if created.CallbackURL != "http://PaiCo.test/oauth2/providers/"+providerID+"/callback" {
		t.Fatalf("callback_url = %q", created.CallbackURL)
	}
}

func TestKnownProviderConfigurationIsStrictlyValidated(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://PaiCo.test"})
	adminToken := directAdminAccessToken(t, identity)

	googleBody := userJSON(t, http.MethodPost, server.URL+"/admin/identity-providers", adminToken, map[string]any{
		"provider_id":        "google-" + randomDigits(8),
		"type":               "google",
		"upstream_client_id": "google-client",
	}, http.StatusBadRequest)
	if !strings.Contains(string(googleBody), "google identity provider requires upstream_client_secret") {
		t.Fatalf("google error = %s", googleBody)
	}

	unknownBody := userJSON(t, http.MethodPost, server.URL+"/admin/identity-providers", adminToken, map[string]any{
		"provider_id":        "saml-" + randomDigits(8),
		"type":               "saml",
		"upstream_client_id": "saml-client",
	}, http.StatusBadRequest)
	if !strings.Contains(string(unknownBody), "unsupported identity provider type") {
		t.Fatalf("unknown provider error = %s", unknownBody)
	}
}

func TestIdentityProviderRejectsSelfRegistration(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})
	adminToken := directAdminAccessToken(t, identity)

	body := userJSON(t, http.MethodPost, server.URL+"/admin/identity-providers", adminToken, map[string]any{
		"type": "self",
		"name": "验证码登录",
	}, http.StatusBadRequest)
	if !strings.Contains(string(body), "self identity provider is built in") {
		t.Fatalf("error body = %s, want built-in self provider error", string(body))
	}

	body = userJSON(t, http.MethodPost, server.URL+"/admin/identity-providers", adminToken, map[string]any{
		"provider_id":            "self",
		"type":                   "oidc",
		"name":                   "OIDC",
		"issuer":                 "https://idp.example",
		"authorization_endpoint": "https://idp.example/authorize",
		"token_endpoint":         "https://idp.example/token",
		"jwks_uri":               "https://idp.example/jwks",
		"upstream_client_id":     "client-id",
	}, http.StatusBadRequest)
	if !strings.Contains(string(body), "provider_id self is reserved") {
		t.Fatalf("error body = %s, want reserved self provider_id error", string(body))
	}
}

func TestUpstreamIDTokenLoginIssuesAuthorizationCodeForPublicClient(t *testing.T) {
	upstreamKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate upstream key: %v", err)
	}
	jwksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA",
				"use": "sig",
				"kid": "upstream-key",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(upstreamKey.PublicKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(upstreamKey.PublicKey.E)).Bytes()),
			}},
		})
	}))
	defer jwksServer.Close()

	providerID := "google-mobile-" + randomDigits(8)
	mobileClientID := "mobile-client-" + randomDigits(8)
	mobileClient := testClient(mobileClientID, "", "com.example.app:/oauth2redirect")
	mobileClient.Secret = ""
	mobileClient.TokenEndpointAuthMethods = []string{clientAuthMethodNone}
	mobileClient.AllowedLoginWays = []string{providerID}
	identity, server, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	}, mobileClient)

	now := time.Now()
	provider := IdentityProvider{
		ID:                    providerID,
		Type:                  "oidc",
		Name:                  "Google Mobile",
		Issuer:                "https://accounts.example",
		AuthorizationEndpoint: "https://accounts.example/o/oauth2/v2/auth",
		TokenEndpoint:         "https://oauth2.example/token",
		JWKSURI:               jwksServer.URL,
		UpstreamClientID:      "google-mobile-client",
		Scopes:                []string{"openid", "profile", "email"},
		Config:                map[string]string{},
		SecretConfig:          map[string]string{},
		Enabled:               true,
		CreatedAt:             now,
		UpdatedAt:             now,
	}
	if err := identity.store.CreateIdentityProvider(provider); err != nil {
		t.Fatalf("create identity provider: %v", err)
	}

	transactionBody, err := json.Marshal(map[string]string{
		"client_id":             mobileClientID,
		"redirect_uri":          "com.example.app:/oauth2redirect",
		"scope":                 "openid profile email",
		"code_challenge":        pkceS256Challenge(testCodeVerifier),
		"code_challenge_method": pkceMethodS256,
	})
	if err != nil {
		t.Fatalf("marshal upstream id token transaction: %v", err)
	}
	transactionRequest, err := http.NewRequest(http.MethodPost, server.URL+"/oauth2/providers/"+providerID+"/id-token/transactions", bytes.NewReader(transactionBody))
	if err != nil {
		t.Fatalf("create upstream id token transaction request: %v", err)
	}
	transactionRequest.Header.Set("Content-Type", "application/json")
	transactionResponse, err := http.DefaultClient.Do(transactionRequest)
	if err != nil {
		t.Fatalf("upstream id token transaction request: %v", err)
	}
	defer transactionResponse.Body.Close()
	if transactionResponse.StatusCode != http.StatusCreated {
		t.Fatalf("upstream id token transaction status = %d, want %d", transactionResponse.StatusCode, http.StatusCreated)
	}
	var transaction struct {
		TransactionID string `json:"transaction_id"`
		Nonce         string `json:"nonce"`
	}
	if err := json.NewDecoder(transactionResponse.Body).Decode(&transaction); err != nil {
		t.Fatalf("decode upstream id token transaction: %v", err)
	}
	if transaction.TransactionID == "" || transaction.Nonce == "" {
		t.Fatalf("transaction = %#v, want transaction_id and nonce", transaction)
	}
	upstreamIDToken := signTestJWT(t, upstreamKey, "upstream-key", map[string]any{
		"iss":            provider.Issuer,
		"sub":            "native-google-subject",
		"aud":            provider.UpstreamClientID,
		"exp":            now.Add(5 * time.Minute).Unix(),
		"iat":            now.Unix(),
		"nonce":          transaction.Nonce,
		"name":           "Native Google User",
		"email":          "native-google-" + randomDigits(8) + "@example.com",
		"email_verified": true,
	})

	browserFlowState := "browser-state-" + randomToken(8)
	if err := identity.store.SaveUpstreamAuthState(UpstreamAuthState{
		State:         browserFlowState,
		ProviderID:    providerID,
		Flow:          upstreamAuthFlowCode,
		UpstreamNonce: transaction.Nonce,
		ExpiresAt:     time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatalf("save browser upstream state: %v", err)
	}
	userJSON(t, http.MethodPost, server.URL+"/oauth2/providers/"+providerID+"/id-token", "", map[string]string{
		"transaction_id": browserFlowState,
		"id_token":       upstreamIDToken,
	}, http.StatusBadRequest)

	loginBody, err := json.Marshal(map[string]string{
		"transaction_id": transaction.TransactionID,
		"id_token":       upstreamIDToken,
	})
	if err != nil {
		t.Fatalf("marshal upstream id token login: %v", err)
	}
	loginRequest, err := http.NewRequest(http.MethodPost, server.URL+"/oauth2/providers/"+providerID+"/id-token", bytes.NewReader(loginBody))
	if err != nil {
		t.Fatalf("create upstream id token login request: %v", err)
	}
	loginRequest.Header.Set("Content-Type", "application/json")
	loginResponse, err := http.DefaultClient.Do(loginRequest)
	if err != nil {
		t.Fatalf("upstream id token login request: %v", err)
	}
	defer loginResponse.Body.Close()
	if loginResponse.StatusCode != http.StatusOK {
		t.Fatalf("upstream id token login status = %d, want %d", loginResponse.StatusCode, http.StatusOK)
	}
	var loginPayload struct {
		Code string `json:"code"`
	}
	if err := json.NewDecoder(loginResponse.Body).Decode(&loginPayload); err != nil {
		t.Fatalf("decode upstream id token login response: %v", err)
	}
	if loginPayload.Code == "" {
		t.Fatal("expected authorization code")
	}
	userJSON(t, http.MethodPost, server.URL+"/oauth2/providers/"+providerID+"/id-token", "", map[string]string{
		"transaction_id": transaction.TransactionID,
		"id_token":       upstreamIDToken,
	}, http.StatusBadRequest)

	tokenResponse := postForm(t, server.URL+"/oauth2/token", url.Values{
		"grant_type":    {"authorization_code"},
		"client_id":     {mobileClientID},
		"code":          {loginPayload.Code},
		"redirect_uri":  {"com.example.app:/oauth2redirect"},
		"code_verifier": {testCodeVerifier},
	})
	var tokenPayload testTokenPayload
	if err := json.Unmarshal(tokenResponse, &tokenPayload); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if tokenPayload.AccessToken == "" || tokenPayload.IDToken == "" || tokenPayload.RefreshToken == "" {
		t.Fatal("expected access_token, id_token, and refresh_token")
	}
}

func TestAuthorizeRedirectsToLoginFrontendProviderModeForSingleExternalProvider(t *testing.T) {
	identity, server, _ := newSelfLoginDisabledTestServer(t, Config{
		Issuer:           "http://PaiCo.test",
		LoginFrontendURL: "http://login.test",
	})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	defer upstream.Close()

	providerID := "enterprise-options-" + randomDigits(8)
	now := time.Now()
	if err := identity.store.CreateIdentityProvider(IdentityProvider{
		ID:                    providerID,
		Type:                  "enterprise_oidc",
		Name:                  "Enterprise SSO",
		Issuer:                upstream.URL,
		AuthorizationEndpoint: upstream.URL + "/authorize",
		TokenEndpoint:         upstream.URL + "/token",
		JWKSURI:               upstream.URL + "/jwks",
		UpstreamClientID:      "enterprise-client",
		Scopes:                []string{"openid", "email"},
		Config:                map[string]string{},
		SecretConfig:          map[string]string{},
		Enabled:               true,
		CreatedAt:             now,
		UpdatedAt:             now,
	}); err != nil {
		t.Fatalf("create identity provider: %v", err)
	}
	values := url.Values{
		"response_type":         {"code"},
		"client_id":             {testClientID},
		"redirect_uri":          {testClientRedirectURI},
		"scope":                 {"openid email"},
		"state":                 {"state-123"},
		"nonce":                 {"nonce-123"},
		"code_challenge":        {pkceS256Challenge(testCodeVerifier)},
		"code_challenge_method": {pkceMethodS256},
	}
	noRedirectClient := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := noRedirectClient.Get(server.URL + "/oauth2/authorize?" + values.Encode())
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("authorize status = %d, want %d", response.StatusCode, http.StatusFound)
	}
	redirectURL, err := url.Parse(response.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse frontend redirect: %v", err)
	}
	if redirectURL.Scheme != "http" || redirectURL.Host != "login.test" {
		t.Fatalf("redirect host = %s://%s, want http://login.test", redirectURL.Scheme, redirectURL.Host)
	}
	if redirectURL.Query().Get("mode") != "providers" {
		t.Fatalf("mode = %q, want providers", redirectURL.Query().Get("mode"))
	}

	optionsResponse, err := http.Get(server.URL + "/oauth2/login-options?" + values.Encode())
	if err != nil {
		t.Fatalf("login options request: %v", err)
	}
	defer optionsResponse.Body.Close()
	if optionsResponse.StatusCode != http.StatusOK {
		t.Fatalf("login options status = %d, want %d", optionsResponse.StatusCode, http.StatusOK)
	}
	var payload struct {
		LoginOptions []struct {
			ProviderID string `json:"provider_id"`
		} `json:"login_options"`
	}
	if err := json.NewDecoder(optionsResponse.Body).Decode(&payload); err != nil {
		t.Fatalf("decode login options: %v", err)
	}
	if len(payload.LoginOptions) != 1 || payload.LoginOptions[0].ProviderID != providerID {
		t.Fatalf("login options = %#v, want only %s", payload.LoginOptions, providerID)
	}
	for _, option := range payload.LoginOptions {
		if option.ProviderID == "self" {
			t.Fatal("self login option should be hidden when external providers are available and self login is disabled")
		}
	}

	values.Set("identity_provider", "self")
	selfResponse, err := noRedirectClient.Get(server.URL + "/oauth2/authorize?" + values.Encode())
	if err != nil {
		t.Fatalf("self authorize request: %v", err)
	}
	defer selfResponse.Body.Close()
	if selfResponse.StatusCode != http.StatusFound {
		t.Fatalf("self authorize status = %d, want %d", selfResponse.StatusCode, http.StatusFound)
	}
	redirectURL, err = url.Parse(selfResponse.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse self authorize redirect: %v", err)
	}
	if redirectURL.Query().Get("error") != "invalid_request" {
		t.Fatalf("error = %q, want invalid_request", redirectURL.Query().Get("error"))
	}
}

func TestAuthorizeProviderModeIncludesLocalLoginChallenge(t *testing.T) {
	providerID := "combined-login-" + randomDigits(8)
	client := testClient("combined-login-client-"+randomDigits(8), testClientSecret, testClientRedirectURI)
	client.AllowedLoginWays = []string{"self", providerID}
	identity, server, _ := newTestServer(t, Config{
		Issuer:           "http://PaiCo.test",
		LoginFrontendURL: "http://login.test",
	}, client)

	now := time.Now()
	if err := identity.store.CreateIdentityProvider(IdentityProvider{
		ID: providerID, Type: "enterprise_oidc", Name: "Company Login", Issuer: "https://company.example",
		AuthorizationEndpoint: "https://company.example/authorize", TokenEndpoint: "https://company.example/token",
		JWKSURI: "https://company.example/jwks", UpstreamClientID: "company-client", Scopes: []string{"openid", "email"},
		Config: map[string]string{}, SecretConfig: map[string]string{}, Enabled: true, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create identity provider: %v", err)
	}

	values := url.Values{
		"response_type": {"code"}, "client_id": {client.ID}, "redirect_uri": {testClientRedirectURI},
		"scope": {"openid email"}, "state": {"combined-state"}, "login_hint": {"user@example.com"},
		"code_challenge": {pkceS256Challenge(testCodeVerifier)}, "code_challenge_method": {pkceMethodS256},
	}
	noRedirectClient := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := noRedirectClient.Get(server.URL + "/oauth2/authorize?" + values.Encode())
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("authorize status = %d, want %d", response.StatusCode, http.StatusFound)
	}
	redirectURL, err := url.Parse(response.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse login frontend redirect: %v", err)
	}
	query := redirectURL.Query()
	if query.Get("mode") != "providers" {
		t.Fatalf("mode = %q, want providers", query.Get("mode"))
	}
	loginChallenge := query.Get("login_challenge")
	if loginChallenge == "" {
		t.Fatal("provider selection page must receive a local login challenge")
	}
	if query.Get("login_hint") != "user@example.com" || query.Get("restart_url") == "" {
		t.Fatalf("local login context = %v", query)
	}
	restartURL, err := url.Parse(query.Get("restart_url"))
	if err != nil {
		t.Fatalf("parse provider selection restart URL: %v", err)
	}
	if restartURL.Query().Get("identity_provider") != "" {
		t.Fatalf("provider selection restart identity_provider = %q, want empty", restartURL.Query().Get("identity_provider"))
	}
	loginState, err := identity.store.LoginRequest(loginChallenge, time.Now())
	if err != nil {
		t.Fatalf("read local login challenge: %v", err)
	}
	if loginState.AuthRequest.IdentityProvider != "self" || loginState.AuthRequest.ClientID != client.ID {
		t.Fatalf("local login request = %#v", loginState.AuthRequest)
	}
}

func TestAuthorizeUsesClientDefaultIdentityProviderWithoutShowingLoginPage(t *testing.T) {
	providerID := "company-a-" + randomDigits(8)
	client := testClient("default-provider-client-"+randomDigits(8), testClientSecret, testClientRedirectURI)
	client.AllowedLoginWays = []string{"self", providerID}
	client.DefaultIdentityProvider = providerID
	identity, server, _ := newTestServer(t, Config{
		Issuer:           "http://PaiCo.test",
		LoginFrontendURL: "http://login.test",
	}, client)

	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "unexpected follow"})
	}))
	defer upstream.Close()
	now := time.Now()
	if err := identity.store.CreateIdentityProvider(IdentityProvider{
		ID: providerID, Type: "oidc", Name: "Company A", Issuer: upstream.URL,
		AuthorizationEndpoint: upstream.URL + "/authorize", TokenEndpoint: upstream.URL + "/token",
		JWKSURI: upstream.URL + "/jwks", UpstreamClientID: "client-b", Scopes: []string{"openid", "email"},
		Config: map[string]string{}, SecretConfig: map[string]string{}, Enabled: true, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create identity provider: %v", err)
	}

	values := url.Values{
		"response_type": {"code"}, "client_id": {client.ID}, "redirect_uri": {testClientRedirectURI},
		"scope": {"openid email"}, "state": {"state-default-provider"},
		"code_challenge": {pkceS256Challenge(testCodeVerifier)}, "code_challenge_method": {pkceMethodS256},
	}
	noRedirectClient := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := noRedirectClient.Get(server.URL + "/oauth2/authorize?" + values.Encode())
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("authorize status = %d, want %d", response.StatusCode, http.StatusFound)
	}
	location, err := url.Parse(response.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect: %v", err)
	}
	if location.String() == "" || location.Host != strings.TrimPrefix(upstream.URL, "http://") || location.Path != "/authorize" {
		t.Fatalf("redirect = %q, want upstream authorize endpoint", location.String())
	}
	if location.Query().Get("client_id") != "client-b" || location.Query().Get("state") == "" {
		t.Fatalf("upstream authorize query = %v", location.Query())
	}
	if location.Query().Get("code_challenge_method") != pkceMethodS256 || !validPKCEValue(location.Query().Get("code_challenge")) {
		t.Fatalf("upstream authorize must use PKCE S256: %v", location.Query())
	}
}

func TestExternalProvidersDisabledOnlyAllowsLocalLogin(t *testing.T) {
	providerID := "private-upstream-" + randomDigits(8)
	client := testClient("private-client-"+randomDigits(8), testClientSecret, testClientRedirectURI)
	client.AllowedLoginWays = []string{"self", providerID}
	client.DefaultIdentityProvider = providerID
	identity, server, _ := newPrivateSelfLoginDisabledTestServer(t, Config{
		ExternalProvidersDisabled: true,
		Issuer:                    "http://PaiCo.test",
		LoginFrontendURL:          "http://login.test",
	}, client)

	now := time.Now()
	if err := identity.store.CreateIdentityProvider(IdentityProvider{
		ID: providerID, Type: "oidc", Name: "Private Upstream", Issuer: "https://upstream.example",
		AuthorizationEndpoint: "https://upstream.example/authorize", TokenEndpoint: "https://upstream.example/token",
		JWKSURI: "https://upstream.example/jwks", UpstreamClientID: "private-upstream-client", Scopes: []string{"openid", "email"},
		Config: map[string]string{}, SecretConfig: map[string]string{}, Enabled: true, CreatedAt: now, UpdatedAt: now,
	}); err != nil {
		t.Fatalf("create identity provider: %v", err)
	}

	values := url.Values{
		"response_type": {"code"}, "client_id": {client.ID}, "redirect_uri": {testClientRedirectURI},
		"scope": {"openid email"}, "state": {"private-state"},
		"code_challenge": {pkceS256Challenge(testCodeVerifier)}, "code_challenge_method": {pkceMethodS256},
	}
	noRedirectClient := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error { return http.ErrUseLastResponse }}
	response, err := noRedirectClient.Get(server.URL + "/oauth2/authorize?" + values.Encode())
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("authorize status = %d, want %d", response.StatusCode, http.StatusFound)
	}
	location, err := url.Parse(response.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse login redirect: %v", err)
	}
	if location.Host != "login.test" || location.Query().Get("mode") != "login" {
		t.Fatalf("redirect = %q, want local login frontend", location.String())
	}

	optionsResponse, err := http.Get(server.URL + "/oauth2/login-options?" + values.Encode())
	if err != nil {
		t.Fatalf("login options request: %v", err)
	}
	defer optionsResponse.Body.Close()
	if optionsResponse.StatusCode != http.StatusOK {
		t.Fatalf("login options status = %d, want %d", optionsResponse.StatusCode, http.StatusOK)
	}
	var optionsPayload struct {
		DefaultIdentityProvider string `json:"default_identity_provider"`
		LoginOptions            []struct {
			ProviderID string `json:"provider_id"`
		} `json:"login_options"`
	}
	if err := json.NewDecoder(optionsResponse.Body).Decode(&optionsPayload); err != nil {
		t.Fatalf("decode login options: %v", err)
	}
	if optionsPayload.DefaultIdentityProvider != "" {
		t.Fatalf("effective default provider = %q, want empty", optionsPayload.DefaultIdentityProvider)
	}
	if len(optionsPayload.LoginOptions) != 1 || optionsPayload.LoginOptions[0].ProviderID != "self" {
		t.Fatalf("login options = %#v, want self only", optionsPayload.LoginOptions)
	}

	values.Set("identity_provider", providerID)
	externalResponse, err := noRedirectClient.Get(server.URL + "/oauth2/authorize?" + values.Encode())
	if err != nil {
		t.Fatalf("external authorize request: %v", err)
	}
	defer externalResponse.Body.Close()
	if externalResponse.StatusCode != http.StatusFound {
		t.Fatalf("external authorize status = %d, want %d", externalResponse.StatusCode, http.StatusFound)
	}
	externalLocation, err := url.Parse(externalResponse.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse external rejection: %v", err)
	}
	if externalLocation.Query().Get("error") != "access_denied" || externalLocation.Query().Get("error_description") != errExternalIdentityProviderLoginDisabled.Error() {
		t.Fatalf("external rejection = %v, want access_denied", externalLocation.Query())
	}

	idTokenBody := userJSON(t, http.MethodPost, server.URL+"/oauth2/providers/"+providerID+"/id-token", "", map[string]string{
		"client_id":             client.ID,
		"redirect_uri":          testClientRedirectURI,
		"scope":                 "openid email",
		"id_token":              "must-not-be-validated",
		"nonce":                 "private-nonce",
		"code_challenge":        pkceS256Challenge(testCodeVerifier),
		"code_challenge_method": pkceMethodS256,
	}, http.StatusForbidden)
	var idTokenError map[string]string
	if err := json.Unmarshal(idTokenBody, &idTokenError); err != nil {
		t.Fatalf("decode id token rejection: %v", err)
	}
	if idTokenError["error"] != "access_denied" || idTokenError["error_description"] != errExternalIdentityProviderLoginDisabled.Error() {
		t.Fatalf("id token rejection = %#v, want access_denied", idTokenError)
	}

	callbackState := "private-callback-" + randomDigits(8)
	callbackAuthRequest, err := identity.parseAuthorizeRequest(values)
	if err != nil {
		t.Fatalf("parse callback authorize request: %v", err)
	}
	if err := identity.store.SaveUpstreamAuthState(UpstreamAuthState{
		Flow:        upstreamAuthFlowCode,
		State:       callbackState,
		ProviderID:  providerID,
		AuthRequest: callbackAuthRequest,
		ExpiresAt:   time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatalf("save stale upstream state: %v", err)
	}
	callbackResponse, err := noRedirectClient.Get(server.URL + "/oauth2/providers/" + providerID + "/callback?state=" + callbackState + "&code=must-not-be-exchanged")
	if err != nil {
		t.Fatalf("upstream callback request: %v", err)
	}
	defer callbackResponse.Body.Close()
	if callbackResponse.StatusCode != http.StatusFound {
		t.Fatalf("upstream callback status = %d, want %d", callbackResponse.StatusCode, http.StatusFound)
	}
	callbackLocation, err := url.Parse(callbackResponse.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse callback rejection: %v", err)
	}
	if callbackLocation.Query().Get("error") != "access_denied" || callbackLocation.Query().Get("error_description") != errExternalIdentityProviderLoginDisabled.Error() {
		t.Fatalf("callback rejection = %v, want access_denied", callbackLocation.Query())
	}
}

func TestExternalProvidersDisabledBlocksIdentityProviderManagement(t *testing.T) {
	identity, server, _ := newPrivateTestServer(t, Config{
		ExternalProvidersDisabled: true,
		Issuer:                    "http://PaiCo.test",
	})

	response, err := http.Get(server.URL + "/api/capabilities")
	if err != nil {
		t.Fatalf("capabilities request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("capabilities status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	var capabilities map[string]any
	if err := json.NewDecoder(response.Body).Decode(&capabilities); err != nil {
		t.Fatalf("decode capabilities: %v", err)
	}
	if capabilities["auto_registration_enabled"] != false || capabilities["identity_provider_management_enabled"] != false || capabilities["registration_mode"] != "admin_only" {
		t.Fatalf("private capabilities = %#v, want registration and providers disabled", capabilities)
	}
	if _, exists := capabilities["password_login_enabled"]; exists {
		t.Fatalf("private capabilities unexpectedly advertise password login: %#v", capabilities)
	}
	if _, exists := capabilities["self_registration_enabled"]; exists {
		t.Fatalf("private capabilities unexpectedly advertise a separate registration flow: %#v", capabilities)
	}

	adminToken := directAdminAccessToken(t, identity)
	body := userJSON(t, http.MethodGet, server.URL+"/admin/identity-providers", adminToken, nil, http.StatusForbidden)
	if !strings.Contains(string(body), "identity_provider_management_disabled") {
		t.Fatalf("provider management error = %s", body)
	}
}

func TestLoginOptionsAdvertiseOTPOnly(t *testing.T) {
	client := testClient("otp-only-client-"+randomDigits(8), testClientSecret, testClientRedirectURI)
	client.AllowedLoginWays = []string{"self"}
	_, server, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	}, client)
	response, err := http.Get(server.URL + "/oauth2/login-options?client_id=" + client.ID + "&redirect_uri=" + url.QueryEscape(testClientRedirectURI) + "&scope=openid%20email")
	if err != nil {
		t.Fatalf("login options request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("login options status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	var payload struct {
		LoginOptions []struct {
			ProviderID   string   `json:"provider_id"`
			LoginMethods []string `json:"login_methods"`
		} `json:"login_options"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode login options: %v", err)
	}
	for _, option := range payload.LoginOptions {
		if option.ProviderID == "self" {
			if len(option.LoginMethods) != 1 || option.LoginMethods[0] != "otp" {
				t.Fatalf("self login methods = %v, want [otp]", option.LoginMethods)
			}
			return
		}
	}
	t.Fatal("self login option not found")
}

func TestAuthorizeFallsBackToSelfLoginWhenSelfLoginDisabledWithoutProviders(t *testing.T) {
	client := testClient("self-only-client-"+randomDigits(8), testClientSecret, testClientRedirectURI)
	client.AllowedLoginWays = []string{"self"}
	_, server, _ := newSelfLoginDisabledTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	}, client)

	optionsResponse, err := http.Get(server.URL + "/oauth2/login-options?client_id=" + client.ID + "&redirect_uri=" + url.QueryEscape(testClientRedirectURI) + "&scope=openid%20email")
	if err != nil {
		t.Fatalf("login options request: %v", err)
	}
	defer optionsResponse.Body.Close()
	if optionsResponse.StatusCode != http.StatusOK {
		t.Fatalf("login options status = %d, want %d", optionsResponse.StatusCode, http.StatusOK)
	}
	var payload struct {
		LoginOptions []struct {
			ProviderID string `json:"provider_id"`
		} `json:"login_options"`
	}
	if err := json.NewDecoder(optionsResponse.Body).Decode(&payload); err != nil {
		t.Fatalf("decode login options: %v", err)
	}
	selfOptions := 0
	for _, option := range payload.LoginOptions {
		if option.ProviderID == "self" {
			selfOptions++
		}
	}
	if selfOptions != 1 {
		t.Fatalf("self login options = %d, want 1", selfOptions)
	}

	loginChallenge := beginLoginAndGetChallenge(t, server.URL, client.ID, testClientRedirectURI, "openid email")
	if loginChallenge == "" {
		t.Fatal("expected self login challenge")
	}
}

func TestIdentityProviderRejectsInvalidEndpointURL(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)
	userJSON(t, http.MethodPost, server.URL+"/admin/identity-providers", adminToken, map[string]any{
		"provider_id":            "oidc-invalid-" + randomDigits(8),
		"type":                   "oidc",
		"name":                   "Invalid OIDC",
		"issuer":                 "https://idp.example",
		"authorization_endpoint": "http://idp.example/authorize",
		"token_endpoint":         "https://idp.example/token",
		"jwks_uri":               "https://idp.example/jwks",
		"upstream_client_id":     "client-id",
	}, http.StatusBadRequest)
}

func TestIdentityProviderTestValidatesJWKSConnectivity(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/jwks" {
			writeJSON(w, http.StatusOK, map[string]any{
				"keys": []map[string]string{{
					"kty": "RSA",
					"use": "sig",
					"kid": "upstream-key",
					"alg": "RS256",
					"n":   "AQAB",
					"e":   "AQAB",
				}},
			})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
	}))
	defer upstream.Close()

	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)
	providerID := "oidc-test-" + randomDigits(8)
	adminJSON(t, server.URL+"/admin/identity-providers", adminToken, map[string]any{
		"provider_id":            providerID,
		"type":                   "oidc",
		"name":                   "OIDC Test",
		"issuer":                 upstream.URL,
		"authorization_endpoint": upstream.URL + "/authorize",
		"token_endpoint":         upstream.URL + "/token",
		"jwks_uri":               upstream.URL + "/jwks",
		"upstream_client_id":     "client-id",
	})

	body := userJSON(t, http.MethodPost, server.URL+"/admin/identity-providers/"+providerID+"/test", adminToken, nil, http.StatusOK)
	var payload struct {
		OK     bool `json:"ok"`
		Checks []struct {
			Name   string `json:"name"`
			Status string `json:"status"`
		} `json:"checks"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode provider test response: %v", err)
	}
	if !payload.OK {
		t.Fatal("expected provider test to pass")
	}
	if len(payload.Checks) < 2 || payload.Checks[1].Name != "jwks" || payload.Checks[1].Status != "ok" {
		t.Fatalf("unexpected checks: %#v", payload.Checks)
	}
}

func TestUpstreamCallbackFormFailureRedirectsOriginalClient(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})
	state := "upstream-state-" + randomDigits(8)
	if err := identity.store.SaveUpstreamAuthState(UpstreamAuthState{
		Flow:       upstreamAuthFlowCode,
		State:      state,
		ProviderID: "oidc-test",
		AuthRequest: authorizeRequest{
			ClientID:    testClientID,
			RedirectURI: testClientRedirectURI,
			State:       "client-state",
		},
		ExpiresAt: time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatalf("save upstream state: %v", err)
	}

	request := httptest.NewRequest(http.MethodPost, "/oauth2/providers/oidc-test/callback?state="+url.QueryEscape(state), strings.NewReader("%zz"))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	recorder := httptest.NewRecorder()
	identity.Routes().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusFound {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusFound)
	}
	redirectURL, err := url.Parse(recorder.Header().Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect location: %v", err)
	}
	if redirectURL.Query().Get("error") != "invalid_request" || redirectURL.Query().Get("state") != "client-state" {
		t.Fatalf("redirect query = %s", redirectURL.RawQuery)
	}
}

func TestAdminAuditLogsRecordUserDisable(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)
	target, err := identity.store.UpsertUserByIdentifier("audit-target@example.com", time.Now())
	if err != nil {
		t.Fatalf("create target user: %v", err)
	}
	userJSON(t, http.MethodPatch, server.URL+"/admin/users/"+target.ID, adminToken, map[string]any{
		"disabled": true,
	}, http.StatusOK)

	body := userJSON(t, http.MethodGet, server.URL+"/admin/audit-logs", adminToken, nil, http.StatusOK)
	var payload struct {
		AuditLogs []struct {
			Action       string `json:"action"`
			ResourceType string `json:"resource_type"`
			ResourceID   string `json:"resource_id"`
		} `json:"audit_logs"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode audit logs: %v", err)
	}
	if len(payload.AuditLogs) == 0 {
		t.Fatal("expected audit logs")
	}
	if payload.AuditLogs[0].Action != "user.update" || payload.AuditLogs[0].ResourceType != "user" || payload.AuditLogs[0].ResourceID != target.ID {
		t.Fatalf("audit log = %#v", payload.AuditLogs[0])
	}
}

func TestAdminCanListExternalIdentities(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	now := time.Now()
	subject := "external-list-sub-" + randomDigits(8)
	user, err := identity.store.UpsertUserByExternalIdentity(IdentityProvider{
		ID:     "oidc-list-test",
		Name:   "OIDC List Test",
		Issuer: "https://list-idp.example",
	}, map[string]any{
		"sub":            subject,
		"email":          "list-external-" + randomDigits(8) + "@example.com",
		"email_verified": true,
	}, now)
	if err != nil {
		t.Fatalf("create external user: %v", err)
	}
	adminToken := adminAccessToken(t, smtpServer, identity, server.URL)

	body := userJSON(t, http.MethodGet, server.URL+"/admin/users/"+user.ID+"/external-identities", adminToken, nil, http.StatusOK)
	var payload struct {
		ExternalIdentities []struct {
			Issuer  string `json:"issuer"`
			Subject string `json:"subject"`
			UserID  string `json:"user_id"`
		} `json:"external_identities"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		t.Fatalf("decode external identities: %v", err)
	}
	found := false
	for _, identity := range payload.ExternalIdentities {
		if identity.Issuer == "https://list-idp.example" && identity.Subject == subject && identity.UserID == user.ID {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("external identities = %#v, want issuer/subject/user match", payload.ExternalIdentities)
	}
}

func TestExternalIdentityCreatesSeparateUserAndIgnoresVerifiedEmail(t *testing.T) {
	identity, err := New(testConfig(t, Config{Issuer: "http://PaiCo.test"}))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	now := time.Now()
	existing, err := identity.store.UpsertUserByIdentifier("verified-link@example.com", now)
	if err != nil {
		t.Fatalf("create existing user: %v", err)
	}
	created, err := identity.store.UpsertUserByExternalIdentity(IdentityProvider{
		ID:     "oidc-test",
		Name:   "OIDC Test",
		Issuer: "https://idp.example",
	}, map[string]any{
		"sub":            "external-sub-1",
		"email":          "verified-link@example.com",
		"email_verified": true,
	}, now)
	if err != nil {
		t.Fatalf("create external user: %v", err)
	}
	if created.ID == existing.ID {
		t.Fatal("verified upstream email must not merge with the existing local user")
	}
	if created.Email != "" || created.EmailVerified {
		t.Fatal("verified upstream email must not be copied into local contact fields")
	}
}

func TestExternalIdentityCreatesSeparateUserAndIgnoresVerifiedPhone(t *testing.T) {
	identity, err := New(testConfig(t, Config{Issuer: "http://PaiCo.test"}))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	now := time.Now()
	phone := "139" + randomDigits(8)
	existing, err := identity.store.UpsertUserByIdentifier(phone, now)
	if err != nil {
		t.Fatalf("create existing user: %v", err)
	}
	created, err := identity.store.UpsertUserByExternalIdentity(IdentityProvider{
		ID:     "oidc-phone-test",
		Name:   "OIDC Phone Test",
		Issuer: "https://phone-idp.example",
	}, map[string]any{
		"sub":                   "external-phone-sub-" + randomDigits(8),
		"phone_number":          "+86" + phone,
		"phone_number_verified": true,
	}, now)
	if err != nil {
		t.Fatalf("create external user: %v", err)
	}
	if created.ID == existing.ID {
		t.Fatal("verified upstream phone must not merge with the existing local user")
	}
	if created.Phone != "" || created.PhoneVerified {
		t.Fatal("verified upstream phone must not be copied into local contact fields")
	}
}

func TestExternalIdentityExistingBindingWinsOverLaterVerifiedPhone(t *testing.T) {
	identity, err := New(testConfig(t, Config{Issuer: "http://PaiCo.test"}))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	now := time.Now()
	phone := "137" + randomDigits(8)
	phoneUser, err := identity.store.UpsertUserByIdentifier(phone, now)
	if err != nil {
		t.Fatalf("create phone user: %v", err)
	}
	provider := IdentityProvider{
		ID:     "oidc-late-phone-test",
		Name:   "OIDC Late Phone Test",
		Issuer: "https://late-phone-idp.example",
	}
	sub := "external-late-phone-sub-" + randomDigits(8)
	externalUser, err := identity.store.UpsertUserByExternalIdentity(provider, map[string]any{
		"sub": sub,
	}, now)
	if err != nil {
		t.Fatalf("create external user: %v", err)
	}
	if externalUser.ID == phoneUser.ID {
		t.Fatal("external login without verified phone must not link to existing phone user")
	}

	linked, err := identity.store.UpsertUserByExternalIdentity(provider, map[string]any{
		"sub":                   sub,
		"phone_number":          "+86" + phone,
		"phone_number_verified": true,
	}, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("reuse external identity with later phone: %v", err)
	}
	if linked.ID != externalUser.ID {
		t.Fatalf("linked user = %s, want original external user %s", linked.ID, externalUser.ID)
	}
	if linked.ID == phoneUser.ID {
		t.Fatal("later verified phone must not rebind existing issuer+sub to phone user")
	}
	if linked.Phone != "" || linked.PhoneVerified {
		t.Fatal("conflicting later verified phone must not overwrite the bound external user")
	}
}

func TestExternalIdentityExistingBindingIgnoresLaterVerifiedEmail(t *testing.T) {
	identity, err := New(testConfig(t, Config{Issuer: "http://PaiCo.test"}))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	now := time.Now()
	provider := IdentityProvider{
		ID:     "oidc-late-email-test",
		Name:   "OIDC Late Email Test",
		Issuer: "https://late-email-idp.example",
	}
	sub := "external-late-email-sub-" + randomDigits(8)
	created, err := identity.store.UpsertUserByExternalIdentity(provider, map[string]any{
		"sub": sub,
	}, now)
	if err != nil {
		t.Fatalf("create external user: %v", err)
	}
	if created.Email != "" || created.EmailVerified {
		t.Fatal("external user must start without an unverified email")
	}

	email := "late-verified-" + randomDigits(8) + "@example.com"
	updated, err := identity.store.UpsertUserByExternalIdentity(provider, map[string]any{
		"sub":            sub,
		"email":          email,
		"email_verified": true,
	}, now.Add(time.Minute))
	if err != nil {
		t.Fatalf("refresh external user: %v", err)
	}
	if updated.ID != created.ID {
		t.Fatalf("updated user = %s, want original external user %s", updated.ID, created.ID)
	}
	if updated.Email != "" || updated.EmailVerified {
		t.Fatalf("updated email = %q verified=%v, want no locally bound email", updated.Email, updated.EmailVerified)
	}
}

func TestExternalIdentityIgnoresUnverifiedEmailForLinking(t *testing.T) {
	identity, err := New(testConfig(t, Config{Issuer: "http://PaiCo.test"}))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	now := time.Now()
	existing, err := identity.store.UpsertUserByIdentifier("unverified-link@example.com", now)
	if err != nil {
		t.Fatalf("create existing user: %v", err)
	}
	created, err := identity.store.UpsertUserByExternalIdentity(IdentityProvider{
		ID:     "oidc-test",
		Name:   "OIDC Test",
		Issuer: "https://idp.example",
	}, map[string]any{
		"sub":            "external-sub-2",
		"email":          "unverified-link@example.com",
		"email_verified": false,
	}, now)
	if err != nil {
		t.Fatalf("create external user: %v", err)
	}
	if created.ID == existing.ID {
		t.Fatal("unverified email must not link to an existing user")
	}
	if created.Email != "" || created.EmailVerified {
		t.Fatal("unverified email must not be written to unique user email fields")
	}
}

func TestExternalIdentityIgnoresUnverifiedPhoneForLinking(t *testing.T) {
	identity, err := New(testConfig(t, Config{Issuer: "http://PaiCo.test"}))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}

	now := time.Now()
	phone := "158" + randomDigits(8)
	existing, err := identity.store.UpsertUserByIdentifier(phone, now)
	if err != nil {
		t.Fatalf("create existing user: %v", err)
	}
	created, err := identity.store.UpsertUserByExternalIdentity(IdentityProvider{
		ID:     "oidc-phone-test",
		Name:   "OIDC Phone Test",
		Issuer: "https://phone-idp.example",
	}, map[string]any{
		"sub":                   "external-unverified-phone-sub-" + randomDigits(8),
		"phone_number":          "+86" + phone,
		"phone_number_verified": false,
	}, now)
	if err != nil {
		t.Fatalf("create external user: %v", err)
	}
	if created.ID == existing.ID {
		t.Fatal("unverified phone must not link to an existing user")
	}
	if created.Phone != "" || created.PhoneVerified {
		t.Fatal("unverified phone must not be written to unique user phone fields")
	}
}

func TestAuthorizeRejectsUnregisteredRedirectURI(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	}, testClient(testClientID, testClientSecret, "https://allowed.test/callback"))

	request := httptest.NewRequest(http.MethodGet, "/oauth2/authorize?response_type=code&client_id="+testClientID+"&redirect_uri=https://evil.test/callback&scope=openid", nil)
	recorder := httptest.NewRecorder()

	identity.Routes().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusBadRequest)
	}
}

func TestDiscoveryDocument(t *testing.T) {
	identity, err := New(testConfig(t, Config{Issuer: "http://PaiCo.test"}))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	recorder := httptest.NewRecorder()
	request := httptest.NewRequest(http.MethodGet, "/.well-known/openid-configuration", nil)

	identity.Routes().ServeHTTP(recorder, request)

	if recorder.Code != http.StatusOK {
		t.Fatalf("status = %d, want %d", recorder.Code, http.StatusOK)
	}
	var payload map[string]any
	if err := json.Unmarshal(recorder.Body.Bytes(), &payload); err != nil {
		t.Fatalf("decode discovery: %v", err)
	}
	if payload["issuer"] != "http://PaiCo.test" {
		t.Fatalf("issuer = %v, want http://PaiCo.test", payload["issuer"])
	}
	if payload["jwks_uri"] != "http://PaiCo.test/oauth2/jwks" {
		t.Fatalf("jwks_uri = %v, want http://PaiCo.test/oauth2/jwks", payload["jwks_uri"])
	}
}

func TestValidateUpstreamIDTokenCachesJWKSAndRequiresKID(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	upstreamKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate upstream key: %v", err)
	}
	jwksRequests := 0
	jwksServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		jwksRequests++
		writeJSON(w, http.StatusOK, map[string]any{
			"keys": []map[string]string{{
				"kty": "RSA",
				"use": "sig",
				"kid": "upstream-key",
				"alg": "RS256",
				"n":   base64.RawURLEncoding.EncodeToString(upstreamKey.PublicKey.N.Bytes()),
				"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(upstreamKey.PublicKey.E)).Bytes()),
			}},
		})
	}))
	defer jwksServer.Close()

	provider := IdentityProvider{
		ID:               "upstream",
		Issuer:           "https://upstream.test",
		JWKSURI:          jwksServer.URL,
		UpstreamClientID: "upstream-client",
	}
	claims := map[string]any{
		"iss":   provider.Issuer,
		"sub":   "upstream-subject",
		"aud":   provider.UpstreamClientID,
		"exp":   time.Now().Add(5 * time.Minute).Unix(),
		"iat":   time.Now().Unix(),
		"nonce": "nonce-123",
	}
	token := signTestJWT(t, upstreamKey, "upstream-key", claims)
	for i := 0; i < 2; i++ {
		if _, err := identity.validateUpstreamIDToken(provider, token, "nonce-123", time.Now()); err != nil {
			t.Fatalf("validate upstream token %d: %v", i, err)
		}
	}
	if jwksRequests != 1 {
		t.Fatalf("jwks requests = %d, want 1", jwksRequests)
	}

	tokenWithoutKID := signTestJWT(t, upstreamKey, "", claims)
	if _, err := identity.validateUpstreamIDToken(provider, tokenWithoutKID, "nonce-123", time.Now()); err == nil {
		t.Fatal("expected upstream token without kid to be rejected")
	}
	if jwksRequests != 1 {
		t.Fatalf("jwks requests after missing kid = %d, want 1", jwksRequests)
	}

	for i := 0; i < 5; i++ {
		unknownKeyToken := signTestJWT(t, upstreamKey, "unknown-key-"+randomDigits(8), claims)
		if _, err := identity.validateUpstreamIDToken(provider, unknownKeyToken, "nonce-123", time.Now()); err == nil {
			t.Fatal("expected unknown upstream signing key to be rejected")
		}
	}
	if jwksRequests != 1 {
		t.Fatalf("random unknown kids caused JWKS refresh amplification: requests = %d, want 1", jwksRequests)
	}
}

func TestJWKSNegativeKeyCacheIsBounded(t *testing.T) {
	cache := NewJWKSCache(nil, time.Minute)
	now := time.Now()
	cache.mu.Lock()
	for index := 0; index < maxNegativeJWKSKeys*2; index++ {
		cache.rememberNegativeKeyLocked(fmt.Sprintf("https://issuer.example/jwks\x00kid-%d", index), now)
	}
	count := len(cache.negativeKeys)
	cache.mu.Unlock()
	if count != maxNegativeJWKSKeys {
		t.Fatalf("negative JWKS cache size = %d, want %d", count, maxNegativeJWKSKeys)
	}
}

func TestVerificationCodeIsBoundAndWrongGuessDoesNotConsumeIt(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{Issuer: "http://PaiCo.test"})
	identifier := "bound-code-" + randomDigits(8) + "@example.com"
	challenge := "challenge-" + randomToken(8)
	code := "123456"
	if err := identity.store.SaveVerificationCode(VerificationCode{
		Identifier:     identifier,
		Code:           code,
		Purpose:        "login",
		LoginChallenge: challenge,
		ClientID:       testClientID,
		ExpiresAt:      time.Now().Add(time.Minute),
	}); err != nil {
		t.Fatalf("save bound verification code: %v", err)
	}
	if identity.store.VerifyCode(identifier, "login", challenge, testClientID, "000000", time.Now()) {
		t.Fatal("wrong verification code was accepted")
	}
	if identity.store.VerifyCode(identifier, "registration", challenge, testClientID, code, time.Now()) {
		t.Fatal("login verification code crossed purpose boundary")
	}
	if identity.store.VerifyCode(identifier, "login", "different-challenge", testClientID, code, time.Now()) {
		t.Fatal("verification code crossed login challenge boundary")
	}
	if identity.store.VerifyCode(identifier, "login", challenge, "different-client", code, time.Now()) {
		t.Fatal("verification code crossed client boundary")
	}
	if !identity.store.VerifyCode(identifier, "login", challenge, testClientID, code, time.Now()) {
		t.Fatal("correct verification code was consumed by an earlier wrong guess")
	}
	if identity.store.VerifyCode(identifier, "login", challenge, testClientID, code, time.Now()) {
		t.Fatal("verification code replay was accepted")
	}
}

func TestAdminMutationRequiresRecentAuthentication(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{Issuer: "http://PaiCo.test"})
	adminToken := directAdminAccessToken(t, identity)
	accessToken, err := identity.store.AccessToken(adminToken, time.Now())
	if err != nil {
		t.Fatalf("load direct admin access token: %v", err)
	}
	if err := identity.store.redis.Del(context.Background(), identity.store.redisKey("recent_authentication", accessToken.UserID, accessToken.SessionFamilyID)).Err(); err != nil {
		t.Fatalf("expire recent authentication: %v", err)
	}

	userJSON(t, http.MethodPatch, server.URL+"/admin/users/"+accessToken.UserID, adminToken, map[string]any{
		"name": "Must Not Change",
	}, http.StatusPreconditionRequired)

	userJSON(t, http.MethodPost, server.URL+"/api/reauth", adminToken, map[string]string{
		"password": "password-authentication-is-not-supported",
	}, http.StatusBadRequest)
	userJSON(t, http.MethodPost, server.URL+"/api/reauth/verification-codes", adminToken, map[string]string{}, http.StatusOK)
	verificationCode := smtpServer.nextCode(t)
	userJSON(t, http.MethodPost, server.URL+"/api/reauth", adminToken, map[string]string{
		"verification_code": verificationCode,
	}, http.StatusOK)
	userJSON(t, http.MethodPatch, server.URL+"/admin/users/"+accessToken.UserID, adminToken, map[string]any{
		"name": "Recently Authenticated Admin",
	}, http.StatusOK)
}

func loginAndGetCode(t *testing.T, smtpServer *testSMTPServer, baseURL, clientID, redirectURI, scope, identifier string, resource ...string) string {
	t.Helper()

	loginChallenge := beginLoginAndGetChallenge(t, baseURL, clientID, redirectURI, scope, resource...)
	verificationCode := requestVerificationCode(t, baseURL, smtpServer, identifier, loginChallenge)
	loginForm := url.Values{
		"login_challenge":   {loginChallenge},
		"identifier":        {identifier},
		"verification_code": {verificationCode},
	}
	loginRequest, err := http.NewRequest(http.MethodPost, baseURL+"/login", strings.NewReader(loginForm.Encode()))
	if err != nil {
		t.Fatalf("create login request: %v", err)
	}
	loginRequest.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	client := &http.Client{
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	loginResponse, err := client.Do(loginRequest)
	if err != nil {
		t.Fatalf("login request: %v", err)
	}
	defer loginResponse.Body.Close()
	if loginResponse.StatusCode != http.StatusFound {
		t.Fatalf("login status = %d, want %d", loginResponse.StatusCode, http.StatusFound)
	}
	redirectURL, err := url.Parse(loginResponse.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse redirect location: %v", err)
	}
	authCode := redirectURL.Query().Get("code")
	if authCode == "" {
		t.Fatal("expected authorization code")
	}
	if redirectURL.Query().Get("state") != "state-123" {
		t.Fatal("expected state to round-trip")
	}
	return authCode
}

func signTestJWT(t *testing.T, key *rsa.PrivateKey, kid string, claims map[string]any) string {
	t.Helper()

	header := map[string]string{
		"alg": "RS256",
		"typ": "JWT",
	}
	if kid != "" {
		header["kid"] = kid
	}
	headerJSON, err := json.Marshal(header)
	if err != nil {
		t.Fatalf("marshal jwt header: %v", err)
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		t.Fatalf("marshal jwt claims: %v", err)
	}

	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		t.Fatalf("sign jwt: %v", err)
	}
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature)
}

func requestVerificationCode(t *testing.T, baseURL string, smtpServer *testSMTPServer, identifier, loginChallenge string, purpose ...string) string {
	t.Helper()

	payload := map[string]string{"identifier": identifier, "login_challenge": loginChallenge}
	if len(purpose) > 0 {
		payload["purpose"] = purpose[0]
	}
	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal verification code request: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, baseURL+"/login/codes", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create verification code request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("verification code request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("verification code status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	return smtpServer.nextCode(t)
}

func TestAuthorizeRedirectsToLoginFrontendWhenConfigured(t *testing.T) {
	_, server, _ := newTestServer(t, Config{
		Issuer:           "http://PaiCo.test",
		LoginFrontendURL: "http://login.test",
	})

	values := url.Values{
		"response_type":         {"code"},
		"client_id":             {testClientID},
		"redirect_uri":          {testClientRedirectURI},
		"scope":                 {"openid profile email"},
		"state":                 {"state-123"},
		"nonce":                 {"nonce-123"},
		"identity_provider":     {"self"},
		"login_hint":            {"alice@example.com"},
		"code_challenge":        {pkceS256Challenge(testCodeVerifier)},
		"code_challenge_method": {pkceMethodS256},
	}
	noRedirectClient := &http.Client{CheckRedirect: func(req *http.Request, via []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	response, err := noRedirectClient.Get(server.URL + "/oauth2/authorize?" + values.Encode())
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusFound {
		t.Fatalf("authorize status = %d, want %d", response.StatusCode, http.StatusFound)
	}
	redirectURL, err := url.Parse(response.Header.Get("Location"))
	if err != nil {
		t.Fatalf("parse frontend redirect: %v", err)
	}
	query := redirectURL.Query()
	if redirectURL.Scheme != "http" || redirectURL.Host != "login.test" {
		t.Fatalf("redirect host = %s://%s, want http://login.test", redirectURL.Scheme, redirectURL.Host)
	}
	if query.Get("mode") != "login" {
		t.Fatalf("mode = %q, want login", query.Get("mode"))
	}
	if query.Get("login_challenge") == "" {
		t.Fatal("expected login_challenge")
	}
	if query.Get("login_hint") != "alice@example.com" {
		t.Fatalf("login_hint = %q, want alice@example.com", query.Get("login_hint"))
	}
	restartURL, err := url.Parse(query.Get("restart_url"))
	if err != nil {
		t.Fatalf("parse restart_url: %v", err)
	}
	restartQuery := restartURL.Query()
	if restartURL.String() == "" {
		t.Fatal("expected restart_url")
	}
	if restartURL.Scheme != "http" || restartURL.Host != "PaiCo.test" || restartURL.Path != "/oauth2/authorize" {
		t.Fatalf("restart_url = %s, want http://PaiCo.test/oauth2/authorize", restartURL.String())
	}
	if restartQuery.Get("client_id") != testClientID {
		t.Fatalf("restart client_id = %q, want %s", restartQuery.Get("client_id"), testClientID)
	}
	if restartQuery.Get("redirect_uri") != testClientRedirectURI {
		t.Fatalf("restart redirect_uri = %q, want %s", restartQuery.Get("redirect_uri"), testClientRedirectURI)
	}
	if restartQuery.Get("state") != "state-123" {
		t.Fatalf("restart state = %q, want state-123", restartQuery.Get("state"))
	}
	if restartQuery.Get("identity_provider") != "self" {
		t.Fatalf("restart identity_provider = %q, want self", restartQuery.Get("identity_provider"))
	}
	if restartQuery.Get("code_challenge") != pkceS256Challenge(testCodeVerifier) {
		t.Fatal("restart_url did not preserve code_challenge")
	}
}

func TestVerificationCodeRejectsInvalidLoginChallenge(t *testing.T) {
	_, server, _ := newTestServer(t, Config{
		Issuer: "http://PaiCo.test",
	})

	body, err := json.Marshal(map[string]string{
		"identifier":      "challenge-code@example.com",
		"login_challenge": "missing-login-challenge",
	})
	if err != nil {
		t.Fatalf("marshal request: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, server.URL+"/login/codes", bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	request.Header.Set("Content-Type", "application/json")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("verification code request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusBadRequest {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusBadRequest)
	}
	var payload map[string]string
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode response: %v", err)
	}
	if payload["error"] != "invalid login challenge" {
		t.Fatalf("error = %q, want invalid login challenge", payload["error"])
	}
}

func TestUnifiedRoutesCORSAllowsConfiguredFrontends(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{
		Issuer:             "http://PaiCo.test",
		LoginFrontendURL:   "http://login.test",
		AccountFrontendURL: "http://account.test",
	})
	identityServer := httptest.NewServer(identity.Routes())
	defer identityServer.Close()

	for _, origin := range []string{"http://login.test", "http://account.test"} {
		request, err := http.NewRequest(http.MethodOptions, identityServer.URL+"/login/codes", nil)
		if err != nil {
			t.Fatalf("create options request: %v", err)
		}
		request.Header.Set("Origin", origin)
		request.Header.Set("Access-Control-Request-Method", "POST")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatalf("options request: %v", err)
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			t.Fatalf("options status for %s = %d, want %d", origin, response.StatusCode, http.StatusNoContent)
		}
		if response.Header.Get("Access-Control-Allow-Origin") != origin {
			t.Fatalf("allow origin for %s = %q", origin, response.Header.Get("Access-Control-Allow-Origin"))
		}
		if response.Header.Get("Access-Control-Expose-Headers") != "Retry-After" {
			t.Fatalf("expose headers for %s = %q", origin, response.Header.Get("Access-Control-Expose-Headers"))
		}
	}
}

func TestUnifiedRoutesCORSAllowsRegisteredPublicClientOrigin(t *testing.T) {
	publicClient := testClient("browser-public-client", "", "https://demo.example.test/fire/")
	publicClient.TokenEndpointAuthMethods = []string{clientAuthMethodNone}
	identity, _, _ := newTestServer(t, Config{Issuer: "http://PaiCo.test"}, publicClient)
	if !identity.store.IsPublicClientRedirectOrigin("https://demo.example.test") {
		t.Fatal("registered public client redirect origin was not found")
	}
	identityServer := httptest.NewServer(identity.Routes())
	defer identityServer.Close()

	request, err := http.NewRequest(http.MethodOptions, identityServer.URL+"/oauth2/token", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Origin", "https://demo.example.test")
	request.Header.Set("Access-Control-Request-Method", "POST")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent || response.Header.Get("Access-Control-Allow-Origin") != "https://demo.example.test" {
		t.Fatalf("registered public client CORS status=%d headers=%#v", response.StatusCode, response.Header)
	}
}

func beginLoginAndGetChallenge(t *testing.T, baseURL, clientID, redirectURI, scope string, resource ...string) string {
	t.Helper()

	values := url.Values{
		"response_type":         {"code"},
		"client_id":             {clientID},
		"redirect_uri":          {redirectURI},
		"scope":                 {scope},
		"state":                 {"state-123"},
		"nonce":                 {"nonce-123"},
		"code_challenge":        {pkceS256Challenge(testCodeVerifier)},
		"code_challenge_method": {pkceMethodS256},
	}
	if len(resource) != 0 {
		values["resource"] = resource
	}
	request, err := http.NewRequest(http.MethodGet, baseURL+"/oauth2/authorize?"+values.Encode(), nil)
	if err != nil {
		t.Fatalf("create authorize request: %v", err)
	}
	request.Header.Set("Accept", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("authorize request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("authorize status = %d, want %d", response.StatusCode, http.StatusOK)
	}
	var payload struct {
		LoginChallenge string `json:"login_challenge"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil {
		t.Fatalf("decode authorize payload: %v", err)
	}
	if payload.LoginChallenge == "" {
		t.Fatal("expected login_challenge")
	}
	return payload.LoginChallenge
}

func postForm(t *testing.T, endpoint string, values url.Values) []byte {
	t.Helper()

	response, err := http.Post(endpoint, "application/x-www-form-urlencoded", strings.NewReader(values.Encode()))
	if err != nil {
		t.Fatalf("post %s: %v", endpoint, err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		t.Fatalf("post %s status = %d, want %d", endpoint, response.StatusCode, http.StatusOK)
	}

	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	return body
}

func adminJSON(t *testing.T, endpoint, token string, payload any) []byte {
	t.Helper()

	body, err := json.Marshal(payload)
	if err != nil {
		t.Fatalf("marshal payload: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		t.Fatalf("create admin request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("admin request: %v", err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusCreated {
		t.Fatalf("admin status = %d, want %d", response.StatusCode, http.StatusCreated)
	}
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read admin response: %v", err)
	}
	return responseBody
}

func exchangeAuthorizationCode(t *testing.T, baseURL, authCode, redirectURI, clientID, clientSecret string) testTokenPayload {
	t.Helper()

	tokenResponse := postForm(t, baseURL+"/oauth2/token", url.Values{
		"grant_type":    {"authorization_code"},
		"code":          {authCode},
		"redirect_uri":  {redirectURI},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
		"code_verifier": {testCodeVerifier},
	})
	var tokenPayload testTokenPayload
	if err := json.Unmarshal(tokenResponse, &tokenPayload); err != nil {
		t.Fatalf("decode token response: %v", err)
	}
	if tokenPayload.AccessToken == "" || tokenPayload.IDToken == "" {
		t.Fatal("expected access_token and id_token")
	}
	return tokenPayload
}

func adminAccessToken(t *testing.T, smtpServer *testSMTPServer, identity *App, baseURL string) string {
	t.Helper()

	authCode := loginAndGetCode(t, smtpServer, baseURL, testClientID, testClientRedirectURI, "openid profile email "+scopeAdminRead+" "+scopeAdminWrite, testUserEmail)
	user, ok, err := identity.store.UserByIdentifier(testUserEmail)
	if err != nil {
		t.Fatalf("load admin user: %v", err)
	}
	if !ok {
		t.Fatal("expected login flow to create admin user")
	}
	if _, err := identity.store.UpdateUser(user.ID, func(user User) (User, error) {
		user.IsAdmin = true
		return user, nil
	}); err != nil {
		t.Fatalf("promote admin user: %v", err)
	}
	tokenPayload := exchangeAuthorizationCode(t, baseURL, authCode, testClientRedirectURI, testClientID, testClientSecret)
	return tokenPayload.AccessToken
}

func directAdminAccessToken(t *testing.T, identity *App) string {
	t.Helper()

	now := time.Now()
	admin := newUser(now)
	admin.Name = "Direct Admin"
	admin.Email = "direct-admin-" + randomDigits(8) + "@example.com"
	admin.EmailVerified = true
	admin.IsAdmin = true
	admin, err := identity.store.CreateUser(admin)
	if err != nil {
		t.Fatalf("create direct admin: %v", err)
	}
	scopes := []string{"openid", "profile", "email", scopeAccountRead, scopeAccountWrite, scopeAdminRead, scopeAdminWrite}
	familyID := "rtf_test_" + randomToken(8)
	accessToken, jti, err := identity.issueAccessTokenForAudience(testClientID, admin, scopes, testClientID, identity.config.AccessTokenTTL, now, familyID)
	if err != nil {
		t.Fatalf("issue direct admin token: %v", err)
	}
	if err := identity.store.SaveAccessToken(AccessToken{
		Token:            accessToken,
		JTI:              jti,
		ClientID:         testClientID,
		UserID:           admin.ID,
		BrowserSessionID: testBrowserSession(t, identity, admin.ID),
		SessionFamilyID:  familyID,
		Scope:            scopes,
		Audience:         testClientID,
		ExpiresAt:        now.Add(identity.config.AccessTokenTTL),
	}); err != nil {
		t.Fatalf("save direct admin token: %v", err)
	}
	if err := identity.store.MarkRecentAuthentication(admin.ID, familyID, recentAuthenticationTTL); err != nil {
		t.Fatalf("mark direct admin recent authentication: %v", err)
	}
	return accessToken
}

func userJSON(t *testing.T, method, endpoint, token string, payload any, wantStatus int) []byte {
	t.Helper()

	var body io.Reader
	if payload != nil {
		payloadBytes, err := json.Marshal(payload)
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		body = bytes.NewReader(payloadBytes)
	}
	request, err := http.NewRequest(method, endpoint, body)
	if err != nil {
		t.Fatalf("create request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	if payload != nil {
		request.Header.Set("Content-Type", "application/json")
	}

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("%s %s: %v", method, endpoint, err)
	}
	defer response.Body.Close()
	if response.StatusCode != wantStatus {
		t.Fatalf("%s %s status = %d, want %d", method, endpoint, response.StatusCode, wantStatus)
	}
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read response body: %v", err)
	}
	return responseBody
}
