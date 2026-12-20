package main

import (
	"bytes"
	"context"
	"database/sql"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestCollaborationRequestFailureAfterDispatch(t *testing.T) {
	f := newCollaborationFixture(t)
	d, db, ctx := f.a.collaborationDispatcher(), f.a.db, f.ctx
	f.send(f.sender, f.bots[1], nil, 202)
	j, token := f.claim()
	worker := f.worker(j.Session, j.Bot, "cloud", "running")
	exec(ctx, db, "UPDATE workers SET collaboration_id=$2 WHERE id=$1", worker, j.Collaboration)
	f.tool(token, "reply_collaboration", map[string]any{"collaboration_id": j.Collaboration, "status": "failed", "summary": "尚无回执"}, 409)
	if !d.saveOutcome(j, chatModelReply{}, context.DeadlineExceeded) {
		t.Fatal("handoff")
	}
	f.fact("SELECT 1 FROM task_cards WHERE id=$1 AND status='running'", j.Collaboration)
	f.fact("SELECT 1 FROM session_messages WHERE id=$1 AND status='sent' AND error=''", j.ID)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status='pending')")
	if d.claim(ctx) != nil {
		t.Fatal("redispatched while worker running")
	}
	exec(ctx, db, "UPDATE workers SET status='succeeded',log_summary='已回读核验' WHERE id=$1", worker)
	receipt, _ := f.claim()
	if receipt.Kind != "receipt" || receipt.WorkerID != worker {
		t.Fatal(receipt)
	}
	if !d.saveOutcome(receipt, chatModelReply{Text: "已回读核验，结果正确"}, nil) {
		t.Fatal("receipt")
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND content<>'')", receipt.Session, receipt.Turn)
	d.saveOutcome(j, chatModelReply{}, errors.New("late failure"))
	f.fact("SELECT 1 FROM task_cards WHERE id=$1 AND status='done' AND result_summary='已回读核验，结果正确'", j.Collaboration)
	f.fact("SELECT 1 WHERE (SELECT count(*) FROM workers)=1 AND (SELECT count(*) FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND kind='receipt')=1")
	exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	final, _ := f.claim()
	if !strings.Contains(final.Body, "结果正确") || !d.saveOutcome(final, chatModelReply{Text: "结果正确"}, nil) {
		t.Fatal(final)
	}
	if d.claim(ctx) != nil {
		t.Fatal("duplicate wake")
	}
}

func TestCollaborationExplicitReplySurvivesClosingFailure(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	j, token := f.claim()
	f.tool(token, "reply_collaboration", map[string]any{"collaboration_id": j.Collaboration, "status": "completed", "summary": "已交付"}, 200)
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{}, context.DeadlineExceeded) {
		t.Fatal("closing failure")
	}
	f.fact("SELECT 1 FROM session_messages WHERE id=$1 AND status='sent' AND error=''", j.ID)
	f.fact("SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND coalesce(reply_to_card_id,id)=$1 AND kind='receipt' GROUP BY coalesce(reply_to_card_id,id) HAVING count(*)=1", j.Collaboration)
}

func TestCollaborationClosingRecovery(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	f.send(f.sender, f.bots[2], nil, 202)
	j, token := f.claim()
	f.tool(token, "reply_collaboration", map[string]any{"collaboration_id": j.Collaboration, "status": "completed", "summary": "已交付"}, 200)
	other, _ := f.claim()
	worker := f.worker(other.Session, other.Bot, "cloud", "running")
	exec(f.ctx, f.a.db, "UPDATE workers SET collaboration_id=$2 WHERE id=$1", worker, other.Collaboration)
	f.a.recoverChatTurns(f.ctx)
	f.a.recoverCollaborationTurns(f.ctx)
	f.fact("SELECT 1 FROM session_messages WHERE id IN ($1,$2) AND status='sent' AND error='' HAVING count(*)=2", j.ID, other.ID)
	f.fact("SELECT 1 FROM task_cards WHERE id=$1 AND status='running'", other.Collaboration)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status='pending' AND kind='request') AND (SELECT count(*) FROM task_cards WHERE kind='receipt')=1")
}

func TestCollaborationRestartDoesNotReplayMutation(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], map[string]any{"expect_reply": false}, 202)
	j, _ := f.claim()
	exec(f.ctx, f.a.db, `UPDATE task_cards SET effect_attempted=true WHERE id=$1`, j.ID)
	f.a.recoverChatTurns(f.ctx)
	f.a.recoverCollaborationTurns(f.ctx)
	f.fact("SELECT 1 FROM task_cards WHERE id=$1 AND status='failed'", j.Collaboration)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') )")
}

