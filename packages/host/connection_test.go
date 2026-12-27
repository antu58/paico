package host_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

// No main package, CLI, desktop IPC or cloud service is needed by an adapter.
func TestHostConnection(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	user, node, id := strings.Repeat("a", 32), "server-1", strings.Repeat("b", 32)
	sockets := make(chan *websocket.Conn, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/node" {
			t.Error("wrong endpoint")
			return
		}
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			t.Error(err)
			return
		}
		var reg protocol.Message
		if ws.ReadJSON(&reg) != nil || reg.Type != "register" || reg.ProtocolVersion != protocol.NodeProtocol || reg.HostProtocol != 0 || reg.NodeID != node || reg.UserID != user {
			t.Error("bad registration")
		}
		ws.WriteJSON(protocol.Message{Type: "registered", NodeID: node, UserID: user, ConnectionID: "generation"})
		sockets <- ws
	}))
	defer srv.Close()
	c, reg, err := host.Dial(ctx, srv.URL, "fixture", protocol.Message{NodeID: node, UserID: user})
	if err != nil || reg.ConnectionID != "generation" {
		t.Fatal(err)
	}
	ws := <-sockets
	defer ws.Close()
	deadline, _ := ctx.Deadline()
	ws.SetReadDeadline(deadline)
	read := func(kind string) protocol.Message {
		t.Helper()
		var m protocol.Message
		if err := ws.ReadJSON(&m); err != nil || m.Type != kind {
			t.Fatalf("want %s got %s: %v", kind, m.Type, err)
		}
		return m
	}
	done := make(chan error, 1)
	go func() {
		done <- c.Run(ctx, host.Loop{Load: func(context.Context) (float64, float64) { return 10, -1 }, Sample: func(context.Context) protocol.Message { return protocol.Message{} }, Dispatch: func(j protocol.Job) {
			if j.UserID != user || j.NodeID != node {
				t.Error("foreign dispatch")
			}
			if err := c.StartWorker(j.ID, "", ""); err != nil {
				t.Error(err)
			}
		}, Accept: func(m protocol.Message) error {
			c.CancelWorker(m.WorkerID)
			c.FinishWorker(protocol.Message{WorkerID: m.WorkerID, Status: "succeeded"})
			return nil
		}})
	}()
	if ids := read("heartbeat").ActiveWorkerIDs; ids == nil || len(*ids) != 0 {
		t.Fatal("missing idle state")
	}
	for _, owner := range []string{"other", user} {
		if err := ws.WriteJSON(protocol.Message{Type: "dispatch", Job: &protocol.Job{ID: id, UserID: owner, NodeID: node}}); err != nil {
			t.Fatal(err)
		}
	}
	read(protocol.WorkerRunning)
	c.Heartbeat(protocol.Message{}, nil)
	if ids := read("heartbeat").ActiveWorkerIDs; ids == nil || !slices.Equal(*ids, []string{id}) {
		t.Fatal("missing worker")
	}
	ws.WriteJSON(protocol.Message{Type: protocol.WorkerCancel, WorkerID: id})
	if m := read(protocol.WorkerResult); m.Status != "canceled" || !c.Idle(nil) || !errors.Is(c.StartWorker(id, "", ""), context.Canceled) {
		t.Fatal("cancellation lost")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("connection not closed")
	}
}

func TestNativeHandshake(t *testing.T) {
	for _, core := range []bool{false, true} {
		for _, runner := range []bool{false, true} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				up := websocket.Upgrader{}
				ws, err := up.Upgrade(w, r, nil)
				if err != nil {
					t.Error(err)
					return
				}
				defer ws.Close()
				var reg protocol.Message
				if ws.ReadJSON(&reg) != nil {
					t.Error("registration")
					return
				}
				ws.WriteJSON(protocol.Message{Type: "registered", NodeID: "desk", NativeExecution: core && reg.NativeExecution})
			}))
			c, ack, err := host.Dial(t.Context(), srv.URL, "fixture", protocol.Message{NodeID: "desk", UserID: "owner", NativeExecution: runner})
			srv.Close()
			if err != nil {
				t.Fatal(err)
			}
			c.Close()
			if ack.NativeExecution != (core && runner) || runner && (c.NativeAllowed(protocol.Job{NativeExecution: true}) != core || c.NativeAllowed(protocol.Job{})) {
				t.Fatal(core, runner)
			}
		}
	}
}

func TestNodeUnauthorized(t *testing.T) {
	for _, status := range []int{401, 503} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { w.WriteHeader(status) }))
		_, _, err := host.Dial(t.Context(), srv.URL, "", protocol.Message{})
		srv.Close()
		if errors.Is(err, host.ErrUnauthorized) != (status == 401) {
			t.Fatal("unexpected authentication classification")
		}
	}
}

type catalogTransport struct {
	err   error
	frame protocol.Message
}

func (s *catalogTransport) ReadJSON(any) error { return errors.New("not a reader") }
func (s *catalogTransport) Close() error       { return nil }
func (s *catalogTransport) WriteJSON(v any) error {
	s.frame = v.(protocol.Message)
	return s.err
}

func TestCatalogDelivery(t *testing.T) {
	s := &catalogTransport{}
	c := host.NewTransport(s, "owner", "desk")
	m := protocol.Message{Type: "register", AgentProbes: &[]protocol.AgentProbeStatus{{Engine: "codex", Found: true}}}
	if c.Send(m) != nil || s.frame.AgentProbes == nil {
		t.Fatal("missing registration snapshot")
	}
	if c.Heartbeat(m, nil) != nil || s.frame.AgentProbes != nil {
		t.Error("registration snapshot sent twice")
	}
	// An owner scan can publish B between two periodic snapshots of A.
	// The HTTP caller may have timed out before Core saved the scan.
	scan := protocol.Message{Type: protocol.ProbeAgentsResult, AgentProbes: &[]protocol.AgentProbeStatus{}}
	if c.Send(scan) != nil || s.frame.AgentProbes == nil {
		t.Fatal("owner scan suppressed")
	}
	if c.Heartbeat(m, nil) != nil || s.frame.AgentProbes == nil {
		t.Error("return to prior catalog hidden after owner scan")
	}
	m.AgentProbes = &[]protocol.AgentProbeStatus{}
	s.err = errors.New("write failed")
	if c.Heartbeat(m, nil) == nil {
		t.Fatal("ignored write failure")
	}
	s.err = nil
	if c.Heartbeat(m, nil) != nil || s.frame.AgentProbes == nil || len(*s.frame.AgentProbes) != 0 {
		t.Fatal("failed write hid removal")
	}
	if c.Heartbeat(m, nil) != nil || s.frame.AgentProbes != nil {
		t.Fatal("repeated empty catalog")
	}
}
