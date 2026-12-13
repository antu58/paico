package push

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	apnsProductionBaseURL = "https://api.push.apple.com"
	apnsSandboxBaseURL    = "https://api.sandbox.push.apple.com"
	apnsJWTValidity       = 45 * time.Minute
)

type apnsJWTKey struct {
	teamID, keyID string
	pemHash       [sha256.Size]byte
}

type cachedAPNsJWT struct {
	token     string
	expiresAt time.Time
}

// APNsProvider delivers notifications directly to Apple Push Notification service over HTTP/2.
type APNsProvider struct {
	client *http.Client
	clock  func() time.Time

	mu       sync.Mutex
	jwtCache map[apnsJWTKey]cachedAPNsJWT
}

func NewAPNsProvider(httpClient *http.Client, clock func() time.Time) *APNsProvider {
	if httpClient == nil {
		tr := &http.Transport{
			ForceAttemptHTTP2:   true,
			MaxIdleConns:        64,
			MaxIdleConnsPerHost: 32,
			IdleConnTimeout:     90 * time.Second,
		}
		httpClient = &http.Client{Transport: tr, Timeout: 15 * time.Second}
	}
	if clock == nil {
		clock = time.Now
	}
	return &APNsProvider{
		client:   httpClient,
		clock:    clock,
		jwtCache: map[apnsJWTKey]cachedAPNsJWT{},
	}
}

func (p *APNsProvider) Channel() Channel { return ChannelAPNs }

func (p *APNsProvider) Send(ctx context.Context, req ProviderSendRequest) ProviderResult {
	teamID := publicString(req.AppChannel.PublicConfig, "team_id")
	if teamID == "" {
		teamID = credString(req.Credentials, "team_id")
	}
	keyID := publicString(req.AppChannel.PublicConfig, "key_id")
	if keyID == "" {
		keyID = credString(req.Credentials, "key_id")
	}
	bundleID := publicString(req.AppChannel.PublicConfig, "bundle_id")
	privateKeyPEM := credString(req.Credentials, "private_key_p8")
	if privateKeyPEM == "" {
		privateKeyPEM = credString(req.Credentials, "private_key")
	}
	useSandbox := req.Delivery.Sandbox || strings.EqualFold(req.AppChannel.Environment, "sandbox")
	if useSandbox {
		sandboxID := publicString(req.AppChannel.PublicConfig, "sandbox_key_id")
		sandboxPEM := credString(req.Credentials, "sandbox_private_key_p8")
		if sandboxID != "" && sandboxPEM != "" {
			keyID, privateKeyPEM = sandboxID, sandboxPEM
		}
	}
	if teamID == "" || keyID == "" || bundleID == "" || privateKeyPEM == "" {
		return ProviderResult{
			ErrorCode:    "apns_config_incomplete",
			ErrorSummary: "APNs requires team_id, key_id, bundle_id, and private_key_p8",
		}
	}

	jwtToken, err := p.getOrSignJWT(teamID, keyID, privateKeyPEM)
	if err != nil {
		return ProviderResult{
			ErrorCode:    "apns_jwt_sign_failed",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}
	}

	baseURL := publicString(req.AppChannel.PublicConfig, "endpoint_override")
	if baseURL == "" {
		if useSandbox {
			baseURL = apnsSandboxBaseURL
		} else {
			baseURL = apnsProductionBaseURL
		}
	}
	endpoint := strings.TrimRight(baseURL, "/") + "/3/device/" + req.Delivery.PushToken

	payload := buildAPNsPayload(req.Message, req.AppChannel.PublicConfig)
	bodyBytes, err := json.Marshal(payload)
	if err != nil {
		return ProviderResult{ErrorCode: "apns_marshal_failed", ErrorSummary: err.Error()}
	}

	httpReq, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return ProviderResult{ErrorCode: "apns_request_failed", ErrorSummary: err.Error()}
	}
	httpReq.Header.Set("Authorization", "bearer "+jwtToken)
	httpReq.Header.Set("Content-Type", "application/json")
	httpReq.Header.Set("apns-topic", bundleID)
	httpReq.Header.Set("apns-expiration", strconv.FormatInt(req.Message.ExpiresAt.Unix(), 10))
	if req.Message.CollapseKey != "" {
		httpReq.Header.Set("apns-collapse-id", req.Message.CollapseKey)
	}
	if req.Message.Silent {
		httpReq.Header.Set("apns-push-type", "background")
		httpReq.Header.Set("apns-priority", "5")
	} else {
		httpReq.Header.Set("apns-push-type", "alert")
		if req.Message.Priority == PriorityHigh {
			httpReq.Header.Set("apns-priority", "10")
		} else {
			httpReq.Header.Set("apns-priority", "5")
		}
	}

	resp, err := p.client.Do(httpReq)
	if err != nil {
		return ProviderResult{
			Retryable:    true,
			ErrorCode:    "apns_network_error",
			ErrorSummary: truncateSummary(err.Error(), 200),
		}
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusOK {
		return ProviderResult{
			ProviderMessageID: strings.TrimSpace(resp.Header.Get("apns-id")),
		}
	}

	rawBody, _ := io.ReadAll(io.LimitReader(resp.Body, 8192))
	var apnsErr struct {
		Reason string `json:"reason"`
	}
	_ = json.Unmarshal(rawBody, &apnsErr)
	reason := strings.TrimSpace(apnsErr.Reason)
	if reason == "" {
		reason = fmt.Sprintf("http_%d", resp.StatusCode)
	}

	switch {
	case resp.StatusCode == http.StatusGone ||
		reason == "Unregistered" ||
		reason == "BadDeviceToken" ||
		reason == "DeviceTokenNotForTopic":
		return ProviderResult{
			InvalidToken: true,
			ErrorCode:    "apns_" + strings.ToLower(reason),
			ErrorSummary: "APNs rejected token: " + reason,
		}
	case resp.StatusCode == http.StatusTooManyRequests || resp.StatusCode >= 500:
		return ProviderResult{
			Retryable:    true,
			RetryAfter:   parseRetryAfter(resp.Header.Get("Retry-After"), p.clock().UTC()),
			ErrorCode:    "apns_" + strings.ToLower(reason),
			ErrorSummary: fmt.Sprintf("APNs transient error (%d): %s", resp.StatusCode, reason),
		}
	default:
		return ProviderResult{
			ErrorCode:    "apns_" + strings.ToLower(reason),
			ErrorSummary: fmt.Sprintf("APNs error (%d): %s", resp.StatusCode, reason),
		}
	}
}

