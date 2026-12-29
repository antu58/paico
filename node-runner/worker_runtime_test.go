//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

// Synthetic replay of the missing #1075 facts. Even the fixture body must
// stay out of logs and frames. Exit 0 with no result differs from no process.
func TestWorkerRuntimeDiagnostics(t *testing.T) {
	isolatedAgentHome(t)
	for _, tc := range []struct {
		name, script, stage, code, signal string
		exit                              int
		terminal, summary                 bool
	}{
		{"exit", "exit 17", "run", "agent_exit_nonzero", "", 17, false, false},
		{"kill", "kill -KILL $$", "run", "agent_signaled", "SIGKILL", -1, false, false},
		{"term", "kill -TERM $$", "run", "agent_signaled", "SIGTERM", -1, false, false},
		{"turn", `echo '{"type":"turn.failed","error":{"message":"fixture-private"}}'`, "run", "turn_failed", "", 0, true, false},
		{"failed with status", `echo '{"type":"turn.failed","error":{"message":"fixture-private"}}'; exit 13`, "run", "turn_failed", "", 13, true, false},
		{"malformed", `echo '{"type": fixture-private'`, "parse", "parse_failed", "", 0, false, false},
		{"no frame", `echo '{"type":"thread.started"}'`, "parse", "no_terminal_frame", "", 0, false, false},
		{"empty", `echo '{"type":"turn.completed"}'`, "parse", "empty_result", "", 0, true, false},
		{"candidate only", `echo '{"type":"item.completed","item":{"type":"agent_message","text":"fixture-private"}}'`, "parse", "no_terminal_frame", "", 0, false, true},
		{"truncated failure", `echo '{"type":"item.completed","item":{"type":"agent_message","text":"fixture-private"}}'; echo '{"type":"turn.failed",'`, "parse", "parse_failed", "", 0, false, true},
		{"truncated success", `echo '{"type":"item.completed","item":{"type":"agent_message","text":"fixture-private"}}'; echo '{"type":"turn.completed",'`, "parse", "parse_failed", "", 0, false, true},
		{"summary and exit", `echo '{"type":"item.completed","item":{"type":"agent_message","text":"fixture-private"}}'; exit 11`, "run", "agent_exit_nonzero", "", 11, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, j, _ := localFixture(t, "codex", "echo 'fixture-private /Users/fixture-private' >&2\n"+tc.script)
			conn, frames := workerSocket(t)
			runJob(t.Context(), c, &cache{}, conn, j)
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			raw, _ := json.Marshal(m)
			if strings.Contains(string(raw), "fixture-private") || strings.Contains(string(raw), j.Path) {
				t.Fatal("failure leaked CLI body")
			}
			if m.Status != "failed" || m.Failure == nil || m.Failure.Code != tc.code || m.Failure.ExitCode != tc.exit {
				t.Fatalf("expected %s status %d, got %+v", tc.code, tc.exit, m.Failure)
			}
			var v struct {
				Failure struct {
					Diagnostics map[string]any `json:"diagnostics"`
				} `json:"failure"`
			}
			if err := json.Unmarshal(raw, &v); err != nil {
				t.Fatal(err)
			}
			d := v.Failure.Diagnostics
			if d["stage"] != tc.stage || d["reason"] != tc.code || d["terminal_frame_seen"] != tc.terminal || d["summary_present"] != tc.summary || d["report_present"] != false || d["elapsed_ms"] == nil || d["stdout_bytes"] == nil || d["stderr_bytes"] == nil || d["stderr_bytes"].(float64) <= 0 || (tc.signal != "" && d["signal"] != tc.signal) {
				t.Fatalf("invalid diagnostics for %s: %v", tc.code, d)
			}
		})
	}
}

