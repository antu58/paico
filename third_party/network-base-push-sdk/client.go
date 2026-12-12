package pushsdk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"time"
)

// APIError represents an HTTP error returned by push-service.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
}

func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("push-platform api error (%d %s): %s", e.StatusCode, e.Code, e.Message)
	}
	return fmt.Sprintf("push-platform api error (%d): %s", e.StatusCode, e.Message)
}

// SendRequest describes a notification dispatch request sent by a business backend.
type SendRequest struct {
	AppID                     string            `json:"app_id"`
	IdempotencyKey            string            `json:"idempotency_key,omitempty"`
	UserIDs                   []string          `json:"user_ids,omitempty"`
	DeviceIDs                 []string          `json:"device_ids,omitempty"`
	Title                     string            `json:"title,omitempty"`
	Subtitle                  string            `json:"subtitle,omitempty"`
	Body                      string            `json:"body,omitempty"`
	TemplateCode              string            `json:"template_code,omitempty"`
	TemplateVars              map[string]string `json:"template_vars,omitempty"`
	DeepLink                  string            `json:"deep_link,omitempty"`
	Data                      map[string]any    `json:"data,omitempty"`
	CollapseKey               string            `json:"collapse_key,omitempty"`
	Badge                     *int              `json:"badge,omitempty"`
	Silent                    bool              `json:"silent,omitempty"`
	Priority                  string            `json:"priority,omitempty"`
	TTLSeconds                int               `json:"ttl_seconds,omitempty"`
	SuppressIfActivePlatforms []string          `json:"suppress_if_active_platforms,omitempty"`
	SuppressWindowSeconds     int               `json:"suppress_window_seconds,omitempty"`
}

type Message struct {
	MessageID                 string            `json:"message_id"`
	AppID                     string            `json:"app_id"`
	IdempotencyKey            string            `json:"idempotency_key,omitempty"`
	TargetUserIDs             []string          `json:"target_user_ids,omitempty"`
	TargetDeviceIDs           []string          `json:"target_device_ids,omitempty"`
	Title                     string            `json:"title,omitempty"`
	Subtitle                  string            `json:"subtitle,omitempty"`
	Body                      string            `json:"body,omitempty"`
	TemplateCode              string            `json:"template_code,omitempty"`
	TemplateVars              map[string]string `json:"template_vars,omitempty"`
	DeepLink                  string            `json:"deep_link,omitempty"`
	Data                      map[string]any    `json:"data,omitempty"`
	CollapseKey               string            `json:"collapse_key,omitempty"`
	Badge                     *int              `json:"badge,omitempty"`
	Silent                    bool              `json:"silent"`
	Priority                  string            `json:"priority"`
	TTLSeconds                int               `json:"ttl_seconds"`
	ExpiresAt                 time.Time         `json:"expires_at"`
	SuppressIfActivePlatforms []string          `json:"suppress_if_active_platforms,omitempty"`
	SuppressWindowSeconds     int               `json:"suppress_window_seconds"`
	CreatedAt                 time.Time         `json:"created_at"`
}

type DeliverySummary struct {
	Total      int `json:"total"`
	Queued     int `json:"queued"`
	Sending    int `json:"sending"`
	Sent       int `json:"sent"`
	Suppressed int `json:"suppressed"`
	Failed     int `json:"failed"`
	Expired    int `json:"expired"`
}

