package app

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestInviteSMSVerificationBeforeRegistration(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 0)
	admin := f.adminCode(t, 1)
	phone := "139" + randomDigits(8)
	sms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var payload struct {
			Code string `json:"code"`
		}
		if r.FormValue("PhoneNumbers") != phone || json.Unmarshal([]byte(r.FormValue("TemplateParam")), &payload) != nil || payload.Code == "" {
			t.Error("invalid SMS request")
		}
		f.smtp.codes <- payload.Code
		writeJSON(w, 200, map[string]string{"Code": "OK"})
	}))
	defer sms.Close()
	f.config.SMSAccessKeyID = "test"
	f.config.SMSAccessKeySecret = "test"
	f.config.SMSSignName = "test"
	f.config.SMSTemplateCode = "test"
	f.config.SMSEndpoint = sms.URL
	ticket := f.pending(t, phone)
	token := f.activate(t, ticket, admin.Code)
	me := inviteJSON[userResponse](t, userJSON(t, "GET", f.base+"/api/me", token, nil, 200))
	if me.Phone != phone || !me.PhoneVerified || me.Email != "" {
		t.Fatal("wrong phone verification state")
	}
	f.assertCount(t, admin.ID, 1)
}

func TestInviteUpstreamAuthorizationAndNativeLogin(t *testing.T) {
	for _, kind := range []string{"google", "apple", "enterprise_oidc"} {
		t.Run(kind, func(t *testing.T) { testInviteUpstream(t, kind) })
	}
}

