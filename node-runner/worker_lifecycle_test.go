package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

func localFixture(t *testing.T, kind, script string) (config, protocol.Job, string) {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state, dir := filepath.Join(root, "state"), filepath.Join(root, "project")
	for _, p := range []string{state, dir} {
		if err = os.Mkdir(p, 0700); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(root, "fixture-agent")
	if err = os.WriteFile(file, []byte("#!/bin/sh\n"+script+"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	c := config{StateDir: state, UserID: strings.Repeat("a", 32), NodeID: "node", Engines: map[string]engine{kind: {Executable: file}}}
	j := protocol.Job{ID: strings.Repeat("b", 32), UserID: c.UserID, NodeID: c.NodeID, Engine: kind, Task: "fixture", Path: dir}
	return c, j, file
}

func requireFrame(t *testing.T, frames <-chan protocol.Message, kind, id string) protocol.Message {
	t.Helper()
	select {
	case m := <-frames:
		if m.Type != kind || id != "" && m.WorkerID != id {
			t.Fatalf("unexpected frame %#v", m)
		}
		return m
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for worker frame")
	}
	return protocol.Message{}
}

func TestZeroExitRequiresValidCompletion(t *testing.T) {
	for _, tc := range []struct {
		name, script, status string
		permission           bool
	}{
		{"failed process permission", "printf 'Permission denied\n' >&2\nexit 7", "", true},
		{"failed process guardrail", "printf 'Permission denied: protected node files or credentials\n' >&2\nexit 7", "failed", false},
		{"structured failure", "printf '%s\n' '{\"type\":\"worker_result\",\"failed\":true,\"summary\":\"Permission denied\"}'", "", true},
		{"structured guardrail failure", "printf '%s\n' '{\"type\":\"worker_result\",\"failed\":true,\"summary\":\"Permission denied: file identity changed\"}'", "failed", false},
		{"success quoting permission", "printf '%s\n' '{\"type\":\"worker_result\",\"summary\":\"Documentation quotes Permission denied\"}'", "succeeded", false},
		{"success diagnostic text", "printf 'Permission denied\n' >&2\nprintf '%s\n' '{\"type\":\"worker_result\",\"summary\":\"Documentation complete\"}'", "succeeded", false},
		{"empty", "exit 0", "failed", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, j, _ := localFixture(t, "zcode", tc.script)
			conn, frames := workerSocket(t)
			q := runJob(context.Background(), c, &cache{}, conn, j)
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if tc.permission {
				if q == nil || q.Kind != "permission" {
					t.Fatalf("expected permission card: %+v", q)
				}
				return
			}
			if q != nil {
				t.Fatal(q)
			}
			result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if result.Status != tc.status {
				t.Fatal(result)
			}
		})
	}
}

func TestRunJobPiPermissionDiagnostics(t *testing.T) {
	const protected = "read: /project/.git: Permission denied: protected node files or credentials"
	const identityChanged = "read: /project/file: Permission denied: file identity changed"
	const osError = "ls: /actual/Desktop: Operation not permitted"
	const summary = "Completed the requested report."
	srv := piModelFixture(t, func(piRequest) (map[string]any, string) {
		t.Error("fixture unexpectedly requested a model completion")
		return piText(summary)
	}, "", "")
	defer srv.Close()
	for _, tc := range []struct {
		name, diagnostic, blocked string
		messageOnly               bool
	}{
		{"protected", protected, "", false},
		{"identity changed", identityChanged, "", false},
		{"message-only guardrail", protected, "", true},
		{"mixed tool result", protected + "\n" + osError, "/actual/Desktop", false},
		{"mixed message-only result", osError + "\n" + identityChanged, "/actual/Desktop", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			start := `{"type":"tool_execution_start","toolCallId":"read","toolName":"read","args":{"path":"/project/.git"}}`
			content := fmt.Sprintf(`[{"type":"text","text":%q}]`, tc.diagnostic)
			end := fmt.Sprintf(`{"type":"tool_execution_end","toolCallId":"read","toolName":"read","isError":true,"result":{"content":%s}}`, content)
			message := fmt.Sprintf(`{"type":"message_end","message":{"role":"toolResult","toolCallId":"read","isError":true,"content":%s}}`, content)
			final := fmt.Sprintf(`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":%q}]}}`, summary)
			// A real subprocess with synthetic Pi JSONL and session history
			// exercises runJob even when bundled-Pi integration tests are skipped.
			script := "printf '%s\\n' '{\"type\":\"message\",\"message\":{\"role\":\"assistant\",\"content\":[{\"type\":\"text\",\"text\":\"completed\"}]}}' > \"$PI_CODING_AGENT_SESSION_DIR/fixture.jsonl\"\n"
			events := []string{start, message, final}
			if !tc.messageOnly {
				events = []string{start, end, message, final}
			}
			for _, event := range events {
				script += "printf '%s\\n' '" + event + "'\n"
			}
			c, j, _ := localFixture(t, "pi", script)
			c.Server = srv.URL
			conn, frames := workerSocket(t)
			q := runJob(context.Background(), c, &cache{client: srv.Client(), token: fixtureGatewayToken}, conn, j)
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if tc.blocked != "" {
				if q == nil || q.Kind != "permission" || q.BlockedPath != tc.blocked {
					t.Fatalf("expected genuine OS permission card: %+v", q)
				}
				return
			}
			if q != nil {
				t.Fatalf("guardrail rejection suspended completed task: %+v", q)
			}
			if result := requireFrame(t, frames, protocol.WorkerResult, j.ID); result.Status != "succeeded" || result.Log != summary {
				t.Fatalf("completed task lost its result: %+v", result)
			}
		})
	}
}

func TestResolvedPermissionRetry(t *testing.T) {
	s := newWorkerSummary("pi", nil, "")
	for _, line := range []string{
		`{"type":"tool_execution_start","toolCallId":"first","toolName":"read","args":{"path":"fixture.txt"}}`,
		`{"type":"tool_execution_end","toolCallId":"first","isError":true,"result":{"content":[{"type":"text","text":"Permission denied"}]}}`,
		`{"type":"message_end","message":{"role":"toolResult","toolCallId":"first","content":[{"type":"text","text":"Permission denied"}]}}`,
	} {
		s.event([]byte(line))
	}
	if s.permissionDiagnostic() == "" {
		t.Fatal("permission failure not tracked")
	}
	for _, line := range []string{
		`{"type":"tool_execution_start","toolCallId":"second","toolName":"read","args":{"path":"fixture.txt"}}`,
		`{"type":"tool_execution_end","toolCallId":"second","isError":false,"result":{"content":[{"type":"text","text":"fixture"}]}}`,
		`{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"text","text":"completed"}]}}`,
	} {
		s.event([]byte(line))
	}
	if s.permissionDiagnostic() != "" || s.summary != "completed" {
		t.Fatalf("resolved retry still blocked: %s", s.permissionDiagnostic())
	}
}

func TestWorkerSessionRefsForExternalAdapters(t *testing.T) {
	for _, kind := range []string{"codex", "claude", "agy"} {
		t.Run(kind, func(t *testing.T) {
			const ref = "f184c0a1-1234-4321-abcd-112233445566"
			const question = `{"type":"worker_question","kind":"decision","title":"Choose","summary":"Choose a path","options":[{"id":"retry","label":"Continue"}]}`
			escaped := strings.ReplaceAll(question, `"`, `\"`)
			first, second, check := "", "", ""
			if kind == "codex" {
				first = `{"type":"thread.started","thread_id":"` + ref + `"}` + "\n" + `{"type":"item.completed","item":{"type":"agent_message","text":"` + escaped + `"}}`
				second = `{"type":"item.completed","item":{"type":"agent_message","text":"resumed"}}`
				check = `[ "$1" = exec ] && [ "$2" = resume ] && [ "$3" = ` + ref + ` ]`
			} else if kind == "claude" {
				first = `{"type":"system","subtype":"init","session_id":"` + ref + `"}` + "\n" + `{"type":"result","result":"` + escaped + `","session_id":"` + ref + `"}`
				second = `{"type":"result","result":"resumed","session_id":"` + ref + `"}`
				check = `case "$*" in *"--resume ` + ref + `"*) true;; *) false;; esac`
			} else {
				first = `{"event":"init","conversation_id":"` + ref + `"}` + "\n" + `{"event":"result","result":{"conversation_id":"` + ref + `","status":"SUCCESS","response":"` + escaped + `"}}`
				second = `{"event":"init","conversation_id":"` + ref + `"}` + "\n" + `{"event":"result","result":{"conversation_id":"` + ref + `","status":"SUCCESS","response":"resumed"}}`
				check = `[ "$1" = --output-format ] && [ "$2" = stream-json ] && [ "$3" = --resume ] && [ "$4" = "` + ref + `" ] && [ "$5" = --add-dir ] && [ "$6" = "$PWD" ]`
			}
			c, j, _ := localFixture(t, kind, "if "+check+"; then\n  printf '%s\\n' '"+second+"'\nelse\n  printf '%s\\n' '"+first+"'\nfi")
			conn, frames := workerSocket(t)
			q := runJob(context.Background(), c, &cache{}, conn, j)
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if q == nil || q.SessionRef != ref {
				t.Fatalf("session was not captured: %+v", q)
			}
			if saved, err := readSessionRef(c, j.ID, kind); err != nil || saved != ref {
				t.Fatalf("session record: %s %v", saved, err)
			}
			j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "first", OptionID: "retry"}}
			j.SessionRef = ref
			if kind != "agy" {
				fixtureExternalHistory(t, kind, ref, "intact")
			}
			if q = runJob(context.Background(), c, &cache{}, conn, j); q != nil {
				t.Fatal(q)
			}
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if result.Status != "succeeded" || result.Log != "resumed" {
				t.Fatal(result)
			}
			if _, err := os.Stat(sessionRefPath(c, j.ID)); !os.IsNotExist(err) {
				t.Fatalf("session ref remained: %v", err)
			}
		})
	}
}

