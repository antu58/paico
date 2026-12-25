package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/platform/gateway/internal/config"
)

const (
	maxIdentityResponseBytes = 64 << 10
	maxAuthCacheEntries      = 10_000
)

var (
	errMissingAccessKey   = errors.New("missing access key")
	errAmbiguousAccessKey = errors.New("authorization and X-Access-Key contain different access keys")
	errInvalidAccessKey   = errors.New("invalid or expired access key")
)

type identityClient struct {
	baseURL          *url.URL
	userInfoURL      string
	introspectionURL string
	clientID         string
	clientSecret     string
	readyURL         string
	httpClient       *http.Client
	cacheTTL         time.Duration
	negativeCacheTTL time.Duration
	mu               sync.Mutex
	cache            map[string]authCacheEntry
	now              func() time.Time
}

type authCacheEntry struct {
	user      map[string]any
	err       error
	expiresAt time.Time
}

type identityError struct {
	StatusCode int
	Temporary  bool
	Message    string
}

func (e *identityError) Error() string { return e.Message }

func newIdentityClient(cfg config.IdentityConfig, security config.SecurityConfig) (*identityClient, error) {
	baseURL, err := url.Parse(cfg.BaseURL)
	if err != nil {
		return nil, err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.ForceAttemptHTTP2 = true
	policy, err := newUpstreamDialPolicy(security.BlockedUpstreamCIDRs, security.AllowedUpstreamCIDRs, security.AllowedUpstreamDNSSuffixes)
	if err != nil {
		return nil, err
	}
	if err := policy.requireAllowedAddressesForOrigins(security.PlaintextUpstreamOrigins); err != nil {
		return nil, err
	}
	transport.DialContext = policy.DialContext
	return &identityClient{
		baseURL:          baseURL,
		userInfoURL:      joinURLPath(baseURL, cfg.UserInfoPath),
		introspectionURL: joinURLPath(baseURL, cfg.IntrospectionPath),
		clientID:         cfg.ResourceServerClientID,
		clientSecret:     strings.TrimSpace(os.Getenv(cfg.ResourceServerClientSecretEnv)),
		readyURL:         joinURLPath(baseURL, cfg.ReadyPath),
		httpClient: &http.Client{
			Timeout:       cfg.Timeout.Value(),
			Transport:     transport,
			CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse },
		},
		cacheTTL:         cfg.CacheTTL.Value(),
		negativeCacheTTL: cfg.NegativeCacheTTL.Value(),
		cache:            make(map[string]authCacheEntry),
		now:              time.Now,
	}, nil
}

func (c *identityClient) Introspect(ctx context.Context, accessKey, resourceURI string) (map[string]any, error) {
	if c.clientID == "" || c.clientSecret == "" {
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "gateway resource-server credentials are unavailable"}
	}
	cacheKey := tokenCacheKey(accessKey + "\x00" + resourceURI)
	if claims, err, ok := c.cached(cacheKey); ok {
		return claims, err
	}
	form := url.Values{"token": {accessKey}, "token_type_hint": {"access_token"}}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, c.introspectionURL, strings.NewReader(form.Encode()))
	if err != nil {
		return nil, fmt.Errorf("create introspection request: %w", err)
	}
	request.SetBasicAuth(c.clientID, c.clientSecret)
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.Header.Set("Accept", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "identity service unavailable"}
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "gateway resource-server credentials were rejected"}
	}
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxIdentityResponseBytes))
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "identity service rejected introspection request"}
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxIdentityResponseBytes+1))
	if err != nil || len(body) > maxIdentityResponseBytes {
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "identity service returned oversized introspection response"}
	}
	var claims map[string]any
	if err := json.Unmarshal(body, &claims); err != nil {
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "identity service returned invalid introspection response"}
	}
	active, _ := claims["active"].(bool)
	subject, _ := claims["sub"].(string)
	if !active || strings.TrimSpace(subject) == "" || !claimAudienceContains(claims["aud"], resourceURI) {
		c.store(cacheKey, nil, errInvalidAccessKey, c.negativeCacheTTL)
		return nil, errInvalidAccessKey
	}
	ttl := c.cacheTTL
	if expires, ok := numericClaim(claims["exp"]); ok {
		remaining := time.Until(time.Unix(expires, 0))
		if remaining <= 0 {
			c.store(cacheKey, nil, errInvalidAccessKey, c.negativeCacheTTL)
			return nil, errInvalidAccessKey
		}
		if ttl == 0 || remaining < ttl {
			ttl = remaining
		}
	}
	claims = cloneClaims(claims)
	if claims["sid"] == nil && claims["browser_session_id"] == nil && claims["credential_type"] != "interactive" {
		c.store(cacheKey, claims, nil, ttl)
	}
	return cloneClaims(claims), nil
}

