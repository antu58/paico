package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestDurableWorkerCommandAckAndQueuedReplay(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "printf 'executed\\n' >> runs.txt\nprintf '%s\\n' '{\"type\":\"worker_result\",\"summary\":\"done\"}'")
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "question", OptionID: "retry"}}
	m := protocol.Message{Type: protocol.WorkerResume, WorkerID: j.ID, CommandID: "command-one", DecisionID: "decision-one", Job: &j, Decision: &j.ResumeHistory[0]}
	makeQueue := func(ctx context.Context, wg *sync.WaitGroup) (*workerQueue, <-chan protocol.Message) {
		conn, frames := workerSocket(t)
		return &workerQueue{ctx: ctx, config: c, cache: &cache{root: filepath.Join(c.StateDir, "skill-cache")}, conn: conn, wg: wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}, frames
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	first, frames := makeQueue(ctx, &wg)
	first.threshold, first.sample = 90, highLoad
	if err := first.accept(m); err != nil {
		t.Fatal(err)
	}
	ack := requireFrame(t, frames, protocol.WorkerCommandAck, j.ID)
	if ack.CommandID != m.CommandID || ack.DecisionID != m.DecisionID {
		t.Fatal(ack)
	}
	state, err := loadCommandState(c, j.ID)
	if err != nil || len(state.Records) != 1 || state.Records[0].Status != "accepted" || state.Records[0].Job == nil {
		t.Fatalf("ack without durable queued command: %+v %v", state, err)
	}
	info, err := os.Stat(commandStatePath(c, j.ID))
	if err != nil || info.Mode().Perm() != 0600 {
		t.Fatal("command state not private", err)
	}
	if err := first.accept(m); err != nil {
		t.Fatal(err)
	}
	requireFrame(t, frames, protocol.WorkerCommandAck, j.ID)
	if len(first.pending) != 1 {
		t.Fatal("duplicate durable command queued")
	}
	cancel()
	wg.Wait()
	// New scheduler: server need not send the ACKed queued command again.
	ctx2, cancel2 := context.WithCancel(context.Background())
	defer cancel2()
	second, frames2 := makeQueue(ctx2, &wg)
	if err := second.restoreCommands(); err != nil {
		t.Fatal(err)
	}
	reconcile := requireFrame(t, frames2, protocol.WorkerReconcile, "")
	if len(reconcile.Reconcile) != 1 || reconcile.Reconcile[0] != (protocol.WorkerReconcileItem{WorkerID: j.ID, CommandID: m.CommandID, DecisionID: m.DecisionID, Status: "accepted"}) {
		t.Fatal(reconcile)
	}
	if err := second.conn.heartbeat(protocol.Message{}); err != nil {
		t.Fatal(err)
	}
	heartbeat := requireFrame(t, frames2, "heartbeat", "")
	if heartbeat.ActiveWorkerIDs == nil || len(*heartbeat.ActiveWorkerIDs) != 1 || (*heartbeat.ActiveWorkerIDs)[0] != j.ID {
		t.Fatal(heartbeat)
	}
	if _, err := os.Stat(filepath.Join(j.Path, "runs.txt")); !os.IsNotExist(err) {
		t.Fatal("ran before reconciliation")
	}
	// Disconnect again without a response: the accepted receipt must survive.
	cancel2()
	wg.Wait()
	ctx3, cancel3 := context.WithCancel(context.Background())
	defer cancel3()
	second, frames2 = makeQueue(ctx3, &wg)
	if err := second.restoreCommands(); err != nil {
		t.Fatal(err)
	}
	reconcile = requireFrame(t, frames2, protocol.WorkerReconcile, "")
	reconcile.Reconcile[0].Status = "proceed"
	if err := second.reconcile(reconcile.Reconcile); err != nil {
		t.Fatal(err)
	}
	running := requireFrame(t, frames2, protocol.WorkerRunning, j.ID)
	if running.CommandID != m.CommandID || running.DecisionID != m.DecisionID {
		t.Fatal(running)
	}
	if m := requireFrame(t, frames2, protocol.WorkerResult, j.ID); m.Status != "succeeded" {
		t.Fatal(m)
	}
	wg.Wait()
	// A replay with the same decision but a new command ID is also deduped.
	m.CommandID = "command-replay"
	if err := second.accept(m); err != nil {
		t.Fatal(err)
	}
	ack = requireFrame(t, frames2, protocol.WorkerCommandAck, j.ID)
	if ack.CommandID != m.CommandID {
		t.Fatal(ack)
	}
	body, err := os.ReadFile(filepath.Join(j.Path, "runs.txt"))
	if err != nil || string(body) != "executed\n" {
		t.Fatalf("command executed more than once: %q %v", body, err)
	}
	state, err = loadCommandState(c, j.ID)
	if err != nil || len(state.Records) != 2 || state.Records[0].Status != "handled" || state.Records[0].Job != nil {
		t.Fatalf("completed command retained task payload: %+v %v", state, err)
	}
}