func TestWorkerRuntimeResample(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", `echo '{"type":"worker_result","summary":"done"}'`)
	q, frames := testQueue(t, c)
	if err := q.conn.BindWorkers(nil); err != nil {
		t.Fatal(err)
	}
	first, release := make(chan struct{}), make(chan struct{})
	var count atomic.Int32
	q.threshold = 80
	q.sample = func(ctx context.Context) (float64, float64) {
		switch count.Add(1) {
		case 1:
			close(first)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return 0, 0
		case 2:
			return 0, 0
		}
		return 95, 0
	}
	q.submitDispatch(j, "")
	<-first
	other := j
	other.ID = strings.Repeat("c", 32)
	q.submitDispatch(other, "")
	q.disconnected()
	if err := q.reconnect(nil); err != nil {
		t.Fatal(err)
	}
	close(release)
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	requireFrame(t, frames, protocol.WorkerResult, j.ID)
	q.conn.AckWorkerResult(j.ID, "")
	for until := time.Now().Add(2 * time.Second); count.Load() < 3 && time.Now().Before(until); {
		time.Sleep(time.Millisecond)
	}
	q.mu.Lock()
	held := len(q.pending) == 1 && q.pending[0].job.ID == other.ID
	q.mu.Unlock()
	if !held || count.Load() < 3 {
		t.Fatal("single low-load sample admitted multiple jobs")
	}
	q.cancel(other.ID, nil)
	if !q.conn.Idle(nil) {
		t.Fatal("canceled queue stayed busy")
	}
}

func TestWorkerRuntimeUnknownLock(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "touch duplicate")
	mark := filepath.Join(testDir(t, filepath.Join(c.StateDir, "worker-active")), hash([]byte(j.ID)))
	writeFixture(t, mark, "unverified-owner")
	conn, frames := workerSocket(t)
	runJob(t.Context(), c, &cache{}, conn, j)
	m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
	if m.Failure == nil || m.Failure.Code != "stale_lock_conflict" {
		t.Fatal("unknown owner not diagnosed")
	}
	checkFixture(t, mark, "unverified-owner")
	if _, err := os.Stat(filepath.Join(j.Path, "duplicate")); !os.IsNotExist(err) {
		t.Fatal("unverified lock stolen")
	}
}

type runtimeWire struct{ frames []protocol.Message }

func (*runtimeWire) Close() error       { return nil }
func (*runtimeWire) ReadJSON(any) error { return context.Canceled }
func (w *runtimeWire) WriteJSON(v any) error {
	w.frames = append(w.frames, v.(protocol.Message))
	return nil
}

func TestWorkerRuntimeQueueTimeout(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "touch late")
	synctest.Test(t, func(t *testing.T) {
		wire := &runtimeWire{}
		conn := &connection{Connection: host.NewTransport(wire, c.UserID, c.NodeID)}
		q := &workerQueue{ctx: t.Context(), config: c, cache: &cache{}, wg: &sync.WaitGroup{}, conn: conn, sample: func(context.Context) (float64, float64) { return 100, 0 }, threshold: 85}
		q.submitDispatch(j, "")
		time.Sleep(host.WorkerQueueTimeout + time.Second)
		synctest.Wait()
		if len(wire.frames) != 1 || wire.frames[0].Type != protocol.WorkerResult || wire.frames[0].Failure == nil || wire.frames[0].Failure.Code != "queue_timeout" || len(q.pending) != 0 || !conn.Idle(nil) {
			t.Fatal("queue deadline not enforced")
		}
	})
	if _, err := os.Stat(filepath.Join(j.Path, "late")); !os.IsNotExist(err) {
		t.Fatal("expired job started")
	}
}

func TestWorkerRuntimeCrashLock(t *testing.T) {
	const task = "fixture-task"
	if state := os.Getenv("PAICO_TEST_LOCK_DIR"); state != "" {
		owner, err := lockWorker(state, task)
		if err != nil {
			t.Fatal(err)
		}
		defer owner.Close()
		writeFixture(t, filepath.Join(state, "locked"), "")
		time.Sleep(time.Minute)
		return
	}
	state := t.TempDir()
	cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestWorkerRuntimeCrashLock$")
	cmd.Env = append(os.Environ(), "PAICO_TEST_LOCK_DIR="+state)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	waitWorkerFile(t, state, "locked")
	if f, err := lockWorker(state, task); err == nil {
		f.Close()
		t.Fatal("stole live worker lock")
	}
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	if cmd.Wait() == nil {
		t.Fatal("expected killed owner")
	}
	f, err := lockWorker(state, task)
	if err != nil {
		t.Fatal("orphaned lock was not reclaimed", err)
	}
	f.Close()
}

