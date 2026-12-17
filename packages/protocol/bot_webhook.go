package protocol

import "time"

// BotWebhook is the credential-free management and workspace representation.
type BotWebhook struct {
	TrustMode          string               `json:"trust_mode"`
	PolicyRevision     int64                `json:"policy_revision"`
	ID                 string               `json:"id"`
	BotID              string               `json:"bot_id"`
	PublicID           string               `json:"public_id"`
	URL                string               `json:"url"`
	Name               string               `json:"name"`
	Adapter            string               `json:"adapter"`
	Permission         string               `json:"permission"`
	SessionMode        string               `json:"session_mode"`
	CallbackURL        string               `json:"callback_url"`
	RateLimitPerHour   int                  `json:"rate_limit_per_hour"`
	Enabled            bool                 `json:"enabled"`
	SecretHint         string               `json:"secret_hint"`
	LastCalledAt       *time.Time           `json:"last_called_at"`
	LastSignatureValid *bool                `json:"last_signature_valid"`
	LastStatus         string               `json:"last_status"`
	LastSessionID      *string              `json:"last_session_id"`
	TotalCalls         int                  `json:"total_calls"`
	CreatedAt          time.Time            `json:"created_at"`
	UpdatedAt          time.Time            `json:"updated_at"`
	RecentDeliveries   []BotWebhookDelivery `json:"recent_deliveries"`
}

type BotWebhookDelivery struct {
	ID             string     `json:"id"`
	WebhookID      string     `json:"webhook_id"`
	DeliveryID     string     `json:"delivery_id"`
	EventKey       string     `json:"event_key"`
	SessionID      *string    `json:"session_id"`
	Status         string     `json:"status"`
	SignatureValid bool       `json:"signature_valid"`
	IsSample       bool       `json:"is_sample"`
	PayloadPreview string     `json:"payload_preview"`
	ErrorMessage   string     `json:"error_message"`
	CallbackStatus string     `json:"callback_status"`
	CreatedAt      time.Time  `json:"created_at"`
	CompletedAt    *time.Time `json:"completed_at"`
}

// BotWebhookCredential is returned only at creation and explicit rotation.
type BotWebhookCredential struct {
	Webhook    BotWebhook `json:"webhook"`
	Secret     string     `json:"secret"`
	SampleCurl string     `json:"sample_curl"`
}

type BotWebhookAccepted struct {
	TaskID       string `json:"task_id"`
	WebhookID    string `json:"webhook_id"`
	SessionID    string `json:"session_id"`
	Status       string `json:"status"`
	Deduplicated bool   `json:"deduplicated"`
}

type BotWebhookCallback struct {
	Reply       string    `json:"reply,omitempty"`
	TaskID      string    `json:"task_id"`
	WebhookID   string    `json:"webhook_id"`
	EventKey    string    `json:"event_key"`
	SessionID   string    `json:"session_id"`
	Status      string    `json:"status"`
	Summary     string    `json:"summary"`
	CompletedAt time.Time `json:"completed_at"`
}
