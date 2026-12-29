package host

import (
	"errors"
	"io"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const maxWorkerSlots = protocol.MaxWorkerSlots

type queuedJob struct {
	job      protocol.Job
	deadline time.Time
}

// Only Worker state crosses a connection boundary. Device RPCs, credentials
// and the chat kernel remain scoped to their original transport.
type workerState struct {
	workMu      sync.Mutex
	sender      *Connection
	lastContact time.Time
	active      map[string]protocol.WorkerReconcileItem
	canceled    map[string]bool
	tasks       map[string]string
	unsent      map[string]protocol.Message
	queued      []queuedJob
	pending     map[attempt]*delivery
	draining    bool
}

type attempt struct{ worker, decision string }

type delivery struct {
	frame   protocol.Message
	report  *io.SectionReader
	release func()
	timer   *time.Timer
	sending bool
}

// BindWorkers runs after authentication and before starting the new read loop.
func (c *Connection) BindWorkers(previous *Connection) error {
	if previous != nil {
		if previous.userID != c.userID || previous.nodeID != c.nodeID || previous.nativeNegotiated && !c.nativeNegotiated {
			return errors.New("worker owner changed")
		}
		c.workerState = previous.workerState
	}
	c.workMu.Lock()
	defer c.workMu.Unlock()
	if c.pending == nil {
		c.pending = make(map[attempt]*delivery)
	}
	c.sender = c
	c.lastContact = time.Now()
	return nil
}

// A silent socket may already have spent most of its lease in ReadJSON.
func (c *Connection) WorkerLeaseRemaining() time.Duration {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	return max(0, protocol.WorkerLease-time.Since(c.lastContact))
}

func (c *Connection) SetDraining(active bool) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	c.draining = active
}

func (c *Connection) WorkerSnapshot(m *protocol.Message) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	c.snapshotLocked(m)
}

func (c *Connection) snapshotLocked(m *protocol.Message) {
	ids := c.activeWorkerIDs()
	m.ActiveWorkerIDs = &ids
	if c.pending == nil {
		return
	}
	m.WorkerRuntimeV1 = true
	m.Reconcile = nil
	for _, id := range ids {
		m.Reconcile = append(m.Reconcile, c.active[id])
	}
	for key, d := range c.pending {
		status := "result"
		if d.frame.Type == protocol.WorkerQuestion {
			status = "question"
		}
		m.Reconcile = append(m.Reconcile, protocol.WorkerReconcileItem{WorkerID: key.worker, DecisionID: key.decision, Status: status})
	}
}

func (c *Connection) SendWorker(m protocol.Message) error {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	return c.sender.Send(m)
}

func (c *Connection) CloseWorkerConnection() error {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	return c.sender.Close()
}

// Recovery, admission and delivery transfer the same slot. A question
// awaiting ACK is also active. A canceled process owns its slot until exit.
func (s *workerState) hasSlot(id, decision string) bool {
	if a, ok := s.active[id]; ok && (a.DecisionID == decision || s.pending[attempt{id, a.DecisionID}] == nil) {
		return true
	}
	used := len(s.tasks) + len(s.pending)
	for id, a := range s.active {
		if s.tasks[id] == "" && s.pending[attempt{id, a.DecisionID}] == nil {
			used++
		}
	}
	return used < maxWorkerSlots
}

func (c *Connection) rememberLocked(frame protocol.Message, report *io.SectionReader, release func()) *delivery {
	key := attempt{frame.WorkerID, frame.DecisionID}
	d := &delivery{frame: frame, report: report, release: release}
	c.pending[key] = d
	d.timer = time.AfterFunc(5*time.Minute, func() {
		c.workMu.Lock()
		defer c.workMu.Unlock()
		if c.pending[key] == d {
			c.removeLocked(key)
		}
	})
	return d
}

func (c *Connection) removeLocked(key attempt) {
	d := c.pending[key]
	if d == nil {
		return
	}
	delete(c.pending, key)
	d.timer.Stop()
	if !d.sending && d.release != nil {
		d.release()
	}
}

func (c *Connection) AckWorkerResult(worker, decision string) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	if c.sender == c {
		c.removeLocked(attempt{worker, decision})
	}
}

func (c *Connection) ReplayWorkerResults() {
	c.workMu.Lock()
	batch := make([]*delivery, 0, len(c.pending))
	for _, d := range c.pending {
		batch = append(batch, d)
	}
	c.workMu.Unlock()
	for _, d := range batch {
		c.deliver(d)
	}
}

// A complete retransmission starts at byte zero and stays on one transport.
// ACK, cancellation and timeout may retire an in-flight delivery.
func (c *Connection) deliver(d *delivery) {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	key := attempt{d.frame.WorkerID, d.frame.DecisionID}
	if d.sending || c.pending[key] != d {
		return
	}
	d.sending = true
	defer func() { d.sending = false }()
	for {
		sender, frame := c.sender, d.frame
		var err error
		if d.report != nil {
			c.workMu.Unlock()
			size := d.report.Size()
			err = sender.SendReport(&frame, io.NewSectionReader(d.report, 0, size), size)
			c.workMu.Lock()
		}
		if c.pending[key] != d {
			if d.release != nil {
				d.release()
			}
			return
		}
		if sender != c.sender {
			continue
		}
		if (err == nil || err == errReportRead) && sender.Send(frame) != nil {
			sender.Close()
		}
		return
	}
}

func (c *Connection) DiscardWorkerResults() {
	c.workMu.Lock()
	defer c.workMu.Unlock()
	for key := range c.pending {
		c.removeLocked(key)
	}
}
