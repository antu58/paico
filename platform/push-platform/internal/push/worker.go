package push

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"
)

// WorkerPool runs background goroutines that claim due deliveries using
// Store.ClaimPendingDeliveries (FOR UPDATE SKIP LOCKED on PostgreSQL),
// execute official channel adapters, retry transient failures with exponential
// backoff, and auto-deactivate invalid device tokens.
type WorkerPool struct {
	service     *Service
	workerCount int
	wg          sync.WaitGroup
}

func NewWorkerPool(service *Service, workerCount int) *WorkerPool {
	if workerCount <= 0 {
		workerCount = 4
	}
	return &WorkerPool{
		service:     service,
		workerCount: workerCount,
	}
}

func (w *WorkerPool) Start(ctx context.Context) {
	for i := 0; i < w.workerCount; i++ {
		w.wg.Add(1)
		go func() {
			defer w.wg.Done()
			w.runWorker(ctx)
		}()
	}
}

func (w *WorkerPool) Wait() {
	w.wg.Wait()
}

func (w *WorkerPool) runWorker(ctx context.Context) {
	ticker := time.NewTicker(w.service.config.WorkerPollInterval)
	defer ticker.Stop()

	for {
		processed, err := w.service.ProcessBatch(ctx, w.service.config.WorkerBatchSize)
		if err != nil && !errors.Is(err, context.Canceled) {
			log.Printf("WARN push worker batch error: %v", err)
		}
		if processed > 0 {
			// Immediately loop to drain backlog without waiting for poll interval.
			select {
			case <-ctx.Done():
				return
			default:
				continue
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-w.service.wakeupCh:
		case <-ticker.C:
		}
	}
}

// ProcessBatch claims up to limit due queued deliveries and executes them synchronously.
// Exported so tests and worker goroutines share the exact same delivery execution path.
func (s *Service) ProcessBatch(ctx context.Context, limit int) (int, error) {
	now := s.now()
	claimed, err := s.store.ClaimPendingDeliveries(ctx, now, limit)
	if err != nil {
		return 0, err
	}
	for _, dlv := range claimed {
		s.executeDelivery(ctx, dlv)
	}
	return len(claimed), nil
}

// Non-template messages may carry one bilingual pair. Resolve it before
// dispatch, never forward the alternatives to a vendor or mutate shared data.
func deliveryMessage(msg Message, locale string) Message {
	v := msg.TemplateVars
	if msg.TemplateCode != "" || len(v) != 4 || v["locale.zh.title"] == "" || v["locale.en.title"] == "" || v["locale.en.body"] == "" || v["locale.zh.body"] == "" {
		return msg
	}
	msg.TemplateVars = nil
	base, _, _ := strings.Cut(strings.ReplaceAll(locale, "_", "-"), "-")
	if base != "" {
		prefix := "locale.en."
		if strings.EqualFold(base, "zh") {
			prefix = "locale.zh."
		}
		msg.Title, msg.Body = v[prefix+"title"], v[prefix+"body"]
	}
	return msg
}

func (s *Service) executeDelivery(ctx context.Context, dlv Delivery) {
	now := s.now()
	msg, err := s.store.GetMessage(ctx, dlv.MessageID)
	if err != nil {
		_ = s.store.UpdateDeliveryResult(ctx, DeliveryUpdate{
			DeliveryID:   dlv.DeliveryID,
			Status:       DeliveryFailed,
			Attempt:      dlv.Attempt + 1,
			NextRetryAt:  now,
			ErrorCode:    "message_load_failed",
			ErrorSummary: truncateSummary(err.Error(), 200),
			UpdatedAt:    now,
		})
		return
	}

	if !msg.ExpiresAt.After(now) {
		_ = s.store.UpdateDeliveryResult(ctx, DeliveryUpdate{
			DeliveryID:   dlv.DeliveryID,
			Status:       DeliveryExpired,
			Attempt:      dlv.Attempt,
			NextRetryAt:  now,
			ErrorCode:    "ttl_expired",
			ErrorSummary: "message TTL expired before delivery",
			UpdatedAt:    now,
		})
		return
	}

	provider, ok := s.providers.Get(dlv.Channel)
	if !ok {
		_ = s.store.UpdateDeliveryResult(ctx, DeliveryUpdate{
			DeliveryID:   dlv.DeliveryID,
			Status:       DeliveryFailed,
			Attempt:      dlv.Attempt + 1,
			NextRetryAt:  now,
			ErrorCode:    "provider_not_registered",
			ErrorSummary: "no provider registered for channel " + string(dlv.Channel),
			UpdatedAt:    now,
		})
		return
	}

	appChannel, err := s.store.GetAppChannel(ctx, dlv.AppID, dlv.Channel)
	if err != nil || !appChannel.Enabled {
		code := "channel_disabled"
		summary := "channel is disabled or not configured for app"
		if err != nil {
			var f *Fault
			if !errors.As(err, &f) || f.Status != http.StatusNotFound {
				code = "channel_load_error"
				summary = truncateSummary(err.Error(), 200)
			}
		}
		_ = s.store.UpdateDeliveryResult(ctx, DeliveryUpdate{
			DeliveryID:   dlv.DeliveryID,
			Status:       DeliveryFailed,
			Attempt:      dlv.Attempt + 1,
			NextRetryAt:  now,
			ErrorCode:    code,
			ErrorSummary: summary,
			UpdatedAt:    now,
		})
		return
	}

	creds := map[string]string{}
	if appChannel.EncryptedCredentials != "" {
		plain, decErr := s.cipher.Decrypt(appChannel.EncryptedCredentials)
		if decErr != nil {
			_ = s.store.UpdateDeliveryResult(ctx, DeliveryUpdate{
				DeliveryID:   dlv.DeliveryID,
				Status:       DeliveryFailed,
				Attempt:      dlv.Attempt + 1,
				NextRetryAt:  now,
				ErrorCode:    "credential_decrypt_failed",
				ErrorSummary: "unable to decrypt channel credentials",
				UpdatedAt:    now,
			})
			return
		}
		_ = json.Unmarshal(plain, &creds)
	}

	var tpl *Template
	if msg.TemplateCode != "" {
		if found, tplErr := s.store.GetTemplate(ctx, dlv.AppID, msg.TemplateCode, dlv.Channel); tplErr == nil {
			tpl = &found
		}
	}

	attempt := dlv.Attempt + 1
	result := provider.Send(ctx, ProviderSendRequest{
		AppChannel:  appChannel,
		Credentials: creds,
		Message:     deliveryMessage(msg, dlv.DeviceLocale),
		Delivery:    dlv,
		Template:    tpl,
	})
	finishedAt := s.now()

	if result.OK() {
		_ = s.store.UpdateDeliveryResult(ctx, DeliveryUpdate{
			DeliveryID:        dlv.DeliveryID,
			Status:            DeliverySent,
			Attempt:           attempt,
			NextRetryAt:       finishedAt,
			ProviderMessageID: result.ProviderMessageID,
			SentAt:            &finishedAt,
			UpdatedAt:         finishedAt,
		})
		return
	}

	if result.InvalidToken {
		reason := result.ErrorCode
		if reason == "" {
			reason = "invalid_token"
		}
		_ = s.store.MarkDeviceInvalid(ctx, dlv.AppID, dlv.DeviceID, dlv.Channel, reason, finishedAt)
		_ = s.store.UpdateDeliveryResult(ctx, DeliveryUpdate{
			DeliveryID:   dlv.DeliveryID,
			Status:       DeliveryFailed,
			Attempt:      attempt,
			NextRetryAt:  finishedAt,
			ErrorCode:    result.ErrorCode,
			ErrorSummary: truncateSummary(result.ErrorSummary, 240),
			UpdatedAt:    finishedAt,
		})
		return
	}

	maxAttempts := dlv.MaxAttempts
	if maxAttempts <= 0 {
		maxAttempts = s.config.MaxRetryAttempts
	}
	if result.Retryable && attempt < maxAttempts {
		delay := s.retryBackoff(attempt, result.RetryAfter)
		nextRetry := finishedAt.Add(delay)
		if !nextRetry.Before(msg.ExpiresAt) {
			_ = s.store.UpdateDeliveryResult(ctx, DeliveryUpdate{
				DeliveryID:   dlv.DeliveryID,
				Status:       DeliveryExpired,
				Attempt:      attempt,
				NextRetryAt:  finishedAt,
				ErrorCode:    result.ErrorCode,
				ErrorSummary: truncateSummary("TTL would expire before next retry: "+result.ErrorSummary, 240),
				UpdatedAt:    finishedAt,
			})
			return
		}
		_ = s.store.UpdateDeliveryResult(ctx, DeliveryUpdate{
			DeliveryID:   dlv.DeliveryID,
			Status:       DeliveryQueued,
			Attempt:      attempt,
			NextRetryAt:  nextRetry,
			ErrorCode:    result.ErrorCode,
			ErrorSummary: truncateSummary(result.ErrorSummary, 240),
			UpdatedAt:    finishedAt,
		})
		return
	}

	_ = s.store.UpdateDeliveryResult(ctx, DeliveryUpdate{
		DeliveryID:   dlv.DeliveryID,
		Status:       DeliveryFailed,
		Attempt:      attempt,
		NextRetryAt:  finishedAt,
		ErrorCode:    result.ErrorCode,
		ErrorSummary: truncateSummary(result.ErrorSummary, 240),
		UpdatedAt:    finishedAt,
	})
}

func (s *Service) retryBackoff(attempt int, retryAfter time.Duration) time.Duration {
	if retryAfter > 0 {
		if retryAfter > s.config.MaxRetryBackoff {
			return s.config.MaxRetryBackoff
		}
		return retryAfter
	}
	backoff := s.config.InitialRetryBackoff
	for i := 1; i < attempt; i++ {
		backoff *= 2
		if backoff >= s.config.MaxRetryBackoff {
			return s.config.MaxRetryBackoff
		}
	}
	return backoff
}
