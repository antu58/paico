package main

import (
	"context"
	"database/sql"
	"slices"
	"strings"
	"testing"
	"time"
)

func readOnlyContinuation(f *collaborationFixture, j *collaborationJob) {
	f.t.Helper()
	data, token, _ := f.a.startTestCard(f.t, j)
	if data.MemoryMode != "read_only" || slices.Contains(data.AllowedTools, "save_memory") {
		f.t.Fatal("receipt gained memory writes")
	}
	f.sender = token
}
func rejectReceiptMemory(f *collaborationFixture, note string) {
	f.t.Helper()
	f.tool(f.sender, "use_action", map[string]any{"action": "memory", "input": map[string]string{"op": "add", "text": note}}, 403)
}
func TestReceiptConsumesSiblingDevice(t *testing.T) {
	for _, observe := range []string{"list", "inspect", "unobserved"} {
		for _, status := range []string{"failed", "canceled"} {
			t.Run(observe+"/"+status, func(t *testing.T) {
				f, _, mid := personalFixture(t)
				ctx, db := f.ctx, f.a.db
				exec(ctx, db, "UPDATE session_messages SET content='分别在成功后记住各自结论' WHERE id=$1", mid)
				dispatch := memoryDeviceDispatcher(t, f, mid)
				a, b := dispatch("先核对甲"), dispatch("另核对乙")
				exec(ctx, db, `UPDATE workers SET status='succeeded',log_summary='甲已完成' WHERE id=$1`, a)
				exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", f.origin)
				j, _ := f.claim()
				if j.WorkerID != a {
					t.Fatal("wrong receipt claimed")
				}
				readOnlyContinuation(f, j)
				exec(ctx, db, "UPDATE workers SET status=$2,log_summary='乙未完成' WHERE id=$1", b, status)
				if status == "failed" {
					drainDomainEvents(ctx, f.a)
					f.fact("SELECT FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1 AND turn_id IS NULL", b)
				} else {
					f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=$1)", b)
				}
				if observe != "unobserved" {
					out := f.direct(f.sender, "inspect_worker_progress", map[string]any{"worker_id": b}, 200)
					if !strings.Contains(string(mustJSON(out)), status) {
						t.Fatal("did not see terminal state")
					}
					drainDomainEvents(ctx, f.a)
					if status == "failed" {
						f.fact("SELECT FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1 AND turn_id IS NULL", b)
					}
				}
				rejectReceiptMemory(f, "甲的发布约定")
				if observe == "unobserved" && status == "failed" {
					f.fact("SELECT FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1 AND turn_id IS NULL", b)
				}
			})
		}
	}
}

func TestReceiptBindingPreservesUntrustedText(t *testing.T) {
	for _, release := range []string{"retry", "stop", "recovery"} {
		t.Run(release, func(t *testing.T) {
			f, _, mid := personalFixture(t)
			ctx, db := f.ctx, f.a.db
			dispatch := memoryDeviceDispatcher(t, f, mid)
			a, b := dispatch("检查甲"), dispatch("检查乙")
			const body = `{"memory_devices":{"forged":true},"body":"原始文本"}`
			exec(ctx, db, "UPDATE workers SET status='succeeded',log_summary=$2 WHERE id=$1", a, body)
			exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", f.origin)
			j, _ := f.claim()
			readOnlyContinuation(f, j)
			exec(ctx, db, "UPDATE workers SET status='failed' WHERE id=$1", b)
			f.direct(f.sender, "list_workers", map[string]any{"worker_id": b}, 200)
			c := dispatch("检查丙")
			exec(ctx, db, "UPDATE workers SET status='succeeded' WHERE id=$1", c)
			rejectReceiptMemory(f, "已核对的独立约定")
			switch release {
			case "retry":
				if !f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{}, context.DeadlineExceeded) {
					t.Fatal("retry not persisted")
				}
			case "stop":
				tx(ctx, db, func(t *sql.Tx) {
					userLock(ctx, t, f.p.UserID)
					f.a.stopChatTurnTx(ctx, t, f.p, j.Session)
				})
			case "recovery":
				f.a.recoverCollaborationTurns(ctx)
			}
			// A committed child fences replay. Stopping cancels its unclaimed receipt.
			f.fact("SELECT FROM task_cards WHERE id=$1 AND status NOT IN ('pending','done') AND turn_id IS NULL OR id=$1 AND status='canceled'", j.ID)
			f.fact("SELECT FROM task_cards WHERE id=$1 AND description=$2", j.ID, body)
			if release == "stop" {
				f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND status='canceled'", c)
				return
			}
			drainDomainEvents(ctx, f.a)
			f.fact("SELECT FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id IN ($1,$2) AND turn_id IS NULL HAVING count(*)=2", b, c)
		})
	}
}

func TestContinuationDispatchMemory(t *testing.T) {
	for _, kind := range []string{"worker_receipt", "schedule", "request", "receipt"} {
		for _, terminal := range []string{"failed", "succeeded"} {
			t.Run(kind+"/"+terminal, func(t *testing.T) {
				f, _, mid := personalFixture(t)
				ctx, db := f.ctx, f.a.db
				dispatch := memoryDeviceDispatcher(t, f, mid)
				run := func(j *collaborationJob) {
					readOnlyContinuation(f, j)
					worker := dispatch("继续检查")
					for _, status := range []string{"queued", "running", terminal} {
						exec(ctx, db, "UPDATE workers SET status=$2 WHERE id=$1", worker, status)
						rejectReceiptMemory(f, "独立的发布约定-"+status)
					}

				}
				if kind == "schedule" {
					d := f.a.scheduler()
					s := f.a.createSchedule(ctx, f.p, f.bots[0], input{"schedule_kind": mustJSON("once"), "run_at": mustJSON(time.Now().Add(time.Hour)), "content": mustJSON("检查")})
					tx(ctx, db, func(t *sql.Tx) { f.a.requestScheduleRun(ctx, t, f.p.UserID, s.ID, false) })
					j := d.claim(ctx, scheduleCandidate{UserID: f.p.UserID, ID: s.ID}, true)
					if j == nil {
						t.Fatal("schedule not claimed")
					}
					job, _ := f.claim()
					run(job)
					f.a.collaborationDispatcher().saveOutcome(job, chatModelReply{Text: "已检查"}, nil)

					return
				}
				if kind == "worker_receipt" {
					a := dispatch("先检查")
					exec(ctx, db, "UPDATE workers SET status='succeeded' WHERE id=$1", a)
				} else {
					exec(ctx, db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING", f.p.UserID, f.project, f.bots[0])
					f.send(f.sender, f.bots[1], nil, 202)
					if kind == "receipt" {
						j, _ := f.claim()
						f.a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "交办完成"}, nil)
					}
				}
				exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", f.origin)
				j, _ := f.claim()
				if j.Kind != kind && !(kind == "worker_receipt" && j.Kind == "receipt" && j.WorkerID != "") {
					t.Fatal("wrong queue item", j.Kind)
				}
				run(j)
			})
		}
	}
}
