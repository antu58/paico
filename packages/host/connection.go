// Package host owns one authenticated node connection and its Worker lifecycle.
// The caller supplies local capabilities, command persistence and execution.
package host

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

var ErrUnauthorized = errors.New("node authorization rejected")

// Transport carries ordered JSON frames for one authenticated generation.
// Implementations must bound I/O and unblock pending reads on Close.
type Transport interface {
	ReadJSON(any) error
	WriteJSON(any) error
	Close() error
}

type Socket struct{ *websocket.Conn }

func (s Socket) ReadJSON(v any) error {
	_ = s.SetReadDeadline(time.Now().Add(45 * time.Second))
	return s.Conn.ReadJSON(v)
}
func (s Socket) WriteJSON(v any) error {
	data, err := protocol.MarshalHost(v)
	if err != nil {
		return err
	}
	_ = s.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return s.Conn.WriteMessage(websocket.TextMessage, data)
}

type Connection struct {
	ws                               Transport
	userID, nodeID                   string
	nativeRequired, nativeNegotiated bool
	mu                               sync.Mutex
	catalogRevision                  string
	tools                            []protocol.DeviceTool
	active, canceled                 map[string]bool
	unsent                           map[string]protocol.Message
	queued                           []protocol.Job
	tasks                            map[string]string // worker ID -> task; includes queued work
}

// NewConnection wraps an already authenticated socket with its immutable identity.
func NewConnection(ws *websocket.Conn, userID, nodeID string) *Connection {
	return NewTransport(Socket{ws}, userID, nodeID)
}

func NewTransport(ws Transport, userID, nodeID string) *Connection {
	return &Connection{ws: ws, userID: userID, nodeID: nodeID, active: map[string]bool{}, canceled: map[string]bool{}, unsent: map[string]protocol.Message{}}
}

func (c *Connection) Close() error { return c.ws.Close() }

func (c *Connection) sendLocked(m protocol.Message) error {
	if m.Type != "register" && m.Type != "heartbeat" && m.Type != protocol.ProbeAgentsResult {
		return c.ws.WriteJSON(m)
	}
	if m.AgentProbes != nil && m.CatalogRevision == "" {
		m.CatalogRevision = protocol.CatalogRevision(*m.AgentProbes)
	}
	if m.Type == "heartbeat" {
		if m.CatalogRevision != "" && m.CatalogRevision == c.catalogRevision {
			m.AgentProbes, m.DetectedEngines = nil, nil
		}
		if slices.Equal(m.Tools, c.tools) {
			m.Tools = nil
		}
	}
	// The active set, quota and lease are independent. Advance the baseline
	// only after a successful write, scoped to this connection.
	if err := c.ws.WriteJSON(m); err != nil {
		return err
	}
	if m.Type == protocol.ProbeAgentsResult {
		// An owner scan always returns its full snapshot. Its HTTP request
		// may expire before persistence, so confirm changes by heartbeat.
		if m.AgentProbes != nil && m.CatalogRevision != c.catalogRevision {
			c.catalogRevision = ""
		}
		if len(m.Tools) > 0 && !slices.Equal(m.Tools, c.tools) {
			c.tools = nil
		}
		return nil
	}
	if m.AgentProbes != nil || m.DetectedEngines != nil {
		c.catalogRevision = m.CatalogRevision
	}
	if len(m.Tools) != 0 {
		c.tools = slices.Clone(m.Tools)
	}
	return nil
}

func (c *Connection) Send(m protocol.Message) error { return c.SendLatest(m, nil) }

// Select the latest completed probe under the same lock as heartbeats.
func (c *Connection) SendLatest(m protocol.Message, apply func(*protocol.Message)) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if apply != nil {
		apply(&m)
	}
	return c.sendLocked(m)
}

