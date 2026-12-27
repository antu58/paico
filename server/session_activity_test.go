package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/antu58/paico/server/eventbus"
)

// A dispatched device or consumed wake must have a real turn input.
func deviceTurnInput(ctx context.Context, db querier, session, turn, message string) {
	exec(ctx, db, `INSERT INTO session_messages(id,session_id,role,content,turn_id,queue_input)
		VALUES($1,$2,'user','检查设备',$3,'{"owner_workbench":true}')`, message, session, turn)
}

func TestDeviceReadDoesNotClaimResultOrBindMemory(t *testing.T) {
	for _, routed := range []bool{false, true} {
		f := newCollaborationFixture(t)
		w := f.worker(f.origin, f.bots[0], "desk", "running")
		exec(f.ctx, f.a.db, "UPDATE workers SET status='failed' WHERE id=$1", w)
		if routed {
			drainDomainEvents(f.ctx, f.a)
		}
		// Listing does not require or attach memory evidence. The result wake stays pending.
		deviceTurnInput(f.ctx, f.a.db, f.origin, id(), id())
		f.direct(f.sender, "list_workers", map[string]any{"worker_id": w}, 200)
		f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND queue_input ? 'memory_devices')", f.origin)
		if routed {
			f.fact("SELECT FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1 AND turn_id IS NULL", w)
		} else {
			f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND status='pending'", w)
		}
	}
}

func TestObservedTerminalWorkerRetainsItsWake(t *testing.T) {
	for _, tool := range []string{"handoff", "list_workers", "inspect_worker_progress"} {
		t.Run(tool, func(t *testing.T) {
			f := newCollaborationFixture(t)
			deviceTurnInput(f.ctx, f.a.db, f.origin, f.turn, id())
			worker := f.worker(f.origin, f.bots[0], "desk", "running")
			args := map[string]any{"worker_id": worker}
			f.direct(f.sender, "inspect_worker_progress", args, 200)
			exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded',log_summary='完成' WHERE id=$1", worker)
			if tool == "inspect_worker_progress" {
				drainDomainEvents(f.ctx, f.a)
			}
			if tool != "handoff" {
				f.direct(f.sender, tool, args, 200)
			}
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", f.origin)
			drainDomainEvents(f.ctx, f.a)
			drainDomainEvents(f.ctx, f.a)
			job, _ := f.claim()
			if job.Kind != "receipt" || job.WorkerID != worker {
				t.Fatal(job)
			}
			f.fact("SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1 HAVING count(*)=1", worker)
		})
	}
}

func TestTaskDetailDoesNotBindEvidenceOrAcknowledgeResult(t *testing.T) {
	for _, ref := range []string{"task_code", "task_id"} {
		t.Run(ref, func(t *testing.T) {
			f := newCollaborationFixture(t)
			deviceTurnInput(f.ctx, f.a.db, f.origin, f.turn, id())
			task := f.tool(f.sender, "create_task", map[string]any{"title": "verify"}, 201)
			worker := f.workerOnTask(f.origin, f.bots[0], "desk", "running", task["id"].(string))
			other := f.worker(f.origin, f.bots[0], "desk", "running")
			args := map[string]any{"status": "all", "task_code": task["code"]}
			f.tool(f.sender, "list_tasks", args, 200) // Still running.
			exec(f.ctx, f.a.db, `UPDATE workers SET status='succeeded',log_summary='verified' WHERE id IN ($1,$2)`, worker, other)
			f.tool(f.sender, "list_tasks", map[string]any{"status": "all"}, 200)
			f.tool(f.sender, "list_tasks", map[string]any{"task_id": task["id"], "status": "planned"}, 200)
			f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND status='pending'", worker)
			if ref == "task_id" {
				drainDomainEvents(f.ctx, f.a)
				args = map[string]any{"status": "all", "task_id": task["id"]}
			}
			result := f.tool(f.sender, "use_action", map[string]any{"action": "tasks.list", "input": args}, 200)
			var runs, receipts int
			for _, value := range result["tasks"].([]any)[0].(map[string]any)["activities"].([]any) {
				row := value.(map[string]any)
				switch row["activity_type"] {
				case "device_run":
					runs++
					if row["activity_id"] != worker || row["status"] != "succeeded" || row["summary"] != "verified" {
						t.Fatal("missing or unrelated device result", row)
					}
				case "receipt":
					receipts++
					if row["reply_to_card_id"] != worker || row["summary"] == "verified" || row["session_id"] != f.origin {
						t.Fatal("receipt duplicated the result or crossed tasks", row)
					}
				}
			}
			if runs != 1 || receipts != 1 {
				t.Fatalf("want one run and one distinct receipt, got %d and %d", runs, receipts)
			}
			drainDomainEvents(f.ctx, f.a)
			f.fact("SELECT FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1 AND turn_id IS NULL", worker)
			f.fact("SELECT FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1 AND turn_id IS NULL", other)
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE turn_id=$1 AND queue_input ? 'memory_devices')", f.turn)
		})
	}
}

func TestStopAllDoesNotRequeueActiveCollaboration(t *testing.T) {
	f := newCollaborationFixture(t)
	key := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)["id"]
	job, _ := f.claim()
	api := foregroundTestAPI{t, f.a, f.p, job.Bot, job.Session}
	api.call(f.a.stopChatSession, "POST", job.Session, `{"scope":"all"}`, "", 200)
	f.fact("SELECT 1 FROM task_cards WHERE id=$1 AND status='canceled'", key)
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND target_session_id=$1)", job.Session)
	f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id=$2", f.origin, f.turn)
}

