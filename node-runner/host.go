package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func (c config) checkRuntime(ctx context.Context) bool {
	if c.shared != nil || c.toolbox == nil || !filepath.IsAbs(c.HostNode) || !filepath.IsAbs(c.HostModule) || filepath.Base(c.HostModule) != "host.mjs" {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.HostNode, c.HostModule, "--check")
	cmd.Env = localProcessEnv(safeEnv())
	configureProcess(cmd)
	return cmd.Run() == nil
}

// Chat admission is independent of the download target. Codex and Gemini
// require reviewed native-tool denial behavior, not just flag recognition.
func restrictedChat(name, version string) bool {
	switch name {
	case "claude", "pi-agent":
		return stableVersion.MatchString(version) && !older(version, managedTools[name].minimum)
	case "codex":
		return version == "0.179.0"
	case "gemini":
		return version == "0.74.1"
	}
	return false
}

func (e engine) supportsChat(ctx context.Context, version string) bool {
	if !restrictedChat(e.managed, version) {
		return false
	}
	if e.managed != "pi-agent" {
		return true
	}
	// Match option declarations only, not examples or similarly named flags.
	guard := append(piFlags, "--offline", "--no-session", "--no-tools")
	help, err := managedCommand(ctx, e, append([]string{"--help"}, guard...)...)
	if err != nil {
		return false
	}
	flags := make(map[string]bool)
	for line := range strings.SplitSeq(help, "\n") {
		if fields := strings.Fields(line); len(fields) > 0 {
			flags[strings.TrimSuffix(fields[0], ",")] = true
		}
	}
	for _, flag := range append(guard, "--mode", "--print") {
		if !flags[flag] {
			return false
		}
	}
	return true
}

func (c config) chatReady(e protocol.TurnEngine) bool {
	var m protocol.Message
	c.discovery.applyLatest(&m)
	if m.AgentProbes == nil {
		return false
	}
	for _, p := range *m.AgentProbes {
		if (e.Engine != "" && e.Engine != p.Engine) || !restrictedChat(p.Engine, p.Version) || !p.Managed || !p.SupportsChat || !p.Runnable || !p.Available || !p.Found || (p.Engine == "gemini" && e.Thinking != "") {
			continue
		}
		if e.Model == "" && e.Thinking == "" {
			return true
		}
		for _, model := range p.Models {
			if model.ID == e.Model && (e.Thinking == "" || slices.Contains(model.SupportedThinkingLevels, e.Thinking)) {
				return true
			}
		}
	}
	return false
}

func (c config) runChat(ctx context.Context, d protocol.TurnStartPayload, page string, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, []host.Change, error) {
	if d.Engine == "" || !c.chatReady(d.TurnEngine) {
		return "", nil, os.ErrPermission
	}
	e, release, ok := c.toolbox.acquire(d.Engine)
	if !ok {
		return "", nil, os.ErrNotExist
	}
	defer release()
	// Updates can replace the active slot between probe and reservation.
	if !e.supportsChat(ctx, managedVersion(ctx, e)) {
		return "", nil, os.ErrPermission
	}
	dir, err := os.MkdirTemp(c.StateDir, ".pai-")
	if err != nil {
		return "", nil, err
	}
	defer os.RemoveAll(dir)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.HostNode, c.HostModule)
	cmd.Env = managedEnv(e)
	cmd.Dir = dir
	configureProcess(cmd)
	in, err := cmd.StdinPipe()
	if err != nil {
		return "", nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", nil, err
	}
	if err = cmd.Start(); err != nil {
		return "", nil, err
	}
	defer func() { in.Close(); cancel(); cmd.Wait() }()
	enc := json.NewEncoder(in)
	if err = enc.Encode(map[string]any{"executable": e.Executable, "script": e.script, "turn": d, "memory": page}); err != nil {
		return "", nil, err
	}
	scan := bufio.NewScanner(out)
	scan.Buffer(nil, protocol.MaxHostFrameBytes)
	for scan.Scan() {
		var v struct {
			protocol.ToolCallPayload
			Type, Text string
			Changes    []host.Change
		}
		if json.Unmarshal(scan.Bytes(), &v) != nil {
			break
		}
		switch v.Type {
		case "stream":
			stream(v.Text)
		case "tool":
			r, err := tool(v.ToolCallPayload)
			if err != nil {
				return "", nil, err
			}
			if err = enc.Encode(r); err != nil {
				return "", nil, err
			}
		case "finish":
			return v.Text, v.Changes, nil
		default:
			return "", nil, os.ErrInvalid
		}
	}
	return "", nil, errors.New("host runtime stopped")
}

// Runs on the local controlling terminal only. Never forward login I/O over WS.
func (c config) localCLI(ctx context.Context, action, name, token string) error {
	if c.DeviceType != "server" || !protocol.ManagedCLI(name) {
		return os.ErrInvalid
	}
	switch action {
	case "install", "update":
		return c.toolbox.install(ctx, name, action, func(int64, int64) {})
	case "enable":
		if token == "" {
			return os.ErrPermission
		}
		body, _ := json.Marshal(map[string]any{"engine": name, "enabled": true})
		req, err := http.NewRequestWithContext(ctx, "POST", c.Server+"/api/v1/nodes/"+c.NodeID+"/agents", strings.NewReader(string(body)))
		if err != nil {
			return err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Authorization", "Bearer "+token)
		client := http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			return err
		}
		resp.Body.Close()
		if resp.StatusCode != 200 && resp.StatusCode != 201 {
			return fmt.Errorf("enable Agent: HTTP %d", resp.StatusCode)
		}
		return nil
	case "probe":
		p := c.toolbox.probe(ctx, name, false, nil)
		p.SupportsChat = c.HostModule != "" && p.SupportsChat
		return json.NewEncoder(os.Stdout).Encode(p)
	case "login":
		e, release, ok := c.toolbox.acquire(name)
		if !ok {
			return os.ErrNotExist
		}
		defer release()
		args := managedTools[name].login
		cmd := exec.CommandContext(ctx, e.Executable, e.commandArgs(args)...)
		cmd.Dir = progressFirst(e.home, managedHome())
		cmd.Env = append(managedEnv(e), "NO_BROWSER=true")
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	return fmt.Errorf("unsupported local action")
}
