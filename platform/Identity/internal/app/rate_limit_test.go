package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"
	"time"
)

func TestLoginRateLimitsReportRemainingWindowAndRecover(t *testing.T) {
	identity, server, _ := newPrivateTestServer(t, Config{Issuer: "http://identity.test"})
	identity.config.VerificationCodeRateLimit = 5
	identity.config.LoginRateLimit = 10
	identifier := "rate-limit@example.com"
	challenge := beginLoginAndGetChallenge(t, server.URL, testClientID, testClientRedirectURI, "openid email")
	for _, tc := range []struct {
		name, path, key string
		limit           int
		recoveredStatus int
	}{
		{"send identifier", "/login/codes", "verification_code:identifier:" + identifier, 5, http.StatusOK},
		{"send IP", "/login/codes", "verification_code:ip:192.0.2.1", 20, http.StatusOK},
		{"login identifier", "/login", "login:identifier:" + identifier, 10, http.StatusBadRequest},
		{"login IP", "/login", "login:ip:192.0.2.1", 40, http.StatusBadRequest},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]string{"identifier": identifier, "login_challenge": challenge}
			if tc.path == "/login" {
				payload["verification_code"] = "123456"
			}
			body, err := json.Marshal(payload)
			if err != nil {
				t.Fatal(err)
			}
			ctx := context.Background()
			key := identity.store.redisKey("rate_limit", tc.key)
			const remaining = 90*time.Second + 500*time.Millisecond
			if err := identity.store.redis.Set(ctx, key, tc.limit, remaining).Err(); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { identity.store.redis.Del(ctx, key) })
			request := func() *httptest.ResponseRecorder {
				r := httptest.NewRequest(http.MethodPost, tc.path, bytes.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("Accept", "application/json")
				r.RemoteAddr = "192.0.2.1:1234"
				w := httptest.NewRecorder()
				identity.Routes().ServeHTTP(w, r)
				return w
			}
			response := request()
			if response.Code != http.StatusTooManyRequests {
				t.Fatalf("status = %d, want 429: %s", response.Code, response.Body.String())
			}
			retrySeconds, err := strconv.Atoi(response.Header().Get("Retry-After"))
			if err != nil {
				t.Fatalf("invalid Retry-After: %v", err)
			}
			ttl, err := identity.store.redis.PTTL(ctx, key).Result()
			if err != nil {
				t.Fatal(err)
			}
			if retrySeconds < int((ttl+time.Second-1)/time.Second) || retrySeconds > 91 || retrySeconds <= 60 {
				t.Fatalf("Retry-After = %d, remaining window = %s", retrySeconds, ttl)
			}
			if err := identity.store.redis.PExpire(ctx, key, time.Millisecond).Err(); err != nil {
				t.Fatal(err)
			}
			time.Sleep(10 * time.Millisecond)
			response = request()
			if response.Code != tc.recoveredStatus || response.Header().Get("Retry-After") != "" {
				t.Fatalf("expired limit did not recover: %d %s", response.Code, response.Body.String())
			}
		})
	}
}

func TestRateLimitCountsConcurrentRequestsWithoutExtendingWindow(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	const key = "concurrent"
	const limit = 5
	const window = time.Minute
	type result struct {
		allowed bool
		ttl     time.Duration
		err     error
	}
	results := make(chan result, 20)
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range cap(results) {
		wg.Go(func() {
			<-start
			allowed, ttl, err := identity.store.IncrementRateLimit(key, limit, window)
			results <- result{allowed, ttl, err}
		})
	}
	close(start)
	wg.Wait()
	close(results)
	allowed := 0
	for result := range results {
		if result.err != nil || result.ttl <= 0 || result.ttl > window {
			t.Fatalf("rate limit result = %+v", result)
		}
		if result.allowed {
			allowed++
		}
	}
	if allowed != limit {
		t.Fatalf("allowed %d concurrent requests, want %d", allowed, limit)
	}
	ctx := context.Background()
	redisKey := identity.store.redisKey("rate_limit", key)
	if err := identity.store.redis.PExpire(ctx, redisKey, 5*time.Second).Err(); err != nil {
		t.Fatal(err)
	}
	_, ttl, err := identity.store.IncrementRateLimit(key, limit, window)
	if err != nil || ttl <= 0 || ttl > 5*time.Second {
		t.Fatalf("blocked request extended the window: ttl=%s error=%v", ttl, err)
	}
}

func TestRateLimitRepairsMissingExpiryAndFailsClosedOnError(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	ctx := context.Background()
	key := identity.store.redisKey("rate_limit", "orphaned")
	if err := identity.store.redis.Set(ctx, key, 5, 0).Err(); err != nil {
		t.Fatal(err)
	}
	allowed, ttl, err := identity.store.IncrementRateLimit("orphaned", 5, time.Minute)
	if err != nil || allowed || ttl <= 0 || ttl > time.Minute {
		t.Fatalf("missing expiry was not repaired: allowed=%t ttl=%s error=%v", allowed, ttl, err)
	}
	if err := identity.store.redis.Set(ctx, key, "invalid counter", time.Minute).Err(); err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	if identity.allowRateLimit(w, "orphaned", 5) || w.Code != http.StatusServiceUnavailable || w.Header().Get("Retry-After") != "" {
		t.Fatalf("broken limiter must fail closed: %d %s", w.Code, w.Body.String())
	}
}
