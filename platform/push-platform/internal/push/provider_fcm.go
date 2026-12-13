package push

import (
	"bytes"
	"context"
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	fcmDefaultBaseURL  = "https://fcm.googleapis.com"
	fcmDefaultTokenURI = "https://oauth2.googleapis.com/token"
	fcmScope           = "https://www.googleapis.com/auth/firebase.messaging"
)

type cachedOAuthToken struct {
	accessToken string
	expiresAt   time.Time
}

// FCMProvider delivers notifications directly to Google Firebase Cloud Messaging HTTP v1 API.
type FCMProvider struct {
	client *http.Client
	clock  func() time.Time

	mu    sync.Mutex
	cache map[string]cachedOAuthToken
}

func NewFCMProvider(httpClient *http.Client, clock func() time.Time) *FCMProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	if clock == nil {
		clock = time.Now
	}
	return &FCMProvider{
		client: httpClient,
		clock:  clock,
		cache:  map[string]cachedOAuthToken{},
	}
}

func (p *FCMProvider) Channel() Channel { return ChannelFCM }

type googleServiceAccount struct {
	ProjectID   string `json:"project_id"`
	ClientEmail string `json:"client_email"`
	PrivateKey  string `json:"private_key"`
	TokenURI    string `json:"token_uri"`
}

func (p *FCMProvider) Send(ctx context.Context, req ProviderSendRequest) ProviderResult {
	sa, err := parseGoogleServiceAccount(req.AppChannel.PublicConfig, req.Credentials)
	if err != nil {
		return ProviderResult{ErrorCode: "fcm_config_incomplete", ErrorSummary: err.Error()}
	}
	if sa.TokenURI == "" {
		sa.TokenURI = fcmDefaultTokenURI
	}
	if override := publicString(req.AppChannel.PublicConfig, "token_uri_override"); override != "" {
		sa.TokenURI = override
	}

	accessToken, err := p.getAccessToken(ctx, sa)
	if err != nil {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "fcm_oauth_failed",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}
	}

	baseURL := publicString(req.AppChannel.PublicConfig, "endpoint_override")
	if baseURL == "" {
		baseURL = fcmDefaultBaseURL
	}
	endpoint := fmt.Sprintf("%s/v1/projects/%s/messages:send", strings.TrimRight(baseURL, "/"), url.PathEscape(sa.ProjectID))

	now := p.clock().UTC()
	channelID := publicString(req.AppChannel.PublicConfig, "default_channel_id")
	if req.Template != nil && req.Template.ChannelID != "" {
		channelID = req.Template.ChannelID
	}

	androidPriority := "NORMAL"
	if req.Message.Priority == PriorityHigh {
		androidPriority = "HIGH"
	}
	androidCfg := map[string]any{
		"priority": androidPriority,
		"ttl":      fmt.Sprintf("%ds", remainingTTLSeconds(req.Message, now)),
	}
	if req.Message.CollapseKey != "" {
		androidCfg["collapse_key"] = req.Message.CollapseKey
	}
	if !req.Message.Silent && channelID != "" {
		androidCfg["notification"] = map[string]any{
			"channel_id": channelID,
		}
	}

	fcmMessage := map[string]any{
		"token":   req.Delivery.PushToken,
		"android": androidCfg,
	}
	if !req.Message.Silent && (req.Message.Title != "" || req.Message.Body != "") {
		fcmMessage["notification"] = map[string]any{
			"title": req.Message.Title,
			"body":  req.Message.Body,
		}
	}
	dataMap := stringifyDataMap(req.Message.Data, req.Message.DeepLink)
	if req.Message.TemplateCode != "" {
		dataMap["template_code"] = req.Message.TemplateCode
	}
	if len(dataMap) > 0 {
		fcmMessage["data"] = dataMap
	}

	payloadBytes, _ := json.Marshal(map[string]any{"message": fcmMessage})
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return ProviderResult{ErrorCode: "fcm_request_failed", ErrorSummary: err.Error()}
	}
	httpReq.Header.Set("Authorization", "Bearer "+accessToken)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "fcm_network_error",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}
	}
	defer resp.Body.Close()

	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 16384))
	if resp.StatusCode == http.StatusOK {
		var okResp struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(rawBody, &okResp)
		return ProviderResult{ProviderMessageID: okResp.Name}
	}

	var errResp struct {
		Error struct {
			Code    int    `json:"code"`
			Message string `json:"message"`
			Status  string `json:"status"`
			Details []struct {
				ErrorCode string `json:"errorCode"`
			} `json:"details"`
		} `json:"error"`
	}
	_ = json.Unmarshal(rawBody, &errResp)

	fcmCode := errResp.Error.Status
	for _, d := range errResp.Error.Details {
		if d.ErrorCode != "" {
			fcmCode = d.ErrorCode
			break
		}
	}
	if fcmCode == "" {
		fcmCode = fmt.Sprintf("HTTP_%d", resp.StatusCode)
	}
	summary := errResp.Error.Message
	if summary == "" {
		summary = string(rawBody)
	}

	upper := strings.ToUpper(fcmCode)
	switch {
	case upper == "UNREGISTERED" || resp.StatusCode == http.StatusNotFound ||
		(upper == "INVALID_ARGUMENT" && strings.Contains(strings.ToLower(summary), "registration token")):
		return ProviderResult{
			InvalidToken: true,
			ErrorCode:    "fcm_" + strings.ToLower(upper),
			ErrorSummary: truncateSummary(summary, 200),
		}
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 ||
		upper == "UNAVAILABLE" || upper == "INTERNAL" || upper == "QUOTA_EXCEEDED":
		return ProviderResult{
			Retryable:    true,
			RetryAfter:   parseRetryAfter(resp.Header.Get("Retry-After"), now),
			ErrorCode:    "fcm_" + strings.ToLower(upper),
			ErrorSummary: truncateSummary(summary, 200),
		}
	default:
		return ProviderResult{
			ErrorCode:    "fcm_" + strings.ToLower(upper),
			ErrorSummary: truncateSummary(summary, 200),
		}
	}
}

