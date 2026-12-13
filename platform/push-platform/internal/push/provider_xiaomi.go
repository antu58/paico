package push

import (
	"context"
	"encoding/json"
	"fmt"
	"hash/fnv"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	xiaomiChinaEndpoint  = "https://api.xmpush.xiaomi.com/v3/message/regid"
	xiaomiGlobalEndpoint = "https://api.xmpush.global.xiaomi.com/v3/message/regid"
)

var purePlaceholderPattern = regexp.MustCompile(`^\s*(\$\{[a-zA-Z0-9_.-]+\}|\{\{[a-zA-Z0-9_.-]+\}\})+\s*$`)

// XiaomiProvider delivers notifications directly to Xiaomi MiPush REST API,
// including native support for the 2026 Private Message channel template rules.
type XiaomiProvider struct {
	client *http.Client
	clock  func() time.Time
}

func NewXiaomiProvider(httpClient *http.Client, clock func() time.Time) *XiaomiProvider {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 15 * time.Second}
	}
	if clock == nil {
		clock = time.Now
	}
	return &XiaomiProvider{client: httpClient, clock: clock}
}

func (p *XiaomiProvider) Channel() Channel { return ChannelXiaomi }

// ValidateXiaomiPrivateMessage enforces Xiaomi 2026 private message constraints:
//   - title <= 50 runes and must not be purely placeholder variables
//   - body <= 128 runes
//   - template variables <= 9
func ValidateXiaomiPrivateMessage(title, body string, vars map[string]string) error {
	if utf8.RuneCountInString(title) > 50 {
		return fmt.Errorf("xiaomi private message title exceeds 50 characters (%d)", utf8.RuneCountInString(title))
	}
	if title != "" && purePlaceholderPattern.MatchString(title) {
		return fmt.Errorf("xiaomi private message title must not consist solely of variables")
	}
	if utf8.RuneCountInString(body) > 128 {
		return fmt.Errorf("xiaomi private message body exceeds 128 characters (%d)", utf8.RuneCountInString(body))
	}
	if len(vars) > 9 {
		return fmt.Errorf("xiaomi private message supports at most 9 template variables (got %d)", len(vars))
	}
	return nil
}

