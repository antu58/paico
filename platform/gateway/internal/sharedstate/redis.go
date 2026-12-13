package sharedstate

import (
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"errors"
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

type Config struct {
	Addr          string
	Password      string
	DB            int
	KeyPrefix     string
	TLSEnabled    bool
	TLSServerName string
	TLSCAFile     string
}

type Decision struct {
	Allowed    bool
	Reason     string
	RetryAfter time.Duration
}

type Limiter interface {
	Take(context.Context, string, float64, int, time.Duration) (Decision, error)
	TakeRequest(context.Context, string, string, float64, int, time.Duration, time.Duration, int) (Decision, error)
	Ping(context.Context) error
	Close() error
}

type RedisLimiter struct {
	client *redis.Client
	prefix string
}

var tokenBucketScript = redis.NewScript(`
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
local state = redis.call('HMGET', KEYS[1], 'tokens', 'updated_at')
local burst = tonumber(ARGV[2])
local rate = tonumber(ARGV[1])
local tokens = tonumber(state[1]) or burst
local updated_at = tonumber(state[2]) or now
if now > updated_at then
  tokens = math.min(burst, tokens + ((now - updated_at) / 1000) * rate)
end
if tokens < 1 then
  local retry = math.max(1, math.ceil(((1 - tokens) / rate) * 1000))
  redis.call('HSET', KEYS[1], 'tokens', tokens, 'updated_at', now)
  redis.call('PEXPIRE', KEYS[1], ARGV[3])
  return {0, retry}
end
tokens = tokens - 1
redis.call('HSET', KEYS[1], 'tokens', tokens, 'updated_at', now)
redis.call('PEXPIRE', KEYS[1], ARGV[3])
return {1, 0}
`)

var requestProtectionScript = redis.NewScript(`
local clock = redis.call('TIME')
local now = tonumber(clock[1]) * 1000 + math.floor(tonumber(clock[2]) / 1000)
local state = redis.call('HMGET', KEYS[1], 'tokens', 'updated_at')
local burst = tonumber(ARGV[2])
local rate = tonumber(ARGV[1])
local tokens = tonumber(state[1]) or burst
local updated_at = tonumber(state[2]) or now
if now > updated_at then
  tokens = math.min(burst, tokens + ((now - updated_at) / 1000) * rate)
end
if tokens < 1 then
  local retry = math.max(1, math.ceil(((1 - tokens) / rate) * 1000))
  redis.call('HSET', KEYS[1], 'tokens', tokens, 'updated_at', now)
  redis.call('PEXPIRE', KEYS[1], ARGV[3])
  return {0, 1, retry}
end
local duplicate_count = tonumber(redis.call('GET', KEYS[2])) or 0
if duplicate_count >= tonumber(ARGV[5]) then
  local retry = redis.call('PTTL', KEYS[2])
  if retry < 1 then retry = tonumber(ARGV[4]) end
  return {0, 2, retry}
end
tokens = tokens - 1
redis.call('HSET', KEYS[1], 'tokens', tokens, 'updated_at', now)
redis.call('PEXPIRE', KEYS[1], ARGV[3])
local next_count = redis.call('INCR', KEYS[2])
if next_count == 1 then redis.call('PEXPIRE', KEYS[2], ARGV[4]) end
return {1, 0, 0}
`)

func ConfigFromEnv() (Config, error) {
	tlsEnabled, err := envBool("GATEWAY_REDIS_TLS_ENABLED", false)
	if err != nil {
		return Config{}, err
	}
	cfg := Config{
		Addr:          strings.TrimSpace(os.Getenv("GATEWAY_REDIS_ADDR")),
		Password:      os.Getenv("GATEWAY_REDIS_PASSWORD"),
		DB:            envInt("GATEWAY_REDIS_DB", 0),
		KeyPrefix:     strings.TrimSpace(env("GATEWAY_REDIS_KEY_PREFIX", "gateway")),
		TLSEnabled:    tlsEnabled,
		TLSServerName: strings.TrimSpace(os.Getenv("GATEWAY_REDIS_TLS_SERVER_NAME")),
		TLSCAFile:     strings.TrimSpace(os.Getenv("GATEWAY_REDIS_TLS_CA_FILE")),
	}
	if cfg.Addr == "" {
		return Config{}, errors.New("GATEWAY_REDIS_ADDR is required")
	}
	if cfg.DB < 0 {
		return Config{}, errors.New("GATEWAY_REDIS_DB must not be negative")
	}
	if cfg.KeyPrefix == "" || len(cfg.KeyPrefix) > 128 || strings.ContainsAny(cfg.KeyPrefix, "{}\r\n\t ") {
		return Config{}, errors.New("GATEWAY_REDIS_KEY_PREFIX must be 1..128 non-whitespace characters without braces")
	}
	if cfg.TLSCAFile != "" && !cfg.TLSEnabled {
		return Config{}, errors.New("GATEWAY_REDIS_TLS_CA_FILE requires GATEWAY_REDIS_TLS_ENABLED=true")
	}
	return cfg, nil
}

func NewRedisLimiter(cfg Config) (*RedisLimiter, error) {
	tlsConfig, err := redisTLSConfig(cfg)
	if err != nil {
		return nil, err
	}
	client := redis.NewClient(&redis.Options{
		Addr:         cfg.Addr,
		Password:     cfg.Password,
		DB:           cfg.DB,
		TLSConfig:    tlsConfig,
		DialTimeout:  5 * time.Second,
		ReadTimeout:  2 * time.Second,
		WriteTimeout: 2 * time.Second,
		PoolTimeout:  3 * time.Second,
	})
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := client.Ping(ctx).Err(); err != nil {
		_ = client.Close()
		return nil, fmt.Errorf("gateway Redis is not ready: %w", err)
	}
	return &RedisLimiter{client: client, prefix: strings.TrimRight(cfg.KeyPrefix, ":")}, nil
}

func (l *RedisLimiter) Ping(ctx context.Context) error {
	if l == nil || l.client == nil {
		return errors.New("gateway Redis limiter is not initialized")
	}
	return l.client.Ping(ctx).Err()
}

func (l *RedisLimiter) Close() error {
	if l == nil || l.client == nil {
		return nil
	}
	return l.client.Close()
}

func (l *RedisLimiter) Take(ctx context.Context, key string, rate float64, burst int, ttl time.Duration) (Decision, error) {
	if rate <= 0 || burst < 1 || ttl <= 0 {
		return Decision{}, errors.New("invalid token bucket parameters")
	}
	hash := stableHash(key)
	redisKey := fmt.Sprintf("%s:limit:{%s}:bucket", l.prefix, hash)
	result, err := tokenBucketScript.Run(ctx, l.client, []string{redisKey}, rate, burst, ttl.Milliseconds()).Slice()
	if err != nil {
		return Decision{}, err
	}
	allowed, retry, err := parseTokenDecision(result)
	if err != nil {
		return Decision{}, err
	}
	return Decision{Allowed: allowed, Reason: "rate_limit_exceeded", RetryAfter: retry}, nil
}

func (l *RedisLimiter) TakeRequest(ctx context.Context, clientKey, signature string, rate float64, burst int, stateTTL, duplicateWindow time.Duration, duplicateMax int) (Decision, error) {
	if rate <= 0 || burst < 1 || stateTTL <= 0 || duplicateWindow <= 0 || duplicateMax < 1 {
		return Decision{}, errors.New("invalid request protection parameters")
	}
	clientHash := stableHash(clientKey)
	bucketKey := fmt.Sprintf("%s:request:{%s}:bucket", l.prefix, clientHash)
	duplicateKey := fmt.Sprintf("%s:request:{%s}:duplicate:%s", l.prefix, clientHash, stableHash(signature))
	result, err := requestProtectionScript.Run(ctx, l.client, []string{bucketKey, duplicateKey}, rate, burst, stateTTL.Milliseconds(), duplicateWindow.Milliseconds(), duplicateMax).Slice()
	if err != nil {
		return Decision{}, err
	}
	if len(result) != 3 {
		return Decision{}, fmt.Errorf("unexpected request protection result length %d", len(result))
	}
	allowedValue, err := int64Value(result[0])
	if err != nil {
		return Decision{}, err
	}
	reasonValue, err := int64Value(result[1])
	if err != nil {
		return Decision{}, err
	}
	retryMillis, err := int64Value(result[2])
	if err != nil {
		return Decision{}, err
	}
	decision := Decision{Allowed: allowedValue == 1, RetryAfter: time.Duration(retryMillis) * time.Millisecond}
	switch reasonValue {
	case 0:
	case 1:
		decision.Reason = "rate_limit_exceeded"
	case 2:
		decision.Reason = "duplicate_request_limit_exceeded"
	default:
		return Decision{}, fmt.Errorf("unexpected request protection reason %d", reasonValue)
	}
	return decision, nil
}

func parseTokenDecision(result []any) (bool, time.Duration, error) {
	if len(result) != 2 {
		return false, 0, fmt.Errorf("unexpected token bucket result length %d", len(result))
	}
	allowed, err := int64Value(result[0])
	if err != nil {
		return false, 0, err
	}
	retryMillis, err := int64Value(result[1])
	if err != nil {
		return false, 0, err
	}
	return allowed == 1, time.Duration(retryMillis) * time.Millisecond, nil
}

func int64Value(value any) (int64, error) {
	switch typed := value.(type) {
	case int64:
		return typed, nil
	case string:
		return strconv.ParseInt(typed, 10, 64)
	case []byte:
		return strconv.ParseInt(string(typed), 10, 64)
	default:
		return 0, fmt.Errorf("unexpected Redis numeric value %T", value)
	}
}

func stableHash(value string) string {
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:16])
}

