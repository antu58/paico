package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

const (
	userLifecycleSchemaVersion = 1

	userEventCreated  = "user.created"
	userEventUpdated  = "user.updated"
	userEventDisabled = "user.disabled"
	userEventEnabled  = "user.enabled"
	userEventDeleted  = "user.deleted"

	userLifecyclePollInterval      = time.Second
	userLifecycleCleanupInterval   = time.Hour
	userLifecyclePublishedRetain   = 8 * 24 * time.Hour
	userLifecyclePublishTimeout    = 5 * time.Second
	userLifecycleBaseRetryDelay    = time.Second
	userLifecycleMaxRetryDelay     = 5 * time.Minute
	userLifecycleMaxBatchPerWakeup = 50
	userLifecycleMaxErrorLen       = 512
)

type UserLifecycleEventPayload struct {
	SchemaVersion int    `json:"schema_version"`
	EventID       string `json:"event_id"`
	EventType     string `json:"event_type"`
	Issuer        string `json:"issuer"`
	Subject       string `json:"sub"`
	UserID        string `json:"user_id"`
	Name          string `json:"name"`
	Disabled      bool   `json:"disabled"`
	OccurredAt    string `json:"occurred_at"`
}

type UserLifecycleOutboxRecord struct {
	ID            string
	EventType     string
	UserID        string
	Subject       string
	Issuer        string
	Name          string
	Disabled      bool
	OccurredAt    time.Time
	CreatedAt     time.Time
	PublishedAt   *time.Time
	Attempts      int
	NextAttemptAt time.Time
	LastError     string
}

func (r UserLifecycleOutboxRecord) Payload() UserLifecycleEventPayload {
	return UserLifecycleEventPayload{
		SchemaVersion: userLifecycleSchemaVersion,
		EventID:       r.ID,
		EventType:     r.EventType,
		Issuer:        r.Issuer,
		Subject:       r.Subject,
		UserID:        r.UserID,
		Name:          r.Name,
		Disabled:      r.Disabled,
		OccurredAt:    r.OccurredAt.UTC().Format(time.RFC3339),
	}
}

func userUpdateLifecycleEventType(before, after User) (string, bool) {
	switch {
	case !before.Disabled && after.Disabled:
		return userEventDisabled, true
	case before.Disabled && !after.Disabled:
		return userEventEnabled, true
	case before.Name != after.Name ||
		before.Email != after.Email ||
		before.EmailVerified != after.EmailVerified ||
		before.Phone != after.Phone ||
		before.PhoneVerified != after.PhoneVerified ||
		before.IsAdmin != after.IsAdmin:
		return userEventUpdated, true
	default:
		return "", false
	}
}

func userLifecycleRetryDelay(attempts int) time.Duration {
	if attempts <= 1 {
		return userLifecycleBaseRetryDelay
	}
	delay := userLifecycleBaseRetryDelay
	for i := 1; i < attempts; i++ {
		if delay >= userLifecycleMaxRetryDelay/2 {
			return userLifecycleMaxRetryDelay
		}
		delay *= 2
	}
	if delay > userLifecycleMaxRetryDelay {
		return userLifecycleMaxRetryDelay
	}
	return delay
}

func (s *Store) insertUserLifecycleOutboxTx(ctx context.Context, tx *sql.Tx, eventType string, user User, occurredAt time.Time) error {
	now := time.Now().UTC()
	if occurredAt.IsZero() {
		occurredAt = now
	} else {
		occurredAt = occurredAt.UTC()
	}
	id := "uev_" + randomToken(16)
	_, err := tx.ExecContext(ctx, `INSERT INTO user_lifecycle_outbox
		(id, event_type, user_id, subject, issuer, name, disabled, occurred_at, created_at, published_at, attempts, next_attempt_at, last_error)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,NULL,0,$9,'')`,
		id, eventType, user.ID, user.Subject, s.issuer, user.Name, user.Disabled, occurredAt, now)
	return err
}

func (s *Store) notifyUserLifecycleOutbox() {
	if s == nil || s.outboxNotify == nil {
		return
	}
	select {
	case s.outboxNotify <- struct{}{}:
	default:
	}
}

