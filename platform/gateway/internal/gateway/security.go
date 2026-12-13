package gateway

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/antu58/paico/platform/gateway/internal/config"
	"github.com/antu58/paico/platform/gateway/internal/sharedstate"
)

type requestGuard struct {
	mu            sync.Mutex
	states        map[string]*ipState
	limiter       sharedstate.Limiter
	rate          float64
	burst         int
	maxConcurrent int
	stateTTL      time.Duration
	dupeWindow    time.Duration
	dupeMax       int
	now           func() time.Time
}

type ipState struct {
	concurrent int
	lastSeen   time.Time
}

type guardDecision struct {
	Allowed    bool
	Reason     string
	RetryAfter time.Duration
	Release    func()
	Err        error
}

func newRequestGuard(cfg config.SecurityConfig, limiter sharedstate.Limiter) *requestGuard {
	return &requestGuard{
		states:        make(map[string]*ipState),
		limiter:       limiter,
		rate:          cfg.RateLimit.RequestsPerSecond,
		burst:         cfg.RateLimit.Burst,
		maxConcurrent: cfg.RateLimit.MaxConcurrent,
		stateTTL:      cfg.RateLimit.StateTTL.Value(),
		dupeWindow:    cfg.Duplicate.Window.Value(),
		dupeMax:       cfg.Duplicate.MaxRequests,
		now:           time.Now,
	}
}

func (g *requestGuard) Acquire(ctx context.Context, clientIP, signature string) guardDecision {
	now := g.now()
	g.mu.Lock()
	state := g.states[clientIP]
	if state == nil {
		state = &ipState{}
		g.states[clientIP] = state
	}
	state.lastSeen = now
	if state.concurrent >= g.maxConcurrent {
		g.mu.Unlock()
		return guardDecision{Reason: "concurrency_limit_exceeded", RetryAfter: time.Second}
	}
	state.concurrent++
	g.mu.Unlock()

	release := func() {
		g.mu.Lock()
		if current := g.states[clientIP]; current != nil && current.concurrent > 0 {
			current.concurrent--
			current.lastSeen = g.now()
		}
		g.mu.Unlock()
	}
	decision, err := g.limiter.TakeRequest(ctx, clientIP, signature, g.rate, g.burst, g.stateTTL, g.dupeWindow, g.dupeMax)
	if err != nil {
		release()
		return guardDecision{Reason: "protection_state_unavailable", RetryAfter: time.Second, Err: err}
	}
	if !decision.Allowed {
		release()
		return guardDecision{Reason: decision.Reason, RetryAfter: decision.RetryAfter}
	}
	return guardDecision{
		Allowed: true,
		Release: release,
	}
}

func (g *requestGuard) Cleanup() {
	now := g.now()
	g.mu.Lock()
	defer g.mu.Unlock()
	for ip, state := range g.states {
		if state.concurrent == 0 && now.Sub(state.lastSeen) >= g.stateTTL {
			delete(g.states, ip)
		}
	}
}

func requestSignature(request *http.Request, service string) string {
	digest := sha256.Sum256([]byte(service + "\x00" + request.Method + "\x00" + normalizeRequestHost(request.Host) + "\x00" + request.URL.EscapedPath() + "\x00" + request.URL.RawQuery))
	return hex.EncodeToString(digest[:16])
}

func retryAfterSeconds(duration time.Duration) string {
	seconds := int(duration.Round(time.Second) / time.Second)
	if seconds < 1 {
		seconds = 1
	}
	return strconv.Itoa(seconds)
}
