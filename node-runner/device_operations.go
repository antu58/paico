package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/filerecv"
	"github.com/antu58/paico/packages/githubtool"
	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
	pty "github.com/aymanbagabas/go-pty"
	"github.com/pion/webrtc/v4"
)

// Overridden only by the isolated relay receiver test process.
var transferICEPolicy = webrtc.ICETransportPolicyAll

func deviceConfig(c *config) error {
	if c.DeviceType == "" {
		c.DeviceType = "server"
	}
	if c.DeviceType != "server" && c.DeviceType != "desktop" {
		return errors.New("node-runner device_type must be server or desktop")
	}
	if dir := os.Getenv("SKIFF_RECEIVED_DIR"); dir != "" {
		c.ReceivedDir = dir
	}
	if c.ReceivedDir == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		c.ReceivedDir = filepath.Join(home, "Downloads")
	}
	if !filepath.IsAbs(c.ReceivedDir) || filepath.Clean(c.ReceivedDir) != c.ReceivedDir {
		return errors.New("received_dir must be an absolute clean path")
	}
	if addr := os.Getenv("SKIFF_VNC_ADDR"); addr != "" {
		c.VNCAddr = addr
	}
	if c.VNCAddr == "" {
		c.VNCAddr = "127.0.0.1:5900"
	}
	host, port, err := net.SplitHostPort(c.VNCAddr)
	if err != nil {
		return errors.New("invalid VNC address")
	}
	if strings.EqualFold(host, "localhost") {
		host = "127.0.0.1"
		c.VNCAddr = net.JoinHostPort(host, port)
	}
	p, err := strconv.Atoi(port)
	ip := net.ParseIP(host)
	if err != nil || p < 1 || p > 65535 || ip == nil || !ip.IsLoopback() {
		return errors.New("VNC address must use a loopback IP and valid port")
	}
	if value := os.Getenv("SKIFF_ENABLE_REMOTE_DESKTOP"); value != "" {
		c.EnableRemoteDesktop, err = strconv.ParseBool(value)
		if err != nil {
			return errors.New("invalid SKIFF_ENABLE_REMOTE_DESKTOP")
		}
	}
	if value := os.Getenv("SKIFF_ENABLE_TERMINAL"); value != "" {
		enabled, err := strconv.ParseBool(value)
		if err != nil {
			return errors.New("invalid SKIFF_ENABLE_TERMINAL")
		}
		c.DisableTerminal = !enabled
	}
	return nil
}

func (c config) capabilities() *protocol.DeviceCapabilities {
	return &protocol.DeviceCapabilities{
		DeviceType: c.DeviceType, SupportsAgents: true,
		SupportsFileTransfer: true, SupportsTerminal: !c.DisableTerminal,
		SupportsRemoteDesktop: c.EnableRemoteDesktop, MCPCapabilities: json.RawMessage("[]"),
	}
}

type localSession struct {
	kind   string
	cancel context.CancelFunc
	input  chan protocol.Message
}

type incomingTransfer struct {
	signals chan protocol.Signal
	cancel  context.CancelFunc
	done    chan struct{}
}

type deviceOperations struct {
	admission       sync.Mutex
	draining        bool
	updateDrain     bool
	seatReservation string
	kernel          *host.Kernel
	output          io.Writer
	resources       resourceReceivers
	ctx             context.Context
	conn            *connection
	workers         *connection
	config          config
	mu              sync.Mutex
	sessions        map[string]*localSession
	transfers       map[string]*incomingTransfer
	wg              sync.WaitGroup
	telemetry       *nodeTelemetry
	github          *githubtool.Session
	codexBusy       bool
	progressReaders chan struct{}
	probeReaders    chan struct{}
}

func newDeviceOperations(ctx context.Context, c config, conn *connection) *deviceOperations {
	if c.discovery == nil {
		c.discovery = &agentDiscovery{box: c.toolbox}
	}
	return &deviceOperations{
		ctx: ctx, conn: conn, workers: conn, output: os.Stdout,
		config:          c,
		progressReaders: make(chan struct{}, 16),
		probeReaders:    make(chan struct{}, 4),
		sessions:        map[string]*localSession{}, transfers: map[string]*incomingTransfer{},
	}
}

