package sharedstate

import (
	"context"
	"errors"
	"github.com/redis/go-redis/v9"
	"time"
)

// Web state is separate from rate limiting state and contains only encrypted values.
func (l *RedisLimiter) WebGet(ctx context.Context, key string) (string, error) {
	value, err := l.client.Get(ctx, l.prefix+":web:"+key).Result()
	if errors.Is(err, redis.Nil) {
		return "", nil
	}
	return value, err
}
func (l *RedisLimiter) WebCreate(ctx context.Context, key, value string, ttl time.Duration) (bool, error) {
	return l.client.SetNX(ctx, l.prefix+":web:"+key, value, ttl).Result()
}

var webCompareSwap = redis.NewScript(`
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
if ARGV[2] == '' then redis.call('DEL', KEYS[1]) else redis.call('PSETEX', KEYS[1], ARGV[3], ARGV[2]) end
return 1
`)

func (l *RedisLimiter) WebReplace(ctx context.Context, key, before, after string, ttl time.Duration) (bool, error) {
	n, err := webCompareSwap.Run(ctx, l.client, []string{l.prefix + ":web:" + key}, before, after, max(1, ttl.Milliseconds())).Int()
	return n == 1, err
}
