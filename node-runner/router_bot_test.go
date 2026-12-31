package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestWorkerTaskOnly(t *testing.T) {
	c, j, exe := localFixture(t, "codex", `cat > "$0.input"
echo '{"type":"thread.started","thread_id":"original"}'
echo '{"type":"item.completed","item":{"type":"agent_message","text":"{\"type\":\"device_question\",\"kind\":\"decision\",\"title\":\"选择\",\"summary\":\"请选择\",\"allow_custom_input\":true}"}}'
echo '{"type":"turn.completed"}'`)
	conn, frames := workerSocket(t)
	j.Task = "仅核对报告。"
	for _, want := range []string{j.Task, "只核第二项", "再核第三项"} {
		if want != j.Task {
			j.ResumeHistory = append(j.ResumeHistory, protocol.WorkerDecisionPayload{QuestionID: want, OptionID: "custom", CustomInput: want})
		}
		q := runJob(t.Context(), c, &cache{}, conn, j)
		requireFrame(t, frames, protocol.WorkerRunning, j.ID)
		if q == nil || q.SessionRef != "original" {
			t.Fatal("missing session")
		}
		got, err := os.ReadFile(exe + ".input")
		if err != nil || string(got) != want {
			t.Fatalf("unexpected worker input: %d bytes, %v", len(got), err)
		}
		j.SessionRef = "original"
	}
	if _, err := os.Stat(filepath.Join(c.StateDir, "router-bot")); !os.IsNotExist(err) {
		t.Fatal("obsolete router state created")
	}
}

func TestNativeResume(t *testing.T) {
	history := []protocol.WorkerDecisionPayload{{QuestionID: "first", OptionID: "custom", CustomInput: "bot-5"}, {Guidance: "read only"}, {OptionID: "b", OptionLabel: "第二项"}}
	if decisionContext(history) != "bot-5\nread only\n第二项" || confirmedTaskDirectory(history) != "" {
		t.Fatal("answers or cwd changed")
	}
}

func TestOneTimeDirectorySelectionRejectsStateAndRoot(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(base, "state")
	project := filepath.Join(base, "project")
	for _, dir := range []string{state, project} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(base, "escape")
	if err := os.Symlink(state, link); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", base, state, link} {
		if _, err := validateSafePath(state, path); err == nil {
			t.Fatalf("unsafe path %s", path)
		}
	}
	q := directoryDecision(project)
	if !q.AllowCustomInput || q.Options[0].ID != chooseTaskDirectory {
		t.Fatal(q)
	}
	history := []protocol.WorkerDecisionPayload{{OptionID: chooseTaskDirectory, CustomInput: project}}
	approved := confirmedTaskDirectory(history)
	if real, err := validateSafePath(state, approved); err != nil || real != project {
		t.Fatalf("selected path: %q %v", real, err)
	}
	if confirmedTaskDirectory(nil) != "" {
		t.Fatal("implicit permission")
	}
}

func TestSuspendedGitTargetRetainsChangesOnResume(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state, repo := filepath.Join(base, "state"), filepath.Join(base, "repo")
	for _, dir := range []string{state, repo} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", repo}, args...)...)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, b, err)
		}
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(repo, "fixture.txt"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "fixture.txt")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "fixture")
	c := config{StateDir: state}
	j := protocol.Job{ID: strings.Repeat("a", 32), Path: repo}
	tree, _, err := resolveTaskDir(c, j)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(tree, "fixture.txt"), []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{OptionID: "retry"}}
	resumed, _, err := resolveTaskDir(c, j)
	if err != nil || resumed != tree {
		t.Fatalf("resume %q %v", resumed, err)
	}
	b, err := os.ReadFile(filepath.Join(resumed, "fixture.txt"))
	if err != nil || string(b) != "partial" {
		t.Fatalf("lost partial work: %q %v", b, err)
	}
	if resumed != repo {
		t.Fatal("resume did not use original target")
	}
	if _, err := os.Stat(filepath.Join(state, "worktrees")); !os.IsNotExist(err) {
		t.Fatalf("unexpected runner worktree: %v", err)
	}

}

