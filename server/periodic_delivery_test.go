package main

import (
	"database/sql"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/server/notification"
)

func TestPeriodicDelivery(t *testing.T) {
	for _, mode := range []string{"report", "long", "empty", "host-empty", "silent", "marker", "card", "bare", "envelope", "fenced", "revised", "redacted"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			a, ctx := f.a, f.ctx
			s, _ := queuedOccurrence(t, f, f.p, f.bots[0], mode == "long")
			j, _ := claimScheduleTurn(f)
			d := a.collaborationDispatcher()
			body := "早报：发现 3 条精选"
			question := strings.Repeat("精选", 998) + "继续吗？"
			var runErr error
			switch mode {
			case "long":
				body = strings.Repeat("早报正文。", 1000) + "最终结论"
			case "empty":
				body = "  "
			case "host-empty":
				body = ""
				runErr = turnFailure{modelEmpty, true}
			case "silent":
				body = "无新精选、不打扰。"
			case "marker":
				body = "NO_REPLY"
			case "card":
				args := map[string]any{"to": "owner", "task_id": j.Task, "description": question + "字", "options": []string{"继续", "跳过"}}
				f.action(f.sender, "cards.send", args, 400)
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE task_id=$1)", j.Task)
				args["description"] = question
				op := digest(id())
				for range 2 {
					f.action(f.sender, "cards.send", args, 200, op)
				}
				body = ""
			case "revised":
				a.updateSchedule(ctx, f.p, s.ID, input{"content": mustJSON("new instructions")})
			case "redacted":
				body = "早报：token=synthetic"
			case "fenced":
				body = "```\n" + `{"tool":"cards.send","args":{"description":"private"}}` + "\n```"
			case "bare":
				body = `{"to":"owner","description":"private","options":["yes","no"]}`
			case "envelope":
				body = `{"tool":"cards.send","args":{"to":"owner","description":"private"}}`
			}
			if !d.saveOutcome(j, chatModelReply{Text: body}, runErr) || d.saveOutcome(j, chatModelReply{Text: body}, runErr) {
				t.Fatal("occurrence commit was not unique")
			}
			if mode == "bare" || mode == "envelope" || mode == "fenced" {
				f.fact("SELECT FROM task_cards WHERE id=$1 AND status='failed' AND result_summary NOT LIKE '%private%'", j.ID)
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1) AND NOT EXISTS(SELECT FROM notification_intents)", j.Session)
				return
			}
			if mode == "redacted" {
				f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content=$2", j.Session, "早报：token=[redacted]")
				return
			}
			if mode == "long" {
				f.fact("SELECT FROM ("+cardProjection+" WHERE c.user_id=$1 AND c.task_id=$2 AND c.created_seq>$3 AND c.id=$4) detail WHERE result_summary=$5", j.User, j.Task, 0, j.ID, body)
				var task struct{ Activities []struct{ Summary string } }
				must(json.Unmarshal(a.taskRow(ctx, a.db, j.User, j.Task), &task))
				if len(task.Activities) != 1 || task.Activities[0].Summary != body {
					t.Fatal("activity lost the end of the report")
				}
			}
			f.fact("SELECT FROM scheduled_tasks WHERE id=$1 AND enabled AND status='active' AND last_run_status='succeeded' AND running_at IS NULL AND next_run_at IS NOT NULL", s.ID)
			f.fact("SELECT FROM items WHERE id=$1 AND status NOT IN ('done','canceled')", j.Task)
			var card string
			switch mode {
			case "report", "long":
				f.fact("SELECT FROM session_messages WHERE session_id=$1 HAVING count(*)=1 AND bool_and(role='assistant' AND status='sent' AND content=$2 AND important)", j.Session, body)
			case "card":
				must(a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1 AND session_id=$2 AND kind='task-question' AND status='pending'", j.Task, j.Session).Scan(&card))
				f.fact("SELECT FROM session_messages WHERE session_id=$1 HAVING count(*)=1 AND bool_and(id=$2 AND content=$3)", j.Session, card, question)
			default:
				f.fact("SELECT FROM bot_sessions WHERE id=$1 AND unread_count=0 AND NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1) AND NOT EXISTS(SELECT FROM notification_intents) AND NOT EXISTS(SELECT FROM pending_outputs)", j.Session)
				return
			}
			f.fact("SELECT FROM notification_intents WHERE visible_session_id=$1 HAVING count(*)=1 AND bool_and(logical_turn=$2)", j.Session, j.Turn)
			notification.NewPushDispatcher(t.Context(), a.db, nil)
			queueEventually(t, func() bool {
				return exists(ctx, a.db, "SELECT FROM event_outbox WHERE type='notice.ready' AND resource_id=$1 AND payload->>'bot_id'=$2 HAVING count(*)=1", j.Session, j.Bot)
			})
			next := scheduleFor(ctx, a.db, j.User, s.ID)
			a.scheduler().now = func() time.Time { return *next.NextRunAt }
			if a.scheduler().claim(ctx, scheduleCandidate{UserID: j.User, ID: s.ID}, true) == nil {
				t.Fatal("next occurrence skipped")
			}
			nextJob, _ := claimScheduleTurn(f)
			if nextJob.ID == j.ID || nextJob.Schedule != s.ID || !d.saveOutcome(nextJob, chatModelReply{Text: "NO_REPLY"}, nil) {
				t.Fatal("next occurrence did not run")
			}
			if card != "" {
				tx(ctx, a.db, func(q *sql.Tx) {
					userLock(ctx, q, j.User)
					a.answerTaskQuestion(ctx, q, f.p, j.Session, card, j.Task, "choice-0", "")
				})
				receipt, _ := claimScheduleTurn(f)
				if receipt.Collaboration != card || receipt.Parent != j.ID || receipt.Task != j.Task || !d.saveOutcome(receipt, chatModelReply{Text: "已确认"}, nil) {
					t.Fatal("late answer escaped its original card")
				}
				f.fact("SELECT FROM scheduled_tasks WHERE id=$1 AND enabled AND running_at IS NULL AND last_run_status='succeeded'", s.ID)
			}
		})
	}
}
