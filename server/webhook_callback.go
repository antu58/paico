package main

import (
	"context"

	webhookdriver "github.com/antu58/paico/server/internal/connector/webhook"
)

func validateWebhookCallback(ctx context.Context, url string) error {
	if url == "" {
		return nil
	}
	return webhookdriver.ValidateTarget(ctx, url)
}