func TestRunJobQuestionAndPermissionFailure(t *testing.T) {
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state, repo := filepath.Join(base, "state"), filepath.Join(base, "repo")
	for _, dir := range []string{state, repo} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	// This fixture is not an actual installed agent and uses no credentials.
	executable := filepath.Join(base, "fixture-agent")
	raw := `{"type":"worker_question","kind":"decision","title":"选择","summary":"需要确认","options":[{"id":"retry","label":"继续","style":"primary"}]}`
	script := "#!/bin/sh\nprintf '%s\\n' '" + raw + "'\n"
	if err := os.WriteFile(executable, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	received := make(chan protocol.Message, 8)
	done := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(done)
		up := websocket.Upgrader{}
		ws, err := up.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		for {
			var m protocol.Message
			if ws.ReadJSON(&m) != nil {
				return
			}
			received <- m
		}
	}))
	defer server.Close()
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(server.URL, "http", "ws", 1), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { ws.Close(); <-done }()
	c := config{UserID: strings.Repeat("a", 32), NodeID: "fixture", StateDir: state, Engines: map[string]engine{"zcode": {Executable: executable}}}
	conn := testConnection(ws)
	j := protocol.Job{ID: strings.Repeat("b", 32), NodeID: c.NodeID, UserID: c.UserID, Engine: "zcode", Task: "fixture", Path: repo}
	cache := &cache{}
	q := runJob(context.Background(), c, cache, conn, j)
	if q == nil || q.Kind != "decision" {
		t.Fatalf("decision: %+v", q)
	}
	conn.questionWorker(j.ID, j.AttemptID(), q)
	if m := <-received; m.Type != protocol.WorkerRunning {
		t.Fatal(m)
	}
	if m := <-received; m.Type != protocol.WorkerQuestion || m.Question.Kind != "decision" {
		t.Fatal(m)
	}
	if err := conn.heartbeat(protocol.Message{}); err != nil {
		t.Fatal(err)
	}
	if m := <-received; m.ActiveWorkerIDs == nil || len(*m.ActiveWorkerIDs) != 1 || (*m.ActiveWorkerIDs)[0] != j.ID {
		t.Fatalf("waiting worker no longer active: %+v", m)
	}
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nprintf '~/Documents: Permission denied\\n' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	checkFailedAccess := func() {
		t.Helper()
		if q := runJob(t.Context(), c, cache, conn, j); q != nil {
			t.Fatal("dead process left an actionable approval")
		}
		requireFrame(t, received, protocol.WorkerRunning, j.ID)
		m := requireFrame(t, received, protocol.WorkerResult, j.ID)
		if m.Status != "failed" || m.Failure == nil || m.Failure.Code != "workspace_permission_denied" && m.Failure.Code != "access_denied" || strings.Contains(m.Log, home) || strings.Contains(m.Log, "/Desktop") || strings.Contains(m.Log, "/Documents") {
			t.Fatal("lost denial or disclosed a private path")
		}
	}
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{OptionID: "retry"}}
	checkFailedAccess()
	// A node with no legacy allowed_repos runs in a private empty workspace without prompting
	// for a directory, and still reports OS permission errors without exposing paths.
	t.Setenv("PAICO_WORKSPACES_DIR", filepath.Join(base, "workspaces"))
	j.Path = ""
	j.ResumeHistory = nil
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nprintf 'ls: ~/Desktop: Operation not permitted\\n' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	checkFailedAccess()
	// A missing explicit path still triggers a one-time directory confirmation card.
	j.Path = filepath.Join(repo, "missing-dir")
	q = runJob(context.Background(), c, cache, conn, j)
	if q == nil || q.Options[0].ID != chooseTaskDirectory {
		t.Fatalf("missing path decision: %+v", q)
	}
	if m := <-received; m.Type != protocol.WorkerRunning {
		t.Fatal(m)
	}
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{OptionID: chooseTaskDirectory, CustomInput: repo}}
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nprintf '~/Documents: Permission denied\\n' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	checkFailedAccess()
}

