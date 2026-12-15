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
	f.fact("SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='running' AND fallback_summary IS NOT NULL", j.Collaboration)
	f.fact("SELECT 1 FROM session_messages WHERE id=$1 AND status='sent' AND error=''", j.ID)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM bot_collaboration_turns)")
	d.resumeUnblocked(ctx)
	if d.claim(ctx) != nil {
		t.Fatal("redispatched while worker running")
	}
	exec(ctx, db, "UPDATE workers SET status='succeeded',log_summary='已回读核验' WHERE id=$1", worker)
	d.resumeUnblocked(ctx)
	receipt, _ := f.claim()
	if receipt.Kind != "worker_receipt" || receipt.WorkerID != worker {
		t.Fatal(receipt)
	}
	if !d.saveOutcome(receipt, chatModelReply{Text: "已回读核验，结果正确"}, nil) {
		t.Fatal("receipt")
	}
	d.saveOutcome(j, chatModelReply{}, errors.New("late failure"))
	f.fact("SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='completed' AND result_summary='已回读核验，结果正确'", j.Collaboration)
	f.fact("SELECT 1 WHERE (SELECT count(*) FROM workers)=1 AND (SELECT count(*) FROM bot_collaboration_turns WHERE kind='receipt')=1")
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
	f.fact("SELECT 1 FROM bot_collaboration_turns WHERE collaboration_id=$1 AND kind='receipt' GROUP BY collaboration_id HAVING count(*)=1", j.Collaboration)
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
	f.fact("SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='running' AND fallback_summary IS NOT NULL", other.Collaboration)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM bot_collaboration_turns WHERE kind='request') AND (SELECT count(*) FROM bot_collaboration_turns WHERE kind='receipt')=1")
}

func TestCollaborationRestartDoesNotReplayMutation(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], map[string]any{"expect_reply": false}, 202)
	j, _ := f.claim()
	exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"effect_attempted":true}'::jsonb WHERE id=$1`, j.ID)
	f.a.recoverChatTurns(f.ctx)
	f.a.recoverCollaborationTurns(f.ctx)
	f.fact("SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='failed'", j.Collaboration)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM bot_collaboration_turns)")
}

func TestCollaborationOneWayRetryAndFence(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.collaborationDispatcher()
	f.send(f.sender, f.bots[1], map[string]any{"expect_reply": false}, 202)
	first, _ := f.claim()
	if !d.saveOutcome(first, chatModelReply{}, storageBusy) {
		t.Fatal("save retry")
	}
	f.fact("SELECT 1 FROM session_messages WHERE id=$1 AND status='queued' AND turn_id IS NULL", first.ID)
	if d.claim(f.ctx) != nil || f.a.foregroundDispatcher().claim(f.ctx) != nil {
		t.Fatal("backoff bypassed or collaboration stolen by foreground")
	}
	exec(f.ctx, f.a.db, "UPDATE bot_collaboration_turns SET available_at=now()")
	retry, _ := f.claim()
	if retry.ID != first.ID || retry.Turn == first.Turn || retry.Attempts != 1 {
		t.Fatal(retry)
	}
	d.saveOutcome(first, chatModelReply{Text: "stale"}, nil)
	d.saveOutcome(retry, chatModelReply{Text: "已接收"}, nil)
	f.fact("SELECT 1 FROM bot_collaborations WHERE id=$1 AND NOT expect_reply AND status='completed' AND result_summary='已接收'", first.Collaboration)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM bot_collaboration_turns) AND (SELECT count(*) FROM session_messages WHERE session_id=$1 AND role='user')=1", first.Session)
	f.send(f.sender, f.bots[2], map[string]any{"expect_reply": false}, 202)
	j, token := f.claim()
	f.a.callsMu.Lock()
	c := f.a.calls[token]
	c.Collaboration, c.Scheduled = true, true
	tx(f.ctx, f.a.db, func(t *sql.Tx) { admitWorkspaceOrigin(f.ctx, t, &c) })
	f.a.calls[token] = c
	f.a.callsMu.Unlock()
	f.tool(token, "update_collaboration_progress", map[string]any{"collaboration_id": j.Collaboration, "progress_note": "已处理"}, 200)
	d.saveOutcome(j, chatModelReply{}, context.DeadlineExceeded)
	f.fact("SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='failed' AND result_summary LIKE '%接收处理失败%'", j.Collaboration)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM bot_collaboration_turns)")
}