func (d *deviceOperations) health(drain bool) desktopHealth {
	d.admission.Lock()
	defer d.admission.Unlock()
	d.updateDrain = d.updateDrain || drain
	d.draining = d.updateDrain || d.seatReservation != ""
	d.conn.SetDraining(d.draining)
	h := desktopHealth{Draining: d.draining, Workers: d.conn.ActiveWorkerIDs()}
	if d.kernel != nil {
		h.Turns = d.kernel.ActiveTurns(d.updateDrain)
	}
	d.mu.Lock()
	h.Transfers = len(d.transfers)
	h.Busy = len(d.sessions) != 0 || d.github != nil && d.github.Busy() || d.codexBusy
	d.mu.Unlock()
	d.resources.Lock()
	h.Transfers += len(d.resources.active)
	d.resources.Unlock()
	h.Busy = h.Busy || h.Transfers != 0 || h.Turns != 0 || !d.conn.Idle(nil) || len(d.probeReaders) > 0
	if b := d.config.toolbox; b != nil {
		b.mu.Lock()
		defer b.mu.Unlock()
		for _, op := range b.operations {
			if op.cancel != nil {
				h.Busy = true
				break
			}
		}
	}
	return h
}

func (d *deviceOperations) handle(m protocol.Message) bool {
	d.admission.Lock()
	defer d.admission.Unlock()
	switch m.Type {
	case protocol.ResourceRequest:
		if validID.MatchString(m.RequestID) && m.Resource != nil {
			if d.draining && m.Resource.Op == "begin" {
				_ = d.conn.Send(protocol.Message{Type: protocol.ResourceResult, RequestID: m.RequestID, Error: "BUSY"})
				return true
			}
			d.handleResource(m)
		}
	case protocol.ToolLoginStart, protocol.ToolLoginStatus, protocol.ToolLoginCancel, protocol.ToolLogout, protocol.ToolManage:
		if validID.MatchString(m.RequestID) && m.Tool == "github" {
			if d.github == nil {
				d.github = &githubtool.Session{
					Context: d.ctx, Group: &d.wg, StateDir: d.config.StateDir,
					Device: d.config.discovery, Catalog: &d.config.discovery.tools,
					Send: d.conn.Send, Heartbeat: d.conn.heartbeat,
				}
			}
			d.github.Handle(m)
		}
	case protocol.ManageCLI:
		if validID.MatchString(m.RequestID) {
			d.manageCLI(m)
		}
	case protocol.ProbeAgentsRequest:
		if validID.MatchString(m.RequestID) {
			d.handleProbeAgents(m)
		}
	case protocol.WorkerProgressRead:
		if validID.MatchString(m.RequestID) && validID.MatchString(m.WorkerID) {
			// The socket reader never waits for a snapshot or socket write.
			select {
			case d.progressReaders <- struct{}{}:
				d.wg.Go(func() {
					defer func() { <-d.progressReaders }()
					snapshot := d.workers.liveProgress.snapshot(m.WorkerID)
					if d.ctx.Err() == nil {
						_ = d.conn.Send(protocol.Message{Type: protocol.WorkerProgressResult, RequestID: m.RequestID, WorkerID: m.WorkerID, LiveProgress: &snapshot})
					}
				})
			default: // Bounded concurrent reads; the server can fall back.
			}
		}
	case protocol.CodexResetCreditsRead, protocol.CodexResetCreditsConsume:
		if validID.MatchString(m.RequestID) {
			d.handleCodexResetCredits(m)
		}
	case "transfer_signal":
		if m.Transfer != nil && m.Signal != nil {
			d.mu.Lock()
			queue := d.transfers[m.Transfer.ID]
			d.mu.Unlock()
			if queue != nil {
				select {
				case queue.signals <- *m.Signal:
				default:
				}
			} else if m.Signal.Type == "offer" && filerecv.Valid(*m.Transfer) {
				d.startTransfer(*m.Transfer, *m.Signal)
			}
		}
	case "terminal_open", "desktop_open":
		if validID.MatchString(m.SessionID) {
			d.startSession(strings.TrimSuffix(m.Type, "_open"), m)
		}
	case "terminal_input", "terminal_resize", "terminal_close", "desktop_input", "desktop_close":
		d.mu.Lock()
		s := d.sessions[m.SessionID]
		d.mu.Unlock()
		if s != nil && strings.HasPrefix(m.Type, s.kind+"_") {
			if m.Type == s.kind+"_close" {
				s.cancel()
			} else {
				select {
				case s.input <- m:
				default:
					s.cancel()
				}
			}
		}
	default:
		return false
	}
	return true
}

