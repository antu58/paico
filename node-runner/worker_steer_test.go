package main

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestWorkerSteerPublicSession(t *testing.T) {
	for engine, event := range map[string]string{
		"codex":    `{"type":"thread.started","thread_id":"thread"}`,
		"claude":   `{"type":"system","subtype":"init","session_id":"thread"}`,
		"pi-agent": `{"type":"session","id":"thread"}`,
		"agy":      `{"event":"init","conversation_id":"thread"}`,
	} {
		t.Run(engine, func(t *testing.T) {
			s := newWorkerSummary(engine, nil, "")
			defer s.closeReports()
			var captured string
			s.persistSession = func(ref string) error { captured = ref; return nil }
			_, _ = s.Write([]byte(event + "\n"))
			if captured != "thread" {
				t.Fatal("session unavailable before exit")
			}
		})
	}
}

func TestWorkerSteer(t *testing.T) {
	for _, mode := range []string{"queued", "reconnect", "running", "early", "handover"} {
		t.Run(mode, func(t *testing.T) {
			c, j, _ := localFixture(t, "codex", `set -eu
prompt=$(cat)
case "$prompt" in
 *second*)
   case "$prompt" in *first*) ;; second) test -e captured;; *) exit 5;; esac
   if [ -e partial ]; then
     test "$PWD" = "$(head -1 partial)"
     if kill -0 "$(tail -1 partial)" 2>/dev/null; then exit 7; fi
     if [ -e captured ]; then test "$4" = resume && test "$5" = original || exit 6; fi
   fi
   echo merged > complete
   echo '{"type":"thread.started","thread_id":"original"}'
   echo '{"type":"item.completed","item":{"type":"agent_message","text":"merged"}}'
   echo '{"type":"turn.completed"}'
   ;;
 *)
   if [ -e partial ] && kill -0 "$(tail -1 partial)" 2>/dev/null; then exit 7; fi
   printf '%s\n%s\n' "$PWD" "$$" > partial
   if [ "`+mode+`" != early ]; then
      touch captured
      echo '{"type":"thread.started","thread_id":"original"}'
   fi
   touch "$0.started"
   exec sleep 30
   ;;
esac`)
			conn, frames := workerSocket(t)
			ctx, cancel := context.WithCancel(t.Context())
			var wg sync.WaitGroup
			defer func() { cancel(); wg.Wait() }()
			q := &workerQueue{ctx: ctx, config: c, cache: &cache{root: filepath.Join(c.StateDir, "skill-cache")}, conn: conn, wg: &wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}, probing: mode == "queued" || mode == "reconnect"}
			q.submitDispatch(j, "")
			running := !q.probing
			if running {
				requireFrame(t, frames, protocol.WorkerRunning, j.ID)
				for deadline := time.Now().Add(5 * time.Second); ; {
					_, err := os.Stat(c.Engines[j.Engine].Executable + ".started")
					s, _ := readWorkerSession(c, j.ID, j.Engine)
					if err == nil && (mode == "early" || s.Ref == "original") {
						break
					}
					if time.Now().After(deadline) {
						t.Fatal("missing early session or launch", s, err)
					}
					time.Sleep(10 * time.Millisecond)
				}
			}
			sent := 0
			for _, note := range []string{"first", "second"} {
				d := protocol.WorkerDecisionPayload{QuestionID: note, Guidance: note}
				j.ResumeHistory = append(j.ResumeHistory, d)
				if mode == "handover" {
					if note == "first" {
						continue
					}
					// Drop the transport at the durable handover, before another process starts.
					q.mu.Lock()
					q.steps[j.ID].interrupt = cancel
					q.mu.Unlock()
				}
				sent++
				job := j
				m := protocol.Message{Type: protocol.WorkerResume, WorkerID: j.ID, DecisionID: note, CommandID: "cmd-" + note, Job: &job, Decision: &d}
				if err := q.accept(m); err != nil {
					t.Fatal(err)
				}
			}
			acks := 0
			if mode == "reconnect" || mode == "handover" {
				acks = sent
				for range acks {
					requireFrame(t, frames, protocol.WorkerCommandAck, j.ID)
				}
				cancel()
				wg.Wait()
				ctx2, cancel2 := context.WithCancel(t.Context())
				defer cancel2()
				conn, frames = workerSocket(t)
				q = &workerQueue{ctx: ctx2, config: c, cache: q.cache, conn: conn, wg: &wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
				if err := q.restoreCommands(); err != nil {
					t.Fatal(err)
				}
				rec := requireFrame(t, frames, protocol.WorkerReconcile, "")
				if len(rec.Reconcile) != 1 || rec.Reconcile[0].CommandID != "cmd-second" {
					t.Fatal(rec)
				}
				rec.Reconcile[0].Status = "proceed"
				for range 2 {
					if err := q.reconcile(rec.Reconcile); err != nil {
						t.Fatal(err)
					}
				}
			}
			if mode == "queued" {
				q.mu.Lock()
				if len(q.pending) != 1 || len(q.pending[0].job.ResumeHistory) != 2 {
					t.Error("did not merge in place")
				}
				q.probing = false
				q.startLocked()
				q.mu.Unlock()
			}
			for {
				select {
				case m := <-frames:
					switch m.Type {
					case protocol.WorkerCommandAck:
						acks++
					case protocol.WorkerRunning:
					case protocol.WorkerResult:
						if acks != sent || m.Status != "succeeded" || m.Log != "merged" || m.DecisionID != "second" || len(frames) > 0 {
							t.Fatal(acks, m)
						}
						if _, err := os.Stat(filepath.Join(j.Path, "complete")); err != nil {
							t.Fatal(err)
						}
						if _, err := os.Stat(filepath.Join(j.Path, "partial")); (err == nil) != running {
							t.Fatal("lost progress or launched too soon")
						}
						return
					default:
						t.Fatal("no result")
					}
				case <-time.After(10 * time.Second):
					t.Fatal("missing final frame")
				}
			}
		})
	}
}

