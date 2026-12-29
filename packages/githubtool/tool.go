// Package githubtool implements the GitHub device flow. Hosts own installation and process policy.
package githubtool

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

type CLI struct {
	Path       string
	Manageable bool
	Configure  func(*exec.Cmd)
}

// A device decides which installation is visible and how it can be changed.
type Device interface {
	GitHubCLI() CLI
	DiscoverGitHub(context.Context, bool) protocol.DeviceTool
	SetGitHub(context.Context, bool) error
}

const ghBrowserFlow = "https://github.com/login/oauth/authorize?"

var (
	ghVersion = regexp.MustCompile(`gh version (\d+\.\d+\.\d+)\b`)
	ghAccount = regexp.MustCompile(`Logged in to github\.com (?:account|as) ([^\s]+)`)
	ghCode    = regexp.MustCompile(`one-time code:\s*([A-Z0-9]{4}-[A-Z0-9]{4})\s`)
	ghURL     = regexp.MustCompile(`(?:^|\s)https://github\.com/login/device(?:\s|$)`)
)

// Never forward token overrides, debug flags, injected git config, command
// strings or browser preferences from the process running the node.
func (cli CLI) Command(ctx context.Context, exe string, args ...string) *exec.Cmd {
	cmd := host.BackgroundCommand(ctx, exe, args...)
	cli.Configure(cmd)
	cmd.WaitDelay = time.Second
	for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA", "SystemRoot", "PATH", "TMP", "TEMP", "TMPDIR", "XDG_CONFIG_HOME", "XDG_RUNTIME_DIR", "DBUS_SESSION_BUS_ADDRESS", "GH_CONFIG_DIR", "GIT_CONFIG_GLOBAL"} {
		if v, ok := os.LookupEnv(key); ok {
			cmd.Env = append(cmd.Env, key+"="+v)
		}
	}
	cmd.Env = append(cmd.Env, "NO_COLOR=1", "GH_HOST=github.com", "GH_NO_UPDATE_NOTIFIER=1", "GH_PROMPT_DISABLED=1", "GH_BROWSER=false", "GIT_TERMINAL_PROMPT=0")
	return cmd
}

type toolOutput struct {
	window  string
	receive func(string)
}

func (o *toolOutput) Write(p []byte) (int, error) {
	if n := 16384 - len(o.window); n > 0 {
		o.window += string(p[:min(n, len(p))])
		if o.receive != nil {
			o.receive(o.window)
		}
	}
	return len(p), nil
}
func (cli CLI) read(ctx context.Context, exe string, args ...string) (string, bool) {
	var out toolOutput
	cmd := cli.Command(ctx, exe, args...)
	cmd.Stdout = &out
	// Legacy gh writes its masked status to stderr. The --jq projection is
	// stdout-only; discard all other diagnostics.
	if len(args) >= 4 && args[1] == "status" && len(args) <= 5 {
		cmd.Stderr = &out
	}
	if cmd.Run() != nil {
		return "", false
	}
	return strings.TrimSpace(out.window), true
}

// Never inspect hosts.yml, the keychain, SSH files or credentials. Prefer
// gh's active account; Git's public name alone cannot establish a login.
func (cli CLI) Scan(ctx context.Context, localOnly bool) protocol.DeviceTool {
	tool := protocol.DeviceTool{ID: "github", Manageable: cli.Manageable}
	gh, err := exec.LookPath(cli.Path)
	if err != nil || !filepath.IsAbs(gh) {
		return tool
	}
	tool.Installed = true
	if localOnly {
		return tool
	}
	if version, ok := cli.read(ctx, gh, "--version"); ok {
		if m := ghVersion.FindStringSubmatch(version); m != nil {
			tool.Version = m[1]
		}
	}
	args := []string{"auth", "status", "--hostname", "github.com"}
	if ghAtLeast(tool.Version, 81) {
		args = append(args, "--active", "--json", "hosts", "--jq", `.hosts["github.com"][] | select(.active and .state == "success") | .login`)
	}
	if ghAtLeast(tool.Version, 60) && len(args) == 4 {
		args = append(args, "--active")
	}
	status, ok := cli.read(ctx, gh, args...)
	if !ok || status == "" {
		return tool
	}
	label, source := status, "gh"
	if m := ghAccount.FindStringSubmatch(status); m != nil {
		label = m[1]
	} else if !ghAtLeast(tool.Version, 81) || !protocol.ValidGitHubAccount(label) {
		// Only accept an explicit success marker from old gh versions.
		if !strings.Contains(status, "Logged in to github.com") {
			return tool
		}
		label, _ = cli.read(ctx, "git", "config", "--global", "--get", "user.name")
		source = "git"
	}
	if protocol.ValidGitHubAccount(label) {
		tool.LoggedIn, tool.AccountLabel, tool.AccountSource = true, label, source
	}
	return tool
}

