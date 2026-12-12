package protocol

// FuelCatalog contains the executor-visible projection of the managed models.
type FuelCatalog struct {
	LLMModelList
	Version   string `json:"version"`
	Available bool   `json:"available"`
}
type FuelGrant struct {
	Policy  ResourcePolicy `json:"policy"`
	Token   string         `json:"fuel_token"`
	Catalog FuelCatalog    `json:"catalog"`
}

type TokenQuota struct {
	Enabled           bool   `json:"enabled"`
	DailyTokenLimit   *int64 `json:"daily_token_limit,omitempty"`
	MonthlyTokenLimit *int64 `json:"monthly_token_limit,omitempty"`
}
type ResourcePolicy struct {
	Plan              string     `json:"plan"`
	StorageQuotaBytes int64      `json:"storage_quota_bytes"`
	TokenQuota        TokenQuota `json:"token_quota"`
}
