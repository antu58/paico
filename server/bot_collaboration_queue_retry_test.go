package main

import (
	"context"
	"testing"
)

func TestAgyAuthReceiptSkipsRetries(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.collaborationDispatcher()
	f.send(f.sender, f.bots[1], nil, 202)
	request, _ := f.claim()
	if !d.saveOutcome(request, chatModelReply{Text: "原始结论"}, nil) {
		t.Fatal("could not create receipt")
	}
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	r := d.claim(f.ctx)
	if r == nil || r.Kind != "receipt" || !d.saveOutcome(r, chatModelReply{}, cliAuthRequired) {
		t.Fatal("receipt failure was not committed")
	}
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='done' AND result_summary='原始结论'
		AND NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') )
		AND (SELECT count(*) FROM task_cards WHERE target_session_id=$2 AND reply_to_card_id=$1 AND status='failed')=1`, request.Collaboration, f.origin)
}

func TestOrdinaryCollaborationReceiptRetryBudget(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, db, d := f.ctx, f.a.db, f.a.collaborationDispatcher()
	f.send(f.sender, f.bots[1], nil, 202)
	request, _ := f.claim()
	if !d.saveOutcome(request, chatModelReply{Text: "原始结论"}, nil) {
		t.Fatal("could not create receipt")
	}
	exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	for attempt := range 3 {
		r := d.claim(ctx)
		if r == nil || r.Kind != "receipt" || r.Attempts != attempt {
			t.Fatalf("unexpected attempt %d: %+v", attempt, r)
		}
		if !d.saveOutcome(r, chatModelReply{}, context.DeadlineExceeded) {
			t.Fatal("receipt failure was not committed")
		}
		if d.claim(ctx) != nil {
			t.Fatal("failed receipt claimed without backoff")
		}
		if attempt < 2 {
			f.fact(`SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND id=$1 AND attempts=$2 AND turn_id IS NULL
				AND available_at-now() BETWEEN ($3::int-1)*interval '1 second' AND $3*interval '1 second'`, r.ID, attempt+1, 2<<attempt)
			exec(ctx, db, "UPDATE task_cards SET available_at=now() WHERE id=$1", r.ID)
		} else {
			d.saveOutcome(r, chatModelReply{Text: "late"}, nil)
		}
	}
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='done' AND result_summary='原始结论'
		AND NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') )
		AND (SELECT count(*) FROM task_cards WHERE target_session_id=$2 AND reply_to_card_id=$1 AND status='failed')=1
		AND NOT EXISTS(SELECT 1 FROM session_messages WHERE content='late')`, request.Collaboration, f.origin)
}
