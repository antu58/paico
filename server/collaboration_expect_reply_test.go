package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCollaborationExpectReplyTerminal(t *testing.T) {
	for _, scenario := range []struct {
		name, status string
		mode         any
		reply        bool
		explicit     bool
	}{
		{"default", "completed", nil, true, false},
		{"expected failure", "failed", true, true, false},
		{"one-way completion", "completed", false, false, false},
		{"one-way failure", "failed", false, false, false},
		{"one-way explicit completion", "completed", false, false, true},
		{"one-way explicit failure", "failed", false, false, true},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			f := newCollaborationFixture(t)
			d := f.a.collaborationDispatcher()
			args := map[string]any{}
			if scenario.mode != nil {
				args["expect_reply"] = scenario.mode
			}
			order := f.send(f.sender, f.bots[1], args, 202)["collaboration"].(map[string]any)
			key, target := order["id"], order["target_session_id"]
			if order["expect_reply"] != scenario.reply {
				t.Fatal(order)
			}
			listed := f.tool(f.sender, "list_collaborations", map[string]any{"collaboration_id": key}, 200)["items"].([]any)
			if listed[0].(map[string]any)["expect_reply"] != scenario.reply {
				t.Fatal(listed)
			}
			var dependent any
			if !scenario.reply {
				dependent = f.send(f.sender, f.bots[2], map[string]any{"expect_reply": false, "depends_on_id": key}, 202)["collaboration"].(map[string]any)["id"]
			}
			// Interruption is a path that persists sessionInactiveStatus.
			tx(f.ctx, f.a.db, func(tx *sql.Tx) { f.a.stopChatTurnTx(f.ctx, tx, f.p, f.origin) })
			wantStatus := "idle"
			if scenario.reply {
				wantStatus = "running"
			}
			f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL AND status=$2`, f.origin, wantStatus)
			f.fact(`SELECT 1 FROM (SELECT `+chatSessionColumns+` FROM bot_sessions WHERE id=$1 OR id=$2) s WHERE id=$1 AND status=$3`, f.origin, target, wantStatus)
			f.fact(`SELECT 1 FROM (SELECT `+chatSessionColumns+` FROM bot_sessions WHERE id=$1) s WHERE status='running'`, target)
			j, receiving := f.claim()
			if j.Collaboration != key || d.claim(f.ctx) != nil {
				t.Fatal("dependency ran before its prerequisite")
			}
			if !strings.Contains(j.Prompt, `"expect_reply":`+string(mustJSON(scenario.reply))) || strings.Contains(j.Prompt, "无需向发起派派回传结论") == scenario.reply {
				t.Fatal(j.Prompt)
			}
			// Receiving-session attention must not leak to the origin.
			exec(f.ctx, f.a.db, `UPDATE bot_sessions SET needs_you=true WHERE id=$1`, target)
			f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='waiting_user'`, key)
			f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you=$2`, f.origin, scenario.reply)
			exec(f.ctx, f.a.db, `UPDATE bot_sessions SET needs_you=false WHERE id=$1`, target)
			var outcome error
			summary := "结果已经核对"
			if scenario.explicit {
				f.tool(receiving, "reply_collaboration", map[string]any{"collaboration_id": key, "status": scenario.status, "summary": summary}, 200)
			} else if scenario.status == "failed" {
				outcome = context.DeadlineExceeded
				j.Attempts = receiptMaxAttempts - 1
				summary = "已发出，接收处理失败"
			}
			if !d.saveOutcome(j, chatModelReply{Text: summary}, outcome) {
				t.Fatal("outcome was not persisted")
			}
			f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status=$2 AND result_summary=$3 AND completed_at IS NOT NULL
				AND error_message=CASE WHEN $2='failed' THEN $3 ELSE '' END`, key, scenario.status, summary)
			f.fact(`SELECT 1 FROM session_messages WHERE id=$1 AND question_card->'collaboration' @>
				jsonb_build_object('status',$2::text,'result_summary',$3::text,'expect_reply',$4::boolean)`, order["origin_message_id"], scenario.status, summary, scenario.reply)
			f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you=false AND has_unread=$2 AND active_turn_id IS NULL AND status='idle'`, f.origin, scenario.reply)
			f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND has_unread AND active_turn_id IS NULL`, target)
			if scenario.reply {
				receipt, _ := f.claim()
				if receipt.Kind != "receipt" || receipt.Session != f.origin || receipt.Collaboration != key {
					t.Fatal(receipt)
				}
				return
			}
			next, _ := f.claim()
			if next.Kind != "request" || next.Collaboration != dependent {
				t.Fatal("one-way completion did not unlock the dependent", next)
			}
			if d.claim(f.ctx) != nil || exists(f.ctx, f.a.db, `SELECT 1 FROM bot_collaboration_turns WHERE session_id=$1 AND kind='receipt'`, f.origin) {
				t.Fatal("one-way collaboration woke the sender")
			}
		})
	}
}

