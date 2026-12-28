package host

import (
	"bufio"
	"context"
	"crypto/sha256"
	"encoding/hex"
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
	c.mu.Lock()
	defer c.mu.Unlock()
	if apply != nil {
		apply(&m)
	}
	ids := c.activeWorkerIDs()
	m.Type = "heartbeat"
	m.ActiveWorkerIDs = &ids
	return c.sendLocked(m)
}

func (c *Connection) ActiveWorkerIDs() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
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
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.active[id] && !c.canceled[id] {
		c.outcomeLocked(protocol.Message{Type: protocol.WorkerResult, WorkerID: id, Status: "failed", Log: "设备正在更新，请稍后重试。", Failure: protocol.ExecutionFailure("execution_interrupted", 0, false)})
	}
}

// Idle checks adapter activity in the same snapshot as Worker transitions.
// The callback must not re-enter the connection.
func (c *Connection) Idle(adapterIdle func() bool) bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.active) == 0 && (adapterIdle == nil || adapterIdle())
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
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.canceled[j.ID] || c.tasks[j.ID] != "" {
		return false
	}
	key := TaskKey(j)
	for _, task := range c.tasks {
		if task == key {
			c.outcomeLocked(protocol.Message{Type: protocol.WorkerResult, WorkerID: j.ID, DecisionID: j.AttemptID(), Status: "failed", Log: "任务已在本机执行", Failure: protocol.ExecutionFailure("execution_failed", 0, false)})
			return false
		}
	}
	if c.tasks == nil {
		c.tasks = map[string]string{}
	}
	c.tasks[j.ID] = key
	c.active[j.ID] = true
	return true
}

func (c *Connection) Track(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.active[id] = true
}

func (c *Connection) Untrack(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.active, id)
	delete(c.tasks, id)
}

func (c *Connection) CancelWorker(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.active, id)
	c.canceled[id] = true
}

func (c *Connection) StartWorker(id, commandID, decisionID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.canceled[id] {
		delete(c.tasks, id)
		return context.Canceled
	}
	if err := c.sendLocked(protocol.Message{Type: protocol.WorkerRunning, WorkerID: id, CommandID: commandID, DecisionID: decisionID}); err != nil {
		c.Close()
		return err
	}
	c.active[id] = true
	return nil
}

func (c *Connection) TakeUnsent(id string) *protocol.Message {
	c.mu.Lock()
	defer c.mu.Unlock()
	m, ok := c.unsent[id]
	if !ok {
		return nil
	}
	delete(c.unsent, id)
	return &m
}

func (c *Connection) outcomeLocked(m protocol.Message) {
	if c.sendLocked(m) != nil {
		c.unsent[m.WorkerID] = m
		c.Close()
	}
}

func (c *Connection) QuestionWorker(id, decision string, q *protocol.WorkerQuestionPayload) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.tasks, id)
	c.outcomeLocked(protocol.Message{Type: protocol.WorkerQuestion, WorkerID: id, DecisionID: decision, Question: q, SessionRef: q.SessionRef})
}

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
			return err
		}
		end := min(len(buf), protocol.MaxReportChunkBytes)
		for end > 0 && end < len(buf) && !utf8.RuneStart(buf[end]) {
			end--
		}
		if end == 0 {
			return io.ErrUnexpectedEOF
		}
		c.mu.Lock()
		if c.canceled[frame.WorkerID] {
			c.mu.Unlock()
			return nil
		}
		err = c.sendLocked(protocol.Message{Type: protocol.WorkerReportChunk, WorkerID: frame.WorkerID, DecisionID: frame.DecisionID, ReportBytes: size, ReportOffset: frame.ReportBytes, ReportChunk: string(buf[:end])})
		c.mu.Unlock()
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

func (c *Connection) FinishWorker(frame protocol.Message) {
	c.mu.Lock()
	defer c.mu.Unlock()
	frame.Type = protocol.WorkerResult
	if c.canceled[frame.WorkerID] {
		frame.Status = "canceled"
	}
	if frame.Status == "canceled" {
		failure := protocol.ExecutionFailure("execution_canceled", 0, false)
		frame = protocol.Message{Type: protocol.WorkerResult, WorkerID: frame.WorkerID, DecisionID: frame.DecisionID, Status: "canceled", Failure: failure, Log: failure.Reason}
	} else if frame.Status == "failed" && frame.Failure == nil {
		frame.Failure = protocol.ExecutionFailure("execution_failed", 0, false)
	}
	c.outcomeLocked(frame)
	delete(c.active, frame.WorkerID)
	delete(c.tasks, frame.WorkerID)
}
