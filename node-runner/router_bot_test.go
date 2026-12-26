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

func TestRouterMemoryTemplateRefresh(t *testing.T) {
	state := t.TempDir()
	dir, err := ensureRouterBotDir(state)
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(state, "router-bot") {
		t.Fatal(dir)
	}
	info, err := os.Stat(dir)
	if err != nil || info.Mode().Perm() != 0700 {
		t.Fatalf("memory dir: %v %v", info, err)
	}
	topics := filepath.Join(dir, "memory")
	info, err = os.Lstat(topics)
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
		t.Fatalf("topics dir: %v %v", info, err)
	}
	const topicText = "deployment notes"
	topic := filepath.Join(topics, "deploy.md")
	if err = os.WriteFile(topic, []byte(topicText), 0600); err != nil {
		t.Fatal(err)
	}
	memory := filepath.Join(dir, "MEMORY.md")
	initial, err := os.ReadFile(memory)
	if err != nil || string(initial) != routerMemory || !strings.Contains(string(initial), "YYYY-MM-DD") || !strings.Contains(string(initial), "memory/<topic>.md") {
		t.Fatalf("initial index: %q %v", initial, err)
	}
	const saved = "# 已有记忆\n\n- 2026-01-01 本机项目路径映射\n"
	if err = os.WriteFile(memory, []byte(saved), 0600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	_, context, err := routerContextFor(config{StateDir: state, Name: "我的电脑"}, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, rule := range []string{"Device name: \"我的电脑\"", "Device memory directory:", "system user", "starting directory only", "no approval", "symlinks", "runtime config or internal state", "persist or forward credential values", "location hints", "destructive", "OS denial", "device_question", `"type":"device_blocked","reason":`, "memory/<topic>.md"} {
		if !strings.Contains(context, rule) {
			t.Fatalf("missing Worker rule %q", rule)
		}
	}
	if strings.Contains(context, "worker_question") || strings.Contains(context, "不是派派") {
		t.Fatal("internal role leaked")
	}
	for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || len(b) != 0 {
			t.Fatalf("%s: %q %v", name, b, err)
		}

	}
	if b, err := os.ReadFile(memory); err != nil || string(b) != saved {
		t.Fatalf("memory overwritten: %q %v", b, err)
	}
	if b, err := os.ReadFile(topic); err != nil || string(b) != topicText {
		t.Fatalf("topic overwritten: %q %v", b, err)
	}
	for _, line := range strings.Split(routerRules, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "{") && questionFromText(line) == nil {
			t.Fatal("invalid fixed question JSON")
		}
	}
	for _, kind := range []string{"codex", "claude", "agy", "zcode"} {
		j := protocol.Job{Engine: kind, Task: context + "\n测试任务"}
		prompt := workerPrompt(j, nil)
		if strings.Contains(prompt, "background task executor") {
			t.Fatal("duplicate identity")
		}
		if !strings.Contains(prompt, saved) {
			t.Fatalf("%s lost shared memory", kind)
		}
		if strings.Count(prompt, routerRules) != 1 || strings.Contains(prompt, "You execute background tasks on this device") {
			t.Fatalf("%s duplicated rules", kind)
		}
	}
}

func TestNativeResume(t *testing.T) {
	history := []protocol.WorkerDecisionPayload{{QuestionID: "first", OptionID: "custom", CustomInput: "bot-5"}}
	resume := decisionContext(history)
	for _, stale := range []string{"Only assigned bindings", "private paths", "permission gaps", "Authorization: kind=permission", "No new permissions."} {
		if strings.Contains(routerRules+resume, stale) {
			t.Errorf("stale rule: %s", stale)
		}
	}
	if !strings.Contains(resume, "bot-5") || !strings.Contains(resume, "Continue") || strings.Contains(resume, "grants no permissions") || confirmedTaskDirectory(history) != "" {
		t.Fatal("answer lost or changed cwd")
	}
	steer := decisionContext(append(history, protocol.WorkerDecisionPayload{Guidance: "read only"}))
	if !strings.Contains(steer, "read only") || !strings.Contains(steer, "guidance grants no permissions") {
		t.Fatal("unscoped guidance")
	}
}

func TestRouterMemoryRejectsSymlink(t *testing.T) {
	state := t.TempDir()
	if err := os.Symlink(t.TempDir(), filepath.Join(state, "router-bot")); err != nil {
		t.Fatal(err)
	}
	if _, err := ensureRouterBotDir(state); err == nil {
		t.Fatal("symlink router directory accepted")
	}
}

