package host_test

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

type resultTransport struct {
	catalogTransport
	sent       []protocol.Message
	disconnect int
}

func (c *resultTransport) WriteJSON(v any) error {
	c.sent = append(c.sent, v.(protocol.Message))
	if len(c.sent) == c.disconnect {
		return errors.New("disconnected")
	}
	return nil
}

func TestWorkerRuntimeOutbox(t *testing.T) {
	for _, cut := range []int{1, 2, 3, 0} {
		wire := &resultTransport{disconnect: cut}
		c := host.NewTransport(wire, "owner", "desk")
		if err := c.BindWorkers(nil); err != nil {
			t.Fatal(err)
		}
		j := protocol.Job{ID: strings.Repeat("a", 32), ResumeHistory: []protocol.WorkerDecisionPayload{{QuestionID: strings.Repeat("b", 32)}}}
		if !c.ReserveWorker(j) {
			t.Fatal("reservation")
		}
		c.SetDraining(true)
		if c.Idle(nil) {
			t.Fatal("reserved work reported idle")
		}
		body := strings.Repeat("文", protocol.MaxReportChunkBytes/3+3)
		released := 0
		c.FinishWorkerReport(protocol.Message{WorkerID: j.ID, DecisionID: j.AttemptID(), Status: "succeeded", Log: "done"}, io.NewSectionReader(strings.NewReader(body), 0, int64(len(body))), func() { released++ })
		if c.Idle(nil) || released != 0 || c.ReserveWorker(j) {
			t.Fatal("unacknowledged result was forgotten or rerun")
		}
		var reg protocol.Message
		c.WorkerSnapshot(&reg)
		if reg.ActiveWorkerIDs == nil || len(*reg.ActiveWorkerIDs) != 0 || len(reg.Reconcile) != 1 || reg.Reconcile[0].Status != "result" || reg.Reconcile[0].DecisionID != j.AttemptID() {
			t.Fatal("missing pending result on reconnect")
		}
		if host.NewTransport(&resultTransport{}, "other", "desk").BindWorkers(c) == nil {
			t.Fatal("cross-owner handover")
		}
		next := &resultTransport{}
		resumed := host.NewTransport(next, "owner", "desk")
		if err := resumed.BindWorkers(c); err != nil {
			t.Fatal(err)
		}
		resumed.ReplayWorkerResults()
		if len(next.sent) != 3 || next.sent[0].ReportOffset != 0 || next.sent[0].ReportChunk+next.sent[1].ReportChunk != body || next.sent[2].ReportBytes != int64(len(body)) || next.sent[2].ReportUnavailable || next.sent[2].Type != protocol.WorkerResult || next.sent[2].DecisionID != j.AttemptID() {
			t.Fatal("missing or corrupt report replay", cut)
		}
		c.AckWorkerResult(j.ID, j.AttemptID())
		resumed.AckWorkerResult(j.ID, "")
		if resumed.Idle(nil) || released != 0 {
			t.Fatal("stale ACK discarded result")
		}
		resumed.AckWorkerResult(j.ID, j.AttemptID())
		resumed.AckWorkerResult(j.ID, j.AttemptID())
		resumed.ReplayWorkerResults()
		if !resumed.Idle(nil) || released != 1 || len(next.sent) != 3 {
			t.Fatal("ACK was not final")
		}
		if resumed.ReserveWorker(protocol.Job{ID: "new"}) {
			t.Fatal("draining adapter accepted work")
		}
	}
}

func TestWorkerRuntimeResultTTL(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		c := host.NewTransport(&resultTransport{}, "owner", "desk")
		if err := c.BindWorkers(nil); err != nil {
			t.Fatal(err)
		}
		c.FinishWorker(protocol.Message{WorkerID: "one", Status: "succeeded"})
		if c.Idle(nil) {
			t.Fatal("awaiting ACK")
		}
		time.Sleep(6 * time.Minute)
		if !c.Idle(nil) {
			t.Fatal("undeliverable result kept drain open forever")
		}
	})
}

type schedulerWire struct {
	resultTransport
	in chan protocol.Message
}

func (w *schedulerWire) ReadJSON(v any) error {
	m, ok := <-w.in
	if !ok {
		return io.EOF
	}
	*v.(*protocol.Message) = m
	return nil
}

func TestWorkerRuntimeHostQueue(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		wire := &schedulerWire{in: make(chan protocol.Message)}
		conn := host.NewTransport(wire, "owner", "desk")
		count, started := 0, 0
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- conn.Run(t.Context(), host.Loop{Load: func(context.Context) (float64, float64) {
				count++
				if count == 1 {
					<-release
					return 0, 0
				}
				return 0, 100
			}, Dispatch: func(j protocol.Job) {
				started++
				conn.FinishWorker(protocol.Message{WorkerID: j.ID, Status: "succeeded"})
			}, Accept: func(protocol.Message) error { return nil }})
		}()
		job := func(ch string) *protocol.Job {
			return &protocol.Job{ID: strings.Repeat(ch, 32), UserID: "owner", NodeID: "desk"}
		}
		for _, id := range []string{"a", "b", "c", "d"} {
			wire.in <- protocol.Message{Type: "dispatch", Job: job(id)}
		}
		wire.in <- protocol.Message{Type: protocol.WorkerCancel, WorkerID: job("b").ID}
		synctest.Wait()
		close(release)
		synctest.Wait()
		if started != 1 || count != 2 || conn.Idle(nil) {
			t.Error("missing resample or cancellation")
		}
		time.Sleep(host.WorkerQueueTimeout)
		synctest.Wait()
		if !conn.Idle(nil) || started != 1 {
			t.Error("queued work survived deadline")
		}
		close(wire.in)
		if <-done != io.EOF {
			t.Fatal("read loop")
		}
		var timedOut []string
		for _, m := range wire.sent {
			if m.Failure != nil && m.Failure.Code == "queue_timeout" {
				timedOut = append(timedOut, m.WorkerID)
			}
		}
		if len(timedOut) != 2 || timedOut[0] != job("c").ID || timedOut[1] != job("d").ID {
			t.Fatal("canceled or expired job admitted")
		}
	})
}

