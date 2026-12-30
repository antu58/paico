package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Exercise the real trigger, claim, commit, and keyset-read paths. Simulating
// time at the scheduler boundary keeps this deterministic across time zones.
func TestCardScheduleThousandOccurrences(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx := f.a, f.ctx
	d := a.scheduler()
	d.config.jitter = 0
	now := time.Now().UTC().Truncate(time.Second)
	d.now = func() time.Time { return now }
	s := a.createSchedule(ctx, f.p, f.bots[0], input{"schedule_kind": mustJSON("interval"), "interval_seconds": mustJSON(86400), "content": mustJSON("Inspect")})
	c := scheduleCandidate{UserID: f.p.UserID, ID: s.ID}
	queue := a.collaborationDispatcher()
	for n := 0; n < 1000; n++ {
		now = now.Add(24 * time.Hour)
		job := d.claim(ctx, c, true)
		if job == nil {
			t.Fatalf("missing occurrence %d", n)
		}
		if n == 0 && d.claim(ctx, c, true) != nil {
			t.Fatal("duplicate occurrence")
		}
		claim := queue.claim(ctx)
		if claim == nil || claim.ID != job.card || claim.Task != s.TaskID || !queue.saveOutcome(claim, chatModelReply{Text: "NO_REPLY"}, nil) {
			t.Fatalf("wrong occurrence %d", n)
		}
	}
	f.fact("SELECT FROM items HAVING count(*)=1")
	f.fact("SELECT FROM task_cards WHERE task_id=$1 AND schedule_id=$2 AND status='done' AND NOT need_callback HAVING count(*)=1000 AND count(distinct scheduled_for_utc)=1000", s.TaskID, s.ID)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1) AND NOT EXISTS(SELECT FROM notification_intents) AND NOT EXISTS(SELECT FROM task_cards WHERE kind='receipt')", *s.SessionID)
	var cursor int64
	seen := map[string]bool{}
	for {
		path := fmt.Sprintf("/api/v1/tasks?task_id=%s&before_card=%d", s.TaskID, cursor)
		r := httptest.NewRequest("GET", path, nil)
		w := httptest.NewRecorder()
		a.listTasks(w, r.WithContext(context.WithValue(ctx, contextKey{}, f.p)))
		var result struct {
			Cards []struct {
				ID  string
				Seq int64 `json:"created_seq"`
			}
		}
		must(json.Unmarshal(w.Body.Bytes(), &result))
		if len(result.Cards) == 0 {
			break
		}
		if len(result.Cards) > 50 {
			t.Fatal("unbounded page")
		}
		for _, card := range result.Cards {
			if seen[card.ID] || card.Seq <= 0 || cursor != 0 && card.Seq >= cursor {
				t.Fatal("non-monotonic cursor")
			}
			seen[card.ID] = true
			cursor = card.Seq
		}
	}
	if len(seen) != 1000 {
		t.Fatal(len(seen))
	}
}

func TestExpiredApprovalAttention(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, user := f.ctx, f.p.UserID
	mixed := f.a.createChatSession(ctx, f.a.db, f.p, f.bots[0], "Mixed")
	only, old, live := id(), id(), id()
	tx(ctx, f.a.db, func(q *sql.Tx) {
		for _, row := range [][3]string{{f.origin, only, "agent-approval"}, {mixed, old, "agent-approval"}, {mixed, live, "item-decision"}} {
			task := f.a.insertTask(ctx, q, user, f.bots[0], row[0], "doing", input{"title": jsonString(row[2])})
			insertDecision(ctx, q, user, row[0], "", task, row[1], "", map[string]any{"kind": row[2]}, nil, nil)
		}
	})
	f.fact("SELECT FROM bot_sessions WHERE id IN ($1,$2) AND needs_you HAVING count(*)=2", f.origin, mixed)
	for range 2 {
		tx(ctx, f.a.db, func(q *sql.Tx) { expireApprovals(ctx, q, "", "") })
		f.fact("SELECT FROM bot_sessions WHERE id=$1 AND NOT needs_you", f.origin)
		f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", mixed)
		f.fact("SELECT FROM decisions WHERE id IN ($1,$2) AND status='expired' AND revision=2 HAVING count(*)=2", only, old)
		f.fact("SELECT FROM decisions WHERE id=$1 AND status='pending' AND revision=1", live)
	}
}