func redisTLSConfig(cfg Config) (*tls.Config, error) {
	if !cfg.TLSEnabled {
		return nil, nil
	}
	serverName := cfg.TLSServerName
	if serverName == "" {
		serverName = cfg.Addr
		if host, _, err := net.SplitHostPort(cfg.Addr); err == nil {
			serverName = host
		}
		serverName = strings.Trim(serverName, "[]")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName}
	if cfg.TLSCAFile == "" {
		return tlsConfig, nil
	}
	pemData, err := os.ReadFile(cfg.TLSCAFile)
	if err != nil {
		return nil, fmt.Errorf("read gateway Redis TLS CA file: %w", err)
	}
	roots, err := x509.SystemCertPool()
	if err != nil || roots == nil {
		roots = x509.NewCertPool()
	}
	if !roots.AppendCertsFromPEM(pemData) {
		return nil, errors.New("gateway Redis TLS CA file contains no valid certificates")
	}
	tlsConfig.RootCAs = roots
	return tlsConfig, nil
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}

func envInt(key string, fallback int) int {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback
	}
	parsed, err := strconv.Atoi(value)
	if err != nil {
		return -1
	}
	return parsed
}

func envBool(key string, fallback bool) (bool, error) {
	value := strings.TrimSpace(os.Getenv(key))
	if value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseBool(value)
	if err != nil {
		return false, fmt.Errorf("%s must be a boolean: %w", key, err)
	}
	return parsed, nil
}
