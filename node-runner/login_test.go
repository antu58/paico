package main

import (
	"bytes"
	"context"
	"errors"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
)

func TestLoginPTY(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	for _, tc := range []struct{ script, want string }{
		{"exit 0", ""}, {"echo 'HTTP/1.1 403 Forbidden'; exit 7", "login_forbidden"}, {"echo 'fixture 403'; exit 23", "login_failed"}, {"echo 'HTTP 403'; exit 0", ""},
	} {
		var out loginOutput
		out.send = func([]byte) error { return nil }
		err := runPTY(t.Context(), nil, 24, 80, out.write, "/bin/sh", t.TempDir(), []string{"-c", tc.script}, []string{"TERM=xterm"})
		if code := out.result(t.Context(), err); code != tc.want {
			t.Error("incorrect PTY exit")
		}
		if tc.want != "" {
			var exit *exec.ExitError
			if !errors.As(err, &exit) || exit.ExitCode() <= 0 {
				t.Error("lost status")
			}
		}
	}
	for _, timeout := range []bool{true, false} {
		ctx, cancel := context.WithTimeout(t.Context(), time.Millisecond*50)
		if !timeout {
			cancel()
		}
		err := runPTY(ctx, nil, 24, 80, func([]byte) error { return nil }, "/bin/sh", t.TempDir(), []string{"-c", "read x"}, []string{"TERM=xterm"})
		want := "login_cancelled"
		if timeout {
			want = "login_timeout"
		}
		if (&loginOutput{}).result(ctx, err) != want {
			t.Error("lost interruption")
		}
		cancel()
	}

	err := runPTY(t.Context(), nil, 24, 80, nil, "/missing/fixture", t.TempDir(), nil, []string{"TERM=xterm"})
	if (&loginOutput{}).result(t.Context(), err) != "login_start_failed" {
		t.Error("start")
	}
}

func TestLoginStatusEvidence(t *testing.T) {
	for _, tc := range []struct {
		line string
		want bool
	}{
		{"device code request failed with status 403 Forbidden", true},
		{"HTTP/2 403", true}, {"code=403", false}, {"HTTP 4030", false}, {"authorization 403", false},
	} {
		out := loginOutput{send: func([]byte) error { return nil }}
		for _, b := range []byte(tc.line + "\n") {
			_ = out.write([]byte{b})
		}
		if out.forbidden != tc.want {
			t.Error("wrong status evidence")
		}
	}
}

func TestLoginRefresh(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	home := isolatedAgentHome(t)
	store, err := devicesecrets.New(t.TempDir(), "test", "owner", "node")
	if err != nil {
		t.Fatal("store")
	}
	d := deviceOperations{conn: &connection{secrets: store}}
	t.Setenv("HTTP_PROXY", "host-fixture")
	t.Setenv("http_proxy", "host-fixture")
	e := engine{home: home, Executable: "/bin/sh", script: filepath.Join(home, "fixture")}
	for _, value := range []string{"", "device-first", "device-second", ""} {
		req := protocol.SecretRequest{Name: "HTTP_PROXY", Method: "DELETE"}
		if value != "" {
			req.Method = "PUT"
			if req.Seal(store.PublicKey(), []byte(value)) != nil {
				t.Fatal("seal")
			}
		}
		if store.Reply(protocol.Message{Type: protocol.DeviceSecrets, SecretRequest: &req}).Error != "" {
			t.Fatal("change")
		}
		if value == "" {
			value = "host-fixture"
		}
		t.Setenv("LANG", value)
		if os.WriteFile(e.script, []byte(`test "$HTTP_PROXY" = "$http_proxy" && test "$HTTP_PROXY" = "$LANG" || exit 12
printf 'HTTP/2 403 Forbidden\n'
exit 9`), 0600) != nil {
			t.Fatal("fixture")
		}
		err = d.runLogin(t.Context(), nil, protocol.Message{Tool: "codex"}, e, func([]byte) error { return nil })
		if err == nil || err.Error() != "login_forbidden" {
			t.Fatal("incorrect login snapshot or unsafe diagnostic")
		}
	}
}

