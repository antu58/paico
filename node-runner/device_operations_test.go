package main

import (
	"context"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestTerminalPTYAndCancel(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	t.Setenv("SHELL", "/bin/sh")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	input := make(chan protocol.Message, 2)
	output := make(chan string, 32)
	done := make(chan error, 1)
	go func() {
		done <- runTerminal(ctx, input, 24, 80, func(data []byte) error {
			select {
			case output <- string(data):
			case <-ctx.Done():
				return ctx.Err()
			}
			return nil
		})
	}()
	input <- protocol.Message{Type: "terminal_resize", Rows: 30, Cols: 100}
	input <- protocol.Message{Type: "terminal_input", Data: []byte("echo SKIFF_PTY_TEST\r")}
	var accumulated string
	for !strings.Contains(accumulated, "\r\nSKIFF_PTY_TEST\r\n") {
		select {
		case data := <-output:
			accumulated += data
		case err := <-done:
			t.Fatalf("terminal closed before command output: %v", err)
		case <-ctx.Done():
			t.Fatal("terminal output timed out")
		}
	}
	cancel()
	select {
	case err := <-done:
		if err != nil && err != context.Canceled {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal process did not clean up")
	}
}

func TestLoginPTYExit(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX shell fixture")
	}
	for _, code := range []string{"0", "7"} {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		err := runPTY(ctx, nil, 24, 80, func([]byte) error { return nil }, "/bin/sh", t.TempDir(), []string{"-c", "exit " + code}, []string{"PATH=/usr/bin:/bin"})
		cancel()
		if (err == nil) != (code == "0") {
			t.Errorf("exit %s: %v", code, err)
		}
	}
}

func TestLoginProbeOutcome(t *testing.T) {
	for _, tc := range []struct {
		engine, status string
		exit           error
		success        bool
	}{
		{"codex", "ready", nil, true}, {"codex", "update_available", errors.New("late exit"), true},
		{"codex", "needs_login", nil, false}, {"codex", "needs_login", errors.New("exit"), false}, {"other", "ready", nil, false},
	} {
		if (loginResult("codex", []protocol.AgentProbeStatus{{Engine: tc.engine, Status: tc.status}}, tc.exit) == nil) != tc.success {
			t.Error(tc.status)
		}
	}
}
