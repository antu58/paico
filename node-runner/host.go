package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

// A reconnect is not a new installation. Never cache login or model state
// here: only the bundled binaries, checked serially by the connection loop.
type runtimeProbe struct {
	node, module os.FileInfo
	ready        bool
	web          *host.WebTools
	retry        time.Time
}

func (p *runtimeProbe) prepare(ctx context.Context, c *config) bool {
	node, _ := os.Stat(c.HostNode)
	module, _ := os.Stat(c.HostModule)
	if !sameFile(node, p.node) || !sameFile(module, p.module) || (!p.ready || p.web == nil) && !time.Now().Before(p.retry) {
		*p = runtimeProbe{node: node, module: module, ready: c.checkRuntime(ctx)}
		if p.ready {
			p.web = c.openPiWeb(ctx)
		}
		if ctx.Err() == nil {
			p.retry = time.Now().Add(time.Minute)
		}
	}
	if !p.ready {
		// A configured path alone must not advertise a usable chat adapter.
		c.HostModule = ""
		return false
	}
	c.web = p.web
	return true
}

func (c config) checkRuntime(ctx context.Context) bool {
	if c.toolbox == nil || !filepath.IsAbs(c.HostNode) || !filepath.IsAbs(c.HostModule) || filepath.Base(c.HostModule) != "host.mjs" {
		return false
	}
	timeout := 3 * time.Second
	if runtime.GOOS == "windows" {
		// Match the first-launch budget for newly extracted managed binaries.
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, c.HostNode, c.HostModule, "--check")
	cmd.Env = localProcessEnv(safeEnv())
	configureProcess(cmd)
	return cmd.Run() == nil
}

// Chat floors are independent of Worker compatibility. Agy's terminal
// sandbox does not deny native file reads, so it has no chat adapter.
var chatRequirements = map[string]struct {
	minimum string
	options []string
}{
	"codex":    {"0.179.0", strings.Fields("--json --ignore-user-config --ignore-rules --strict-config --ephemeral --skip-git-repo-check --sandbox --config --disable --web-search --image")},
	"gemini":   {"0.74.1", strings.Fields("--skip-trust --admin-policy --output-format --prompt")},
	"claude":   {managedTools["claude"].minimum, strings.Fields("--print --output-format --verbose --include-partial-messages --tools --disable-slash-commands --permission-mode --strict-mcp-config --mcp-config --setting-sources --no-session-persistence --input-format")},
	"pi-agent": {managedTools["pi-agent"].minimum, append(piFlags, "--offline", "--no-session", "--no-tools", "--mode", "--print", "--extension", "--tools")},
}

func restrictedChat(name, version string) bool {
	req, ok := chatRequirements[name]
	return ok && stableVersion.MatchString(version) && !older(version, req.minimum)
}

// Only option declarations count, not examples, wrapped descriptions or
// similarly named switches. CLIs print either "-p, --print" or "--print, -p".
var chatOption = regexp.MustCompile(`(?m)^[ \t]{0,8}(?:-[a-zA-Z], +)?(--[a-zA-Z0-9-]+)(?:[, \t\r]|$)`)

// Only native, single-file managed adapters use this cache. Authentication,
// provider, model and execution permission are checked outside it.
type chatProbe struct {
	sync.Mutex
	path, version string
	file          os.FileInfo
}

func sameFile(a, b os.FileInfo) bool {
	return a == nil && b == nil || a != nil && b != nil && os.SameFile(a, b) && a.Mode() == b.Mode() && a.Size() == b.Size() && a.ModTime().Equal(b.ModTime())
}
func (b *toolbox) probeChat(ctx context.Context, e engine) (string, bool, error) {
	var p *chatProbe
	switch e.managed {
	case "pi-agent":
		p = &b.piProbe
	case "codex":
		p = &b.codexProbe
	default:
		version, err := checkManagedVersion(ctx, e)
		return version, err == nil && e.supportsChat(ctx, version), err
	}
	p.Lock()
	defer p.Unlock()
	file, err := os.Lstat(e.Executable)
	if err != nil || !file.Mode().IsRegular() || !filepath.IsAbs(e.Executable) || e.script != "" {
		return "", false, checkFailure("self_test_missing")
	}
	if p.path == e.Executable && sameFile(file, p.file) {
		return p.version, true, nil
	}
	if p.file != nil && e.managed == "pi-agent" {
		b.pi.invalidate("", "")
	}
	p.file = nil
	version, err := checkManagedVersion(ctx, e)
	if err != nil || !e.supportsChat(ctx, version) {
		return version, false, err
	}
	current, err := os.Lstat(e.Executable)
	if err != nil || !sameFile(file, current) {
		return "", false, checkFailure("self_test_mismatch")
	}
	p.path, p.version, p.file = e.Executable, version, file
	return version, true, nil
}