func TestCollaborationReceiptBatch(t *testing.T) {
	for _, tc := range []struct {
		mode        string
		group, wait bool
	}{
		{"等两份都回来后统一简答", true, true},
		{"逐个核验，最后统一回复", true, true},
		{"两路都回来后只给我一份统一汇总，不分阶段汇报，不重复总结", true, true},
		{"两路都回来后再统一汇总", true, true},
		{"Wait for both. Send a single report, don't report separately. Do not reply one at a time.", true, true},
		{"先逐个汇报，每完成一个就告诉我", false, false},
		{"不用分批汇报，先逐条回复，最后再统一汇总", false, false},
		{"分阶段逐个汇报", false, false},
		{"请完成两项核验", true, false},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			ctx, db, d := f.ctx, f.a.db, f.a.collaborationDispatcher()
			source := id()
			exec(ctx, db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input) VALUES($1,$2,'user',$3,$4,'{"owner_workbench":true}')`, source, f.origin, tc.mode, f.turn)
			f.send(f.sender, f.bots[1], nil, 202)
			f.send(f.sender, f.bots[2], nil, 202)
			if !tc.group {
				source = ""
			}
			f.fact(`SELECT 1 FROM session_messages m JOIN bot_collaborations c ON c.origin_message_id=m.id
				WHERE m.session_id=$1 HAVING count(*)=2 AND bool_and(coalesce(m.queue_input->>'receipt_group','')=$2)
				AND bool_and(coalesce((m.queue_input->>'receipt_wait')::boolean,false)=$3)`, f.origin, source, tc.wait)
			a, _ := f.claim()
			b, _ := f.claim()
			exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
			d.saveOutcome(a, chatModelReply{Text: "甲结论"}, nil)
			switch {
			case tc.wait:
				if d.claim(ctx) != nil {
					t.Fatal("premature wake")
				}
			case tc.group:
				first, _ := f.claim()
				d.saveOutcome(first, chatModelReply{}, context.DeadlineExceeded)
			}
			d.saveOutcome(b, chatModelReply{Text: "乙结论"}, nil)
			next, _ := f.claim()
			if !tc.group {
				if len(next.batch) != 1 {
					t.Fatal("unexpected merge")
				}
				d.saveOutcome(next, chatModelReply{Text: "甲阶段"}, nil)
				next, _ = f.claim()
			} else if !strings.Contains(next.Prompt, "甲结论") || !strings.Contains(next.Prompt, "乙结论") || len(next.batch) != 2 {
				t.Fatal("incomplete batch", next)
			}
			d.saveOutcome(next, chatModelReply{Text: "最终答复"}, nil)
			exec(ctx, db, "UPDATE bot_collaboration_turns SET available_at=now()")
			if d.claim(ctx) != nil {
				t.Fatal("late duplicate summary")
			}
			f.fact("SELECT 1 FROM session_messages WHERE session_id=$1 AND content='最终答复' GROUP BY session_id HAVING count(*)=1", f.origin)
		})
	}
}

func TestWorkerReceiptFallbackStatusAndLogPrivacy(t *testing.T) {
	var output bytes.Buffer
	prior := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(prior)
	for state, want := range map[string]string{"succeeded": "执行成功", "failed": "执行失败", "canceled": "已取消"} {
		f := newCollaborationFixture(t)
		d := f.a.collaborationDispatcher()
		worker := f.worker(f.origin, f.bots[0], "cloud", "running")
		exec(f.ctx, f.a.db, "UPDATE workers SET status=$2,log_summary='回读结果 token=private-token' WHERE id=$1", worker, state)
		exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
		var last *collaborationJob
		for n := 0; n < receiptMaxAttempts; n++ {
			last, _ = f.claim()
			last.Body = "succeeded stale"
			if !d.saveOutcome(last, chatModelReply{}, errors.New("private-token /tmp/skiff-secret")) {
				t.Fatal("save failed")
			}
			exec(f.ctx, f.a.db, "UPDATE bot_collaboration_turns SET available_at=now()")
		}
		f.fact("SELECT 1 FROM session_messages WHERE session_id=$1 AND role='assistant' AND content LIKE $2 AND content NOT LIKE '%private-token%' AND content NOT LIKE '%任务已完成%'", f.origin, "%"+want+"%回读结果%")
		if !strings.Contains(output.String(), "worker_id="+worker) || !strings.Contains(output.String(), "attempt=3") || strings.Contains(output.String(), "private-token") || strings.Contains(output.String(), "回读结果") || strings.Contains(output.String(), "/tmp/") {
			t.Fatal("missing or unsafe diagnostics")
		}
	}
}
