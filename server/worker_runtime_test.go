package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	osexec "os/exec"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func runtimeSocket(t *testing.T, a *app, p actor) (func([]string, ...protocol.WorkerReconcileItem) *websocket.Conn, func(*websocket.Conn)) {
	srv := httptest.NewServer(recoverHTTP(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		a.nodeSocket(w, r.WithContext(context.WithValue(r.Context(), contextKey{}, p)))
	})))
	t.Cleanup(srv.Close)
	connect := func(active []string, items ...protocol.WorkerReconcileItem) *websocket.Conn {
		t.Helper()
		ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1), nil)
		must(err)
		t.Cleanup(func() { ws.Close() })
		reg := protocol.Message{Type: "register", NativeExecution: true, HostProtocol: 1, NodeVersion: currentTestNode, NodeID: "device", UserID: p.UserID, Name: "Fixture", Engines: []string{"codex"}, ActiveWorkerIDs: &active, Reconcile: items}
		reg.WorkerRuntimeV1 = true
		must(ws.WriteJSON(reg))
		if !readHostRegistration(t, ws).WorkerRuntimeV1 {
			t.Fatal("missing ACK negotiation")
		}
		return ws
	}
	disconnect := func(ws *websocket.Conn) {
		ws.Close()
		reauditWait(t, a, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='device' AND NOT online", p.UserID)
	}
	return connect, disconnect
}

func TestWorkerRuntimeReleaseSelectors(t *testing.T) {
	cmd := osexec.CommandContext(t.Context(), "python3", "-B", "tests/check_release_exit.py")
	cmd.Dir = ".."
	if out, err := cmd.CombinedOutput(); err != nil || !bytes.Contains(out, []byte("PASS:")) {
		t.Fatalf("release index: %v %s", err, out)
	}
}

func TestWorkerRuntimeProgress(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	open, disconnect := runtimeSocket(t, a, p)
	ws := open([]string{})
	defer disconnect(ws)
	w := reauditInsertWorker(a, p, bot, "device", "codex", "running", "")
	old, current := id(), id()
	exec(t.Context(), a.db, `UPDATE workers SET resume_history=jsonb_build_array(
		jsonb_build_object('question_id',$2::text,'guidance','a'),jsonb_build_object('question_id',$3::text,'guidance','b')),
		log_summary='current',updated_at=to_timestamp(1) WHERE id=$1`, w, old, current)
	for _, attempt := range []string{"", old, current} {
		must(ws.WriteJSON(protocol.Message{Type: "worker_progress", WorkerID: w, DecisionID: attempt, Status: "output"}))
		// An obsolete terminal supplies an ordered read barrier without ending this attempt.
		must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: w, DecisionID: old, Status: "succeeded", Log: "obsolete"}))
		if m := readAgentProbeFrame(t, ws); m.Type != protocol.WorkerResultAck || m.DecisionID != old {
			t.Fatal("missing stale result ACK")
		}
		if !exists(t.Context(), a.db, `SELECT FROM workers WHERE id=$1 AND status='running'
			AND (log_summary <> 'current')=$2 AND (updated_at <> to_timestamp(1))=$2`, w, attempt == current) {
			t.Fatal("progress updated the wrong attempt")
		}
	}
}