func (s *Store) ProcessNextUserLifecycleOutbox(
	ctx context.Context,
	now time.Time,
	publish func(context.Context, UserLifecycleOutboxRecord) error,
) (bool, error) {
	if now.IsZero() {
		now = time.Now().UTC()
	} else {
		now = now.UTC()
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer tx.Rollback()

	record, err := scanUserLifecycleOutboxRecord(tx.QueryRowContext(ctx, `SELECT
		id, event_type, user_id, subject, issuer, name, disabled, occurred_at, created_at, published_at, attempts, next_attempt_at, last_error
		FROM user_lifecycle_outbox
		WHERE published_at IS NULL AND next_attempt_at <= $1
		ORDER BY next_attempt_at ASC, created_at ASC
		LIMIT 1
		FOR UPDATE SKIP LOCKED`, now))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		return false, err
	}

	publishErr := publish(ctx, record)
	if publishErr != nil {
		if ctx.Err() != nil {
			return false, ctx.Err()
		}
		nextAttempts := record.Attempts + 1
		nextAttemptAt := now.Add(userLifecycleRetryDelay(nextAttempts))
		errMsg := truncateOutboxError(publishErr.Error())
		if _, err := tx.ExecContext(ctx, `UPDATE user_lifecycle_outbox
			SET attempts=$2, next_attempt_at=$3, last_error=$4
			WHERE id=$1`, record.ID, nextAttempts, nextAttemptAt, errMsg); err != nil {
			return true, fmt.Errorf("record outbox failure after publish error (%v): %w", publishErr, err)
		}
		if err := tx.Commit(); err != nil {
			return true, err
		}
		return true, publishErr
	}

	// The event has already been accepted by the broker; use a bounded
	// non-canceled context to mark it published even if shutdown started mid-flight.
	commitCtx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := tx.ExecContext(commitCtx, `UPDATE user_lifecycle_outbox
		SET published_at=$2, last_error=''
		WHERE id=$1`, record.ID, now); err != nil {
		return true, err
	}
	if err := tx.Commit(); err != nil {
		return true, err
	}
	return true, nil
}

func (s *Store) CleanupPublishedUserLifecycleOutbox(ctx context.Context, cutoff time.Time) (int64, error) {
	result, err := s.db.ExecContext(ctx, `DELETE FROM user_lifecycle_outbox
		WHERE published_at IS NOT NULL AND published_at < $1`, cutoff.UTC())
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func scanUserLifecycleOutboxRecord(row scanner) (UserLifecycleOutboxRecord, error) {
	var record UserLifecycleOutboxRecord
	var publishedAt sql.NullTime
	err := row.Scan(
		&record.ID,
		&record.EventType,
		&record.UserID,
		&record.Subject,
		&record.Issuer,
		&record.Name,
		&record.Disabled,
		&record.OccurredAt,
		&record.CreatedAt,
		&publishedAt,
		&record.Attempts,
		&record.NextAttemptAt,
		&record.LastError,
	)
	if err != nil {
		return UserLifecycleOutboxRecord{}, err
	}
	if publishedAt.Valid {
		t := publishedAt.Time
		record.PublishedAt = &t
	}
	return record, nil
}

func truncateOutboxError(msg string) string {
	msg = strings.TrimSpace(msg)
	if len(msg) <= userLifecycleMaxErrorLen {
		return msg
	}
	return msg[:userLifecycleMaxErrorLen]
}

type userLifecyclePublisher interface {
	EnsureReady(ctx context.Context) error
	Publish(ctx context.Context, record UserLifecycleOutboxRecord) error
	Close()
}

type natsJetStreamUserLifecyclePublisher struct {
	busURL      string
	subject     string
	inboxPrefix string

	mu sync.Mutex
	nc *nats.Conn
	js jetstream.JetStream
}

func newNATSJetStreamUserLifecyclePublisher(busURL, subject, inboxPrefix string) *natsJetStreamUserLifecyclePublisher {
	return &natsJetStreamUserLifecyclePublisher{
		busURL:      strings.TrimSpace(busURL),
		subject:     strings.TrimSpace(subject),
		inboxPrefix: strings.TrimSpace(inboxPrefix),
	}
}

func (p *natsJetStreamUserLifecyclePublisher) EnsureReady(ctx context.Context) error {
	_, err := p.jetStream(ctx)
	return err
}

func (p *natsJetStreamUserLifecyclePublisher) jetStream(ctx context.Context) (jetstream.JetStream, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.nc != nil && !p.nc.IsClosed() && p.js != nil {
		return p.js, nil
	}
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	options := []nats.Option{
		nats.Name("identity-provider-user-outbox"),
		nats.MaxReconnects(-1),
		nats.ReconnectWait(2 * time.Second),
		nats.Timeout(userLifecyclePublishTimeout),
	}
	if p.inboxPrefix != "" {
		options = append(options, nats.CustomInboxPrefix(p.inboxPrefix))
	}
	nc, err := nats.Connect(p.busURL, options...)
	if err != nil {
		return nil, err
	}
	js, err := jetstream.New(nc)
	if err != nil {
		nc.Close()
		return nil, err
	}
	p.nc = nc
	p.js = js
	return js, nil
}

func (p *natsJetStreamUserLifecyclePublisher) Publish(ctx context.Context, record UserLifecycleOutboxRecord) error {
	js, err := p.jetStream(ctx)
	if err != nil {
		return err
	}
	body, err := json.Marshal(record.Payload())
	if err != nil {
		return fmt.Errorf("marshal user lifecycle event payload: %w", err)
	}
	msg := nats.NewMsg(p.subject)
	msg.Data = body
	msg.Header.Set(nats.MsgIdHdr, record.ID)
	msg.Header.Set("Content-Type", "application/json")

	pubCtx, cancel := context.WithTimeout(ctx, userLifecyclePublishTimeout)
	defer cancel()
	if _, err := js.PublishMsg(pubCtx, msg); err != nil {
		return err
	}
	return nil
}

func (p *natsJetStreamUserLifecyclePublisher) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.nc != nil {
		p.nc.Close()
		p.nc = nil
		p.js = nil
	}
}

