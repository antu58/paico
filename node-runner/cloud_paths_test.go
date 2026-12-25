package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestCloudRouterPathContext(t *testing.T) {
	root := t.TempDir()
	home := filepath.Join(root, "container-home")
	desktop := filepath.Join(home, "Desktop")
	t.Setenv("HOME", home)
	for _, dir := range []string{desktop, filepath.Join(root, "tenant"), filepath.Join(root, "state")} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	c := config{NodeID: "cloud", Name: "云电脑", StateDir: filepath.Join(root, "state"), shared: &sharedTenant{root: filepath.Join(root, "tenant")}}
	dir, _, err := routerContextFor(c, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "MEMORY.md"), []byte("旧记忆：/data/cloud-agents/home、/tmp/skiff-worker-turns/user/task、"+desktop+"、/Volumes/data"), 0600); err != nil {
		t.Fatal(err)
	}
	_, rules, err := routerContextFor(c, false)
	if err != nil {
		t.Fatal(err)
	}
	approved := "/tmp/skiff-worker-turns/user/task"
	hint := taskDirectoryContext(c, dir, approved, approved)
	if hint != "" {
		t.Fatal("duplicate cloud rules")
	}
	for _, value := range []string{rules} {
		for _, hidden := range []string{c.shared.root, c.StateDir, home, "Desktop", "HOME:", "/Volumes", "/tmp/skiff-worker-turns", "Device memory directory:"} {
			if strings.Contains(value, hidden) {
				t.Fatalf("cloud context exposes %q: %s", hidden, value)
			}
		}
		if !strings.Contains(value, "virtual /") || !strings.Contains(value, "Never access") || !strings.Contains(value, "host") || !strings.Contains(value, "container") {
			t.Fatalf("missing cloud boundary: %q", value)
		}
	}
	if strings.Contains(rules, "信号不好") || !strings.Contains(rules, "/uploads/") || !strings.Contains(rules, "旧记忆："+redactedCloudPath) {
		t.Fatal(rules)
	}
	for _, filename := range []string{"AGENTS.md", "CLAUDE.md"} {
		body, err := os.ReadFile(filepath.Join(dir, filename))
		if err != nil || len(body) != 0 {
			t.Fatalf("wrong cloud rule file %s: %q %v", filename, body, err)
		}
	}

	c.shared, c.NodeID, c.Name = nil, "personal", "个人电脑"
	dir, rules, err = routerContextFor(c, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{fmt.Sprintf("Device memory directory: %q", dir)} {
		if !strings.Contains(rules, part) || strings.Contains(rules, cloudRouterEnvironment) {
			t.Fatalf("personal context lost %q: %s", part, rules)
		}
	}
	if got := taskDirectoryContext(c, dir, desktop, desktop); got != "\nAuthorized task directory: "+desktop+"." {
		t.Fatal(got)
	}
	if got := taskDirectoryContext(c, dir, desktop, home); got != "\nProject root: "+home+". Task directory: "+desktop+"." {
		t.Fatal(got)
	}
}

