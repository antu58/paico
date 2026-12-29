package host

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

const (
	WorkerIdleTimeout = 10 * time.Minute
	WorkerMaxDuration = time.Hour

	WorkspacesEnv = "PAICO_WORKSPACES_DIR"
	WorktreeRule  = "Create temporary Git worktrees only at $" + WorkspacesEnv + "/<repo>/<name> (physical device default: ~/.paico/workspaces), never beside the main checkout or in a session cache.\n"
)

// Serialize each transition with the active set. A heartbeat cannot overtake
// a start or terminal result; waiting and accepted jobs remain active.
func (c *Connection) Heartbeat(m protocol.Message, apply func(*protocol.Message)) error {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	c.snapshotLocked(&m)
	m.Type = "heartbeat"
	return c.SendLatest(m, apply)
}

func (c *Connection) ActiveWorkerIDs() []string {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	return c.activeWorkerIDs()
}

func (c *Connection) activeWorkerIDs() []string {
	ids := make([]string, 0, len(c.active))
	for id := range c.active {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	return ids
}

// A replay must never terminate the original job during a handoff.
func (c *Connection) RejectDispatch(id string) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	if _, active := c.active[id]; !active && !c.canceled[id] {
		c.rejectLocked(id, "", "device_updating")
	}
}

func (c *Connection) rejectLocked(worker, decision, code string) {
	f := protocol.ExecutionFailure(code, 0, false).WithDiagnostics(protocol.WorkerDiagnostics{Stage: "queue"})
	c.outcomeLocked(protocol.Message{Type: protocol.WorkerResult, WorkerID: worker, DecisionID: decision, Status: "failed", Log: f.Reason + f.SuggestedAction, Failure: f})
}

// Idle checks adapter activity in the same snapshot as Worker transitions.
// The callback must not re-enter the connection.
func (c *Connection) Idle(adapterIdle func() bool) bool {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	return len(c.active) == 0 && len(c.tasks) == 0 && len(c.pending) == 0 && (adapterIdle == nil || adapterIdle())
}

func TaskKey(j protocol.Job) string {
	if j.TaskID != "" {
		return j.TaskID
	}
	return j.ID
}

// Reserve before handing off to an asynchronous adapter. A second worker ID
// for an in-flight task needs a result; an exact replay needs no second frame.
func (c *Connection) ReserveWorker(j protocol.Job) bool {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	if c.canceled[j.ID] || c.tasks[j.ID] != "" || c.pending[attempt{j.ID, j.AttemptID()}] != nil {
		return false
	}
	if _, tracked := c.active[j.ID]; c.draining && !tracked {
		c.rejectLocked(j.ID, j.AttemptID(), "device_updating")
		return false
	}
	if !c.hasSlot(j.ID, j.AttemptID()) {
		c.rejectLocked(j.ID, j.AttemptID(), "queue_full")
		return false
	}
	key := TaskKey(j)
	for _, task := range c.tasks {
		if task == key {
			delete(c.active, j.ID)
			c.rejectLocked(j.ID, j.AttemptID(), "task_already_active")
			return false
		}
	}
	c.tasks[j.ID] = key
	c.active[j.ID] = protocol.WorkerReconcileItem{WorkerID: j.ID, DecisionID: j.AttemptID(), Status: "queued"}
	return true
}

func (c *Connection) Track(id string) { c.TrackAttempt(id, "") }

// TrackAttempt reserves capacity before accepting a durable resume.
// False leaves the command with Core, unacknowledged and safe to resend.
func (c *Connection) TrackAttempt(id, decision string) bool {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	_, tracked := c.active[id]
	if c.canceled[id] || c.draining && !tracked || c.pending[attempt{id, decision}] != nil || !c.hasSlot(id, decision) {
		return false
	}
	c.active[id] = protocol.WorkerReconcileItem{WorkerID: id, DecisionID: decision, Status: "queued"}
	return true
}

func (c *Connection) Untrack(id string) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	delete(c.active, id)
	delete(c.tasks, id)
}

func (c *Connection) CancelWorker(id string) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	delete(c.active, id)
	if !c.canceled[id] {
		c.canceled[id] = true
		s := c.workerState
		time.AfterFunc(WorkerQueueTimeout, func() {
			s.workMu.Lock()
			delete(s.canceled, id)
			s.workMu.Unlock()
		})
	}
	for key := range c.pending {
		if key.worker == id {
			c.removeLocked(key)
		}
	}
}

func (c *Connection) StartWorker(id, commandID, decisionID string) error {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	if c.canceled[id] {
		delete(c.tasks, id)
		return context.Canceled
	}
	if err := c.sender.Send(protocol.Message{Type: protocol.WorkerRunning, WorkerID: id, CommandID: commandID, DecisionID: decisionID}); err != nil {
		c.sender.Close()
		delete(c.active, id)
		delete(c.tasks, id)
		f := protocol.ExecutionFailure("delivery_failed", 0, false).WithDiagnostics(protocol.WorkerDiagnostics{Stage: "delivery"})
		c.outcomeLocked(protocol.Message{Type: protocol.WorkerResult, WorkerID: id, DecisionID: decisionID, Status: "failed", Log: f.Reason, Failure: f})
		return err
	}
	c.active[id] = protocol.WorkerReconcileItem{WorkerID: id, DecisionID: decisionID, CommandID: commandID, Status: "running"}
	return nil
}

