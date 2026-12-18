package protocol

import "time"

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
