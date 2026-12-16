package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
)

func TestDeviceSessionsAreConnectionScoped(t *testing.T) {
	n := &nodeConn{}
	s := &deviceSession{kind: "terminal", output: make(chan protocol.Message, 1), done: make(chan struct{})}
	if !n.addSession("session", s) {
		t.Fatal("session rejected")
	}
	n.forwardSession(protocol.Message{Type: "desktop_output", SessionID: "session", Data: []byte("wrong")})
	n.forwardSession(protocol.Message{Type: "terminal_output", SessionID: "other", Data: []byte("wrong")})
	n.forwardSession(protocol.Message{Type: "terminal_output", SessionID: "session", Data: []byte("correct")})
	select {
	case output := <-s.output:
		if string(output.Data) != "correct" {
			t.Fatal("cross-session output")
		}
	default:
		t.Fatal("missing session output")
	}
	n.closeSessions()
	select {
	case <-s.done:
	default:
		t.Fatal("session survived connection close")
	}
	if n.addSession("another", s) {
		t.Fatal("disconnected node accepted a new session")
	}
}

func TestDeviceSessionTicketRequiresTrustedGateway(t *testing.T) {
	a := &app{gatewayIP: "127.0.0.1"}
	handler := recoverHTTP(a.sessionAuth("terminalSocket", "terminal", func(http.ResponseWriter, *http.Request) {
		t.Fatal("untrusted request reached session handler")
	}))
	request := httptest.NewRequest("GET", "/ws/terminal/device?ticket="+id(), nil)
	request.RemoteAddr = "192.0.2.42:12345"
	request.Header.Set("X-Gateway-Service", "skiff")
	request.Header.Set("X-Gateway-Operation-ID", "terminalSocket")
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	if response.Code != http.StatusUnauthorized {
		t.Fatalf("expected 401, got %d", response.Code)
	}
}

func TestTransferFileNames(t *testing.T) {
	for _, name := range []string{"", ".", "..", "../file", "folder/file", "folder\\file", "bad\x00name"} {
		if validFileName(name) {
			t.Fatalf("invalid file name accepted: %q", name)
		}
	}
	if !validFileName("项目文件.tar.gz") {
		t.Fatal("normal Unicode filename rejected")
	}
}

func TestTransferSignalsAndFailureReasons(t *testing.T) {
	for _, tc := range []struct {
		raw          string
		valid, empty bool
	}{
		{`{"candidate":""}`, true, true},
		{`{"candidate":"   "}`, true, true},
		{`{"candidate":"candidate:broken"}`, true, false},
		{`{"candidate":"candidate:1 1 udp 1 fixture.local 5000 typ host"}`, true, false},
		{`{"candidate":"candidate:1 1 udp 1 127.0.0.1 5000 typ relay"}`, true, false},
		{`{"candidate":null}`, false, false},
		{`{"other":"x"}`, false, false},
	} {
		s := protocol.Signal{Type: "ice_candidate", Candidate: json.RawMessage(tc.raw)}
		if ok := validSignal(&s, "offer"); ok != tc.valid || ok && emptyICECandidate(&s) != tc.empty {
			t.Fatalf("signal %s: %t", tc.raw, ok)
		}
	}
	for _, reason := range []string{"", "invalid\nreason", "nul\x00reason", "tab\treason"} {
		if got := transferReasons[transferCode(reason)].zh; got != protocol.TransferFailure {
			t.Fatalf("bad reason preserved: %q", got)
		}
	}
	if got := transferReasons[transferCode(strings.Repeat("中文", 200))].zh; len(got) > 512 || !utf8.ValidString(got) {
		t.Fatalf("reason length=%d", len(got))
	}
	if got := transferReasons[transferCode(protocol.TransferPermissionFailure)].zh; got != protocol.TransferPermissionFailure {
		t.Fatal(got)
	}
	// No database is needed to expire or report a transfer in isolated unit tests.
	now := time.Now()
	t1 := transferEntry{Transfer: protocol.Transfer{ID: id(), Status: "connecting"}, UserID: "user", TargetNodeID: "node", CreatedAt: now, UpdatedAt: now}
	t2 := t1
	t2.ID = id()
	t3 := t1
	t3.ID = id()
	a := &app{transferEntries: map[string]transferEntry{t1.ID: t1, t2.ID: t2, t3.ID: t3}}
	a.cleanTransfers(now.Add(44 * time.Second))
	if !a.transferEntries[t1.ID].active() {
		t.Fatal("transfer expired early")
	}
	a.failNodeTransfers("user", "node")
	if a.transferEntries[t1.ID].Status != "failed" {
		t.Fatal("disconnect did not fail")
	}
	a.transferEntries[t2.ID] = t2
	a.cleanTransfers(now.Add(45 * time.Second))
	if a.transferEntries[t2.ID].Status != "failed" {
		t.Fatal("timeout did not fail")
	}
	a.transferEntries[t3.ID] = t3
	a.nodeTransferMessage(context.Background(), "user", "node", protocol.Message{Type: "transfer_status", Transfer: &protocol.Transfer{ID: t3.ID, Status: "failed"}, Error: protocol.TransferPermissionFailure})
	if a.transferEntries[t3.ID].ErrorMessage != protocol.TransferPermissionFailure {
		t.Fatal("local failure reason lost")
	}
}