func TestCollaborationExpectReplyFollowUpAndIntent(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.collaborationDispatcher()
	for _, bad := range []any{"false", 0, []bool{false}, map[string]bool{"value": false}} {
		f.send(f.sender, f.bots[1], map[string]any{"expect_reply": bad}, 400)
	}
	order := f.send(f.sender, f.bots[1], map[string]any{"expect_reply": false}, 202)["collaboration"].(map[string]any)
	key, target := order["id"], order["target_session_id"]
	j, _ := f.claim()
	if !d.saveOutcome(j, chatModelReply{Text: "Ready"}, nil) {
		t.Fatal("initial completion failed")
	}
	call := f.a.calls[f.sender]
	call.SourceMessageID = id()
	f.a.calls[f.sender] = call
	post := func(op string, overrides map[string]any, status int) map[string]any {
		t.Helper()
		body := map[string]any{"kind": "delegate", "title": "Follow-up", "body": "Check again", "collaboration_id": key}
		for k, v := range overrides {
			body[k] = v
		}
		r := httptest.NewRequest("POST", "/internal/tools/send_to_bot", bytes.NewReader(mustJSON(body)))
		r.Header.Set("Authorization", "Bearer "+f.sender)
		r.Header.Set("X-Skiff-Tool-Operation", digest(op))
		w := httptest.NewRecorder()
		f.a.handler().ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("follow-up %s: %d %s", op, w.Code, w.Body.String())
		}
		if status != 202 {
			return nil
		}
		var response struct{ Collaboration map[string]any }
		must(json.Unmarshal(w.Body.Bytes(), &response))
		if response.Collaboration["id"] != key || response.Collaboration["target_session_id"] != target || response.Collaboration["origin_message_id"] != order["origin_message_id"] {
			t.Fatal(response)
		}
		return response.Collaboration
	}
	if row := post("inherit false", nil, 202); row["expect_reply"] != false || row["status"] != "queued" {
		t.Fatal(row)
	}
	j, _ = f.claim()
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET needs_you=true WHERE id=$1`, target)
	post("wrong route", map[string]any{"expect_reply": true, "to_bot_id": f.bots[2]}, 409)
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND NOT expect_reply`, key)
	if row := post("switch on", map[string]any{"expect_reply": true}, 202); row["expect_reply"] != true || row["status"] != "waiting_user" {
		t.Fatal(row)
	}
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you`, f.origin)
	if row := post("inherit true", map[string]any{"expect_reply": nil}, 202); row["expect_reply"] != true {
		t.Fatal(row)
	}
	if row := post("switch off", map[string]any{"expect_reply": false}, 202); row["expect_reply"] != false {
		t.Fatal(row)
	}
	// Replay an already accepted operation. It must not reset the mode or enqueue another request.
	if row := post("switch on", map[string]any{"expect_reply": true}, 202); row["expect_reply"] != false {
		t.Fatal(row)
	}
	post("switch on", map[string]any{"expect_reply": false}, 409)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND NOT needs_you`, f.origin)
	f.fact(`SELECT 1 WHERE (SELECT count(*) FROM bot_collaboration_turns WHERE collaboration_id=$1 AND turn_id IS NULL)=3`, key)
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET needs_you=false WHERE id=$1`, target)
	if !d.saveOutcome(j, chatModelReply{Text: "First attempt"}, nil) {
		t.Fatal("active follow-up was not persisted")
	}
	for range 3 {
		j, _ := f.claim()
		if j.Kind != "request" || !strings.Contains(j.Prompt, "expect_reply=false") || !d.saveOutcome(j, chatModelReply{Text: "Checked"}, nil) {
			t.Fatal(j)
		}
	}
	if row := post("reopen with receipt", map[string]any{"expect_reply": true}, 202); row["expect_reply"] != true || row["status"] != "queued" {
		t.Fatal(row)
	}
	j, _ = f.claim()
	if strings.Contains(j.Prompt, "expect_reply=false") || !d.saveOutcome(j, chatModelReply{Text: "Receipt due"}, nil) {
		t.Fatal(j)
	}
	f.fact(`SELECT 1 FROM bot_collaboration_turns WHERE collaboration_id=$1 AND kind='receipt' AND turn_id IS NULL`, key)
	post("reopen one way", map[string]any{"expect_reply": false}, 202)
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM bot_collaboration_turns WHERE collaboration_id=$1 AND kind='receipt')`, key)
}

