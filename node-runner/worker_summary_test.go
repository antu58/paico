package main

import (
	"context"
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

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestWorkerCodexDeliveryEvidence(t *testing.T) {
	const failedPatch = `{"type":"item.completed","item":{"type":"file_change","status":"failed","changes":[{"path":"guide.md","kind":"add"}]}}`
	const repairedPatch = `{"type":"item.completed","item":{"type":"file_change","status":"completed","changes":[{"path":"'"$PWD"'/guide.md","kind":"add"}]}}`
	const bwrap = `{"type":"item.completed","item":{"type":"command_execution","command":"check","status":"failed","exit_code":1,"aggregated_output":"bwrap: No permissions to create a new namespace"}}`
	const retry = `{"type":"item.completed","item":{"type":"command_execution","command":"check","status":"completed","exit_code":0}}`
	const denied = `{"type":"item.completed","item":{"type":"command_execution","command":"check","status":"failed","exit_code":1,"aggregated_output":"approval request failed"}}`
	const final = `{"type":"item.completed","item":{"type":"agent_message","text":"已完成"}}`
	const question = `{"type":"item.completed","item":{"type":"agent_message","text":"{\"type\":\"worker_question\",\"kind\":\"permission\",\"title\":\"授权\",\"summary\":\"请确认\",\"options\":[{\"id\":\"retry\",\"label\":\"继续\"}]}"}}`
	for _, tc := range []struct {
		name, events, stderr, want string
	}{
		{"no write", failedPatch, "", writeFailure},
		{"patch approval", strings.Replace(failedPatch, `"changes"`, `"error":"approval request failed","changes"`, 1), "", approvalFailure},
		{"unrelated read", failedPatch + "\n" + retry, "", writeFailure},
		{"unrelated edit", failedPatch + "\n" + strings.Replace(repairedPatch, "guide.md", "other.md", 1), "", writeFailure},
		{"patch recovery", failedPatch + "\n" + repairedPatch, "", ""},
		{"different directory", failedPatch + "\n" + strings.Replace(repairedPatch, `'"$PWD"'`, "/workspace", 1), "", writeFailure},
		{"later failure", repairedPatch + "\n" + failedPatch, "", writeFailure},
		{"sandbox", bwrap, "", sandboxFailure},
		{"repaired command", bwrap + "\n" + retry, "", ""},
		{"approval", denied, "", approvalFailure},
		{"denied tool", `{"type":"item.completed","item":{"type":"mcp_tool_call","status":"denied"}}`, "", approvalFailure},
		{"no approval card", denied + "\n" + question, "", approvalFailure},
		{"unrelated exec warning", "", "private fixture: not supported in exec", ""},
		{"unrelated approval warning", "", "warning: interactive approval is unavailable", ""},
		{"sandbox probe warning", "", "warning: bwrap: falling back", ""},
		{"recovered approval", denied + "\n" + retry, "warning: approval denied", ""},
		{"unanswered permission object", question, "", "approval_unavailable"},
		{"failed summary", strings.Replace(final, "已完成", "执行失败。沙箱仍无法启动，未创建任何文件。", 1), "", "执行失败。沙箱仍无法启动，未创建任何文件。"},
		{"failed creation", strings.Replace(final, "已完成", "创建失败，文件未写入。", 1), "", "创建失败，文件未写入。"},
		{"failed task", strings.Replace(final, "已完成", "任务失败。工作区沙箱无法启动。", 1), "", "任务失败。工作区沙箱无法启动。"},
		{"historical failure", strings.Replace(final, "已完成", "创建失败，重试成功，已核对文件。", 1), "", ""},
		{"quote", strings.Replace(final, "已完成", "说明文档中的“任务失败”提示已更新。", 1), "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := tc.events
			if !strings.Contains(events, "agent_message") {
				events += "\n" + final
			}
			events += "\n" + `{"type":"turn.completed"}`
			script := "printf '%s\\n' '" + events + "'\nprintf '%s' '" + tc.stderr + "' >&2"
			c, j, _ := localFixture(t, "codex", script)
			conn, frames := workerSocket(t)
			if q := runJob(t.Context(), c, &cache{}, conn, j); q != nil {
				t.Fatal("unexpected retry card")
			}
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if tc.want == "approval_unavailable" || tc.want == approvalFailure || tc.want == writeFailure || tc.want == sandboxFailure {
				if result.Status != "failed" || result.Failure == nil || result.Failure.Code != tc.want || result.Failure.SuggestedAction == "" {
					t.Fatal("expected terminal failure with a next step")
				}
				return
			}
			if tc.want != "" && (result.Status != "failed" || result.Log != tc.want) || tc.want == "" && result.Status != "succeeded" {
				t.Fatalf("got %s %q", result.Status, result.Log)
			}
		})
	}
}