func TestCloudPathBoundary(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	realWork, realSaved := filepath.Join(root, "real-work"), filepath.Join(root, "real-saved")
	w := sharedWorkspace{work: filepath.Join(root, "alias-work"), saved: filepath.Join(root, "alias-saved")}
	for from, to := range map[string]string{w.work: realWork, w.saved: realSaved} {
		if err := os.Mkdir(to, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, from); err != nil {
			t.Fatal(err)
		}
	}
	c := config{StateDir: filepath.Join(root, "platform", "state"), shared: &sharedTenant{root: filepath.Join(root, "platform", "tenant")}}
	home, profile := filepath.Join(c.StateDir, "home"), filepath.Join(root, "private profile")
	t.Setenv("HOME", "/fixture-container-home")
	paths := newCloudPathBoundary(c, w, home, profile)
	for _, tc := range []struct{ input, want string }{
		{w.work + "/src/app.py", "/src/app.py"},
		{w.work + "///r812/manifest.txt", "/r812/manifest.txt"},
		{"/" + w.saved + "/r812/relay.txt", "/r812/relay.txt"},
		{"file:///" + realWork + "//r812/relay.txt", "/r812/relay.txt"},
		{"file://localhost" + w.saved + "///r812/manifest.txt", "/r812/manifest.txt"},
		{"//tmp/skiff-worker-turns/other-user/job file:////data/cloud-agents/private", redactedCloudPath + " " + redactedCloudPath},
		{"（" + w.work + "），" + w.saved + ".", "（/），/."},
		{"file://" + w.saved + "/report.md", "/report.md"},
		{"file://localhost" + realWork + "/src/app.py", "/src/app.py"},
		{"\"" + realSaved + "/项目 索引.md\"", `"/项目 索引.md"`},
		{w.work + "/opt/skiff/valid.md /opt/skiff/secret.js", "/opt/skiff/valid.md " + redactedCloudPath},
		{`"` + w.work + `/src/a.go and /opt/skiff/runtime"`, `"/src/a.go and ` + redactedCloudPath + `"`},
		{w.work + "/../outside.txt", redactedCloudPath},
		{w.work + "/..", redactedCloudPath},
		{c.StateDir + "/sessions/private.json", redactedCloudPath},
		{home + "/.local/private.txt", redactedCloudPath},
		{"open '" + profile + "/file with spaces.json': denied", "open '" + redactedCloudPath + "': denied"},
		{"file://" + strings.ReplaceAll(profile, " ", "%20") + "/file.json", redactedCloudPath},
		{"open 'file:///data/cloud-agents/bin/agy'", "open '" + redactedCloudPath + "'"},
		{"/data/cloud-workspaces/other-user/job", redactedCloudPath},
		{"/fixture-container-home/settings.json", redactedCloudPath},
		{"/usr/local/bin/skiff-sandbox", redactedCloudPath},
		{"/tmp/skiff-worker-turns/other-user/run", redactedCloudPath},
		{"目录→/opt/ski\x00ff/runtime", "目录→" + redactedCloudPath},
		{"无法访问/data/cloud-private/a。", "无法访问" + redactedCloudPath + "。"},
		{"写入/tmp/skiff-misc/run", "写入" + redactedCloudPath},
		{"/opt/skiff-extra/bin and /report.md", "/opt/skiff-extra/bin and /report.md"},
		{"https://example.test/opt/skiff", "https://example.test/opt/skiff"},
	} {
		if got := paths.clean(tc.input); got != tc.want {
			t.Errorf("clean(%q) = %q; want %q", tc.input, got, tc.want)
		}
	}
	// A similarly named directory must not be treated as part of the workspace.
	paths = newCloudPathBoundary(c, sharedWorkspace{work: "/fixture-workspace-123"})
	if got := paths.clean("/fixture-workspace-1234/src/app.py /fixture-workspace-123.md"); got != "/fixture-workspace-1234/src/app.py /fixture-workspace-123.md" {
		t.Fatal(got)
	}
	c.shared = nil
	if got := newCloudPathBoundary(c, w, home, profile).clean(home + "/Desktop /opt/skiff/path " + w.work); got != home+"/Desktop /opt/skiff/path "+w.work {
		t.Fatal(got)
	}
}

func TestCloudSummaryVirtualRoot(t *testing.T) {
	work := t.TempDir()
	for _, name := range []string{"r812/manifest.txt", "r812/relay.txt", "src/file.txt", "s/src/file.txt"} {
		path := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, nil, 0600); err != nil {
			t.Fatal(err)
		}
	}
	c := config{shared: &sharedTenant{root: "/data/worker-workspaces/tenant"}}
	w := sharedWorkspace{work: work, saved: c.shared.root + "/jobs/worker/workspace"}
	s := newWorkerSummary("claude", nil, "")
	s.paths = newCloudPathBoundary(c, w)
	for _, tc := range []struct{ input, want string }{
		{work + "/r812/manifest.txt " + w.saved + "//r812/relay.txt", "/r812/manifest.txt /r812/relay.txt"},
		{"已核对 /r/r812/manifest.txt、`/r/r812/relay.txt`。", "已核对 /r812/manifest.txt、`/r812/relay.txt`。"},
		{"/r812/manifest.txt /s/src/file.txt /r/r812/unknown.txt", "/r812/manifest.txt /s/src/file.txt /r/r812/unknown.txt"},
		{"https://example.test/r/r812/manifest.txt", "https://example.test/r/r812/manifest.txt"},
		{w.saved + "-other/r812/manifest.txt", redactedCloudPath},
		{work + "//../private", redactedCloudPath},
	} {
		s.set(tc.input)
		if s.summary != tc.want {
			t.Errorf("summary(%q) = %q, want %q", tc.input, s.summary, tc.want)
		}
	}
	q := s.paths.permissionQuestion("permission denied: "+work+"//r812/manifest.txt", "")
	if q == nil || q.BlockedPath != "/r812/manifest.txt" {
		t.Fatalf("wrong permission path: %+v", q)
	}
}

