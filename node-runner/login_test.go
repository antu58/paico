package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
