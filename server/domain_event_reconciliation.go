package main

import (
	"context"
	"log/slog"
	"time"
)

const workerReceiptBatch = 32

// Walk past damaged rows and busy accounts so they cannot starve later
// completions. Start over after the last page to retry transient failures.
type workerReceiptCursor struct {
	terminal     time.Time
	user, worker string
}

func (a *app) runWorkerReceiptReconciliation(ctx context.Context) {
	age, err := time.ParseDuration(env("WORKER_RECEIPT_RECONCILE_AGE", "45s"))
	if err != nil || age <= 0 {
		age = 45 * time.Second
	}
	ticker := time.NewTicker(10 * time.Second)
	defer ticker.Stop()
	var cursor workerReceiptCursor
	for ctx.Err() == nil {
		scan, cancel := context.WithTimeout(ctx, 8*time.Second)
		err := a.reconcileWorkerReceipts(scan, age, &cursor)
		cancel()
		if err != nil && ctx.Err() == nil {
			slog.Warn("worker receipt scan failed", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (a *app) reconcileWorkerReceipts(ctx context.Context, age time.Duration, cursor *workerReceiptCursor) error {
	// Do not require published_at. Both an unavailable broker and an ACK
	// followed by loss can strand a listener. Keep the original outbox intact
	// for transport retries and independent consumers.
	rows, err := a.db.QueryContext(ctx, `SELECT l.terminal_at,l.user_id,l.worker_id,l.terminal_message_id,
		i.message_id IS NOT NULL,coalesce(o.event_type,''),coalesce(o.subject,''),coalesce(o.created_at,l.terminal_at),coalesce(o.payload,'{}'::jsonb)
		FROM worker_completion_listeners l JOIN users u ON u.id=l.user_id AND u.deleted_at IS NULL
		LEFT JOIN domain_event_inbox i ON i.consumer=$1 AND i.message_id=l.terminal_message_id
		LEFT JOIN domain_event_outbox o ON o.message_id=l.terminal_message_id AND o.user_id=l.user_id AND o.payload->>'worker_id'=l.worker_id
		WHERE l.terminal_at<=statement_timestamp()-$2*interval '1 microsecond'
		AND (l.terminal_at,l.user_id,l.worker_id)>($3,$4,$5)
		ORDER BY l.terminal_at,l.user_id,l.worker_id LIMIT $6`, eventDurable, age.Microseconds(), cursor.terminal, cursor.user, cursor.worker, workerReceiptBatch)
	if err != nil {
		return err
	}
	defer rows.Close()
	type pending struct {
		pos      workerReceiptCursor
		consumed bool
		event    DomainEvent
	}
	var batch []pending
	for rows.Next() {
		var p pending
		e := &p.event
		if err := rows.Scan(&p.pos.terminal, &p.pos.user, &p.pos.worker, &e.MessageID, &p.consumed, &e.Type, &e.Subject, &e.OccurredAt, &e.Data); err != nil {
			return err
		}
		e.UserID, e.Source = p.pos.user, domainEventSource
		batch = append(batch, p)
	}
	if err := rows.Err(); err != nil {
		return err
	}
	router := DomainEventRouter{app: a}
	for _, p := range batch {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		*cursor = p.pos
		e := p.event
		switch {
		case p.consumed:
			slog.Warn("worker listener remains after inbox commit", "message_id", e.MessageID, "worker_id", p.pos.worker, "user_id", e.UserID)
		case !isWorkerTerminalEvent(e.Type) || !e.valid():
			slog.Warn("worker terminal fact missing or invalid", "message_id", e.MessageID, "worker_id", p.pos.worker, "user_id", e.UserID)
		default:
			work, cancel := context.WithTimeout(ctx, time.Second)
			err := router.routeCommitted(work, e)
			cancel()
			if err != nil {
				slog.Warn("worker receipt routing failed", "message_id", e.MessageID, "worker_id", p.pos.worker, "error", err)
			}
		}
	}
	if len(batch) < workerReceiptBatch {
		*cursor = workerReceiptCursor{}
	}
	return nil
}