func TestCloudPathWorkerOutput(t *testing.T) {
	c := config{StateDir: "/data/worker-workspaces/tenant/jobs/worker/state", shared: &sharedTenant{root: "/data/worker-workspaces/tenant"}}
	w := sharedWorkspace{work: "/tmp/skiff-worker-turns/tenant/worker"}
	home := c.StateDir + "/home"
	paths := newCloudPathBoundary(c, w, home)
	text := w.work + "/src/app.py " + w.work + " " + c.StateDir + "/sessions " + home + "/Desktop /data/cloud-agents/bin/agy /opt/skiff/private"
	want := "/src/app.py / " + strings.TrimSpace(strings.Repeat(redactedCloudPath+" ", 4))
	makeEvent := func(text string) []byte {
		return []byte(fmt.Sprintf(`{"type":"result","result":%q}`, text))
	}
	var store liveProgressStore
	store.enqueue("cloud", "claude", 1)
	s := newWorkerSummary("claude", nil, "")
	s.paths = paths
	s.live = &progressObserver{store: &store, id: "cloud", redact: s.redactCredentials, paths: paths}
	s.event(makeEvent(text))
	if s.summary != want {
		t.Fatal(s.summary)
	}
	long := newWorkerSummary("claude", nil, "")
	long.paths = paths
	long.event(makeEvent(strings.Repeat("heading\n", 400) + text))
	defer long.closeReports()
	full := reportText(t, long.report)
	if !strings.HasSuffix(full, want) || strings.Contains(full, w.work) || strings.Contains(full, c.StateDir) {
		t.Fatal("report failed to enforce workspace boundary")
	}
	s.live.event("file", w.work+"/src/app.py", "")
	s.live.delta(w.work[:12])
	s.live.delta(w.work[12:] + "/src/chunk.go\n")
	stderr := &progressTextWriter{observer: &progressObserver{store: &store, id: "cloud", redact: s.redactCredentials, paths: paths}}
	_, _ = stderr.Write([]byte("open /data/cloud-agents"))
	_, _ = stderr.Write([]byte("/bin/codex: permission denied\n"))
	got := store.snapshot("cloud")
	if !strings.Contains(got.OutputTail, want) || !strings.Contains(got.OutputTail, "/src/chunk.go") || !strings.Contains(got.OutputTail, "open "+redactedCloudPath+": permission denied") {
		t.Fatal(got.OutputTail)
	}
	for _, e := range got.RecentEvents {
		if strings.Contains(e.Summary, w.work) || strings.Contains(e.Summary, "/data/") || strings.Contains(e.Summary, "/opt/skiff") {
			t.Fatal(e.Summary)
		}
	}
	if len(got.RecentEvents) < 4 || got.RecentEvents[2].Summary != "/src/app.py" {
		t.Fatalf("bad progress events: %+v", got.RecentEvents)
	}

	question := protocol.WorkerQuestionPayload{
		Kind: "decision", Title: "Open " + c.StateDir + "/private", Summary: "Continue from " + w.work, Guide: "Check " + home + "/Desktop", BlockedPath: "file://" + w.work + "/src/app.py",
		Options: []protocol.WorkerOption{{ID: "retry", Label: "Retry " + w.work + "/opt/skiff/report.md", Style: "primary"}},
	}
	data, err := json.Marshal(struct {
		Type string `json:"type"`
		protocol.WorkerQuestionPayload
	}{protocol.WorkerQuestion, question})
	if err != nil {
		t.Fatal(err)
	}
	for _, failed := range []bool{false, true} {
		s.event([]byte(fmt.Sprintf(`{"type":"result","is_error":%t,"result":%q}`, failed, string(data))))
		q := s.question
		if q == nil || q.BlockedPath != "/src/app.py" || q.Title != "Open "+redactedCloudPath || q.Summary != "Continue from /" || q.Guide != "Check "+redactedCloudPath || q.Options[0].ID != "retry" || q.Options[0].Label != "Retry /opt/skiff/report.md" {
			t.Fatalf("failed=%t: %+v", failed, q)
		}
	}

	for _, tc := range []struct{ path, want string }{
		{w.work + "/src/app.py", "/src/app.py"}, {w.work, "/"}, {home + "/Desktop", redactedCloudPath}, {"/opt/skiff/internal", redactedCloudPath},
	} {
		s.toolOutcome("read", "open "+tc.path+": permission denied", true)
		q := paths.permissionQuestion(s.permissionDiagnostic(), w.work)
		if q == nil || q.BlockedPath != tc.want || strings.Contains(q.Summary, tc.path) {
			t.Fatalf("permission card for %s: %+v", tc.path, q)
		}
	}

	personal := newWorkerSummary("claude", nil, "")
	personal.event(makeEvent(text))
	if personal.summary != text || personal.readQuestion(string(data)).BlockedPath != question.BlockedPath {
		t.Fatal("physical device paths should be untouched")
	}
	history := []protocol.WorkerDecisionPayload{{QuestionSummary: "<" + w.work + "/src/app.py>", CustomInput: home + "/Desktop"}}
	if got := paths.cleanDecisionHistory(history); got[0].QuestionSummary != "</src/app.py>" || got[0].CustomInput != redactedCloudPath || !strings.Contains(history[0].CustomInput, home) {
		t.Fatal(got)
	}
	var localPaths *cloudPathBoundary
	if q := localPaths.permissionQuestion("open /Users/member/Desktop: permission denied", ""); q == nil || q.BlockedPath != "/Users/member/Desktop" {
		t.Fatal(q)
	}
}

