package main

import (
	"context"
	"errors"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

type queuedWorker struct {
	job         protocol.Job
	decisionKey string
	commandID   string
}

// One scheduler per authenticated connection; queued IDs remain in the
// authoritative heartbeat set until pressure falls or they are canceled.
type workerQueue struct {
	sample      host.LoadSample
	threshold   int
	probing     bool
	telemetry   *nodeTelemetry
	mu          sync.Mutex
	ctx         context.Context
	config      config
	cache       *cache
	conn        *connection
	wg          *sync.WaitGroup
	pending     []queuedWorker
	reconciling map[string]workerCommandRecord
	running     map[string]context.CancelCauseFunc
	waiting     map[string]string
	runningJobs map[string]protocol.Job // immutable manifests, including pre-fetch execution
	steps       map[string]*workerSteps
	canceled    map[string]bool
}

// Only the child step is interruptible by guidance. The outer job retains its
// reservation, workspace, timeout, grants and single terminal writer.
type workerSteps struct {
	q         *workerQueue
	current   *queuedWorker
	pending   *queuedWorker
	interrupt context.CancelFunc
	finished  bool
}

func (s *workerSteps) begin(ctx context.Context, j *protocol.Job) (context.Context, error) {
	if s == nil {
		return ctx, nil
	}
	q := s.q
	q.mu.Lock()
	defer q.mu.Unlock()
	if s.pending != nil {
		if err := q.ctx.Err(); err != nil {
			return nil, err
		}
		next := s.pending
		if err := q.updateCommand(j.ID, next.commandID, "started"); err != nil {
			return nil, err
		}
		if err := q.conn.StartWorker(j.ID, next.commandID, next.decisionKey); err != nil {
			return nil, err
		}
		*s.current = *next
		j.ResumeHistory = next.job.ResumeHistory
		s.pending = nil
		q.conn.liveProgress.record(j.ID, "status", "收到追加引导，正在按新要求继续执行", "")
	}
	ctx, s.interrupt = context.WithCancel(ctx)
	return ctx, nil
}

func (s *workerSteps) again() bool {
	if s == nil {
		return false
	}
	s.q.mu.Lock()
	defer s.q.mu.Unlock()
	s.interrupt()
	s.interrupt = nil
	s.finished = s.pending == nil
	return !s.finished
}

func (q *workerQueue) receipt(id, key string) string {
	return filepath.Join(q.config.StateDir, "worker-decisions", id, hash([]byte(key)))
}

func (q *workerQueue) submitDispatch(j protocol.Job, decisionKey string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.submitLocked(j, decisionKey, "")
	q.startLocked()
}
func (q *workerQueue) submitLocked(j protocol.Job, decisionKey, commandID string) {
	if q.ctx.Err() != nil || q.canceled[j.ID] || q.running[j.ID] != nil || q.reconciling[j.ID].Job != nil {
		return
	}
	if decisionKey != "" && commandID == "" {
		if _, err := readPrivateState(q.config.StateDir, q.receipt(j.ID, decisionKey), 32); err == nil {
			return
		}
	}
	if !q.conn.ReserveWorker(j) {
		if commandID != "" && q.updateCommandOutcome(j.ID, commandID, "handled", q.conn.TakeUnsent(j.ID)) != nil {
			_ = q.conn.Close()
		}
		return
	}
	delete(q.waiting, j.ID)
	q.pending = append(q.pending, queuedWorker{job: j, decisionKey: decisionKey, commandID: commandID})
	q.conn.liveProgress.enqueue(j.ID, j.Engine, len(q.pending))
}

func (q *workerQueue) startLocked() {
	if len(q.pending) == 0 || q.probing || q.ctx.Err() != nil {
		return
	}
	if q.sample == nil {
		q.launchLocked()
		return
	}
	q.probing = true
	q.wg.Go(func() {
		q.sample.Wait(q.ctx, q.threshold, func(ready bool) bool {
			q.mu.Lock()
			defer q.mu.Unlock()
			if !ready && len(q.pending) > 0 {
				return false
			}
			q.probing = false
			q.launchLocked()
			return true
		})
	})
}

func (q *workerQueue) launchLocked() {
	for q.ctx.Err() == nil && len(q.pending) > 0 {
		next := q.pending[0]
		q.pending[0] = queuedWorker{}
		q.pending = q.pending[1:]
		j := next.job
		if next.commandID != "" {
			if err := q.updateCommand(j.ID, next.commandID, "started"); err != nil {
				q.pending = append([]queuedWorker{next}, q.pending...)
				_ = q.conn.Close()
				return
			}
		}
		q.conn.liveProgress.queuePositions(q.pending)
		q.conn.liveProgress.phase(j.ID, "skills", "正在准备任务和技能")
		ctx, stop := context.WithCancelCause(q.ctx)
		q.running[j.ID] = stop
		if q.runningJobs == nil {
			q.runningJobs = make(map[string]protocol.Job)
		}
		q.runningJobs[j.ID] = j
		q.conn.TakeUnsent(j.ID)
		if next.commandID != "" {
			if err := q.conn.StartWorker(j.ID, next.commandID, next.decisionKey); err != nil {
				stop(nil)
				delete(q.running, j.ID)
				delete(q.runningJobs, j.ID)
				q.conn.liveProgress.remove(j.ID)
				return
			}
		}
		if q.steps == nil {
			q.steps = make(map[string]*workerSteps)
		}
		steps := &workerSteps{q: q, current: &next}
		q.steps[j.ID] = steps
		q.wg.Go(func() {
			question := runJobStarted(ctx, q.config, q.cache, q.conn, j, steps)
			if j.Engine == "codex" && q.telemetry != nil {
				q.telemetry.codexChanged(false)
			}
			stop(nil)
			q.mu.Lock()
			defer q.mu.Unlock()
			if question == nil || q.ctx.Err() != nil {
				q.conn.liveProgress.remove(j.ID)
			}
			if q.canceled[j.ID] {
				q.cleanup(j.ID)
				q.completeCancel(j.ID)
			} else if q.ctx.Err() == nil {
				if next.decisionKey != "" && next.commandID == "" {
					if err := writePrivateFile(q.config.StateDir, q.receipt(j.ID, next.decisionKey), []byte("handled")); err != nil {
						// A local I/O failure cannot safely promise replay
						// deduplication. Stop this connection.
						_ = q.conn.Close()
					}
				}
				if question != nil {
					q.ask(j, question)
				}
			}
			frame := q.conn.TakeUnsent(j.ID)
			if next.commandID != "" {
				if q.canceled[j.ID] {
					frame = nil
				} else if q.ctx.Err() != nil && question != nil {
					frame = &protocol.Message{Type: protocol.WorkerQuestion, WorkerID: j.ID, Question: question, SessionRef: question.SessionRef}
				}
				if err := q.updateCommandOutcome(j.ID, next.commandID, "handled", frame); err != nil {
					_ = q.conn.Close()
				}
			}
			delete(q.running, j.ID)
			delete(q.runningJobs, j.ID)
			delete(q.steps, j.ID)
			q.startLocked()
		})
	}
}

func (q *workerQueue) ask(j protocol.Job, question *protocol.WorkerQuestionPayload) {
	if target := taskTarget(j); q.config.shared == nil && target != "" {
		state, err := loadCommandState(q.config, j.ID)
		state.WaitingGrant = q.config.grant(target)
		if err != nil || state.WaitingGrant == "" || saveCommandState(q.config, j.ID, state) != nil {
			q.conn.finishWorker(j.ID, "failed", protocol.GrantRequired)
			q.cleanup(j.ID)
			return
		}
		q.trackWaiting(j.ID, state.WaitingGrant)
	}
	q.conn.questionWorker(j.ID, question)
}

func (q *workerQueue) cleanup(id string) {
	delete(q.waiting, id)
	// Only runner-owned sessions and skill references are disposable.
	// Historical user worktrees and explicit task directories are never
	// touched, even when a cancellation includes their path.
	if q.config.shared != nil && validID.MatchString(id) {
		_ = os.RemoveAll(sharedStateDir(q.config, id))
		_ = q.config.shared.report(context.Background(), q.config, q.cache.bearer())
	}
	cleanupWorkerSessions(q.config, id)
	q.cache.releaseWorkerSkills(id)
}

func (q *workerQueue) cancelLocked(id string, job *protocol.Job) {
	q.canceled[id] = true
	q.conn.liveProgress.remove(id)
	delete(q.reconciling, id)
	q.conn.CancelWorker(id)
	for i, p := range q.pending {
		if p.job.ID == id {
			q.pending = slices.Delete(q.pending, i, i+1)
			q.conn.liveProgress.queuePositions(q.pending)
			break
		}
	}
	if stop := q.running[id]; stop != nil {
		stop(nil)
		return // wait for process exit before removing its files
	}
	q.conn.Untrack(id)
	q.cleanup(id)
	q.completeCancel(id)

}

// Accept the command durably before emitting its ACK. Replay of an accepted
// decision never creates a second execution. A queued command survives a
// connection loss even if the server already received its ACK.
func (q *workerQueue) accept(m protocol.Message) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.ctx.Err() != nil {
		return q.ctx.Err()
	}
	decision := m.DecisionID
	if decision == "" && m.Decision != nil {
		decision = m.Decision.QuestionID
	}
	state, err := loadCommandState(q.config, m.WorkerID)
	if err != nil {
		return err
	}
	ack := func() error {
		if m.CommandID == "" && m.DecisionID == "" {
			return nil
		}
		return q.conn.Send(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: m.WorkerID, CommandID: m.CommandID, DecisionID: m.DecisionID})
	}
	for _, r := range state.Records {
		if m.CommandID != "" && r.CommandID == m.CommandID {
			if r.WorkerID != m.WorkerID || r.CommandType != m.Type || r.DecisionID != decision {
				return errors.New("conflicting worker command ID")
			}
			return ack()
		}
	}
	for _, r := range state.Records {
		if commandMatch(r, m, decision) || m.CommandID == "" && r.CommandID == "legacy:"+m.Type+":"+decision {
			if r.WorkerID != m.WorkerID || r.CommandType != m.Type || r.DecisionID != decision {
				return errors.New("conflicting worker command")
			}
			if m.CommandID != "" && r.CommandID != m.CommandID {
				if len(state.Records) >= 128 {
					return errors.New("worker command history limit")
				}
				state.Records = append(state.Records, workerCommandRecord{CommandID: m.CommandID, WorkerID: m.WorkerID, DecisionID: decision, CommandType: m.Type, Status: "handled"})
				if err := saveCommandState(q.config, m.WorkerID, state); err != nil {
					return err
				}
			}
			return ack()
		}
	}
	if len(state.Records) >= 128 {
		return errors.New("worker command history limit")
	}
	legacyQuestion := decision
	if m.Decision != nil && m.Decision.QuestionID != "" {
		legacyQuestion = m.Decision.QuestionID
	}
	_, oldReceiptErr := readPrivateState(q.config.StateDir, q.receipt(m.WorkerID, legacyQuestion), 32)
	if m.Type == protocol.WorkerResume && (state.Canceled || oldReceiptErr == nil) {
		state.Records = append(state.Records, workerCommandRecord{CommandID: m.CommandID, WorkerID: m.WorkerID, DecisionID: decision, CommandType: m.Type, Status: "handled"})
		if err = saveCommandState(q.config, m.WorkerID, state); err != nil {
			return err
		}
		return ack()
	}
	steer := m.Type == protocol.WorkerResume && m.Decision != nil && m.Decision.Guidance != ""
	if m.Type == protocol.WorkerResume && !steer {
		if q.running[m.WorkerID] != nil || q.reconciling[m.WorkerID].Job != nil {
			return errors.New("worker already executing")
		}
		for _, p := range q.pending {
			if p.job.ID == m.WorkerID {
				return errors.New("worker already queued")
			}
		}
	}
	state.WaitingGrant = ""
	key := m.CommandID
	if key == "" {
		key = "legacy:" + m.Type + ":" + decision
	}
	record := workerCommandRecord{CommandID: key, WorkerID: m.WorkerID, DecisionID: decision, CommandType: m.Type, Status: "accepted", AcceptedAt: time.Now().UnixNano(), Job: m.Job}
	if m.Type == protocol.WorkerCancel {
		state.Canceled = true
		record.Job = nil
	}
	if m.Type == protocol.WorkerCancel || steer {
		for i := range state.Records {
			r := &state.Records[i]
			if r.CommandType != protocol.WorkerResume {
				continue
			}
			r.Outcome = nil
			if r.Status == "accepted" || steer && r.Status == "started" {
				r.Status = "handled"
				r.Job = nil
			}
		}
	}
	state.Records = append(state.Records, record)
	if err = saveCommandState(q.config, m.WorkerID, state); err != nil {
		return err
	}
	if m.Type == protocol.WorkerCancel {
		q.cancelLocked(m.WorkerID, m.Job)
	} else if steer {
		next := queuedWorker{job: *m.Job, decisionKey: decision, commandID: key}
		if s := q.steps[m.WorkerID]; s != nil {
			if !s.finished {
				s.pending = &next
				if s.interrupt != nil {
					s.interrupt()
				}
			} else if err = q.updateCommand(m.WorkerID, key, "handled"); err != nil {
				return err
			}
		} else if i := slices.IndexFunc(q.pending, func(p queuedWorker) bool { return p.job.ID == m.WorkerID }); i >= 0 {
			q.pending[i] = next
		} else {
			// A result, cancellation or reconnect may already have overtaken this frame.
			if q.reconciling == nil {
				q.reconciling = map[string]workerCommandRecord{}
			}
			q.reconciling[m.WorkerID] = record
			q.conn.Track(m.WorkerID)
			if err = q.conn.Send(protocol.Message{Type: protocol.WorkerReconcile, Reconcile: []protocol.WorkerReconcileItem{{WorkerID: m.WorkerID, CommandID: key, DecisionID: decision, Status: "accepted"}}}); err != nil {
				return err
			}
		}
	} else {
		q.submitLocked(*m.Job, decision, key)
	}
	if err = ack(); err != nil {
		return err
	}
	q.startLocked()
	return nil
}

