package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"time"

	"github.com/antu58/paico/server/eventrouter"
	"github.com/nats-io/nats.go"
)

const eventStream = eventrouter.Stream
const eventDurable = eventrouter.Durable

// The broker topic and Nats-Msg-Id are checked independently of JSON fields.
// Only the manifest's producer identity may publish on these topics.
type eventEnvelope struct {
	Version     string    `json:"specversion"`
	ID          string    `json:"id"`
	Source      string    `json:"source"`
	Type        string    `json:"type"`
	Subject     string    `json:"subject"`
	Time        time.Time `json:"time"`
	ContentType string    `json:"datacontenttype"`
	Data        eventBody `json:"data"`
}
type eventBody struct {
	UserID string          `json:"user_id"`
	Fact   json.RawMessage `json:"fact"`
}

func wireEvent(e DomainEvent) ([]byte, error) {
	if !e.valid() {
		return nil, errors.New("invalid outbox event")
	}
	return json.Marshal(eventEnvelope{"1.0", e.MessageID, e.Source, e.Type + ".v1", e.Subject, e.OccurredAt.UTC(), "application/json", eventBody{e.UserID, e.Data}})
}
func readWireEvent(m *nats.Msg) (DomainEvent, error) {
	var w eventEnvelope
	if json.Unmarshal(m.Data, &w) != nil || w.Version != "1.0" || w.ContentType != "application/json" || !strings.HasSuffix(w.Type, ".v1") || w.Subject != m.Subject || len(m.Header.Values(nats.MsgIdHdr)) != 1 || m.Header.Get(nats.MsgIdHdr) != w.ID {
		return DomainEvent{}, errors.New("invalid event envelope or transport binding")
	}
	e := DomainEvent{w.ID, w.Source, strings.TrimSuffix(w.Type, ".v1"), w.Subject, w.Time, w.Data.UserID, w.Data.Fact}
	if !e.valid() {
		return DomainEvent{}, errors.New("invalid domain fact")
	}
	return e, nil
}
func connectEvents(url, role, user, password string) (*nats.Conn, nats.JetStreamContext, error) {
	if url == "" || user != role || password == "" {
		return nil, nil, errors.New("missing event platform configuration or incorrect service identity")
	}
	nc, err := nats.Connect(url, nats.UserInfo(user, password), nats.Name(role), nats.CustomInboxPrefix("_INBOX."+role), nats.Timeout(2*time.Second), nats.ReconnectWait(time.Second), nats.MaxReconnects(-1), nats.RetryOnFailedConnect(true))
	if err != nil {
		return nil, nil, fmt.Errorf("connect event broker: %w", err)
	}
	js, err := nc.JetStream(nats.MaxWait(2 * time.Second))
	if err != nil {
		nc.Close()
		return nil, nil, err
	}
	return nc, js, nil
}

// Claim a single due row. A crash after PubAck but before Commit republishes
// the same message ID; the durable Inbox is the fence beyond the broker window.
func relayOne(ctx context.Context, db *sql.DB, js nats.JetStreamContext) (bool, error) {
	t, err := db.BeginTx(ctx, nil)
	if err != nil {
		return false, err
	}
	defer t.Rollback()
	var row int64
	var attempts int
	e := DomainEvent{Source: domainEventSource}
	err = t.QueryRowContext(ctx, `SELECT id,message_id,event_type,'skiff.events.'||event_type,created_at,user_id,payload,attempts FROM domain_event_outbox
 WHERE published_at IS NULL AND next_attempt_at<=now() ORDER BY next_attempt_at,id LIMIT 1 FOR UPDATE SKIP LOCKED`).Scan(&row, &e.MessageID, &e.Type, &e.Subject, &e.OccurredAt, &e.UserID, &e.Data, &attempts)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	body, deliveryErr := wireEvent(e)
	if deliveryErr == nil {
		publish, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		_, deliveryErr = js.Publish(e.Subject, body, nats.Context(publish), nats.MsgId(e.MessageID), nats.ExpectStream(eventStream))
	}
	if deliveryErr != nil {
		delay := 1 << min(attempts, 6)
		_, err = t.ExecContext(ctx, `UPDATE domain_event_outbox SET attempts=attempts+1,last_error=$2,next_attempt_at=clock_timestamp()+$3*interval '1 second' WHERE id=$1`, row, deliveryErr.Error(), delay)
	} else {
		_, err = t.ExecContext(ctx, `UPDATE domain_event_outbox SET published_at=clock_timestamp(),attempts=attempts+1,last_error=NULL WHERE id=$1`, row)
	}
	if err != nil {
		return false, err
	}
	return true, t.Commit()
}
func runEventRelay(ctx context.Context, db *sql.DB, js nats.JetStreamContext) {
	ticker := time.NewTicker(250 * time.Millisecond)
	defer ticker.Stop()
	for ctx.Err() == nil {
		worked, err := relayOne(ctx, db, js)
		if err != nil {
			log.Printf("domain outbox relay: %T", err)
		} else if worked {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
