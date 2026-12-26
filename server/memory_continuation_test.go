package main

import (
	"context"
	"database/sql"
	"encoding/json"

	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func startContinuation(f *collaborationFixture, j *collaborationJob) {
	f.t.Helper()
	data, token, _ := f.a.startTestCard(f.t, j)
	if data.MemoryMode != "read_write" || !slices.Contains(data.AllowedTools, "read_memory_index") || !slices.Contains(data.AllowedTools, "remember_fact") || !slices.Contains(data.AllowedTools, "forget_fact") {
		f.t.Fatal("missing continuation memory tools")
	}
	f.sender = token
}
func rejectCoreMemoryCallback(f *collaborationFixture, note string) {
	f.t.Helper()
	f.tool(f.sender, "use_action", map[string]any{"action": "memory.remember", "input": map[string]string{"fact": note}}, 403)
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
				startContinuation(f, j)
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
				rejectCoreMemoryCallback(f, "甲的发布约定")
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
			startContinuation(f, j)
			exec(ctx, db, "UPDATE workers SET status='failed' WHERE id=$1", b)
			f.direct(f.sender, "list_workers", map[string]any{"worker_id": b}, 200)
			c := dispatch("检查丙")
			exec(ctx, db, "UPDATE workers SET status='succeeded' WHERE id=$1", c)
			rejectCoreMemoryCallback(f, "已核对的独立约定")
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

func TestMemoryCardCommit(t *testing.T) {
	for _, kind := range []string{"worker_receipt", "continuation", "delegating", "finished", "ingress"} {
		t.Run(kind, func(t *testing.T) {
			var f *collaborationFixture
			if kind == "ingress" {
				im := newIMFixture(t)
				f = &collaborationFixture{t: t, ctx: im.ctx, a: im.a, p: im.p}
				event := im.external("feishu", "group")
				exec(f.ctx, f.a.db, "UPDATE connectors SET trust_mode='bot_judged' WHERE id=$1", event.ConnectorID)
				im.submit(event, "记住项目约定")
			} else {
				var mid string
				f, _, mid = personalFixture(t)
				if kind == "worker_receipt" {
					worker := memoryDeviceDispatcher(t, f, mid)("核对项目约定")
					exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", worker)
				} else {
					f.send(f.sender, f.bots[1], nil, 202)
				}
				f.idle()
			}
			j, _ := f.claim()
			next := f.observeHost()
			data, token, _ := f.a.startTestCard(t, j)
			start := next(protocol.TurnStart)
			switch kind {
			case "delegating":
				f.send(token, f.bots[2], nil, 202)
			case "finished":
				f.tool(token, "use_action", map[string]any{"action": "cards.finish", "input": map[string]string{"card_id": j.ID, "summary": "done", "status": "done"}}, 200)
			}
			const fact = "项目约定\n- 交付前复核"
			rt := host.Runtime{Ready: func(protocol.TurnEngine) bool { return true }, Run: func(_ context.Context, _ protocol.TurnStartPayload, _ string, _ *protocol.TokenUsage, _ func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
				result, err := tool(protocol.ToolCallPayload{Tool: "remember_fact", Args: mustJSON(map[string]string{"fact": fact})})
				if err != nil || !result.OK {
					t.Error("memory staging failed", result.Code)
				}
				return "已核对", nil
			}}
			frames := make(chan protocol.Message, 4)
			k, err := host.NewKernel(t.Context(), t.TempDir(), "test", j.User, "fixture-host", start.ConnectionID, rt, func(m protocol.Message) error { frames <- m; return nil })
			must(err)
			defer k.Close()
			take := func(kind string) protocol.Message {
				t.Helper()
				select {
				case m := <-frames:
					if m.Type != kind {
						t.Fatal("unexpected host frame", m.Type)
					}
					return m
				case <-time.After(3 * time.Second):
					t.Fatal("missing host frame", kind)
					return protocol.Message{}
				}
			}
			k.Handle(hostEnvelope(protocol.HostSync, start.Message, protocol.HostSyncPayload{Bots: []protocol.HostAssignment{{ID: j.Bot, HostEpoch: start.HostEpoch, SetupAttempt: id()}}}))
			take(protocol.HostState)
			k.Handle(hostEnvelope(protocol.TurnOffer, start.Message, protocol.TurnOfferPayload{Mode: "internal", TurnEngine: data.TurnEngine, Deadline: time.Now().Add(time.Second)}))
			take(protocol.TurnReady)
			k.Handle(start.Message)
			must(start.send(take(protocol.TurnFinish)))
			ack := next(protocol.TurnCommitted)
			var committed protocol.TurnCommittedPayload
			must(json.Unmarshal(ack.Payload, &committed))
			if !committed.MemoryWrite || committed.MessageID == "" {
				t.Fatal("missing durable memory acknowledgement")
			}
			k.Handle(ack.Message)
			changed := take(protocol.MemoryChanged)
			wrong := changed
			wrong.RequestID = id()
			must(start.send(wrong))
			must(start.send(changed))
			must(start.send(changed))
			k.Handle(hostEnvelope(protocol.MemoryRead, start.Message, protocol.MemoryReadPayload{}))
			var page protocol.MemoryResultPayload
			must(json.Unmarshal(take(protocol.MemoryResult).Payload, &page))
			if page.Content == nil || !strings.Contains(*page.Content, "项目约定") || strings.Contains(*page.Content, "交付前") || page.MemoryChange == nil {
				t.Fatal("bad committed projection")
			}
			queueEventually(t, func() bool {
				return exists(f.ctx, f.a.db, `SELECT FROM bots b JOIN session_messages m ON m.session_id=$2 JOIN event_outbox e ON e.resource_id=m.id AND e.type='message.created'
 WHERE b.id=$1 AND b.memory_updated_at IS NOT NULL AND m.queue_input->'memory_update'='{"added":1,"edited":0,"removed":0}' AND e.payload->'memory_update'=m.queue_input->'memory_update' HAVING count(*)=1`, j.Bot, j.Session)
			})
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
					startContinuation(f, j)
					worker := dispatch("继续检查")
					for _, status := range []string{"queued", "running", terminal} {
						exec(ctx, db, "UPDATE workers SET status=$2 WHERE id=$1", worker, status)
						rejectCoreMemoryCallback(f, "独立的发布约定-"+status)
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