func TestRouterTopicDirectoryRejectsNonDirectory(t *testing.T) {
	for _, kind := range []string{"symlink", "file"} {
		t.Run(kind, func(t *testing.T) {
			state := t.TempDir()
			router := filepath.Join(state, "router-bot")
			if err := os.Mkdir(router, 0700); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(router, "memory")
			var err error
			if kind == "symlink" {
				err = os.Symlink(t.TempDir(), path)
			} else {
				err = os.WriteFile(path, []byte("fixture"), 0600)
			}
			if err != nil {
				t.Fatal(err)
			}
			if _, err = ensureRouterBotDir(state); err == nil {
				t.Fatalf("%s topic directory accepted", kind)
			}
		})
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
	conn.questionWorker(j.ID, q)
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
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nprintf 'EACCES: Permission denied\\n' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{OptionID: "retry"}}
	q = runJob(context.Background(), c, cache, conn, j)
	if q == nil || q.Kind != "permission" || q.BlockedPath != repo {
		t.Fatalf("permission: %+v", q)
	}
	if m := <-received; m.Type != protocol.WorkerRunning {
		t.Fatal(m)
	}
	// A node with no legacy allowed_repos runs in a private empty workspace without prompting
	// for a directory, and still extracts the blocked path from OS permission errors.
	j.Path = ""
	j.ResumeHistory = nil
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nprintf 'ls: /Users/test/Desktop: Operation not permitted\\n' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	q = runJob(context.Background(), c, cache, conn, j)
	if q == nil || q.Kind != "permission" || q.BlockedPath != "/Users/test/Desktop" {
		t.Fatalf("direct router-bot permission card: %+v", q)
	}
	if m := <-received; m.Type != protocol.WorkerRunning {
		t.Fatal(m)
	}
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
	if err := os.WriteFile(executable, []byte("#!/bin/sh\nprintf 'EACCES: Permission denied\\n' >&2\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	q = runJob(context.Background(), c, cache, conn, j)
	if q == nil || q.Kind != "permission" || q.BlockedPath != repo {
		t.Fatalf("confirmed path: %+v", q)
	}
	if m := <-received; m.Type != protocol.WorkerRunning {
		t.Fatal(m)
	}
}

func TestStructuredWorkerSuspension(t *testing.T) {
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
	for _, diagnostic := range []string{"ls: /approved/Desktop: Operation not permitted", "EACCES: access", "Permission denied"} {
		q := permissionQuestion(diagnostic, "/approved/Desktop")
		if q == nil || q.Kind != "permission" || q.Options[0].ID != "retry" || q.BlockedPath != "/approved/Desktop" {
			t.Fatalf("%+v", q)
		}
	}
	if q := permissionQuestion("ls: /Users/alice/Desktop: Operation not permitted", ""); q == nil || q.BlockedPath != "/Users/alice/Desktop" {
		t.Fatalf("failed to extract blocked path from diagnostic: %+v", q)
	}
	if permissionQuestion("unknown failure", "/approved") != nil {
		t.Fatal("unexpected suspension")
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
		{"read-only file system", "/actual/Volume: Read-only file system", "/actual/Volume"},
		{"mixed guardrail first", protected + "\nls: /actual/Desktop: Operation not permitted", "/actual/Desktop"},
		{"mixed guardrail last", "/actual/Documents: Permission denied\n" + identityChanged, "/actual/Documents"},
		{"mixed with fallback", protected + "\nEACCES: access\n" + identityChanged, fallback},
		{"mixed CRLF", identityChanged + "\r\n/actual/Volume: Read-only file system\r\n" + protected, "/actual/Volume"},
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
			recorded := s.permissionDiagnostic()
			q := permissionQuestion(tc.diagnostic, fallback)
			recordedQuestion := permissionQuestion(recorded, fallback)
			if tc.blocked == "" {
				if q != nil || recordedQuestion != nil || len(s.permissionFailures) != 0 {
					t.Fatalf("guardrail rejection requested OS permission: %+v, %+v", q, recordedQuestion)
				}
				if got := extractBlockedPath(tc.diagnostic, fallback); got != fallback {
					t.Fatalf("guardrail path selected: %q", got)
				}
				return
			}
			if q == nil || q.Kind != "permission" || q.BlockedPath != tc.blocked {
				t.Fatalf("OS permission question: %+v", q)
			}
			if recordedQuestion == nil || recordedQuestion.BlockedPath != tc.blocked {
				t.Fatalf("recorded OS permission question: %+v (diagnostic %q)", recordedQuestion, recorded)
			}
		})
	}
}

func TestOversizedRouterMemoryDoesNotBlockTask(t *testing.T) {
	state := t.TempDir()
	dir, err := ensureRouterBotDir(state)
	if err != nil {
		t.Fatal(err)
	}
	body := "最新工程 /Users/alice/project\n" + strings.Repeat("旧", 40<<10)
	file := filepath.Join(dir, "MEMORY.md")
	if err = os.WriteFile(file, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
	_, rules, err := routerContextFor(config{StateDir: state, Name: "fixture"}, false)
	if err != nil || !strings.Contains(rules, "最新工程 /Users/alice/project") || !strings.Contains(rules, "MEMORY.md") || len(rules) > 10<<10 || strings.Contains(rules, "�") {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(file)
	if err != nil || string(raw) != body {
		t.Fatal("oversized memory was modified")
	}
}
