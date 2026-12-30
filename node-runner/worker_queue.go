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
	deadline    time.Time
}

// A negotiated scheduler survives transport changes for one authenticated node.
type workerQueue struct {
	sample      host.LoadSample
	threshold   int
	probing     bool
	resample    bool
	offline     *time.Timer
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
	runningJobs map[string]protocol.Job // immutable manifests, including pre-fetch execution
	steps       map[string]*workerSteps
	canceled    map[string]bool
}

// Only the child step is interruptible by guidance. The outer job retains its
// reservation, directory, timeout and single terminal writer.
type workerSteps struct {
	q         *workerQueue
	current   *queuedWorker
	pending   *queuedWorker
	interrupt context.CancelFunc
}

func (s *workerSteps) begin(ctx context.Context, j *protocol.Job) (context.Context, error) {
	if s == nil {
		return ctx, nil
	}
	q := s.q
	q.mu.Lock()
	defer q.mu.Unlock()
	if s.pending != nil {
		if ctx.Err() != nil || q.canceled[j.ID] || q.offline != nil {
			return nil, context.Canceled
		}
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
	return s.pending != nil
}

func (q *workerQueue) receipt(id, key string) string {
	return filepath.Join(q.config.StateDir, "worker-decisions", id, hash([]byte(key)))
}

func (q *workerQueue) submitDispatch(j protocol.Job, decisionKey string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	// A completed cancel may have aged out of memory or predate this process.
	state, err := loadCommandState(q.config, j.ID)
	if err != nil {
		_ = q.conn.CloseWorkerConnection()
		return
	}
	if state.Canceled {
		return
	}
	q.submitLocked(j, decisionKey, "", time.Now())
	q.startLocked()
}
func (q *workerQueue) submitLocked(j protocol.Job, decisionKey, commandID string, accepted time.Time) {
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
			_ = q.conn.CloseWorkerConnection()
		}
		return
	}
	q.pending = append(q.pending, queuedWorker{job: j, decisionKey: decisionKey, commandID: commandID, deadline: accepted.Add(host.WorkerQueueTimeout)})
	q.conn.liveProgress.enqueue(j.ID, j.Engine, len(q.pending))
}

func (q *workerQueue) startLocked() {
	if len(q.pending) == 0 || q.probing || q.ctx.Err() != nil || q.offline != nil {
		return
	}
	if q.sample == nil {
		q.launchLocked(true)
		return
	}
	q.probing = true
	q.wg.Go(func() {
		q.sample.Wait(q.ctx, q.threshold, func(ready bool) bool {
			q.mu.Lock()
			defer q.mu.Unlock()
			if q.offline == nil && !q.resample && q.ctx.Err() == nil {
				q.launchLocked(ready)
			}
			q.resample = false
			q.probing = len(q.pending) > 0 && q.offline == nil && q.ctx.Err() == nil
			return !q.probing
		})
	})
}