// Dial uses the caller's validated origin (HTTPS for remote devices). The
// original internal shared runner also supports service-local HTTP.
func Dial(ctx context.Context, server, token string, registration protocol.Message) (*Connection, protocol.Message, error) {
	var reply protocol.Message
	u, err := url.Parse(server)
	if err != nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || (u.Scheme != "https" && u.Scheme != "http") {
		return nil, reply, errors.New("invalid node origin")
	}
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = "/ws/node"
	ws, resp, err := websocket.DefaultDialer.DialContext(ctx, u.String(), http.Header{"Authorization": []string{"Bearer " + token}})
	if err != nil {
		if resp != nil && resp.StatusCode == http.StatusUnauthorized {
			return nil, reply, ErrUnauthorized
		}
		return nil, reply, err
	}
	// Jobs may carry up to 50 bounded skill manifests, not their bodies.
	ws.SetReadLimit(5 << 20)
	stop := context.AfterFunc(ctx, func() { ws.Close() })
	defer stop()
	c := NewConnection(ws, registration.UserID, registration.NodeID)
	registration.Type = "register"
	registration.ProtocolVersion = protocol.NodeProtocol
	if err = c.Send(registration); err == nil {
		_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
		err = ws.ReadJSON(&reply)
	}
	if err == nil && (reply.Type != "registered" || reply.NodeID != registration.NodeID || reply.UserID != "" && reply.UserID != registration.UserID || reply.HostProtocol > registration.HostProtocol) {
		err = errors.New("registration rejected")
	}
	if err != nil {
		ws.Close()
		return nil, protocol.Message{}, err
	}
	c.nativeRequired = registration.NativeExecution
	c.nativeNegotiated = registration.NativeExecution && reply.NativeExecution
	return c, reply, nil
}

// Loop hooks run for one generation. Handle must not block on job execution.
// Sample runs separately so slow probes cannot stall the heartbeat writer.
type Loop struct {
	OwnQueue  bool // adapter reserves workers itself, including durable resumes
	Load      LoadSample
	Initial   protocol.Message
	Sample    func(context.Context) protocol.Message
	Heartbeat func(protocol.Message) error
	Handle    func(protocol.Message) bool
	Reconcile func([]protocol.WorkerReconcileItem) error
	Accept    func(protocol.Message) error
	Dispatch  func(protocol.Job)
}

func (c *Connection) Run(ctx context.Context, l Loop) error {
	if l.Heartbeat == nil {
		l.Heartbeat = func(m protocol.Message) error { return c.Heartbeat(m, nil) }
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() { cancel(); c.Close(); wg.Wait() }()
	var latest atomic.Pointer[protocol.Message]
	latest.Store(&l.Initial)
	// Non-durable adapters share one asynchronous pressure sample per batch.
	if dispatch := l.Dispatch; !l.OwnQueue && dispatch != nil {
		threshold := MaxWorkLoadPercent(nil, true)
		if l.Load == nil {
			l.Load = WorkLoad
		}
		probing := false
		l.Dispatch = func(j protocol.Job) {
			c.mu.Lock()
			defer c.mu.Unlock()
			c.queued = append(c.queued, j)
			if probing {
				return
			}
			probing = true
			wg.Go(func() {
				l.Load.Wait(ctx, threshold, func(ready bool) bool {
					c.mu.Lock()
					if !ready && len(c.queued) != 0 {
						c.mu.Unlock()
						return false
					}
					batch := c.queued
					c.queued = nil
					probing = false
					c.mu.Unlock()
					for _, m := range batch {
						dispatch(m)
					}
					return true
				})
			})
		}
	}
	enriched := make(chan struct{}, 1)
	if l.Sample != nil {
		wg.Go(func() {
			// Give slow CLI probes a full interval off. A pending ticker tick
			// would otherwise immediately repeat a timed-out scan.
			for first := true; ctx.Err() == nil; first = false {
				m := l.Sample(ctx)
				latest.Store(&m)
				if first {
					enriched <- struct{}{}
				}
				select {
				case <-ctx.Done():
					return
				case <-time.After(15 * time.Second):
				}
			}
		})
	}
	wg.Go(func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		defer c.Close()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
			case <-enriched:
			}
			if l.Heartbeat(*latest.Load()) != nil {
				return
			}
		}
	})
	for {
		var m protocol.Message
		if err := c.ws.ReadJSON(&m); err != nil {
			return err
		}
		if m.Type == "heartbeat" || l.Handle != nil && l.Handle(m) {
			continue
		}
		if err := c.worker(&l, m); err != nil {
			return err
		}
	}
}