const remoteAgentProbeTimeout = 12 * time.Second

func (d *deviceOperations) handleProbeAgents(request protocol.Message) {
	response := protocol.Message{Type: protocol.ProbeAgentsResult, RequestID: request.RequestID}
	select {
	case d.probeReaders <- struct{}{}:
		d.wg.Go(func() {
			defer func() { <-d.probeReaders }()
			ctx, cancel := context.WithTimeout(d.ctx, remoteAgentProbeTimeout)
			defer cancel()
			var cache *agyModelsCache
			if d.telemetry != nil {
				cache = &d.telemetry.agyModels
				// Bypass the periodic model TTL for explicit rescans.
				cache.invalidate()
			}
			if b := d.config.toolbox; b != nil {
				b.mu.Lock()
				clear(b.checked)
				b.mu.Unlock()
			}
			response.Tools = d.config.discovery.scanTools(ctx, false)
			var entry *protocol.ModelRegistration
			if len(request.Payload) > 0 && (json.Unmarshal(request.Payload, &entry) != nil || entry == nil) {
				response.Error = protocol.AgentProbeUnavailable
				_ = d.conn.Send(response)
				return
			}
			response.DetectedEngines, response.AgentProbes = scanAgentModels(ctx, d.config, false, cache, entry)
			if response.AgentProbes == nil {
				response.Error = protocol.AgentProbeUnavailable
			}
			if d.ctx.Err() != nil {
				return
			}
			if ctx.Err() != nil {
				response.Error = protocol.AgentProbeTimeout
				response.DetectedEngines, response.AgentProbes = nil, nil
			}
			if response.Error == "" {
				_ = d.conn.SendLatest(response, d.config.discovery.applyLatest)
			} else {
				_ = d.conn.Send(response)
			}
		})
	default:
		response.Error = protocol.AgentProbeBusy
		_ = d.conn.Send(response)
	}
}

func (d *deviceOperations) handleCodexResetCredits(m protocol.Message) {
	response := protocol.Message{Type: protocol.CodexResetCreditsResult, RequestID: m.RequestID}
	d.mu.Lock()
	if d.codexBusy {
		d.mu.Unlock()
		response.Error = "CODEX_RESET_BUSY"
		_ = d.conn.Send(response)
		return
	}
	d.codexBusy = true
	d.mu.Unlock()
	d.wg.Go(func() {
		defer func() { d.mu.Lock(); d.codexBusy = false; d.mu.Unlock() }()
		var request *protocol.CodexResetCreditRequest
		if m.Type == protocol.CodexResetCreditsConsume {
			request = m.ResetCreditRequest
			if request == nil || request.IdempotencyKey == "" || len(request.IdempotencyKey) > 128 || request.CreditID != nil && len(*request.CreditID) > 512 {
				response.Error = "CODEX_RESET_UNAVAILABLE"
				_ = d.conn.Send(response)
				return
			}
		}
		result, err := codexResetCredits(d.ctx, d.config, request)
		if err != nil {
			response.Error = errCodexResetUnavailable.Error()
			if errors.Is(err, errCodexResetTimeout) {
				response.Error = errCodexResetTimeout.Error()
			}
		} else {
			response.ResetCreditResult = result
		}
		if d.telemetry != nil {
			_ = d.telemetry.publishCodexResult(d.conn, response)
		} else {
			_ = d.conn.Send(response)
		}
	})
}

