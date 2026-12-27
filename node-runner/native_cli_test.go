package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func nativeModelFixture(t *testing.T, name string, files ...string) *httptest.Server {
	var calls atomic.Int32
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/responses") && !strings.HasSuffix(r.URL.Path, "/messages") {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		emit := func(v object) { b, _ := json.Marshal(v); fmt.Fprintf(w, "event: %s\ndata: %s\n\n", v["type"], b) }
		if name == "claude" {
			usage := object{"input_tokens": 1, "output_tokens": 1}
			emit(object{"type": "message_start", "message": object{"id": "msg_a", "type": "message", "role": "assistant", "model": "claude-sonnet-4-6", "content": []object{}, "usage": usage}})
			stop := "end_turn"
			content := object{"type": "text", "text": ""}
			i := int(calls.Add(1)) - 1
			if i < len(files) {
				stop = "tool_use"
				content = object{"type": "tool_use", "id": "toolu_" + files[i], "name": "Bash", "input": object{}}
			}
			emit(object{"type": "content_block_start", "index": 0, "content_block": content})
			if stop == "tool_use" {
				emit(object{"type": "content_block_delta", "index": 0, "delta": object{"type": "input_json_delta", "partial_json": `{"command":"touch ` + files[i] + `"}`}})
			} else {
				emit(object{"type": "content_block_delta", "index": 0, "delta": object{"type": "text_delta", "text": "done"}})
			}
			emit(object{"type": "content_block_stop", "index": 0})
			emit(object{"type": "message_delta", "delta": object{"stop_reason": stop}, "usage": usage})
			emit(object{"type": "message_stop"})
			return
		}
		var request struct {
			Model     string
			Reasoning struct{ Effort string }
		}
		if json.NewDecoder(r.Body).Decode(&request) != nil || request.Model != "gpt-6.3-astra" || request.Reasoning.Effort != "max" {
			t.Errorf("unexpected Codex request: %+v", request)
		}
		emit(object{"type": "response.created", "response": object{"id": "r"}})
		var item = object{"type": "message", "role": "assistant", "id": "m", "content": []object{{"type": "output_text", "text": "done"}}}
		if calls.Add(1) == 1 && len(files) > 0 {
			item = object{"type": "function_call", "call_id": "c", "id": "i", "name": "exec_command", "arguments": `{"cmd":"touch approved","sandbox_permissions":"require_escalated","justification":"fixture"}`}
		}
		emit(object{"type": "response.output_item.done", "item": item})
		emit(object{"type": "response.completed", "response": object{"id": "r", "status": "completed", "output": []object{item}}})
	}))

	t.Cleanup(model.Close)
	return model
}

func TestCodexMaxExec(t *testing.T) {
	cli := os.Getenv("PAICO_TEST_CODEX")
	if cli == "" {
		t.Skip("set PAICO_TEST_CODEX to a local CLI")
	}
	root := t.TempDir()
	server := nativeModelFixture(t, "codex")
	config := fmt.Sprintf("[model_providers.fixture]\nname='Fixture'\nbase_url='%s/v1'\nwire_api='responses'\n", server.URL)
	if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	job := protocol.Job{Engine: "codex", Provider: "fixture", Model: "gpt-6.3-astra", Thinking: "max"}
	for range 2 {
		ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
		cmd := exec.CommandContext(ctx, cli, executionArguments(job, engine{})...)
		cmd.Dir = root
		cmd.Env = []string{"CODEX_HOME=" + root, "HOME=" + root, "PATH=/usr/bin:/bin", "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1"}
		cmd.Stdin = strings.NewReader("reply done")
		out, err := cmd.Output()
		cancel()
		if err != nil || !bytes.Contains(out, []byte("turn.completed")) {
			t.Fatalf("codex exec: %v, %d bytes", err, len(out))
		}
		var evt struct {
			ID string `json:"thread_id"`
		}
		if json.Unmarshal(bytes.SplitN(out, []byte("\n"), 2)[0], &evt) != nil || evt.ID == "" {
			t.Fatal("missing session")
		}
		job.SessionRef = evt.ID
	}
}

