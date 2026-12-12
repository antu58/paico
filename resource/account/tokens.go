package account

import (
	"context"
	"database/sql"

	"github.com/antu58/skiff/packages/protocol"
)

// Limits apply to the measured usage of completed proxy calls. Periods begin
// at midnight UTC and are independent of the server's session time zone.
type LLMUsageSummary = protocol.LLMUsageSummary

type LLMQuotaGuard struct{ DB *sql.DB }

type LLMQuotaDenial struct {
	Code        string `json:"code"`
	Error       string `json:"error"`
	UsedTokens  *int64 `json:"used_tokens,omitempty"`
	LimitTokens *int64 `json:"limit_tokens,omitempty"`
	Window      string `json:"window,omitempty"`
}

func (g LLMQuotaGuard) Summary(ctx context.Context, userID string) (LLMUsageSummary, error) {
	var s LLMUsageSummary
	p, err := ResolveUserPolicy(ctx, g.DB, userID)
	if err != nil {
		return s, err
	}
	return g.usage(ctx, userID, p)
}
func (g LLMQuotaGuard) usage(ctx context.Context, userID string, p Policy) (LLMUsageSummary, error) {
	s := LLMUsageSummary{Enabled: p.TokenQuota.Enabled, DailyTokenLimit: p.TokenQuota.DailyTokenLimit, MonthlyTokenLimit: p.TokenQuota.MonthlyTokenLimit}
	err := g.DB.QueryRowContext(ctx, `SELECT COALESCE(SUM(total_tokens) FILTER(WHERE created_at>=date_trunc('day',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'),0), COALESCE(SUM(total_tokens),0) FROM llm_usage_records WHERE user_id=$1 AND created_at>=date_trunc('month',now() AT TIME ZONE 'UTC') AT TIME ZONE 'UTC'`, userID).Scan(&s.TodayTokens, &s.MonthTokens)
	return s, err
}

// Admission uses the current plan for both issuance and inference. Limits
// apply to recorded completions and can change during a token's lifetime.
func (g LLMQuotaGuard) Admission(ctx context.Context, userID string) (Policy, *LLMQuotaDenial, error) {
	p, err := ResolveUserPolicy(ctx, g.DB, userID)
	if err != nil {
		return p, nil, err
	}
	if !p.TokenQuota.Enabled {
		return p, &LLMQuotaDenial{Code: "LLM_ACCESS_DISABLED", Error: "managed model access is disabled"}, nil
	}
	if p.TokenQuota.DailyTokenLimit == nil && p.TokenQuota.MonthlyTokenLimit == nil {
		return p, nil, nil
	}
	s, err := g.usage(ctx, userID, p)
	if err != nil {
		return p, nil, err
	}
	for _, window := range []struct {
		name  string
		used  int64
		limit *int64
	}{{"daily", s.TodayTokens, s.DailyTokenLimit}, {"monthly", s.MonthTokens, s.MonthlyTokenLimit}} {
		if window.limit != nil && window.used >= *window.limit {
			return p, &LLMQuotaDenial{Code: "LLM_TOKEN_QUOTA_EXCEEDED", Error: "managed model token quota exceeded", UsedTokens: &window.used, LimitTokens: window.limit, Window: window.name}, nil
		}
	}
	return p, nil, nil
}