func TestWorkerRuntimeLegacyReport(t *testing.T) {
	body := strings.Repeat("文", 18000)
	for _, tc := range []struct {
		status    string
		truncated bool
		releases  int
	}{
		{"succeeded", false, 1}, {"failed", false, 1},
		{"succeeded", false, 0}, // managed host has no release callback
		{"succeeded", true, 1}, {"failed", true, 1},
	} {
		wire := &resultTransport{}
		conn := host.NewTransport(wire, "owner", "desk")
		size := int64(len(body))
		if tc.truncated {
			size++
		}
		released := 0
		var release func()
		if tc.releases != 0 {
			release = func() { released++ }
		}
		report := io.NewSectionReader(strings.NewReader(body), 0, size)
		conn.FinishWorkerReport(protocol.Message{WorkerID: "result", Status: tc.status}, report, release)
		m := wire.sent[len(wire.sent)-1]
		if m.Type != protocol.WorkerResult || m.Status != tc.status || m.ReportUnavailable != tc.truncated || released != tc.releases || !conn.Idle(nil) {
			t.Errorf("%+v: unavailable=%t releases=%d", tc, m.ReportUnavailable, released)
		}
		if !tc.truncated && (len(wire.sent) != 3 || wire.sent[0].ReportChunk+wire.sent[1].ReportChunk != body || m.ReportBytes != size) {
			t.Error("incomplete direct report")
		}
	}
}

func TestWorkerRuntimeReportRead(t *testing.T) {
	wire := &resultTransport{}
	conn := host.NewTransport(wire, "owner", "desk")
	if err := conn.BindWorkers(nil); err != nil {
		t.Fatal(err)
	}
	invalid := io.NewSectionReader(strings.NewReader("short"), 0, 99)
	released := 0
	conn.FinishWorkerReport(protocol.Message{WorkerID: "result", Status: "succeeded", Log: "done"}, invalid, func() { released++ })
	if len(wire.sent) != 1 || wire.sent[0].Type != protocol.WorkerResult || wire.sent[0].Status != "succeeded" || !wire.sent[0].ReportUnavailable || conn.Idle(nil) {
		t.Fatal("unreadable attachment swallowed the result")
	}
	conn.AckWorkerResult("result", "")
	if !conn.Idle(nil) || released != 1 {
		t.Fatal("missing release on ACK")
	}
}
func TestWorkerRuntimeStartDelivery(t *testing.T) {
	wire := &resultTransport{disconnect: 1}
	conn := host.NewTransport(wire, "owner", "desk")
	if err := conn.BindWorkers(nil); err != nil {
		t.Fatal(err)
	}
	if !conn.ReserveWorker(protocol.Job{ID: "one"}) || conn.StartWorker("one", "", "") == nil || conn.Idle(nil) {
		t.Fatal("lost delivery failure")
	}
	after := &resultTransport{}
	next := host.NewTransport(after, "owner", "desk")
	if err := next.BindWorkers(conn); err != nil {
		t.Fatal(err)
	}
	next.ReplayWorkerResults()
	if len(after.sent) != 1 || after.sent[0].Failure == nil || after.sent[0].Failure.Code != "delivery_failed" || after.sent[0].Failure.Diagnostics.Stage != "delivery" {
		t.Fatal("failed start was retried or lost")
	}
	next.AckWorkerResult("one", "")
}

func TestWorkerRuntimeAdmission(t *testing.T) {
	wire := &resultTransport{}
	c := host.NewTransport(wire, "owner", "desk")
	if err := c.BindWorkers(nil); err != nil {
		t.Fatal(err)
	}
	job := protocol.Job{ID: "first", TaskID: "same"}
	if !c.ReserveWorker(job) || c.ReserveWorker(job) {
		t.Fatal("incorrect reservation")
	}
	c.RejectDispatch(job.ID)
	if c.ReserveWorker(protocol.Job{ID: "other", TaskID: job.TaskID}) {
		t.Fatal("task already reserved")
	}
	c.SetDraining(true)
	c.RejectDispatch("desktop")
	if c.ReserveWorker(protocol.Job{ID: "managed"}) || len(wire.sent) != 3 {
		t.Fatal("wrong rejection count")
	}
	for i, code := range []string{"task_already_active", "device_updating", "device_updating"} {
		m := wire.sent[i]
		if m.WorkerID == job.ID || m.Failure == nil || m.Failure.Code != code || m.Failure.Diagnostics == nil || m.Failure.Diagnostics.Stage != "queue" || m.Failure.Diagnostics.Reason != code {
			t.Error("wrong admission diagnosis", m.WorkerID, code)
		}
		c.AckWorkerResult(m.WorkerID, m.DecisionID)
	}
	if c.Idle(nil) {
		t.Fatal("lost original reservation")
	}
}