// Older distributions lack the JSON formatter and --active; their status
// output masks the credential by default. Never request --show-token.
func ghAtLeast(version string, minMinor int) bool {
	var major, minor int
	_, _ = fmt.Sscanf(version, "%d.%d.", &major, &minor)
	return major > 2 || major == 2 && minor >= minMinor
}

// A slow probe cannot overwrite a newer explicit scan or publish a stale login.
type Catalog struct {
	mu             sync.Mutex
	tools          []protocol.DeviceTool
	status         string
	seq, published uint64
}

func (d *Catalog) Latest() []protocol.DeviceTool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.tools
}

func (d *Catalog) Scan(ctx context.Context, device Device, localOnly bool) []protocol.DeviceTool {
	d.mu.Lock()
	d.seq++
	seq := d.seq
	d.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	t := device.DiscoverGitHub(ctx, localOnly)
	d.mu.Lock()
	defer d.mu.Unlock()
	if seq > d.published && ctx.Err() == nil {
		d.published = seq
		if d.status != "" {
			t.Status = d.status
			t.Installed = false
		}
		d.tools = protocol.PublicTools([]protocol.DeviceTool{t}, true)
	}
	return d.tools
}

// Only one pending process per WS generation. Terminal replies never retain
// challenge data. Canceling the connection also kills the process group.
type Session struct {
	Context         context.Context
	Group           *sync.WaitGroup
	StateDir        string
	Device          Device
	Catalog         *Catalog
	Send, Heartbeat func(protocol.Message) error

	mu      sync.Mutex
	busy    bool
	current *challenge
}

func (d *Session) Busy() bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.busy
}

type challenge struct {
	view   protocol.DeviceToolLogin
	cancel context.CancelFunc
}

func (d *Session) Handle(request protocol.Message) {
	reply := protocol.Message{Type: protocol.ToolResult, RequestID: request.RequestID, Tool: "github"}
	d.mu.Lock()
	s := d.current
	switch request.Type {
	case protocol.ToolLoginStart, protocol.ToolLogout, protocol.ToolManage:
		if request.Type == protocol.ToolLoginStart && s != nil && s.view.Status == "pending" && time.Now().Before(s.view.ExpiresAt) {
			break
		}
		if d.busy {
			reply.Error = "busy"
			break
		}
		d.busy = true
		d.current = nil
		if request.Type != protocol.ToolLoginStart {
			d.mu.Unlock()
			d.Group.Go(func() { d.changeGithub(request.Status, request.Type, reply) })
			return
		}
		expires := time.Now().Add(5 * time.Minute)
		ctx, cancel := context.WithDeadline(d.Context, expires)
		var nonce [16]byte
		_, _ = rand.Read(nonce[:])
		s = &challenge{view: protocol.DeviceToolLogin{SessionID: hex.EncodeToString(nonce[:]), Tool: "github", Status: "pending", Flow: "device_code", ExpiresAt: expires}, cancel: cancel}
		d.current = s
		d.Group.Go(func() { d.loginGithub(ctx, s) })
	case protocol.ToolLoginStatus, protocol.ToolLoginCancel:
		if s == nil || s.view.SessionID != request.SessionID || time.Now().After(s.view.ExpiresAt.Add(time.Minute)) {
			reply.Error = "not_found"
			break
		}
		if request.Type == protocol.ToolLoginCancel && s.view.Status == "pending" {
			s.cancel()
			s.view.Status = "canceled"
			s.view.UserCode, s.view.AuthURL = "", ""
		}
	default:
		reply.Error = "unsupported"
	}
	if reply.Error == "" {
		view := s.view
		reply.ToolLogin = &view
	}
	d.mu.Unlock()
	_ = d.Send(reply)
}