func TestAgyTerminalFailureStatus(t *testing.T) {
	s := newWorkerSummary("agy", nil, "")
	s.event([]byte(`{"event":"result","result":{"conversation_id":"fixture-conversation","status":"SUCCESS","exit_code":5,"response":"output file missing"}}`))
	if !s.failed || s.exitCode != 5 || s.summary != "output file missing" {
		t.Fatal("structured failure lost")
	}
	s.event([]byte(`{"event":"result","result":{"conversation_id":"fixture-conversation","status":"SUCCESS","response":"**执行状态**：失败，退出码 1"}}`))
	if protocol.WorkerSummaryFailure(s.summary) != s.summary || s.summary == "" {
		t.Fatal("normal CLI turn hid business failure")
	}
}

func TestWorkerTerminalExitEvidence(t *testing.T) {
	for _, tc := range []struct{ event, expected string }{
		{`{"type":"worker_result","exit_code":17,"summary":"**结果**：执行失败，目录不存在"}`, "Exit code: 17\n**结果**：执行失败，目录不存在"},
		{`{"type":"worker_result","summary":"执行状态：失败，退出码 1，未找到文件"}`, "执行状态：失败，退出码 1，未找到文件"},
	} {
		c, j, _ := localFixture(t, "zcode", "printf '%s\\n' '"+tc.event+"'")
		conn, frames := workerSocket(t)
		runJob(t.Context(), c, &cache{}, conn, j)
		requireFrame(t, frames, protocol.WorkerRunning, j.ID)
		result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
		if result.Status != "failed" || result.Log != tc.expected {
			t.Fatal("lost terminal evidence", result.Status, result.Log)
		}
	}
}

func TestWorkerPrivateStderrOnlyKeepsFixedDiagnostics(t *testing.T) {
	for _, tc := range []struct{ marker, want string }{
		{"approval request failed", approvalFailure}, {"not supported in exec", ""},
		{"bwrap:", ""}, {"No permissions to create a new namespace", sandboxFailure},
	} {
		var stderr boundedProbeOutput
		for _, b := range []byte("private fixture " + tc.marker + " private tail") {
			if _, err := stderr.Write([]byte{b}); err != nil {
				t.Fatal(err)
			}
		}
		if code := environmentFailure(stderr.buf.String()); code != tc.want {
			t.Fatal("misclassified or leaked diagnostic")
		}
	}
}

