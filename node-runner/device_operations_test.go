package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

func TestTerminalPTYAndCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	input := make(chan protocol.Message, 2)
	output := make(chan string, 32)
	done := make(chan error, 1)
	go func() {
		done <- runTerminal(ctx, input, 24, 80, func(data []byte) error {
			select {
			case output <- string(data):
			case <-ctx.Done():
				return ctx.Err()
			}
			return nil
		})
	}()
	input <- protocol.Message{Type: "terminal_resize", Rows: 30, Cols: 100}
	input <- protocol.Message{Type: "terminal_input", Data: []byte("echo SKIFF_PTY_TEST\r")}
	var accumulated string
	for !strings.Contains(accumulated, "\r\nSKIFF_PTY_TEST\r\n") {
		select {
		case data := <-output:
			accumulated += data
		case err := <-done:
			t.Fatalf("terminal closed before command output: %v", err)
		case <-ctx.Done():
			t.Fatal("terminal output timed out")
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal process did not clean up")
	}
}

func TestReceivePreservesExistingFile(t *testing.T) {
	received := t.TempDir()
	payload := []byte("file contents")
	transfer := protocol.Transfer{ID: strings.Repeat("a", 32), FileName: "fixture.bin", FileSize: int64(len(payload)), SHA256: hash(payload)}
	if err := os.WriteFile(filepath.Join(received, transfer.FileName), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := newFileReceiver(received, transfer)
	if err != nil {
		t.Fatal(err)
	}
	defer r.close()
	if err = r.write(payload); err != nil {
		t.Fatal(err)
	}
	path, err := r.finish()
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil || string(got) != string(payload) {
		t.Fatalf("received %q %v", got, err)
	}
	if path != filepath.Join(received, "fixture (1).bin") {
		t.Fatalf("unexpected collision path: %s", path)
	}
	old, err := os.ReadFile(filepath.Join(received, transfer.FileName))
	if err != nil || string(old) != "existing" {
		t.Fatal("existing overwritten")
	}
}

func TestReceiveDirectoryErrors(t *testing.T) {
	dir := t.TempDir()
	transfer := protocol.Transfer{ID: strings.Repeat("b", 32), FileName: "fixture", SHA256: hash([]byte("x")), FileSize: 1}
	if err := os.Chmod(dir, 0500); err != nil {
		t.Fatal(err)
	}
	defer os.Chmod(dir, 0700)
	r, err := newFileReceiver(dir, transfer)
	if r != nil {
		r.close()
	}
	if os.Geteuid() != 0 && (err == nil || transferFailureReason(err) != protocol.TransferPermissionFailure) {
		t.Fatalf("unwritable directory: %v", err)
	}
	for _, tc := range []struct {
		err    error
		reason string
	}{
		{syscall.EPERM, protocol.TransferPermissionFailure},
		{syscall.EACCES, protocol.TransferPermissionFailure},
		{syscall.ENOSPC, protocol.TransferStorageFull},
		{syscall.EDQUOT, protocol.TransferStorageFull},
		{syscall.EIO, protocol.TransferFilesystemFailure},
	} {
		err := receiveDiskError(&os.PathError{Op: "write", Path: dir, Err: tc.err})
		if transferFailureReason(err) != tc.reason || !errors.Is(err, tc.err) {
			t.Fatalf("wrong error %v", err)
		}
	}
	if transferFailureReason(errors.New("ICE failed")) != protocol.TransferFailure {
		t.Fatal("not a network failure")
	}
}

func TestRemoteICECandidateTolerance(t *testing.T) {
	t.Setenv("SKIFF_STUN_URLS", "")
	sender, err := webrtc.NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer sender.Close()
	if _, err := sender.CreateDataChannel("skiff-file", nil); err != nil {
		t.Fatal(err)
	}
	offer, err := sender.CreateOffer(nil)
	if err != nil {
		t.Fatal(err)
	}
	settings := webrtc.SettingEngine{}
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeQueryOnly)
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{})
	if err != nil {
		t.Fatal(err)
	}
	defer pc.Close()
	if err := pc.SetRemoteDescription(offer); err != nil {
		t.Fatal(err)
	}
	for _, candidate := range []string{"", "  ", "candidate:broken", "candidate:1 1 udp 2122260223 fixture-mdns.local 50000 typ host", "candidate:2 1 udp 2122260223 127.0.0.1 50001 typ host"} {
		raw, _ := json.Marshal(webrtc.ICECandidateInit{Candidate: candidate})
		if err := addRemoteICECandidate(pc, "fixture", raw); err != nil {
			t.Fatalf("candidate %q interrupted: %v", candidate, err)
		}
	}
	raw, _ := json.Marshal(webrtc.ICECandidateInit{Candidate: "candidate:3 1 udp 1 127.0.0.1 50002 typ relay"})
	if err := addRemoteICECandidate(pc, "fixture", raw); err != nil {
		t.Fatal("relay rejected")
	}
}

func TestSTUNConfigurationOverride(t *testing.T) {
	if !slices.Equal(protocol.DefaultSTUN, []string{"stun:stun.miwifi.com:3478", "stun:stun.cloudflare.com:3478"}) {
		t.Fatal(protocol.DefaultSTUN)
	}
	t.Setenv("SKIFF_STUN_URLS", " stun:fixture.local:3478,turn:ignored,invalid")
	servers := stunServers()
	if len(servers) != 1 || !slices.Equal(servers[0].URLs, []string{"stun:fixture.local:3478"}) {
		t.Fatalf("override: %+v", servers)
	}
	t.Setenv("SKIFF_STUN_URLS", "")
	if got := stunServers(); len(got) != 0 {
		t.Fatalf("empty override: %+v", got)
	}
}

func TestLoginPTYExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	for _, code := range []string{"0", "7"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := runPTY(ctx, nil, 24, 80, func([]byte) error { return nil }, "/bin/sh", t.TempDir(), []string{"-c", "exit " + code}, []string{"PATH=/usr/bin:/bin"})
		cancel()
		if (err == nil) != (code == "0") {
			t.Errorf("exit %s: %v", code, err)
		}
	}
}

func TestLoginProbeOutcome(t *testing.T) {
	for _, tc := range []struct {
		engine, status string
		exit           error
		success        bool
	}{
		{"codex", "ready", nil, true}, {"codex", "update_available", errors.New("late exit"), true},
		{"codex", "needs_login", nil, false}, {"codex", "needs_login", errors.New("exit"), false}, {"other", "ready", nil, false},
	} {
		if (loginResult("codex", []protocol.AgentProbeStatus{{Engine: tc.engine, Status: tc.status}}, tc.exit) == nil) != tc.success {
			t.Error(tc.status)
		}
	}
}
