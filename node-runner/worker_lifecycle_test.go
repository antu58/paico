package main

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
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
	t.Setenv("HOME", "/Users/test")
	for _, tc := range []struct {
		name, script, status string
		permission           bool
	}{
		{"failed process permission", "printf '/Users/test/Downloads: Permission denied\n' >&2\nexit 7", "failed", true},
		{"failed process guardrail", "printf 'Permission denied: protected node files or credentials\n' >&2\nexit 7", "failed", false},
		{"structured failure", "printf '%s\n' '{\"type\":\"worker_result\",\"failed\":true,\"summary\":\"/Users/test/Desktop: Permission denied\"}'", "failed", true},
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
			if q != nil {
				t.Fatal(q)
			}
			result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if tc.permission && (result.Failure == nil ||
				result.Failure.Code != "access_denied" && result.Failure.Code != "workspace_permission_denied" ||
				result.Failure.SuggestedAction == "" || strings.Contains(result.Log, "/Users/test")) {
				t.Fatal("exited process must report a safe, actionable access failure")
			}
			if result.Status != tc.status {
				t.Fatal(result)
			}
		})
	}
}

func TestWorkerPermissionBoundary(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("macOS folder privacy")
	}
	t.Setenv("HOME", "/Users/fixture")
	const desktop = "/Users/fixture/Desktop/report"
	const failed = `{"type":"item.completed","item":{"type":"command_execution","command":"first","exit_code":1,"aggregated_output":"%s: Permission denied"}}`
	const retry = `{"type":"item.completed","item":{"type":"command_execution","command":"other","exit_code":0}}`
	const done = `{"type":"item.completed","item":{"type":"agent_message","text":"complete"}}
{"type":"turn.completed"}`
	for _, tc := range []struct{ name, path, next string }{
		{"temporary retry", "/tmp/TestHardwareSamplingAndCaching", retry + "\n" + done},
		{"successful task", desktop, done},
		{"different failure", desktop, retry + "\n" + `{"type":"turn.failed","error":{"message":"unrelated"}}`},
		{"unrelated terminal error", desktop, `{"type":"turn.failed","error":{"message":"unrelated"}}`},
		{"still blocked", desktop, `{"type":"turn.failed"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			events := fmt.Sprintf(failed, tc.path) + "\n" + tc.next
			c, j, _ := localFixture(t, "codex", "printf '%s\\n' '"+events+"'")
			conn, frames := workerSocket(t)
			q := runJob(t.Context(), c, &cache{}, conn, j)
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if q != nil {
				t.Fatalf("unexpected card: %+v", q)
			}
			m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if tc.name == "still blocked" && (m.Failure == nil || m.Failure.Code != "workspace_permission_denied" || m.Failure.SuggestedAction == "" || strings.Contains(m.Log, desktop)) {
				t.Fatal("no actionable failure after exit")
			}
			if (m.Status == "succeeded") != strings.HasSuffix(tc.next, done) {
				t.Fatal(m.Status)
			}
		})
	}
	for _, path := range []string{"/tmp/x", t.TempDir(), "/private/tmp/x", "/var/folders/x", "/System/Library", "/home/user/Desktop", "/Users/other/Desktop", "/Users/fixture/Desktop-old", desktop + "/../../cache"} {
		if accessFailure(path+": EACCES") == "workspace_permission_denied" {
			t.Error("misclassified", path)
		}
	}
	if accessFailure(desktop+": Read-only file system") != "" {
		t.Error("read-only mount is not a privacy denial")
	}
}

func TestResolvedPermissionRetry(t *testing.T) {
	s := newWorkerSummary("claude", nil, "")
	for _, line := range []string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"read","id":"first","input":{"path":"fixture.txt"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"first","is_error":true,"content":"Permission denied"}]}}`,
	} {
		s.event([]byte(line))
	}
	if s.lastToolPermission == "" {
		t.Fatal("permission failure not tracked")
	}
	for _, line := range []string{
		`{"type":"assistant","message":{"content":[{"type":"tool_use","name":"read","id":"second","input":{"path":"fixture.txt"}}]}}`,
		`{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"second","content":"fixture"}]}}`,
		`{"type":"result","result":"completed"}`,
	} {
		s.event([]byte(line))
	}
	if s.lastToolPermission != "" || s.summary != "completed" {
		t.Fatalf("resolved retry still blocked: %s", s.lastToolPermission)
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
				second = `{"type":"thread.started","thread_id":"` + ref + `"}` + "\n" + `{"type":"item.completed","item":{"type":"agent_message","text":"resumed"}}`
				first += "\n" + `{"type":"turn.completed","usage":{"input_tokens":30,"output_tokens":12}}`
				second += "\n" + `{"type":"turn.completed","usage":{"input_tokens":80,"output_tokens":15}}`
				check = `[ "$1" = exec ] && [ "$2" = --sandbox ] && [ "$3" = danger-full-access ] && [ "$4" = resume ] && [ "$5" = ` + ref + ` ]`
			} else if kind == "claude" {
				first = `{"type":"system","subtype":"init","session_id":"` + ref + `"}` + "\n" + `{"type":"result","result":"` + escaped + `","session_id":"` + ref + `"}`
				second = `{"type":"result","result":"resumed","session_id":"` + ref + `"}`
				check = `case "$*" in *"--resume ` + ref + `"*) true;; *) false;; esac`
			} else {
				first = `{"event":"init","conversation_id":"` + ref + `"}` + "\n" + `{"event":"result","result":{"conversation_id":"` + ref + `","status":"SUCCESS","response":"` + escaped + `"}}`
				second = `{"event":"init","conversation_id":"` + ref + `"}` + "\n" + `{"event":"result","result":{"conversation_id":"` + ref + `","status":"SUCCESS","response":"resumed"}}`
				check = `[ "$1" = --output-format ] && [ "$2" = stream-json ] && [ "$3" = --dangerously-skip-permissions ] && [ "$4" = --resume ] && [ "$5" = "` + ref + `" ]`
			}
			c, j, _ := localFixture(t, kind, "if "+check+"; then\n  printf '%s\\n' '"+second+"'\nelse\n  printf '%s\\n' '"+first+"'\nfi")
			conn, frames := workerSocket(t)
			conn.workerUsage = true
			q := runJob(context.Background(), c, &cache{}, conn, j)
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if kind == "codex" {
				if u := requireFrame(t, frames, "worker_usage", j.ID).Usage; u == nil || u.ResumeIndex != 0 || u.Input != 30 || u.Output != 12 {
					t.Fatal(u)
				}
			}
			if q == nil || q.SessionRef != ref {
				t.Fatalf("session was not captured: %+v", q)
			}
			if saved, err := readWorkerSession(c, j.ID, kind); err != nil || saved.Ref != ref {
				t.Fatalf("session record: %s %v", saved.Ref, err)
			}
			j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "first", OptionID: "retry"}}
			j.SessionRef = ref
			if q = runJob(context.Background(), c, &cache{}, conn, j); q != nil {
				t.Fatal(q)
			}
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if kind == "codex" {
				if u := requireFrame(t, frames, "worker_usage", j.ID).Usage; u == nil || u.ResumeIndex != 1 || u.Input != 50 || u.Output != 3 {
					t.Fatal(u)
				}
			}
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
				if err := saveWorkerSession(c, j.ID, j.Engine, tc.saved, nil, "", 0); err != nil {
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
	// Every fixture waits for a release in its own directory.
	if err := os.WriteFile(agent, []byte("#!/bin/sh\ntouch ready; while [ ! -f release ]; do sleep 0.05; done\nprintf '%s\\n' '{\"type\":\"worker_result\",\"summary\":\"done\"}'\n"), 0700); err != nil {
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
	q := &workerQueue{ctx: ctx, config: c, cache: cache, conn: conn, wg: &wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
	defer func() { cancel(); wg.Wait() }()
	q.submitDispatch(jobs[0], "")
	q.submitDispatch(jobs[1], "")
	started := []string{requireFrame(t, frames, protocol.WorkerRunning, "").WorkerID, requireFrame(t, frames, protocol.WorkerRunning, "").WorkerID}
	if !slices.Contains(started, jobs[0].ID) || !slices.Contains(started, jobs[1].ID) {
		t.Fatal(started)
	}
	q.mu.Lock()
	var busy atomic.Bool
	busy.Store(true)
	q.threshold, q.sample = 90, func(context.Context) (float64, float64) {
		if busy.Load() {
			return 95, -1
		}
		return 0, -1
	}
	q.mu.Unlock()
	q.submitDispatch(jobs[2], "decision")
	q.submitDispatch(jobs[2], "decision") // duplicate pending
	q.submitDispatch(jobs[3], "other")
	q.submitDispatch(jobs[4], "another")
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
	waitWorkerFile(t, jobs[0].Path, "ready")
	if err := os.WriteFile(filepath.Join(jobs[0].Path, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if result := requireFrame(t, frames, protocol.WorkerResult, jobs[0].ID); result.Status != "succeeded" {
		t.Fatal(result)
	}
	busy.Store(false)
	requireFrame(t, frames, protocol.WorkerRunning, jobs[2].ID)
	if got := conn.liveProgress.snapshot(jobs[2].ID); got.Phase == "queued" || got.QueuePosition != 0 {
		t.Fatal(got)
	}
	q.submitDispatch(jobs[2], "decision") // duplicate running
	waitWorkerFile(t, jobs[2].Path, "ready")
	if err := os.WriteFile(filepath.Join(jobs[2].Path, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	if result := requireFrame(t, frames, protocol.WorkerResult, jobs[2].ID); result.Status != "succeeded" {
		t.Fatal(result)
	}
	waitWorkerFile(t, jobs[1].Path, "ready")
	if err := os.WriteFile(filepath.Join(jobs[1].Path, "release"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	requireFrame(t, frames, protocol.WorkerResult, jobs[1].ID)
	wg.Wait()
	q.submitDispatch(jobs[2], "decision") // duplicate completed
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

func TestWorkerNativeGitDirectoryRetainsResults(t *testing.T) {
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

func TestExternalWorkerResumeRequiresMatchingPublicRef(t *testing.T) {
	for _, kind := range []string{"codex", "claude"} {
		for _, mode := range []string{"missing", "wrong", "unconfirmed"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				c, j, _ := localFixture(t, kind, `printf x >> launched.txt
printf '%s\n' '{"type":"result","result":"not a confirmation","session_id":"foreign"}'`)
				if mode != "missing" {
					mustSave := saveWorkerSession(c, j.ID, kind, "own", nil, (nativeProject{dir: j.Path}).binding(kind), 0)
					if mustSave != nil {
						t.Fatal(mustSave)
					}
				}
				j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "q", OptionID: "retry"}}
				j.SessionRef = "own"
				if mode == "wrong" {
					j.SessionRef = "foreign"
				}
				conn, frames := workerSocket(t)
				if q := runJob(context.Background(), c, &cache{}, conn, j); q != nil {
					t.Fatal(q)
				}
				requireFrame(t, frames, protocol.WorkerRunning, j.ID)
				m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
				body, _ := os.ReadFile(filepath.Join(j.Path, "launched.txt"))
				if m.Status != "failed" || m.Log != unrecoverableSession || len(body) > 1 || mode != "unconfirmed" && len(body) != 0 {
					t.Fatal(m, len(body))
				}
			})
		}
	}
}

func TestWorkerWorkspacesDir(t *testing.T) {
	home := testDir(t, t.TempDir())
	c := config{StateDir: testDir(t, filepath.Join(home, "state"))}
	alias := filepath.Join(home, "alias")
	if err := os.Symlink(c.StateDir, alias); err != nil {
		t.Fatal(err)
	}
	defaultRoot := filepath.Join(home, ".paico", "workspaces")
	for input, want := range map[string]string{
		"../sibling":    defaultRoot,
		"~/custom root": filepath.Join(home, "custom root"),
		filepath.Join(c.StateDir, "hosts", "bot", "sessions"): defaultRoot,
		filepath.Join(alias, "hosts", "bot", "sessions"):      defaultRoot,
	} {
		t.Setenv("PAICO_WORKSPACES_DIR", input)
		if got := c.workerWorkspacesDir(home); got != want {
			t.Fatalf("workspace root for %q: got %q, want %q", input, got, want)
		}
	}
}

func TestSessionCacheWorkerTemp(t *testing.T) {
	root := filepath.Join(t.TempDir(), "git trees")
	t.Setenv("PAICO_WORKSPACES_DIR", root)
	c, j, _ := localFixture(t, "zcode", `set -eu
test "$TMPDIR" = "$TMP" && test "$TEMP" = "$TMPDIR"
test -f "$TMPDIR"/paico-instruction-*/instruction.txt
printf 'script' > "$TMPDIR/example.py"
printf 'project' > example.py
export GIT_CONFIG_NOSYSTEM=1 GIT_CONFIG_GLOBAL=/dev/null
git init -q
git -c user.name=Test -c user.email=test@localhost commit --allow-empty -qm seed
git worktree add -q --detach "$PAICO_WORKSPACES_DIR/project/topic" HEAD
printf '%s\n' '{"type":"worker_result","summary":"done"}'`)
	external := t.TempDir()
	for _, key := range []string{"TMPDIR", "TMP", "TEMP"} {
		t.Setenv(key, external)
	}
	j.Task = strings.Repeat("T", protocol.MaxInlineInstructionBytes+1)
	j.BotID, j.SessionID, j.CacheID = strings.Repeat("c", 32), strings.Repeat("d", 32), strings.Repeat("e", 32)
	conn, frames := workerSocket(t)
	if q := runJob(context.Background(), c, &cache{}, conn, j); q != nil {
		t.Fatal(q)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if result := requireFrame(t, frames, protocol.WorkerResult, j.ID); result.Status != "succeeded" {
		t.Fatal(result)
	}
	store := c.sessionStore()
	m := protocol.Message{UserID: c.UserID, NodeID: c.NodeID, BotID: j.BotID, SessionID: j.SessionID, Resource: &protocol.ResourceRPC{Op: "session_cache_size", Identity: j.CacheID}}
	if size, err := store.Cache(m); err != nil || size != 6 {
		t.Fatal("worker temporary file outside session", size, err)
	}
	m.Resource.Op = "clear_session_cache"
	if _, err := store.Cache(m); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "project", "topic", ".git")); err != nil {
		t.Fatal("worktree lost after session cleanup", err)
	}
	if body, err := os.ReadFile(filepath.Join(j.Path, "example.py")); err != nil || string(body) != "project" {
		t.Fatal("project changed", err)
	}
}
