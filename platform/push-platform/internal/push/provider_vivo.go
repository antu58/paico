package push

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const vivoDefaultBaseURL = "https://api-push.vivo.com.cn"

// VivoProvider delivers notifications directly to vivo Push official REST API.
type VivoProvider struct {
	client *http.Client
	clock  func() time.Time

	mu    sync.Mutex
	cache map[string]cachedVendorToken
}

func NewVivoProvider(httpClient *http.Client, clock func() time.Time) *VivoProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	if clock == nil {
		clock = time.Now
	}
	return &VivoProvider{
		client: httpClient,
		clock:  clock,
		cache:  map[string]cachedVendorToken{},
	}
}

func (p *VivoProvider) Channel() Channel { return ChannelVivo }

func (p *VivoProvider) Send(ctx context.Context, req ProviderSendRequest) ProviderResult {
	appID := publicString(req.AppChannel.PublicConfig, "app_id")
	if appID == "" {
		appID = credString(req.Credentials, "app_id")
	}
	appKey := publicString(req.AppChannel.PublicConfig, "app_key")
	if appKey == "" {
		appKey = credString(req.Credentials, "app_key")
	}
	appSecret := credString(req.Credentials, "app_secret")
	if appID == "" || appKey == "" || appSecret == "" {
		return ProviderResult{
			ErrorCode:    "vivo_config_incomplete",
			ErrorSummary: "vivo Push requires app_id, app_key, and app_secret",
		}
	}

	baseURL := publicString(req.AppChannel.PublicConfig, "endpoint_override")
	if baseURL == "" {
		baseURL = vivoDefaultBaseURL
	}
	baseURL = strings.TrimRight(baseURL, "/")

	res, tokenExpired := p.sendOnce(ctx, baseURL, appID, appKey, appSecret, req, false)
	if tokenExpired {
		res, _ = p.sendOnce(ctx, baseURL, appID, appKey, appSecret, req, true)
	}
	return res
}

