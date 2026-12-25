package gateway

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"time"

	"github.com/antu58/paico/platform/gateway/internal/loginrecovery"
	"golang.org/x/net/publicsuffix"
)

// WebAccess is an optional, centralized OAuth client for static applications.
// API authorization still runs through the published service contract.
type webStateStore interface {
	WebGet(context.Context, string) (string, error)
	WebCreate(context.Context, string, string, time.Duration) (bool, error)
	WebReplace(context.Context, string, string, string, time.Duration) (bool, error)
}
type webAccessConfig struct {
	PublicOrigin     string             `json:"public_origin"`
	Issuer           string             `json:"issuer"`
	EncryptionKeyEnv string             `json:"encryption_key_env"`
	SessionSeconds   int                `json:"session_seconds"`
	Apps             []webApp           `json:"apps"`
	BrowserOrigins   []webBrowserOrigin `json:"browser_origins"`
}
type webBrowserOrigin struct {
	Origin      string   `json:"origin"`
	APIPrefixes []string `json:"api_prefixes"`
}
type webApp struct {
	ID          string   `json:"id"`
	FrontendURL string   `json:"frontend_url"`
	ClientID    string   `json:"client_id"`
	SecretEnv   string   `json:"client_secret_env"`
	Resource    string   `json:"resource"`
	Scope       string   `json:"scope"`
	APIPrefixes []string `json:"api_prefixes"`
	secret      string
	frontend    *url.URL
}
type webAccess struct {
	cfg      webAccessConfig
	apps     map[string]webApp
	store    webStateStore
	cipher   cipher.AEAD
	gateway  *Gateway
	recovery *loginrecovery.Manager
}
type webTransaction struct {
	Verifier string `json:"verifier"`
	Binding  string `json:"binding"`
	ReturnTo string `json:"return_to"`
	Created  int64  `json:"created"`
}
type webSession struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	TokenExpires int64  `json:"token_expires"`
	Expires      int64  `json:"expires"`
	CSRF         string `json:"csrf"`
	Subject      string `json:"subject"`
	DisplayName  string `json:"display_name,omitempty"`
}
type webToken struct {
	AccessToken  string `json:"access_token"`
	RefreshToken string `json:"refresh_token"`
	ExpiresIn    int64  `json:"expires_in"`
	TokenType    string `json:"token_type"`
	Error        string `json:"error"`
}

var errWebLogin = errors.New("web session requires login")
var errWebUnavailable = errors.New("web session service unavailable")
var webAppID = regexp.MustCompile(`^[a-z][a-z0-9-]{0,40}$`)

