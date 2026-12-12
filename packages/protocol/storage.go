package protocol

type CloudStorage struct {
	BotUsedBytes    int64 `json:"bot_used_bytes"`
	WorkerUsedBytes int64 `json:"worker_used_bytes"`
	UsedBytes       int64 `json:"used_bytes"`
	FreeBytes       int64 `json:"free_bytes"`
	QuotaBytes      int64 `json:"quota_bytes"`
}

type LLMUsageSummary struct {
	TodayTokens       int64  `json:"today_tokens"`
	MonthTokens       int64  `json:"month_tokens"`
	DailyTokenLimit   *int64 `json:"daily_token_limit,omitempty"`
	MonthlyTokenLimit *int64 `json:"monthly_token_limit,omitempty"`
	Enabled           bool   `json:"enabled"`
}
