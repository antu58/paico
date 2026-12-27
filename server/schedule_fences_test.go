package main

import (
	"database/sql"
	"testing"
	"time"
)

func queuedOccurrence(t *testing.T, f *collaborationFixture, p actor, bot string, manual bool) (scheduledTask, string) {
	t.Helper()
	d := f.a.scheduler()
	now := time.Now()
	d.now = func() time.Time { return now }
	s := f.a.createSchedule(f.ctx, p, bot, input{"schedule_kind": mustJSON("interval"), "interval_seconds": mustJSON(86400), "content": mustJSON("check")})
	if manual {
		tx(f.ctx, f.a.db, func(q *sql.Tx) { f.a.requestScheduleRun(f.ctx, q, p.UserID, s.ID, false) })
	} else {
		now = now.Add(25 * time.Hour)
	}
	j := d.claim(f.ctx, scheduleCandidate{UserID: p.UserID, ID: s.ID}, true)
	if j == nil {
		t.Fatal("no occurrence")
	}
	return s, j.card
}

func TestQueuedOccurrenceWithdrawal(t *testing.T) {
	for _, how := range []string{"task", "rule", "manual", "stale"} {
		t.Run(how, func(t *testing.T) {
			f := newCollaborationFixture(t)
			ctx, a, p := f.ctx, f.a, f.p
			d := a.collaborationDispatcher()
			s, card := queuedOccurrence(t, f, p, f.bots[0], how == "manual")
			exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", *s.SessionID, id())
			if d.claim(ctx) != nil {
				t.Fatal("busy")
			}
			switch how {
			case "task":
				tx(ctx, a.db, func(q *sql.Tx) { userLock(ctx, q, p.UserID); a.changeTask(ctx, q, p, s.TaskID, "", "canceled", nil) })
			case "stale":
				exec(ctx, a.db, "UPDATE scheduled_tasks SET enabled=false,status='paused',next_run_at=NULL WHERE id=$1", s.ID)
			default:
				a.updateSchedule(ctx, p, s.ID, input{"enabled": mustJSON(false)})
			}
			exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", *s.SessionID)
			job := d.claim(ctx)
			if how == "manual" {
				if job == nil || job.ID != card {
					t.Fatal("manual occurrence withdrawn")
				}
				return
			}
			if job != nil {
				t.Fatal("stale occurrence ran")
			}
			if how != "stale" {
				f.fact("SELECT FROM task_cards WHERE id=$1 AND status='canceled' AND started_at IS NULL", card)
				f.fact("SELECT FROM scheduled_tasks WHERE id=$1 AND running_at IS NULL", s.ID)
			}
		})
	}
}