func newWebAccess(g *Gateway) (*webAccess, error) {
	filename := os.Getenv("GATEWAY_WEB_ACCESS_CONFIG")
	if filename == "" {
		return nil, nil
	}
	file, err := os.Open(filename)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	var cfg webAccessConfig
	decoder := json.NewDecoder(io.LimitReader(file, 65537))
	decoder.DisallowUnknownFields()
	if err = decoder.Decode(&cfg); err != nil {
		return nil, fmt.Errorf("invalid Web access configuration: %w", err)
	}
	if decoder.Decode(new(any)) != io.EOF {
		return nil, errors.New("unexpected data after Web access configuration")
	}
	origin, err := url.Parse(cfg.PublicOrigin)
	if err != nil || !webURL(origin, g.config.Environment == "production") || origin.Path != "" || origin.RawQuery != "" || origin.Fragment != "" {
		return nil, errors.New("Web public_origin must be an origin")
	}
	issuer, err := url.Parse(cfg.Issuer)
	if err != nil || !webURL(issuer, g.config.Environment == "production") || issuer.RawQuery != "" || issuer.Fragment != "" {
		return nil, errors.New("invalid Web issuer")
	}
	cfg.Issuer = strings.TrimRight(cfg.Issuer, "/")
	if cfg.SessionSeconds == 0 {
		cfg.SessionSeconds = 43200
	}
	if cfg.SessionSeconds < 60 || cfg.SessionSeconds > 86400 {
		return nil, errors.New("Web session_seconds must be 60..86400")
	}
	key, err := base64.StdEncoding.DecodeString(os.Getenv(cfg.EncryptionKeyEnv))
	if err != nil || len(key) != 32 {
		return nil, errors.New("Web encryption key must be 32 random bytes encoded as base64")
	}
	block, _ := aes.NewCipher(key)
	aead, _ := cipher.NewGCM(block)
	store, ok := g.limiter.(webStateStore)
	if !ok {
		return nil, errors.New("Web access requires a shared session store")
	}
	web := &webAccess{cfg: cfg, apps: map[string]webApp{}, store: store, cipher: aead, gateway: g, recovery: loginrecovery.New(store, key)}
	if len(cfg.Apps) == 0 || len(cfg.Apps) > 64 {
		return nil, errors.New("Web access requires 1..64 applications")
	}
	for _, app := range cfg.Apps {
		if !webAppID.MatchString(app.ID) || web.apps[app.ID].ID != "" {
			return nil, errors.New("invalid or duplicate Web application ID")
		}
		app.frontend, err = url.Parse(app.FrontendURL)
		if err != nil || !webURL(app.frontend, g.config.Environment == "production") || app.frontend.RawQuery != "" || app.frontend.Fragment != "" || !strings.HasSuffix(app.frontend.Path, "/") || !requestPathIsSafe(app.frontend.Path, app.frontend.RawPath) {
			return nil, errors.New("Web frontend_url must end in / and contain no query or fragment")
		}
		// A registered static frontend may use a separate same-site origin.
		// Cross-site deployments still need PKCE or a same-site API domain.
		if !sameWebSite(app.frontend, origin) {
			return nil, errors.New("Web cookie applications must be same-site with Gateway; cross-site origins use public PKCE clients")
		}
		app.secret = os.Getenv(app.SecretEnv)
		if len(app.secret) < 16 || app.ClientID == "" || app.Resource == "" || app.Scope == "" || len(app.APIPrefixes) == 0 {
			return nil, errors.New("incomplete Web OAuth application configuration")
		}
		for _, prefix := range app.APIPrefixes {
			if !validWebAPIPrefix(prefix) {
				return nil, errors.New("Web API prefixes must be canonical non-reserved paths ending in /")
			}
		}
		web.apps[app.ID] = app
	}
	for _, browser := range cfg.BrowserOrigins {
		u, err := url.Parse(browser.Origin)
		if err != nil || !webURL(u, g.config.Environment == "production") || u.Path != "" || u.RawQuery != "" || u.Fragment != "" || len(browser.APIPrefixes) == 0 {
			return nil, errors.New("invalid public browser origin")
		}
		for _, prefix := range browser.APIPrefixes {
			if !validWebAPIPrefix(prefix) {
				return nil, errors.New("invalid public browser API prefix")
			}
		}
	}
	return web, nil
}
func webURL(u *url.URL, production bool) bool {
	return u != nil && u.Host != "" && u.User == nil && (u.Scheme == "https" || (!production && u.Scheme == "http"))
}

func sameWebSite(a, b *url.URL) bool {
	if a == nil || b == nil || a.Scheme != b.Scheme {
		return false
	}
	x, y := strings.ToLower(a.Hostname()), strings.ToLower(b.Hostname())
	if x == y {
		return true
	}
	if net.ParseIP(x) != nil || net.ParseIP(y) != nil {
		return false
	}
	x, ex := publicsuffix.EffectiveTLDPlusOne(x)
	y, ey := publicsuffix.EffectiveTLDPlusOne(y)
	return ex == nil && ey == nil && x == y
}

func (wa *webAccess) allowedCookieOrigin(app webApp, origin string) bool {
	return origin == wa.cfg.PublicOrigin || origin == app.frontend.Scheme+"://"+app.frontend.Host
}

