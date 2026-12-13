package push

import (
	"bytes"
	"context"
	"encoding/json"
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
	honorDefaultAuthURL = "https://iam.developer.honor.com/auth/token"
	honorDefaultBaseURL = "https://push-api.cloud.honor.com"
)

// HonorProvider delivers notifications directly to Honor Push official REST API.
type HonorProvider struct {
	client *http.Client
	clock  func() time.Time

	mu    sync.Mutex
	cache map[string]cachedVendorToken
}

func NewHonorProvider(httpClient *http.Client, clock func() time.Time) *HonorProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	if clock == nil {
		clock = time.Now
	}
	return &HonorProvider{
		client: httpClient,
		clock:  clock,
		cache:  map[string]cachedVendorToken{},
	}
}

func (p *HonorProvider) Channel() Channel { return ChannelHonor }

func (p *HonorProvider) Send(ctx context.Context, req ProviderSendRequest) ProviderResult {
	appID := publicString(req.AppChannel.PublicConfig, "app_id")
	if appID == "" {
		appID = credString(req.Credentials, "app_id")
	}
	clientID := publicString(req.AppChannel.PublicConfig, "client_id")
	if clientID == "" {
		clientID = credString(req.Credentials, "client_id")
	}
	clientSecret := credString(req.Credentials, "client_secret")
	if appID == "" || clientID == "" || clientSecret == "" {
		return ProviderResult{
			ErrorCode:    "honor_config_incomplete",
			ErrorSummary: "Honor Push requires app_id, client_id, and client_secret",
		}
	}

	authURL := publicString(req.AppChannel.PublicConfig, "auth_url_override")
	if authURL == "" {
		authURL = honorDefaultAuthURL
	}
	baseURL := publicString(req.AppChannel.PublicConfig, "endpoint_override")
	if baseURL == "" {
		baseURL = honorDefaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")

	res, tokenExpired := p.sendOnce(ctx, authURL, baseURL, appID, clientID, clientSecret, req, false)
	if tokenExpired {
		res, _ = p.sendOnce(ctx, authURL, baseURL, appID, clientID, clientSecret, req, true)
	}
	return res
}

func (p *HonorProvider) sendOnce(ctx context.Context, authURL, baseURL, appID, clientID, clientSecret string, req ProviderSendRequest, forceRefresh bool) (ProviderResult, bool) {
	accessToken, err := p.getAccessToken(ctx, authURL, clientID, clientSecret, forceRefresh)
	if err != nil {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "honor_auth_failed",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}, false
	}

	now := p.clock().UTC()
	importance := "NORMAL"
	if req.Message.Priority == PriorityHigh {
		importance = "HIGH"
	}

	clickAction := map[string]any{"type": 3} // open app default
	if req.Message.DeepLink != "" {
		if strings.HasPrefix(req.Message.DeepLink, "http://") || strings.HasPrefix(req.Message.DeepLink, "https://") {
			clickAction = map[string]any{"type": 2, "url": req.Message.DeepLink}
		} else {
			clickAction = map[string]any{"type": 1, "intent": req.Message.DeepLink}
		}
	}

	notification := map[string]any{
		"title":       req.Message.Title,
		"body":        req.Message.Body,
		"clickAction": clickAction,
		"importance":  importance,
	}
	if req.Message.CollapseKey != "" {
		notification["tag"] = req.Message.CollapseKey
	}

	androidCfg := map[string]any{
		"ttl": fmt.Sprintf("%ds", remainingTTLSeconds(req.Message, now)),
	}
	if req.Message.CollapseKey != "" {
		androidCfg["biTag"] = req.Message.CollapseKey
	}
	if !req.Message.Silent {
		androidCfg["notification"] = notification
	}

	dataMap := stringifyDataMap(req.Message.Data, req.Message.DeepLink)
	dataJSON := ""
	if len(dataMap) > 0 {
		b, _ := json.Marshal(dataMap)
		dataJSON = string(b)
	}

	msgBody := map[string]any{
		"token":   []string{req.Delivery.PushToken},
		"android": androidCfg,
	}
	if dataJSON != "" {
		msgBody["data"] = dataJSON
	}

	payloadBytes, _ := json.Marshal(msgBody)
	endpoint := fmt.Sprintf("%s/api/v1/%s/sendMessage", baseURL, url.PathEscape(appID))
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payloadBytes))
	if err != nil {
		return ProviderResult{ErrorCode: "honor_request_failed", ErrorSummary: err.Error()}, false
	}
	httpReq.Header.Set("Authorization", "Bearer "+accessToken)
	httpReq.Header.Set("timestamp", fmt.Sprintf("%d", now.UnixMilli()))
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "honor_network_error",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}, false
	}
	defer resp.Body.Close()

	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 16384))
	if resp.StatusCode == http.StatusUnauthorized {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "honor_http_401",
			ErrorSummary: truncateSummary(string(rawBody), 200),
		}, true
	}
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return ProviderResult{
			Retryable:    true,
			RetryAfter:   parseRetryAfter(resp.Header.Get("Retry-After"), now),
			ErrorCode:    fmt.Sprintf("honor_http_%d", resp.StatusCode),
			ErrorSummary: truncateSummary(string(rawBody), 200),
		}, false
	}

	var honorResp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			SendResult    bool     `json:"sendResult"`
			RequestID     string   `json:"requestId"`
			FailTokens    []string `json:"failTokens"`
			IllegalTokens []string `json:"illegalTokens"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawBody, &honorResp); err != nil {
		return ProviderResult{
			ErrorCode:    "honor_invalid_response",
			ErrorSummary: truncateSummary(string(rawBody), 200),
		}, false
	}

	if honorResp.Code == 200 && len(honorResp.Data.IllegalTokens) == 0 && len(honorResp.Data.FailTokens) == 0 {
		return ProviderResult{ProviderMessageID: honorResp.Data.RequestID}, false
	}
	if honorResp.Code == 80200001 || honorResp.Code == 80200003 {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    fmt.Sprintf("honor_%d", honorResp.Code),
			ErrorSummary: truncateSummary(honorResp.Message, 200),
		}, true
	}
	if honorResp.Code == 80300007 || len(honorResp.Data.IllegalTokens) > 0 || len(honorResp.Data.FailTokens) > 0 {
		return ProviderResult{
			InvalidToken: true,
			ErrorCode:    fmt.Sprintf("honor_%d", honorResp.Code),
			ErrorSummary: truncateSummary(honorResp.Message, 200),
		}, false
	}
	if honorResp.Code == 80100003 || honorResp.Code == 80100004 || honorResp.Code >= 500 {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    fmt.Sprintf("honor_%d", honorResp.Code),
			ErrorSummary: truncateSummary(honorResp.Message, 200),
		}, false
	}
	return ProviderResult{
		ErrorCode:    fmt.Sprintf("honor_%d", honorResp.Code),
		ErrorSummary: truncateSummary(honorResp.Message, 200),
	}, false
}

func (p *HonorProvider) getAccessToken(ctx context.Context, authURL, clientID, clientSecret string, forceRefresh bool) (string, error) {
	now := p.clock().UTC()
	cacheKey := secretFingerprint(authURL, clientID, clientSecret)

	if !forceRefresh {
		p.mu.Lock()
		if cached, ok := p.cache[cacheKey]; ok && now.Before(cached.expiresAt) {
			p.mu.Unlock()
			return cached.token, nil
		}
		p.mu.Unlock()
	}

	form := url.Values{
		"grant_type":    {"client_credentials"},
		"client_id":     {clientID},
		"client_secret": {clientSecret},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, authURL, strings.NewReader(form.Encode()))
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
		return "", fmt.Errorf("honor oauth returned %d: %s", resp.StatusCode, truncateSummary(string(raw), 160))
	}
	var tokenResp struct {
		AccessToken string `json:"access_token"`
		ExpiresIn   int    `json:"expires_in"`
	}
	if err := json.Unmarshal(raw, &tokenResp); err != nil || tokenResp.AccessToken == "" {
		return "", errors.New("honor oauth response missing access_token")
	}
	ttl := time.Duration(tokenResp.ExpiresIn) * time.Second
	if ttl <= time.Minute {
		ttl = 5 * time.Minute
	} else {
		ttl -= time.Minute
	}

	p.mu.Lock()
	p.cache[cacheKey] = cachedVendorToken{
		token:     tokenResp.AccessToken,
		expiresAt: now.Add(ttl),
	}
	p.mu.Unlock()
	return tokenResp.AccessToken, nil
}