func (e engine) supportsChat(ctx context.Context, version string) bool {
	if !restrictedChat(e.managed, version) {
		return false
	}
	args := []string{"--help"}
	switch e.managed {
	case "codex":
		args = []string{"exec", "--help"}
	case "pi-agent":
		args = append(args, piFlags...)
		args = append(args, "--offline", "--no-session", "--no-tools")
	}
	// Help and feature discovery need neither credentials nor user settings.
	dir, err := os.MkdirTemp("", "paico-chat-probe-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(dir)
	probe := engine{Executable: e.Executable, script: e.script, home: dir}
	help, err := managedCommand(ctx, probe, args...)
	if err != nil {
		return false
	}
	declared := make(map[string]string)
	options := chatOption.FindAllStringSubmatchIndex(help, -1)
	for i, m := range options {
		end := len(help)
		if i+1 < len(options) {
			end = options[i+1][0]
		}
		declared[help[m[2]:m[3]]] = help[m[0]:end]
	}
	for _, option := range chatRequirements[e.managed].options {
		if declared[option] == "" {
			return false
		}
	}
	switch e.managed {
	case "codex":
		return strings.Contains(declared["--sandbox"], "read-only") && strings.Contains(declared["--web-search"], "disabled") && probe.codexChatFeatures(ctx)
	case "claude":
		return strings.Contains(declared["--permission-mode"], "dontAsk")
	}
	return true
}

var codexChatDisabled = strings.Fields("shell_tool shell_snapshot unified_exec view_image image_generation goals hooks plugins apps memories multi_agent multi_agent_v2 js_repl code_mode code_mode_only code_mode_host")

func (e engine) codexChatFeatures(ctx context.Context) bool {
	// exec --help alone cannot tell whether --disable still recognizes each
	// required feature. Inspect the effective set outside the user's config.
	args := []string{"features", "list"}
	for _, feature := range codexChatDisabled {
		args = append(args, "--disable", feature)
	}
	out, err := managedCommand(ctx, e, args...)
	if err != nil {
		return false
	}
	disabled := make(map[string]bool)
	for line := range strings.SplitSeq(out, "\n") {
		f := strings.Fields(line)
		if len(f) >= 3 {
			// unified_exec selects a backend even when the shell_tool gate
			// is shut. Require recognition and a disabled shell_tool.
			state := f[len(f)-1]
			disabled[f[0]] = state == "false" || f[0] == "unified_exec" && state == "true"
		}
	}
	for _, feature := range codexChatDisabled {
		if !disabled[feature] {
			return false
		}
	}
	return true
}

func (c config) chatReady(e protocol.TurnEngine) bool {
	return c.modelReady(e, true)
}

// A stale selection must not fall back to a different logged-in provider.
func (c config) workerModelReady(j protocol.Job) bool {
	return c.modelReady(protocol.TurnEngine{Engine: j.Engine, Provider: j.Provider, Model: j.Model, Thinking: j.Thinking, Speed: j.Speed}, false)
}

func (c config) modelReady(e protocol.TurnEngine, chat bool) bool {
	if c.discovery == nil {
		return false
	}
	var m protocol.Message
	c.discovery.applyLatest(&m)
	if m.AgentProbes == nil {
		return false
	}
	for _, p := range *m.AgentProbes {
		if (e.Engine != "" && e.Engine != p.Engine) || !p.Runnable || !p.Available || !p.Found {
			continue
		}
		if chat && (!restrictedChat(p.Engine, p.Version) || !p.Managed || !p.SupportsChat || p.Engine == "gemini" && e.Thinking != "") {
			continue
		}
		if e.Provider == "" && e.Model == "" && e.Thinking == "" && e.Speed == "" {
			return true
		}
		for _, model := range p.Models {
			if chat && !model.SupportsChat || !chat && !model.SupportsWorker {
				continue
			}
			if model.Matches(e.Provider, e.Model, e.Thinking, e.Speed) {
				return true
			}
		}
	}
	return false
}

func chatFailure(reason string) host.RuntimeFailure {
	return host.RuntimeFailure{Code: "CLI_INCOMPLETE", Stage: "runtime", Diagnostics: &protocol.CLIDiagnostics{Reason: reason}}
}

func (c config) runChat(ctx context.Context, d protocol.TurnStartPayload, page string, usage *protocol.TokenUsage, stream func(string), tool func(protocol.ToolCallPayload) (protocol.ToolResultPayload, error)) (string, error) {
	if d.Engine == "" || !c.chatReady(d.TurnEngine) {
		return "", host.RuntimeFailure{Code: protocol.CodeHostAgentUnavailable, Stage: "setup"}
	}
	e, release, ok := c.toolbox.acquire(d.Engine)
	if !ok {
		return "", host.RuntimeFailure{Code: "CLI_NOT_FOUND", Stage: "setup"}
	}
	defer release()
	// Updates can replace the active slot between probe and reservation.
	_, ok, err := c.toolbox.probeChat(ctx, e)
	if err != nil || !ok || ctx.Err() != nil {
		return "", host.RuntimeFailure{Code: protocol.CodeHostAgentUnavailable, Stage: "setup"}
	}
	pool := &c.toolbox.pi
	proc, err := pool.take(c, e, d)
	if err != nil {
		return "", err
	}
	stop := context.AfterFunc(ctx, proc.cancel)
	success := false
	private := false
	defer func() { pool.put(proc, stop() && ctx.Err() == nil && success) }()
	if len(d.Resources) > 0 {
		clean, err := c.stageImages(proc.dir, d)
		if err != nil {
			return "当前引擎无法查看图片像素：附件校验失败。", nil
		}
		defer clean()
	}
	enc := json.NewEncoder(proc.in)
	frame := map[string]any{"executable": e.Executable, "script": e.script, "turn": d}
	if d.Origin == "memory_upkeep" {
		frame["memory"] = page
	}
	if d.Engine == "codex" && d.Provider != "" && d.Provider != "openai" {
		ch, valid := activeCodexChannel()
		if !valid || ch.ID != d.Provider || ch.URL == "" {
			return "", host.RuntimeFailure{Code: "HOST_MODEL_UNAVAILABLE", Stage: "setup"}
		}
		frame["codex"] = ch
	}
	if err = sendChatStartup(enc, frame); err != nil {
		if _, capacity := err.(host.RuntimeFailure); capacity {
			return "", err
		}
		return "", chatFailure("write_error")
	}
	for frame := range proc.frames {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		var v struct {
			protocol.ToolCallPayload
			host.RuntimeFailure
			Type, Text string
		}
		if json.Unmarshal(frame, &v) != nil {
			return "", chatFailure("invalid_frame")
		}
		if usage != nil && v.Usage != nil && v.Usage.Valid() {
			*usage = *v.Usage
		}
		switch v.Type {
		case "stream":
			if v.OperationID == "" {
				stream(v.Text)
			}
		case "discovery":
			host.ReportDiscovery(ctx, v.OperationID)
		case "tool":
			private = private || v.Tool == "save_secret"
			r, err := tool(v.ToolCallPayload)
			if err != nil {
				return "", err
			}
			if v.Tool == "read_context" && r.OK {
				r = c.sessionStore().ChatTextPage(d, r.Result)
			}
			if err = enc.Encode(r); err != nil {
				return "", chatFailure("write_error")
			}
		case "failure":
			return "", v.RuntimeFailure
		case "finish":
			success = !private && strings.TrimSpace(v.Text) != "" && len(v.Text) < protocol.MaxAnswerBytes
			return v.Text, nil
		default:
			return "", chatFailure("invalid_frame")
		}
	}
	switch proc.readErr {
	case nil:
		return "", chatFailure("early_eof")
	case bufio.ErrTooLong:
		return "", chatFailure("frame_too_large")
	default:
		return "", chatFailure("read_error")
	}
}

func sendChatStartup(enc *json.Encoder, frame any) error {
	raw, err := json.Marshal(frame)
	if err != nil {
		return err
	}
	if len(raw) > protocol.MaxContextBytes+(1<<20) {
		return host.RuntimeFailure{Code: protocol.CodeHostContextCapacity, Stage: "setup"}
	}
	if len(raw) <= protocol.MaxHostFrameBytes {
		return enc.Encode(json.RawMessage(raw))
	}
	for part := range protocol.ContextParts(raw) {
		if err := enc.Encode(part); err != nil {
			return err
		}
	}
	return nil
}

// Runs on the local controlling terminal only. Never forward login I/O over WS.
func (c config) localCLI(ctx context.Context, action, name, token string) error {
	if c.DeviceType != "server" || !protocol.ManagedCLI(name) {
		return os.ErrInvalid
	}
	if name == "pi-agent" && (action == "probe" || action == "login") {
		c.web = c.openPiWeb(ctx)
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
		p.PiWebAccess = p.SupportsChat && c.web != nil
		p.PopulateModels()
		return json.NewEncoder(os.Stdout).Encode(p)
	case "login":
		e, release, ok := c.toolbox.acquire(name)
		if !ok {
			return os.ErrNotExist
		}
		defer release()
		args := managedTools[name].login
		env := append(managedEnv(e), "NO_BROWSER=true")
		if name == "pi-agent" {
			args, env = c.piWeb(args, env)
		}
		cmd := exec.CommandContext(ctx, e.Executable, e.commandArgs(args)...)
		cmd.Dir = progressFirst(e.home, managedHome())
		cmd.Env = env
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	return fmt.Errorf("unsupported local action")
}
