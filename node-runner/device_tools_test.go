//go:build !windows

package main

import (
	"context"
	"encoding/json"
	"github.com/antu58/paico/packages/protocol"
	"os"
	"path/filepath"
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
	if scanGithub(t.Context(), false).Installed {
		t.Fatal("unexpected gh")
	}
	t.Setenv("PATH", home+":/usr/bin:/bin")
	writeAgentFixture(t, home, "gh", `#!/bin/sh
set -eu
[ -z "${GH_TOKEN:-}" ] || exit 4
case "$*" in
 --version) echo 'gh version 2.81.0';;
 'auth status --hostname github.com'*) test -f "$HOME/ready" && echo 'fixture-user';;
 'auth login --hostname github.com --git-protocol https --web')
   echo 'private-fixture-diagnostic' >&2
   echo 'First copy your one-time code: ABCD-1234' >&2
   echo 'Open this URL to continue in your web browser: https://github.com/login/device' >&2
   while [ ! -f "$HOME/ok" ]; do sleep .02; done
   touch "$HOME/ready";;
 'auth setup-git --hostname github.com') touch "$HOME/setup";;
 'auth logout --hostname github.com --user fixture-user') rm "$HOME/ready";;
 *) exit 3;;
esac
`, 0700)
	writeAgentFixture(t, home, ".gitconfig", "[user]\nname = Preserve\n", 0600)
	ctx, cancel := context.WithCancel(t.Context())
	conn, frames := workerSocket(t)
	d := newDeviceOperations(ctx, config{StateDir: home}, "", conn)
	defer func() { cancel(); d.wg.Wait() }()
	if got := d.config.discovery.scanTools(ctx, false)[0]; got.Status != "logged_out" || !got.SupportsRemoteLogin {
		t.Fatal("git identity treated as login")
	}
	call := func(kind, id string) protocol.Message {
		t.Helper()
		rid := strings.Repeat("a", 32)
		d.handle(protocol.Message{Type: kind, RequestID: rid, SessionID: id, Tool: "github"})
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
	if label, _ := toolRead(ctx, "git", "config", "--global", "--includes", "user.name"); label != "Preserve" {
		t.Fatal("existing name replaced")
	}
	if mail, _ := toolRead(ctx, "git", "config", "--global", "--includes", "user.email"); mail != "fixture-user@users.noreply.github.com" {
		t.Fatal("missing isolated identity")
	}
	if m := call(protocol.ToolLogout, ""); m.Error != "" || m.Tools[0].LoggedIn {
		t.Fatal("logout failed")
	}
	if _, err := os.Stat(filepath.Join(home, "github-identity.gitconfig")); !os.IsNotExist(err) {
		t.Fatal("stale identity")
	}
}