func (d *deviceOperations) startTransfer(t protocol.Transfer, offer protocol.Signal) {
	d.mu.Lock()
	if d.draining || len(d.transfers) >= 2 {
		d.mu.Unlock()
		_ = d.conn.Send(protocol.Message{Type: "transfer_status", Transfer: &protocol.Transfer{ID: t.ID, Status: "failed"}, Error: protocol.TransferBusy})
		return
	}
	ctx, cancel := context.WithCancel(d.ctx)
	queue := &incomingTransfer{make(chan protocol.Signal, 128), cancel, make(chan struct{})}
	d.transfers[t.ID] = queue
	d.mu.Unlock()
	d.wg.Go(func() {
		defer close(queue.done)
		defer cancel()
		defer func() { d.mu.Lock(); delete(d.transfers, t.ID); d.mu.Unlock() }()
		notify := func(state, path, reason string) {
			raw, _ := json.Marshal(map[string]any{"id": t.ID, "file_name": t.FileName, "file_size": t.FileSize, "sha256": t.SHA256, "source_node_id": t.SourceNodeID, "source_name": t.SourceName, "status": state, "saved_path": path, "error_message": reason})
			fmt.Fprintf(d.output, "SKIFF_TRANSFER_EVENT %s\n", raw)
		}
		send := func(m protocol.Message) error {
			err := d.conn.Send(m)
			if err == nil && m.Type == "transfer_status" && m.Transfer.Status == "completed" {
				notify("completed", m.Transfer.SavedPath, "")
			}
			return err
		}
		if err := filerecv.ReceiveP2P(ctx, t, offer, queue.signals, send, d.config.receiveFile, transferICEPolicy); err != nil {
			log.Printf("file transfer %s interrupted: %v", t.ID, err)
			reason := filerecv.FailureReason(err)
			notify("failed", "", reason)
			if d.ctx.Err() == nil {
				_ = d.conn.Send(protocol.Message{Type: "transfer_status", Transfer: &protocol.Transfer{ID: t.ID, Status: "failed"}, Error: reason})
			}
		}
	})
}

func (d *deviceOperations) startSession(kind string, m protocol.Message) {
	c := d.config
	closeMessage := func(message string) {
		_ = d.conn.Send(protocol.Message{Type: kind + "_close", SessionID: m.SessionID, Error: message})
	}
	if d.draining {
		closeMessage("Device updating, retry later")
		return
	}
	if (kind == "terminal" && c.DisableTerminal) || (kind == "desktop" && !c.EnableRemoteDesktop) {
		closeMessage("Device capability disabled locally")
		return
	}
	ctx, cancel := context.WithCancel(d.ctx)
	s := &localSession{kind: kind, cancel: cancel, input: make(chan protocol.Message, 64)}
	d.mu.Lock()
	if _, exists := d.sessions[m.SessionID]; exists || len(d.sessions) >= 4 {
		d.mu.Unlock()
		cancel()
		closeMessage("Device session limit reached")
		return
	}
	d.sessions[m.SessionID] = s
	d.mu.Unlock()
	d.wg.Go(func() {
		defer func() {
			cancel()
			d.mu.Lock()
			delete(d.sessions, m.SessionID)
			d.mu.Unlock()
		}()
		output := func(data []byte) error {
			return d.conn.Send(protocol.Message{Type: kind + "_output", SessionID: m.SessionID, Data: data})
		}
		var err error
		if kind == "terminal" {
			if m.Tool == "" {
				err = runTerminal(ctx, s.input, m.Rows, m.Cols, output)
			} else {
				err = d.loginCLI(ctx, s.input, m, output)
			}
		} else {
			err = runDesktop(ctx, c.VNCAddr, s.input, output)
		}
		message := ""
		if err != nil && (ctx.Err() == nil || kind == "terminal" && m.Tool != "") {
			message = err.Error()
		}
		closeMessage(message)
	})
}

func terminalEnvironment() []string {
	env := []string{"TERM=xterm-256color"}
	for _, key := range []string{"PATH", "HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "TMP", "TEMP", "LANG", "LC_ALL", "SystemRoot", "ComSpec", "USERPROFILE", "HOMEDRIVE", "HOMEPATH"} {
		if value, ok := os.LookupEnv(key); ok {
			env = append(env, key+"="+value)
		}
	}
	return env
}

func runTerminal(parent context.Context, input <-chan protocol.Message, rows, cols uint16, output func([]byte) error) error {
	shell := os.Getenv("SHELL")
	args := []string{"-i"}
	if runtime.GOOS == "windows" {
		shell, args = os.Getenv("ComSpec"), nil
	}
	if shell == "" {
		if runtime.GOOS == "windows" {
			shell = "cmd.exe"
		} else {
			shell = "/bin/sh"
		}
	}
	executable, err := exec.LookPath(shell)
	if err != nil {
		return errors.New("local user shell unavailable")
	}
	home, _ := os.UserHomeDir()
	err = runPTY(parent, input, rows, cols, output, executable, home, args, terminalEnvironment())
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return nil
	}
	return err
}