func (q *workerQueue) launchLocked(ready bool) {
	for q.ctx.Err() == nil && len(q.pending) > 0 {
		expired := !time.Now().Before(q.pending[0].deadline)
		if !ready && !expired {
			return
		}
		next := q.pending[0]
		q.pending[0] = queuedWorker{}
		q.pending = q.pending[1:]
		j := next.job
		if expired {
			q.conn.liveProgress.remove(j.ID)
			q.conn.QueueTimeout(j)
			if next.commandID != "" && q.updateCommandOutcome(j.ID, next.commandID, "handled", q.conn.TakeUnsent(j.ID)) != nil {
				q.conn.CloseWorkerConnection()
			}
			q.cleanup(j.ID)
			q.conn.liveProgress.queuePositions(q.pending)
			continue
		}
		if next.commandID != "" {
			if err := q.updateCommand(j.ID, next.commandID, "started"); err != nil {
				q.pending = append([]queuedWorker{next}, q.pending...)
				_ = q.conn.CloseWorkerConnection()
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
				if q.updateCommandOutcome(j.ID, next.commandID, "handled", q.conn.TakeUnsent(j.ID)) != nil {
					q.conn.CloseWorkerConnection()
				}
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
						_ = q.conn.CloseWorkerConnection()
					}
				}
				if question != nil {
					q.conn.questionWorker(j.ID, next.decisionKey, question)
				}
			}
			frame := q.conn.TakeUnsent(j.ID)
			if next.commandID != "" {
				if q.canceled[j.ID] {
					frame = nil
				} else if q.ctx.Err() != nil && question != nil {
					frame = &protocol.Message{Type: protocol.WorkerQuestion, WorkerID: j.ID, DecisionID: next.decisionKey, Question: question, SessionRef: question.SessionRef}
				}
				if err := q.updateCommandOutcome(j.ID, next.commandID, "handled", frame); err != nil {
					_ = q.conn.CloseWorkerConnection()
				}
			}
			delete(q.running, j.ID)
			delete(q.runningJobs, j.ID)
			delete(q.steps, j.ID)
			// A steer accepted after the last step check still owns a fresh
			// execution. Only submit it once the previous reservation is gone.
			if pending := steps.pending; pending != nil && !q.canceled[j.ID] {
				q.submitLocked(pending.job, pending.decisionKey, pending.commandID, pending.deadline.Add(-host.WorkerQueueTimeout))
			}
			delete(q.canceled, j.ID)
			q.startLocked()
		})
		if q.sample != nil {
			return
		}
	}
}

func (q *workerQueue) cleanup(id string) error {
	// Only runner-owned sessions and skill references are disposable.
	// Historical user worktrees and explicit task directories are never
	// touched, even when a cancellation includes their path.
	q.cache.releaseWorkerSkills(id)
	return cleanupWorkerSessions(q.config, id)
}

// Only the authenticated Core can name a worker belonging to a cleared
// conversation. A content-free cancellation fence prevents delayed replay.
func (q *workerQueue) retireSession(m protocol.Message) error {
	c := q.config
	if m.UserID != c.UserID || m.NodeID != c.NodeID || !validID.MatchString(m.BotID) || !validID.MatchString(m.SessionID) ||
		m.Resource == nil || m.Resource.Path != "" || m.Resource.Root != "" || !validID.MatchString(m.Resource.Identity) {
		return os.ErrPermission
	}
	id := m.Resource.Identity
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.running[id] != nil {
		return os.ErrPermission
	}
	if _, err := loadCommandState(c, id); err != nil {
		return err
	}
	if err := saveCommandState(c, id, workerCommandState{Canceled: true}); err != nil {
		return err
	}
	if err := q.cancelLocked(id, nil); err != nil {
		return err
	}
	parent, err := host.ManagedDirectory(c.StateDir, false, "worker-decisions")
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	defer parent.Close()
	return parent.RemoveAll(id)
}