func testInviteUpstream(t *testing.T, kind string) {
	f := newInviteFixture(t)
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	tokens := make(chan string, 1)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/jwks":
			writeJSON(w, 200, map[string]any{"keys": []map[string]string{{
				"kty": "RSA", "kid": "local-issuer", "alg": "RS256", "use": "sig",
				"n": base64.RawURLEncoding.EncodeToString(key.N.Bytes()),
				"e": base64.RawURLEncoding.EncodeToString(big.NewInt(int64(key.E)).Bytes()),
			}}})
		case "/token":
			if r.FormValue("code") == "" || r.FormValue("code_verifier") == "" {
				t.Error("upstream PKCE was not preserved")
			}
			writeJSON(w, 200, map[string]string{"id_token": <-tokens})
		default:
			http.NotFound(w, r)
		}
	}))
	defer upstream.Close()
	provider := IdentityProvider{ID: kind, Type: kind, Name: kind, Issuer: upstream.URL, AuthorizationEndpoint: upstream.URL + "/authorize", TokenEndpoint: upstream.URL + "/token", JWKSURI: upstream.URL + "/jwks", UpstreamClientID: "upstream-client", UpstreamClientSecret: randomToken(24), Enabled: true, Scopes: []string{"openid", "email"}, CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := f.store.CreateIdentityProvider(provider); err != nil {
		t.Fatal(err)
	}
	sign := func(subject, nonce string) string {
		return signTestJWT(t, key, "local-issuer", map[string]any{"iss": provider.Issuer, "sub": subject, "aud": provider.UpstreamClientID, "nonce": nonce, "exp": time.Now().Add(time.Minute).Unix(), "iat": time.Now().Unix(), "name": "Test", "email": "no-auto-link@example.com", "email_verified": true})
	}
	f.policy(t, "invite_only", 0)
	admin := f.adminCode(t, 4)
	handler := f.Routes()
	redirect := func(request *http.Request) *url.URL {
		t.Helper()
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, request)
		location, err := url.Parse(w.Header().Get("Location"))
		if w.Code != 302 || err != nil || location.Host == "" {
			t.Fatalf("unexpected callback status %d", w.Code)
		}
		return location
	}
	login := func(subject string) *url.URL {
		t.Helper()
		params := url.Values{"client_id": {testClientID}, "response_type": {"code"}, "redirect_uri": {testClientRedirectURI}, "identity_provider": {provider.ID}, "scope": {"openid email account:read"}, "state": {"state-123"}, "nonce": {"original-nonce"}, "invite": {admin.Code}, "code_challenge": {pkceS256Challenge(testCodeVerifier)}, "code_challenge_method": {"S256"}}
		next := redirect(httptest.NewRequest("GET", "/oauth2/authorize?"+params.Encode(), nil))
		if next.Path != "/authorize" || next.Query().Get("nonce") == "" || strings.Contains(next.String(), admin.Code) {
			t.Fatal("invalid upstream request or leaked invite")
		}
		tokens <- sign(subject, next.Query().Get("nonce"))
		path := "/oauth2/providers/" + provider.ID + "/callback"
		body := url.Values{"code": {"verified"}, "state": {next.Query().Get("state")}}.Encode()
		if kind == "apple" {
			if next.Query().Get("response_mode") != "form_post" {
				t.Fatal("Apple callback mode must be form_post")
			}
			req := httptest.NewRequest("POST", path, strings.NewReader(body))
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
			return redirect(req)
		}
		return redirect(httptest.NewRequest("GET", path+"?"+body, nil))
	}
	count := func(want int) {
		t.Helper()
		var n int
		if err := f.store.db.QueryRow("SELECT count(*) FROM external_identities WHERE issuer=$1", provider.Issuer).Scan(&n); err != nil || n != want {
			t.Fatalf("external mappings = %d, expected %d, err=%v", n, want, err)
		}
	}
	wall := login("browser-user")
	fragment, err := url.ParseQuery(wall.Fragment)
	ticket := fragment.Get("pending_invite_ticket")
	if err != nil || wall.Host != "login.test" || wall.Query().Get("mode") != "invite" || ticket == "" || fragment.Get("invite") != admin.Code || strings.Contains(wall.RawQuery, ticket) || strings.Contains(wall.RawQuery, admin.Code) {
		t.Fatal("expected private invite fragment on registered login frontend")
	}
	restart, err := url.Parse(wall.Query().Get("restart_url"))
	if err != nil || restart.Path != "/oauth2/authorize" || restart.Query().Get("state") != "state-123" || restart.Query().Get("code_challenge") != pkceS256Challenge(testCodeVerifier) || restart.Query().Get("invite") != "" {
		t.Fatal("invitation timeout cannot resume the original authorization")
	}
	count(0)
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, "WRONG"), 400)
	if _, err := f.store.db.Exec("UPDATE identity_providers SET enabled=false WHERE id=$1", provider.ID); err != nil {
		t.Fatal(err)
	}
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, admin.Code), 400)
	count(0)
	f.assertCount(t, admin.ID, 0)
	if _, err := f.store.db.Exec("UPDATE identity_providers SET enabled=true WHERE id=$1", provider.ID); err != nil {
		t.Fatal(err)
	}
	token := f.activate(t, ticket, admin.Code)
	me := inviteJSON[userResponse](t, userJSON(t, "GET", f.base+"/api/me", token, nil, 200))
	if me.Email != "" || me.EmailVerified || me.Name != "Test" {
		t.Fatal("upstream contact copied into local user")
	}
	count(1)
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, admin.Code), 400)
	for _, mode := range []string{"invite_only", "admin_only", "open"} {
		f.policy(t, mode, 0)
		res := login("browser-user")
		if res.Host != "client.test" || res.Query().Get("state") != "state-123" || res.Query().Get("code") == "" {
			t.Fatal("failed to reuse mapped account under " + mode)
		}
		f.assertCount(t, admin.ID, 1)
	}
	f.policy(t, "admin_only", 0)
	if got := login("forbidden"); got.Query().Get("error") != "access_denied" || got.Query().Get("code") != "" {
		t.Fatal("admin_only registered a new upstream identity")
	}
	count(1)
	f.policy(t, "open", 0)
	if got := login("open"); got.Query().Get("code") == "" {
		t.Fatal("open failed to register")
	}
	count(2)
	f.policy(t, "invite_only", 0)
	native := func(subject string, status int) map[string]string {
		t.Helper()
		path := f.base + "/oauth2/providers/" + provider.ID + "/id-token"
		state := inviteJSON[map[string]any](t, userJSON(t, "POST", path+"/transactions", "", map[string]string{"client_id": testClientID, "redirect_uri": testClientRedirectURI, "scope": "openid email", "state": "native-state", "code_challenge": pkceS256Challenge(testCodeVerifier), "code_challenge_method": "S256"}, 201))
		input := map[string]any{"transaction_id": state["transaction_id"], "id_token": sign(subject, state["nonce"].(string)), "invite_code": admin.Code}
		payload := inviteJSON[map[string]any](t, userJSON(t, "POST", path, "", input, status))
		userJSON(t, "POST", path, "", input, 400)
		out := map[string]string{}
		for _, key := range []string{"pending_invite_ticket", "state", "code", "status"} {
			out[key], _ = payload[key].(string)
		}
		return out
	}
	result := native("mobile", 202)
	if result["status"] != "invite_required" || result["pending_invite_ticket"] == "" {
		t.Fatal("native invite missing")
	}
	count(2)
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/login/activate", bytes.NewReader(mustJSON(inviteActivation(result["pending_invite_ticket"], admin.Code))))
	req.Header.Set("Content-Type", "application/json")
	handler.ServeHTTP(w, req)
	payload := inviteJSON[map[string]any](t, w.Body.Bytes())
	if w.Code != 200 || payload["state"] != "native-state" || payload["code"] == nil || len(w.Result().Cookies()) != 0 {
		t.Fatal("native flow must preserve code shape and omit SSO cookie")
	}
	exchangeAuthorizationCode(t, f.base, payload["code"].(string), testClientRedirectURI, testClientID, testClientSecret)
	count(3)
	f.policy(t, "admin_only", 0)
	if got := native("mobile", 200); got["state"] != "native-state" || got["code"] == "" {
		t.Fatal("existing native account blocked")
	}
	native("unregistered", 400)
	count(3)
	f.assertCount(t, admin.ID, 2)
}