func TestCollaborationOneWayRetryAndFence(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.collaborationDispatcher()
	f.send(f.sender, f.bots[1], map[string]any{"expect_reply": false}, 202)
	first, _ := f.claim()
	if !d.saveOutcome(first, chatModelReply{}, storageBusy) {
		t.Fatal("save retry")
	}
	f.fact("SELECT 1 FROM task_cards WHERE id=$1 AND status='pending' AND turn_id IS NULL", first.ID)
	if d.claim(f.ctx) != nil || f.a.foregroundDispatcher().claim(f.ctx) != nil {
		t.Fatal("backoff bypassed or collaboration stolen by foreground")
	}
	exec(f.ctx, f.a.db, "UPDATE task_cards SET available_at=now() WHERE to_kind='pai'")
	retry, _ := f.claim()
	if retry.ID != first.ID || retry.Turn == first.Turn || retry.Attempts != 1 {
		t.Fatal(retry)
	}
	d.saveOutcome(first, chatModelReply{Text: "stale"}, nil)
	d.saveOutcome(retry, chatModelReply{Text: "已接收"}, nil)
	f.fact("SELECT 1 FROM task_cards WHERE id=$1 AND NOT need_callback AND status='done' AND result_summary='已接收'", first.Collaboration)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') ) AND (SELECT count(*) FROM session_messages WHERE session_id=$1 AND role='user')=0", first.Session)
	f.send(f.sender, f.bots[2], map[string]any{"expect_reply": false}, 202)
	j, token := f.claim()
	f.a.callsMu.Lock()
	c := f.a.calls[token]
	c.Collaboration, c.Scheduled = true, true
	tx(f.ctx, f.a.db, func(t *sql.Tx) { admitWorkspaceOrigin(f.ctx, t, &c) })
	f.a.calls[token] = c
	f.a.callsMu.Unlock()
	exec(f.ctx, f.a.db, "UPDATE task_cards SET effect_attempted=true WHERE id=$1", j.ID)
	d.saveOutcome(j, chatModelReply{}, context.DeadlineExceeded)
	f.fact("SELECT 1 FROM task_cards WHERE id=$1 AND status='failed' AND result_summary<>''", j.Collaboration)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') )")
}

func TestIndependentReceipts(t *testing.T) {
	f := newCollaborationFixture(t)
	for _, b := range f.bots[1:3] {
		f.send(f.sender, b, nil, 202)
	}
	for _, answer := range []string{"甲", "乙"} {
		j, _ := f.claim()
		f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: answer}, nil)
	}
	f.fact("SELECT FROM task_cards WHERE kind='receipt' AND status='pending' AND NOT need_callback HAVING count(distinct reply_to_card_id)=2")
}
func TestWorkerReceiptFallbackStatusAndLogPrivacy(t *testing.T) {
	var output bytes.Buffer
	prior := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(prior)
	for _, state := range []string{"succeeded", "failed", "canceled"} {
		f := newCollaborationFixture(t)
		d := f.a.collaborationDispatcher()
		worker := f.worker(f.origin, f.bots[0], "cloud", "running")
		exec(f.ctx, f.a.db, "UPDATE workers SET status=$2,log_summary='回读结果 token=private-token' WHERE id=$1", worker, state)
		exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
		if state == "canceled" {
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=$1)", worker)
			continue
		}
		var last *collaborationJob
		for n := 0; n < receiptMaxAttempts; n++ {
			last, _ = f.claim()
			last.Body = "succeeded stale"
			if !d.saveOutcome(last, chatModelReply{}, errors.New("private-token /tmp/skiff-secret")) {
				t.Fatal("save failed")
			}
			exec(f.ctx, f.a.db, "UPDATE task_cards SET available_at=now() WHERE to_kind='pai'")
		}
		f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND description LIKE '%回读结果%' AND description NOT LIKE '%private-token%' AND status='failed'", worker)
		if !strings.Contains(output.String(), "worker_id="+worker) || !strings.Contains(output.String(), "attempt=3") || strings.Contains(output.String(), "private-token") || strings.Contains(output.String(), "回读结果") || strings.Contains(output.String(), "/tmp/") {
			t.Fatal("missing or unsafe diagnostics")
		}
	}
}
