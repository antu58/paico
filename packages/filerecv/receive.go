// Package filerecv receives and verifies files beneath a host-authorized destination.
package filerecv

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	stdhash "hash"
	"log"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/pion/ice/v4"
	"github.com/pion/webrtc/v4"
)

const transferChunk = protocol.ResourceChunk

var validID = regexp.MustCompile("^[a-f0-9]{32}$")
var validHash = regexp.MustCompile("^[a-f0-9]{64}$")

type fileReceiveError struct {
	reason string
	cause  error
}

func (e *fileReceiveError) Error() string { return e.reason }
func (e *fileReceiveError) Unwrap() error { return e.cause }
func receiveDiskError(err error) error {
	reason := protocol.TransferFilesystemFailure
	switch {
	case os.IsPermission(err), errors.Is(err, syscall.EPERM), errors.Is(err, syscall.EACCES):
		reason = protocol.TransferPermissionFailure
	case errors.Is(err, syscall.ENOSPC), errors.Is(err, syscall.EDQUOT):
		reason = protocol.TransferStorageFull
	}
	return &fileReceiveError{reason, err}
}

func FailureReason(err error) string {
	var local *fileReceiveError
	if errors.As(err, &local) {
		return local.reason
	}
	return protocol.TransferFailure
}

func Valid(t protocol.Transfer) bool {
	return validID.MatchString(t.ID) && validHash.MatchString(t.SHA256) && t.FileSize >= 0 && t.FileName != "" && t.FileName != "." && t.FileName != ".." && len(t.FileName) <= 255 && !strings.ContainsAny(t.FileName, "/\\\x00\r\n")
}

type Receiver struct {
	done     chan struct{}
	root     *os.Root
	file     *os.File
	path     string
	transfer protocol.Transfer
	digest   stdhash.Hash
	written  int64
}

// A unique temporary file is created in the configured destination filesystem.
// The verified result is published atomically with a non-overwriting hard link.
func New(dir string, t protocol.Transfer) (*Receiver, error) {
	if !Valid(t) {
		return nil, errors.New("invalid transfer metadata")
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, receiveDiskError(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return nil, receiveDiskError(err)
	}
	return openReceiver(root, t)
}

// Open takes ownership of a destination root already authorized by the caller.
func Open(root *os.Root, t protocol.Transfer) (*Receiver, error) {
	if !Valid(t) {
		root.Close()
		return nil, errors.New("invalid transfer metadata")
	}
	return openReceiver(root, t)
}

func openReceiver(root *os.Root, t protocol.Transfer) (*Receiver, error) {
	path := ".skiff-" + t.ID + ".part"
	f, err := root.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		root.Close()
		return nil, receiveDiskError(err)
	}
	return &Receiver{done: make(chan struct{}), root: root, file: f, path: path, transfer: t, digest: sha256.New()}, nil
}

func (r *Receiver) Done() <-chan struct{} { return r.done }
func (r *Receiver) Written() int64        { return r.written }
func (r *Receiver) ID() string            { return r.transfer.ID }
func (r *Receiver) Size() int64           { return r.transfer.FileSize }
func (r *Receiver) Matches(t protocol.Transfer) bool {
	prior := r.transfer
	return prior.ID == t.ID && prior.ChatSessionID == t.ChatSessionID && prior.ChatBotID == t.ChatBotID &&
		prior.ChatCacheID == t.ChatCacheID && prior.FileName == t.FileName &&
		prior.SHA256 == t.SHA256 && prior.FileSize == t.FileSize
}

func (r *Receiver) Close() {
	if r.root == nil {
		return
	}
	close(r.done)
	_ = r.file.Close()
	_ = r.root.Remove(r.path)
	_ = r.root.Close()
	r.root = nil
}
func (r *Receiver) WriteChunk(data []byte) error {
	if len(data) == 0 || len(data) > transferChunk || int64(len(data)) > r.transfer.FileSize-r.written {
		return &fileReceiveError{reason: protocol.TransferDataFailure}
	}
	n, err := r.file.Write(data)
	if err != nil {
		return receiveDiskError(err)
	}
	if n != len(data) {
		return receiveDiskError(errors.New("short file write"))
	}
	r.digest.Write(data)
	r.written += int64(n)
	return nil
}
func (r *Receiver) Publish(rename bool) (string, error) {
	if r.written != r.transfer.FileSize || hex.EncodeToString(r.digest.Sum(nil)) != r.transfer.SHA256 {
		return "", &fileReceiveError{reason: protocol.TransferChecksumFailure}
	}
	if err := r.file.Sync(); err != nil {
		return "", receiveDiskError(err)
	}
	if err := r.file.Close(); err != nil {
		return "", receiveDiskError(err)
	}
	ext := filepath.Ext(r.transfer.FileName)
	base := strings.TrimSuffix(r.transfer.FileName, ext)
	for suffix := 0; suffix < 10000; suffix++ {
		name := r.transfer.FileName
		if suffix > 0 {
			name = fmt.Sprintf("%s (%d)%s", base, suffix, ext)
		}
		err := r.root.Link(r.path, name)
		if rename && errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", receiveDiskError(err)
		}
		return filepath.Join(r.root.Name(), name), nil
	}
	return "", &fileReceiveError{reason: protocol.TransferFilenameFailure}
}