func (c *identityClient) ResourceServerCredentialsConfigured() bool {
	return strings.TrimSpace(c.clientID) != "" && len(strings.TrimSpace(c.clientSecret)) >= 16
}

func claimAudienceContains(raw any, expected string) bool {
	switch value := raw.(type) {
	case string:
		return value == expected
	case []any:
		return slices.ContainsFunc(value, func(candidate any) bool { text, ok := candidate.(string); return ok && text == expected })
	}
	return false
}

func numericClaim(raw any) (int64, bool) {
	switch value := raw.(type) {
	case float64:
		return int64(value), true
	case json.Number:
		result, err := value.Int64()
		return result, err == nil
	}
	return 0, false
}

func (c *identityClient) Authenticate(ctx context.Context, accessKey string) (map[string]any, error) {
	cacheKey := tokenCacheKey(accessKey)
	if user, err, ok := c.cached(cacheKey); ok {
		return user, err
	}

	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.userInfoURL, nil)
	if err != nil {
		return nil, fmt.Errorf("create identity request: %w", err)
	}
	request.Header.Set("Authorization", "Bearer "+accessKey)
	request.Header.Set("Accept", "application/json")
	response, err := c.httpClient.Do(request)
	if err != nil {
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "identity service unavailable"}
	}
	defer response.Body.Close()

	if response.StatusCode == http.StatusUnauthorized || response.StatusCode == http.StatusForbidden {
		c.store(cacheKey, nil, errInvalidAccessKey, c.negativeCacheTTL)
		return nil, errInvalidAccessKey
	}
	if response.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, maxIdentityResponseBytes))
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "identity service rejected authentication request"}
	}

	body, err := io.ReadAll(io.LimitReader(response.Body, maxIdentityResponseBytes+1))
	if err != nil || len(body) > maxIdentityResponseBytes {
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "identity service returned oversized user info"}
	}
	var user map[string]any
	if err := json.Unmarshal(body, &user); err != nil {
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "identity service returned invalid user info"}
	}
	subject, _ := user["sub"].(string)
	if strings.TrimSpace(subject) == "" {
		return nil, &identityError{StatusCode: http.StatusServiceUnavailable, Temporary: true, Message: "identity service returned user info without sub"}
	}
	user = cloneClaims(user)
	c.store(cacheKey, user, nil, c.cacheTTL)
	return cloneClaims(user), nil
}

func (c *identityClient) Ready(ctx context.Context) error {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, c.readyURL, nil)
	if err != nil {
		return err
	}
	response, err := c.httpClient.Do(request)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(response.Body, 4<<10))
	if response.StatusCode != http.StatusOK {
		return fmt.Errorf("identity ready endpoint returned %d", response.StatusCode)
	}
	return nil
}

func (c *identityClient) cached(key string) (map[string]any, error, bool) {
	now := c.now()
	c.mu.Lock()
	defer c.mu.Unlock()
	entry, ok := c.cache[key]
	if !ok {
		return nil, nil, false
	}
	if !now.Before(entry.expiresAt) {
		delete(c.cache, key)
		return nil, nil, false
	}
	return cloneClaims(entry.user), entry.err, true
}

func (c *identityClient) store(key string, user map[string]any, err error, ttl time.Duration) {
	if ttl <= 0 {
		return
	}
	c.mu.Lock()
	if len(c.cache) >= maxAuthCacheEntries {
		c.cleanupLocked(c.now())
		if len(c.cache) >= maxAuthCacheEntries {
			c.mu.Unlock()
			return
		}
	}
	c.cache[key] = authCacheEntry{user: cloneClaims(user), err: err, expiresAt: c.now().Add(ttl)}
	c.mu.Unlock()
}

func (c *identityClient) Cleanup() {
	c.mu.Lock()
	c.cleanupLocked(c.now())
	c.mu.Unlock()
}

func (c *identityClient) cleanupLocked(now time.Time) {
	for key, entry := range c.cache {
		if !now.Before(entry.expiresAt) {
			delete(c.cache, key)
		}
	}
}

