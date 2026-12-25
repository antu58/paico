package gateway

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/antu58/paico/platform/gateway/internal/config"
	"github.com/antu58/paico/platform/gateway/internal/sharedstate"
)

func TestWebAccessTransactionsSessionsAndAPIAuthorization(t *testing.T) {
	var logoutUnavailable atomic.Bool
	var refreshes atomic.Int32
	var exchanges atomic.Int32
	var userInfoCalls atomic.Int32
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		switch r.URL.Path {
		case "/api/logout":
			if logoutUnavailable.Load() {
				w.WriteHeader(503)
			} else {
				w.WriteHeader(200)
			}
		case "/oauth2/token":
			exchanges.Add(1)
			id, secret, ok := r.BasicAuth()
			if !ok || id != "web-demo" || secret != "web-client-test-secret" {
				t.Error("missing confidential client authentication")
				w.WriteHeader(401)
				return
			}
			if r.Form.Get("grant_type") == "refresh_token" {
				refreshes.Add(1)
				time.Sleep(100 * time.Millisecond)
			} else if r.Form.Get("code_verifier") == "" {
				t.Error("missing PKCE verifier")
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"access_token": "access-server-only", "refresh_token": "refresh-server-only", "token_type": "Bearer", "expires_in": 300})
		case "/oauth2/introspect":
			_ = json.NewEncoder(w).Encode(map[string]any{"active": true, "iss": "http://identity.test", "sub": "usr-1", "name": "Demo User", "principal_type": "user", "client_id": "web-demo", "aud": "http://orders.api.test/api", "scope": "openid profile demo.read", "exp": time.Now().Add(5 * time.Minute).Unix()})
		case "/oauth2/userinfo":
			userInfoCalls.Add(1)
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(404)
		}
	}))
	defer identity.Close()
	var calls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" || r.Header.Get("Cookie") != "" || r.Header.Get("X-CSRF-Token") != "" {
			t.Error("browser session or tokens leaked to backend")
		}
		if r.Header.Get("X-Gateway-Context-Version") != "1" || r.Header.Get("X-Gateway-Issuer") != "http://identity.test" {
			t.Error("trusted context missing")
		}
		if r.URL.Query().Get("preview") == "1" {
			w.Header().Set("Content-Disposition", "inline")
			switch r.Header.Get("Range") {
			case "":
				w.Header().Set("Content-Type", "text/plain")
				w.Header().Set("X-Preview-Truncated", "true")
				fmt.Fprint(w, "text")
			default:
				w.Header().Set("Content-Type", "video/mp4")
				http.ServeContent(w, r, "test.mp4", time.Time{}, strings.NewReader("abcd"))
			}
			return
		}
		calls.Add(1)
		w.WriteHeader(http.StatusUnauthorized) // A broken business service must not destroy the Web session.
	}))
	defer backend.Close()
	redis := miniredis.RunT(t)
	store, err := sharedstate.NewRedisLimiter(sharedstate.Config{Addr: redis.Addr(), KeyPrefix: "web-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	t.Setenv("WEB_TEST_KEY", base64.StdEncoding.EncodeToString(make([]byte, 32)))
	t.Setenv("WEB_TEST_SECRET", "web-client-test-secret")
	t.Setenv("WEB_TEST_RESOURCE_SECRET", "resource-server-test-secret")
	cfgFile := filepath.Join(t.TempDir(), "web.json")
	cfgJSON := `{"public_origin":"http://orders.api.test","issuer":"http://identity.test","encryption_key_env":"WEB_TEST_KEY","apps":[{"id":"demo","frontend_url":"http://orders.api.test/app/","client_id":"web-demo","client_secret_env":"WEB_TEST_SECRET","resource":"http://orders.api.test/api","scope":"openid profile demo.read","api_prefixes":["/api/demo/"]}],"browser_origins":[{"origin":"https://oss.example","api_prefixes":["/api/demo/"]}]}`
	if err := os.WriteFile(cfgFile, []byte(cfgJSON), 0600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GATEWAY_WEB_ACCESS_CONFIG", cfgFile)
	cfg := testConfig(identity.URL, backend.URL, config.AuthRequired)
	cfg.Identity.ResourceServerClientID = "resource"
	cfg.Identity.ResourceServerClientSecretEnv = "WEB_TEST_RESOURCE_SECRET"
	cfg.Security.Duplicate.MaxRequests = 100
	cfg.Security.RateLimit.Burst = 200
	cfg.SystemRoutes[0].ResourceURI = "http://orders.api.test/api"
	cfg.SystemRoutes[0].Operations = []config.OperationConfig{{Method: "GET", PathTemplate: "/api/demo/items", OperationID: "getItems", Security: config.OperationSecurityConfig{Alternatives: []config.SecurityAlternativeConfig{{Requirements: []config.SecurityRequirementConfig{{Scheme: "oauth", Type: "oauth2", Scopes: []string{"demo.read"}}}}}}}}
	gateway, err := New(cfg, store, nil)
	if err != nil {
		t.Fatal(err)
	}
	call := func(method, path string, cookies []*http.Cookie, csrf string) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, "http://orders.api.test"+path, nil)
		for _, cookie := range cookies {
			r.AddCookie(cookie)
		}
		if csrf != "" {
			r.Header.Set("Origin", "http://orders.api.test")
			r.Header.Set("X-CSRF-Token", csrf)
		}
		r.Header.Set("X-User-Subject", "forged")
		w := httptest.NewRecorder()
		gateway.ServeHTTP(w, r)
		return w
	}
	preflight := httptest.NewRequest("OPTIONS", "http://orders.api.test/api/demo/items", nil)
	preflight.Header.Set("Origin", "https://oss.example")
	preflight.Header.Set("Access-Control-Request-Method", "GET")
	preflight.Header.Set("Access-Control-Request-Headers", "authorization, Range")
	cors := httptest.NewRecorder()
	gateway.ServeHTTP(cors, preflight)
	if cors.Code != 204 || cors.Header().Get("Access-Control-Allow-Origin") != "https://oss.example" || cors.Header().Get("Access-Control-Allow-Credentials") != "" {
		t.Fatalf("public static origin preflight: %d %v", cors.Code, cors.Header())
	}
	if !strings.Contains(cors.Header().Get("Access-Control-Allow-Headers"), "Range") {
		t.Fatal("Range preflight rejected")
	}
	for _, tc := range []struct {
		requestRange string
		status       int
		contentRange string
	}{{"", 200, ""}, {"bytes=1-2", 206, "bytes 1-2/4"}, {"bytes=4-", 416, "bytes */4"}} {
		req := httptest.NewRequest("GET", "http://orders.api.test/api/demo/items?preview=1", nil)
		req.Header.Set("Origin", "https://oss.example")
		req.Header.Set("Authorization", "Bearer access-server-only")
		if tc.requestRange != "" {
			req.Header.Set("Range", tc.requestRange)
		}
		out := httptest.NewRecorder()
		gateway.ServeHTTP(out, req)
		h := out.Header()
		if out.Code != tc.status || h.Get("Content-Range") != tc.contentRange ||
			(tc.status == 200 && (h.Get("X-Preview-Truncated") != "true" || out.Body.String() != "text")) ||
			(tc.status == 206 && (h.Get("Accept-Ranges") != "bytes" || h.Get("Content-Type") != "video/mp4" || out.Body.String() != "bc")) {
			t.Fatalf("preview %s: %d %s", tc.requestRange, out.Code, out.Body.String())
		}
		for _, name := range []string{"Accept-Ranges", "Content-Range", "X-Preview-Truncated", "Content-Disposition"} {
			if !strings.Contains(h.Get("Access-Control-Expose-Headers"), name) {
				t.Errorf("browser cannot read %s", name)
			}
		}
	}
	preflight.Header.Set("Origin", "https://unregistered.example")
	cors = httptest.NewRecorder()
	gateway.ServeHTTP(cors, preflight)
	if cors.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unregistered browser origin was allowed")
	}
	// Expiring the grant must preserve navigation without accepting its code.
	target := "http://orders.api.test/app/deep?filter=active#details"
	expiredStart := call("GET", "/_web/demo/login?return_to="+url.QueryEscape(target), nil, "")
	oldAuthorize, _ := url.Parse(expiredStart.Header().Get("Location"))
	oldState := oldAuthorize.Query().Get("state")
	expiredPath := "/_web/demo/callback?code=expired-code&state=" + oldState
	redis.FastForward(11 * time.Minute)
	if out := call("GET", expiredPath, nil, ""); out.Code != 400 {
		t.Fatal("unbound expired callback was recovered")
	}
	wrongCookies := []*http.Cookie{{Name: expiredStart.Result().Cookies()[0].Name, Value: "wrong-browser"}}
	if out := call("GET", expiredPath, wrongCookies, ""); out.Code != 400 {
		t.Fatal("wrong browser recovered another tab's target")
	}
	before := exchanges.Load()
	recovered := call("GET", expiredPath, expiredStart.Result().Cookies(), "")
	if recovered.Code != 303 || exchanges.Load() != before {
		t.Fatalf("expired code must not be exchanged: %d %s", recovered.Code, recovered.Body.String())
	}
	nextAuthorize, _ := url.Parse(recovered.Header().Get("Location"))
	newState := nextAuthorize.Query().Get("state")
	if newState == oldState || nextAuthorize.Query().Get("code_challenge") == oldAuthorize.Query().Get("code_challenge") {
		t.Fatal("recovery reused an expired grant")
	}
	if out := call("GET", expiredPath, expiredStart.Result().Cookies(), ""); out.Code != 400 {
		t.Fatal("recovery record was reusable")
	}
	var nextCookies []*http.Cookie
	for _, cookie := range recovered.Result().Cookies() {
		if cookie.MaxAge > 0 {
			nextCookies = append(nextCookies, cookie)
		}
	}
	out := call("GET", "/_web/demo/callback?code=fresh-code&state="+newState, nextCookies, "")
	if out.Code != 303 || out.Header().Get("Location") != target {
		t.Fatalf("recovery lost path/query/hash: %d %s", out.Code, out.Header().Get("Location"))
	}
	if out := call("GET", "/_web/demo/callback?code=fresh-code&state="+newState, nextCookies, ""); out.Code != 400 {
		t.Fatal("completed callback replay restarted login")
	}
	// Repeated state loss within a minute must terminate, not create a redirect loop.
	loopStart := call("GET", "/_web/demo/login", nil, "")
	loopAuthorize, _ := url.Parse(loopStart.Header().Get("Location"))
	redis.FastForward(11 * time.Minute)
	loopRecovery := call("GET", "/_web/demo/callback?code=expired&state="+loopAuthorize.Query().Get("state"), loopStart.Result().Cookies(), "")
	loopNext, _ := url.Parse(loopRecovery.Header().Get("Location"))
	var loopCookies []*http.Cookie
	for _, cookie := range loopRecovery.Result().Cookies() {
		if cookie.MaxAge > 0 {
			loopCookies = append(loopCookies, cookie)
		}
	}
	redis.FastForward(11 * time.Minute)
	if out := call("GET", "/_web/demo/callback?code=expired-again&state="+loopNext.Query().Get("state"), loopCookies, ""); out.Code != 400 {
		t.Fatal("repeated recovery did not stop")
	}
	// Browser errors have a safe application link; API clients keep the error contract.
	browserRequest := httptest.NewRequest("GET", "http://orders.api.test"+expiredPath, nil)
	browserRequest.Header.Set("Accept", "text/html")
	browserError := httptest.NewRecorder()
	gateway.ServeHTTP(browserError, browserRequest)
	if browserError.Code != 400 || !strings.Contains(browserError.Body.String(), `href="http://orders.api.test/app/"`) || strings.Contains(browserError.Body.String(), "expired-code") {
		t.Fatal("browser callback lacks safe recovery navigation")
	}

	var sessionCookie *http.Cookie
	type pendingLogin struct {
		target, state string
		cookies       []*http.Cookie
	}
	var pending []pendingLogin
	for i := range 2 {
		target := fmt.Sprintf("http://orders.api.test/app/?tab=%d#details", i)
		start := call("GET", "/_web/demo/login?return_to="+url.QueryEscape(target), nil, "")
		if start.Code != 303 {
			t.Fatalf("login: %d %s", start.Code, start.Body.String())
		}
		authorize, _ := url.Parse(start.Header().Get("Location"))
		state := authorize.Query().Get("state")
		if authorize.Query().Get("code_challenge_method") != "S256" {
			t.Fatal("PKCE missing")
		}
		pending = append(pending, pendingLogin{target, state, start.Result().Cookies()})
	}
	if pending[0].cookies[0].Name == pending[1].cookies[0].Name {
		t.Fatal("concurrent transactions overwrite their browser bindings")
	}
	for _, transaction := range pending {
		target, state := transaction.target, transaction.state
		callback := call("GET", "/_web/demo/callback?code=one-use&state="+state, transaction.cookies, "")
		if callback.Code != 303 || callback.Header().Get("Location") != target {
			t.Fatalf("callback: %d %s", callback.Code, callback.Body.String())
		}
		for _, cookie := range callback.Result().Cookies() {
			if cookie.Name == "gateway_web_demo" {
				sessionCookie = cookie
			}
		}
		replay := call("GET", "/_web/demo/callback?code=one-use&state="+state, transaction.cookies, "")
		if replay.Code != 400 {
			t.Fatalf("replayed callback: %d", replay.Code)
		}
	}
	if sessionCookie == nil || !sessionCookie.HttpOnly || sessionCookie.SameSite != http.SameSiteLaxMode {
		t.Fatal("session cookie attributes invalid")
	}
	cookies := []*http.Cookie{sessionCookie}
	status := call("GET", "/_web/demo/session", cookies, "")
	if status.Code != 200 {
		t.Fatalf("session: %d %s", status.Code, status.Body.String())
	}
	if strings.Contains(status.Body.String(), "server-only") {
		t.Fatal("tokens leaked to browser")
	}
	var payload map[string]any
	_ = json.Unmarshal(status.Body.Bytes(), &payload)
	csrf := payload["csrf_token"].(string)
	if payload["subject"] != "usr-1" || payload["display_name"] != "Demo User" {
		t.Fatalf("session identity = %#v", payload)
	}
	if userInfoCalls.Load() != 0 {
		t.Fatal("business-resource access token was sent to OIDC userinfo")
	}
	if out := call("POST", "/_web/demo/logout", cookies, ""); out.Code != 403 {
		t.Fatalf("logout without CSRF: %d", out.Code)
	}
	gateway.guard.maxConcurrent = 1 // One logical proxy request must use one admission slot.
	if out := call("GET", "/_web/demo/proxy/api/demo/items", cookies, ""); out.Code != 401 || calls.Load() != 1 {
		t.Fatalf("business authorization: %d %s", out.Code, out.Body.String())
	}
	gateway.guard.maxConcurrent = 100
	if out := call("GET", "/_web/demo/session", cookies, ""); out.Code != 200 {
		t.Fatal("business 401 destroyed session")
	}
	if out := call("GET", "/_web/demo/proxy/oauth2/token", cookies, ""); out.Code != 403 {
		t.Fatal("arbitrary proxy target allowed")
	}
	if out := call("GET", "/_web/demo/login?return_to=https://attacker.test/", nil, ""); out.Code != 400 {
		t.Fatal("open redirect allowed")
	}
	wa := gateway.webAccess
	key := "session:demo:" + webHash(sessionCookie.Value)
	raw, _ := store.WebGet(context.Background(), key)
	var sess webSession
	_ = wa.open(key, raw, &sess)
	sess.TokenExpires = time.Now().Add(-time.Second).Unix()
	expired, _ := wa.seal(key, sess)
	_, _ = store.WebReplace(context.Background(), key, raw, expired, time.Hour)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			out := call("GET", "/_web/demo/session", cookies, "")
			if out.Code != 200 {
				t.Errorf("concurrent refresh: %d %s", out.Code, out.Body.String())
			}
		})
	}
	wg.Wait()
	if refreshes.Load() != 1 {
		t.Fatalf("rotating refresh token used %d times", refreshes.Load())
	}
	// Global logout cannot claim success while its authority is unavailable.
	raw, _ = store.WebGet(context.Background(), key)
	_ = wa.open(key, raw, &sess)
	sess.TokenExpires = time.Now().Add(-time.Second).Unix()
	expired, _ = wa.seal(key, sess)
	_, _ = store.WebReplace(context.Background(), key, raw, expired, time.Hour)
	logoutUnavailable.Store(true)
	if out := call("POST", "/_web/demo/logout", cookies, csrf); out.Code != 503 {
		t.Fatal("global logout reported success during Identity outage")
	}
	logoutUnavailable.Store(false)
	if out := call("POST", "/_web/demo/logout", cookies, csrf); out.Code != 204 {
		t.Fatalf("logout: %d", out.Code)
	}
	if out := call("GET", "/_web/demo/session", cookies, ""); out.Code != 401 {
		t.Fatal("logout did not invalidate session")
	}
}

func TestPrincipalContextIncludesVersionIssuerAndOptionalCredentialExpiry(t *testing.T) {
	h := principalHeaders(map[string]any{"iss": "https://identity.example", "sub": "usr-1", "principal_type": "user", "exp": json.Number("4102444800")})
	if h.Get("X-Gateway-Context-Version") != "1" || h.Get("X-User-Issuer") != "https://identity.example" || h.Get("X-User-Token-Expires-At") != "2100-01-01T00:00:00Z" {
		t.Fatalf("incomplete context: %v", h)
	}
	h = principalHeaders(map[string]any{"iss": "https://identity.example", "sub": "usr-1", "principal_type": "user"})
	if h.Get("X-Gateway-Credential-Expires-At") != "" {
		t.Fatal("fabricated expiry metadata")
	}
}