func TestWorkerRuntimeReconnect(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := t.Context()
	connect, disconnect := runtimeSocket(t, a, p)
	ws := connect([]string{})
	newWorker := func() string { return reauditInsertWorker(a, p, bot, "device", "codex", "running", "") }
	live, lost, expired, report, stale := newWorker(), newWorker(), newWorker(), newWorker(), newWorker()
	decision := id()
	exec(ctx, a.db, `UPDATE workers SET resume_history=jsonb_build_array(jsonb_build_object('question_id',$2::text)) WHERE id=$1`, stale, decision)
	disconnect(ws)
	if !exists(ctx, a.db, `SELECT FROM workers WHERE id=$1 AND status='running'`, live) {
		t.Fatal("socket loss killed healthy worker")
	}
	exec(ctx, a.db, "UPDATE workers SET updated_at=now()-interval '46 seconds' WHERE id=$1", expired)
	ws = connect([]string{live, expired, stale}, protocol.WorkerReconcileItem{WorkerID: report, Status: "result"}, protocol.WorkerReconcileItem{WorkerID: stale, DecisionID: decision, Status: "running"})
	for worker, code := range map[string]string{lost: "host_lost", expired: "disconnect_expired"} {
		if !exists(ctx, a.db, "SELECT FROM workers WHERE id=$1 AND status='failed' AND failure->>'code'=$2", worker, code) {
			t.Fatalf("missing %s", code)
		}
	}
	var before int64
	must(a.db.QueryRow("SELECT coalesce(max(event_id),0) FROM event_outbox").Scan(&before))
	finish := func(worker, attempt string) {
		t.Helper()
		must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, DecisionID: attempt, Status: "succeeded", Log: "done"}))
		if m := readAgentProbeFrame(t, ws); m.Type != "worker_result_ack" || m.WorkerID != worker || m.DecisionID != attempt {
			t.Fatalf("wrong terminal ACK %s", m.Type)
		}
	}
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: stale, Question: &reauditQuestion}))
	if m := readAgentProbeFrame(t, ws); m.Type != protocol.WorkerResultAck || m.WorkerID != stale || m.DecisionID != "" {
		t.Fatal("missing stale question ACK")
	}
	finish(stale, id())
	if !exists(ctx, a.db, "SELECT FROM workers WHERE id=$1 AND status='running'", stale) {
		t.Fatal("old attempt took over")
	}
	finish(stale, decision)
	finish(live, "")
	finish(expired, "")
	if !exists(ctx, a.db, "SELECT FROM workers WHERE id=$1 AND status='failed'", expired) {
		t.Fatal("late result overwrote expiry")
	}
	finish(report, "")
	disconnect(ws)
	ws = connect([]string{}, protocol.WorkerReconcileItem{WorkerID: report, Status: "result"})
	finish(report, "")
	for _, worker := range []string{live, report, stale} {
		if !exists(ctx, a.db, `SELECT FROM workers WHERE id=$1 AND status='succeeded' AND log_summary='done' AND (SELECT count(*) FROM event_outbox WHERE resource_id=$1 AND type='worker.updated' AND event_id>$2)=1`, worker, before) {
			t.Fatal("lost or repeated terminal event")
		}
	}
	disconnect(ws)
}

func TestWorkerRuntimeLeaseExpiry(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	connect, disconnect := reauditSocket(t, a, p, "codex")
	ws := connect("device")
	w := reauditInsertWorker(a, p, bot, "device", "codex", "running", "")
	disconnect(ws, "device")
	a.reapWorkerLeases(t.Context())
	if !exists(t.Context(), a.db, "SELECT FROM workers WHERE id=$1 AND status='running'", w) {
		t.Fatal("early expiry")
	}
	exec(t.Context(), a.db, "UPDATE workers SET updated_at=now()-interval '46 seconds' WHERE id=$1", w)
	var before int64
	must(a.db.QueryRow("SELECT coalesce(max(event_id),0) FROM event_outbox").Scan(&before))
	a.reapWorkerLeases(t.Context())
	a.reapWorkerLeases(t.Context())
	if !exists(t.Context(), a.db, `SELECT FROM workers WHERE id=$1 AND status='failed' AND failure->>'code'='disconnect_expired'
        AND (SELECT count(*) FROM event_outbox WHERE resource_id=$1 AND type='worker.updated' AND event_id>$2)=1
        AND NOT EXISTS(SELECT FROM worker_commands WHERE worker_id=$1 AND command_type='worker_resume')`, w, before) {
		t.Fatal("lost or duplicated offline expiry")
	}
}

