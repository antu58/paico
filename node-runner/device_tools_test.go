//go:build !windows

package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"github.com/antu58/paico/packages/protocol"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestGitHubDeviceFlow(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	t.Setenv("GH_TOKEN", "not-for-tool")
	t.Setenv("GH_CONFIG_DIR", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	if (&agentDiscovery{}).GitHubCLI().Scan(t.Context(), false).Installed {
		t.Fatal("unexpected gh")
	}
	t.Setenv("PATH", home+":/usr/bin:/bin")
	writeAgentFixture(t, home, "gh", `#!/bin/sh
set -eu
[ -z "${GH_TOKEN:-}" ] || exit 4
if [ -f "$HOME/disabled-check" ]; then touch "$HOME/probed"; exit 1; fi
case "$*" in
 --version) echo 'gh version 2.81.0';;
 'auth status --hostname github.com'*) test -f "$HOME/ready" && echo 'fixture-user';;
 'auth login --hostname github.com --git-protocol https --web')
   if [ -f "$HOME/failure" ]; then cat "$HOME/failure" >&2; exit 1; fi
   echo 'private-fixture-diagnostic' >&2
   echo 'First copy your one-time code: ABCD-1234' >&2
   echo 'Open this URL to continue in your web browser: https://github.com/login/device' >&2
   while [ ! -f "$HOME/ok" ]; do sleep .02; done
   touch "$HOME/ready";;
 'auth setup-git --hostname github.com') touch "$HOME/setup";;
 'auth logout --hostname github.com --user fixture-user') test ! -f "$HOME/personal" && rm "$HOME/ready";;
 *) exit 3;;
esac
`, 0700)
	writeAgentFixture(t, home, ".gitconfig", "[user]\nname = Preserve\n", 0600)
	ctx, cancel := context.WithCancel(t.Context())
	conn, frames := workerSocket(t)
	d := newDeviceOperations(ctx, config{StateDir: home, toolbox: newToolbox(home)}, conn)
	defer func() { cancel(); d.wg.Wait() }()
	if got := d.config.discovery.scanTools(ctx, false)[0]; got.Status != "logged_out" || !got.SupportsRemoteLogin {
		t.Fatal("git identity treated as login")
	}
	call := func(kind, id string) protocol.Message {
		t.Helper()
		rid := strings.Repeat("a", 32)
		d.handle(protocol.Message{Type: kind, RequestID: rid, SessionID: id, Tool: "github", Status: id})
		for {
			select {
			case m := <-frames:
				b, _ := json.Marshal(m)
				if strings.Contains(string(b), "private-fixture") || strings.Contains(string(b), "not-for-tool") {
					t.Fatal("diagnostic leaked")
				}
				if m.Type == "heartbeat" {
					if len(m.Tools) != 1 || strings.Contains(string(b), "ABCD-") {
						t.Fatal("unsafe snapshot")
					}
					continue
				}
				if m.RequestID != rid || m.Type != protocol.ToolResult {
					t.Fatal("unmatched reply")
				}
				return m
			case <-time.After(4 * time.Second):
				t.Fatal("no tool response")
			}
		}
	}
	start := func() string {
		t.Helper()
		m := call(protocol.ToolLoginStart, "")
		if m.ToolLogin == nil {
			t.Fatal("missing session")
		}
		sid := m.ToolLogin.SessionID
		for deadline := time.Now().Add(3 * time.Second); time.Now().Before(deadline); time.Sleep(15 * time.Millisecond) {
			s := call(protocol.ToolLoginStatus, sid).ToolLogin
			if s != nil && s.Status == "pending" && protocol.ValidToolChallenge(s.Tool, s.AuthURL, s.UserCode) {
				return sid
			}
		}
		t.Fatal("no challenge")
		return ""
	}
	for diagnostic, want := range map[string]string{
		"error connecting to github.com":                                 "DEVICE_TOOL_NETWORK",
		"proxyconnect tcp: connection refused":                           "DEVICE_TOOL_NETWORK",
		"HTTP 429: too many requests":                                    "DEVICE_TOOL_RATE_LIMIT",
		"HTTP 403: API rate limit exceeded":                              "DEVICE_TOOL_RATE_LIMIT",
		"access_denied":                                                  "DEVICE_TOOL_AUTH",
		"HTTP 401: Bad credentials":                                      "DEVICE_TOOL_AUTH",
		"https://github.com/login/oauth/authorize?state=private-fixture": "DEVICE_TOOL_NO_CODE",
		"unknown": "DEVICE_TOOL_LOGIN_FAILED",
	} {
		writeAgentFixture(t, home, "failure", diagnostic+" private-fixture", 0600)
		sid := call(protocol.ToolLoginStart, "").ToolLogin.SessionID
		d.wg.Wait()
		v := call(protocol.ToolLoginStatus, sid).ToolLogin
		if v.Status != "failed" || v.ErrorCode != want {
			t.Fatalf("missing %s for %s", want, diagnostic)
		}
	}
	if err := os.Remove(filepath.Join(home, "failure")); err != nil {
		t.Fatal(err)
	}
	sid := start()
	if retry := call(protocol.ToolLoginStart, "").ToolLogin; retry == nil || retry.SessionID != sid {
		t.Fatal("pending login replaced")
	}
	if call(protocol.ToolLoginStatus, strings.Repeat("b", 32)).Error != "not_found" {
		t.Fatal("wrong session")
	}
	if v := call(protocol.ToolLoginCancel, sid).ToolLogin; v.Status != "canceled" || v.UserCode != "" {
		t.Fatal("not canceled")
	}
	d.wg.Wait()
	sid = start()
	writeAgentFixture(t, home, "ok", "", 0600)
	d.wg.Wait()
	v := call(protocol.ToolLoginStatus, sid).ToolLogin
	if v.Status != "completed" || v.AuthURL != "" || v.UserCode != "" || v.Tools[0].AccountLabel != "fixture-user" {
		t.Fatal("not signed in")
	}
	if _, err := os.Stat(filepath.Join(home, "setup")); err != nil {
		t.Fatal("git not configured")
	}
	if label, _ := d.config.discovery.GitHubCLI().Command(ctx, "git", "config", "--global", "--includes", "user.name").Output(); strings.TrimSpace(string(label)) != "Preserve" {
		t.Fatal("existing name replaced")
	}
	if mail, _ := d.config.discovery.GitHubCLI().Command(ctx, "git", "config", "--global", "--includes", "user.email").Output(); strings.TrimSpace(string(mail)) != "fixture-user@users.noreply.github.com" {
		t.Fatal("missing isolated identity")
	}
	if m := call(protocol.ToolLogout, ""); m.Error != "" || m.Tools[0].LoggedIn {
		t.Fatal("logout failed")
	}
	if _, err := os.Stat(filepath.Join(home, "github-identity.gitconfig")); !os.IsNotExist(err) {
		t.Fatal("stale identity")
	}
	writeAgentFixture(t, home, "personal", "", 0600)
	writeAgentFixture(t, home, "ready", "", 0600)
	if got := d.config.discovery.scanTools(ctx, false)[0]; !got.LoggedIn || !got.Manageable {
		t.Fatal("legacy login not adopted")
	}
	lock, err := d.config.toolbox.lockPackage("github")
	if err != nil {
		t.Fatal(err)
	}
	m := call(protocol.ToolManage, "uninstall")
	lock.Close()
	d.wg.Wait()
	if m.Error != "busy" || !m.Tools[0].LoggedIn {
		t.Fatal("same-package conflict lost", m.Error)
	}
	writeAgentFixture(t, home, "disabled-check", "", 0600)
	if m := call(protocol.ToolManage, "uninstall"); m.Error != "" || m.Tools[0].Installed {
		t.Fatalf("remove failed: %s", m.Error)
	}
	d.wg.Wait()
	restarted := &agentDiscovery{box: newToolbox(home)}
	if got := restarted.scanTools(ctx, false)[0]; got.Installed || got.LoggedIn || got.AccountLabel != "" || !got.Manageable {
		t.Fatal("removal did not survive restart")
	}
	if _, err := os.Stat(filepath.Join(home, "probed")); !os.IsNotExist(err) {
		t.Fatal("removal or disabled scan ran personal gh")
	}
	if err := os.Remove(filepath.Join(home, "disabled-check")); err != nil {
		t.Fatal(err)
	}
	if m := call(protocol.ToolManage, "install"); m.Tools[0].Status != "installing" {
		t.Fatal("missing install transition")
	}
	d.wg.Wait()
	if got := restarted.scanTools(ctx, false)[0]; !got.Installed || !got.LoggedIn || got.AccountLabel != "fixture-user" {
		t.Fatal("system CLI or personal session lost")
	}
}

func TestGitHubManagedToolbox(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	box := newToolbox(home)
	d := agentDiscovery{box: box}
	if d.scanTools(t.Context(), false)[0].Installed || protocol.ManagedCLI("github") {
		t.Fatal("must not be installed or executable as an agent")
	}
	const body = "#!/bin/sh\ncase \"$1\" in --version) echo 'gh version 2.81.0';; *) exit 1;; esac\n"
	_, name := githubAsset("github")
	name = strings.Replace(name, "VERSION", "2.81.0", 1)
	bin := strings.TrimSuffix(strings.TrimSuffix(name, ".tar.gz"), ".zip") + "/bin/gh"
	archive := cliArchive(t, bin, body)
	if runtime.GOOS == "darwin" {
		var buf bytes.Buffer
		z := zip.NewWriter(&buf)
		file, err := z.Create(bin)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = io.WriteString(file, body); err != nil {
			t.Fatal(err)
		}
		if err = z.Close(); err != nil {
			t.Fatal(err)
		}
		archive = buf.Bytes()
	}
	box.client.Transport = mirror(func(req *http.Request) (*http.Response, error) {
		data := archive
		switch req.URL.String() {
		case "https://api.github.com/repos/cli/cli/releases/latest":
			data = []byte(fmt.Sprintf(`{"tag_name":"v2.81.0","assets":[{"id":42,"name":"%s","digest":"sha256:%s","browser_download_url":"https://github.com/cli/cli/releases/download/v2.81.0/%s"}]}`, name, hash(archive), name))
		case "https://api.github.com/repos/cli/cli/releases/assets/42":
		default:
			t.Errorf("unexpected source %s", req.URL.Host)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(bytes.NewReader(data)), ContentLength: int64(len(data))}, nil
	})
	if err := d.SetGitHub(t.Context(), true); err != nil {
		t.Fatal(err)
	}
	if got := d.scanTools(t.Context(), false)[0]; !got.Installed || got.Version != "2.81.0" || !got.SupportsRemoteLogin {
		t.Fatal(got)
	}
	if err := d.SetGitHub(t.Context(), false); err != nil {
		t.Fatal(err)
	}
	if _, ok := box.resolve("github"); ok || d.scanTools(t.Context(), false)[0].Installed {
		t.Fatal("managed CLI not removed")
	}
}
