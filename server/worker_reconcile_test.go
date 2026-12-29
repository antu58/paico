package main

import (
	"context"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func reconcileFrames(t *testing.T, ws *websocket.Conn, items []protocol.WorkerReconcileItem) []protocol.WorkerReconcileItem {
	t.Helper()
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerReconcile, Reconcile: items}))
	_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
	var result protocol.Message
	must(ws.ReadJSON(&result))
	if result.Type != protocol.WorkerReconcileResult || len(result.Reconcile) != len(items) {
		t.Fatalf("invalid reconciliation reply: %+v", result)
	}
	for i, got := range result.Reconcile {
		want := items[i]
		if got.WorkerID != want.WorkerID || got.CommandID != want.CommandID || got.DecisionID != want.DecisionID {
			t.Fatalf("reconciliation changed identity: %+v != %+v", got, want)
		}
	}
	return result.Reconcile
}

func TestNativeCommandReconnect(t *testing.T) {
	for _, oldRunner := range []bool{false, true} {
		a := platformTestApp(t)
		p, bot := reauditOwner(t, a)
		ctx := t.Context()
		connect, closeSocket := reauditSocket(t, a, p, "codex")
		ws := connect("device")
		session := id()
		exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", session, p.UserID, bot)
		w := reauditInsertWorker(a, p, bot, "device", "codex", "running", session)
		q := reauditAsk(t, a, p, "device", w)
		closeSocket(ws, "device")
		reauditDecide(t, a, session, w, q, "retry", 200)
		if !oldRunner {
			exec(ctx, a.db, `UPDATE worker_commands SET payload=payload #- '{job,native_execution_v1}' WHERE worker_id=$1`, w)
		}
		reconnect, _ := nativeSocket(t, a, p, "codex", !oldRunner)
		ws = reconnect("device")
		cmd := reauditReadCommand(t, ws, protocol.WorkerCancel)
		if cmd.WorkerID != w || cmd.Job != nil {
			t.Fatal(cmd)
		}
		must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: w, CommandID: cmd.CommandID}))
		reauditHeartbeat(t, ws)
		if !exists(ctx, a.db, `SELECT FROM workers WHERE id=$1 AND status='canceled'`, w) {
			t.Fatal("legacy command remained active")
		}
		if oldRunner {
			if r := a.routeExecution(ctx, a.db, p, bot, "device"); r.Status != "update_required" {
				t.Fatal(r.Status)
			}
			w = reauditInsertWorker(a, p, bot, "device", "codex", "running", session)
			q = reauditAsk(t, a, p, "device", w)
			reauditDecide(t, a, session, w, q, "retry", 409)
			reauditDecide(t, a, session, w, q, "cancel", 200)
			if cmd := reauditReadCommand(t, ws, protocol.WorkerCancel); cmd.WorkerID != w {
				t.Fatal(cmd)
			}
		}
	}
}

