package app

import (
	"net/http"
	"strconv"
	"strings"
	"time"
)

func (a *App) allowRateLimit(w http.ResponseWriter, key string, limit int) bool {
	allowed, retryAfter, err := a.store.IncrementRateLimit(key, limit, a.config.RateLimitWindow)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "rate limiter unavailable"})
		return false
	}
	if !allowed {
		retrySeconds := max(1, int((retryAfter+time.Second-1)/time.Second))
		w.Header().Set("Retry-After", strconv.Itoa(retrySeconds))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "rate limit exceeded"})
		return false
	}
	return true
}

func rateLimitPart(value string) string {
	value = strings.TrimSpace(strings.ToLower(value))
	value = strings.ReplaceAll(value, ":", "_")
	value = strings.ReplaceAll(value, "/", "_")
	if value == "" {
		return "unknown"
	}
	return value
}
