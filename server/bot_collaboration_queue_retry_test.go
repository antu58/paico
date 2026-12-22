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

func TestHostedReceiptTimeoutIsTerminal(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, db, d := f.ctx, f.a.db, f.a.collaborationDispatcher()
	f.send(f.sender, f.bots[1], nil, 202)
	request, _ := f.claim()
	if !d.saveOutcome(request, chatModelReply{Text: "原始结论"}, nil) {
		t.Fatal("could not create receipt")
	}
	exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	r := d.claim(ctx)
	if r == nil || r.Kind != "receipt" || !d.saveOutcome(r, chatModelReply{}, context.DeadlineExceeded) {
		t.Fatal("missing receipt failure")
	}
	exec(ctx, db, "UPDATE task_cards SET available_at=now() WHERE id=$1", r.ID)
	if d.claim(ctx) != nil || d.saveOutcome(r, chatModelReply{Text: "late"}, nil) {
		t.Fatal("replayed a failed turn")
	}
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='done' AND result_summary='原始结论'
		AND NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') )
		AND (SELECT count(*) FROM task_cards WHERE target_session_id=$2 AND reply_to_card_id=$1 AND status='failed')=1
		AND NOT EXISTS(SELECT 1 FROM session_messages WHERE content='late')`, request.Collaboration, f.origin)
}

func TestOfflineCardDoesNotBlockQueue(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], map[string]any{"expect_reply": false}, 202)
	f.send(f.sender, f.bots[2], map[string]any{"expect_reply": false}, 202)
	exec(f.ctx, f.a.db, "UPDATE bots SET host_epoch=host_epoch+1 WHERE id=$1", f.bots[1])
	d := f.a.collaborationDispatcher()
	if d.claim(f.ctx) != nil {
		t.Fatal("offline claim")
	}
	f.fact("SELECT FROM task_cards WHERE to_bot_id=$1 AND status='failed' AND attempts=0", f.bots[1])
	if j := d.claim(f.ctx); j == nil || j.Bot != f.bots[2] {
		t.Fatal("offline card starved ready host")
	}
}
