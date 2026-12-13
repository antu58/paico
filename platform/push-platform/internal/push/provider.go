package push

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ProviderSendRequest carries all decrypted channel config, resolved template
// mapping, and message payload for one upstream delivery attempt.
type ProviderSendRequest struct {
	AppChannel  AppChannel
	Credentials map[string]string
	Message     Message
	Delivery    Delivery
	Template    *Template
}

// ProviderResult describes the normalized outcome from an official push gateway.
type ProviderResult struct {
	ProviderMessageID string
	InvalidToken      bool
	Retryable         bool
	RetryAfter        time.Duration
	ErrorCode         string
	ErrorSummary      string
}

func (r ProviderResult) OK() bool {
	return r.ErrorCode == "" && !r.InvalidToken
}

// Provider is the plugin extension point for official push channels.
// New channels (for example Huawei HMS in the future) implement this interface
// and register via ProviderRegistry.Register without changing core delivery logic.
type Provider interface {
	Channel() Channel
	Send(ctx context.Context, req ProviderSendRequest) ProviderResult
}

type ProviderRegistry struct {
	mu        sync.RWMutex
	providers map[Channel]Provider
}

func NewProviderRegistry(providers ...Provider) *ProviderRegistry {
	reg := &ProviderRegistry{providers: map[Channel]Provider{}}
	for _, p := range providers {
		reg.Register(p)
	}
	return reg
}

func DefaultProviderRegistry(httpClient *http.Client, clock func() time.Time) *ProviderRegistry {
	if clock == nil {
		clock = time.Now
	}
	return NewProviderRegistry(
		NewAPNsProvider(httpClient, clock),
		NewFCMProvider(httpClient, clock),
		NewXiaomiProvider(httpClient, clock),
		NewOPPOProvider(httpClient, clock),
		NewVivoProvider(httpClient, clock),
		NewHonorProvider(httpClient, clock),
	)
}

func (r *ProviderRegistry) Register(p Provider) {
	if p == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.providers[p.Channel()] = p
}

func (r *ProviderRegistry) Get(ch Channel) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	p, ok := r.providers[ch]
	return p, ok
}

func publicString(cfg map[string]any, key string) string {
	if cfg == nil {
		return ""
	}
	v, ok := cfg[key]
	if !ok || v == nil {
		return ""
	}
	switch s := v.(type) {
	case string:
		return strings.TrimSpace(s)
	case fmt.Stringer:
		return strings.TrimSpace(s.String())
	default:
		return strings.TrimSpace(fmt.Sprintf("%v", v))
	}
}

func credString(creds map[string]string, key string) string {
	if creds == nil {
		return ""
	}
	return strings.TrimSpace(creds[key])
}

func secretFingerprint(parts ...string) string {
	h := sha256.New()
	for _, p := range parts {
		h.Write([]byte(p))
		h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func truncateSummary(raw string, maxLen int) string {
	raw = strings.TrimSpace(strings.ReplaceAll(strings.ReplaceAll(raw, "\n", " "), "\r", " "))
	if maxLen <= 0 || len(raw) <= maxLen {
		return raw
	}
	return raw[:maxLen] + "..."
}

func parseRetryAfter(val string, now time.Time) time.Duration {
	val = strings.TrimSpace(val)
	if val == "" {
		return 0
	}
	if secs, err := strconv.Atoi(val); err == nil && secs > 0 {
		return time.Duration(secs) * time.Second
	}
	if ts, err := http.ParseTime(val); err == nil && ts.After(now) {
		return ts.Sub(now)
	}
	return 0
}

func remainingTTLSeconds(msg Message, now time.Time) int {
	rem := int(msg.ExpiresAt.Sub(now).Seconds())
	if rem < 1 {
		return 1
	}
	return rem
}

func stringifyDataMap(data map[string]any, deepLink string) map[string]string {
	out := map[string]string{}
	for k, v := range data {
		if v == nil {
			continue
		}
		out[k] = fmt.Sprintf("%v", v)
	}
	if deepLink != "" {
		out["deep_link"] = deepLink
	}
	return out
}