func TestDurableWorkerCancelBeforeStartAndRunning(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "printf 'started' > started.txt\nwhile true; do sleep 0.05; done")
	conn, frames := workerSocket(t)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	q := &workerQueue{ctx: ctx, config: c, cache: &cache{root: filepath.Join(c.StateDir, "skill-cache")}, conn: conn, wg: &wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
	defer func() { cancel(); wg.Wait() }()
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "question", OptionID: "retry"}}
	resume := protocol.Message{Type: protocol.WorkerResume, WorkerID: j.ID, CommandID: "queued", DecisionID: "decision", Job: &j, Decision: &j.ResumeHistory[0]}
	var busy atomic.Bool
	busy.Store(true)
	q.threshold, q.sample = 90, func(context.Context) (float64, float64) {
		if busy.Load() {
			return 95, -1
		}
		return 0, -1
	}
	if err := q.accept(resume); err != nil {
		t.Fatal(err)
	}
	requireFrame(t, frames, protocol.WorkerCommandAck, j.ID)
	stop := protocol.Message{Type: protocol.WorkerCancel, WorkerID: j.ID, CommandID: "stop", DecisionID: "cancel"}
	if err := q.accept(stop); err != nil {
		t.Fatal(err)
	}
	requireFrame(t, frames, protocol.WorkerCommandAck, j.ID)
	state, err := loadCommandState(c, j.ID)
	if err != nil || !state.Canceled || len(q.pending) != 0 || len(state.Records) != 2 || state.Records[0].Job != nil {
		t.Fatalf("queued cancel not durable: %+v %v", state, err)
	}
	if err := q.accept(stop); err != nil {
		t.Fatal(err)
	}
	requireFrame(t, frames, protocol.WorkerCommandAck, j.ID)
	q.mu.Lock()
	busy.Store(false)
	q.startLocked()
	q.mu.Unlock()
	if _, err := os.Stat(filepath.Join(j.Path, "started.txt")); !os.IsNotExist(err) {
		t.Fatal("canceled queued command executed")
	}
	// A different worker starts immediately, and an immediate cancellation
	// must still be accepted even if the CLI has not yet launched.
	running := j
	running.ID = strings.Repeat("c", 32)
	resume.WorkerID, resume.CommandID, resume.DecisionID, resume.Job = running.ID, "running", "running-decision", &running
	if err := q.accept(resume); err != nil {
		t.Fatal(err)
	}
	requireFrame(t, frames, protocol.WorkerCommandAck, running.ID)
	requireFrame(t, frames, protocol.WorkerRunning, running.ID)
	stop.WorkerID, stop.CommandID = running.ID, "running-stop"
	if err := q.accept(stop); err != nil {
		t.Fatal(err)
	}
	// The ACK and canceled terminal frame can arrive in either order.
	seenAck := false
	for i := 0; i < 2; i++ {
		m := <-frames
		if m.WorkerID != running.ID {
			t.Fatal(m)
		}
		if m.Type == protocol.WorkerCommandAck {
			seenAck = true
		} else if m.Type != protocol.WorkerResult || m.Status != "canceled" {
			t.Fatal(m)
		}
	}
	if !seenAck {
		t.Fatal("cancel not acknowledged")
	}
	wg.Wait()
	state, err = loadCommandState(c, running.ID)
	if err != nil || !state.Canceled || state.Records[1].Status != "handled" {
		t.Fatalf("running cancel incomplete %+v %v", state, err)
	}
}

