package main

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Install the same live queue/schedule admission used by invokePlainChatModel.
func memoryContinuation(f *collaborationFixture, bot, session, turn, source string, collaboration bool) {
	f.t.Helper()
	c := callContext{Actor: f.p, Bot: bot, Session: session, Turn: turn, SourceMessageID: source, Permission: "plain_chat", Until: f.p.Expires, Scheduled: true, Collaboration: collaboration}
	tx(f.ctx, f.a.db, func(t *sql.Tx) { admitWorkspaceOrigin(f.ctx, t, &c) })
	if !liveContinuation(f.ctx, f.a.db, c) {
		f.t.Fatal("not a live continuation")
	}
	f.sender = id() + id()
	f.a.callsMu.Lock()
	f.a.calls[f.sender] = c
	f.a.callsMu.Unlock()
}

func checkDeviceSave(f *collaborationFixture, note string) {
	f.t.Helper()
	c := f.a.calls[f.sender]
	out := f.tool(f.sender, "use_action", map[string]any{"action": "memory", "input": map[string]string{"op": "add", "text": note, "topic": "releases"}}, 200)
	f.fact(`SELECT FROM bot_memory_save_requests WHERE id=$1 AND source_message_id=$2 AND turn_id=$3 AND status='saved'`, out["save_id"], c.SourceMessageID, c.Turn)
	var topic string
	must(f.a.db.QueryRow("SELECT topic FROM memory_topic_names WHERE bot_id=$1 AND name='releases'", c.Bot).Scan(&topic))
	dir := filepath.Join(f.a.root, f.p.UserID, "bots", c.Bot)
	if !strings.Contains(memoryContents(f.t, filepath.Join(dir, "MEMORY.md")), note) || !strings.Contains(memoryContents(f.t, filepath.Join(dir, topicPath(topic))), note) {
		f.t.Fatal("missing durable fact")
	}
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
				memoryContinuation(f, j.Bot, j.Session, j.Turn, j.ID, true)
				exec(ctx, db, "UPDATE workers SET status=$2,log_summary='乙未完成' WHERE id=$1", b, status)
				if status == "failed" {
					drainDomainEvents(ctx, f.a)
					if status == "failed" {
						f.fact("SELECT FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1 AND turn_id IS NULL", b)
					}
				} else {
					f.fact("SELECT WHERE NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=$1)", b)
				}
				if observe != "unobserved" {
					out := f.tool(f.sender, "inspect_worker_progress", map[string]any{"worker_id": b}, 200)
					if !strings.Contains(string(mustJSON(out)), status) {
						t.Fatal("did not see terminal state")
					}
					drainDomainEvents(ctx, f.a)
					if status == "failed" {
						f.fact("SELECT FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1 AND turn_id IS NULL", b)
					}
				}
				checkDeviceSave(f, "甲的发布约定")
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
			memoryContinuation(f, j.Bot, j.Session, j.Turn, j.ID, true)
			exec(ctx, db, "UPDATE workers SET status='failed' WHERE id=$1", b)
			f.tool(f.sender, "list_workers", map[string]any{"worker_id": b}, 200)
			c := dispatch("检查丙")
			exec(ctx, db, "UPDATE workers SET status='succeeded' WHERE id=$1", c)
			checkDeviceSave(f, "已核对的独立约定")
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
				run := func(bot, session, turn, source string) {
					memoryContinuation(f, bot, session, turn, source, kind != "schedule")
					worker := dispatch("继续检查")
					for _, status := range []string{"queued", "running", terminal} {
						exec(ctx, db, "UPDATE workers SET status=$2 WHERE id=$1", worker, status)
						checkDeviceSave(f, "独立的发布约定-"+status)
					}
					f.fact(`SELECT FROM bot_memory_save_requests WHERE turn_id=$1 HAVING count(*)=3 AND count(DISTINCT dedupe_key)=3`, turn)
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
					run(job.Bot, job.Session, job.Turn, job.ID)
					f.a.collaborationDispatcher().saveOutcome(job, chatModelReply{Text: "已检查"}, nil)
					f.fact("SELECT FROM bot_memory_save_requests HAVING count(*)=3")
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
				run(j.Bot, j.Session, j.Turn, j.ID)
			})
		}
	}
}
