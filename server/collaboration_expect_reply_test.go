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
			if !strings.Contains(j.Prompt, `"expect_reply":`+string(mustJSON(scenario.reply))) || strings.Contains(j.Prompt, "One way. No reply expected") == scenario.reply {
				t.Fatal(j.Prompt)
			}
			// Receiving-session attention must not leak to the origin.
			f.attention(target.(string), true)
			f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='running'`, key)
			f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND needs_you=$2`, f.origin, scenario.reply)
			f.attention(target.(string), false)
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
			want := scenario.status
			if want == "completed" {
				want = "done"
			}
			f.fact(`SELECT FROM task_cards WHERE id=$1 AND status=$2 AND completed_at IS NOT NULL AND result_summary<>'' AND need_callback=$3 AND origin_message_id=$4 AND error_message=CASE WHEN $2='failed' THEN result_summary ELSE '' END`, key, want, scenario.reply, order["origin_message_id"])
			if scenario.explicit || want == "done" {
				f.fact("SELECT FROM task_cards WHERE id=$1 AND result_summary=$2", key, summary)
			}
			f.fact("SELECT FROM bot_sessions WHERE id=$1 AND NOT needs_you AND active_turn_id IS NULL", f.origin)
			f.fact("SELECT FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL", target)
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
			if d.claim(f.ctx) != nil || exists(f.ctx, f.a.db, `SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND target_session_id=$1 AND kind='receipt'`, f.origin) {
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
		if response.Collaboration["id"] == key || response.Collaboration["target_session_id"] != target || response.Collaboration["origin_message_id"] == order["origin_message_id"] {
			t.Fatal(response)
		}
		return response.Collaboration
	}
	first := post("new request", map[string]any{"expect_reply": true}, 202)
	post("wrong route", map[string]any{"expect_reply": true, "to_bot_id": f.bots[2]}, 409)
	if replay := post("new request", map[string]any{"expect_reply": true}, 202); replay["id"] != first["id"] {
		t.Fatal(replay)
	}
	post("new request", map[string]any{"expect_reply": false}, 409)
	j, _ = f.claim()
	if j.Collaboration != first["id"] || !d.saveOutcome(j, chatModelReply{Text: "Receipt due"}, nil) {
		t.Fatal(j)
	}
	post("one way", map[string]any{"expect_reply": false}, 202)
	f.fact("SELECT FROM task_cards WHERE id=$1 AND NOT need_callback AND status='done' AND result_summary='Ready'", key)
	f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND kind='receipt' AND status='pending'", first["id"])
	f.fact("SELECT FROM task_cards WHERE target_session_id=$1 AND kind='request' HAVING count(*)=3", target)
}

func TestOneWayCollaborationDoesNotBlockParent(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.collaborationDispatcher()
	parent := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)["id"]
	j, token := f.claim()
	child := f.send(token, f.bots[2], map[string]any{"expect_reply": false}, 202)["collaboration"].(map[string]any)
	k, _ := f.claim()
	f.attention(k.Session, true)
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND parent_id=$2 AND status='running'`, child["id"], parent)
	f.fact(`SELECT 1 FROM bot_sessions WHERE id=$1 AND NOT needs_you`, j.Session)
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='running'`, parent)
	if !d.saveOutcome(j, chatModelReply{Text: "Parent finished independently"}, nil) {
		t.Fatal("outcome was not persisted")
	}
	f.fact(`SELECT 1 FROM task_cards WHERE id=$1 AND status='done'`, parent)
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
		if !j.Targeted || j.Session != target || j.TargetTask != task || !strings.Contains(j.Prompt, task) || !strings.Contains(j.Prompt, "One way. No reply expected") {
			t.Fatal(j.Prompt)
		}
		if !d.saveOutcome(j, chatModelReply{Text: "Updated the task context"}, nil) {
			t.Fatal("target response not persisted")
		}
		f.fact(`SELECT 1 FROM task_cards WHERE target_session_id=$1 AND id=$2 AND status='done'`, target, j.ID)
		f.fact(`SELECT 1 FROM items WHERE id=$1 AND status='doing' AND closed_at IS NULL`, task)
	}
	run()
	f.send(f.sender, "", map[string]any{"collaboration_id": key}, 202)
	run()
	f.fact(`SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND coalesce(reply_to_card_id,id)=$1 AND kind='receipt')`, key)
}
