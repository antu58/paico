package main

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"
)

func drainDomainEvents(ctx context.Context, a *app) {
	for a.dispatchDomainEvent(ctx, time.Now(), 5*time.Minute) {
	}
}

func TestWorkerDomainFactAndReceipt(t *testing.T) {
	for _, tc := range []struct {
		status string
		fails  bool
		legacy bool
	}{
		{status: "succeeded"}, {status: "failed", fails: true}, {status: "canceled", legacy: true},
	} {
		t.Run(tc.status, func(t *testing.T) {
			f := newCollaborationFixture(t)
			a, ctx := f.a, f.ctx
			worker := f.worker(f.origin, f.bots[0], "desk", "running")
			f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='running'`, worker)
			f.fact(`SELECT 1 FROM domain_event_outbox WHERE event_type='worker.dispatched' AND payload->>'worker_id'=$1 AND payload->>'session_id'=$2`, worker, f.origin)
			tx1, err := a.db.BeginTx(ctx, nil)
			must(err)
			exec(ctx, tx1, "UPDATE workers SET status='succeeded' WHERE id=$1", worker)
			must(tx1.Rollback())
			f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM domain_event_outbox WHERE event_type='worker.succeeded')`)
			exec(ctx, a.db, `UPDATE workers SET status='waiting_user',pending_question='{}',pending_question_id=$2 WHERE id=$1`, worker, id())
			f.fact(`SELECT 1 FROM domain_event_outbox WHERE event_type='worker.waiting_user' AND payload->>'worker_id'=$1`, worker)
			exec(ctx, a.db, `UPDATE workers SET status=$2,log_summary='result',pending_question=NULL,pending_question_id=NULL WHERE id=$1`, worker, tc.status)
			exec(ctx, a.db, `UPDATE workers SET status=$2 WHERE id=$1`, worker, tc.status)
			var e DomainEvent
			must(a.db.QueryRow(`SELECT message_id,'urn:skiff:core',event_type,'skiff.events.'||event_type,created_at,user_id,payload FROM domain_event_outbox WHERE event_type=$1`, "worker."+tc.status).Scan(&e.MessageID, &e.Source, &e.Type, &e.Subject, &e.OccurredAt, &e.UserID, &e.Data))
			if !e.valid() || e.UserID != f.p.UserID {
				t.Fatalf("invalid fact: %+v", e)
			}
			f.fact(`SELECT 1 WHERE (SELECT count(*) FROM domain_event_outbox)=3`)
			exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
			if tc.legacy {
				f.fact("SELECT 1 WHERE NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=$1)", worker)
				return
			}
			f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND NOT need_callback HAVING count(*)=1", worker)
			drainDomainEvents(ctx, a)

			d := a.collaborationDispatcher()
			for i := 0; ; i++ {
				j := d.claim(ctx)
				if j == nil || j.Kind != "receipt" || j.WorkerID != worker || j.Attempts != i {
					t.Fatalf("attempt %d: %+v", i, j)
				}
				var failure error
				if tc.fails {
					failure = errors.New("test model unavailable")
				}
				if !d.saveOutcome(j, chatModelReply{Text: "派派的答复"}, failure) {
					t.Fatal("outcome not committed")
				}
				if !tc.fails || i+1 == receiptMaxAttempts {
					// Replayed outcome and transport delivery after queue acknowledgement.
					d.saveOutcome(j, chatModelReply{Text: "late"}, failure)
					tx(ctx, a.db, func(t *sql.Tx) { DomainEventRouter{a, time.Minute}.Route(ctx, t, e, time.Now()) })
					break
				}
				f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant' AND content<>'')`, f.origin)
				exec(ctx, a.db, "UPDATE task_cards SET available_at=now() WHERE id=$1", j.ID)
			}
			if d.claim(ctx) != nil {
				t.Fatal("redelivery woke the Pai again")
			}
			if tc.fails {
				f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND status='failed' AND description='result'", worker)
			} else {
				f.fact(`SELECT 1 FROM session_messages WHERE session_id=$1 AND content='派派的答复' AND turn_id IS NOT NULL`, f.origin)
			}
		})
	}
}
