package push

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const oppoDefaultBaseURL = "https://api.push.oppomobile.com"

type cachedVendorToken struct {
	token     string
	expiresAt time.Time
}

// OPPOProvider delivers notifications directly to OPPO Push official REST API.
type OPPOProvider struct {
	client *http.Client
	clock  func() time.Time

	mu    sync.Mutex
	cache map[string]cachedVendorToken
}

func NewOPPOProvider(httpClient *http.Client, clock func() time.Time) *OPPOProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	if clock == nil {
		clock = time.Now
	}
	return &OPPOProvider{
		client: httpClient,
		clock:  clock,
		cache:  map[string]cachedVendorToken{},
	}
}

func (p *OPPOProvider) Channel() Channel { return ChannelOPPO }

func (p *OPPOProvider) Send(ctx context.Context, req ProviderSendRequest) ProviderResult {
	appKey := publicString(req.AppChannel.PublicConfig, "app_key")
	if appKey == "" {
		appKey = credString(req.Credentials, "app_key")
	}
	masterSecret := credString(req.Credentials, "master_secret")
	if appKey == "" || masterSecret == "" {
		return ProviderResult{
			ErrorCode:    "oppo_config_incomplete",
			ErrorSummary: "OPPO Push requires app_key and master_secret",
		}
	}

	baseURL := publicString(req.AppChannel.PublicConfig, "endpoint_override")
	if baseURL == "" {
		baseURL = oppoDefaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")

	res, tokenExpired := p.sendOnce(ctx, baseURL, appKey, masterSecret, req, false)
	if tokenExpired {
		res, _ = p.sendOnce(ctx, baseURL, appKey, masterSecret, req, true)
	}
	return res
}

func (p *OPPOProvider) sendOnce(ctx context.Context, baseURL, appKey, masterSecret string, req ProviderSendRequest, forceRefresh bool) (ProviderResult, bool) {
	token, err := p.getAuthToken(ctx, baseURL, appKey, masterSecret, forceRefresh)
	if err != nil {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "oppo_auth_failed",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}, false
	}

	now := p.clock().UTC()
	channelID := publicString(req.AppChannel.PublicConfig, "default_channel_id")
	if req.Template != nil && req.Template.ChannelID != "" {
		channelID = req.Template.ChannelID
	}

	notification := map[string]any{
		"title":        req.Message.Title,
		"sub_title":    req.Message.Subtitle,
		"content":      req.Message.Body,
		"off_line":     true,
		"off_line_ttl": remainingTTLSeconds(req.Message, now),
	}
	if channelID != "" {
		notification["channel_id"] = channelID
	}
	if req.Message.DeepLink != "" {
		notification["click_action_type"] = 5
		notification["click_action_url"] = req.Message.DeepLink
	}
	paramsMap := stringifyDataMap(req.Message.Data, req.Message.DeepLink)
	if len(paramsMap) > 0 {
		paramsJSON, _ := json.Marshal(paramsMap)
		notification["action_parameters"] = string(paramsJSON)
	}

	messageObj := map[string]any{
		"target_type":  2, // registration_id
		"target_value": req.Delivery.PushToken,
		"notification": notification,
	}
	messageJSON, _ := json.Marshal(messageObj)

	form := url.Values{}
	form.Set("message", string(messageJSON))

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/server/v1/message/notification/unicast", strings.NewReader(form.Encode()))
	if err != nil {
		return ProviderResult{ErrorCode: "oppo_request_failed", ErrorSummary: err.Error()}, false
	}
	httpReq.Header.Set("auth_token", token)
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "oppo_network_error",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}, false
	}
	defer resp.Body.Close()

	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 16384))
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return ProviderResult{
			Retryable:    true,
			RetryAfter:   parseRetryAfter(resp.Header.Get("Retry-After"), now),
			ErrorCode:    fmt.Sprintf("oppo_http_%d", resp.StatusCode),
			ErrorSummary: truncateSummary(string(rawBody), 200),
		}, false
	}

	var oppoResp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			MessageID string `json:"messageId"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawBody, &oppoResp); err != nil {
		return ProviderResult{
			ErrorCode:    "oppo_invalid_response",
			ErrorSummary: truncateSummary(string(rawBody), 200),
		}, false
	}

	if oppoResp.Code == 0 {
		return ProviderResult{ProviderMessageID: oppoResp.Data.MessageID}, false
	}
	// Auth token invalid/expired codes -> invalidate and retry once.
	if oppoResp.Code == 11 || oppoResp.Code == 12 {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    fmt.Sprintf("oppo_%d", oppoResp.Code),
			ErrorSummary: truncateSummary(oppoResp.Message, 200),
		}, true
	}
	// Invalid or unregistered registration_id.
	if oppoResp.Code == 10000 || oppoResp.Code == 10001 || strings.Contains(strings.ToLower(oppoResp.Message), "registration_id") {
		return ProviderResult{
			InvalidToken: true,
			ErrorCode:    fmt.Sprintf("oppo_%d", oppoResp.Code),
			ErrorSummary: truncateSummary(oppoResp.Message, 200),
		}, false
	}
	// Rate limit / server busy.
	if oppoResp.Code == 33 || oppoResp.Code == 34 || oppoResp.Code == -1 {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    fmt.Sprintf("oppo_%d", oppoResp.Code),
			ErrorSummary: truncateSummary(oppoResp.Message, 200),
		}, false
	}
	return ProviderResult{
		ErrorCode:    fmt.Sprintf("oppo_%d", oppoResp.Code),
		ErrorSummary: truncateSummary(oppoResp.Message, 200),
	}, false
}

func (p *OPPOProvider) getAuthToken(ctx context.Context, baseURL, appKey, masterSecret string, forceRefresh bool) (string, error) {
	now := p.clock().UTC()
	cacheKey := secretFingerprint(baseURL, appKey, masterSecret)

	if !forceRefresh {
		p.mu.Lock()
		if cached, ok := p.cache[cacheKey]; ok && now.Before(cached.expiresAt) {
			p.mu.Unlock()
			return cached.token, nil
		}
		p.mu.Unlock()
	}

	ts := strconv.FormatInt(now.UnixMilli(), 10)
	sum := sha256.Sum256([]byte(appKey + ts + masterSecret))
	sign := hex.EncodeToString(sum[:])

	form := url.Values{
		"app_key":   {appKey},
		"sign":      {sign},
		"timestamp": {ts},
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/server/v1/auth", strings.NewReader(form.Encode()))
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
		return "", fmt.Errorf("oppo auth returned %d: %s", resp.StatusCode, truncateSummary(string(raw), 160))
	}
	var authResp struct {
		Code    int    `json:"code"`
		Message string `json:"message"`
		Data    struct {
			AuthToken  string `json:"auth_token"`
			CreateTime int64  `json:"create_time"`
		} `json:"data"`
	}
	if err := json.Unmarshal(raw, &authResp); err != nil {
		return "", err
	}
	if authResp.Code != 0 || authResp.Data.AuthToken == "" {
		return "", errors.New("oppo auth rejected: " + authResp.Message)
	}

	// OPPO auth tokens are valid for 24h; cache for 22h for safe rotation.
	p.mu.Lock()
	p.cache[cacheKey] = cachedVendorToken{
		token:     authResp.Data.AuthToken,
		expiresAt: now.Add(22 * time.Hour),
	}
	p.mu.Unlock()
	return authResp.Data.AuthToken, nil
}