func (q *workerQueue) updateCommand(id, key, status string) error {
	return q.updateCommandOutcome(id, key, status, nil)
}
func (q *workerQueue) updateCommandOutcome(id, key, status string, outcome *protocol.Message) error {
	state, err := loadCommandState(q.config, id)
	if err != nil {
		return err
	}
	for i := range state.Records {
		if state.Records[i].CommandID == key {
			state.Records[i].Status = status
			state.Records[i].Outcome = outcome
			if status == "handled" {
				state.Records[i].Job = nil
			}
			return saveCommandState(q.config, id, state)
		}
	}
	return errors.New("missing worker command receipt")
}
func (q *workerQueue) completeCancel(id string) {
	start := time.Now()
	state, err := loadCommandState(q.config, id)
	if err != nil {
		log.Printf("event=worker_cancel class=read_failed worker_id=%s elapsed_ms=%d attempt=1", id, time.Since(start).Milliseconds())
		return
	}
	changed := false
	for i := range state.Records {
		if state.Records[i].CommandType == protocol.WorkerCancel && state.Records[i].Status == "accepted" {
			state.Records[i].Status = "handled"
			changed = true
		}
	}
	if changed {
		if err := saveCommandState(q.config, id, state); err != nil {
			log.Printf("event=worker_cancel class=write_failed worker_id=%s elapsed_ms=%d attempt=1", id, time.Since(start).Milliseconds())
		}
	}
}