func (p *XiaomiProvider) Send(ctx context.Context, req ProviderSendRequest) ProviderResult {
	appSecret := credString(req.Credentials, "app_secret")
	pkgName := publicString(req.AppChannel.PublicConfig, "package_name")
	if appSecret == "" || pkgName == "" {
		return ProviderResult{
			ErrorCode:    "xiaomi_config_incomplete",
			ErrorSummary: "Xiaomi MiPush requires package_name and app_secret",
		}
	}

	endpoint := publicString(req.AppChannel.PublicConfig, "endpoint_override")
	if endpoint == "" {
		region := strings.ToLower(publicString(req.AppChannel.PublicConfig, "region"))
		if region == "global" || region == "overseas" {
			endpoint = xiaomiGlobalEndpoint
		} else {
			endpoint = xiaomiChinaEndpoint
		}
	}

	now := p.clock().UTC()
	channelID := publicString(req.AppChannel.PublicConfig, "default_channel_id")
	externalTemplateID := ""
	if req.Template != nil {
		if req.Template.ChannelID != "" {
			channelID = req.Template.ChannelID
		}
		if req.Template.ExternalTemplateID != "" {
			externalTemplateID = req.Template.ExternalTemplateID
		}
	}

	// Enforce 2026 Xiaomi private message rules when a private channel/template is used.
	if externalTemplateID != "" || len(req.Message.TemplateVars) > 0 {
		if err := ValidateXiaomiPrivateMessage(req.Message.Title, req.Message.Body, req.Message.TemplateVars); err != nil {
			return ProviderResult{
				ErrorCode:    "xiaomi_template_validation_failed",
				ErrorSummary: err.Error(),
			}
		}
	}

	form := url.Values{}
	form.Set("registration_id", req.Delivery.PushToken)
	form.Set("restricted_package_name", pkgName)
	form.Set("time_to_live", strconv.FormatInt(int64(remainingTTLSeconds(req.Message, now))*1000, 10))

	if req.Message.Silent {
		form.Set("pass_through", "1")
	} else {
		form.Set("pass_through", "0")
		form.Set("title", req.Message.Title)
		form.Set("description", req.Message.Body)
		form.Set("notify_type", "-1")
	}

	if req.Message.CollapseKey != "" {
		form.Set("notify_id", strconv.Itoa(stableNotifyID(req.Message.CollapseKey)))
	}
	if channelID != "" {
		form.Set("extra.channel_id", channelID)
	}
	if externalTemplateID != "" {
		form.Set("extra.template_id", externalTemplateID)
		if len(req.Message.TemplateVars) > 0 {
			varsJSON, _ := json.Marshal(req.Message.TemplateVars)
			form.Set("extra.template_params", string(varsJSON))
		}
	}
	if req.Message.DeepLink != "" {
		form.Set("extra.notify_effect", "2")
		form.Set("extra.intent_uri", req.Message.DeepLink)
		form.Set("extra.deep_link", req.Message.DeepLink)
	}
	payloadMap := stringifyDataMap(req.Message.Data, req.Message.DeepLink)
	if len(payloadMap) > 0 {
		payloadJSON, _ := json.Marshal(payloadMap)
		form.Set("payload", string(payloadJSON))
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return ProviderResult{ErrorCode: "xiaomi_request_failed", ErrorSummary: err.Error()}
	}
	httpReq.Header.Set("Authorization", "key="+appSecret)
	httpReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "xiaomi_network_error",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}
	}
	defer resp.Body.Close()

	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 16384))
	if resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500 {
		return ProviderResult{
			Retryable:    true,
			RetryAfter:   parseRetryAfter(resp.Header.Get("Retry-After"), now),
			ErrorCode:    fmt.Sprintf("xiaomi_http_%d", resp.StatusCode),
			ErrorSummary: truncateSummary(string(rawBody), 200),
		}
	}

	var miResp struct {
		Result      string `json:"result"`
		Code        int    `json:"code"`
		Reason      string `json:"reason"`
		Description string `json:"description"`
		Data        struct {
			ID string `json:"id"`
		} `json:"data"`
	}
	if err := json.Unmarshal(rawBody, &miResp); err != nil {
		return ProviderResult{
			Retryable:    resp.StatusCode >= 500,
			ErrorCode:    "xiaomi_invalid_response",
			ErrorSummary: truncateSummary(string(rawBody), 200),
		}
	}

	if strings.EqualFold(miResp.Result, "ok") && miResp.Code == 0 {
		return ProviderResult{ProviderMessageID: miResp.Data.ID}
	}

	reason := strings.TrimSpace(miResp.Reason)
	if reason == "" {
		reason = strings.TrimSpace(miResp.Description)
	}
	lowerReason := strings.ToLower(reason)

	// Xiaomi code 20301 = no valid targets (unregistered / invalid regid).
	if miResp.Code == 20301 ||
		strings.Contains(lowerReason, "invalidregid") ||
		strings.Contains(lowerReason, "notregistered") ||
		strings.Contains(lowerReason, "no valid target") {
		return ProviderResult{
			InvalidToken: true,
			ErrorCode:    fmt.Sprintf("xiaomi_%d", miResp.Code),
			ErrorSummary: truncateSummary(reason, 200),
		}
	}

	// Rate limit / transient server error codes.
	if miResp.Code == 20302 || miResp.Code == 10027 || miResp.Code >= 50000 {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    fmt.Sprintf("xiaomi_%d", miResp.Code),
			ErrorSummary: truncateSummary(reason, 200),
		}
	}

	return ProviderResult{
		ErrorCode:    fmt.Sprintf("xiaomi_%d", miResp.Code),
		ErrorSummary: truncateSummary(reason, 200),
	}
}

func stableNotifyID(collapseKey string) int {
	h := fnv.New32a()
	_, _ = h.Write([]byte(collapseKey))
	return int(h.Sum32() & 0x7fffffff)
}