func TestWaitingScheduleDoesNotConsumeSlots(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx := f.a, f.ctx
	d := a.collaborationDispatcher()

	for n := 0; n < 3; n++ {
		p := actor{UserID: id(), Subject: id(), Expires: time.Now().Add(time.Hour)}

		bot := id()
		exec(ctx, a.db, "INSERT INTO users(id,subject) VALUES($1,$2)", p.UserID, p.Subject)
		exec(ctx, a.db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'cloud',$2,'Cloud','cloud')", p.UserID, p.Subject)
		seedTestHost(ctx, a.db, p.UserID)
		exec(ctx, a.db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Pai','file','avatar.webp')", p.UserID, bot)
		a.connectTestHost(t, p)
		for range 2 {
			s, card := queuedOccurrence(t, f, p, bot, false)
			j := d.claim(ctx)
			if j == nil || j.ID != card {
				t.Fatal("starved account", n)
			}
			if n == 2 {
				f.fact("SELECT FROM task_cards WHERE from_kind='schedule' AND status='done' HAVING count(*)=4")
				if !d.saveOutcome(j, chatModelReply{Text: "ok"}, nil) {
					t.Fatal("fifth outcome")
				}
				// Admit all four answers together, then race dispatchers on the
				// same head. A busy claimant must not duplicate a receipt.
				exec(ctx, a.db, "UPDATE decisions SET result_ref=replace(gen_random_uuid()::text,'-',''),answer_json=jsonb_build_object('option_label','ok','custom_input',''),status='accepted',revision=revision+1,decided_at=now(),decided_by='owner:'||user_id WHERE status='pending' AND kind='task-question'")
				seen := map[string]bool{}
				for len(seen) < 4 {
					jobs := make(chan *collaborationJob, 4)
					for range 4 {
						go func() { jobs <- d.claim(ctx) }()
					}
					var resumed []*collaborationJob
					for range 4 {
						if job := <-jobs; job != nil {
							resumed = append(resumed, job)
						}
					}
					if len(resumed) == 0 {
						t.Fatal("no resumable receipt")
					}
					for _, resume := range resumed {
						if seen[resume.ID] || resume.Kind != "receipt" || !d.saveOutcome(resume, chatModelReply{Text: "ok"}, nil) {
							t.Fatal("duplicate/failed resume")
						}
						seen[resume.ID] = true
					}
				}
				f.fact("SELECT FROM scheduled_tasks WHERE running_at IS NULL AND last_run_status='succeeded' HAVING count(*)=5")
				return
			}
			tx(ctx, a.db, func(q *sql.Tx) { a.askTask(ctx, q, p.UserID, s.TaskID, j.Session, "continue?", nil) })
			if !d.saveOutcome(j, chatModelReply{}, nil) {
				t.Fatal("submit owner card")
			}
			f.fact("SELECT FROM scheduled_tasks WHERE id=$1 AND running_at IS NULL AND enabled", s.ID)
		}
	}
}

func TestScheduledReceiptAggregation(t *testing.T) {
	for _, firstFailed := range []bool{true, false} {
		f := newCollaborationFixture(t)
		a, ctx := f.a, f.ctx
		// A one-shot still waits for all owner replies before settlement.
		now := time.Now()
		a.scheduler().now = func() time.Time { return now }
		s := a.createSchedule(ctx, f.p, f.bots[0], input{"schedule_kind": mustJSON("once"), "run_at": mustJSON(now.Add(time.Hour)), "content": mustJSON("check")})
		now = now.Add(2 * time.Hour)
		root := a.scheduler().claim(ctx, scheduleCandidate{UserID: f.p.UserID, ID: s.ID}, true).card
		d := a.collaborationDispatcher()
		j := d.claim(ctx)
		if j == nil || j.ID != root {
			t.Fatal("root")
		}
		for range 2 {
			tx(ctx, a.db, func(q *sql.Tx) { a.askTask(ctx, q, f.p.UserID, s.TaskID, j.Session, "continue?", nil) })
		}
		if !d.saveOutcome(j, chatModelReply{}, nil) {
			t.Fatal("park")
		}
		exec(ctx, a.db, "UPDATE decisions SET result_ref=replace(gen_random_uuid()::text,'-',''),answer_json=jsonb_build_object('option_label','ok','custom_input',''),status='accepted',revision=revision+1,decided_at=now(),decided_by='owner:'||user_id WHERE kind='task-question'")
		for n := 0; n < 2; n++ {
			receipt := d.claim(ctx)
			if receipt == nil || receipt.Kind != "receipt" {
				t.Fatal("receipt")
			}
			var err error
			if firstFailed == (n == 0) {
				err = modelTimeout
				exec(ctx, a.db, "UPDATE task_cards SET effect_attempted=true WHERE id=$1", receipt.ID)
			}
			if !d.saveOutcome(receipt, chatModelReply{Text: "ok"}, err) {
				t.Fatal("save")
			}
		}
		f.fact("SELECT FROM task_cards WHERE id=$1 AND status='failed' AND result_summary<>'' AND result_summary<>'ok'", root)
		f.fact("SELECT FROM scheduled_tasks WHERE id=$1 AND running_at IS NULL AND last_run_status='failed'", s.ID)
	}
}