func (c *Connection) TakeUnsent(id string) *protocol.Message {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	m, ok := c.unsent[id]
	if !ok {
		return nil
	}
	delete(c.unsent, id)
	return &m
}

func (c *Connection) outcomeLocked(m protocol.Message) {
	if c.pending != nil {
		if c.pending[attempt{m.WorkerID, m.DecisionID}] != nil {
			return
		}
		// Refusing new work at capacity must not evict an admitted result.
		if c.hasSlot(m.WorkerID, m.DecisionID) {
			c.rememberLocked(m, nil, nil)
		}
	}
	if c.sender.Send(m) != nil {
		if c.pending == nil {
			c.unsent[m.WorkerID] = m
		}
		c.sender.Close()
	}
}

func (c *Connection) QuestionWorker(id, decision string, q *protocol.WorkerQuestionPayload) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	delete(c.tasks, id)
	if c.canceled[id] || !c.hasSlot(id, decision) {
		return
	}
	c.active[id] = protocol.WorkerReconcileItem{WorkerID: id, DecisionID: decision, Status: "waiting_user"}
	c.outcomeLocked(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: id, DecisionID: decision, Question: q, SessionRef: q.SessionRef})
}

var errReportRead = errors.New("worker report unreadable")

// Release the write lock between UTF-8 chunks for heartbeats and cancellation.
// Only a fully sent report may be referenced by a successful terminal frame.
func (c *Connection) SendReport(frame *protocol.Message, src io.Reader, size int64) error {
	r := bufio.NewReaderSize(src, protocol.MaxReportChunkBytes+1)
	digest := sha256.New()
	defer func() { frame.ReportDigest = hex.EncodeToString(digest.Sum(nil)) }()
	frame.ReportUnavailable = true
	for frame.ReportBytes < size {
		buf, err := r.Peek(int(min(size-frame.ReportBytes, protocol.MaxReportChunkBytes+1)))
		if err != nil {
			return errReportRead
		}
		end := min(len(buf), protocol.MaxReportChunkBytes)
		for end > 0 && end < len(buf) && !utf8.RuneStart(buf[end]) {
			end--
		}
		if end == 0 {
			return errReportRead
		}
		c.workMu.Lock()
		if c.canceled[frame.WorkerID] || c.sender != c {
			c.workMu.Unlock()
			return nil
		}
		err = c.Send(protocol.Message{Type: protocol.WorkerReportChunk, WorkerID: frame.WorkerID, DecisionID: frame.DecisionID, ReportBytes: size, ReportOffset: frame.ReportBytes, ReportChunk: string(buf[:end])})
		c.workMu.Unlock()
		if err != nil {
			c.Close()
			return err
		}
		digest.Write(buf[:end])
		r.Discard(end)
		frame.ReportBytes += int64(end)
	}
	frame.ReportUnavailable = false
	return nil
}

func (c *Connection) QueueTimeout(j protocol.Job) {
	failure := protocol.ExecutionFailure("queue_timeout", 0, false).WithDiagnostics(protocol.WorkerDiagnostics{Stage: "queue", ElapsedMS: WorkerQueueTimeout.Milliseconds()})
	c.FinishWorker(protocol.Message{WorkerID: j.ID, DecisionID: j.AttemptID(), Status: "failed", Log: failure.Reason, Failure: failure})
}

func (c *Connection) FinishWorker(frame protocol.Message) { c.FinishWorkerReport(frame, nil, nil) }

// Ownership of the sanitized report transfers to the outbox until ACK or TTL.
func (c *Connection) FinishWorkerReport(frame protocol.Message, report *io.SectionReader, release func()) {
	c.workMu.Lock()
	if report != nil && c.pending == nil {
		c.workMu.Unlock()
		if err := c.SendReport(&frame, report, report.Size()); err != nil {
			frame.ReportUnavailable = true
		}
		if release != nil {
			release()
		}
		report, release = nil, nil // Direct delivery already set ReportUnavailable.
		c.workMu.Lock()
	}
	frame.Type = protocol.WorkerResult
	if c.canceled[frame.WorkerID] {
		frame.Status = "canceled"
	}
	if frame.Status == "canceled" {
		failure := protocol.ExecutionFailure("execution_canceled", 0, false)
		if frame.Failure != nil && frame.Failure.Code == "execution_canceled" {
			failure = frame.Failure
		}
		if release != nil {
			release()
			release = nil
		}
		report = nil
		frame = protocol.Message{Type: protocol.WorkerResult, WorkerID: frame.WorkerID, DecisionID: frame.DecisionID, Status: "canceled", Failure: failure, Log: failure.Reason}
	} else if frame.Status == "failed" && frame.Failure == nil {
		frame.Failure = protocol.ExecutionFailure("execution_failed", 0, false)
	}
	delete(c.active, frame.WorkerID)
	delete(c.tasks, frame.WorkerID)
	if c.pending != nil && report != nil && c.pending[attempt{frame.WorkerID, frame.DecisionID}] == nil && c.hasSlot(frame.WorkerID, frame.DecisionID) {
		d := c.rememberLocked(frame, report, release)
		c.workMu.Unlock()
		c.deliver(d)
		return
	}
	if release != nil {
		release()
	}
	if report != nil {
		frame.ReportUnavailable = true
	}
	c.outcomeLocked(frame)
	c.workMu.Unlock()
}
