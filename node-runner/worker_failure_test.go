package main

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestWorkerExecutionTimeout(t *testing.T) {
	isolatedAgentHome(t)
	const done = `echo '{"type":"item.completed","item":{"type":"agent_message","text":"done"}}'; echo '{"type":"turn.completed"}'`
	for _, tc := range []struct {
		name, output string
		limit        time.Duration
		timeout      bool
	}{
		{"events", `echo '{"type":"heartbeat"}'`, 10 * time.Second, false},
		{"stderr", "printf . >&2", 10 * time.Second, false},
		{"silent", ":", 10 * time.Second, true},
		{"ceiling", "printf . >&2", 1500 * time.Millisecond, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, job, _ := localFixture(t, "codex", "for i in 1 2 3 4 5 6 7 8 9 10; do "+tc.output+"; sleep 0.2; done\n"+done)
			c.workerIdle, c.workerLimit = time.Second, tc.limit
			conn, frames := workerSocket(t)
			runJob(t.Context(), c, &cache{}, conn, job)
			requireFrame(t, frames, protocol.WorkerRunning, job.ID)
			m := requireFrame(t, frames, protocol.WorkerResult, job.ID)
			if tc.timeout {
				if m.Status != "failed" || m.Failure == nil || m.Failure.Code != "execution_timeout" {
					t.Fatalf("missing timeout: %s %+v", m.Status, m.Failure)
				}
			} else if m.Status != "succeeded" {
				t.Fatalf("active worker stopped: %s %+v", m.Status, m.Failure)
			}
		})
	}
}

func Test671ExecutionFailure(t *testing.T) {
	isolatedAgentHome(t)
	for _, tc := range []struct{ name, engine, script, code string }{
		{"state", "codex", "exit 7", "invalid_directory"},
		{"missing", "codex", "", "agent_not_installed"},
		{"broken", "codex", "", "agent_start_failed"},
		{"login", "codex", `echo 'not logged in' >&2; exit 1`, "agent_not_logged_in"},
		{"expired", "codex", `echo '{"type":"turn.failed","error":{"message":"HTTP 401 Unauthorized token=private"}}'`, "agent_auth_expired"},
		{"quota", "claude", `echo '{"type":"result","is_error":true,"result":"HTTP 429 insufficient_quota Cookie: private"}'`, "agent_quota_exhausted"},
		{"limit", "gemini", `echo '{"type":"result","status":"error","error":{"message":"429 Too Many Requests"}}'`, "agent_rate_limited"},
		{"codex error", "codex", `echo '{"type":"error","message":"HTTP 401"}'; echo '{"type":"turn.failed"}'`, "agent_auth_expired"},
		{"proxy", "codex", `echo 'proxyconnect tcp: connection refused' >&2; echo 'timeout' >&2; exit 1`, "agent_network_error"},
		{"exit", "codex", `echo 'Token=private Cookie: private /Users/private' >&2; echo '{"type":"item.completed","item":{"type":"agent_message","text":"/Users/private"}}'; exit 7`, "agent_exit_nonzero"},
		{"deadline", "codex", `exit 1`, "execution_timeout"},
		{"cancel", "codex", `exit 1`, "execution_canceled"},
		{"success", "codex", `echo 'HTTP 401 Unauthorized' >&2; echo '{"type":"item.completed","item":{"type":"agent_message","text":"done"}}'; echo '{"type":"turn.completed"}'`, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, job, file := localFixture(t, tc.engine, tc.script)
			conn, frames := workerSocket(t)
			ctx := t.Context()
			switch tc.name {
			case "state":
				job.Path = c.StateDir
			case "missing":
				if err := os.Remove(file); err != nil {
					t.Fatal(err)
				}
			case "broken":
				if err := os.WriteFile(file, []byte("#!/missing/private\n"), 0700); err != nil {
					t.Fatal(err)
				}
			case "deadline":
				deadline, cancel := context.WithDeadline(ctx, time.Now().Add(-time.Second))
				defer cancel()
				ctx = deadline
			case "cancel":
				canceled, cancel := context.WithCancel(ctx)
				cancel()
				ctx = canceled
			}
			if runJob(ctx, c, &cache{}, conn, job) != nil {
				t.Fatal("unexpected suspension")
			}
			if tc.name != "missing" {
				requireFrame(t, frames, protocol.WorkerRunning, job.ID)
			}
			m := requireFrame(t, frames, protocol.WorkerResult, job.ID)
			if tc.code == "" {
				if m.Failure != nil || m.Status != "succeeded" {
					t.Fatal("diagnostic overrode success")
				}
				return
			}
			body, _ := json.Marshal(m)
			if m.Failure == nil || m.Failure.Code != tc.code || m.Failure.Reason == "" || m.Failure.SuggestedAction == "" || len(body) > 600 || strings.Contains(string(body), "private") || strings.Contains(string(body), "Cookie") {
				t.Fatalf("wrong or unsafe failure, expected %s", tc.code)
			}
			if tc.name == "exit" && m.Failure.ExitCode != 7 || (m.Status == "canceled") != (tc.name == "cancel") {
				t.Fatal("wrong terminal evidence")
			}
		})
	}
}
