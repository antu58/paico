package sharedstate

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
)

func TestRedisLimiterSharesQuotaAcrossInstances(t *testing.T) {
	server := miniredis.RunT(t)
	first, err := NewRedisLimiter(Config{Addr: server.Addr(), KeyPrefix: "gateway-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := NewRedisLimiter(Config{Addr: server.Addr(), KeyPrefix: "gateway-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	ctx := context.Background()
	for index, limiter := range []*RedisLimiter{first, second} {
		decision, err := limiter.Take(ctx, "203.0.113.8", 0.01, 2, time.Minute)
		if err != nil || !decision.Allowed {
			t.Fatalf("request %d decision=%#v err=%v", index+1, decision, err)
		}
	}
	decision, err := first.Take(ctx, "203.0.113.8", 0.01, 2, time.Minute)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Allowed || decision.Reason != "rate_limit_exceeded" || decision.RetryAfter <= 0 {
		t.Fatalf("shared decision = %#v", decision)
	}
	for _, key := range server.Keys() {
		if strings.Contains(key, "203.0.113.8") {
			t.Fatalf("Redis key leaks raw client identity: %q", key)
		}
	}
}

func TestRedisLimiterSharesDuplicateWindowAndFailsClosed(t *testing.T) {
	server := miniredis.RunT(t)
	first, err := NewRedisLimiter(Config{Addr: server.Addr(), KeyPrefix: "gateway-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	second, err := NewRedisLimiter(Config{Addr: server.Addr(), KeyPrefix: "gateway-test"})
	if err != nil {
		t.Fatal(err)
	}
	defer second.Close()

	ctx := context.Background()
	for _, limiter := range []*RedisLimiter{first, second} {
		decision, err := limiter.TakeRequest(ctx, "client", "GET /orders", 100, 100, time.Minute, time.Minute, 2)
		if err != nil || !decision.Allowed {
			t.Fatalf("decision=%#v err=%v", decision, err)
		}
	}
	decision, err := first.TakeRequest(ctx, "client", "GET /orders", 100, 100, time.Minute, time.Minute, 2)
	if err != nil {
		t.Fatal(err)
	}
	if decision.Allowed || decision.Reason != "duplicate_request_limit_exceeded" {
		t.Fatalf("duplicate decision = %#v", decision)
	}

	server.Close()
	if _, err := first.Take(ctx, "client", 1, 1, time.Minute); err == nil {
		t.Fatal("Redis outage was treated as an allowed request")
	}
}

func TestConfigFromEnvRejectsInvalidTLSBoolean(t *testing.T) {
	t.Setenv("GATEWAY_REDIS_ADDR", "redis:6379")
	t.Setenv("GATEWAY_REDIS_TLS_ENABLED", "sometimes")
	if _, err := ConfigFromEnv(); err == nil || !strings.Contains(err.Error(), "must be a boolean") {
		t.Fatalf("ConfigFromEnv() error = %v", err)
	}
}