// Hold post-execution accounting after the old result is on the wire.
// Core may have accepted new guidance before it reads that result.
func TestWorkerSteerDuringCompletion(t *testing.T) {
	c, j, _ := localFixture(t, "codex", `set -eu
case "$(cat)" in *second*) text=latest ;; *) text=obsolete ;; esac
echo '{"type":"thread.started","thread_id":"original"}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"'${text}'"}}'
echo '{"type":"turn.completed"}'`)
	conn, frames := workerSocket(t)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	q := &workerQueue{ctx: ctx, config: c, cache: &cache{root: filepath.Join(c.StateDir, "skill-cache")}, conn: conn, wg: &wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}, telemetry: &nodeTelemetry{}}
	q.telemetry.codexMu.Lock()
	release := sync.OnceFunc(q.telemetry.codexMu.Unlock)
	defer release()
	q.submitDispatch(j, "")
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if old := requireFrame(t, frames, protocol.WorkerResult, j.ID); old.Log != "obsolete" || old.DecisionID != "" {
		t.Fatal("missing old result", old)
	}
	d := protocol.WorkerDecisionPayload{QuestionID: "second", Guidance: "second"}
	j.ResumeHistory = append(j.ResumeHistory, d)
	m := protocol.Message{Type: protocol.WorkerResume, WorkerID: j.ID, DecisionID: d.QuestionID, CommandID: "cmd-second", Job: &j, Decision: &d}
	if err := q.accept(m); err != nil {
		t.Fatal(err)
	}
	requireFrame(t, frames, protocol.WorkerCommandAck, j.ID)
	release()
	if started := requireFrame(t, frames, protocol.WorkerRunning, j.ID); started.DecisionID != d.QuestionID {
		t.Fatal(started)
	}
	if result := requireFrame(t, frames, protocol.WorkerResult, j.ID); result.Log != "latest" || result.DecisionID != d.QuestionID {
		t.Fatal(result)
	}
	wg.Wait()
	if err := q.accept(m); err != nil {
		t.Fatal(err)
	}
	requireFrame(t, frames, protocol.WorkerCommandAck, j.ID)
	wg.Wait()
	if len(frames) != 0 {
		t.Fatal("duplicate accepted execution")
	}
}