func (q *workerQueue) cancelLocked(id string, job *protocol.Job) error {
	if stop := q.running[id]; stop != nil {
		q.canceled[id] = true
		stop(nil)
	}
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
	if q.running[id] != nil {
		return nil // Release private state only after process exit.
	}
	q.conn.Untrack(id)
	return q.cleanup(id)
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
	// A storage fault must withhold the ACK, never the stop signal.
	if m.Type == protocol.WorkerCancel && validID.MatchString(m.WorkerID) {
		q.cancelLocked(m.WorkerID, m.Job)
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
		return q.conn.SendWorker(protocol.Message{Type: protocol.WorkerCommandAck, WorkerID: m.WorkerID, CommandID: m.CommandID, DecisionID: m.DecisionID})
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
	queued := slices.IndexFunc(q.pending, func(p queuedWorker) bool { return p.job.ID == m.WorkerID })
	existing := q.running[m.WorkerID] != nil || q.reconciling[m.WorkerID].Job != nil || queued >= 0
	if m.Type == protocol.WorkerResume && !steer && existing {
		return errors.New("worker already executing or queued")
	}
	key := m.CommandID
	if key == "" {
		key = "legacy:" + m.Type + ":" + decision
	}
	record := workerCommandRecord{CommandID: key, WorkerID: m.WorkerID, DecisionID: decision, CommandType: m.Type, Status: "accepted", AcceptedAt: time.Now().UnixNano(), Job: m.Job}
	if m.Type == protocol.WorkerCancel {
		state.Canceled = true
		record.Job = nil
		if q.running[m.WorkerID] == nil {
			record.Status = "handled"
		}
	} else if queued >= 0 {
		record.AcceptedAt = q.pending[queued].deadline.Add(-host.WorkerQueueTimeout).UnixNano()
	} else if prior := q.reconciling[m.WorkerID]; prior.Job != nil {
		record.AcceptedAt = prior.AcceptedAt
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
	fresh := m.Type == protocol.WorkerResume && !existing
	if fresh && !q.conn.TrackAttempt(m.WorkerID, decision) {
		return nil
	}
	state.Records = append(state.Records, record)
	if err = saveCommandState(q.config, m.WorkerID, state); err != nil {
		if fresh {
			q.conn.Untrack(m.WorkerID)
		}
		return err
	}
	if m.Type == protocol.WorkerCancel {
		return ack()
	}
	if steer {
		if !fresh {
			q.conn.TrackAttempt(m.WorkerID, decision)
		}
		next := queuedWorker{job: *m.Job, decisionKey: decision, commandID: key, deadline: time.Unix(0, record.AcceptedAt).Add(host.WorkerQueueTimeout)}
		if s := q.steps[m.WorkerID]; s != nil {
			s.pending = &next
			if s.interrupt != nil {
				s.interrupt()
			}
		} else if queued >= 0 {
			q.pending[queued] = next
		} else {
			// A result, cancellation or reconnect may already have overtaken this frame.
			if q.reconciling == nil {
				q.reconciling = map[string]workerCommandRecord{}
			}
			q.reconciling[m.WorkerID] = record
			if err = q.conn.SendWorker(protocol.Message{Type: protocol.WorkerReconcile, Reconcile: []protocol.WorkerReconcileItem{{WorkerID: m.WorkerID, CommandID: key, DecisionID: decision, Status: "accepted"}}}); err != nil {
				return err
			}
		}
	} else {
		q.submitLocked(*m.Job, decision, key, time.Unix(0, record.AcceptedAt))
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
		return errors.New("invalid worker command directory")
	}
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return errors.New("worker command directory read failed")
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
			for _, r := range state.Records {
				if r.CommandType == protocol.WorkerCancel && r.Status == "accepted" {
					q.cancelLocked(id, nil)
					q.completeCancel(id)
					break
				}
			}
			continue
		}
		for _, r := range state.Records {
			if r.CommandType != protocol.WorkerResume {
				continue
			}
			if r.Outcome == nil {
				switch r.Status {
				case "accepted":
					if r.Job != nil && r.Job.ID == id && r.Job.UserID == q.config.UserID && r.Job.NodeID == q.config.NodeID {
						accepted = append(accepted, r)
					}
					continue
				case "started":
					// The interrupted process may have produced side effects.
					f := protocol.ExecutionFailure("execution_interrupted", 0, false).WithDiagnostics(protocol.WorkerDiagnostics{Stage: "reconcile"})
					r.Outcome = &protocol.Message{Type: protocol.WorkerResult, Status: "failed", Log: f.Reason, Failure: f}
				default:
					continue
				}
			}
			r.Outcome.WorkerID, r.Outcome.DecisionID = id, r.DecisionID
			if r.Outcome.Type == protocol.WorkerQuestion && r.Outcome.Question != nil {
				q.conn.QuestionWorker(id, r.DecisionID, r.Outcome.Question)
			} else {
				q.conn.FinishWorker(*r.Outcome)
			}
			if err := q.updateCommandOutcome(id, r.CommandID, "handled", q.conn.TakeUnsent(id)); err != nil {
				return err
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
		if !q.conn.TrackAttempt(r.WorkerID, r.DecisionID) {
			// Older schedulers could persist more work than fits in a snapshot.
			// Refuse excess attempts explicitly and leave their receipts intact.
			f := protocol.ExecutionFailure("queue_full", 0, false).WithDiagnostics(protocol.WorkerDiagnostics{Stage: "queue"})
			if err := q.conn.SendWorker(protocol.Message{Type: protocol.WorkerResult, WorkerID: r.WorkerID, DecisionID: r.DecisionID, Status: "failed", Failure: f, Log: f.Reason}); err != nil {
				return err
			}
			continue
		}
		q.reconciling[r.WorkerID] = r
		items = append(items, protocol.WorkerReconcileItem{WorkerID: r.WorkerID, CommandID: r.CommandID, DecisionID: r.DecisionID, Status: "accepted"})
	}
	if len(items) > 0 {
		return q.conn.SendWorker(protocol.Message{Type: protocol.WorkerReconcile, Reconcile: items})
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
			q.conn.CancelWorker(item.WorkerID)
		} else if err := q.updateCommand(item.WorkerID, r.CommandID, "handled"); err != nil {
			return err
		}
		delete(q.reconciling, item.WorkerID)
		q.conn.Untrack(item.WorkerID)
	}
	sort.SliceStable(ready, func(i, j int) bool { return ready[i].AcceptedAt < ready[j].AcceptedAt })
	for _, r := range ready {
		q.submitLocked(*r.Job, r.DecisionID, r.CommandID, time.Unix(0, r.AcceptedAt))
	}
	q.startLocked()
	return nil
}

// A transport drop freezes admission but leaves processes alone until the
// bounded lease lapses. Only the current timer can retire this session.
func (q *workerQueue) disconnected() {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.conn.permissions.Range(func(key, value any) bool {
		if ch, ok := q.conn.permissions.LoadAndDelete(key); ok {
			ch.(chan bool) <- false
		}
		return true
	})
	if q.offline != nil {
		return
	}
	q.resample = q.probing // An in-flight sample belongs to the old connection.
	var timer *time.Timer
	timer = time.AfterFunc(q.conn.WorkerLeaseRemaining(), func() {
		q.mu.Lock()
		defer q.mu.Unlock()
		if q.offline == timer {
			for id, stop := range q.running {
				q.canceled[id] = true
				stop(nil)
			}
			// A durable unstarted resume still needs Core's decision. Ordinary
			// queued work expires with its assignment. An answered question
			// is resumed by a new command, never by the old process.
			for i := len(q.pending) - 1; i >= 0; i-- {
				if p := q.pending[i]; p.commandID == "" {
					q.cancelLocked(p.job.ID, nil)
				}
			}
		}
	})
	q.offline = timer
}

func (q *workerQueue) reconnect(items []protocol.WorkerReconcileItem) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.offline != nil {
		q.offline.Stop()
		q.offline = nil
	}
	for _, item := range items {
		if item.Status == "superseded" {
			if stop := q.running[item.WorkerID]; stop != nil {
				stop(nil)
			} else {
				q.pending = slices.DeleteFunc(q.pending, func(p queuedWorker) bool {
					return p.job.ID == item.WorkerID && p.decisionKey == item.DecisionID
				})
				q.conn.Untrack(item.WorkerID)
			}
		} else if item.Status == "drop" || item.Status == "canceled" {
			q.cancelLocked(item.WorkerID, nil)
		}
	}
	if len(q.reconciling) > 0 {
		var pending []protocol.WorkerReconcileItem
		for _, r := range q.reconciling {
			pending = append(pending, protocol.WorkerReconcileItem{WorkerID: r.WorkerID, CommandID: r.CommandID, DecisionID: r.DecisionID, Status: "accepted"})
		}
		if err := q.conn.SendWorker(protocol.Message{Type: protocol.WorkerReconcile, Reconcile: pending}); err != nil {
			return err
		}
	}
	q.startLocked()
	return nil
}