// Only a bounded, public category may cross the device boundary.
func githubLoginFailure(output string) string {
	s := strings.ToLower(output)
	switch {
	case strings.Contains(s, "rate limit"), strings.Contains(s, "too many requests"), strings.Contains(s, "http 429"), strings.Contains(s, "slow_down"):
		return protocol.ToolRateLimit
	case strings.Contains(s, "access_denied"), strings.Contains(s, "access denied"), strings.Contains(s, "bad credentials"), strings.Contains(s, "http 401"), strings.Contains(s, "http 403"):
		return protocol.ToolAuth
	case strings.Contains(s, ghBrowserFlow):
		return protocol.ToolNoCode
	case strings.Contains(s, "error connecting"), strings.Contains(s, "forbidden"), strings.Contains(s, "dial tcp"), strings.Contains(s, "proxyconnect"), strings.Contains(s, "timeout"), strings.Contains(s, "tls handshake"), strings.Contains(s, "connection reset"):
		return protocol.ToolNetwork
	}
	return protocol.ToolLoginFailed
}

func (d *Session) loginGithub(ctx context.Context, s *challenge) {
	defer s.cancel()
	status, failure := "failed", protocol.ToolLoginFailed
	var tools []protocol.DeviceTool
	defer func() {
		d.mu.Lock()
		d.busy = false
		if s.view.Status == "pending" {
			if ctx.Err() == context.DeadlineExceeded {
				status = "expired"
			}
			s.view.Status = status
			if status == "failed" {
				s.view.ErrorCode = failure
			}
			s.view.UserCode, s.view.AuthURL = "", ""
			if status == "completed" {
				s.view.Tools = tools
			}
		}
		d.mu.Unlock()
		if tools != nil && d.Context.Err() == nil {
			_ = d.Heartbeat(protocol.Message{Tools: tools})
		}
	}()
	// Refuse a stale start rather than replacing an existing local session.
	prior := d.Catalog.Scan(ctx, d.Device, false)
	if len(prior) == 0 || !prior[0].Installed || prior[0].LoggedIn {
		return
	}
	cli := d.Device.GitHubCLI()
	cmd := cli.Command(ctx, cli.Path, "auth", "login", "--hostname", "github.com", "--git-protocol", "https", "--web")
	out := &toolOutput{receive: func(window string) {
		// Older gh falls back to a localhost callback when device codes are unavailable.
		if strings.Contains(window, ghBrowserFlow) {
			s.cancel()
			return
		}
		if code := ghCode.FindStringSubmatch(window); code != nil && ghURL.MatchString(window) {
			d.mu.Lock()
			defer d.mu.Unlock()
			if s.view.Status == "pending" && ctx.Err() == nil {
				s.view.AuthURL, s.view.UserCode = protocol.GitHubDeviceURL, code[1]
			}
		}
	}}
	cmd.Stderr, cmd.Stdout = out, out
	if cmd.Run() != nil {
		failure = githubLoginFailure(out.window)
		return
	}
	d.mu.Lock()
	authorized := s.view.UserCode != ""
	d.mu.Unlock()
	if !authorized || ctx.Err() != nil {
		return
	}
	tools = d.Catalog.Scan(ctx, d.Device, false)
	if len(tools) == 0 || !tools[0].LoggedIn {
		failure = protocol.ToolAuth
		return
	}
	if d.gitIdentity(ctx, tools[0].AccountLabel) {
		status = "completed"
	}
}