func TestWorkerRuntimeSocketReplay(t *testing.T) {
	isolatedAgentHome(t)
	body := strings.Repeat("result-", 12000)
	c, j, _ := localFixture(t, "zcode", `[ "${PWD##*/}" = project ] || exit 0
echo ran >> starts
while [ ! -e release ]; do /bin/sleep 0.02; done
echo '{"type":"worker_result","summary":"`+body+`"}'`)
	j.NativeExecution = true
	ctx, cancel := context.WithTimeout(t.Context(), 35*time.Second)
	sockets := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := websocket.Upgrader{}
		if ws, err := u.Upgrade(w, r, nil); err == nil {
			sockets <- ws
		}
	}))
	defer server.Close()
	c.Server = server.URL
	tokens := newTokenSource("fixture")
	tokens.control = &desktopControl{cancel: cancel}
	samples := &nodeTelemetry{}
	var ws *websocket.Conn
	var run sync.WaitGroup
	closeSocket := func() {
		if ws != nil {
			ws.Close()
		}
		run.Wait()
	}
	defer func() {
		cancel()
		closeSocket()
		if q := tokens.workers; q != nil {
			q.wg.Wait()
			q.conn.DiscardWorkerResults()
			q.offline.Stop()
		}
	}()
	read := func() protocol.Message {
		t.Helper()
		var m protocol.Message
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	send := func(m protocol.Message) {
		t.Helper()
		if err := ws.WriteJSON(m); err != nil {
			t.Fatal(err)
		}
	}
	connect := func(want string, v1 bool) {
		t.Helper()
		run.Go(func() { _ = connectWithTokens(ctx, c, tokens, samples, idleLoad) })
		select {
		case ws = <-sockets:
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		ws.SetReadDeadline(time.Now().Add(8 * time.Second))
		reg := read()
		if reg.Type != "register" || !reg.WorkerRuntimeV1 || reg.ActiveWorkerIDs == nil {
			t.Fatal("missing runtime registration")
		}
		if want != "" && (len(reg.Reconcile) != 1 || reg.Reconcile[0].WorkerID != j.ID || reg.Reconcile[0].Status != want) {
			t.Fatalf("missing %s proof: %+v", want, reg.Reconcile)
		}
		if (len(*reg.ActiveWorkerIDs) == 1) != (want == "running") {
			t.Fatal("incorrect liveness proof")
		}
		send(protocol.Message{Type: "registered", NativeExecution: true, WorkerRuntimeV1: v1, NodeID: j.NodeID, UserID: j.UserID})
	}
	connect("", true)
	send(protocol.Message{Type: "dispatch", Job: &j})
	for m := read(); m.Type != protocol.WorkerRunning; m = read() {
		if m.Type != "heartbeat" {
			t.Fatal("unexpected start", m.Type)
		}
	}
	waitWorkerFile(t, j.Path, "starts")
	closeSocket()
	connect("running", true)
	for read().Type != "heartbeat" {
	}
	closeSocket()
	tokens.control.command("drain")
	if h := tokens.control.health(); ctx.Err() != nil || !h.Draining || !h.Busy || len(h.Workers) != 1 {
		t.Fatal("drain lost offline worker")
	}
	writeFixture(t, filepath.Join(j.Path, "release"), "")
	tokens.workers.wg.Wait()
	if h := tokens.control.health(); !h.Busy || len(h.Workers) != 0 {
		t.Fatal("drain ignored offline result")
	}
	connect("result", false)
	var unconfirmed protocol.Message
	if ws.ReadJSON(&unconfirmed) == nil && unconfirmed.Type != "heartbeat" {
		t.Fatal("sent an ACK-required result to an incompatible connection")
	}
	closeSocket()
	if !tokens.control.health().Busy {
		t.Fatal("downgrade discarded unacknowledged result")
	}
	for i := range 2 {
		connect("result", true)
		var report strings.Builder
		for {
			m := read()
			if m.Type == "heartbeat" {
				continue
			}
			if m.Type == protocol.WorkerReportChunk {
				if int64(report.Len()) != m.ReportOffset {
					t.Fatal("wrong replay offset")
				}
				report.WriteString(m.ReportChunk)
				continue
			}
			if m.Type != protocol.WorkerResult || m.Status != "succeeded" || m.ReportUnavailable || m.ReportBytes != int64(len(body)) || report.String() != body {
				t.Fatalf("failed offline replay %s %d", m.Type, report.Len())
			}
			break
		}
		if i == 1 {
			send(protocol.Message{Type: protocol.WorkerResultAck, WorkerID: j.ID})
			for until := time.Now().Add(3 * time.Second); !tokens.workers.conn.Idle(nil); {
				if time.Now().After(until) {
					t.Fatal("ACK did not drain outbox")
				}
				time.Sleep(time.Millisecond)
			}
			select {
			case <-ctx.Done():
			case <-time.After(2 * time.Second):
				t.Fatal("ACK did not finish drain")
			}
		}
		closeSocket()
	}
	checkFixture(t, filepath.Join(j.Path, "starts"), "ran\n")
}

func TestWorkerRuntimeStopTreeAndQueue(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", `/bin/sleep 60 & child=$!
echo "$$ $child" > tree
wait`)
	c2, j2, _ := localFixture(t, "zcode", "touch late")
	j.TaskID, j2.TaskID = "one-task", "one-task"
	j2.ID = strings.Repeat("d", 32)
	running, frames := testQueue(t, c)
	queued, pending := testQueue(t, c2)
	queued.sample, queued.threshold = highLoad, 90
	running.submitDispatch(j, "")
	queued.submitDispatch(j2, "")
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	file := waitWorkerFile(t, j.Path, "tree")
	pids, err := os.ReadFile(file)
	var parent, child int
	if _, parse := fmt.Sscan(string(pids), &parent, &child); parse != nil || err != nil || parent < 2 || child < 2 {
		t.Fatal("process fixture")
	}
	for _, v := range []struct {
		q *workerQueue
		j protocol.Job
	}{{running, j}, {queued, j2}} {
		m := protocol.Message{Type: protocol.WorkerCancel, WorkerID: v.j.ID, CommandID: "stop", DecisionID: "cancel"}
		if err := v.q.accept(m); err != nil {
			t.Fatal(err)
		}
	}
	requireFrame(t, pending, protocol.WorkerCommandAck, j2.ID)
	running.wg.Wait()
	queued.wg.Wait()
	queued.sample = idleLoad
	queued.submitDispatch(j2, "")
	queued.wg.Wait()
	if _, err := os.Stat(filepath.Join(j2.Path, "late")); !os.IsNotExist(err) {
		t.Fatal("stopped queued sibling wrote after cancellation")
	}
	for _, pid := range []int{parent, child} {
		for until := time.Now().Add(2 * time.Second); syscall.Kill(pid, 0) != syscall.ESRCH; {
			if time.Now().After(until) {
				t.Fatal("worker process survived cancellation")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	if !running.conn.Idle(nil) || !queued.conn.Idle(nil) {
		t.Fatal("worker state not drained")
	}
}

func TestWorkerRuntimeLeaseClock(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "touch late")
	synctest.Test(t, func(t *testing.T) {
		conn := &connection{Connection: host.NewTransport(&runtimeWire{}, c.UserID, c.NodeID)}
		if err := conn.BindWorkers(nil); err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancelCause(t.Context())
		q := &workerQueue{ctx: t.Context(), config: c, cache: &cache{}, wg: &sync.WaitGroup{}, conn: conn,
			running: map[string]context.CancelCauseFunc{j.ID: stop}, canceled: map[string]bool{}}
		if !conn.ReserveWorker(j) || conn.StartWorker(j.ID, "", "") != nil {
			t.Fatal("failed to start")
		}
		waiting := strings.Repeat("c", 32)
		conn.QuestionWorker(waiting, "", &protocol.WorkerQuestionPayload{})
		conn.AckWorkerResult(waiting, "")
		time.Sleep(protocol.WorkerLease - time.Second)
		q.disconnected()
		if ctx.Err() != nil {
			t.Fatal("premature expiry")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		if ctx.Err() == nil || !q.canceled[j.ID] || q.canceled[waiting] {
			t.Fatal("socket timeout restarted lease or canceled a durable question")
		}
	})
}

func TestWorkerRuntimeSuperseded(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "touch late")
	synctest.Test(t, func(t *testing.T) {
		conn := &connection{Connection: host.NewTransport(&runtimeWire{}, c.UserID, c.NodeID)}
		if err := conn.BindWorkers(nil); err != nil {
			t.Fatal(err)
		}
		q := &workerQueue{ctx: t.Context(), config: c, cache: &cache{}, wg: &sync.WaitGroup{}, conn: conn, canceled: map[string]bool{}}
		q.disconnected()
		q.submitDispatch(j, "")
		if err := q.reconnect([]protocol.WorkerReconcileItem{{WorkerID: j.ID, Status: "superseded"}}); err != nil {
			t.Fatal(err)
		}
		if len(q.pending) != 0 || q.canceled[j.ID] || !q.conn.Idle(nil) {
			t.Fatal("old queue started or newer attempt was fenced")
		}
		j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: strings.Repeat("f", 32)}}
		if !q.conn.ReserveWorker(j) {
			t.Fatal("current attempt was rejected")
		}
	})
}

func TestWorkerRuntimeLockInheritance(t *testing.T) {
	state := t.TempDir()
	lock, err := lockWorker(state, "fixture")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "/bin/sleep", "30")
	configureProcess(cmd)
	if err = inheritWorkerLock(cmd, lock); err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	lock.Close()
	if f, err := lockWorker(state, "fixture"); err == nil {
		f.Close()
		t.Fatal("surviving child lost its lock")
	}
	cmd.Process.Kill()
	cmd.Wait()
	f, err := lockWorker(state, "fixture")
	if err != nil {
		t.Fatal("dead child's reservation survived")
	}
	f.Close()
}

func TestWorkerRuntimePreflightAndSpawn(t *testing.T) {
	isolatedAgentHome(t)
	for _, tc := range []struct{ stage, code string }{
		{"preflight", "agent_not_installed"},
		{"spawn", "agent_start_failed"},
	} {
		t.Run(tc.stage, func(t *testing.T) {
			c, j, file := localFixture(t, "codex", "")
			if tc.stage == "preflight" {
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(file, []byte("#!/no/fixture-private\n"), 0700); err != nil {
				t.Fatal(err)
			}
			conn, frames := workerSocket(t)
			runJob(t.Context(), c, &cache{}, conn, j)
			if tc.stage == "spawn" {
				requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			}
			m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if m.Failure == nil || m.Failure.Code != tc.code || m.Failure.Diagnostics == nil || m.Failure.Diagnostics.Stage != tc.stage || m.Failure.Diagnostics.ProcessExitCode != nil || strings.Contains(m.Log, "fixture-private") {
				t.Fatal("failed preparation or launch looked like a process exit")
			}
		})
	}
}

func TestWorkerRuntimeRestoreOutcome(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "touch duplicate")
	decision := strings.Repeat("c", 32)
	r := workerCommandRecord{WorkerID: j.ID, CommandID: strings.Repeat("d", 32), CommandType: protocol.WorkerResume, DecisionID: decision, Status: "started"}
	if err := saveCommandState(c, j.ID, workerCommandState{Records: []workerCommandRecord{r}}); err != nil {
		t.Fatal(err)
	}
	wire := &runtimeWire{}
	conn := &connection{Connection: host.NewTransport(wire, c.UserID, c.NodeID)}
	if err := conn.BindWorkers(nil); err != nil {
		t.Fatal(err)
	}
	q := workerQueue{ctx: t.Context(), config: c, conn: conn, canceled: map[string]bool{}}
	if err := q.restoreCommands(); err != nil {
		t.Fatal(err)
	}
	if len(wire.frames) != 1 || wire.frames[0].Failure == nil || wire.frames[0].Failure.Code != "execution_interrupted" || conn.Idle(nil) {
		t.Fatal("interrupted job not held for explicit ACK")
	}
	conn.ReplayWorkerResults()
	if len(wire.frames) != 2 || wire.frames[1].DecisionID != decision || wire.frames[1].Type != protocol.WorkerResult {
		t.Fatal("wrong restored attempt")
	}
	conn.AckWorkerResult(j.ID, decision)
	if !conn.Idle(nil) {
		t.Fatal("restore did not drain")
	}
	if _, err := os.Stat(filepath.Join(j.Path, "duplicate")); !os.IsNotExist(err) {
		t.Fatal("blindly reran interrupted job")
	}
}

func TestWorkerRuntimeCancelStorage(t *testing.T) {
	for _, mode := range []string{"invalid", "readonly", "queued"} {
		t.Run(mode, func(t *testing.T) {
			c, j, _ := localFixture(t, "zcode", `echo started > started
while [ ! -e release ]; do /bin/sleep .02; done
echo changed > late
echo '{"type":"worker_result","summary":"done"}'`)
			q, frames := testQueue(t, c)
			if mode == "queued" {
				q.threshold, q.sample = 85, highLoad
			}
			q.submitDispatch(j, "")
			if mode != "queued" {
				requireFrame(t, frames, protocol.WorkerRunning, j.ID)
				waitWorkerFile(t, j.Path, "started")
			}
			path := commandStatePath(c, j.ID)
			dir := filepath.Dir(path)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if mode == "readonly" && os.Geteuid() != 0 {
				if err := os.Chmod(dir, 0500); err != nil {
					t.Fatal(err)
				}
				defer os.Chmod(dir, 0700)
			} else {
				writeFixture(t, path, "{")
			}
			stop := protocol.Message{Type: protocol.WorkerCancel, WorkerID: j.ID, CommandID: "stop", DecisionID: "cancel"}
			if err := q.accept(stop); err == nil || strings.Contains(err.Error(), c.StateDir) {
				t.Fatal("missing or unsafe cancellation storage error")
			}
			exited := make(chan struct{})
			go func() { q.wg.Wait(); close(exited) }()
			select {
			case <-exited:
			case <-time.After(2 * time.Second):
				t.Error("stop waited for local storage")
			}
			writeFixture(t, filepath.Join(j.Path, "release"), "")
			if mode == "queued" {
				q.mu.Lock()
				q.launchLocked(true)
				q.mu.Unlock()
			}
			q.wg.Wait()
			if _, err := os.Stat(filepath.Join(j.Path, "late")); !os.IsNotExist(err) {
				t.Fatal("write after cancel")
			}
			if err := os.Chmod(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if err := q.accept(stop); err != nil {
				t.Fatal(err)
			}
			for {
				select {
				case m := <-frames:
					if m.Type != protocol.WorkerCommandAck {
						continue
					}
					state, err := loadCommandState(c, j.ID)
					if err != nil || !state.Canceled {
						t.Fatal("missing durable cancellation")
					}
				case <-time.After(2 * time.Second):
					t.Fatal("missing retry ACK")
				}
				break
			}
			restarted, _ := testQueue(t, c)
			restarted.submitDispatch(j, "")
			restarted.wg.Wait()
			if _, err := os.Stat(filepath.Join(j.Path, "late")); !os.IsNotExist(err) {
				t.Fatal("replayed a canceled dispatch")
			}
		})
	}
}

func TestWorkerRuntimeDowngrade(t *testing.T) {
	isolatedAgentHome(t)
	c, j, _ := localFixture(t, "zcode", "exit 0")
	tokens := newTokenSource("fixture")
	telemetry := &nodeTelemetry{}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Second)
	defer cancel()
	for _, v1 := range []bool{false, true, false, false, true} {
		got := make(chan bool, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			u := websocket.Upgrader{}
			ws, err := u.Upgrade(w, r, nil)
			if err != nil {
				got <- false
				return
			}
			defer ws.Close()
			ws.SetReadDeadline(time.Now().Add(8 * time.Second))
			var m protocol.Message
			if ws.ReadJSON(&m) != nil || !m.WorkerRuntimeV1 || ws.WriteJSON(protocol.Message{Type: "registered", NodeID: j.NodeID, UserID: j.UserID, NativeExecution: true, WorkerRuntimeV1: v1}) != nil {
				got <- false
				return
			}
			for ws.ReadJSON(&m) == nil {
				if m.Type == "heartbeat" {
					got <- true
					return
				}
			}
			got <- false
		}))
		c.Server = srv.URL
		err := connectWithTokens(ctx, c, tokens, telemetry, idleLoad)
		srv.Close()
		select {
		case ok := <-got:
			if ok {
				continue
			}
		default:
		}
		t.Fatalf("missing idle heartbeat with v1=%t: %v", v1, err)
	}
	if q := tokens.workers; q != nil {
		q.offline.Stop()
	}
}

func loadedQueue(t *testing.T, c config) (*workerQueue, *runtimeWire, func()) {
	t.Helper()
	wire := &runtimeWire{}
	conn := &connection{Connection: host.NewTransport(wire, c.UserID, c.NodeID)}
	if err := conn.BindWorkers(nil); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	q := &workerQueue{ctx: ctx, config: c, cache: &cache{}, wg: new(sync.WaitGroup), conn: conn, threshold: 85, sample: highLoad, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
	return q, wire, func() { cancel(); q.wg.Wait(); conn.DiscardWorkerResults() }
}

func TestWorkerRuntimeFullRecovery(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "exit 7")
	synctest.Test(t, func(t *testing.T) {
		first, wire, stop := loadedQueue(t, c)
		defer stop()
		const size = 256
		for i := 1; i <= size; i++ {
			job := j
			job.ID = fmt.Sprintf("%032x", i)
			first.submitDispatch(job, "")
		}
		synctest.Wait()
		time.Sleep(host.WorkerQueueTimeout - time.Second)
		for i := 1; i <= size; i++ {
			job := j
			job.ID = fmt.Sprintf("%032x", i)
			decision := fmt.Sprintf("%032x", 1000+i)
			job.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: decision, Guidance: "change"}}
			if err := first.accept(protocol.Message{Type: protocol.WorkerResume, Job: &job, WorkerID: job.ID, CommandID: fmt.Sprintf("%032x", 2000+i), DecisionID: decision, Decision: &job.ResumeHistory[0]}); err != nil {
				t.Fatal(err)
			}
		}
		stop()
		if len(wire.frames) != size || len(first.pending) != size {
			t.Fatal("initial admission failed")
		}
		q, wire, finish := loadedQueue(t, c)
		defer finish()
		if err := q.restoreCommands(); err != nil {
			t.Fatal(err)
		}
		if len(wire.frames) != 1 || len(wire.frames[0].Reconcile) != size {
			t.Fatal("partial recovery")
		}
		items := wire.frames[0].Reconcile
		for i := range items {
			items[i].Status = "proceed"
		}
		if err := q.reconcile(items); err != nil {
			t.Fatal(err)
		}
		synctest.Wait()
		q.mu.Lock()
		queued := len(q.pending)
		q.mu.Unlock()
		if queued != size || len(q.conn.ActiveWorkerIDs()) != size {
			t.Fatal("lost accepted work during reconciliation")
		}
		time.Sleep(2 * time.Second)
		synctest.Wait()
		q.mu.Lock()
		queued = len(q.pending)
		q.mu.Unlock()
		if len(wire.frames) != size+1 || queued != 0 {
			t.Fatal("guidance or restart reset the deadline")
		}
		for _, m := range wire.frames[1:] {
			if m.Failure == nil || m.Failure.Code != "queue_timeout" || m.DecisionID == "" {
				t.Fatal("missing timeout attempt")
			}
			q.conn.AckWorkerResult(m.WorkerID, m.DecisionID)
		}
		if !q.conn.Idle(nil) {
			t.Fatal("phantom workers after ACKs")
		}
	})
}

func TestWorkerRuntimeResumeCapacity(t *testing.T) {
	// Missing CLI reaches the real preflight path without launching 256 processes.
	c, j, file := localFixture(t, "zcode", "exit 7")
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	first, wire, stop := loadedQueue(t, c)
	defer stop()
	const maxJobs = 256
	var m protocol.Message
	for i := 1; i <= maxJobs+1; i++ {
		job := j
		job.ID = fmt.Sprintf("%032x", i)
		d := protocol.WorkerDecisionPayload{QuestionID: fmt.Sprintf("%032x", i+1000), OptionID: "resume"}
		job.ResumeHistory = []protocol.WorkerDecisionPayload{d}
		m = protocol.Message{Type: protocol.WorkerResume, WorkerID: job.ID, Job: &job, CommandID: fmt.Sprintf("%032x", i+2000), DecisionID: d.QuestionID, Decision: &d}
		if err := first.accept(m); err != nil {
			t.Fatal(err)
		}
	}
	stop()
	if len(wire.frames) != maxJobs || len(first.pending) != maxJobs {
		t.Fatal("admitted or acknowledged overflow")
	}
	if _, err := os.Stat(commandStatePath(c, m.WorkerID)); !os.IsNotExist(err) {
		t.Fatal("persisted an unaccepted resume")
	}
	// An older release might already have acknowledged one more on disk.
	overflow := *m.Job
	overflow.ID = fmt.Sprintf("%032x", maxJobs+2)
	r := workerCommandRecord{WorkerID: overflow.ID, CommandType: m.Type, CommandID: m.CommandID, DecisionID: m.DecisionID, Status: "accepted", AcceptedAt: time.Now().UnixNano(), Job: &overflow}
	if err := saveCommandState(c, overflow.ID, workerCommandState{Records: []workerCommandRecord{r}}); err != nil {
		t.Fatal(err)
	}
	q, wire, finish := loadedQueue(t, c)
	defer finish()
	var samples atomic.Int32
	q.sample = func(context.Context) (float64, float64) { samples.Add(1); return 0, 0 }
	if err := q.restoreCommands(); err != nil {
		t.Fatal(err)
	}
	if len(wire.frames) != 2 || wire.frames[0].WorkerID != overflow.ID || wire.frames[0].Failure == nil || wire.frames[0].Failure.Code != "queue_full" || len(wire.frames[1].Reconcile) != maxJobs {
		t.Fatal("recovery must report overflow and reconcile every available slot")
	}
	items := wire.frames[1].Reconcile
	for i := range items {
		items[i].Status = "proceed"
	}
	if err := q.reconcile(items); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	starts, results := map[string]bool{}, map[string]bool{}
	for _, v := range wire.frames[2:] {
		switch v.Type {
		case protocol.WorkerRunning:
			starts[v.WorkerID] = true
		case protocol.WorkerResult:
			if v.Failure == nil || v.Failure.Code != "agent_not_installed" {
				t.Fatal("did not reach preflight")
			}
			results[v.WorkerID] = true
			q.conn.AckWorkerResult(v.WorkerID, v.DecisionID)
		}
	}
	if len(starts) != maxJobs || len(results) != maxJobs || samples.Load() != maxJobs || !q.conn.Idle(nil) {
		t.Fatal("recovery did not release every admission exactly once")
	}
	if err := q.accept(m); err != nil {
		t.Fatal(err)
	}
	q.wg.Wait()
	if last := wire.frames[len(wire.frames)-1]; last.WorkerID != m.WorkerID || last.Type != protocol.WorkerResult {
		t.Fatal("overflow could not be redelivered")
	}
}

func TestWorkerRuntimeDrainCapacity(t *testing.T) {
	for _, order := range []string{"report-first", "report-last"} {
		t.Run(order, func(t *testing.T) {
			c, j, _ := localFixture(t, "zcode", "exit 7")
			synctest.Test(t, func(t *testing.T) {
				q, _, stop := loadedQueue(t, c)
				defer stop()
				ops := newDeviceOperations(t.Context(), c, q.conn)
				want := map[string]bool{}
				reportID := j.ID
				if !q.conn.ReserveWorker(j) {
					t.Fatal("missing report slot")
				}
				want[reportID] = true
				for i := 1; i < 256; i++ {
					j.ID = fmt.Sprintf("%032x", i)
					ops.dispatch(q, j)
					want[j.ID] = true
				}
				synctest.Wait()
				time.Sleep(host.WorkerQueueTimeout - time.Second)
				synctest.Wait()
				if h := ops.health(true); len(h.Workers) != len(want) {
					t.Fatal("admission count mismatch")
				}
				j.ID = fmt.Sprintf("%032x", 257)
				ops.dispatch(q, j)
				expire := func() { time.Sleep(2 * time.Second); synctest.Wait() }
				if order == "report-last" {
					expire()
				}
				released := 0
				report := io.NewSectionReader(strings.NewReader("ready"), 0, 5)
				q.conn.FinishWorkerReport(protocol.Message{WorkerID: reportID, Status: "succeeded", Log: "summary"}, report, func() { released++ })
				if order == "report-first" {
					expire()
				}
				if released != 0 {
					t.Fatal("report released before ACK")
				}
				wire := &runtimeWire{}
				next := host.NewTransport(wire, c.UserID, c.NodeID)
				if err := next.BindWorkers(q.conn.Connection); err != nil {
					t.Fatal(err)
				}
				var snapshot protocol.Message
				next.WorkerSnapshot(&snapshot)
				if len(snapshot.Reconcile) != len(want) {
					t.Fatal("drain exceeded the reserved result capacity")
				}
				next.ReplayWorkerResults()
				for _, m := range wire.frames {
					if m.Type != protocol.WorkerResult {
						continue
					}
					if m.Failure != nil && m.Failure.Code == "queue_timeout" || m.WorkerID == reportID && m.ReportBytes == 5 && !m.ReportUnavailable {
						delete(want, m.WorkerID)
					}
					next.AckWorkerResult(m.WorkerID, m.DecisionID)
				}
				if len(want) != 0 || released != 1 || ops.health(false).Busy {
					t.Fatalf("drain lost %d accepted results", len(want))
				}
			})
		})
	}
}