func TestStructuredWorkerSuspension(t *testing.T) {
	t.Setenv("HOME", "/Users/alice")
	raw := `{"type":"worker_question","kind":"decision","title":"请选择","summary":"选择文件夹","options":[{"id":"retry","label":"重试","style":"primary"},{"id":"cancel","label":"取消","style":"danger"}]}`
	for _, kind := range []string{"codex", "claude", "agy", "zcode"} {
		s := newWorkerSummary(kind, nil, "")
		var event any
		switch kind {
		case "codex":
			event = map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": raw}}
		case "claude":
			event = map[string]any{"type": "result", "result": raw}
		case "agy":
			event = map[string]any{"event": "result", "result": map[string]string{"conversation_id": "fixture-conversation", "status": "SUCCESS", "response": raw}}
		default:
			_ = json.Unmarshal([]byte(raw), &event)
		}
		data, _ := json.Marshal(event)
		s.event(data)
		if s.question == nil || s.question.Kind != "decision" || len(s.question.Options) != 2 {
			t.Fatalf("%s: %+v", kind, s.question)
		}
	}
	for _, diagnostic := range []string{"ls: /Users/alice/Desktop: Operation not permitted", "EACCES: access", "Permission denied"} {
		if accessFailure(diagnostic) == "" {
			t.Fatal("permission failure was not classified")
		}
	}
	if path := extractBlockedPath("ls: /Users/alice/Desktop: Operation not permitted", ""); path != "/Users/alice/Desktop" {
		t.Fatal("lost local path needed for privacy classification")
	}
	if accessFailure("unknown failure") != "" {
		t.Fatal("unknown failure misclassified")
	}
	if questionFromText("prefix "+raw) == nil {
		t.Fatal("missed embedded question")
	}
	history := []protocol.WorkerDecisionPayload{{QuestionID: "a", OptionID: "retry", CustomInput: "确认"}}
	if !strings.Contains(decisionContext(history), "确认") {
		t.Fatal("missing resume history")
	}
}

func TestPermissionDiagnosticsExcludeGuardrail(t *testing.T) {
	const protected = "read: /project/.git: Permission denied: protected node files or credentials"
	const identityChanged = "read: /project/file: Permission denied: file identity changed"
	const fallback = "/approved"
	for _, tc := range []struct {
		name, diagnostic, blocked string
	}{
		{"protected", protected, ""},
		{"identity changed", identityChanged, ""},
		{"case insensitive", strings.ToUpper(protected), ""},
		{"guardrail lines only", protected + "\n" + identityChanged, ""},
		{"guardrail marker on the same line", protected + "; EACCES", ""},
		{"operation not permitted", "ls: /actual/Desktop: Operation not permitted", "/actual/Desktop"},
		{"EACCES", "EACCES: access /actual/Documents", "/actual/Documents"},
		{"permission denied", "/actual/Downloads: Permission denied", "/actual/Downloads"},
		{"read-only file system", "/actual/Volume: Read-only file system", ""},
		{"mixed guardrail first", protected + "\nls: /actual/Desktop: Operation not permitted", "/actual/Desktop"},
		{"mixed guardrail last", "/actual/Documents: Permission denied\n" + identityChanged, "/actual/Documents"},
		{"mixed with fallback", protected + "\nEACCES: access\n" + identityChanged, fallback},
		{"mixed CRLF", identityChanged + "\r\n/actual/Volume: Read-only file system\r\n" + protected, ""},
		{"mixed long diagnostic", protected + strings.Repeat("!", 5000) + "\n/actual/Desktop: Permission denied", "/actual/Desktop"},
		{"JSON tool guardrail", `{"content":[{"type":"text","text":"Permission denied: file identity changed"}]}`, ""},
		{"JSON tool separate text blocks", `{"content":[{"type":"text","text":"read: /project/.git: Permission denied: protected node files or credentials"},{"type":"text","text":"ls: /actual/Desktop: Operation not permitted"}]}`, "/actual/Desktop"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := hasPermissionError(tc.diagnostic); got != (tc.blocked != "") {
				t.Fatalf("hasPermissionError = %v", got)
			}
			s := newWorkerSummary("claude", nil, "")
			s.toolOutcome("read", tc.diagnostic, true)
			recorded := s.lastToolPermission
			if tc.blocked == "" {
				if accessFailure(tc.diagnostic) != "" || recorded != "" {
					t.Fatal("unexpected permission diagnostic")
				}
				if got := extractBlockedPath(tc.diagnostic, fallback); got != fallback {
					t.Fatalf("guardrail path selected: %q", got)
				}
				return
			}
			if recorded != "access_denied" && recorded != "workspace_permission_denied" {
				t.Fatal("retained a raw diagnostic or failed to record the denial")
			}
			if got := extractBlockedPath(tc.diagnostic, fallback); got != tc.blocked {
				t.Fatalf("blocked path: %q, want %q", got, tc.blocked)
			}
		})
	}
}