func TestStopSessionAllScopedAndIdempotent(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "Other")
	foreign := f.worker(other, f.bots[0], "desk", "running")
	active := f.worker(f.origin, f.bots[0], "desk", "running")
	queued := f.worker(f.origin, f.bots[0], "desk", "queued")
	finished := f.worker(f.origin, f.bots[0], "desk", "running")
	exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", finished)
	drainDomainEvents(f.ctx, f.a)
	otherTurn := id()
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", other, otherTurn)
	f.direct(f.cap(f.p, f.bots[0], other, otherTurn), "inspect_worker_progress", map[string]any{"worker_id": finished}, 200)
	f.fact("SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND reply_to_card_id=$1", finished)
	api.queued("cancel me", nil)
	order := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)
	var activity map[string]any
	must(json.Unmarshal(one(f.ctx, f.a.db, "SELECT "+eventbus.SessionActivitySQL+" AS runtime_activity FROM bot_sessions WHERE id=$1", f.origin), &activity))
	a := activity["runtime_activity"].(map[string]any)
	if a["running"] != true || a["active_turn"] != true || a["running_workers"] != float64(2) || a["queued_messages"] != float64(1) || a["pending_receipts"] != float64(1) || a["active_collaborations"] != float64(1) {
		t.Fatal(activity)
	}
	// The committed SSE projection has the same shape as full and delta rows.
	ctx, cancel := context.WithCancel(f.ctx)
	defer cancel()
	bus := &eventbus.Memory{}
	events, err := bus.Subscribe(ctx)
	must(err)
	_, err = eventbus.DispatchBatch(ctx, f.a.db, bus)
	must(err)
	found := false
	for len(events) > 0 {
		ev := <-events
		if ev.Type == "session.updated" && ev.ResourceID == f.origin {
			var payload map[string]any
			must(json.Unmarshal(ev.Payload, &payload))
			if string(mustJSON(payload["runtime_activity"])) != string(mustJSON(a)) {
				t.Fatal(payload)
			}
			found = true
		}
	}
	if !found {
		t.Fatal("missing session update")
	}
	api.call(f.a.stopChatSession, "POST", f.origin, `{"scope":"bad"}`, "", 400)
	exec(f.ctx, f.a.db, "INSERT INTO pending_outputs(user_id,session_id,id,turn_id,body) VALUES($1,$2,$3,$4,'cancel'),($1,$5,$6,$7,'keep')", f.p.UserID, f.origin, id(), id(), other, id(), id())
	for _, n := range []float64{2, 0} {
		result := api.call(f.a.stopChatSession, "POST", f.origin, `{"scope":"all"}`, "", 200)
		f.fact("SELECT FROM pending_outputs HAVING count(*)=1 AND bool_and(session_id=$1)", other)
		if result["canceled_workers"] != n || result["session"].(map[string]any)["runtime_activity"].(map[string]any)["running"] != false {
			t.Fatal(result)
		}
		drainDomainEvents(f.ctx, f.a)
	}
	f.fact("SELECT 1 FROM workers WHERE id IN ($1,$2) AND status='canceled' HAVING count(*)=2", active, queued)
	f.fact("SELECT 1 FROM workers WHERE id=$1 AND status='running'", foreign)
	f.fact("SELECT 1 FROM workers WHERE id=$1 AND status='succeeded'", finished)
	f.fact("SELECT 1 FROM task_cards WHERE id=$1 AND status='canceled'", order["id"])
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND target_session_id=$1)", f.origin)
}

func TestCollaborationStopAbortsTargetAndWorker(t *testing.T) {
	for _, all := range []bool{false, true} {
		f := newCollaborationFixture(t)
		key := f.send(f.sender, f.bots[1], nil, 202)["collaboration"].(map[string]any)["id"].(string)
		job, _ := f.claim()
		worker := f.worker(job.Session, job.Bot, "desk", "running")
		exec(f.ctx, f.a.db, "UPDATE workers SET collaboration_id=$2 WHERE id=$1", worker, key)
		rt := setupQueueRuntime(t, f.a)
		rt.hold(job.Prompt)
		f.a.collaborationDispatcher().runJob(f.ctx, job)
		started := rt.next(strings.Split(job.Prompt, "\n")[0])
		if started.Turn != job.Turn || started.Session != job.Session {
			t.Fatal("misdirected collaboration")
		}
		api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
		if all {
			api.call(f.a.stopChatSession, "POST", f.origin, `{"scope":"all"}`, "", 200)
		} else {
			api.call(f.a.cancelCollaborationHTTP, "POST", key, "", "", 200)
		}
		rt.aborted(started)
		if f.a.collaborationDispatcher().saveOutcome(job, chatModelReply{Text: "late"}, nil) {
			t.Fatal("canceled turn accepted a late reply")
		}
		drainDomainEvents(f.ctx, f.a)
		f.fact("SELECT 1 FROM bot_sessions WHERE id=$1 AND active_turn_id IS NULL", job.Session)
		f.fact("SELECT 1 FROM workers WHERE id=$1 AND status='canceled'", worker)
		f.fact("SELECT 1 FROM task_cards WHERE id=$1 AND status='canceled'", key)
		f.fact("SELECT 1 WHERE NOT EXISTS(SELECT 1 FROM task_cards WHERE to_kind='pai' AND status IN ('pending','running') AND coalesce(reply_to_card_id,id)=$1 OR reply_to_card_id=$2)", key, worker)
	}
}