func TestWorkerRuntimeFailureIngress(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	connect, disconnect := reauditSocket(t, a, p, "codex")
	ws := connect("device")
	defer disconnect(ws, "device")
	w := reauditInsertWorker(a, p, bot, "device", "codex", "running", "")
	var out bytes.Buffer
	prev := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(prev)
	var f protocol.WorkerFailure
	must(json.Unmarshal([]byte(`{"code":"agent_signaled","reason":"fixture-private","suggested_action":"fixture-private","engine":"fixture-private","exit_code":-1,"diagnostics":{"stage":"run","reason":"agent_signaled","signal":"SIGKILL","terminal_frame_seen":true,"summary_present":false,"report_present":true,"stdout_bytes":37,"stderr_bytes":18,"elapsed_ms":320}}`), &f))
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, Status: "failed", WorkerID: w, Log: "fixture-private", Failure: &f}))
	partial := reauditInsertWorker(a, p, bot, "device", "codex", "running", "")
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, Status: "succeeded", WorkerID: partial, Log: "done", ReportUnavailable: true}))
	reauditHeartbeat(t, ws)
	log.SetOutput(prev)
	if !strings.Contains(out.String(), "status=succeeded stage=report reason=report_failed") || !exists(t.Context(), a.db, "SELECT FROM workers WHERE id=$1 AND status='succeeded' AND failure IS NULL AND log_summary LIKE '%done%'", partial) {
		t.Fatal("report issue hid the execution outcome")
	}
	var raw, summary string
	must(a.db.QueryRow("SELECT failure::text,log_summary FROM workers WHERE id=$1", w).Scan(&raw, &summary))
	if strings.Contains(raw+summary+out.String(), "fixture-private") || !strings.Contains(raw, "SIGKILL") || !strings.Contains(summary, "SIGKILL") || !strings.Contains(raw, "320") || !strings.Contains(raw, "37") || !strings.Contains(raw, "18") {
		t.Fatal("terminal facts overwritten or private diagnostics leaked")
	}
	for _, part := range []string{"event=worker_terminal", "worker_id=" + w, "attempt=1", "epoch=", "stage=run", "reason=agent_signaled", "exit_code=-1", "signal=SIGKILL"} {
		if !strings.Contains(out.String(), part) {
			t.Fatal("missing terminal correlation", part)
		}
	}
	canceled := terminalFailure(protocol.Message{Status: "canceled", Failure: &f}, "", "zh")
	if canceled.Code != "execution_canceled" || canceled.ExitCode != -1 || canceled.Diagnostics.Signal != "SIGKILL" {
		t.Fatal("cancel discarded process facts")
	}
	must(json.Unmarshal([]byte(`{"code":"fixture-private","diagnostics":{"stage":"fixture-private","signal":"fixture-private","reason":"fixture-private","stdout_bytes":-9,"elapsed_ms":-1}}`), &f))
	safe := mustJSON(terminalFailure(protocol.Message{Status: "failed", Failure: &f}, "fixture-private", "zh"))
	if bytes.Contains(safe, []byte("fixture-private")) || bytes.Contains(safe, []byte(":-9")) {
		t.Fatal("unsafe diagnostic projection")
	}
}