func transferICEServers(servers []protocol.ICEServer) []webrtc.ICEServer {
	if servers == nil {
		return stunServers()
	}
	config := make([]webrtc.ICEServer, 0, len(servers))
	for _, s := range servers {
		config = append(config, webrtc.ICEServer{URLs: s.URLs, Username: s.Username, Credential: s.Credential, CredentialType: webrtc.ICECredentialTypePassword})
	}
	return config
}

func stunServers() []webrtc.ICEServer {
	urls := protocol.DefaultSTUN
	if v, ok := os.LookupEnv("SKIFF_STUN_URLS"); ok {
		urls = nil
		for _, u := range strings.Split(v, ",") {
			if strings.HasPrefix(strings.TrimSpace(u), "stun:") {
				urls = append(urls, strings.TrimSpace(u))
			}
		}
	}
	if len(urls) == 0 {
		return nil
	}
	return []webrtc.ICEServer{{URLs: urls}}
}

type transferControl struct {
	Type      string `json:"type"`
	FileName  string `json:"file_name,omitempty"`
	FileSize  int64  `json:"file_size,omitempty"`
	SHA256    string `json:"sha256,omitempty"`
	SavedPath string `json:"saved_path,omitempty"`
	Error     string `json:"error,omitempty"`
}
type channelEvent struct {
	dc   *webrtc.DataChannel
	msg  *webrtc.DataChannelMessage
	open bool
}

// Safari and other browsers may send an end-of-gathering sentinel or
// optional candidate extensions that Pion does not support.
func addRemoteICECandidate(pc *webrtc.PeerConnection, transferID string, raw json.RawMessage) error {
	var c webrtc.ICECandidateInit
	if err := json.Unmarshal(raw, &c); err != nil {
		return err
	}
	if strings.TrimSpace(c.Candidate) == "" {
		return nil
	}
	if err := pc.AddICECandidate(c); err != nil {
		log.Printf("ignore remote ICE candidate for transfer %s: %v", transferID, err)
	}
	return nil
}