var workerID = regexp.MustCompile(`^[a-f0-9]{32}$`)

// NativeAllowed also checks locally restored jobs, which bypass the socket.
func (c *Connection) NativeAllowed(j protocol.Job) bool {
	return !c.nativeRequired || c.nativeNegotiated && j.NativeExecution
}

func (c *Connection) worker(l *Loop, m protocol.Message) error {
	switch m.Type {
	case protocol.WorkerReconcileResult:
		if l.Reconcile != nil {
			return l.Reconcile(m.Reconcile)
		}
	case protocol.WorkerCancel:
		if l.Accept == nil {
			break
		}
		if workerID.MatchString(m.WorkerID) {
			if !l.OwnQueue {
				c.mu.Lock()
				c.queued = slices.DeleteFunc(c.queued, func(p protocol.Job) bool {
					if p.ID != m.WorkerID {
						return false
					}
					delete(c.tasks, m.WorkerID)
					return true
				})
				c.mu.Unlock()
				c.CancelWorker(m.WorkerID)
			}
			return l.Accept(m)
		}
		return nil
	case "dispatch", protocol.WorkerResume:
		j := m.Job
		if j == nil {
			break
		}
		if !workerID.MatchString(j.ID) || j.NodeID != c.nodeID || j.UserID != c.userID {
			return nil
		}
		if !c.NativeAllowed(*j) {
			f := protocol.ExecutionFailure("device_update_required", 0, false)
			return c.Send(protocol.Message{Type: protocol.WorkerResult, WorkerID: j.ID, CommandID: m.CommandID, DecisionID: m.DecisionID, Status: "failed", Log: f.Reason, Failure: f})
		}
		if m.Type == protocol.WorkerResume {
			if l.Accept == nil {
				break
			}
			if m.WorkerID != j.ID || m.Decision == nil || m.Decision.QuestionID == "" || len(j.ResumeHistory) > 32 || len(j.ResumeHistory) == 0 || j.ResumeHistory[len(j.ResumeHistory)-1] != *m.Decision {
				return nil
			}
			if d := m.Decision; d.Guidance != "" && (m.CommandID == "" || d.QuestionID != m.DecisionID || d.OptionID != "" || d.CustomInput != "") {
				return nil
			}
			return l.Accept(m)
		}
		if l.Dispatch != nil {
			if l.OwnQueue || c.ReserveWorker(*j) {
				l.Dispatch(*j)
			}
			return nil
		}
	}
	return errors.New("unknown message")
}

// Renew never changes generations. Legacy servers omit the connection ID.
func Renew(ctx context.Context, client *http.Client, server, node, generation, last string, token func() string, updates <-chan struct{}) {
	if generation == "" {
		return
	}
	body, _ := json.Marshal(map[string]string{"connection_id": generation})
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		if next := token(); next != last {
			req, err := http.NewRequestWithContext(ctx, "POST", server+"/api/v1/nodes/"+url.PathEscape(node)+"/renew-connection", bytes.NewReader(body))
			if err != nil {
				return
			}
			req.Header.Set("Content-Type", "application/json")
			req.Header.Set("Authorization", "Bearer "+next)
			if res, err := client.Do(req); err == nil {
				res.Body.Close()
				if res.StatusCode == http.StatusNoContent {
					last = next
				}
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-updates:
		case <-ticker.C:
		}
	}
}