func TestAgyResumeRequiresRecordedConversation(t *testing.T) {
	for _, tc := range []struct {
		name, saved, requested string
	}{
		{"missing record", "", "remote-conversation"},
		{"mismatched record", "local-conversation", "remote-conversation"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, j, _ := localFixture(t, "agy", "touch unexpected-launch")
			if tc.saved != "" {
				if err := saveSessionRef(c, j.ID, j.Engine, tc.saved); err != nil {
					t.Fatal(err)
				}
			}
			j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "first", OptionID: "retry"}}
			j.SessionRef = tc.requested
			conn, frames := workerSocket(t)
			if q := runJob(context.Background(), c, &cache{}, conn, j); q != nil {
				t.Fatal(q)
			}
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if result.Status != "failed" || result.Log != unrecoverableSession {
				t.Fatal(result)
			}
			if _, err := os.Stat(filepath.Join(j.Path, "unexpected-launch")); !os.IsNotExist(err) {
				t.Fatal("Agy launched without the matching local conversation record")
			}
		})
	}
}

func TestWorkerSkillPinSurvivesRetirementAndReconnect(t *testing.T) {
	const skillBody = "fixture skill"
	const refBody = "reference body"
	var downloads atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		downloads.Add(1)
		body := skillBody
		if r.URL.Query().Get("file") != "" {
			body = refBody
		}
		w.Header().Set("X-Content-SHA256", hash([]byte(body)))
		fmt.Fprint(w, body)
	}))
	defer srv.Close()
	const question = `{"type":"worker_question","kind":"decision","title":"Choose","summary":"Confirm","options":[{"id":"retry","label":"Continue"}]}`
	c, j, agent := localFixture(t, "zcode", "printf '%s\\n' '"+question+"'")
	id := strings.Repeat("c", 32)
	s := protocol.Skill{ID: id, Version: 1, Hash: hash([]byte(skillBody)), References: []protocol.SkillReference{{Path: "references/guide.md", Size: int64(len(refBody)), Hash: hash([]byte(refBody))}}}
	s.References = append(s.References, protocol.SkillReference{Path: "references/other.md", Size: int64(len(refBody)), Hash: hash([]byte(refBody))})
	other := s
	other.ID = strings.Repeat("d", 32)
	j.Skills = []protocol.Skill{s, other}
	cacheRoot := filepath.Join(c.StateDir, "skill-cache")
	original := &cache{root: cacheRoot, origin: srv.URL, client: srv.Client()}
	conn, frames := workerSocket(t)
	q := runJob(context.Background(), c, original, conn, j)
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if q == nil || q.Kind != "decision" {
		t.Fatal(q)
	}
	original.retire(id, 0)
	original.retire(other.ID, 0)
	ref := filepath.Join(cacheRoot, id, "1", "references", "guide.md")
	if body, err := os.ReadFile(ref); err != nil || string(body) != refBody {
		t.Fatalf("retirement removed waiting skill %q %v", body, err)
	}
	reconnected := &cache{root: cacheRoot, origin: srv.URL, client: srv.Client()}
	reconnected.restoreWorkerPins()
	if err := os.WriteFile(agent, []byte("#!/bin/sh\nprintf '%s\\n' '{\"type\":\"worker_result\",\"summary\":\"resumed\"}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "first", OptionID: "retry"}}
	slices.Reverse(j.Skills)
	j.Skills[1].References = slices.Clone(j.Skills[1].References)
	slices.Reverse(j.Skills[1].References)
	if q = runJob(context.Background(), c, reconnected, conn, j); q != nil {
		t.Fatal(q)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if result := requireFrame(t, frames, protocol.WorkerResult, j.ID); result.Status != "succeeded" {
		t.Fatal(result)
	}
	if downloads.Load() != 6 {
		t.Fatalf("retired skill re-downloaded %d", downloads.Load())
	}
	if _, err := os.Stat(ref); !os.IsNotExist(err) {
		t.Fatalf("terminal retired skill not reclaimed: %v", err)
	}
}

func TestWorkerQueueFIFOReplayAndOfflineCancel(t *testing.T) {
	c, j, agent := localFixture(t, "zcode", "exit 0")
	dir := j.Path
	// Every fixture waits until its own directory receives the release file.
	if err := os.WriteFile(agent, []byte("#!/bin/sh\nwhile [ ! -f release ]; do sleep 0.05; done\nprintf '%s\\n' '{\"type\":\"worker_result\",\"summary\":\"done\"}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	jobs := []protocol.Job{}
	for i := 0; i < 5; i++ {
		job := j
		job.ID = strings.Repeat(string(rune('b'+i)), 32)
		if i == 4 {
			job.ID = strings.Repeat("0", 32)
		}
		job.Path = filepath.Join(dir, fmt.Sprintf("job%d", i))
		if err := os.Mkdir(job.Path, 0700); err != nil {
			t.Fatal(err)
		}
		jobs = append(jobs, job)
	}
	conn, frames := workerSocket(t)
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	cache := &cache{root: filepath.Join(c.StateDir, "skill-cache")}
	q := &workerQueue{ctx: ctx, config: c, cache: cache, conn: conn, wg: &wg, running: map[string]context.CancelFunc{}, canceled: map[string]bool{}}
	defer func() { cancel(); wg.Wait() }()
	q.submit(jobs[0], "")
	q.submit(jobs[1], "")
	started := []string{requireFrame(t, frames, protocol.WorkerRunning, "").WorkerID, requireFrame(t, frames, protocol.WorkerRunning, "").WorkerID}
	if !slices.Contains(started, jobs[0].ID) || !slices.Contains(started, jobs[1].ID) {
		t.Fatal(started)
	}
	q.submit(jobs[2], "decision")
	q.submit(jobs[2], "decision") // duplicate pending
	q.submit(jobs[3], "other")
	q.submit(jobs[4], "another")
	for i, job := range jobs[2:] {
		if got := conn.liveProgress.snapshot(job.ID); got.Phase != "queued" || got.QueuePosition != i+1 {
			t.Fatal(got)
		}
	}
	q.cancel(jobs[3].ID, nil)
	if got := conn.liveProgress.snapshot(jobs[3].ID); got.Phase != "not_found" {
		t.Fatal(got)
	}
	if got := conn.liveProgress.snapshot(jobs[4].ID); got.Phase != "queued" || got.QueuePosition != 2 {
		t.Fatal(got)
	}
	q.cancel(jobs[4].ID, nil)
	if err := conn.heartbeat(protocol.Message{}); err != nil {
		t.Fatal(err)
	}
	active := requireFrame(t, frames, "heartbeat", "").ActiveWorkerIDs
	if active == nil || !slices.Equal(*active, []string{jobs[0].ID, jobs[1].ID, jobs[2].ID}) {
		t.Fatal(active)
	}
	if err := os.WriteFile(filepath.Join(jobs[0].Path, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if result := requireFrame(t, frames, protocol.WorkerResult, jobs[0].ID); result.Status != "succeeded" {
		t.Fatal(result)
	}
	requireFrame(t, frames, protocol.WorkerRunning, jobs[2].ID)
	if got := conn.liveProgress.snapshot(jobs[2].ID); got.Phase == "queued" || got.QueuePosition != 0 {
		t.Fatal(got)
	}
	q.submit(jobs[2], "decision") // duplicate running
	if err := os.WriteFile(filepath.Join(jobs[2].Path, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if result := requireFrame(t, frames, protocol.WorkerResult, jobs[2].ID); result.Status != "succeeded" {
		t.Fatal(result)
	}
	if err := os.WriteFile(filepath.Join(jobs[1].Path, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	requireFrame(t, frames, protocol.WorkerResult, jobs[1].ID)
	wg.Wait()
	q.submit(jobs[2], "decision") // duplicate completed
	q.mu.Lock()
	if len(q.pending) != 0 || len(q.running) != 0 {
		t.Fatalf("duplicate replay accepted: %v %v", q.pending, q.running)
	}
	q.mu.Unlock()
	// A minimal cancel command without a Job only cleans runner-owned
	// session data. A real detached worktree left by a previous version
	// remains intact, including untracked and ignored user artifacts.
	repo := filepath.Join(dir, "repo")
	if err := os.Mkdir(repo, 0700); err != nil {
		t.Fatal(err)
	}
	git := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %s %v", out, err)
		}
	}
	git("init", "-q")
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("build/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", ".gitignore")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", "fixture")
	offline := j
	offline.ID = strings.Repeat("f", 32)
	legacy := filepath.Join(c.StateDir, "worktrees", offline.ID)
	if err := os.MkdirAll(filepath.Dir(legacy), 0700); err != nil {
		t.Fatal(err)
	}
	git("worktree", "add", "--detach", legacy, "HEAD")
	if err := os.Mkdir(filepath.Join(legacy, "build"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"untracked.txt", "build/report.txt"} {
		if err := os.WriteFile(filepath.Join(legacy, name), []byte("preserve"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(workerSessionDir(c, offline.ID), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := protocol.Message{Type: protocol.WorkerCancel, WorkerID: offline.ID, CommandID: "offline-cancel", DecisionID: "offline-decision", Path: repo}
	for i := 0; i < 2; i++ {
		if err := q.accept(cmd); err != nil {
			t.Fatal(err)
		}
		ack := requireFrame(t, frames, protocol.WorkerCommandAck, offline.ID)
		if ack.CommandID != cmd.CommandID || ack.DecisionID != cmd.DecisionID {
			t.Fatal(ack)
		}
	}
	if _, err := os.Stat(workerSessionDir(c, offline.ID)); !os.IsNotExist(err) {
		t.Fatalf("offline cancel left session: %v", err)
	}
	for _, name := range []string{"untracked.txt", "build/report.txt"} {
		if b, err := os.ReadFile(filepath.Join(legacy, name)); err != nil || string(b) != "preserve" {
			t.Fatalf("legacy artifact lost: %s %q %v", name, b, err)
		}
	}
}

func TestWorkerDirectGitDirectoryRetainsResults(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "printf 'changed' > existing.txt\nmkdir -p build\nprintf 'ignored report' > build/report.txt\nprintf '%s\n' '{\"type\":\"worker_result\",\"summary\":\"done\"}'")
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", j.Path}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %s %v", out, err)
		}
		return string(out)
	}
	git("init", "-q")
	for name, content := range map[string]string{"existing.txt": "base", ".gitignore": "build/\n"} {
		if err := os.WriteFile(filepath.Join(j.Path, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	git("add", ".")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "-qm", "base")
	before := git("rev-parse", "HEAD")
	conn, frames := workerSocket(t)
	if q := runJob(context.Background(), c, &cache{}, conn, j); q != nil {
		t.Fatal(q)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if result := requireFrame(t, frames, protocol.WorkerResult, j.ID); result.Status != "succeeded" {
		t.Fatal(result)
	}
	for name, want := range map[string]string{"existing.txt": "changed", "build/report.txt": "ignored report"} {
		if body, err := os.ReadFile(filepath.Join(j.Path, name)); err != nil || string(body) != want {
			t.Fatalf("user output %s lost: %q %v", name, body, err)
		}
	}
	if git("rev-parse", "HEAD") != before || !strings.Contains(git("status", "--porcelain", "--ignored"), "!! build/") {
		t.Fatal("runner modified Git history or lost ignored artifact")
	}
	for _, name := range []string{"worktrees", "deliverables"} {
		if _, err := os.Stat(filepath.Join(c.StateDir, name)); !os.IsNotExist(err) {
			t.Fatalf("runner created %s: %v", name, err)
		}
	}
}

// Fake engine transcripts live in an isolated HOME; the test never reads a
// developers actual CLI history. The launch marker distinguishes a validation
// failure from an engine process that ran and exited unsuccessfully.
func fixtureExternalHistory(t *testing.T, engine, ref, mode string) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CODEX_HOME", "")
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	var file, content, conversation, largeRecord string
	if engine == "codex" {
		file = filepath.Join(home, ".codex", "sessions", "2026", "12", "rollout-2026-12-08-"+ref+".jsonl")
		content = `{"type":"session_meta","payload":{"id":"fixture"}}` + "\n" + `{"type":"response_item","payload":{"type":"message","role":"developer","content":[]}}`
		conversation = `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"previous dialogue"}]}}`
		if strings.HasPrefix(mode, "long-") {
			largeRecord = `{"type":"response_item","payload":{"type":"function_call_output","output":"` + strings.Repeat("x", 13*1024*1024) + `"}}`
		}
	} else {
		file = filepath.Join(home, ".claude", "projects", "fixture", ref+".jsonl")
		content = `{"type":"queue-operation"}` + "\n" + `{"type":"summary","summary":"metadata only"}`
		conversation = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"previous dialogue"}]}}`
		if strings.HasPrefix(mode, "long-") {
			largeRecord = `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","tool_use_id":"fixture","content":"` + strings.Repeat("x", 13*1024*1024) + `"}]}}`
		}
	}
	if largeRecord != "" {
		if len(largeRecord) <= 13269593 {
			t.Fatal("fixture did not exceed the original image transcript")
		}
		content += "\n" + largeRecord
	}
	intact := mode == "intact" || mode == "long-intact"
	if intact {
		content += "\n" + conversation
	}
	if mode == "missing" {
		return
	}
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(content+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if ok, err := hasConversation(file, engine); err != nil || ok != intact {
		t.Fatalf("conversation check for %s: %v %v", mode, ok, err)
	}
}

func TestExternalWorkerResumeRejectsEmptyOrMissingHistory(t *testing.T) {
	for _, kind := range []string{"codex", "claude"} {
		for _, mode := range []string{"intact", "metadata", "missing", "long-intact", "long-metadata"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				const ref = "f184c0a1-1234-4321-abcd-112233445566"
				fixtureExternalHistory(t, kind, ref, mode)
				result := `{"type":"item.completed","item":{"type":"agent_message","text":"resumed"}}`
				if kind == "claude" {
					result = `{"type":"result","result":"resumed","session_id":"` + ref + `"}`
				}
				c, j, _ := localFixture(t, kind, "printf launched > launched.txt\nprintf '%s\\n' '"+result+"'")
				if err := saveSessionRef(c, j.ID, kind, ref); err != nil {
					t.Fatal(err)
				}
				j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "q", OptionID: "retry"}}
				j.SessionRef = ref
				conn, frames := workerSocket(t)
				if q := runJob(context.Background(), c, &cache{}, conn, j); q != nil {
					t.Fatal(q)
				}
				requireFrame(t, frames, protocol.WorkerRunning, j.ID)
				m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
				_, err := os.Stat(filepath.Join(j.Path, "launched.txt"))
				if mode == "intact" || mode == "long-intact" {
					if m.Status != "succeeded" || err != nil {
						t.Fatalf("intact history rejected: %+v %v", m, err)
					}
				} else if m.Status != "failed" || m.Log != unrecoverableSession || !os.IsNotExist(err) {
					t.Fatalf("empty history launched CLI: %+v %v", m, err)
				}
			})
		}
	}
}

func TestPiConversationLongRecords(t *testing.T) {
	path := filepath.Join(t.TempDir(), "history.jsonl")
	large := `{"type":"message","message":{"role":"toolResult","content":"` + strings.Repeat("x", 13*1024*1024) + `"}}`
	for _, tc := range []struct {
		name, content string
		valid         bool
	}{
		{"only-header", `{"type":"session"}`, false},
		{"oversized-at-eof", `{"type":"session"}` + "\n" + large, false},
		{"valid-after-oversized-at-eof", `{"type":"session"}` + "\n" + large + "\n" + `{"type":"message","message":{"role":"user","content":"previous dialogue"}}`, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := os.WriteFile(path, []byte(tc.content), 0600); err != nil {
				t.Fatal(err)
			}
			if ok, err := hasConversation(path, "pi"); err != nil || ok != tc.valid {
				t.Fatalf("conversation check: %v %v", ok, err)
			}
		})
	}
}