// CORS is app-specific and never authorizes an API operation or replaces CSRF.
func (wa *webAccess) cookieCORS(w http.ResponseWriter, r *http.Request, app webApp, action string) bool {
	origin := r.Header.Get("Origin")
	w.Header().Add("Vary", "Origin")
	if origin != "" && (len(r.Header.Values("Origin")) != 1 || !wa.allowedCookieOrigin(app, origin)) {
		writeJSONError(w, 403, "web_cors_rejected", "Web origin is not allowed", contextString(r.Context(), contextRequestID))
		return true
	}
	if origin != "" {
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Allow-Credentials", "true")
	}
	if r.Method != "OPTIONS" {
		return false
	}
	deny := func() bool {
		writeJSONError(w, 403, "web_cors_rejected", "Web origin, method or header is not allowed", contextString(r.Context(), contextRequestID))
		return true
	}
	if origin == "" {
		return deny()
	}
	method := r.Header.Get("Access-Control-Request-Method")
	if (action == "session" && method != "GET") || (action == "logout" && method != "POST") {
		return deny()
	}
	if strings.HasPrefix(action, "proxy/") {
		path := "/" + strings.TrimPrefix(action, "proxy/")
		allowed := false
		for _, prefix := range app.APIPrefixes {
			if strings.HasPrefix(path, prefix) {
				allowed = true
			}
		}
		route := wa.gateway.router.Load().match(r.Host, path)
		if !allowed || !requestPathIsSafe(path, "") || route == nil || route.config.ResourceURI != app.Resource {
			return deny()
		}
		operation, _ := route.matchOperation(method, path)
		if operation == nil {
			return deny()
		}
	} else if action != "session" && action != "logout" {
		return deny()
	}
	for _, header := range strings.Split(r.Header.Get("Access-Control-Request-Headers"), ",") {
		switch strings.ToLower(strings.TrimSpace(header)) {
		case "", "content-type", "accept", "x-csrf-token":
		default:
			return deny()
		}
	}
	w.Header().Set("Access-Control-Allow-Methods", method)
	w.Header().Set("Access-Control-Allow-Headers", "Content-Type, Accept, X-CSRF-Token")
	w.Header().Set("Access-Control-Max-Age", "300")
	w.WriteHeader(204)
	return true
}
func webRandom() string {
	b := make([]byte, 32)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return base64.RawURLEncoding.EncodeToString(b)
}
func webHash(value string) string {
	b := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(b[:])
}
func (wa *webAccess) seal(key string, value any) (string, error) {
	plain, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, wa.cipher.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(wa.cipher.Seal(nonce, nonce, plain, []byte(key))), nil
}
func (wa *webAccess) open(key, value string, out any) error {
	data, err := base64.RawURLEncoding.DecodeString(value)
	if err != nil || len(data) < wa.cipher.NonceSize() {
		return errWebUnavailable
	}
	n := wa.cipher.NonceSize()
	plain, err := wa.cipher.Open(nil, data[:n], data[n:], []byte(key))
	if err != nil {
		return errWebUnavailable
	}
	return json.Unmarshal(plain, out)
}
func (wa *webAccess) cookieName(app webApp) string {
	prefix := "gateway_web_"
	if strings.HasPrefix(wa.cfg.PublicOrigin, "https://") {
		prefix = "__Host-gateway_web_"
	}
	return prefix + app.ID
}
func (wa *webAccess) cookie(w http.ResponseWriter, name, value string, ttl time.Duration) {
	age := int(ttl.Seconds())
	if ttl <= 0 {
		age = -1
	}
	http.SetCookie(w, &http.Cookie{Name: name, Value: value, Path: "/", HttpOnly: true, Secure: strings.HasPrefix(wa.cfg.PublicOrigin, "https://"), SameSite: http.SameSiteLaxMode, MaxAge: age, Expires: time.Now().Add(ttl)})
}
func (wa *webAccess) callback(app webApp) string {
	return wa.cfg.PublicOrigin + "/_web/" + app.ID + "/callback"
}
func (wa *webAccess) returnURL(app webApp, value string) (string, error) {
	u, err := url.Parse(value)
	if err != nil {
		return "", err
	}
	u = app.frontend.ResolveReference(u)
	if u.Scheme != app.frontend.Scheme || u.Host != app.frontend.Host || u.User != nil || !strings.HasPrefix(u.Path, app.frontend.Path) || !requestPathIsSafe(u.Path, u.RawPath) {
		return "", errors.New("invalid application return URL")
	}
	if u.Query().Has("code") || u.Query().Has("state") || u.Query().Has("error") {
		return "", errors.New("OAuth parameters are not application routes")
	}
	return u.String(), nil
}
func (wa *webAccess) serve(w http.ResponseWriter, r *http.Request) bool {
	if !strings.HasPrefix(r.URL.Path, "/_web/") {
		return wa.publicBrowser(w, r)
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	fail := func(status int, code string) {
		writeJSONError(w, status, code, code, contextString(r.Context(), contextRequestID))
	}
	origin, _ := url.Parse(wa.cfg.PublicOrigin)
	if !strings.EqualFold(r.Host, origin.Host) || contextString(r.Context(), contextRequestScheme) != origin.Scheme {
		fail(400, "invalid_web_origin")
		return true
	}
	parts := strings.SplitN(strings.TrimPrefix(r.URL.Path, "/_web/"), "/", 2)
	if len(parts) != 2 {
		fail(404, "web_app_not_found")
		return true
	}
	app, ok := wa.apps[parts[0]]
	if !ok {
		fail(404, "web_app_not_found")
		return true
	}
	action := parts[1]
	if wa.cookieCORS(w, r, app, action) {
		return true
	}
	if r.Method == "GET" && action == "login" {
		wa.login(w, r, app)
		return true
	}
	if r.Method == "GET" && action == "callback" {
		wa.complete(w, r, app)
		return true
	}
	if action != "session" && action != "logout" && !strings.HasPrefix(action, "proxy/") {
		fail(404, "web_endpoint_not_found")
		return true
	}
	if (action == "session" && r.Method != "GET") || (action == "logout" && r.Method != "POST") {
		fail(405, "method_not_allowed")
		return true
	}
	session, key, raw, err := wa.session(r.Context(), r, app, action != "logout")
	if err != nil {
		if errors.Is(err, errWebLogin) {
			wa.cookie(w, wa.cookieName(app), "", -time.Second)
			fail(401, "web_login_required")
		} else {
			fail(503, "web_session_unavailable")
		}
		return true
	}
	unsafe := r.Method != "GET" && r.Method != "HEAD" && r.Method != "OPTIONS"
	if supplied := r.Header.Get("Origin"); (supplied != "" && !wa.allowedCookieOrigin(app, supplied)) || (unsafe && (!wa.allowedCookieOrigin(app, supplied) || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-CSRF-Token")), []byte(session.CSRF)) != 1)) {
		fail(403, "web_csrf_failed")
		return true
	}
	if action == "logout" {
		if err := wa.endBrowserSession(r, session); err != nil {
			fail(503, "web_logout_unavailable")
			return true
		}
		removed, err := wa.store.WebReplace(r.Context(), key, raw, "", time.Second)
		if err != nil || !removed {
			fail(503, "web_logout_unavailable")
			return true
		}
		wa.cookie(w, wa.cookieName(app), "", -time.Second)
		w.WriteHeader(204)
		return true
	}
	if action == "session" {
		claims, err := wa.gateway.identity.Introspect(r.Context(), session.AccessToken, app.Resource)
		if err != nil {
			if errors.Is(err, errInvalidAccessKey) {
				_, _ = wa.store.WebReplace(r.Context(), key, raw, "", time.Second)
				wa.cookie(w, wa.cookieName(app), "", -time.Second)
				fail(401, "web_login_required")
			} else {
				fail(503, "web_session_unavailable")
			}
			return true
		}
		if claims["iss"] != wa.cfg.Issuer || claims["sub"] != session.Subject {
			fail(503, "web_identity_context_invalid")
			return true
		}
		displayName := strings.TrimSpace(session.DisplayName)
		if displayName == "" {
			displayName = session.Subject
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{"protocol_version": 1, "subject": session.Subject, "display_name": displayName, "issuer": wa.cfg.Issuer, "session_expires_at": time.Unix(session.Expires, 0).UTC().Format(time.RFC3339), "csrf_token": session.CSRF})
		return true
	}
	path := "/" + strings.TrimPrefix(action, "proxy/")
	allowed := false
	for _, prefix := range app.APIPrefixes {
		if strings.HasPrefix(path, prefix) {
			allowed = true
		}
	}
	if !allowed || !requestPathIsSafe(path, "") {
		fail(403, "web_api_not_allowed")
		return true
	}
	route := wa.gateway.router.Load().match(r.Host, path)
	if route == nil || route.config.ResourceURI != app.Resource || len(route.operations) == 0 {
		fail(403, "web_api_contract_required")
		return true
	}
	if strings.EqualFold(r.Header.Get("Upgrade"), "websocket") && !wa.allowedCookieOrigin(app, r.Header.Get("Origin")) {
		fail(403, "web_csrf_failed")
		return true
	}
	clone := r.Clone(r.Context())
	clone.URL.Path = path
	clone.URL.RawPath = ""
	clone.RequestURI = clone.URL.RequestURI()
	clone.Header.Del("Cookie")
	clone.Header.Del("X-CSRF-Token")
	clone.Header.Del("X-Access-Key")
	clone.Header.Set("Authorization", "Bearer "+session.AccessToken)
	wa.gateway.serveRoute(w, clone, route, time.Now())
	return true
}
func (wa *webAccess) login(w http.ResponseWriter, r *http.Request, app webApp) {
	fail := func(status int, code string) {
		writeJSONError(w, status, code, code, contextString(r.Context(), contextRequestID))
	}
	if r.Header.Get("Sec-Fetch-Site") == "cross-site" {
		fail(403, "web_login_origin_rejected")
		return
	}
	target, err := wa.returnURL(app, r.URL.Query().Get("return_to"))
	if err != nil || len(target) > 4096 {
		fail(400, "invalid_return_to")
		return
	}
	wa.startLogin(w, r, app, target, 0)
}
func (wa *webAccess) startLogin(w http.ResponseWriter, r *http.Request, app webApp, target string, retried int64) {
	fail := func(status int, code string) {
		writeJSONError(w, status, code, code, contextString(r.Context(), contextRequestID))
	}
	state, binding := webRandom(), webRandom()
	tx := webTransaction{Verifier: webRandom(), Binding: webHash(binding), ReturnTo: target, Created: time.Now().Unix()}
	key := "tx:" + app.ID + ":" + webHash(state)
	raw, err := wa.seal(key, tx)
	if err != nil {
		fail(503, "web_login_unavailable")
		return
	}
	ok, err := wa.store.WebCreate(r.Context(), key, raw, 10*time.Minute)
	if err != nil || !ok {
		fail(503, "web_login_unavailable")
		return
	}
	if err := wa.recovery.Save(r.Context(), loginrecovery.Key("runtime:"+app.ID, state), binding, target, retried); err != nil {
		_, _ = wa.store.WebReplace(r.Context(), key, raw, "", time.Second)
		fail(503, "web_login_unavailable")
		return
	}
	wa.cookie(w, wa.cookieName(app)+"_tx_"+webHash(state)[:16], binding, loginrecovery.TTL)
	authorize, _ := url.Parse(wa.cfg.Issuer + "/oauth2/authorize")
	query := url.Values{"response_type": {"code"}, "client_id": {app.ClientID}, "redirect_uri": {wa.callback(app)}, "scope": {app.Scope}, "resource": {app.Resource}, "state": {state}, "code_challenge": {webHash(tx.Verifier)}, "code_challenge_method": {"S256"}}
	authorize.RawQuery = query.Encode()
	http.Redirect(w, r, authorize.String(), http.StatusSeeOther)
}
func (wa *webAccess) complete(w http.ResponseWriter, r *http.Request, app webApp) {
	fail := func(status int, code string) {
		if loginrecovery.WritePage(w, r, status, app.FrontendURL) {
			return
		}
		writeJSONError(w, status, code, code, contextString(r.Context(), contextRequestID))
	}
	query := r.URL.Query()
	state := query.Get("state")
	if len(state) != 43 || len(query["state"]) != 1 || len(query["code"]) > 1 {
		fail(400, "invalid_web_callback")
		return
	}
	key := "tx:" + app.ID + ":" + webHash(state)
	raw, err := wa.store.WebGet(r.Context(), key)
	if err != nil {
		fail(503, "web_login_unavailable")
		return
	}
	var tx webTransaction
	if raw != "" && wa.open(key, raw, &tx) != nil {
		fail(503, "web_login_unavailable")
		return
	}
	if raw == "" || tx.Created < time.Now().Add(-10*time.Minute).Unix() {
		binding, _ := r.Cookie(wa.cookieName(app) + "_tx_" + webHash(state)[:16])
		if binding == nil {
			fail(400, "web_transaction_expired")
			return
		}
		recovery, recoveryErr := wa.recovery.Recover(r.Context(), loginrecovery.Key("runtime:"+app.ID, state), binding.Value)
		if recoveryErr != nil {
			if errors.Is(recoveryErr, loginrecovery.ErrUnavailable) {
				fail(503, "web_login_unavailable")
			} else {
				fail(400, "web_transaction_expired")
			}
			return
		}
		target, targetErr := wa.returnURL(app, recovery.Target)
		if targetErr != nil {
			fail(400, "invalid_return_to")
			return
		}
		wa.cookie(w, binding.Name, "", -time.Second)
		// No old code is exchanged. A new state, PKCE verifier and binding are issued.
		wa.startLogin(w, r, app, target, time.Now().Unix())
		return
	}
	cookieName := wa.cookieName(app) + "_tx_" + webHash(state)[:16]
	cookie, err := r.Cookie(cookieName)
	if err != nil || subtle.ConstantTimeCompare([]byte(webHash(cookie.Value)), []byte(tx.Binding)) != 1 {
		fail(400, "web_callback_binding_failed")
		return
	}
	consumed, err := wa.store.WebReplace(r.Context(), key, raw, "", time.Second)
	if err != nil {
		fail(503, "web_login_unavailable")
		return
	}
	if !consumed {
		fail(400, "web_callback_replayed")
		return
	}
	wa.cookie(w, cookieName, "", -time.Second)
	wa.recovery.Forget(r.Context(), loginrecovery.Key("runtime:"+app.ID, state), cookie.Value)
	if query.Get("error") != "" || query.Get("code") == "" {
		fail(400, "web_authorization_failed")
		return
	}
	token, err := wa.token(r.Context(), app, url.Values{"grant_type": {"authorization_code"}, "code": {query.Get("code")}, "redirect_uri": {wa.callback(app)}, "code_verifier": {tx.Verifier}})
	if err != nil {
		fail(502, "web_token_exchange_failed")
		return
	}
	claims, err := wa.gateway.identity.Introspect(r.Context(), token.AccessToken, app.Resource)
	if err != nil || claims["iss"] != wa.cfg.Issuer || claims["principal_type"] != "user" {
		fail(502, "web_identity_context_invalid")
		return
	}
	subject, _ := claims["sub"].(string)
	if subject == "" {
		fail(502, "web_identity_context_invalid")
		return
	}
	displayName, _ := claims["name"].(string)
	displayName = strings.TrimSpace(displayName)
	if displayName == "" {
		displayName = subject
	}
	ttl := time.Duration(wa.cfg.SessionSeconds) * time.Second
	now := time.Now()
	session := webSession{AccessToken: token.AccessToken, RefreshToken: token.RefreshToken, TokenExpires: now.Unix() + token.ExpiresIn, Expires: now.Add(ttl).Unix(), CSRF: webRandom(), Subject: subject, DisplayName: displayName}
	id := webRandom()
	sessionKey := "session:" + app.ID + ":" + webHash(id)
	value, err := wa.seal(sessionKey, session)
	if err != nil {
		fail(503, "web_session_unavailable")
		return
	}
	ok, err := wa.store.WebCreate(r.Context(), sessionKey, value, ttl)
	if err != nil || !ok {
		fail(503, "web_session_unavailable")
		return
	}
	// Rotate this application's old session only; independent apps and transactions remain intact.
	if old, err := r.Cookie(wa.cookieName(app)); err == nil {
		oldKey := "session:" + app.ID + ":" + webHash(old.Value)
		if oldRaw, err := wa.store.WebGet(r.Context(), oldKey); err == nil && oldRaw != "" {
			_, _ = wa.store.WebReplace(r.Context(), oldKey, oldRaw, "", time.Second)
		}
	}
	wa.cookie(w, wa.cookieName(app), id, ttl)
	http.Redirect(w, r, tx.ReturnTo, http.StatusSeeOther)
}
func (wa *webAccess) token(ctx context.Context, app webApp, values url.Values) (webToken, error) {
	request, err := http.NewRequestWithContext(ctx, "POST", joinURLPath(wa.gateway.identity.baseURL, "/oauth2/token"), strings.NewReader(values.Encode()))
	if err != nil {
		return webToken{}, errWebUnavailable
	}
	request.SetBasicAuth(app.ClientID, app.secret)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := wa.gateway.identity.httpClient.Do(request)
	if err != nil {
		return webToken{}, errWebUnavailable
	}
	defer response.Body.Close()
	var token webToken
	err = json.NewDecoder(io.LimitReader(response.Body, 65536)).Decode(&token)
	if err == nil && response.StatusCode == 400 && token.Error == "invalid_grant" {
		return webToken{}, errWebLogin
	}
	if err != nil || response.StatusCode != 200 || token.AccessToken == "" || !strings.EqualFold(token.TokenType, "Bearer") || token.ExpiresIn <= 0 {
		return webToken{}, errWebUnavailable
	}
	return token, nil
}
func (wa *webAccess) session(ctx context.Context, r *http.Request, app webApp, refresh bool) (webSession, string, string, error) {
	cookie, err := r.Cookie(wa.cookieName(app))
	if err != nil || len(cookie.Value) != 43 {
		return webSession{}, "", "", errWebLogin
	}
	key := "session:" + app.ID + ":" + webHash(cookie.Value)
	deadline := time.Now().Add(3 * time.Second)
	for {
		raw, err := wa.store.WebGet(ctx, key)
		if err != nil {
			return webSession{}, key, "", errWebUnavailable
		}
		if raw == "" {
			return webSession{}, key, "", errWebLogin
		}
		var session webSession
		if wa.open(key, raw, &session) != nil {
			return session, key, raw, errWebUnavailable
		}
		if session.Expires <= time.Now().Unix() {
			_, _ = wa.store.WebReplace(ctx, key, raw, "", time.Second)
			return session, key, raw, errWebLogin
		}
		// Logout only needs the stored session and CSRF binding, never fresh OAuth tokens.
		if !refresh || session.TokenExpires > time.Now().Add(30*time.Second).Unix() {
			return session, key, raw, nil
		}
		if session.RefreshToken == "" {
			_, _ = wa.store.WebReplace(ctx, key, raw, "", time.Second)
			return session, key, raw, errWebLogin
		}
		lockKey := key + ":refresh"
		owner := webRandom()
		locked, err := wa.store.WebCreate(ctx, lockKey, owner, 30*time.Second)
		if err != nil {
			return session, key, raw, errWebUnavailable
		}
		if !locked {
			if time.Now().After(deadline) {
				return session, key, raw, errWebUnavailable
			}
			select {
			case <-ctx.Done():
				return session, key, raw, errWebUnavailable
			case <-time.After(50 * time.Millisecond):
				continue
			}
		}
		// Reread after obtaining the distributed lock; another worker may have refreshed.
		latest, err := wa.store.WebGet(ctx, key)
		if err != nil || latest != raw {
			_, _ = wa.store.WebReplace(ctx, lockKey, owner, "", time.Second)
			if err != nil {
				return session, key, raw, errWebUnavailable
			}
			continue
		}
		token, err := wa.token(ctx, app, url.Values{"grant_type": {"refresh_token"}, "refresh_token": {session.RefreshToken}})
		if err != nil {
			if errors.Is(err, errWebLogin) {
				_, _ = wa.store.WebReplace(ctx, key, raw, "", time.Second)
			}
			_, _ = wa.store.WebReplace(ctx, lockKey, owner, "", time.Second)
			return session, key, raw, err
		}
		claims, validationErr := wa.gateway.identity.Introspect(ctx, token.AccessToken, app.Resource)
		if validationErr != nil || claims["iss"] != wa.cfg.Issuer || claims["sub"] != session.Subject || claims["principal_type"] != "user" {
			_, _ = wa.store.WebReplace(ctx, lockKey, owner, "", time.Second)
			return session, key, raw, errWebUnavailable
		}
		if session.Expires <= time.Now().Unix() {
			_, _ = wa.store.WebReplace(ctx, key, raw, "", time.Second)
			_, _ = wa.store.WebReplace(ctx, lockKey, owner, "", time.Second)
			return session, key, raw, errWebLogin
		}
		session.AccessToken = token.AccessToken
		session.TokenExpires = time.Now().Unix() + token.ExpiresIn
		if token.RefreshToken != "" {
			session.RefreshToken = token.RefreshToken
		}
		next, err := wa.seal(key, session)
		if err != nil {
			_, _ = wa.store.WebReplace(ctx, lockKey, owner, "", time.Second)
			return session, key, raw, errWebUnavailable
		}
		replaced, err := wa.store.WebReplace(ctx, key, raw, next, time.Until(time.Unix(session.Expires, 0)))
		_, _ = wa.store.WebReplace(ctx, lockKey, owner, "", time.Second)
		if err != nil {
			return session, key, raw, errWebUnavailable
		}
		if !replaced {
			return session, key, raw, errWebLogin
		}
		return session, key, next, nil
	}
}

func validWebAPIPrefix(prefix string) bool {
	if prefix == "/" || !strings.HasPrefix(prefix, "/") || !strings.HasSuffix(prefix, "/") || !requestPathIsSafe(prefix, "") {
		return false
	}
	for _, reserved := range []string{"/_web/", "/__gateway/", "/oauth2/", "/.well-known/", "/login/", "/account/"} {
		if strings.HasPrefix(prefix, reserved) {
			return false
		}
	}
	return true
}

// Cross-origin static clients use bearer tokens and explicit CORS, never Gateway cookies.
func (wa *webAccess) publicBrowser(w http.ResponseWriter, r *http.Request) bool {
	origin := r.Header.Get("Origin")
	if origin == "" {
		return false
	}
	for _, browser := range wa.cfg.BrowserOrigins {
		if origin != browser.Origin {
			continue
		}
		allowed := false
		for _, prefix := range browser.APIPrefixes {
			if strings.HasPrefix(r.URL.Path, prefix) {
				allowed = true
			}
		}
		if !allowed {
			return false
		}
		w.Header().Add("Vary", "Origin")
		w.Header().Set("Access-Control-Allow-Origin", origin)
		w.Header().Set("Access-Control-Expose-Headers", "Accept-Ranges, Content-Range, X-Preview-Truncated, Content-Disposition")
		if r.Method != "OPTIONS" || r.Header.Get("Access-Control-Request-Method") == "" {
			return false
		}
		route := wa.gateway.router.Load().match(r.Host, r.URL.Path)
		if route == nil || route.config.ResourceURI == "" || len(route.operations) == 0 {
			http.Error(w, "unpublished API", 403)
			return true
		}
		method := r.Header.Get("Access-Control-Request-Method")
		operation, _ := route.matchOperation(method, r.URL.Path)
		if operation == nil {
			http.Error(w, "unpublished operation", 403)
			return true
		}
		for _, name := range strings.Split(r.Header.Get("Access-Control-Request-Headers"), ",") {
			switch strings.TrimSpace(strings.ToLower(name)) {
			case "", "authorization", "content-type", "accept", "range":
			default:
				http.Error(w, "header not allowed", 403)
				return true
			}
		}
		w.Header().Set("Access-Control-Allow-Methods", method)
		w.Header().Set("Access-Control-Allow-Headers", "Authorization, Content-Type, Accept, Range")
		w.Header().Set("Access-Control-Max-Age", "300")
		w.WriteHeader(http.StatusNoContent)
		return true
	}
	return false
}
