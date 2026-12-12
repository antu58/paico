package main

import (
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
)

func TestReconcileWorkerReceipts(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx := f.a, f.ctx
	terminal := func() DomainEvent {
		worker := f.worker(f.origin, f.bots[0], "desk", "running")
		exec(ctx, a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", worker)
		e := DomainEvent{Source: domainEventSource}
		must(a.db.QueryRowContext(ctx, `UPDATE domain_event_outbox SET published_at=now()
			WHERE event_type='worker.succeeded' AND payload->>'worker_id'=$1
			RETURNING message_id,user_id,event_type,subject,created_at,payload`, worker).
			Scan(&e.MessageID, &e.UserID, &e.Type, &e.Subject, &e.OccurredAt, &e.Data))
		return e
	}
	age := func(e DomainEvent) {
		exec(ctx, a.db, `UPDATE worker_completion_listeners SET terminal_at=now()-interval '2 minutes'
			WHERE terminal_message_id=$1`, e.MessageID)
	}
	reconcile := func() error { return a.reconcileWorkerReceipts(ctx, time.Minute, &workerReceiptCursor{}) }
	assertRecovered := func(e DomainEvent) {
		t.Helper()
		f.fact(`SELECT 1 FROM domain_event_outbox o JOIN domain_event_inbox i USING (message_id)
			WHERE o.message_id=$1 AND i.consumer=$2 AND o.published_at IS NOT NULL
			AND NOT EXISTS(SELECT 1 FROM worker_completion_listeners WHERE terminal_message_id=$1)
			AND (SELECT count(*) FROM bot_collaboration_turns q WHERE q.worker_id=o.payload->>'worker_id'
				AND q.id=md5(o.user_id||':'||q.worker_id||':worker-wake') AND q.created_at=o.created_at)=1`, e.MessageID, eventDurable)
	}
	// PubAck without consumption. A fresh listener must retain its place.
	lost := terminal()
	must(reconcile())
	f.fact(`SELECT 1 FROM worker_completion_listeners WHERE terminal_message_id=$1 AND NOT EXISTS(SELECT 1 FROM domain_event_inbox)`, lost.MessageID)
	age(lost)
	must(reconcile())
	assertRecovered(lost)

	// Race actual wire consumers with repeated sweeps; even a delivery
	// after the receipt has left the queue cannot manufacture another one.
	delayed := terminal()
	age(delayed)
	msg := nats.NewMsg(delayed.Subject)
	msg.Header.Set(nats.MsgIdHdr, delayed.MessageID)
	body, err := wireEvent(delayed)
	must(err)
	msg.Data = body
	router := DomainEventRouter{app: a}
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range 8 {
		wg.Go(func() {
			<-start
			var err error
			if i%2 == 0 {
				err = router.consume(ctx, msg)
			} else {
				err = reconcile()
			}
			if err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	assertRecovered(delayed)
	f.fact(`SELECT 1 WHERE (SELECT count(*) FROM domain_event_inbox)=2 AND (SELECT count(*) FROM bot_collaboration_turns)=2`)
	exec(ctx, a.db, "DELETE FROM bot_collaboration_turns")
	must(router.consume(ctx, msg))

	// Damage after an Inbox commit is not evidence that it is safe to
	// delete a listener. A missing fact cannot synthesize a receipt either.
	consumed, missing := terminal(), terminal()
	age(consumed)
	age(missing)
	exec(ctx, a.db, "INSERT INTO domain_event_inbox(consumer,message_id,subject) VALUES($1,$2,$3)", eventDurable, consumed.MessageID, consumed.Subject)
	exec(ctx, a.db, "DELETE FROM domain_event_outbox WHERE message_id=$1", missing.MessageID)
	must(reconcile())
	f.fact(`SELECT 1 WHERE (SELECT count(*) FROM worker_completion_listeners WHERE terminal_message_id IN ($1,$2))=2
		AND NOT EXISTS(SELECT 1 FROM bot_collaboration_turns)`, consumed.MessageID, missing.MessageID)
}