func (d *deviceOperations) loginCLI(ctx context.Context, input <-chan protocol.Message, m protocol.Message, output func([]byte) error) error {
	if d.config.toolbox == nil || !protocol.ManagedCLI(m.Tool) {
		return errors.New("login_unavailable")
	}
	e, release, ok := d.config.toolbox.acquire(m.Tool)
	if !ok {
		return errors.New("login_unavailable")
	}
	defer release()
	if m.Tool == "pi-agent" {
		d.config.toolbox.pi.invalidate("", "")
	}
	err := d.runLogin(ctx, input, m, e, output)
	if m.Tool == "codex" && d.telemetry != nil {
		d.telemetry.codexChanged(true)
	}
	if d.ctx.Err() != nil {
		return d.ctx.Err()
	}
	reportAgentProbesWithCache(d.ctx, d.config, false, d.config.agyModels)
	var samples *nodeTelemetry
	if m.Tool == "codex" {
		samples = d.telemetry
	}
	probes, sendErr := d.conn.sendHeartbeat(protocol.Message{}, samples)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if sendErr != nil || probes == nil {
		return errors.New("login status unavailable")
	}
	return loginResult(m.Tool, *probes, err)
}

func loginResult(tool string, probes []protocol.AgentProbeStatus, exit error) error {
	for _, p := range probes {
		if p.Engine == tool && (p.Status == "ready" || p.Status == "update_available") {
			return nil
		}
	}
	if exit != nil {
		return exit
	}
	return errors.New("login not confirmed")
}

func runPTY(parent context.Context, input <-chan protocol.Message, rows, cols uint16, output func([]byte) error, executable, dir string, args, env []string) error {
	term, err := pty.New()
	if err != nil {
		return err
	}
	var closeOnce sync.Once
	closePTY := func() { closeOnce.Do(func() { _ = term.Close() }) }
	defer closePTY()
	if rows == 0 || cols == 0 {
		rows, cols = 24, 80
	}
	if err = term.Resize(int(cols), int(rows)); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	cmd := term.CommandContext(ctx, executable, args...)
	cmd.Env = env
	cmd.Dir = dir
	if err = cmd.Start(); err != nil {
		return err
	}
	// The shell owns the slave descriptor now. Closing our copy lets shell exit
	// propagate to the reader without waiting for another network frame.
	if unix, ok := term.(pty.UnixPty); ok {
		_ = unix.Slave().Close()
	}
	processDone := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(processDone)
		// A descendant may keep the slave open. Allow buffered output to drain.
		select {
		case <-ctx.Done():
		case <-time.After(time.Second):
			closePTY()
		}
	}()
	stop := context.AfterFunc(ctx, closePTY)
	defer stop()
	inputDone := make(chan struct{})
	go func() {
		defer close(inputDone)
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-input:
				switch m.Type {
				case "terminal_input":
					if _, err := term.Write(m.Data); err != nil {
						cancel()
						return
					}
				case "terminal_resize":
					if m.Cols > 0 && m.Rows > 0 {
						_ = term.Resize(int(m.Cols), int(m.Rows))
					}
				}
			}
		}
	}()
	defer func() {
		cancel()
		closePTY()
		<-inputDone
		<-processDone
	}()
	buffer := make([]byte, 32<<10)
	for {
		n, err := term.Read(buffer)
		if n > 0 {
			if err := output(buffer[:n]); err != nil {
				return err
			}
		}
		if err != nil {
			// EOF/EIO can precede Wait. Do not cancel a child that is still exiting.
			select {
			case <-processDone:
				return waitErr
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

func runDesktop(parent context.Context, address string, input <-chan protocol.Message, output func([]byte) error) error {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	dialer := net.Dialer{Timeout: 5 * time.Second}
	conn, err := dialer.DialContext(ctx, "tcp", address)
	if err != nil {
		return errors.New("VNC unavailable. Enable Screen Sharing in macOS System Settings or start the local VNC server.")
	}
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-input:
				_ = conn.SetWriteDeadline(time.Now().Add(10 * time.Second))
				if _, err := conn.Write(m.Data); err != nil {
					conn.Close()
					return
				}
			}
		}
	}()
	defer func() {
		cancel()
		conn.Close()
		<-done
	}()
	buffer := make([]byte, 32<<10)
	for {
		n, err := conn.Read(buffer)
		if n > 0 {
			if err := output(buffer[:n]); err != nil {
				return err
			}
		}
		if err != nil {
			if ctx.Err() != nil || errors.Is(err, io.EOF) {
				return nil
			}
			return err
		}
	}
}
