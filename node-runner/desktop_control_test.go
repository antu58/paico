package main

import (
	"context"
	"encoding/json"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestDesktopControl(t *testing.T) {
	data := t.TempDir()
	c := config{DeviceType: "desktop", Server: "https://example.invalid", UserID: strings.Repeat("a", 32), NodeID: "desk", StateDir: filepath.Join(data, "node-state", strings.Repeat("a", 32))}
	c.ClientVersion = "1.2.3"
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ts := newTokenSource("fixture")
	ts.local = c
	ctrl, err := listenDesktop(ts, cancel)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(data, "runner-instance.json")
	defer ctrl.close()
	info, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
		t.Fatal("private state missing")
	}
	b, err := os.ReadFile(path)
	var state desktopInstance
	if err != nil || json.Unmarshal(b, &state) != nil || state.PID != os.Getpid() || state.Version != "1.2.3" || !validHash.MatchString(state.Hash) || !validHash.MatchString(state.Binding) || strings.Contains(string(b), "fixture") {
		t.Fatal("bad instance identity")
	}
	client, err := net.Dial("tcp", state.Address)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	client.SetDeadline(time.Now().Add(time.Second))
	client.Write([]byte("{\"control\":\"stop\"}\n"))
	var buf [512]byte
	for {
		if _, err = client.Read(buf[:]); err != nil {
			break
		}
	}
	if ctx.Err() != nil {
		t.Fatal("unauthenticated stop")
	}
	if another, err := listenDesktop(ts, cancel); err == nil {
		another.close()
		t.Fatal("two owners")
	}
	ctrl.command("stop")
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("stop ignored")
	}
}

func TestDesktopDrain(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	conn, frames := workerSocket(t)
	d := newDeviceOperations(ctx, config{}, "", conn)
	ctrl := &desktopControl{cancel: cancel}
	ctrl.operations.Store(d)
	id := strings.Repeat("a", 32)
	conn.Track(id)
	d.transfers["existing"] = &incomingTransfer{}
	ctrl.command("drain")
	h := ctrl.health()
	if !h.Draining || len(h.Workers) != 1 || h.Workers[0] != id || h.Transfers != 1 || !h.Busy {
		t.Fatalf("incomplete health: %+v", h)
	}
	fresh := strings.Repeat("b", 32)
	d.dispatch(nil, protocol.Job{ID: fresh})
	if m := requireFrame(t, frames, protocol.WorkerResult, fresh); m.Status != "failed" || !strings.Contains(m.Log, "重试") {
		t.Fatal("missing retry signal")
	}
	d.handle(protocol.Message{Type: "terminal_open", SessionID: fresh})
	if m := requireFrame(t, frames, "terminal_close", ""); m.Error == "" {
		t.Fatal("session admitted")
	}
	conn.QuestionWorker(id, &protocol.WorkerQuestionPayload{})
	requireFrame(t, frames, protocol.WorkerQuestion, id)
	if !ctrl.health().Busy {
		t.Fatal("waiting decision released")
	}
	conn.FinishWorker(protocol.Message{WorkerID: id, Status: "succeeded"})
	requireFrame(t, frames, protocol.WorkerResult, id)
	select {
	case <-ctx.Done():
		t.Fatal("live transfer canceled")
	case <-time.After(300 * time.Millisecond):
	}
	d.mu.Lock()
	delete(d.transfers, "existing")
	d.mu.Unlock()
	select {
	case <-ctx.Done():
	case <-time.After(2 * time.Second):
		t.Fatal("did not exit after last transfer")
	}
}

func TestDesktopControlRevoked(t *testing.T) {
	if !deviceRevoked(&websocket.CloseError{Code: websocket.ClosePolicyViolation, Text: "DEVICE_REVOKED"}) || deviceRevoked(&websocket.CloseError{Code: websocket.CloseAbnormalClosure}) {
		t.Fatal("revocation must differ from network loss")
	}
}

func TestDesktopDrainCoreFence(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	conn, frames := workerSocket(t)
	conn.generation = strings.Repeat("d", 32)
	d := newDeviceOperations(ctx, config{}, "", conn)
	d.config.SelfUpdate = true
	ctrl := &desktopControl{cancel: cancel}
	ctrl.operations.Store(d)
	ctrl.command("drain")
	m := requireFrame(t, frames, "update_status", "")
	if m.Status != "draining" || m.RequestID != conn.generation {
		t.Fatal("missing generation fence")
	}
	ctrl.confirmIdle("stale")
	if ctx.Err() != nil {
		t.Fatal("stale receipt")
	}
	ctrl.confirmIdle(m.RequestID)
	if ctx.Err() == nil {
		t.Fatal("idle receipt ignored")
	}
}

func TestDesktopDrainIdle(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ctrl := &desktopControl{cancel: cancel}
	ctrl.command("drain")
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("idle instance did not stop")
	}
}