// Real CLIs and shell, isolated homes and loopback model APIs only.
func TestNativePermissionClaude(t *testing.T) { nativeCLI(t, "claude", os.Getenv("PAICO_TEST_CLAUDE")) }
func TestNativePermissionCodex(t *testing.T) {
	nativeCLI(t, "codex", os.Getenv("PAICO_TEST_CODEX"))
}
func nativeCLI(t *testing.T, name, cli string) {
	if cli == "" {
		t.Skip("set PAICO_TEST_" + strings.ToUpper(name) + " to a local CLI")
	}
	for _, decision := range []string{"allow", "deny", "cancel", "timeout"} {
		t.Run(decision, func(t *testing.T) {
			root := t.TempDir()
			model := nativeModelFixture(t, name, "approved")
			config := fmt.Sprintf("[model_providers.fixture]\nname='Fixture'\nbase_url='%s/v1'\nwire_api='responses'\n", model.URL)
			if err := os.WriteFile(filepath.Join(root, "config.toml"), []byte(config), 0600); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			job := protocol.Job{ID: strings.Repeat("a", 32), Engine: "codex", Permission: "read-only", Provider: "fixture", Model: "gpt-6.3-astra", Thinking: "max"}
			if name == "claude" {
				job.Engine, job.Permission, job.Model, job.Provider, job.Thinking = "claude", "default", "sonnet", "", ""
			}
			cmd := exec.CommandContext(ctx, cli, executionArguments(job, engine{})...)
			cmd.Dir = root
			cmd.Env = []string{"CODEX_HOME=" + root, "HOME=" + root, "PATH=/usr/bin:/bin", "HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1"}
			if name == "claude" {
				node, err := exec.LookPath("node")
				if err != nil {
					t.Fatal(err)
				}
				cmd.Env = append(cmd.Env, "PATH="+filepath.Dir(node)+":/usr/bin:/bin", "ANTHROPIC_BASE_URL="+model.URL, "ANTHROPIC_API_KEY=synthetic", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1", "SHELL=/bin/bash")
			}
			configureProcess(cmd)
			var events bytes.Buffer
			cmd.Stdout = &events
			conn, received := workerSocket(t)
			session := nativeSession{ctx: ctx, cancel: cancel, job: job, prompt: "Run the requested command.", ask: func(live context.Context, detail string, turn bool) (bool, error) {
				wait := live
				if decision == "timeout" {
					var stop context.CancelFunc
					wait, stop = context.WithTimeout(live, 100*time.Millisecond)
					defer stop()
				}
				return conn.requestPermission(wait, job.ID, job.AttemptID(), detail, turn)
			}}
			if err := session.pipes(cmd); err != nil {
				t.Fatal(err)
			}
			defer session.close()
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- session.run(cmd) }()
			var msg protocol.Message
			select {
			case msg = <-received:
			case err := <-done:
				t.Fatalf("no native card: %v, events=%d bytes", err, events.Len())
			case <-ctx.Done():
				t.Fatal("native request timed out")
			}
			path := filepath.Join(root, "approved")
			exists := func() bool { _, err := os.Stat(path); return err == nil }
			if exists() || msg.Question == nil || !strings.Contains(msg.Question.Summary, "touch approved") {
				t.Fatal("not paused on command")
			}
			switch decision {
			case "cancel":
				cancel()
			case "timeout":
			default:
				conn.answerPermission(protocol.Message{WorkerID: job.ID, RequestID: msg.Question.LiveRequest, Status: decision})
			}
			select {
			case err := <-done:
				if err != nil && (decision == "allow" || decision == "deny") {
					t.Fatal(err)
				}
				if cmd.ProcessState == nil || exists() != (decision == "allow") {
					t.Fatal("incorrect execution or child not reaped")
				}
			case <-time.After(10 * time.Second):
				t.Fatal("child still running")
			}
		})
	}
}

// A child can exit while the owner has the permission sheet open. The
// adaptor must stop waiting immediately, even if its parent context is live.
func TestPermissionStopsWithTool(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", `read input
printf '%s\n' '{"type":"control_request","request_id":"one","request":{"subtype":"can_use_tool","tool_name":"write","input":{"path":"fixture"}}}'
sleep 0.15
exit 1`)
	var events bytes.Buffer
	cmd.Stdout = &events
	conn, frames := workerSocket(t)
	job := protocol.Job{ID: strings.Repeat("a", 32), Engine: "claude"}
	session := nativeSession{ctx: ctx, cancel: cancel, job: job, prompt: "test", ask: func(live context.Context, detail string, turn bool) (bool, error) {
		return conn.requestPermission(live, job.ID, job.AttemptID(), detail, turn)
	}}
	if err := session.pipes(cmd); err != nil {
		t.Fatal(err)
	}
	defer session.close()
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- session.run(cmd) }()
	msg := requireFrame(t, frames, protocol.WorkerQuestion, job.ID)
	var wire struct {
		Expires time.Time `json:"expires_at"`
	}
	b, err := json.Marshal(msg.Question)
	if err != nil || json.Unmarshal(b, &wire) != nil || msg.Question.LiveRequest == "" || !time.Now().Before(wire.Expires) || wire.Expires.After(time.Now().Add(4*time.Second)) {
		t.Error("missing live request or invalid deadline")
	}
	select {
	case err := <-done:
		if err == nil {
			t.Error("dead receiver was successful")
		}
	case <-time.After(time.Second):
		cancel()
		<-done
		t.Error("permission outlived the receiving process")
	}
	if _, ok := conn.permissions.Load(job.ID + msg.Question.LiveRequest); ok {
		t.Fatal("stale permission still registered")
	}
	if events.Len() != 0 {
		t.Fatal("private permission leaked into output")
	}
}