func TestLoginProxyPassword(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	home := isolatedAgentHome(t)
	store, err := devicesecrets.New(t.TempDir(), "test", "owner", "node")
	if err != nil {
		t.Fatal("store")
	}
	d := deviceOperations{conn: &connection{secrets: store}}
	e := engine{home: home, Executable: "/bin/sh", script: filepath.Join(home, "fixture")}
	writeAgentFixture(t, home, "fixture", `printf '%s|%s' "$LANG" "$HTTP_PROXY"`, 0600)
	for _, size := range []int{0, 1, 2, 3, 4, 5, 6, 16} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			password := strings.Repeat("z", size)
			req := protocol.SecretRequest{Name: "HTTP_PROXY", Method: "PUT"}
			if req.Seal(store.PublicKey(), []byte("http://user:"+password+"@example.invalid")) != nil ||
				store.Reply(protocol.Message{Type: protocol.DeviceSecrets, SecretRequest: &req}).Error != "" {
				t.Fatal("fixture setup")
			}
			t.Setenv("LANG", password)
			var got bytes.Buffer
			err := d.runLogin(t.Context(), nil, protocol.Message{Tool: "codex"}, e, func(p []byte) error {
				_, err := got.Write(p)
				return err
			})
			if err != nil {
				t.Fatal("fixture login failed")
			}
			const mask = "[REDACTED_SECRET:HTTP_PROXY]"
			want := mask + "|" + mask
			if size == 0 {
				want = "|" + mask
			}
			if got.String() != want {
				t.Fatal("proxy masking mismatch")
			}
		})
	}
}

func TestLoginProxyAuthority(t *testing.T) {
	const link = "https://auth.example.invalid/authorize?state=h&code=abc"
	const mask = "[REDACTED_SECRET:HTTP_PROXY]"
	for _, password := range []string{"pass", "h", "t", "/", "a", "x"} {
		proxy := "user:" + url.PathEscape(password) + "@example.invalid:8080"
		m := loginMatcher([]protocol.Credential{{Name: "HTTP_PROXY", Value: []byte(proxy)}})
		defer m.Clear()
		input := password + " " + link + " " + proxy + " " + password
		for split := 0; split <= len(input); split++ {
			var got bytes.Buffer
			s := m.Stream(&got)
			if s.Prompt([]byte(input[:split])) != nil || s.Prompt([]byte(input[split:])) != nil ||
				s.Finish() != nil || got.String() != mask+" "+link+" "+mask+" "+mask {
				t.Fatalf("proxy or link mismatch at split %d", split)
			}
		}
	}
}

// Drive the PTY callback directly so the OS cannot coalesce the split writes.
func TestLoginProxyPasswordStream(t *testing.T) {
	const mask = "[REDACTED_SECRET:HTTP_PROXY]"
	for i, tc := range []struct{ password, echo string }{
		{"x", "x"}, {"xy", "xy"}, {"xyz", "xyz"}, {"abcd", "abcd"},
		{"abcde", "abcde"}, {"abcdef", "abcdef"}, {"abcdefgh", "abcdefgh"},
		{"雪", "雪"}, {"%E9%9B%AA", "雪"}, {"%2F", "/"}, {"%2F", "%2F"}, {"%2F", "%2f"},
		{"%2F", "Lw=="}, {"%2F", "Lw"}, {"%61%62", "%61%62"},
		{"h", "http://user:h@example.invalid"}, {"h", "h"},
	} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			proxy := "http://user:" + tc.password + "@example.invalid"
			m := loginMatcher([]protocol.Credential{
				{Name: "HTTP_PROXY", Value: []byte(proxy)},
				{Name: "NO_PROXY", Value: []byte("*")},
			})
			defer m.Clear()
			for split := 0; split <= len(tc.echo); split++ {
				var got bytes.Buffer
				out := loginOutput{send: func(p []byte) error {
					_, err := got.Write(p)
					return err
				}}
				out.stream = m.Stream(&out)
				if out.write([]byte("*|"+tc.echo[:split])) != nil || (split < len(tc.echo) && got.String() != "*|") {
					t.Fatalf("premature output at split %d", split)
				}
				if out.write([]byte(tc.echo[split:])) != nil || !strings.HasPrefix("*|"+mask, got.String()) ||
					out.stream.Finish() != nil || got.String() != "*|"+mask {
					t.Fatalf("stream masking mismatch at split %d", split)
				}
			}
		})
	}
}
