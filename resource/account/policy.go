// Package account resolves user resource entitlements and accounts for their use.
package account

import (
	"context"
	"database/sql"
	"os"
	"strconv"

	"github.com/antu58/skiff/packages/protocol"
)

type Query interface {
	QueryRowContext(context.Context, string, ...any) *sql.Row
}
type Policy = protocol.ResourcePolicy
type TokenQuota = protocol.TokenQuota

const DefaultStorageBytes int64 = 5 << 30

func configuredLimit(key string) *int64 {
	value := os.Getenv(key)
	if value == "" {
		return nil
	}
	n, err := strconv.ParseInt(value, 10, 64)
	if err != nil || n < 0 {
		panic("invalid resource policy: " + key)
	}
	return &n
}
func DefaultPolicy() Policy {
	p := Policy{Plan: "default", StorageQuotaBytes: DefaultStorageBytes, TokenQuota: TokenQuota{Enabled: true, DailyTokenLimit: configuredLimit("RESOURCE_DEFAULT_DAILY_TOKEN_LIMIT"), MonthlyTokenLimit: configuredLimit("RESOURCE_DEFAULT_MONTHLY_TOKEN_LIMIT")}}
	if n := configuredLimit("SKIFF_DEFAULT_CLOUD_QUOTA_BYTES"); n != nil {
		if *n == 0 {
			panic("invalid default storage quota")
		}
		p.StorageQuotaBytes = *n
	}
	return p
}
func ResolveUserPolicy(ctx context.Context, q Query, user string) (Policy, error) {
	p := DefaultPolicy()
	var storage, daily, monthly *int64
	var enabled *bool
	err := q.QueryRowContext(ctx, `SELECT u.cloud_storage_quota_bytes,t.enabled,t.daily_token_limit,t.monthly_token_limit FROM users u LEFT JOIN user_llm_quotas t ON t.user_id=u.id WHERE u.id=$1`, user).Scan(&storage, &enabled, &daily, &monthly)
	if storage != nil {
		p.StorageQuotaBytes = *storage
	}
	if enabled != nil {
		p.TokenQuota.Enabled = *enabled
	}
	if daily != nil {
		p.TokenQuota.DailyTokenLimit = daily
	}
	if monthly != nil {
		p.TokenQuota.MonthlyTokenLimit = monthly
	}
	return p, err
}
