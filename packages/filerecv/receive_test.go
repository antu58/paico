package filerecv

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

func TestReceivePreservesExistingFile(t *testing.T) {
	received := t.TempDir()
	payload := []byte("file contents")
	transfer := protocol.Transfer{ID: strings.Repeat("a", 32), FileName: "fixture.bin", FileSize: int64(len(payload)), SHA256: hash(payload)}
	if err := os.WriteFile(filepath.Join(received, transfer.FileName), []byte("existing"), 0600); err != nil {
		t.Fatal(err)
	}
	r, err := New(received, transfer)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err = r.WriteChunk(payload); err != nil {
		t.Fatal(err)
	}
	path, err := r.Publish(true)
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
	r, err := New(dir, transfer)
	if r != nil {
		r.Close()
	}
	if os.Geteuid() != 0 && (err == nil || FailureReason(err) != protocol.TransferPermissionFailure) {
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
		if FailureReason(err) != tc.reason || !errors.Is(err, tc.err) {
			t.Fatalf("wrong error %v", err)
		}
	}
	if FailureReason(errors.New("ICE failed")) != protocol.TransferFailure {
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

func TestTransferICEServers(t *testing.T) {
	t.Setenv("SKIFF_STUN_URLS", "stun:legacy.example.com")
	if got := transferICEServers(nil); len(got) != 1 || got[0].URLs[0] != "stun:legacy.example.com" {
		t.Fatal("legacy fallback missing")
	}
	if len(transferICEServers([]protocol.ICEServer{})) != 0 {
		t.Fatal("explicit host-only policy ignored")
	}
	urls := []string{"turns:turn.example.com:5349?transport=tcp", "turn:turn.example.com:3478?transport=tcp", "turn:turn.example.com:3478?transport=udp"}
	got := transferICEServers([]protocol.ICEServer{{URLs: urls, Username: "user", Credential: "fixture"}})
	if len(got) != 1 || len(got[0].URLs) != 3 || got[0].Username != "user" || got[0].Credential != "fixture" {
		t.Fatal("server ICE configuration not preserved")
	}
	pc, err := webrtc.NewPeerConnection(webrtc.Configuration{ICEServers: got})
	if err != nil {
		t.Fatal(err)
	}
	pc.Close()
}

func TestInvalidReceiver(t *testing.T) {
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	tr := protocol.Transfer{ID: strings.Repeat("b", 32), SHA256: hash(nil), FileName: "../x"}
	if _, err := Open(root, tr); err == nil {
		t.Fatal("accepted traversal")
	}
	if files, err := os.ReadDir(dir); err != nil || len(files) != 0 {
		t.Fatal("created staging file on invalid input")
	}
	tr.FileName = "x"
	r, err := New(dir, tr)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if !r.Matches(tr) {
		t.Fatal("wrong receipt")
	}
	tr.ChatSessionID = strings.Repeat("a", 32)
	if r.Matches(tr) {
		t.Fatal("session changed")
	}
}