func TestWorkerRuntimeStop(t *testing.T) {
	for _, cause := range []string{"cancel", "reopen", "stop", "all", "worker", "panel", "dialog", "error", "timeout"} {
		t.Run(cause, func(t *testing.T) {
			a := platformTestApp(t)
			p, bot := reauditOwner(t, a)
			ctx := t.Context()
			f := collaborationFixture{t: t, a: a, p: p, ctx: ctx}
			session, turn := a.createChatSession(ctx, a.db, p, bot, "Worker runtime"), id()
			exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", session, turn)
			token := f.cap(p, bot, session, turn)
			deviceTurnInput(ctx, a.db, session, turn, id())
			task := f.tool(token, "create_task", map[string]any{"title": "fixture", "description": "goal"}, 201)["id"].(string)
			connect, disconnect := reauditSocket(t, a, p, "codex")
			ws := connect("device")
			defer disconnect(ws, "device")
			exec(ctx, a.db, "UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='device'", p.UserID)
			running := f.tool(token, "run_on_node", map[string]any{"node_id": "device", "task": "run", "task_id": task}, 202)["worker_id"].(string)
			if got := readSharedDispatch(t, ws).Job.ID; got != running {
				t.Fatal("wrong dispatch")
			}
			must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerRunning, WorkerID: running}))
			reauditHeartbeat(t, ws)
			sibling := session
			if cause == "all" {
				sibling = a.createChatSession(ctx, a.db, p, bot, "Separate topic")
				exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", session)
			}
			queued := f.workerOnTask(sibling, bot, "device", "queued", task)
			other := f.workerOnTask(sibling, bot, "device", "queued", "")
			switch cause {
			case "cancel":
				callPlatform(t, a, "PATCH", "/api/v1/tasks/"+task, "updateTask", `{"status":"canceled"}`, false, 200)
			case "reopen":
				callPlatform(t, a, "PATCH", "/api/v1/tasks/"+task, "updateTask", `{"status":"done"}`, false, 200)
				f.fact("SELECT FROM workers WHERE id=$1 AND status='running'", running)
				callPlatform(t, a, "POST", "/api/v1/tasks/"+task+"/reopen", "reopenTask", "", false, 200)
			case "stop", "all":
				body := "{}"
				if cause == "all" {
					body = `{"scope":"all"}`
				}
				api := foregroundTestAPI{t, a, p, bot, session}
				res := api.call(a.stopChatSession, "POST", session, body, "", 200)
				if res["canceled_workers"] != float64(2) {
					t.Fatal("stop did not account for running and queued workers")
				}
			case "panel", "dialog":
				selected := []string{running, other}
				stop := func(want float64) {
					var res map[string]any
					if cause == "dialog" {
						res = f.action(token, "executions.cancel", map[string]any{"activities": selected}, 200)
					} else {
						res = platformObject(t, callPlatform(t, a, "POST", "/api/v1/sessions/"+session+"/workers/cancel", "cancelSessionWorkers", string(mustJSON(map[string]any{"activities": selected})), false, 200))
					}
					if res["canceled_workers"] != want {
						t.Fatalf("stop count = %v, want %v", res, want)
					}
				}
				stop(2)
				f.fact("SELECT FROM workers WHERE id=$1 AND status='queued'", queued)
				f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
				late := f.workerOnTask(session, bot, "device", "queued", task)
				stop(0)
				f.fact("SELECT FROM workers WHERE id=$1 AND status='queued'", late)
				f.fact("SELECT FROM workers WHERE id=$1 AND status='queued'", queued)
				other, queued = queued, other
			case "worker":
				callPlatform(t, a, "POST", "/api/v1/workers/"+running+"/cancel", "cancelWorker", "", false, 200)
			case "error":
				a.finishPlainChat(p, session, turn, "", "", false, "upstream failed")
			case "timeout":
				exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_expires_at=now()-interval '1 second' WHERE id=$1", session)
				a.recoverForegroundTurn(ctx, expiredForeground{p, session, turn})
			}
			code := map[string]string{"error": "upstream_failed", "timeout": "upstream_timeout", "reopen": "attempt_superseded"}[cause]
			if code == "" {
				code = "execution_canceled"
			}
			for _, w := range []string{running, queued} {
				f.fact(`SELECT FROM workers WHERE id=$1 AND status='canceled' AND failure->>'code'=$2 AND EXISTS(SELECT FROM worker_commands WHERE worker_id=$1 AND command_type='worker_cancel')`, w, code)
			}
			f.fact("SELECT FROM workers WHERE id=$1 AND status='queued'", other)
			first, second := reauditReadCommand(t, ws, protocol.WorkerCancel), reauditReadCommand(t, ws, protocol.WorkerCancel)
			if first.WorkerID == second.WorkerID || first.WorkerID == other || second.WorkerID == other {
				t.Fatal("wrong canceled set")
			}
			reauditHeartbeat(t, ws)
		})
	}
}