func TestCloudWorkspaceErrorFrame(t *testing.T) {
	var output bytes.Buffer
	previous := log.Writer()
	log.SetOutput(&output)
	defer log.SetOutput(previous)
	c, j, _ := localFixture(t, "codex", "exit 0")
	c.shared, c.NodeID, j.NodeID = &sharedTenant{root: c.StateDir}, "cloud", "cloud"
	// Make preparing workspace fail with a real path-bearing OS error.
	job := sharedJobDir(c, j.ID)
	if err := os.MkdirAll(job, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(job, "workspace"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	service := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"lease":"fixture"}`))
	}))
	t.Cleanup(service.Close)
	c.Server = service.URL
	conn, frames := workerSocket(t)
	if question := runJob(context.Background(), c, &cache{}, conn, j); question != nil {
		t.Fatalf("cloud workspace error became an approval card: %+v", question)
	}
	if !strings.Contains(output.String(), "event=worker_failure stage=preflight class=invalid_directory worker_id="+j.ID) || !strings.Contains(output.String(), "elapsed_ms=") || strings.Contains(output.String(), c.shared.root) || strings.Contains(output.String(), j.Task) {
		t.Fatal("missing or unsafe execution diagnostics")
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
	want := protocol.ExecutionFailure("invalid_directory", 0, false)
	if m.Status != "failed" || m.Failure == nil || *m.Failure != *want || m.Log != want.Reason {
		t.Fatal("expected only the safe, structured invalid_directory failure")
	}
}

func TestCloudStorageTransportErrorHidesPrivateURL(t *testing.T) {
	service := httptest.NewServer(http.NotFoundHandler())
	service.Close()
	if err := hostCall(context.Background(), http.MethodPost, service.URL+"/internal/cloud-node/storage/report", "", nil, &struct{}{}); err == nil || err.Error() != "cloud node request failed" {
		t.Fatalf("unexpected storage transport error: %v", err)
	}
}

func TestCloudSkillPromptUsesBindings(t *testing.T) {
	c := config{shared: &sharedTenant{root: "/data/cloud-workspaces/tenant"}}
	mountedSkill := c.shared.root + "/skill-cache/fixture/1/SKILL.md"
	files := []string{mountedSkill}
	paths := newCloudPathBoundary(c, sharedWorkspace{})
	for _, name := range []string{"gemini", "agy", "codex", "claude", "zcode"} {
		j := protocol.Job{Engine: name, Skills: []protocol.Skill{{ID: "fixture", Version: 1, Description: "/opt/skiff/test"}}}
		args := strings.Join(executionArguments(j, engine{}, files, paths), " ")
		if strings.Contains(args, mountedSkill) || strings.Contains(args, "/opt/skiff") || !strings.Contains(args, "$SKIFF_TASK_SKILL_1") || strings.Contains(args, "--skill ") {
			t.Fatalf("unsafe %s prompt: %s", name, args)
		}
		if args := strings.Join(executionArguments(j, engine{}, files, nil), " "); !strings.Contains(args, mountedSkill) {
			t.Fatalf("personal skill path missing: %s", args)
		}
	}
}