func (a *App) startUserLifecycleOutboxWorker(ctx context.Context) {
	if !a.config.userEventsPublisherConfigured() {
		if strings.TrimSpace(a.config.EventBusURL) != "" || strings.TrimSpace(a.config.UserEventsSubject) != "" {
			log.Printf("user lifecycle outbox worker disabled: both IDENTITY_EVENT_BUS_URL and IDENTITY_USER_EVENTS_SUBJECT must be set")
		}
		return
	}
	publisher := newNATSJetStreamUserLifecyclePublisher(a.config.EventBusURL, a.config.UserEventsSubject, a.config.EventBusInboxPrefix)
	log.Printf("user lifecycle outbox worker started: bus=%s subject=%s", redactEventBusURL(a.config.EventBusURL), a.config.UserEventsSubject)
	go runUserLifecycleOutboxWorker(ctx, a.store, publisher, userLifecyclePollInterval, userLifecycleCleanupInterval)
}

func runUserLifecycleOutboxWorker(
	ctx context.Context,
	store *Store,
	publisher userLifecyclePublisher,
	pollInterval time.Duration,
	cleanupInterval time.Duration,
) {
	defer publisher.Close()

	if pollInterval <= 0 {
		pollInterval = userLifecyclePollInterval
	}
	if cleanupInterval <= 0 {
		cleanupInterval = userLifecycleCleanupInterval
	}

	pollTicker := time.NewTicker(pollInterval)
	defer pollTicker.Stop()
	cleanupTicker := time.NewTicker(cleanupInterval)
	defer cleanupTicker.Stop()

	drain := func() {
		if err := publisher.EnsureReady(ctx); err != nil {
			if ctx.Err() == nil {
				log.Printf("user lifecycle outbox publisher unavailable: %v", err)
			}
			return
		}
		for i := 0; i < userLifecycleMaxBatchPerWakeup; i++ {
			if ctx.Err() != nil {
				return
			}
			processed, err := store.ProcessNextUserLifecycleOutbox(ctx, time.Now().UTC(), publisher.Publish)
			if err != nil {
				if ctx.Err() == nil {
					log.Printf("user lifecycle outbox publish failed: %v", err)
				}
				if !processed {
					return
				}
				continue
			}
			if !processed {
				return
			}
		}
	}

	cleanup := func() {
		if ctx.Err() != nil {
			return
		}
		deleted, err := store.CleanupPublishedUserLifecycleOutbox(ctx, time.Now().UTC().Add(-userLifecyclePublishedRetain))
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("user lifecycle outbox cleanup failed: %v", err)
			}
			return
		}
		if deleted > 0 {
			log.Printf("user lifecycle outbox cleaned %d published records", deleted)
		}
	}

	drain()
	cleanup()

	for {
		select {
		case <-ctx.Done():
			return
		case <-store.outboxNotify:
			drain()
		case <-pollTicker.C:
			drain()
		case <-cleanupTicker.C:
			cleanup()
		}
	}
}

func redactEventBusURL(raw string) string {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return "<invalid-url>"
	}
	if parsed.User != nil {
		if username := parsed.User.Username(); username != "" {
			parsed.User = url.UserPassword(username, "***")
		} else {
			parsed.User = nil
		}
	}
	return parsed.String()
}
