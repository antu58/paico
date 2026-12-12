package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestWorkerFinalSummary(t *testing.T) {
	const final = "Final result [redacted] and [redacted]"
	piEvents := `{"type":"message_end","message":{"role":"assistant","stopReason":"toolUse","content":[{"type":"text","text":"intermediate"},{"type":"toolCall","name":"read"}]}}
{"type":"tool_execution_end","result":{"content":[{"type":"text","text":"private file content"}]}}
{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"thinking","thinking":"internal thought"},{"type":"text","text":"Final result local-login-token and local-provider-key"}]}}
`
	codexEvents := `{"type":"item.completed","item":{"type":"agent_message","text":"intermediate"}}
{"type":"item.started","item":{"type":"command_execution","command":"private command"}}
{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"private stdout"}}
{"type":"item.completed","item":{"type":"agent_message","text":"Final result local-login-token and local-provider-key"}}
{"type":"turn.completed","usage":{"input_tokens":123}}
`
	for _, tc := range []struct{ engine, output string }{
		{"pi", piEvents}, {"builtin_pi", piEvents}, {"codex", codexEvents},
		{"agy", "private stdout\n" + `{"event":"step_update","step_update":{"text_delta":"private intermediate"}}` + "\n" + `{"event":"result","result":{"conversation_id":"fixture-conversation","status":"SUCCESS","response":"Final result local-login-token and local-provider-key"}}`},
		{"zcode", "private stdout\n" + `{"type":"worker_result","summary":"Final result local-login-token and local-provider-key"}`},
	} {
		t.Run(tc.engine, func(t *testing.T) {
			s := newWorkerSummary(tc.engine, []string{"OPENAI_API_KEY=local-provider-key"}, "local-login-token")
			// Arbitrary chunk boundaries including partial JSON and a final
			// event without a trailing LF.
			for i := range len(tc.output) {
				_, _ = s.Write([]byte{tc.output[i]})
			}
			s.flush()
			if s.summary != final || s.failed {
				t.Fatalf("unexpected summary: %q", s.summary)
			}
		})
	}
	t.Run("bounded UTF8", func(t *testing.T) {
		s := newWorkerSummary("agy", nil, "")
		_, _ = s.Write([]byte(strings.Repeat("x", maxAgentEventBytes+1) + "\n"))
		_, _ = s.Write([]byte(`{"event":"result","result":{"conversation_id":"fixture-conversation","status":"SUCCESS","response":"` + strings.Repeat("结果", 5000) + `"}}`))
		s.flush()
		if !utf8.ValidString(s.summary) || len(s.summary) > protocol.MaxWorkerSummaryBytes || !strings.HasSuffix(s.summary, "…") {
			t.Fatal("summary must be bounded valid UTF-8")
		}
	})
	t.Run("project location is final text and credentials are redacted", func(t *testing.T) {
		s := newWorkerSummary("codex", []string{"LOCAL_TOKEN=fixture-location-token"}, "")
		s.event([]byte(`{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"unverified path /tmp/cache"}}`))
		s.event([]byte(`{"type":"item.completed","item":{"type":"agent_message","text":"设备 MacBook：/work/project（服务端工程）。处理完成，Token=fixture-location-token；Token=untracked-token，密码：untracked-password"}}`))
		if !strings.Contains(s.summary, "设备 MacBook：/work/project（服务端工程）") || strings.Contains(s.summary, "fixture-location-token") || strings.Contains(s.summary, "untracked-token") || strings.Contains(s.summary, "untracked-password") || strings.Contains(s.summary, "/tmp/cache") {
			t.Fatalf("unexpected location summary %q", s.summary)
		}
	})
	t.Run("no answer or tool output fallback", func(t *testing.T) {
		for _, engine := range []string{"pi", "codex", "agy", "zcode"} {
			s := newWorkerSummary(engine, nil, "")
			_, _ = s.Write([]byte("private stdout\n" + `{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"private command"}}`))
			s.flush()
			if s.summary != "" {
				t.Fatal("unstructured or tool output was accepted")
			}
		}
		s := newWorkerSummary("pi", nil, "")
		_, _ = s.Write([]byte(`{"type":"message_end","message":{"role":"assistant","stopReason":"error","errorMessage":"private provider error"}}`))
		s.flush()
		if !s.failed || s.summary != "" {
			t.Fatal("Pi failure diagnostics must not become a summary")
		}
	})
	t.Run("agy result envelope", func(t *testing.T) {
		s := newWorkerSummary("agy", nil, "")
		s.event([]byte(`{"event":"init","conversation_id":"fixture-conversation"}`))
		s.event([]byte(`{"event":"step_update","step_update":{"text_delta":"not final"}}`))
		s.event([]byte(`{"type":"worker_result","summary":"unwrapped impostor"}`))
		if s.sessionRef != "fixture-conversation" || s.summary != "" {
			t.Fatal("Agy init/partial events must not become a summary")
		}
		s.event([]byte(`{"event":"result","result":{"conversation_id":"fixture-conversation","status":"ERROR","response":"private partial response","error":"Permission denied"}}`))
		if !s.failed || s.failureDiagnostic != "Permission denied" || s.summary != "" {
			t.Fatal("Agy failure diagnostics must not become a summary")
		}
		s.event([]byte(`{"event":"result","result":{"conversation_id":"different-conversation","status":"SUCCESS","response":"wrong session"}}`))
		if !s.failed || s.summary != "" {
			t.Fatal("Agy mismatched conversation must not become a summary")
		}
	})
}