// ReceiveP2P owns a single ordered data channel. The host authorizes the destination.
func ReceiveP2P(ctx context.Context, t protocol.Transfer, offer protocol.Signal, signals <-chan protocol.Signal, send func(protocol.Message) error, open func(protocol.Transfer) (*Receiver, error), policy webrtc.ICETransportPolicy) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	settings := webrtc.SettingEngine{}
	settings.SetIncludeLoopbackCandidate(true)
	settings.SetICEMulticastDNSMode(ice.MulticastDNSModeQueryOnly)
	pc, err := webrtc.NewAPI(webrtc.WithSettingEngine(settings)).NewPeerConnection(webrtc.Configuration{ICEServers: transferICEServers(t.ICEServers), ICETransportPolicy: policy})
	if err != nil {
		return err
	}
	defer func() { cancel(); pc.Close() }()
	emit := func(s protocol.Signal) error {
		return send(protocol.Message{Type: "transfer_signal", Transfer: &protocol.Transfer{ID: t.ID}, Signal: &s})
	}
	status := func(state, path string) error {
		return send(protocol.Message{Type: "transfer_status", Transfer: &protocol.Transfer{ID: t.ID, Status: state, SavedPath: path}})
	}
	broken := make(chan struct{}, 1)
	fail := func() {
		select {
		case broken <- struct{}{}:
		default:
		}
	}
	pc.OnConnectionStateChange(func(state webrtc.PeerConnectionState) {
		if state == webrtc.PeerConnectionStateFailed || state == webrtc.PeerConnectionStateClosed {
			fail()
		}
	})
	pc.OnICEConnectionStateChange(func(state webrtc.ICEConnectionState) {
		if state == webrtc.ICEConnectionStateFailed || state == webrtc.ICEConnectionStateClosed {
			fail()
		}
	})
	pc.OnICECandidate(func(c *webrtc.ICECandidate) {
		if c == nil || ctx.Err() != nil {
			return
		}
		raw, e := json.Marshal(c.ToJSON())
		if e != nil || emit(protocol.Signal{Type: "ice_candidate", Candidate: raw}) != nil {
			fail()
		}
	})
	events := make(chan channelEvent, 16)
	publish := func(e channelEvent) {
		select {
		case events <- e:
		case <-ctx.Done():
		}
	}
	pc.OnDataChannel(func(dc *webrtc.DataChannel) {
		if dc.Label() != "skiff-file" || !dc.Ordered() || dc.MaxRetransmits() != nil || dc.MaxPacketLifeTime() != nil {
			_ = dc.Close()
			fail()
			return
		}
		dc.OnOpen(func() { publish(channelEvent{dc: dc, open: true}) })
		dc.OnClose(fail)
		dc.OnError(func(error) { fail() })
		dc.OnMessage(func(m webrtc.DataChannelMessage) { publish(channelEvent{dc: dc, msg: &m}) })
	})
	if offer.Type != "offer" {
		return errors.New(protocol.TransferFailure)
	}
	if err = pc.SetRemoteDescription(webrtc.SessionDescription{Type: webrtc.SDPTypeOffer, SDP: offer.SDP}); err != nil {
		return err
	}
	answer, err := pc.CreateAnswer(nil)
	if err != nil {
		return err
	}
	if err = pc.SetLocalDescription(answer); err != nil {
		return err
	}
	if err = emit(protocol.Signal{Type: "answer", SDP: answer.SDP}); err != nil {
		return err
	}
	timer := time.NewTimer(25 * time.Second)
	defer timer.Stop()
	progressTicker := time.NewTicker(250 * time.Millisecond)
	defer progressTicker.Stop()
	var receiver *Receiver
	defer func() {
		if receiver != nil {
			receiver.Close()
		}
	}()
	var channel *webrtc.DataChannel
	var lastProgress time.Time
	var lastWritten int64 = -1
	reportProgress := func() error {
		written := receiver.written
		if written == lastWritten {
			return nil
		}
		if err := send(protocol.Message{Type: "transfer_status", Transfer: &protocol.Transfer{ID: t.ID, Status: "transferring", BytesTransferred: &written}}); err != nil {
			return err
		}
		lastWritten, lastProgress = written, time.Now()
		return nil
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
			return errors.New(protocol.TransferFailure)
		case <-broken:
			return errors.New(protocol.TransferFailure)
		case <-progressTicker.C:
			// Flush a pending small write even if the next chunk is delayed.
			if receiver != nil && receiver.written > lastWritten {
				if err = reportProgress(); err != nil {
					return err
				}
			}
		case s := <-signals:
			if s.Type == "cancel" {
				return errors.New(protocol.TransferFailure)
			}
			if s.Type != "ice_candidate" {
				return errors.New("invalid WebRTC signal")
			}
			if err := addRemoteICECandidate(pc, t.ID, s.Candidate); err != nil {
				return err
			}
		case e := <-events:
			if e.open {
				if channel != nil {
					return errors.New("multiple data channels")
				}
				channel = e.dc
				if err = status("transferring", ""); err != nil {
					return err
				}
				timer.Reset(60 * time.Second)
				continue
			}
			if e.dc != channel || e.msg == nil {
				return errors.New("invalid data channel")
			}
			timer.Reset(60 * time.Second)
			msg := e.msg
			if !msg.IsString {
				if receiver == nil {
					return &fileReceiveError{reason: protocol.TransferDataFailure}
				}
				if err = receiver.WriteChunk(msg.Data); err != nil {
					return err
				}
				if time.Since(lastProgress) >= 250*time.Millisecond || receiver.written-lastWritten >= 256<<10 {
					if err = reportProgress(); err != nil {
						return err
					}
				}
				continue
			}
			var control transferControl
			if len(msg.Data) > 4096 || json.Unmarshal(msg.Data, &control) != nil {
				return errors.New("invalid transfer control")
			}
			switch control.Type {
			case "metadata":
				if receiver != nil || control.FileName != t.FileName || control.FileSize != t.FileSize || control.SHA256 != t.SHA256 {
					return &fileReceiveError{reason: protocol.TransferDataFailure}
				}
				receiver, err = open(t)
				if err != nil {
					return err
				}
			case "end":
				if receiver == nil {
					return &fileReceiveError{reason: protocol.TransferDataFailure}
				}
				if err = reportProgress(); err != nil {
					return err
				}
				path, err := receiver.Publish(t.ChatSessionID == "")
				if err != nil {
					return err
				}
				if err = status("completed", path); err != nil {
					return err
				}
				raw, _ := json.Marshal(transferControl{Type: "completed", SavedPath: path})
				// Ensure the peer receives the acknowledgement before the DTLS connection closes.
				if err = channel.SendText(string(raw)); err != nil {
					return nil // verified file and server completion already reported
				}
				select {
				case <-ctx.Done():
				case <-broken:
				case <-time.After(2 * time.Second):
				}
				return nil
			default:
				return errors.New("invalid transfer control")
			}
		}
	}
}