type Delivery struct {
	DeliveryID        string     `json:"delivery_id"`
	MessageID         string     `json:"message_id"`
	AppID             string     `json:"app_id"`
	UserID            string     `json:"user_id"`
	DeviceID          string     `json:"device_id"`
	Platform          string     `json:"platform"`
	Vendor            string     `json:"vendor"`
	Channel           string     `json:"channel"`
	Sandbox           bool       `json:"sandbox"`
	Status            string     `json:"status"`
	Attempt           int        `json:"attempt"`
	MaxAttempts       int        `json:"max_attempts"`
	NextRetryAt       time.Time  `json:"next_retry_at"`
	ProviderMessageID string     `json:"provider_message_id,omitempty"`
	ErrorCode         string     `json:"error_code,omitempty"`
	ErrorSummary      string     `json:"error_summary,omitempty"`
	SuppressedReason  string     `json:"suppressed_reason,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	UpdatedAt         time.Time  `json:"updated_at"`
	SentAt            *time.Time `json:"sent_at,omitempty"`
}

type MessageResponse struct {
	Message    Message         `json:"message"`
	Summary    DeliverySummary `json:"summary"`
	Deliveries []Delivery      `json:"deliveries"`
}

// Option customizes a Client.
type Option func(*Client)

type k8sTokenCache struct {
	mu       sync.Mutex
	path     string
	token    string
	modTime  time.Time
	loadedAt time.Time
	reload   time.Duration
}

func (k *k8sTokenCache) read() (string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()

	info, err := os.Stat(k.path)
	if err != nil {
		return "", fmt.Errorf("stat k8s projected token %q: %w", k.path, err)
	}
	if k.token != "" && info.ModTime().Equal(k.modTime) && time.Since(k.loadedAt) < k.reload {
		return k.token, nil
	}
	raw, err := os.ReadFile(k.path)
	if err != nil {
		return "", fmt.Errorf("read k8s projected token %q: %w", k.path, err)
	}
	tok := strings.TrimSpace(string(raw))
	if tok == "" {
		return "", errors.New("k8s projected token file is empty")
	}
	k.token = tok
	k.modTime = info.ModTime()
	k.loadedAt = time.Now()
	return tok, nil
}

// Client calls push-platform backend messaging APIs.
type Client struct {
	baseURL      string
	defaultAppID string
	httpClient   *http.Client
	appKey       string
	bearerToken  string
	k8sToken     *k8sTokenCache
}

// NewClient constructs a push-platform server SDK client.
func NewClient(baseURL string, opts ...Option) (*Client, error) {
	trimmed := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if trimmed == "" {
		return nil, errors.New("baseURL is required")
	}
	c := &Client{
		baseURL:    trimmed,
		httpClient: &http.Client{Timeout: 10 * time.Second},
	}
	for _, opt := range opts {
		if opt != nil {
			opt(c)
		}
	}
	return c, nil
}

func WithHTTPClient(hc *http.Client) Option {
	return func(c *Client) {
		if hc != nil {
			c.httpClient = hc
		}
	}
}

func WithDefaultAppID(appID string) Option {
	return func(c *Client) {
		c.defaultAppID = strings.TrimSpace(appID)
	}
}

// WithAppKey authenticates using the per-app X-Push-App-Key header.
func WithAppKey(appKey string) Option {
	return func(c *Client) {
		c.appKey = strings.TrimSpace(appKey)
	}
}

// WithBearerToken authenticates using a static internal service Bearer token.
func WithBearerToken(token string) Option {
	return func(c *Client) {
		c.bearerToken = strings.TrimSpace(token)
	}
}

// WithKubernetesTokenFile authenticates using a Kubernetes Projected ServiceAccount
// token file with automatic hot-reload whenever kubelet rotates the mounted file.
func WithKubernetesTokenFile(path string) Option {
	return func(c *Client) {
		c.k8sToken = &k8sTokenCache{
			path:   strings.TrimSpace(path),
			reload: 30 * time.Second,
		}
	}
}

// Send enqueues a push notification for target users or devices.
func (c *Client) Send(ctx context.Context, req SendRequest) (MessageResponse, error) {
	if strings.TrimSpace(req.AppID) == "" {
		req.AppID = c.defaultAppID
	}
	if strings.TrimSpace(req.AppID) == "" {
		return MessageResponse{}, errors.New("app_id is required")
	}
	bodyBytes, err := json.Marshal(req)
	if err != nil {
		return MessageResponse{}, err
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+"/v1/messages", bytes.NewReader(bodyBytes))
	if err != nil {
		return MessageResponse{}, err
	}
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("Accept", "application/json")
	if req.IdempotencyKey != "" {
		httpReq.Header.Set("Idempotency-Key", req.IdempotencyKey)
	}
	if err := c.applyAuth(httpReq); err != nil {
		return MessageResponse{}, err
	}
	var resp MessageResponse
	if err := c.do(httpReq, &resp); err != nil {
		return MessageResponse{}, err
	}
	return resp, nil
}

// GetMessage retrieves aggregate status and per-device delivery results for a message.
func (c *Client) GetMessage(ctx context.Context, messageID string) (MessageResponse, error) {
	messageID = strings.TrimSpace(messageID)
	if messageID == "" {
		return MessageResponse{}, errors.New("messageID is required")
	}
	httpReq, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"/v1/messages/"+url.PathEscape(messageID), nil)
	if err != nil {
		return MessageResponse{}, err
	}
	httpReq.Header.Set("Accept", "application/json")
	if err := c.applyAuth(httpReq); err != nil {
		return MessageResponse{}, err
	}
	var resp MessageResponse
	if err := c.do(httpReq, &resp); err != nil {
		return MessageResponse{}, err
	}
	return resp, nil
}

func (c *Client) applyAuth(req *http.Request) error {
	switch {
	case c.k8sToken != nil:
		tok, err := c.k8sToken.read()
		if err != nil {
			return err
		}
		req.Header.Set("Authorization", "Kubernetes "+tok)
		return nil
	case c.bearerToken != "":
		req.Header.Set("Authorization", "Bearer "+c.bearerToken)
		return nil
	case c.appKey != "":
		req.Header.Set("X-Push-App-Key", c.appKey)
		return nil
	default:
		return errors.New("no authentication credential configured (use WithKubernetesTokenFile, WithBearerToken, or WithAppKey)")
	}
}

func (c *Client) do(req *http.Request, out any) error {
	resp, err := c.httpClient.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var parsed struct {
			Code    string `json:"code"`
			Message string `json:"message"`
			Error   struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		_ = json.Unmarshal(raw, &parsed)
		code := parsed.Error.Code
		if code == "" {
			code = parsed.Code
		}
		msg := parsed.Error.Message
		if msg == "" {
			msg = parsed.Message
		}
		if msg == "" {
			msg = strings.TrimSpace(string(raw))
		}
		return &APIError{StatusCode: resp.StatusCode, Code: code, Message: msg}
	}
	if out != nil && len(raw) > 0 {
		return json.Unmarshal(raw, out)
	}
	return nil
}