func parseGoogleServiceAccount(pub map[string]any, creds map[string]string) (googleServiceAccount, error) {
	var sa googleServiceAccount
	if rawJSON := credString(creds, "service_account_json"); rawJSON != "" {
		if err := json.Unmarshal([]byte(rawJSON), &sa); err != nil {
			return sa, fmt.Errorf("invalid FCM service_account_json: %w", err)
		}
	}
	if v := publicString(pub, "project_id"); v != "" {
		sa.ProjectID = v
	}
	if v := credString(creds, "client_email"); v != "" {
		sa.ClientEmail = v
	}
	if v := credString(creds, "private_key"); v != "" {
		sa.PrivateKey = v
	}
	if v := credString(creds, "token_uri"); v != "" {
		sa.TokenURI = v
	}
	if sa.ProjectID == "" || sa.ClientEmail == "" || sa.PrivateKey == "" {
		return sa, errors.New("FCM requires project_id and service_account_json (client_email, private_key)")
	}
	return sa, nil
}

func (p *FCMProvider) getAccessToken(ctx context.Context, sa googleServiceAccount) (string, error) {
	now := p.clock().UTC()
	cacheKey := secretFingerprint(sa.ProjectID, sa.ClientEmail, sa.TokenURI, sa.PrivateKey)

	p.mu.Lock()
	if cached, ok := p.cache[cacheKey]; ok && now.Before(cached.expiresAt) {
		p.mu.Unlock()
		return cached.accessToken, nil
	}
	p.mu.Unlock()

	rsaKey, err := parseRSAPrivateKey(sa.PrivateKey)
	if err != nil {
		return "", err
	}
	assertion, err := signRS256JWT(sa.ClientEmail, sa.TokenURI, fcmScope, rsaKey, now)
	if err != nil {
		return "", err
	}

	form := url.Values{
		"grant_type": {"urn:ietf:params:oauth:grant-type:jwt-bearer"},
		"assertion":  {assertion},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sa.TokenURI, strings.NewReader(form.Encode()))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16384))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("oauth token endpoint returned %d: %s", resp.StatusCode, truncateSummary(string(raw), 160))
	}
	var tokenResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &tokenResp); err != nil || tokenResp.AccessToken == "" {
		return "", errors.New("oauth token response missing access_token")
	}
	ttl := time.Duration(tokenResp.ExpiresIn) * time.Second
	if ttl <= 2*time.Minute {
		ttl = 5 * time.Minute
	} else {
		ttl -= 2 * time.Minute
	}
	p.mu.Lock()
	p.cache[cacheKey] = cachedOAuthToken{
		accessToken: tokenResp.AccessToken,
		expiresAt:   now.Add(ttl),
	}
	p.mu.Unlock()
	return tokenResp.AccessToken, nil
}

func parseRSAPrivateKey(pemText string) (*rsa.PrivateKey, error) {
	normalized := strings.ReplaceAll(pemText, `\n`, "\n")
	block, _ := pem.Decode([]byte(normalized))
	if block == nil {
		return nil, errors.New("invalid PEM block for FCM RSA private key")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		rsaKey, ok := key.(*rsa.PrivateKey)
		if !ok {
			return nil, errors.New("FCM private key is not RSA")
		}
		return rsaKey, nil
	}
	if rsaKey, err := x509.ParsePKCS1PrivateKey(block.Bytes); err == nil {
		return rsaKey, nil
	}
	return nil, errors.New("unable to parse FCM RSA private key")
}

func signRS256JWT(clientEmail, tokenURI, scope string, key *rsa.PrivateKey, now time.Time) (string, error) {
	headerBytes, _ := json.Marshal(map[string]any{"alg": "RS256", "typ": "JWT"})
	claimsBytes, _ := json.Marshal(map[string]any{
		"iss":   clientEmail,
		"scope": scope,
		"aud":   tokenURI,
		"iat":   now.Unix(),
		"exp":   now.Add(time.Hour).Unix(),
	})
	unsigned := base64.RawURLEncoding.EncodeToString(headerBytes) + "." + base64.RawURLEncoding.EncodeToString(claimsBytes)
	digest := sha256.Sum256([]byte(unsigned))
	sig, err := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign RS256: %w", err)
	}
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}