func TestWorkerRuntimeReportReconnect(t *testing.T) {
	f, _, _ := personalFixture(t)
	ctx, a := f.ctx, f.a
	connect, disconnect := runtimeSocket(t, a, f.p)
	ws := connect([]string{})
	exec(ctx, a.db, `UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='device'`, f.p.UserID)
	exec(ctx, a.db, `INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,'device',$2,'codex','Codex',true,true)
       ON CONFLICT(user_id,node_id,engine) DO UPDATE SET enabled=true,ready=true`, f.p.UserID, id())
	ack := f.tool(f.sender, "use_action", map[string]any{"action": "cards.send", "input": map[string]string{"to": "device:device", "description": "Check release"}}, 202)
	w := readSharedDispatch(t, ws).Job.ID
	if ack["activity"] != w {
		t.Fatal("wrong worker")
	}
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerRunning, WorkerID: w}))
	body := strings.Repeat("r", protocol.MaxReportChunkBytes) + "尾部"
	first := protocol.Message{Type: protocol.WorkerReportChunk, WorkerID: w, ReportChunk: body[:protocol.MaxReportChunkBytes], ReportBytes: int64(len(body))}
	must(ws.WriteJSON(first))
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", ActiveWorkerIDs: &[]string{w}, Reconcile: []protocol.WorkerReconcileItem{{WorkerID: w, Status: "running"}}}))
	if readAgentProbeFrame(t, ws).Type != "heartbeat" {
		t.Fatal("missing report heartbeat")
	}
	f.fact("SELECT FROM task_reports WHERE worker_id=$1 AND connection_id IS NOT NULL AND received_bytes=$2", w, len(first.ReportChunk))
	disconnect(ws)
	proof := protocol.WorkerReconcileItem{WorkerID: w, Status: "result"}
	for range 2 {
		ws = connect([]string{}, proof)
		must(ws.WriteJSON(first))
		must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerReportChunk, WorkerID: w, ReportChunk: body[len(first.ReportChunk):], ReportOffset: int64(len(first.ReportChunk)), ReportBytes: int64(len(body))}))
		must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerResult, WorkerID: w, Status: "succeeded", Log: "done", ReportBytes: int64(len(body)), ReportDigest: fmt.Sprintf("%x", sha256.Sum256([]byte(body)))}))
		if m := readAgentProbeFrame(t, ws); m.Type != protocol.WorkerResultAck || m.WorkerID != w {
			t.Fatal("missing committed report ACK")
		}
		disconnect(ws)
	}
	f.fact("SELECT FROM task_cards WHERE kind='receipt' AND reply_to_card_id=$1 HAVING count(*)=1", w)
	f.fact("SELECT FROM task_reports WHERE worker_id=$1 AND connection_id IS NULL AND received_bytes=$2 HAVING count(*)=1", w, len(body))
	f.fact("SELECT FROM task_reports r JOIN task_report_chunks c USING(user_id,report_id) WHERE worker_id=$1 HAVING string_agg(c.body,'' ORDER BY c.char_offset)=$2", w, body)
}

func TestWorkerRuntimeSuperseded(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	connect, disconnect := runtimeSocket(t, a, p)
	ws := connect([]string{})
	defer disconnect(ws)
	w := reauditInsertWorker(a, p, bot, "device", "codex", "queued", "")
	newer := id()
	ctx := t.Context()
	var lost []string
	var drop []protocol.WorkerReconcileItem
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		exec(ctx, t, `UPDATE workers SET resume_history=jsonb_build_array(jsonb_build_object('question_id',$2::text)) WHERE id=$1`, w, newer)
		storeWorkerCommand(ctx, t, workerJob{Job: protocol.Job{ID: w, UserID: p.UserID, NodeID: "device"}}, protocol.WorkerResume, newer, &workerDecision{})
		n := &nodeConn{workerRuntime: true}
		lost, drop, _ = n.reconcileWorkers(ctx, t, p.UserID, "device", protocol.Message{ActiveWorkerIDs: &[]string{w}, Reconcile: []protocol.WorkerReconcileItem{{WorkerID: w, Status: "queued"}}}, true)
	})
	if len(lost) != 0 || len(drop) != 1 || drop[0].Status != "superseded" || drop[0].WorkerID != w {
		t.Fatal("old attempt resumed instead of waiting for the current command")
	}
}