func TestHistoricalDecisionDisplay(t *testing.T) {
	f := newCollaborationFixture(t)
	user, task := f.p.UserID, id()
	exec(f.ctx, f.a.db, "INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,'Task','canceled')", user, task, f.bots[0], f.origin)
	exec(f.ctx, f.a.db, "INSERT INTO session_messages(id,session_id,role,content) SELECT k,$1,'assistant','' FROM unnest(ARRAY['cancel','deny']) k", f.origin)
	exec(f.ctx, f.a.db, `INSERT INTO decisions(user_id,id,task_id,task_epoch,session_id,kind,target_kind,target_id,target_digest,payload_json,status,revocation_reason)
		SELECT $1,id,$2,1,$3,'worker-decision','worker-decision',id,'fixture','{"card":{"title":"Title","description":"Detail"}}',
		'declined',CASE WHEN id='cancel' THEN 'canceled' END FROM session_messages WHERE session_id=$3 AND id IN ('cancel','deny')`, user, task, f.origin)
	f.fact(`SELECT FROM decisions d WHERE d.status='declined' AND ` + publicCardStatus + `=CASE d.id WHEN 'cancel' THEN 'canceled' ELSE 'denied' END HAVING count(*)=2`)
	f.fact(`SELECT FROM (`+cardProjection+` WHERE c.user_id=$1 AND c.task_id=$2 AND c.kind=$3 AND c.id=$4) card
		WHERE title='Title' AND description='Detail' AND status='done' AND result_summary='declined'`, user, task, "decision", "cancel")
}

var chatCardProjection = cardFields + chatCardDetails

