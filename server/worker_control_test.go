package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestWorkerControlOwnerTurn(t *testing.T) {
	f := newCollaborationFixture(t)
	w := f.worker(f.origin, f.bots[0], "desk", "running")
	m, next := f.startOwnerTurn("停掉刚才那个")
	var payload protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &payload))
	if !strings.Contains(string(payload.Input), w) || !strings.Contains(string(payload.Input), "active_device_executions") {
		t.Fatal("active execution missing from turn")
	}
	for _, tool := range []string{"list_workers", "inspect_worker_progress", "steer_worker", "cancel_worker"} {
		if !slices.Contains(payload.AllowedTools, tool) {
			t.Fatal(tool)
		}
	}
	call := protocol.ToolCallPayload{Tool: "cancel_worker", OperationID: digest(id()), Args: mustJSON(map[string]string{"activity": w})}
	must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, call)))
	var result protocol.ToolResultPayload
	must(json.Unmarshal(next(protocol.HostToolResult).Payload, &result))
	if !result.OK || !strings.Contains(string(result.Result), "canceled") {
		t.Fatal(result.Code)
	}
	f.fact("SELECT FROM workers WHERE id=$1 AND status='canceled'", w)
}

func TestWorkerControl(t *testing.T) {
	f := newCollaborationFixture(t)
	deviceTurnInput(f.ctx, f.a.db, f.origin, f.turn, id())
	f.a.nodes = map[string]*nodeConn{}
	ws, _ := connectProgressFixture(t, f, "desk", true)
	use := func(verb, w, note string, code int, op ...string) map[string]any {
		t.Helper()
		args := map[string]any{}
		if w != "" {
			args["activity"] = w
		}
		if note != "" {
			args["guidance"] = note
		}
		return f.tool(f.sender, "use_action", map[string]any{"action": "executions." + verb, "input": args}, code, op...)
	}
	other := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "Other")
	foreign := actor{UserID: id(), Subject: id(), Expires: f.p.Expires}
	exec(f.ctx, f.a.db, "INSERT INTO users(id,subject) VALUES($1,$2)", foreign.UserID, foreign.Subject)
	seedTestHost(f.ctx, f.a.db, foreign.UserID)
	otherBot := id()
	exec(f.ctx, f.a.db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Foreign','seed','seed.webp')", foreign.UserID, otherBot)
	foreignSession := f.a.createChatSession(f.ctx, f.a.db, foreign, otherBot, "Foreign")
	outsider := collaborationFixture{ctx: f.ctx, a: f.a, p: foreign}
	denied := []string{outsider.worker(foreignSession, otherBot, "fixture-host", "running"), f.worker(other, f.bots[1], "desk", "running"), f.worker(f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[0], "Elsewhere"), f.bots[0], "desk", "queued")}
	stop := func(ids ...string) float64 {
		return f.action(f.sender, "executions.cancel", map[string]any{"activities": ids}, 200)["canceled_workers"].(float64)
	}
	if stop(denied...) != 0 {
		t.Fatal("batch escaped current conversation")
	}
	for _, w := range denied {
		use("steer", w, "stop", 403)
		use("cancel", w, "", 403)
		use("inspect", w, "", 403)
	}
	for _, status := range []string{"queued", "running"} {
		w := f.worker(f.origin, f.bots[0], "desk", status)
		items := use("list", "", "", 200)["items"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["worker_id"] != w {
			t.Fatal(items)
		}
		op := digest(id())
		for range 2 {
			if r := use("steer", w, "only inspect", 200, op); r["status"] != status || r["accepted"] != true {
				t.Fatal(r)
			}
		}
		var cmd protocol.Message
		must(ws.ReadJSON(&cmd))
		if cmd.Type != protocol.WorkerResume || cmd.Job.ID != w || cmd.Decision.Guidance != "only inspect" || len(cmd.Job.ResumeHistory) != 1 {
			t.Fatal(cmd)
		}
		must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerRunning, WorkerID: w}))
		if rec := reconcileFrames(t, ws, []protocol.WorkerReconcileItem{{WorkerID: w, CommandID: cmd.CommandID, DecisionID: cmd.DecisionID}}); rec[0].Status != "proceed" {
			t.Fatal("old start consumed guidance")
		}
		old := cmd.DecisionID
		use("steer", w, "include B", 200)
		must(ws.ReadJSON(&cmd))
		if len(cmd.Job.ResumeHistory) != 2 || cmd.Job.ResumeHistory[0].Guidance != "only inspect" {
			t.Fatal(cmd)
		}
		for _, decision := range []string{"", old} {
			must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: w, DecisionID: decision, Question: &reauditQuestion}))
			for _, state := range []string{"succeeded", "failed", "canceled"} {
				must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: w, DecisionID: decision, Status: state, Log: "stale version"}))
			}
		}
		reconcileFrames(t, ws, []protocol.WorkerReconcileItem{{WorkerID: w, CommandID: cmd.CommandID, DecisionID: cmd.DecisionID}})
		f.fact("SELECT FROM workers WHERE id=$1 AND status=$2 AND failure IS NULL AND log_summary NOT LIKE '%stale%'", w, status)
		f.fact("SELECT 1 FROM worker_commands WHERE worker_id=$1 HAVING count(*)=1", w)
		f.fact("SELECT 1 FROM ("+chatCardProjection+") p WHERE p.id=$1 AND p.progress_note<>''", w)
		if stop(old, w) != 0 {
			t.Fatal("stale stop reached resumed worker")
		}
		if stop(cmd.DecisionID, cmd.DecisionID) != 1 {
			t.Fatal("current stop did not cancel exactly once")
		}
		must(ws.ReadJSON(&cmd))
		if cmd.Type != protocol.WorkerCancel || cmd.WorkerID != w {
			t.Fatal(cmd)
		}
		must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: w, CommandID: cmd.CommandID}))
		reconcileFrames(t, ws, []protocol.WorkerReconcileItem{{WorkerID: w, CommandID: cmd.CommandID}})
		if r := use("steer", w, "again", 200); r["status"] != "canceled" || r["accepted"] != false {
			t.Fatal(r)
		}
	}
	w := f.worker(f.origin, f.bots[0], "desk", "running")
	reauditAsk(t, f.a, f.p, "desk", w)
	if r := use("steer", w, "approve", 200); r["status"] != "waiting_user" || r["accepted"] != false {
		t.Fatal(r)
	}
	f.fact("SELECT 1 FROM workers WHERE id=$1 AND pending_question_id IS NOT NULL AND resume_history='[]'", w)
	if stop(w) != 0 || use("cancel", w, "", 200)["accepted"] != false {
		t.Fatal("device stop consumed an owner decision")
	}
	f.fact("SELECT FROM workers WHERE id=$1 AND status='waiting_user'", w)
	connectProgressFixture(t, f, "legacy", false)
	legacy := f.worker(f.origin, f.bots[0], "legacy", "running")
	if r := use("steer", legacy, "only inspect", 200); r["reason"] != "device_unavailable_or_update_required" || r["accepted"] != false {
		t.Fatal(r)
	}
	f.fact("SELECT FROM workers WHERE id=$1 AND resume_history='[]'", legacy)
	limit := f.worker(f.origin, f.bots[0], "desk", "running")
	exec(f.ctx, f.a.db, "UPDATE workers SET resume_history=(SELECT jsonb_agg(jsonb_build_object('question_id',g::text,'guidance','check')) FROM generate_series(1,32) g) WHERE id=$1", limit)
	if r := use("steer", limit, "more", 200); r["reason"] != "history_limit" {
		t.Fatal(r)
	}
	for _, status := range []string{"failed", "succeeded"} {
		w := f.worker(f.origin, f.bots[0], "desk", status)
		exec(f.ctx, f.a.db, "UPDATE workers SET log_summary='done token=hidden' WHERE id=$1", w)
		for _, r := range []map[string]any{use("cancel", w, "", 200), use("steer", w, "more", 200)} {
			if r["status"] != status || r["log_summary"] == nil || strings.Contains(r["log_summary"].(string), "hidden") {
				t.Fatal(r)
			}
		}
	}
}