func TestInviteFormPostBindsAuthorizationAndRechecksClient(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 0)
	invite := f.adminCode(t, 1)
	values := url.Values{
		"client_id": {testClientID}, "redirect_uri": {testClientRedirectURI}, "identity_provider": {"self"},
		"state": {"original-state"}, "nonce": {"original-nonce"}, "response_type": {"code"}, "response_mode": {"form_post"},
		"code_challenge": {pkceS256Challenge(testCodeVerifier)}, "code_challenge_method": {"S256"}, "scope": {"openid email"},
		"invite": {invite.Code},
	}
	handler := f.Routes()
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, httptest.NewRequest("GET", "/oauth2/authorize?"+values.Encode(), nil))
	location, err := url.Parse(w.Header().Get("Location"))
	if err != nil || w.Code != 302 || location.Query().Get("login_challenge") == "" {
		t.Fatal("no local challenge")
	}
	challenge := location.Query().Get("login_challenge")
	email := "form-" + randomDigits(10) + "@example.com"
	otp := requestVerificationCode(t, f.base, f.smtp, email, challenge)
	body := url.Values{"login_challenge": {challenge}, "identifier": {email}, "verification_code": {otp}}
	req := httptest.NewRequest("POST", "/login", strings.NewReader(body.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	w = httptest.NewRecorder()
	handler.ServeHTTP(w, req)
	wall, err := url.Parse(w.Header().Get("Location"))
	if err != nil || w.Code != 302 || wall.Query().Get("mode") != "invite" || len(w.Result().Cookies()) != 0 || w.Header().Get("Cache-Control") != "no-store" {
		t.Fatal("form login did not stop before SSO")
	}
	fragment, err := url.ParseQuery(wall.Fragment)
	ticket := fragment.Get("pending_invite_ticket")
	if err != nil || ticket == "" || fragment.Get("invite") != invite.Code {
		t.Fatal("missing ticket or hint")
	}
	var context string
	if err := f.store.db.QueryRow("SELECT login_context::text FROM pending_invite_tickets WHERE ticket_hash=$1", tokenHash(ticket)).Scan(&context); err != nil || strings.Contains(context, invite.Code) || strings.Contains(context, ticket) {
		t.Fatal("sensitive invitation data in pending context")
	}
	setDisabled := func(disabled bool) {
		t.Helper()
		if _, err := f.store.db.Exec("UPDATE clients SET disabled=$2 WHERE id=$1", testClientID, disabled); err != nil {
			t.Fatal(err)
		}
	}
	setDisabled(true)
	t.Cleanup(func() { setDisabled(false) })
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, invite.Code), 400)
	f.assertCount(t, invite.ID, 0)
	setDisabled(false)
	result := inviteJSON[struct {
		Mode   string            `json:"response_mode"`
		Params map[string]string `json:"response_parameters"`
	}](t, userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, invite.Code), 200))
	code, err := f.store.ConsumeAuthCode(result.Params["code"], time.Now())
	if err != nil || result.Mode != "form_post" || result.Params["state"] != "original-state" || code.Nonce != "original-nonce" || code.CodeChallenge != pkceS256Challenge(testCodeVerifier) || code.BrowserSessionID == "" || code.RedirectURI != testClientRedirectURI {
		t.Fatal("activation lost the original form authorization")
	}
	f.assertCount(t, invite.ID, 1)
}

func TestRegistrationPolicyUsesCurrentModeAtSendAndLogin(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "open", 0)
	email := "changed-mode-" + randomDigits(10) + "@example.com"
	challenge := beginLoginAndGetChallenge(t, f.base, testClientID, testClientRedirectURI, "openid email")
	otp := requestVerificationCode(t, f.base, f.smtp, email, challenge)
	f.policy(t, "admin_only", 1)
	result := userJSON(t, "POST", f.base+"/login", "", map[string]string{"login_challenge": challenge, "identifier": email, "verification_code": otp}, 400)
	if !bytes.Contains(result, []byte("invalid verification code")) {
		t.Fatal("mode change exposed the registration state")
	}
	if _, found, err := f.store.UserByIdentifier(email); err != nil || found {
		t.Fatal("stale open mode created an account")
	}

	f.config.AutoRegistrationEnabled = true
	challenge = beginLoginAndGetChallenge(t, f.base, testClientID, testClientRedirectURI, "openid email")
	result = userJSON(t, "POST", f.base+"/login/codes", "", map[string]string{"login_challenge": challenge, "identifier": email}, 200)
	if !bytes.Contains(result, []byte("accepted")) || len(f.smtp.codes) != 0 {
		t.Fatal("database admin_only must suppress delivery and preserve the generic response")
	}
	f.config.AutoRegistrationEnabled = false
	f.policy(t, "open", 0)
	challenge = beginLoginAndGetChallenge(t, f.base, testClientID, testClientRedirectURI, "openid email")
	otp = requestVerificationCode(t, f.base, f.smtp, email, challenge)
	userJSON(t, "POST", f.base+"/login", "", map[string]string{"login_challenge": challenge, "identifier": email, "verification_code": otp}, 200)
	if _, found, err := f.store.UserByIdentifier(email); err != nil || !found {
		t.Fatal("database open mode did not create an account")
	}
}