func extractAccessKey(header http.Header) (string, error) {
	authorization := strings.TrimSpace(header.Get("Authorization"))
	var bearer string
	if authorization != "" {
		parts := strings.Fields(authorization)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			bearer = parts[1]
		}
	}
	xAccessKey := strings.TrimSpace(header.Get("X-Access-Key"))
	if parts := strings.Fields(xAccessKey); len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
		xAccessKey = parts[1]
	}
	if bearer != "" && xAccessKey != "" && bearer != xAccessKey {
		return "", errAmbiguousAccessKey
	}
	if bearer != "" {
		return bearer, nil
	}
	if xAccessKey != "" {
		return xAccessKey, nil
	}
	return "", errMissingAccessKey
}

func userHeaders(user map[string]any) http.Header {
	headers := make(http.Header)
	setStringClaimHeader(headers, "X-User-ID", user, "sub")
	setStringClaimHeader(headers, "X-User-Subject", user, "sub")
	setStringClaimHeader(headers, "X-User-Name", user, "name")
	setStringClaimHeader(headers, "X-User-Email", user, "email")
	setBoolClaimHeader(headers, "X-User-Email-Verified", user, "email_verified")
	setStringClaimHeader(headers, "X-User-Phone", user, "phone_number")
	setBoolClaimHeader(headers, "X-User-Phone-Verified", user, "phone_number_verified")
	setBoolClaimHeader(headers, "X-User-Is-Admin", user, "is_admin")
	encoded, err := json.Marshal(user)
	if err == nil {
		headers.Set("X-User-Info", base64.RawURLEncoding.EncodeToString(encoded))
	}
	headers.Set("X-Gateway-Authenticated", "true")
	return headers
}

func principalHeaders(claims map[string]any) http.Header {
	headers := make(http.Header)
	headers.Set("X-Gateway-Authenticated", "true")
	headers.Set("X-Gateway-Context-Version", "1")
	setStringClaimHeader(headers, "X-Gateway-Issuer", claims, "iss")
	// Compatibility metadata; credential expiry is not a browser session expiry.
	setStringClaimHeader(headers, "X-User-Issuer", claims, "iss")
	if expires, ok := numericClaim(claims["exp"]); ok {
		headers.Set("X-Gateway-Credential-Expires-At", time.Unix(expires, 0).UTC().Format(time.RFC3339))
		headers.Set("X-User-Token-Expires-At", time.Unix(expires, 0).UTC().Format(time.RFC3339))
	}

	headers.Set("X-Gateway-Principal-Type", "user")
	setStringClaimHeader(headers, "X-User-ID", claims, "sub")
	setStringClaimHeader(headers, "X-User-Subject", claims, "sub")
	setBoolClaimHeader(headers, "X-User-Is-Admin", claims, "is_admin")
	setStringClaimHeader(headers, "X-Gateway-Client-ID", claims, "client_id")
	switch kind := stringClaim(claims, "credential_type"); kind {
	case "interactive", "pat":
		headers.Set("X-Identity-Credential-Type", kind)
		if kind == "interactive" && !strings.ContainsAny(stringClaim(claims, "sid"), ", \t") {
			setStringClaimHeader(headers, "X-Identity-Session-ID", claims, "sid")
		}
	}
	return headers
}

func setStringClaimHeader(header http.Header, headerName string, claims map[string]any, claimName string) {
	if value, ok := claims[claimName].(string); ok && strings.TrimSpace(value) != "" && validHeaderValue(value) {
		header.Set(headerName, value)
	}
}

func setBoolClaimHeader(header http.Header, headerName string, claims map[string]any, claimName string) {
	if value, ok := claims[claimName].(bool); ok {
		header.Set(headerName, fmt.Sprintf("%t", value))
	}
}

func validHeaderValue(value string) bool {
	return !strings.ContainsAny(value, "\r\n")
}

func tokenCacheKey(token string) string {
	digest := sha256.Sum256([]byte(token))
	return hex.EncodeToString(digest[:])
}

func cloneClaims(claims map[string]any) map[string]any {
	if claims == nil {
		return nil
	}
	cloned := make(map[string]any, len(claims))
	for key, value := range claims {
		cloned[key] = value
	}
	return cloned
}

func joinURLPath(base *url.URL, path string) string {
	copyURL := *base
	copyURL.Path = strings.TrimRight(base.Path, "/") + "/" + strings.TrimLeft(path, "/")
	return copyURL.String()
}