func TestWorkerFinalSummary(t *testing.T) {
	const final = "Final result [redacted] and [redacted]"
	codexEvents := `{"type":"item.completed","item":{"type":"agent_message","text":"intermediate"}}
{"type":"item.started","item":{"type":"command_execution","command":"private command"}}
{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"private stdout"}}
{"type":"item.completed","item":{"type":"agent_message","text":"Final result local-login-token and local-provider-key"}}
{"type":"turn.completed","usage":{"input_tokens":123}}
`
	for _, tc := range []struct{ engine, output string }{
		{"codex", codexEvents},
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
		if !utf8.ValidString(s.summary) || len(s.summary) > protocol.MaxWorkerSummaryBytes || !strings.Contains(s.summary, "\n…\n") || !strings.HasSuffix(s.summary, "结果") || utf8.RuneCountInString(s.summary) != protocol.MaxWorkerSummaryChars || reportText(t, s.report) != strings.Repeat("结果", 5000) {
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
		for _, engine := range []string{"claude", "codex", "agy", "zcode"} {
			s := newWorkerSummary(engine, nil, "")
			_, _ = s.Write([]byte("private stdout\n" + `{"type":"item.completed","item":{"type":"command_execution","aggregated_output":"private command"}}`))
			s.flush()
			if s.summary != "" {
				t.Fatal("unstructured or tool output was accepted")
			}
		}
		s := newWorkerSummary("claude", nil, "")
		_, _ = s.Write([]byte(`{"type":"result","is_error":true,"result":"private provider error"}`))
		s.flush()
		if !s.failed || s.summary != "" {
			t.Fatal("CLI failure diagnostics must not become a summary")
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
	for _, name := range []string{"git", "sleep", "cat"} {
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
		"case \"$(cat)\" in *fixture-failure*) printf 'private failure details\\n' >&2; exit 7;; esac\n" +
		"printf '%s\\n' '{\"type\":\"result\",\"result\":\"fixture final answer login-secret\"}'\n"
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
[ "$1" = --output-format ] && [ "$2" = stream-json ] && [ "$3" = --dangerously-skip-permissions ] && [ "$4" = --model ] && [ "$5" = gemini-fixture ] && [ "$6" = --effort ] && [ "$7" = max ] && [ "$8" = --new-project ] || exit 9
[ "$9" = --input-format=stream-json ] || exit 9
case "$(cat)" in *skill-cache*SKILL.md*) ;; *) exit 9;; esac
[ ! -e .gemini ] && [ ! -e .agents ] || exit 9
printf 'fixture' > non-git-result
printf '%s\n' 'private tool transcript' '{"event":"init","conversation_id":"fixture-conversation"}' '{"event":"result","result":{"conversation_id":"fixture-conversation","status":"SUCCESS","response":"Agy final fixture"}}'
`, 0700)
	user, worker := strings.Repeat("a", 32), strings.Repeat("b", 32)
	skill := protocol.Skill{ID: strings.Repeat("c", 32), Version: 1, Hash: hash([]byte("fixture reference"))}
	job := protocol.Job{ID: worker, UserID: user, NodeID: "fixture", Engine: "claude", Path: repo, Task: "fixture", Skills: []protocol.Skill{skill}}
	t.Cleanup(func() { _ = os.Chmod(filepath.Join(state, "skill-cache", skill.ID, "1"), 0700) })
	var upgrader websocket.Upgrader
	sockets := make(chan *websocket.Conn, 1)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	c := config{Server: server.URL, UserID: user, NodeID: "fixture", StateDir: state, Engines: map[string]engine{"claude": {Executable: fixture}}}
	done := make(chan error, 1)
	go func() { done <- connectWithTokens(ctx, c, newTokenSource("login-secret"), &nodeTelemetry{}, idleLoad) }()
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
	if m := read(); m.Type != "register" || !m.NativeExecution || !m.WorkerLiveProgressSupported || m.OSVersion == "" || m.OSVersion != cachedOSVersion() || m.AgentProbes == nil || !slices.Contains(m.Engines, "agy") {
		t.Fatalf("registration: %+v", m)
	}
	send(protocol.Message{Type: "registered", NativeExecution: true, NodeID: job.NodeID, UserID: user})
	// The initial asynchronous enrichment sends an immediate heartbeat
	// before the regular liveness ticker.
	if m := read(); m.Type != "heartbeat" || m.ActiveWorkerIDs == nil || len(*m.ActiveWorkerIDs) != 0 {
		t.Fatalf("unexpected initial enrichment frame: %+v", m)
	}
	legacy := job
	legacy.ID, legacy.Path = strings.Repeat("9", 32), ""
	for _, typ := range []string{"dispatch", protocol.WorkerResume} {
		send(protocol.Message{Type: typ, WorkerID: legacy.ID, Job: &legacy})
		if m := read(); m.Type != protocol.WorkerResult || m.WorkerID != legacy.ID || m.Failure == nil || m.Failure.Code != "device_update_required" {
			t.Fatal("unmarked empty path reached execution", m.Type)
		}
	}
	job.NativeExecution = true
	send(protocol.Message{Type: "dispatch", Job: &job})
	if m := read(); m.Type != protocol.WorkerRunning || m.WorkerID != worker || m.Log != "" {
		t.Fatalf("unexpected running frame: %+v", m)
	}
	if m := read(); m.Type != "heartbeat" || m.OSVersion != cachedOSVersion() || m.ActiveWorkerIDs == nil || len(*m.ActiveWorkerIDs) != 1 || (*m.ActiveWorkerIDs)[0] != worker || m.Log != "" {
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
	if m := read(); m.Type != "heartbeat" || m.OSVersion != cachedOSVersion() || m.ActiveWorkerIDs == nil || len(*m.ActiveWorkerIDs) != 0 || m.Log != "" {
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
