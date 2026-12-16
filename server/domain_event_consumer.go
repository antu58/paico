package main

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"sync"
	"time"

	"github.com/antu58/paico/server/eventrouter"
	"github.com/lib/pq"
	"github.com/nats-io/nats.go"
)

// Each half owns a separate connection, service identity and reply namespace.
func (a *app) startEventPlatform(ctx context.Context) (func(), error) {
	url := os.Getenv("EVENT_NATS_URL")
	producer, pub, err := connectEvents(url, "skiff-server", os.Getenv("EVENT_NATS_USER"), os.Getenv("EVENT_NATS_PASSWORD"))
	if err != nil {
		return nil, err
	}
	consumer, sub, err := connectEvents(url, "skiff-event-router", os.Getenv("EVENT_ROUTER_NATS_USER"), os.Getenv("EVENT_ROUTER_NATS_PASSWORD"))
	if err != nil {
		producer.Close()
		return nil, err
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() { runEventRelay(ctx, a.db, pub) })
	router := DomainEventRouter{a, eventCooldown()}
	wg.Go(func() { eventrouter.Run(ctx, sub, router.consume) })
	return func() { cancel(); wg.Wait(); producer.Close(); consumer.Close() }, nil
}

func (r DomainEventRouter) consume(ctx context.Context, msg *nats.Msg) error {
	if msg.Subject == identityEventSubject {
		return r.app.consumeIdentityEvent(ctx, msg)
	}
	e, err := readWireEvent(msg)
	if err != nil {
		return eventrouter.ErrInvalid
	}
	return r.routeCommitted(ctx, e)
}

// A late broker delivery and online reconciliation share both the commit
// boundary and the Inbox key. Only the winner needs to wake the queues.
func (r DomainEventRouter) routeCommitted(ctx context.Context, e DomainEvent) (err error) {
	// The shared SQL routing helpers unwind transactions with panic on failure.
	// Do not ack or leak message content into logs on any failed commit.
	defer func() {
		if v := recover(); v != nil {
			if p, ok := v.(*pq.Error); ok {
				err = fmt.Errorf("postgres %s (%s)", p.Code, p.Code.Name())
			} else {
				err = fmt.Errorf("route failed: %T", v)
			}
		}
	}()
	routed := false
	r.app.cloudAgentTx(ctx, func(t *sql.Tx) { routed = r.Route(ctx, t, e, time.Now()) })
	if routed {
		r.app.foregroundDispatcher().signal()
		r.app.collaborationDispatcher().signal()
	}
	return nil
}