func TestOneWayCollaborationDoesNotBlockParent(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.collaborationDispatcher()
	parent := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)["id"]
	j, token := f.claim()
	child := f.send(token, f.bots[2], map[string]any{"expect_reply": false}, 202)["collaboration"].(map[string]any)
	k, _ := f.claim()
	exec(f.ctx, f.a.db, `UPDATE bot_sessions SET needs_you=true WHERE id=$1`, k.Session)
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND parent_id=$2 AND status='waiting_user'`, child["id"], parent)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND NOT needs_you`, j.Session)
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='running'`, parent)
	if !d.saveOutcome(j, chatModelReply{Text: "Parent finished independently"}, nil) {
		t.Fatal("outcome was not persisted")
	}
	f.fact(`SELECT 1 FROM bot_collaborations WHERE id=$1 AND status='completed' AND fallback_summary IS NULL`, parent)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL AND status='idle' AND NOT needs_you`, j.Session)
}

func TestOneWayCollaborationTargetsAnActiveTask(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.collaborationDispatcher()
	target := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "Original task")
	task := id()
	exec(f.ctx, f.a.db, `INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3),($1,$2,$4)`, f.p.UserID, f.project, f.bots[0], f.bots[1])
	exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,project_id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,$5,'Existing task','doing')`, f.p.UserID, task, f.project, f.bots[1], target)
	order := f.send(f.sender, "", map[string]any{"target_task_id": task, "expect_reply": false}, 202)["collaboration"].(map[string]any)
	if order["target_session_id"] != target || order["expect_reply"] != false {
		t.Fatal(order)
	}
	key := order["id"]
	run := func() {
		t.Helper()
		j, _ := f.claim()
		if !j.Targeted || j.Session != target || j.TargetTask != task || !strings.Contains(j.Prompt, task) || !strings.Contains(j.Prompt, "无需向发起派派回传结论") {
			t.Fatal(j.Prompt)
		}
		if !d.saveOutcome(j, chatModelReply{Text: "Updated the task context"}, nil) {
			t.Fatal("target response not persisted")
		}
		f.fact(`SELECT 1 FROM session_messages WHERE session_id=$1 AND reply_to_message_id=$2 AND role='assistant'`, target, j.ID)
		f.fact(`SELECT 1 FROM items WHERE id=$1 AND status='doing' AND closed_at IS NULL`, task)
	}
	run()
	f.send(f.sender, "", map[string]any{"collaboration_id": key}, 202)
	run()
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM bot_collaboration_turns WHERE collaboration_id=$1 AND kind='receipt')`, key)
}