func (q *workerQueue) restoreCommands() error {
	q.mu.Lock()
	defer q.mu.Unlock()
	dir, err := privateStatePath(q.config.StateDir, filepath.Join(q.config.StateDir, "worker-state"), false)
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	var accepted []workerCommandRecord
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		if !validID.MatchString(id) || entry.Name() != id+".json" {
			continue
		}
		state, err := loadCommandState(q.config, id)
		if errors.Is(err, errCommandStateOwner) {
			continue
		}
		if err != nil {
			return err
		}
		if state.Canceled {
			q.canceled[id] = true
			for _, r := range state.Records {
				if r.CommandType == protocol.WorkerCancel && r.Status == "accepted" {
					q.cancelLocked(id, nil)
					break
				}
			}
			continue
		}
		if state.WaitingGrant != "" {
			q.trackWaiting(id, state.WaitingGrant)
			if !q.config.hasGrant(state.WaitingGrant) {
				q.revokeWaiting(id)
				continue
			}
		}
		for _, r := range state.Records {
			if r.CommandType != protocol.WorkerResume {
				continue
			}
			if r.Outcome != nil {
				if r.Outcome.Type == protocol.WorkerQuestion {
					q.conn.Track(id)
				}
				if err := q.conn.Send(*r.Outcome); err != nil {
					return err
				}
				if err := q.updateCommand(id, r.CommandID, "handled"); err != nil {
					return err
				}
			} else if r.Status == "accepted" && r.Job != nil && r.Job.ID == id && r.Job.UserID == q.config.UserID && r.Job.NodeID == q.config.NodeID {
				accepted = append(accepted, r)
			} else if r.Status == "started" {
				// A process crash may have left side effects. Never blindly repeat
				// the decision; report an interrupted run instead.
				summary := "节点执行中断，无法确认任务已完成，请检查已保留的成果"
				if err := q.conn.Send(protocol.Message{Type: protocol.WorkerResult, WorkerID: id, Status: "failed", Log: summary, Failure: protocol.ExecutionFailure("execution_interrupted", 0, false)}); err != nil {
					return err
				}
				if err := q.updateCommand(id, r.CommandID, "handled"); err != nil {
					return err
				}
			}
		}
	}
	sort.SliceStable(accepted, func(i, j int) bool { return accepted[i].AcceptedAt < accepted[j].AcceptedAt })
	q.reconciling = make(map[string]workerCommandRecord)
	var items []protocol.WorkerReconcileItem
	for _, r := range accepted {
		if _, exists := q.reconciling[r.WorkerID]; exists {
			return errors.New("multiple accepted commands for worker")
		}
		q.reconciling[r.WorkerID] = r
		q.conn.Track(r.WorkerID)
		items = append(items, protocol.WorkerReconcileItem{WorkerID: r.WorkerID, CommandID: r.CommandID, DecisionID: r.DecisionID, Status: "accepted"})
	}
	if len(items) > 0 {
		return q.conn.Send(protocol.Message{Type: protocol.WorkerReconcile, Reconcile: items})
	}
	return nil
}