// Fill only missing identity fields, and isolate those defaults in a single
// removable include. Never overwrite or export an existing global identity.
func (d *Session) gitIdentity(ctx context.Context, label string) bool {
	path := filepath.Join(d.StateDir, "github-identity.gitconfig")
	if !filepath.IsAbs(path) || !protocol.ValidGitHubAccount(label) {
		return false
	}
	// setup-git can otherwise replace a pre-existing credential helper.
	// Build the entire managed include privately before publishing it.
	file, err := os.CreateTemp(d.StateDir, ".github-git-*")
	if err != nil {
		return false
	}
	tmp := file.Name()
	defer os.Remove(tmp)
	if file.Close() != nil {
		return false
	}
	cli := d.Device.GitHubCLI()
	setup := cli.Command(ctx, cli.Path, "auth", "setup-git", "--hostname", "github.com")
	setup.Env = append(setup.Env, "GIT_CONFIG_GLOBAL="+tmp)
	if setup.Run() != nil {
		return false
	}
	for _, field := range []struct{ k, v string }{{"name", label}, {"email", label + "@users.noreply.github.com"}} {
		key := "user." + field.k
		check := cli.Command(ctx, "git", "config", "--global", "--includes", "--get", key)
		if check.Run() == nil {
			continue
		}
		if check.ProcessState == nil || check.ProcessState.ExitCode() != 1 || cli.Command(ctx, "git", "config", "--file", tmp, key, field.v).Run() != nil {
			return false
		}
	}
	if os.Rename(tmp, path) != nil {
		return false
	}
	if cli.Command(ctx, "git", "config", "--global", "--fixed-value", "--replace-all", "include.path", filepath.ToSlash(path), filepath.ToSlash(path)).Run() != nil {
		_ = os.Remove(path)
		return false
	}
	return true
}

func Logout(ctx context.Context, device Device) error {
	tool := device.DiscoverGitHub(ctx, false)
	if !tool.LoggedIn {
		return nil
	}
	args := []string{"auth", "logout", "--hostname", "github.com"}
	if tool.AccountSource == "gh" && ghAtLeast(tool.Version, 40) {
		args = append(args, "--user", tool.AccountLabel)
	}
	cli := device.GitHubCLI()
	return cli.Command(ctx, cli.Path, args...).Run()
}

func (d *Session) changeGithub(action, frame string, reply protocol.Message) {
	catalog := d.Catalog
	defer func() {
		d.mu.Lock()
		d.busy = false
		d.mu.Unlock()
	}()
	if frame == protocol.ToolManage {
		if !d.Device.GitHubCLI().Manageable || (action != "install" && action != "uninstall") {
			reply.Error = "unsupported"
			_ = d.Send(reply)
			return
		}
		if action == "install" {
			// Acknowledge before downloading. Only lifecycle transitions, never
			// byte counts, participate in the device snapshot.
			catalog.mu.Lock()
			catalog.status = "installing"
			catalog.mu.Unlock()
			reply.Tools = catalog.Scan(d.Context, d.Device, true)
			_ = d.Send(reply)
			_ = d.Heartbeat(protocol.Message{Tools: reply.Tools})
			ctx, cancel := context.WithTimeout(d.Context, 20*time.Minute)
			defer cancel()
			err := d.Device.SetGitHub(ctx, true)
			catalog.mu.Lock()
			catalog.status = ""
			if err != nil {
				catalog.status = "install_failed"
			}
			catalog.mu.Unlock()
			tools := catalog.Scan(d.Context, d.Device, false)
			_ = d.Heartbeat(protocol.Message{Tools: tools})
			return
		}
	}
	ctx, cancel := context.WithTimeout(d.Context, 15*time.Second)
	defer cancel()
	var err error
	if frame == protocol.ToolLogout {
		err = Logout(ctx, d.Device)
	} else {
		err = d.Device.SetGitHub(ctx, false)
		if err == nil {
			catalog.mu.Lock()
			catalog.status = ""
			catalog.mu.Unlock()
		}
	}
	if err != nil {
		reply.Error = "unavailable"
		if err.Error() == "busy" {
			reply.Error = "busy"
		}
	} else if path := filepath.Join(d.StateDir, "github-identity.gitconfig"); filepath.IsAbs(path) {
		if os.Remove(path) == nil {
			_ = d.Device.GitHubCLI().Command(ctx, "git", "config", "--global", "--fixed-value", "--unset-all", "include.path", filepath.ToSlash(path)).Run()
		}
	}
	reply.Tools = catalog.Scan(ctx, d.Device, false)
	if d.Context.Err() == nil {
		_ = d.Heartbeat(protocol.Message{Tools: reply.Tools})
		_ = d.Send(reply)
	}
}