func TestReauditWorkerReconcile(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	connect, closeSocket := reauditSocket(t, a, p, "codex")
	ws := connect("device")
	session := id()
	exec(ctx, a.db, "INSERT INTO bot_sessions(id,user_id,bot_id) VALUES($1,$2,$3)", session, p.UserID, bot)
	resume := func() protocol.WorkerReconcileItem {
		t.Helper()
		worker := reauditInsertWorker(a, p, bot, "device", "codex", "running", session)
		qid := reauditAsk(t, a, p, "device", worker)
		reauditDecide(t, a, session, worker, qid, "retry", 200)
		cmd := reauditReadCommand(t, ws, protocol.WorkerResume)
		if cmd.Job == nil || !cmd.Job.NativeExecution || cmd.WorkerID != worker || cmd.DecisionID != qid {
			t.Fatal(cmd)
		}
		must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: worker, CommandID: cmd.CommandID}))
		reauditHeartbeat(t, ws)
		if !exists(ctx, a.db, "SELECT 1 FROM worker_commands WHERE id=$1 AND delivered_at IS NOT NULL AND started_at IS NULL AND payload='{}'", cmd.CommandID) {
			t.Fatal("ACK did not preserve unstarted command", cmd.CommandID)
		}
		return protocol.WorkerReconcileItem{WorkerID: worker, CommandID: cmd.CommandID, DecisionID: qid}
	}
	expect := func(item protocol.WorkerReconcileItem, status string) {
		t.Helper()
		var got string
		must(a.db.QueryRow("SELECT status FROM workers WHERE id=$1", item.WorkerID).Scan(&got))
		if got != status {
			t.Fatalf("%s: status %s, want %s", item.WorkerID, got, status)
		}
	}
	expectStarted := func(item protocol.WorkerReconcileItem) {
		t.Helper()
		if !exists(ctx, a.db, "SELECT 1 FROM worker_commands WHERE id=$1 AND started_at IS NOT NULL", item.CommandID) {
			t.Fatal("resume not marked started", item)
		}
	}

	queued, started, legacy, canceled, waiting := resume(), resume(), resume(), resume(), resume()
	// Running with explicit IDs, legacy running without IDs, and asking a
	// question are all proof of execution (an ACK alone is not).
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerRunning, WorkerID: started.WorkerID, CommandID: started.CommandID, DecisionID: started.DecisionID}))
	must(ws.WriteJSON(protocol.Message{Type: "running", WorkerID: legacy.WorkerID}))
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: waiting.WorkerID, Question: &reauditQuestion}))
	reauditHeartbeat(t, ws)
	expectStarted(started)
	expectStarted(legacy)
	expectStarted(waiting)
	expect(waiting, "waiting_user")
	closeSocket(ws, "device")
	expect(queued, "queued")
	expect(canceled, "queued")
	expect(started, "running")
	expect(legacy, "running")
	callPlatform(t, a, "POST", "/api/v1/workers/"+canceled.WorkerID+"/cancel", "cancelWorker", "", false, 200)
	expect(canceled, "canceled")

	ws = connect("device")
	// Cancellation remains deliverable regardless of reconciliation.
	cmd := reauditReadCommand(t, ws, protocol.WorkerCancel)
	if cmd.WorkerID != canceled.WorkerID {
		t.Fatal(cmd)
	}
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: cmd.WorkerID, CommandID: cmd.CommandID}))
	stale := queued
	stale.CommandID, stale.DecisionID = id(), id()
	compat := queued
	compat.CommandID = id() // allow a matching decision ID as fallback
	deleted := protocol.WorkerReconcileItem{WorkerID: id(), CommandID: id()}
	items := []protocol.WorkerReconcileItem{queued, started, canceled, waiting, stale, compat, deleted}
	results := reconcileFrames(t, ws, items)
	for i, want := range []string{"proceed", "drop", "canceled", "drop", "drop", "proceed", "drop"} {
		if results[i].Status != want {
			t.Fatalf("item %d: %+v, want %s", i, results[i], want)
		}
	}
	other := connect("other")
	if got := reconcileFrames(t, other, []protocol.WorkerReconcileItem{queued, canceled}); got[0].Status != "drop" || got[1].Status != "drop" {
		t.Fatal("reconciliation crossed node boundary", got)
	}
	closeSocket(other, "other")
	// The decision ID fallback works for the running frame too.
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerRunning, WorkerID: queued.WorkerID, CommandID: compat.CommandID, DecisionID: queued.DecisionID}))
	reauditHeartbeat(t, ws)
	expectStarted(queued)
	expect(queued, "running")
	if got := reconcileFrames(t, ws, []protocol.WorkerReconcileItem{queued}); got[0].Status != "drop" {
		t.Fatal("already started command could reconcile", got)
	}
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: queued.WorkerID, DecisionID: queued.DecisionID, Status: "succeeded", Log: "续跑成功"}))
	reauditHeartbeat(t, ws)
	expect(queued, "succeeded")

	// Online nodes repeatedly omitting an acknowledged task must still fail
	// it after the liveness grace period, even though it never started.
	missing := resume()
	unacked, running := resume(), resume()
	exec(ctx, a.db, "UPDATE worker_commands SET delivered_at=NULL WHERE id IN ($1,$2)", unacked.CommandID, running.CommandID)
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerRunning, WorkerID: running.WorkerID, CommandID: running.CommandID}))
	reauditHeartbeat(t, ws)
	expectStarted(running)
	exec(ctx, a.db, "UPDATE workers SET updated_at=now()-interval '46 seconds' WHERE id IN ($1,$2,$3)", missing.WorkerID, unacked.WorkerID, running.WorkerID)
	for i := 0; i < 2; i++ {
		empty := []string{}
		must(ws.WriteJSON(protocol.Message{Type: "heartbeat", ActiveWorkerIDs: &empty}))
		var m protocol.Message
		must(ws.ReadJSON(&m))
		if m.Type != "heartbeat" {
			t.Fatal(m)
		}
	}
	expect(missing, "failed")
	expect(running, "failed")
	expect(unacked, "queued")
	closeSocket(ws, "device")
}

func TestReauditStartupWorkerReconcile(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	exec(ctx, a.db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,online) VALUES($1,'device',$2,'device',true)", p.UserID, p.Subject)
	for _, tc := range []struct {
		name               string
		delivered, started bool
		want               string
	}{
		{"unacknowledged", false, false, "running"},
		{"acknowledged", true, false, "running"},
		{"started", true, true, "running"},
		{"started without ACK", false, true, "running"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			worker := reauditInsertWorker(a, p, bot, "device", "codex", "running", "")
			exec(ctx, a.db, `INSERT INTO worker_commands(id,user_id,node_id,worker_id,command_type,decision_id,payload,delivered_at,started_at)
				VALUES($1,$2,'device',$3,'worker_resume',$4,'{}',CASE WHEN $5 THEN now() END,CASE WHEN $6 THEN now() END)`, id(), p.UserID, worker, id(), tc.delivered, tc.started)
			must(recoverWorkerStateContext(ctx, a.db))
			if !exists(ctx, a.db, "SELECT 1 FROM workers WHERE id=$1 AND status=$2", worker, tc.want) {
				t.Fatalf("startup recovery did not converge to %s", tc.want)
			}
		})
	}
}
