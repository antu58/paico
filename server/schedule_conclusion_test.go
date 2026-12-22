package main

import (
	"database/sql"
	"strings"
	"testing"
	"time"
)

func claimScheduleTurn(f *collaborationFixture) (*collaborationJob, string) {
	f.t.Helper()
	j, _ := f.claim()
	memoryContinuation(f, j.Bot, j.Session, j.Turn, j.ID, j.Schedule == "")
	probe := "schedule_turn_valid"
	if j.Schedule == "" {
		probe = "collaboration_turn_valid"
	}
	f.tool(f.sender, probe, nil, 204)
	return j, probe
}

func onceTurn(f *collaborationFixture) *collaborationJob {
	f.t.Helper()
	d := f.a.scheduler()
	now := time.Now()
	d.now = func() time.Time { return now }
	s := f.a.createSchedule(f.ctx, f.p, f.bots[0], input{"schedule_kind": mustJSON("once"), "run_at": mustJSON(now.Add(time.Hour)), "content": mustJSON("check")})
	now = now.Add(2 * time.Hour)
	occurrence := d.claim(f.ctx, scheduleCandidate{UserID: f.p.UserID, ID: s.ID}, true)
	j, _ := claimScheduleTurn(f)
	if occurrence == nil || occurrence.card != j.ID || j.Task != s.TaskID || j.Session != *s.SessionID {
		f.t.Fatal("wrong occurrence")
	}
	return j
}

func Test653ScheduleConclusion(t *testing.T) {
	for _, mode := range []string{"root", "device", "silent", "device-silent", "no-closure", "device-no-closure"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			root := onceTurn(f)
			d := f.a.collaborationDispatcher()
			j, probe := root, "schedule_turn_valid"
			if strings.HasPrefix(mode, "device") {
				worker := runtimeDeviceDispatcher(t, f)(f.sender, "check")
				if !d.saveOutcome(root, chatModelReply{Text: "delegated"}, nil) {
					t.Fatal("park root")
				}
				exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded',log_summary='verified' WHERE id=$1", worker)
				j, probe = claimScheduleTurn(f)
				if j.WorkerID != worker || j.Kind != "receipt" || j.Parent != root.ID || j.Task != root.Task || j.Session != root.Session {
					t.Fatal("wrong device receipt")
				}
				f.fact("SELECT FROM task_cards WHERE id=$1 AND root_id=$2 AND origin='schedule'", j.ID, root.ID)
			}
			closed := !strings.HasSuffix(mode, "no-closure")
			if closed {
				f.tool(f.sender, "use_action", map[string]any{"action": "tasks.update", "input": map[string]string{"task_id": j.Task, "status": "done"}}, 200)
				f.tool(f.sender, "use_action", map[string]any{"action": "tasks.update", "input": map[string]string{"task_id": j.Task, "summary": "late"}}, 403)
				f.tool(f.sender, probe, nil, 403)
			}
			f.tool(f.sender, probe, map[string]any{"commit": true}, 204)
			body := strings.Repeat("完整结论。", 320) + "尾部"
			if strings.HasSuffix(mode, "silent") {
				body = ""
			}
			for attempt := range 2 {
				if d.saveOutcome(j, chatModelReply{Text: body}, nil) != (attempt == 0) {
					t.Fatal("persist result")
				}
			}
			f.fact("SELECT FROM scheduled_tasks WHERE id=$1 AND last_run_status='succeeded' AND running_at IS NULL AND status='completed'", root.Schedule)
			for _, key := range []string{j.ID, root.ID} {
				f.fact("SELECT FROM task_cards WHERE id=$1 AND status='done' AND result_summary=left($2,1200)", key, body)
			}
			if body == "" || !closed {
				f.fact("SELECT FROM bot_sessions WHERE id=$1 AND unread_count=0 AND NOT EXISTS(SELECT FROM notification_intents WHERE visible_session_id=$1)", root.Session)
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND content<>'')", root.Session)
				return
			}
			f.fact(`SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND content<>''
                HAVING count(*)=1 AND bool_and(content=$2 AND turn_id=$3 AND status='sent')`, root.Session, body, j.Turn)
			f.fact("SELECT FROM notification_intents WHERE visible_session_id=$1 HAVING count(*)=1 AND bool_and(logical_turn=$2)", root.Session, j.Turn)
		})
	}
}

func Test653ScheduleCommitFences(t *testing.T) {
	for _, mode := range []string{"canceled", "owner", "other-turn", "epoch", "lease", "user", "bot", "session", "turn", "reclaimed", "card", "occurrence", "revoked", "unavailable", "lost-pass"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			owner := f.sender
			j := onceTurn(f)
			ctx, db := f.ctx, f.a.db
			change := func(status string) {
				tx(ctx, db, func(q *sql.Tx) { userLock(ctx, q, j.User); f.a.changeTask(ctx, q, f.p, j.Task, "", status, nil) })
			}
			switch mode {
			case "owner":
				change("done")
			case "other-turn":
				f.tool(owner, "update_project_task", map[string]any{"task_id": j.Task, "status": "done"}, 200)
			case "canceled":
				f.tool(f.sender, "update_project_task", map[string]any{"task_id": j.Task, "status": "canceled"}, 200)
			default:
				f.tool(f.sender, "update_project_task", map[string]any{"task_id": j.Task, "status": "done"}, 200)
				c := f.a.calls[f.sender]
				switch mode {
				case "epoch":
					change("reopen")
				case "lease":
					exec(ctx, db, "UPDATE task_cards SET lease_until=now() WHERE id=$1", j.ID)
				case "user":
					c.Actor.UserID = id()
				case "bot":
					c.Bot = f.bots[1]
				case "session":
					c.Session = f.origin
				case "turn":
					c.Turn = f.turn
				case "reclaimed":
					c.Turn = id()
					exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", j.Session, c.Turn)
					exec(ctx, db, "UPDATE task_cards SET turn_id=$2 WHERE id=$1", j.ID, c.Turn)
				case "card":
					c.SourceMessageID = id()
				case "occurrence":
					exec(ctx, db, "UPDATE scheduled_tasks SET running_at=NULL WHERE id=$1", j.Schedule)
				case "lost-pass":
					c.WorkspaceWriteMode = "none"
				case "unavailable":
					exec(ctx, db, "UPDATE bot_sessions SET deleting_at=now() WHERE id=$1", j.Session)
				case "revoked":
					exec(ctx, db, "UPDATE bots SET deleting_at=now() WHERE id=$1", j.Bot)
				}
				f.a.calls[f.sender] = c
			}
			f.tool(f.sender, "schedule_turn_valid", map[string]any{"commit": true}, 403)
		})
	}
}
