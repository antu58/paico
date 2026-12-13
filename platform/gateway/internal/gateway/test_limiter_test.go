package gateway

import (
	"context"
	"sync"
	"time"

	"github.com/antu58/paico/platform/gateway/internal/sharedstate"
)

type testLimiter struct {
	mu         sync.Mutex
	duplicates map[string]testDuplicateState
}

type testDuplicateState struct {
	count     int
	expiresAt time.Time
}

func newTestLimiter() *testLimiter {
	return &testLimiter{duplicates: make(map[string]testDuplicateState)}
}

func (l *testLimiter) Take(context.Context, string, float64, int, time.Duration) (sharedstate.Decision, error) {
	return sharedstate.Decision{Allowed: true}, nil
}

func (l *testLimiter) TakeRequest(_ context.Context, clientKey, signature string, _ float64, _ int, _ time.Duration, duplicateWindow time.Duration, duplicateMax int) (sharedstate.Decision, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	key := clientKey + "\x00" + signature
	now := time.Now()
	state := l.duplicates[key]
	if state.expiresAt.IsZero() || !now.Before(state.expiresAt) {
		state = testDuplicateState{expiresAt: now.Add(duplicateWindow)}
	}
	if state.count >= duplicateMax {
		return sharedstate.Decision{Reason: "duplicate_request_limit_exceeded", RetryAfter: time.Until(state.expiresAt)}, nil
	}
	state.count++
	l.duplicates[key] = state
	return sharedstate.Decision{Allowed: true}, nil
}

func (l *testLimiter) Ping(context.Context) error { return nil }
func (l *testLimiter) Close() error               { return nil }