func TestReferenceReceiptProjection(t *testing.T) {
	for _, source := range []string{"device", "pai", "failed", "replyFailed", "hiddenReply"} {
		t.Run(source, func(t *testing.T) {
			f := newCollaborationFixture(t)
			d := f.a.collaborationDispatcher()
			request := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
			task := request["task_id"].(string)
			j, token := f.claim()
			body := "### Evidence\n" + strings.Repeat("| first | second |\n", 120) + "[end](file:///fixture)"
			if source == "pai" {
				d.saveOutcome(j, chatModelReply{Text: body}, nil)
			} else if source == "failed" {
				body = "Permission denied\n" + body
				f.tool(token, "reply_collaboration", map[string]any{"collaboration_id": j.ID, "status": "failed", "summary": body}, 200)
				d.saveOutcome(j, chatModelReply{}, nil)
			} else {
				body = "### Evidence\n| result |\n[file](file:///fixture)"
				worker := f.workerOnTask(f.origin, f.bots[0], "desk", "running", task)
				exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded',log_summary=$2 WHERE id=$1", worker, body)
			}
			if source == "failed" {
				f.fact(`SELECT FROM (SELECT `+publicSessionMessageColumns+` FROM session_messages m`+messageDecision+`
					WHERE m.id=$2) msg WHERE question_card IS NULL AND task_card->>'id'=$3 AND task_card->>'task_id'=$4
					AND task_card->>'status'='failed' AND task_card->>'result_summary' IS NULL`, f.p.UserID, request["origin_message_id"], j.ID, task)
			}
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", f.origin)
			wake, _ := f.claim()
			f.fact("SELECT FROM ("+taskActivities+") c WHERE id=$2 AND receipt_source='reply' AND channel_status='returned'", f.p.UserID, wake.ID)
			f.fact("SELECT FROM ("+taskActivities+") c WHERE id=(SELECT reply_to_card_id FROM task_cards WHERE id=$2) AND channel_status='returned'", f.p.UserID, wake.ID)
			if wake.Kind != "receipt" || wake.Body != body {
				t.Fatal("original not retained for continuation")
			}
			var output map[string]string
			_, data, ok := strings.Cut(wake.Prompt, "\n")
			if !ok || json.Unmarshal([]byte(data), &output) != nil || output["untrusted_"+wake.From+"_output"] != body {
				t.Fatal("missing structured reference")
			}
			read := func() {
				t.Helper()
				var row struct {
					Card struct {
						Description, Reason string
						Summary             *string `json:"result_summary"`
					} `json:"task_card"`
				}
				must(json.Unmarshal(one(f.ctx, f.a.db, "SELECT "+publicSessionMessageColumns+" FROM session_messages m"+messageDecision+" WHERE m.id=(SELECT origin_message_id FROM task_cards WHERE id=$2)", f.p.UserID, wake.ID), &row))
				if row.Card.Description != "" || row.Card.Summary != nil || row.Card.Reason != "" {
					t.Fatal("transcript contains reference or result")
				}
			}
			read()
			req := httptest.NewRequest("GET", "/api/v1/tasks?task_id="+task+"&card_id="+wake.ID, nil)
			res := httptest.NewRecorder()
			f.a.listTasks(res, req.WithContext(context.WithValue(f.ctx, contextKey{}, f.p)))
			var detail struct {
				Cards []struct{ ID, Description string }
			}
			must(json.Unmarshal(res.Body.Bytes(), &detail))
			if len(detail.Cards) != 1 || detail.Cards[0].ID != wake.ID || detail.Cards[0].Description != body {
				t.Fatal("wrong activity detail")
			}
			if source == "hiddenReply" {
				exec(f.ctx, f.a.db, `UPDATE session_messages SET queue_input=queue_input||'{"step_source":true}' WHERE id=(SELECT origin_message_id FROM task_cards WHERE id=$1)`, wake.ID)
				tx(f.ctx, f.a.db, func(q *sql.Tx) { settleCard(f.ctx, q, f.p.UserID, wake.ID, "failed", "HOST_TIMEOUT", false) })
				f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'receipt_feedback' HAVING count(*)=0`, f.origin)
				return
			}
			if source == "replyFailed" {
				exec(f.ctx, f.a.db, "UPDATE agent_nodes SET name='' WHERE user_id=$1 AND id='desk'", f.p.UserID)
				exec(f.ctx, f.a.db, "UPDATE users SET preferred_locale='en-US' WHERE id=$1", f.p.UserID)
				tx(f.ctx, f.a.db, func(q *sql.Tx) { settleCard(f.ctx, q, f.p.UserID, wake.ID, "failed", "CLI_INCOMPLETE", false) })
				read()
				f.fact(`SELECT FROM (SELECT `+publicSessionMessageColumns+` FROM `+visibleMessages+` m`+messageDecision+` WHERE m.session_id=$2) msg
					WHERE task_card->>'receipt_source'='dispatch' AND task_card->>'activity_id'=$3
					AND task_card->>'from_name'='Device' AND task_card->>'title'='Reply processing'
					AND task_card->>'description'='The device replied. Processing the reply was interrupted.'
					HAVING count(*)=1`, f.p.UserID, f.origin, wake.ID)
				f.fact("SELECT FROM ("+taskActivities+") c WHERE id=$2 AND channel_status='receipt_error'", f.p.UserID, wake.ID)
				f.fact("SELECT FROM ("+taskActivities+") c WHERE id=$2 AND channel_status='returned'", f.p.UserID, wake.WorkerID)
				f.fact(`SELECT FROM (SELECT `+publicSessionMessageColumns+` FROM session_messages m`+messageDecision+`
					WHERE m.id=(SELECT origin_message_id FROM task_cards WHERE id=$2)) msg
					WHERE task_card->>'status'='failed' AND task_card->>'outcome'='failed' AND task_card->>'phase'='succeeded'`, f.p.UserID, wake.ID)
				return
			}
			if source == "device" {
				f.fact(`SELECT FROM task_events run JOIN task_events pending USING (task_id)
					WHERE run.activity_id=$1 AND run.event_type='device_run.succeeded'
					AND pending.activity_id=$2 AND pending.event_type='receipt.pending'
					AND run.seq<pending.seq AND run.created_at<=pending.created_at`, wake.WorkerID, wake.ID)
			}
			d.saveOutcome(wake, chatModelReply{Text: "My conclusion."}, nil)
			d.releaseOutputs(f.ctx, time.Now().Add(time.Second))
			read()
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='My conclusion.' HAVING count(*)=1", f.origin)
		})
	}
}

func TestReferenceWithoutReverseEdge(t *testing.T) {
	f := newCollaborationFixture(t)
	request := f.send(f.sender, f.bots[1], map[string]any{"expect_reply": false}, 202)["collaboration"].(map[string]any)
	task := request["task_id"].(string)
	j, _ := f.claim()
	body := "### Evidence\n" + strings.Repeat("work\n", 500)
	f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: body}, nil)
	worker := f.workerOnTask(f.origin, f.bots[0], "desk", "running", task)
	exec(f.ctx, f.a.db, "UPDATE workers SET status='canceled',log_summary='Stopped by owner' WHERE id=$1", worker)
	f.fact("SELECT FROM ("+chatCardProjection+") c WHERE id=$1 AND result_summary IS NULL AND NOT to_jsonb(c) ? 'reason'", worker)
	f.fact("SELECT FROM ("+chatCardProjection+") c WHERE id=$1 AND result_summary IS NULL", j.ID)
	for key, want := range map[string]string{worker: "Stopped by owner", j.ID: body} {
		f.fact("SELECT FROM ("+cardProjection+" WHERE c.user_id=$1 AND c.task_id=$2 AND c.id=$4) d WHERE result_summary=$3", f.p.UserID, task, want, key)
		f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=$1)", key)
	}
}

func TestCardReceiptCannotResetRootBudget(t *testing.T) {
	f := newCollaborationFixture(t)
	d := f.a.collaborationDispatcher()
	f.send(f.sender, f.bots[1], nil, 202)
	j, _ := f.claim()
	d.saveOutcome(j, chatModelReply{Text: "done"}, nil)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", f.origin)
	receipt, token := f.claim()
	if receipt.Kind != "receipt" {
		t.Fatal(receipt.Kind)
	}
	f.send(token, f.bots[1], nil, 409)
	for range 15 {
		f.send(token, f.bots[2], map[string]any{"expect_reply": false}, 202)
	}
	f.send(token, f.bots[3], nil, 409)
	f.fact("SELECT FROM task_cards WHERE root_id=$1 AND depth=2 AND parent_id=$2 HAVING count(*)=15", j.ID, receipt.ID)
	d.saveOutcome(receipt, chatModelReply{Text: "checked"}, nil)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=$1)", receipt.ID)
}

func TestCardOwnerQuestionWithoutPriorTask(t *testing.T) {
	f := newCollaborationFixture(t)
	f.tool(f.sender, "use_action", map[string]any{"action": "cards.send", "input": map[string]any{"to": "owner", "description": "Which option?"}}, 200)
	f.fact("SELECT FROM task_cards c JOIN decisions d USING(user_id,id,task_id) WHERE c.status='pending' AND c.to_kind='owner' AND c.need_callback AND d.kind='task-question' HAVING count(*)=1")
	f.fact("SELECT FROM task_cards WHERE to_kind='owner' AND title='' AND description='' AND result_summary=''")
	for _, query := range []string{
		"UPDATE task_cards SET status='done' WHERE to_kind='owner'",
		"UPDATE task_cards SET result_summary='forged' WHERE to_kind='owner'",
		"UPDATE decisions SET payload_json='{}'",
		"DELETE FROM session_messages WHERE id IN (SELECT id FROM decisions)",
	} {
		if _, err := f.a.db.ExecContext(f.ctx, query); err == nil {
			t.Fatalf("unprotected decision: %s", query)
		}
	}
}

func TestCardCanceledDependencyReleasesParkedParent(t *testing.T) {
	for _, mode := range []string{"reply", "timeout", "disconnect"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			f.send(f.sender, f.bots[1], nil, 202)
			j, token := f.claim()
			child := f.send(token, f.bots[2], nil, 202)["collaboration"].(map[string]any)["id"].(string)
			switch mode {
			case "timeout":
				exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_expires_at=now()-interval '1 second' WHERE id=$1", j.Session)
				f.a.reapForegroundTurns(f.ctx)
			case "disconnect":
				tx(f.ctx, f.a.db, func(tx *sql.Tx) {
					userLock(f.ctx, tx, j.User)
					f.a.loseHost(f.ctx, tx, j.Actor, j.hostJob.host.n)
				})
			default:
				if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "waiting"}, nil) {
					t.Fatal("park")
				}
			}
			f.fact("SELECT FROM task_cards WHERE id=$1 AND status='running' AND turn_id IS NULL AND lease_until IS NULL", j.ID)
			f.a.cancelCollaboration(f.ctx, f.p, nil, child)
			f.fact("SELECT FROM task_cards WHERE root_id=$1 HAVING count(*)=2 AND bool_and(status='canceled')", j.ID)
		})
	}
}

func TestCardExpiredTurnCannotPublishSuccess(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	j, _ := f.claim()
	exec(f.ctx, f.a.db, "UPDATE task_cards SET lease_until=now()-interval '1 second' WHERE id=$1", j.ID)
	if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "late"}, nil) {
		t.Fatal("settle")
	}
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='failed' AND result_summary<>'late'", j.ID)
	f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND NOT need_callback HAVING count(*)=1", j.ID)
}