func TestDurableWorkerReconcileDropsQueuedCommand(t *testing.T) {
	for _, status := range []string{"drop", "canceled"} {
		t.Run(status, func(t *testing.T) {
			c, j, _ := localFixture(t, "zcode", "printf ran > result.txt")
			j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "question", OptionID: "retry"}}
			var wg sync.WaitGroup
			makeQueue := func(ctx context.Context) (*workerQueue, <-chan protocol.Message) {
				conn, frames := workerSocket(t)
				return &workerQueue{ctx: ctx, config: c, cache: &cache{root: filepath.Join(c.StateDir, "skill-cache")}, conn: conn, wg: &wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}, frames
			}
			ctx, stop := context.WithCancel(context.Background())
			first, frames := makeQueue(ctx)
			first.threshold, first.sample = 90, highLoad
			m := protocol.Message{Type: protocol.WorkerResume, WorkerID: j.ID, CommandID: "queued", DecisionID: "decision", Job: &j, Decision: &j.ResumeHistory[0]}
			if err := first.accept(m); err != nil {
				t.Fatal(err)
			}
			requireFrame(t, frames, protocol.WorkerCommandAck, j.ID)
			stop()
			wg.Wait()
			dir := workerSessionDir(c, j.ID)
			if err := os.MkdirAll(dir, 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, "fixture.jsonl"), []byte("history"), 0600); err != nil {
				t.Fatal(err)
			}
			ctx2, stop2 := context.WithCancel(context.Background())
			defer stop2()
			second, frames2 := makeQueue(ctx2)
			if err := second.restoreCommands(); err != nil {
				t.Fatal(err)
			}
			msg := requireFrame(t, frames2, protocol.WorkerReconcile, "")
			msg.Reconcile[0].Status = status
			if err := second.reconcile(msg.Reconcile); err != nil {
				t.Fatal(err)
			}
			wg.Wait()
			state, err := loadCommandState(c, j.ID)
			if err != nil || state.Records[0].Status != "handled" || state.Records[0].Job != nil || state.Canceled != (status == "canceled") {
				t.Fatalf("bad receipt %+v %v", state, err)
			}
			if len(second.pending)+len(second.reconciling)+len(second.running) != 0 {
				t.Fatal("worker still active")
			}
			if _, err = os.Stat(filepath.Join(j.Path, "result.txt")); !os.IsNotExist(err) {
				t.Fatal("dropped task executed")
			}
			if status == "canceled" {
				if _, err = os.Stat(dir); !os.IsNotExist(err) {
					t.Fatal("canceled session remains")
				}
			}
			if err := second.accept(m); err != nil {
				t.Fatal(err)
			}
			requireFrame(t, frames2, protocol.WorkerCommandAck, j.ID)
		})
	}
}

func highLoad(context.Context) (float64, float64) { return 95, -1 }

func TestRetireWorkerSession(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "")
	conn, _ := workerSocket(t)
	q := workerQueue{config: c, conn: conn, cache: &cache{root: filepath.Join(c.StateDir, "skill-cache")}, ctx: t.Context(), running: map[string]context.CancelCauseFunc{}}
	req := protocol.Message{UserID: c.UserID, NodeID: c.NodeID, BotID: strings.Repeat("c", 32), SessionID: strings.Repeat("d", 32), Resource: &protocol.ResourceRPC{Op: "retire_worker_session", Identity: j.ID}}
	mustWrite := func(path string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	profile := workerSessionDir(c, j.ID)
	mustWrite(filepath.Join(profile, "native"))
	mustWrite(sessionRefPath(c, j.ID))
	mustWrite(q.receipt(j.ID, "old"))
	other := workerSessionDir(c, strings.Repeat("f", 32))
	mustWrite(filepath.Join(other, "safe"))
	if err := os.Symlink(other, filepath.Join(profile, "link")); err != nil && !os.IsPermission(err) {
		t.Fatal(err)
	}
	if err := saveCommandState(c, j.ID, workerCommandState{Records: []workerCommandRecord{{WorkerID: j.ID, Job: &j, Outcome: &protocol.Message{WorkerID: j.ID}}}}); err != nil {
		t.Fatal(err)
	}
	wrong := req
	wrong.UserID = strings.Repeat("e", 32)
	if q.retireSession(wrong) == nil {
		t.Fatal("foreign account accepted")
	}
	q.running[j.ID] = func(error) {}
	if q.retireSession(req) == nil {
		t.Fatal("running worker retired")
	}
	delete(q.running, j.ID)
	if _, err := os.Stat(sessionRefPath(c, j.ID)); err != nil {
		t.Fatal("denial deleted archive")
	}
	for range 2 {
		if err := q.retireSession(req); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{profile, sessionRefPath(c, j.ID), q.receipt(j.ID, "old")} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatal("worker sidecar remains")
		}
	}
	if _, err := os.Stat(filepath.Join(other, "safe")); err != nil {
		t.Fatal("followed a foreign link")
	}
	state, err := loadCommandState(c, j.ID)
	if err != nil || !state.Canceled || len(state.Records) != 0 {
		t.Fatal("replay could restore old worker")
	}
}