func (p *VivoProvider) sendOnce(ctx context.Context, baseURL, appID, appKey, appSecret string, req ProviderSendRequest, forceRefresh bool) (ProviderResult, bool) {
	token, err := p.getAuthToken(ctx, baseURL, appID, appKey, appSecret, forceRefresh)
	if err != nil {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "vivo_auth_failed",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}, false
	}

	now := p.clock().UTC()
	category := publicString(req.AppChannel.PublicConfig, "default_category")
	if category == "" {
		category = "IM"
	}
	if req.Template != nil && req.Template.ChannelID != "" {
		category = req.Template.ChannelID
	}

	payload := map[string]any{
		"regId":          req.Delivery.PushToken,
		"notifyType":     4,
		"title":          req.Message.Title,
		"content":        req.Message.Body,
		"timeToLive":     remainingTTLSeconds(req.Message, now),
		"skipType":       1,
		"classification": 1, // system/private message channel
		"category":       category,
		"requestId":      req.Delivery.DeliveryID,
	}
	if req.Message.DeepLink != "" {
		payload["skipType"] = 4
		payload["skipContent"] = req.Message.DeepLink
	}
	if req.Template != nil && req.Template.ExternalTemplateID != "" {
		payload["templateId"] = req.Template.ExternalTemplateID
		if len(req.Message.TemplateVars) > 0 {
			payload["templateParams"] = req.Message.TemplateVars
		}
	}
	extras := stringifyDataMap(req.Message.Data, req.Message.DeepLink)
	if len(extras) > 0 {
		payload["extra"] = extras
	}

	bodyBytes, _ := json.Marshal(payload)
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/message/send", bytes.NewReader(bodyBytes))
	if err != nil {
		return ProviderResult{ErrorCode: "vivo_request_failed", ErrorSummary: err.Error()}, false
	}
	httpReq.Header.Set("authToken", token)
	httpReq.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "vivo_network_error",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}, false
	}
	defer resp.Body.Close()

	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 16384))
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return ProviderResult{
			Retryable:    true,
			RetryAfter:   parseRetryAfter(resp.Header.Get("Retry-After"), now),
			ErrorCode:    fmt.Sprintf("vivo_http_%d", resp.StatusCode),
			ErrorSummary: truncateSummary(string(rawBody), 200),
		}, false
	}

	var vivoResp struct {
		Result int    `json:"result"`
		Desc   string `json:"desc"`
		TaskID string `json:"taskId"`
	}
	if err := json.Unmarshal(rawBody, &vivoResp); err != nil {
		return ProviderResult{
			ErrorCode:    "vivo_invalid_response",
			ErrorSummary: truncateSummary(string(rawBody), 200),
		}, false
	}

	if vivoResp.Result == 0 {
		return ProviderResult{ProviderMessageID: vivoResp.TaskID}, false
	}
	// Auth token invalid/expired.
	if vivoResp.Result == 10000 || vivoResp.Result == 10200 {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    fmt.Sprintf("vivo_%d", vivoResp.Result),
			ErrorSummary: truncateSummary(vivoResp.Desc, 200),
		}, true
	}
	// Invalid / expired / unregistered regId codes.
	if vivoResp.Result == 10302 || vivoResp.Result == 10303 || vivoResp.Result == 10304 {
		return ProviderResult{
			InvalidToken: true,
			ErrorCode:    fmt.Sprintf("vivo_%d", vivoResp.Result),
			ErrorSummary: truncateSummary(vivoResp.Desc, 200),
		}, false
	}
	// Rate limit / server busy.
	if vivoResp.Result == 10070 || vivoResp.Result == 10071 || vivoResp.Result == 10001 {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    fmt.Sprintf("vivo_%d", vivoResp.Result),
			ErrorSummary: truncateSummary(vivoResp.Desc, 200),
		}, false
	}
	return ProviderResult{
		ErrorCode:    fmt.Sprintf("vivo_%d", vivoResp.Result),
		ErrorSummary: truncateSummary(vivoResp.Desc, 200),
	}, false
}

func (p *VivoProvider) getAuthToken(ctx context.Context, baseURL, appID, appKey, appSecret string, forceRefresh bool) (string, error) {
	now := p.clock().UTC()
	cacheKey := secretFingerprint(baseURL, appID, appKey, appSecret)

	if !forceRefresh {
		p.mu.Lock()
		if cached, ok := p.cache[cacheKey]; ok && now.Before(cached.expiresAt) {
			p.mu.Unlock()
			return cached.token, nil
		}
		p.mu.Unlock()
	}

	ts := now.UnixMilli()
	rawSign := appID + appKey + strconv.FormatInt(ts, 10) + appSecret
	sum := md5.Sum([]byte(rawSign))
	sign := strings.ToLower(hex.EncodeToString(sum[:]))

	authBody, _ := json.Marshal(map[string]any{
		"appId":     appID,
		"appKey":    appKey,
		"timestamp": ts,
		"sign":      sign,
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/message/auth", bytes.NewReader(authBody))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := p.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()

	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 16384))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("vivo auth returned %d: %s", resp.StatusCode, truncateSummary(string(raw), 160))
	}
	var authResp struct {
		Result    int    `json:"result"`
		Desc      string `json:"desc"`
		AuthToken string `json:"authToken"`
	}
	if err := json.Unmarshal(raw, &authResp); err != nil {
		return "", err
	}
	if authResp.Result != 0 || authResp.AuthToken == "" {
		return "", errors.New("vivo auth rejected: " + authResp.Desc)
	}

	p.mu.Lock()
	p.cache[cacheKey] = cachedVendorToken{
		token:     authResp.AuthToken,
		expiresAt: now.Add(22 * time.Hour),
	}
	p.mu.Unlock()
	return authResp.AuthToken, nil
}
