// Package eventrouter binds the event platform's pre-provisioned pull consumer.
// Transport ownership stops at commit/ack; no API, model runtime or SSE dependency.
package eventrouter

import (
	"context"
	"errors"
	"log"
	"time"

	"github.com/nats-io/nats.go"
)

const Stream = "SKIFF_EVENTS"
const Durable = "skiff-event-router-domain-events"

// ErrInvalid identifies a permanent wire/schema violation, not a SQL failure.
var ErrInvalid = errors.New("invalid domain event")

type Handler func(context.Context, *nats.Msg) error

// Run never creates or deletes a durable. Rebind after a broker restart or
// resource restoration; Ack only after the handler's transaction has committed.
func Run(ctx context.Context, js nats.JetStreamContext, handle Handler) {
	for ctx.Err() == nil {
		sub, err := js.PullSubscribe("skiff.events.>", Durable, nats.Bind(Stream, Durable))
		if err == nil {
			err = consume(ctx, sub, handle)
			_ = sub.Unsubscribe()
		}
		if ctx.Err() == nil {
			log.Printf("event router: waiting to rebind: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}

func consume(ctx context.Context, sub *nats.Subscription, handle Handler) error {
	for ctx.Err() == nil {
		msgs, err := sub.Fetch(1, nats.MaxWait(time.Second))
		if errors.Is(err, nats.ErrTimeout) {
			continue
		}
		if err != nil {
			return err
		}
		for _, msg := range msgs {
			err = handle(ctx, msg)
			switch {
			case errors.Is(err, ErrInvalid):
				// Log the sequence for operator inspection/replay, never the payload.
				meta, _ := msg.Metadata()
				log.Printf("event router rejected envelope: %+v", meta)
				if err = msg.Term(); err != nil {
					return err
				}
			case err != nil:
				log.Printf("event router transaction not acknowledged: %v", err) // durable backoff
			default:
				if err = msg.AckSync(); err != nil {
					return err
				}
			}
		}
	}
	return ctx.Err()
}