// Exercise a real dispatched subprocess, including the production 15-second
// heartbeat ticker and its authoritative empty set after termination.
func TestWorkerSocketLifecycleOnly(t *testing.T) {
	home := isolatedAgentHome(t)
	bin := filepath.Join(home, "bin")
	if err := os.Mkdir(bin, 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"git", "sleep"} {
		path, err := exec.LookPath(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(path, filepath.Join(bin, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo, state := filepath.Join(root, "repo"), filepath.Join(root, "state")
	nonGit := filepath.Join(root, "non-git")
	for _, dir := range []string{repo, state, nonGit} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{{"init"}, {"-c", "user.name=Test", "-c", "user.email=test@example.test", "commit", "--allow-empty", "-m", "fixture"}} {
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s", err, out)
		}
	}
	// The fixture stays active until the test observes a heartbeat carrying
	// its ID. Tool details, plain stdout and stderr must never cross the socket.
	fixture, release := filepath.Join(root, "agent"), filepath.Join(root, "release")
	body := "#!/bin/sh\n" +
		"printf '%s\\n' 'ordinary progress stdout' '{\"type\":\"tool_execution_start\",\"args\":{\"path\":\"private tool path\"}}'\n" +
		"printf '%s\\n' '{\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"stopReason\":\"stop\",\"content\":[{\"type\":\"text\",\"text\":\"stderr impostor\"}]}}' >&2\n" +
		"while [ ! -f " + "'" + release + "'" + " ]; do sleep 0.1; done\n" +
		"case \"$*\" in *fixture-failure*) printf 'private failure details\\n' >&2; exit 7;; esac\n" +
		"printf '%s\\n' '{\"type\":\"message\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"fixture final answer\"}]}}' > \"$PI_CODING_AGENT_SESSION_DIR/fixture.jsonl\"\n" +
		"printf '%s\\n' '{\"type\":\"message_end\",\"message\":{\"role\":\"assistant\",\"stopReason\":\"stop\",\"content\":[{\"type\":\"text\",\"text\":\"fixture final answer login-secret\"}]}}'\n"
	if err := os.WriteFile(fixture, []byte(body), 0700); err != nil {
		t.Fatal(err)
	}
	// Real adapter execution with a fake Agy executable and synthetic local
	// credentials, no provider request. Assert flag order and result filtering.
	writeAgentFixture(t, home, ".gemini/antigravity-cli/antigravity-oauth-token", "fixture-token", 0600)
	writeAgentFixture(t, home, "bin/agy", `#!/bin/sh
case "$1" in
--version) printf 'agy 1.2.3\n'; exit 0;;
models) printf '%s\n' '{"models":["gemini-fixture"],"default_model":"gemini-fixture"}'; exit 0;;
esac
[ "$1" = --output-format ] && [ "$2" = stream-json ] && [ "$3" = --model ] && [ "$4" = gemini-fixture ] && [ "$5" = --effort ] && [ "$6" = max ] && [ "$7" = --new-project ] || exit 9
case "$8" in --print=*skill-cache*SKILL.md*) ;; *) exit 9;; esac
[ ! -e .gemini ] && [ ! -e .agents ] || exit 9
printf 'fixture' > non-git-result
printf '%s\n' 'private tool transcript' '{"event":"init","conversation_id":"fixture-conversation"}' '{"event":"result","result":{"conversation_id":"fixture-conversation","status":"SUCCESS","response":"Agy final fixture"}}'
`, 0700)
	user, worker := strings.Repeat("a", 32), strings.Repeat("b", 32)
	skill := protocol.Skill{ID: strings.Repeat("c", 32), Version: 1, Hash: hash([]byte("fixture reference"))}
	job := protocol.Job{ID: worker, UserID: user, NodeID: "fixture", Engine: "pi", Path: repo, Task: "fixture", Skills: []protocol.Skill{skill}}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(state, "skill-cache", skill.ID, "1"), 0700) })
	var upgrader websocket.Upgrader
	sockets := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == managedLLMPath+"/models" {
			_ = json.NewEncoder(w).Encode(protocol.LLMModelList{Object: "list", DefaultModel: "fixture", Data: []protocol.LLMModel{{ID: "fixture"}}})
			return
		}
		if strings.HasPrefix(r.URL.Path, "/api/v1/workers/") {
			w.Header().Set("X-Content-SHA256", skill.Hash)
			_, _ = w.Write([]byte("fixture reference"))
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err == nil {
			sockets <- ws
			<-ctx.Done()
			_ = ws.Close()
		}
	}))
	defer server.Close()
	c := config{Server: server.URL, UserID: user, NodeID: "fixture", StateDir: state, AllowedRepos: []string{repo, nonGit}, Engines: map[string]engine{"pi": {Executable: fixture}}}
	done := make(chan error, 1)
	go func() { done <- connect(ctx, c, "login-secret", &nodeTelemetry{}) }()
	defer func() { cancel(); <-done }()
	var ws *websocket.Conn
	select {
	case ws = <-sockets:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	_ = ws.SetReadDeadline(time.Now().Add(40 * time.Second))
	read := func() protocol.Message {
		t.Helper()
		var m protocol.Message
		if err := ws.ReadJSON(&m); err != nil {
			t.Fatal(err)
		}
		return m
	}
	send := func(m protocol.Message) {
		t.Helper()
		if err := ws.WriteJSON(m); err != nil {
			t.Fatal(err)
		}
	}
	if m := read(); m.Type != "register" || !m.WorkerLiveProgressSupported || m.OSVersion == "" || m.OSVersion != cachedOSVersion() || m.AllowedRepos != nil || m.AgentProbes == nil || !slices.Contains(m.Engines, "agy") {
		t.Fatalf("registration: %+v", m)
	}
	send(protocol.Message{Type: "registered", NodeID: job.NodeID, UserID: user})
	// The initial asynchronous enrichment sends an immediate heartbeat
	// before the regular liveness ticker.
	if m := read(); m.Type != "heartbeat" || m.ActiveWorkerIDs == nil || len(*m.ActiveWorkerIDs) != 0 {
		t.Fatalf("unexpected initial enrichment frame: %+v", m)
	}
	send(protocol.Message{Type: "dispatch", Job: &job})
	if m := read(); m.Type != protocol.WorkerRunning || m.WorkerID != worker || m.Log != "" {
		t.Fatalf("unexpected running frame: %+v", m)
	}
	if m := read(); m.Type != "heartbeat" || m.OSVersion != cachedOSVersion() || m.AllowedRepos != nil || m.ActiveWorkerIDs == nil || len(*m.ActiveWorkerIDs) != 1 || (*m.ActiveWorkerIDs)[0] != worker || m.Log != "" {
		t.Fatalf("unexpected active heartbeat: %+v", m)
	}
	request := strings.Repeat("f", 32)
	send(protocol.Message{Type: protocol.WorkerProgressRead, RequestID: request, WorkerID: worker})
	if m := read(); m.Type != protocol.WorkerProgressResult || m.RequestID != request || m.WorkerID != worker || m.LiveProgress == nil || m.LiveProgress.Phase != "running" || !strings.Contains(m.LiveProgress.OutputTail, "ordinary progress stdout") {
		t.Fatalf("live read: %+v", m)
	}
	send(protocol.Message{Type: "heartbeat"})
	if err := os.WriteFile(release, nil, 0600); err != nil {
		t.Fatal(err)
	}
	if m := read(); m.Type != protocol.WorkerResult || m.WorkerID != worker || m.Status != "succeeded" || m.Log != "fixture final answer [redacted]" {
		t.Fatalf("unexpected terminal frame: %+v", m)
	}
	send(protocol.Message{Type: protocol.WorkerProgressRead, RequestID: request, WorkerID: worker})
	if m := read(); m.Type != protocol.WorkerProgressResult || m.LiveProgress == nil || m.LiveProgress.Phase != "not_found" {
		t.Fatalf("terminal live read: %+v", m)
	}
	failed := job
	failed.ID, failed.Task = strings.Repeat("d", 32), "fixture-failure"
	send(protocol.Message{Type: "dispatch", Job: &failed})
	if m := read(); m.Type != protocol.WorkerRunning || m.WorkerID != failed.ID || m.Log != "" {
		t.Fatalf("unexpected second running frame: %+v", m)
	}
	if m := read(); m.Type != protocol.WorkerResult || m.WorkerID != failed.ID || m.Status != "failed" || m.Log != "agent exited unsuccessfully (code 7)" {
		t.Fatalf("unexpected failure frame: %+v", m)
	}
	agyJob := job
	agyJob.Path = nonGit
	agyJob.ID, agyJob.Engine, agyJob.Model, agyJob.Thinking = strings.Repeat("e", 32), "agy", "gemini-fixture", "max"
	send(protocol.Message{Type: "dispatch", Job: &agyJob})
	if m := read(); m.Type != protocol.WorkerRunning || m.WorkerID != agyJob.ID {
		t.Fatalf("agy running: %+v", m)
	}
	if m := read(); m.Type != protocol.WorkerResult || m.Status != "succeeded" || m.Log != "Agy final fixture" {
		t.Fatalf("agy result: %+v", m)
	}
	if m := read(); m.Type != "heartbeat" || m.OSVersion != cachedOSVersion() || m.AllowedRepos != nil || m.ActiveWorkerIDs == nil || len(*m.ActiveWorkerIDs) != 0 || m.Log != "" {
		t.Fatalf("unexpected idle heartbeat: %+v", m)
	}
	send(protocol.Message{Type: "heartbeat"})
	if data, err := os.ReadFile(filepath.Join(nonGit, "non-git-result")); err != nil || string(data) != "fixture" {
		t.Fatalf("non-Git execution directory: %q %v", data, err)
	}
	for _, id := range []string{job.ID, failed.ID} {
		if _, err := os.Stat(filepath.Join(state, "worktrees", id)); !os.IsNotExist(err) {
			t.Fatalf("unexpected runner-created worktree: %v", err)
		}
	}
}
