package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"slices"
	"time"
)

const domainEventSource = "urn:skiff:core"

// DomainEvent is a committed business fact, not a command or a UI/SSE
// invalidation. The stable message ID survives transport retries.
type DomainEvent struct {
	MessageID  string          `json:"message_id"`
	Source     string          `json:"source"`
	Type       string          `json:"type"`
	Subject    string          `json:"subject"`
	OccurredAt time.Time       `json:"occurred_at"`
	UserID     string          `json:"user_id"`
	Data       json.RawMessage `json:"data"`
}

var workerEventTypes = []string{"worker.dispatched", "worker.waiting_user", "worker.succeeded", "worker.failed", "worker.canceled"}

var deviceEventTypes = []string{"device.joined", "device.offline", "device.online"}
var eventDeviceTypes = []string{"desktop", "server", "ios", "android", "cloud"}

func notifyDeviceJoined(ctx context.Context, t *sql.Tx, user, node string) {
	res, err := t.ExecContext(ctx, `UPDATE agent_nodes SET joined_notified_at=clock_timestamp() WHERE user_id=$1 AND id=$2 AND online AND joined_notified_at IS NULL`, user, node)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	if n == 1 {
		enqueueDeviceEvent(ctx, t, user, node, "device.joined")
	}
}

func backgroundSystemSource(raw json.RawMessage) bool {
	var source struct{ Kind string }
	return json.Unmarshal(raw, &source) == nil && (source.Kind == "business_event" || source.Kind == "schedule")
}

func (e DomainEvent) valid() bool {
	if e.MessageID == "" || e.UserID == "" || e.OccurredAt.IsZero() || e.Source != domainEventSource || e.Subject != "skiff.events."+e.Type {
		return false
	}
	var scope struct {
		NodeID     string `json:"node_id"`
		DeviceType string `json:"device_type"`
		WorkerID   string `json:"worker_id"`
		Status     string `json:"status"`
	}
	if json.Unmarshal(e.Data, &scope) != nil || scope.NodeID == "" {
		return false
	}
	return (slices.Contains(deviceEventTypes, e.Type) && slices.Contains(eventDeviceTypes, scope.DeviceType)) ||
		(slices.Contains(workerEventTypes, e.Type) && scope.WorkerID != "" && (e.Type == "worker.dispatched" || e.Type == "worker."+scope.Status))
}

// Device writes and the Worker state trigger share one transactional outbox.
type DomainEventPublisher interface {
	Publish(context.Context, *sql.Tx, DomainEvent) error
}

type postgresDomainEventPublisher struct{}

func (postgresDomainEventPublisher) Publish(ctx context.Context, t *sql.Tx, e DomainEvent) error {
	if !e.valid() {
		return fmt.Errorf("invalid domain event")
	}
	// Worker state changes also use this database function, including
	// transitions initiated by SQL reconciliation and startup recovery.
	_, err := t.ExecContext(ctx, `SELECT skiff_publish_domain_event($1,$2,$3,$4,$5::jsonb)`, e.MessageID, e.Type, e.UserID, e.OccurredAt, string(e.Data))
	return err
}

var domainEventPublisher DomainEventPublisher = postgresDomainEventPublisher{}

const discoveredEngines = `ARRAY(SELECT p->>'engine' FROM jsonb_array_elements(n.agent_probes) WITH ORDINALITY a(p,k) WHERE p @> '{"found":true}' ORDER BY k)`

// Snapshot after registration/probes/agent readiness updates, in the same
// transaction as the device state transition. Facts exist without subscribers.
func enqueueDeviceEvent(ctx context.Context, t *sql.Tx, user, node, kind string) {
	var data json.RawMessage
	var occurred time.Time
	must(t.QueryRowContext(ctx, `SELECT jsonb_build_object('node_id',n.id,'device_type',n.device_type,
		'name',COALESCE(NULLIF(n.alias,''),n.name),'os_version',n.os_version,'discovered',`+discoveredEngines+`,
		'enabled',COALESCE((SELECT jsonb_agg(a.engine ORDER BY a.engine) FROM node_agents a WHERE a.user_id=n.user_id AND a.node_id=n.id AND a.enabled),'[]'::jsonb)),clock_timestamp()
		FROM agent_nodes n WHERE n.user_id=$1 AND n.id=$2`, user, node).Scan(&data, &occurred))
	must(domainEventPublisher.Publish(ctx, t, DomainEvent{id(), domainEventSource, kind, "skiff.events." + kind, occurred, user, data}))
}

// DomainEventRouter handles only committed facts. Transport delivery, ACK and
// outbox removal are outside Route; the Inbox and queued work are atomic.
type DomainEventRouter struct {
	app      *app
	cooldown time.Duration
}

func (r DomainEventRouter) Route(ctx context.Context, t *sql.Tx, e DomainEvent, now time.Time) bool {
	require(e.valid(), 400, "invalid domain event")
	userLock(ctx, t, e.UserID)
	res, err := t.ExecContext(ctx, `INSERT INTO domain_event_inbox(consumer,message_id,subject) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, eventDurable, e.MessageID, e.Subject)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	if n == 0 || !activeUser(ctx, t, e.UserID) {
		return false
	}
	// Business facts are not commands. Identity deletion uses the same durable consumer.
	return true
}

// Without a broker, PostgreSQL itself is the transport. Removing the outbox fact
// and applying its Inbox receipt happen in the same transaction.
func (a *app) dispatchDomainEvent(ctx context.Context, now time.Time, cooldown time.Duration) bool {
	e := DomainEvent{Source: domainEventSource}
	err := a.db.QueryRowContext(ctx, "SELECT message_id,user_id FROM domain_event_outbox WHERE published_at IS NULL ORDER BY created_at,id LIMIT 1").Scan(&e.MessageID, &e.UserID)
	if err == sql.ErrNoRows {
		return false
	}
	must(err)
	a.cloudAgentTx(ctx, func(t *sql.Tx) {
		userLock(ctx, t, e.UserID)
		err := t.QueryRowContext(ctx, `SELECT event_type,'skiff.events.'||event_type,created_at,payload FROM domain_event_outbox WHERE message_id=$1 AND published_at IS NULL FOR UPDATE`, e.MessageID).
			Scan(&e.Type, &e.Subject, &e.OccurredAt, &e.Data)
		if err == sql.ErrNoRows {
			return
		}
		must(err)
		DomainEventRouter{a, cooldown}.Route(ctx, t, e, now)
		exec(ctx, t, "DELETE FROM domain_event_outbox WHERE message_id=$1", e.MessageID)
	})
	return true
}

func (a *app) runDomainEvents(ctx context.Context) {
	const cooldown = 0
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for ctx.Err() == nil {
		worked := func() (worked bool) {
			defer func() {
				if v := recover(); v != nil && ctx.Err() == nil {
					log.Printf("domain event queue: %T", v)
				}
			}()
			return a.dispatchDomainEvent(ctx, time.Now(), cooldown)
		}()
		if worked {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