func TestWorkerRuntimeResumeRetry(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	open, disconnect := runtimeSocket(t, a, p)
	ws := open([]string{})
	defer disconnect(ws)
	w := reauditInsertWorker(a, p, bot, "device", "codex", "queued", "")
	d := id()
	ctx := t.Context()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		exec(ctx, t, `UPDATE workers SET resume_history=jsonb_build_array(jsonb_build_object('question_id',$2::text)) WHERE id=$1`, w, d)
		storeWorkerCommand(ctx, t, workerJob{Job: protocol.Job{ID: w, UserID: p.UserID, NodeID: "device"}}, protocol.WorkerResume, d, &workerDecision{})
	})
	beat := protocol.Message{Type: "heartbeat", WorkerRuntimeV1: true, ActiveWorkerIDs: &[]string{}}
	for range 256 {
		beat.Reconcile = append(beat.Reconcile, protocol.WorkerReconcileItem{WorkerID: id(), Status: "result"})
	}
	must(ws.WriteJSON(beat))
	if m := readAgentProbeFrame(t, ws); m.Type != "heartbeat" {
		t.Fatal("retried while full")
	}
	beat.Reconcile = nil
	must(ws.WriteJSON(beat))
	cmd := readAgentProbeFrame(t, ws)
	if cmd.Type != protocol.WorkerResume || cmd.WorkerID != w || cmd.DecisionID != d || cmd.CommandID == "" {
		t.Fatal("missing unaccepted resume")
	}
	if m := readAgentProbeFrame(t, ws); m.Type != "heartbeat" {
		t.Fatal("duplicate command")
	}
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: w, CommandID: cmd.CommandID, DecisionID: d}))
	must(ws.WriteJSON(beat))
	if m := readAgentProbeFrame(t, ws); m.Type != "heartbeat" {
		t.Fatal("redelivered an acknowledged command")
	}
}

func TestWorkerRuntimeRevocation(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := t.Context()
	a.seats = &seatPolicy{limit: func(context.Context, actor) (int, error) { return 3, nil }, revoke: func(context.Context, seatSession) error { return nil }}
	configure := func(sid string) *http.Request {
		r := httptest.NewRequest("POST", "/", nil)
		r.Header.Set("X-Identity-Session-ID", sid)
		r.Header.Set("X-Gateway-Client-ID", "skiff-client")
		r.Header.Set("X-Skiff-Client", "desktop")
		v := a.decideSeat(ctx, p, r, "me", nil, "")
		if v.Status != "active" {
			t.Fatal("seat")
		}
		exec(ctx, a.db, "UPDATE device_seats SET node_id='device' WHERE id=$1", v.AttemptID)
		return r
	}
	connect, disconnect := runtimeSocket(t, a, p)
	ws := connect([]string{})
	running := reauditInsertWorker(a, p, bot, "device", "codex", "running", "")
	queued := reauditInsertWorker(a, p, bot, "device", "codex", "queued", "")
	other := reauditInsertWorker(a, p, bot, "fixture-host", "codex", "running", "")
	disconnect(ws)
	old := configure("before")
	current := configure("current")
	a.decideSeat(ctx, p, old, "logoutSeat", nil, "")
	if !exists(ctx, a.db, `SELECT FROM workers WHERE id IN ($1,$2) AND status IN ('queued','running') HAVING count(*)=2`, running, queued) {
		t.Fatal("older seat stopped the current owner")
	}
	a.decideSeat(ctx, p, current, "logoutSeat", nil, "")
	if !exists(ctx, a.db, `SELECT FROM workers WHERE id IN ($1,$2) AND status='canceled' AND failure->>'code'='device_revoked' HAVING count(*)=2`, running, queued) ||
		!exists(ctx, a.db, `SELECT FROM workers WHERE id=$1 AND status='running'`, other) {
		t.Fatal("revocation granted a lease or escaped its device")
	}
}