func buildAPNsPayload(msg Message, publicCfg map[string]any) map[string]any {
	aps := map[string]any{}
	if msg.Silent {
		aps["content-available"] = 1
	} else {
		alert := map[string]any{}
		if msg.Title != "" {
			alert["title"] = msg.Title
		}
		if msg.Subtitle != "" {
			alert["subtitle"] = msg.Subtitle
		}
		if msg.Body != "" {
			alert["body"] = msg.Body
		}
		if len(alert) > 0 {
			aps["alert"] = alert
		}
		sound := publicString(publicCfg, "default_sound")
		if sound == "" {
			sound = "default"
		}
		aps["sound"] = sound
		aps["mutable-content"] = 1
	}
	if msg.Badge != nil {
		aps["badge"] = *msg.Badge
	}
	if msg.CollapseKey != "" {
		aps["thread-id"] = msg.CollapseKey
	}

	root := map[string]any{"aps": aps}
	for k, v := range msg.Data {
		if k == "aps" {
			continue
		}
		root[k] = v
	}
	if msg.DeepLink != "" {
		root["deep_link"] = msg.DeepLink
	}
	return root
}

func (p *APNsProvider) getOrSignJWT(teamID, keyID, pemText string) (string, error) {
	now := p.clock().UTC()
	cacheKey := apnsJWTKey{teamID, keyID, sha256.Sum256([]byte(pemText))}

	p.mu.Lock()
	if cached, ok := p.jwtCache[cacheKey]; ok && now.Before(cached.expiresAt) {
		p.mu.Unlock()
		return cached.token, nil
	}
	p.mu.Unlock()

	privKey, err := parseECDSAPrivateKey(pemText)
	if err != nil {
		return "", err
	}
	token, err := signES256JWT(teamID, keyID, privKey, now)
	if err != nil {
		return "", err
	}

	p.mu.Lock()
	p.jwtCache[cacheKey] = cachedAPNsJWT{
		token:     token,
		expiresAt: now.Add(apnsJWTValidity),
	}
	p.mu.Unlock()
	return token, nil
}

func parseECDSAPrivateKey(pemText string) (*ecdsa.PrivateKey, error) {
	normalized := strings.ReplaceAll(pemText, `\n`, "\n")
	block, _ := pem.Decode([]byte(normalized))
	if block == nil {
		return nil, errors.New("invalid PEM block for APNs .p8 private key")
	}
	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		ecKey, ok := key.(*ecdsa.PrivateKey)
		if !ok {
			return nil, errors.New("APNs .p8 key is not an ECDSA key")
		}
		if ecKey.Curve != elliptic.P256() {
			return nil, errors.New("APNs .p8 key must use P-256 curve")
		}
		return ecKey, nil
	}
	if ecKey, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return ecKey, nil
	}
	return nil, errors.New("unable to parse APNs ECDSA private key")
}

func signES256JWT(teamID, keyID string, key *ecdsa.PrivateKey, now time.Time) (string, error) {
	headerBytes, _ := json.Marshal(map[string]any{
		"alg": "ES256",
		"kid": keyID,
	})
	claimsBytes, _ := json.Marshal(map[string]any{
		"iss": teamID,
		"iat": now.Unix(),
	})
	unsigned := base64.RawURLEncoding.EncodeToString(headerBytes) + "." + base64.RawURLEncoding.EncodeToString(claimsBytes)
	digest := sha256.Sum256([]byte(unsigned))
	r, s, err := ecdsa.Sign(rand.Reader, key, digest[:])
	if err != nil {
		return "", fmt.Errorf("sign ES256: %w", err)
	}
	// IEEE P1363 fixed-width 64-byte (r || s) signature required by RFC 7518.
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return unsigned + "." + base64.RawURLEncoding.EncodeToString(sig), nil
}