func (q *workerQueue) reconcile(items []protocol.WorkerReconcileItem) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	var ready []workerCommandRecord
	for _, item := range items {
		r, ok := q.reconciling[item.WorkerID]
		if !ok || r.CommandID != item.CommandID || r.DecisionID != item.DecisionID {
			continue
		}
		if item.Status == "proceed" && !q.canceled[item.WorkerID] {
			delete(q.reconciling, item.WorkerID)
			ready = append(ready, r)
			continue
		}
		if item.Status == "canceled" {
			state, err := loadCommandState(q.config, item.WorkerID)
			if err != nil {
				return err
			}
			state.Canceled = true
			for i := range state.Records {
				if state.Records[i].CommandID == r.CommandID {
					state.Records[i].Status = "handled"
					state.Records[i].Job = nil
					state.Records[i].Outcome = nil
				}
			}
			q.cleanup(item.WorkerID)
			if err = saveCommandState(q.config, item.WorkerID, state); err != nil {
				return err
			}
			q.canceled[item.WorkerID] = true
		} else if err := q.updateCommand(item.WorkerID, r.CommandID, "handled"); err != nil {
			return err
		}
		delete(q.reconciling, item.WorkerID)
		q.conn.Untrack(item.WorkerID)
	}
	sort.SliceStable(ready, func(i, j int) bool { return ready[i].AcceptedAt < ready[j].AcceptedAt })
	for _, r := range ready {
		q.submitLocked(*r.Job, r.DecisionID, r.CommandID)
	}
	q.startLocked()
	return nil
}
