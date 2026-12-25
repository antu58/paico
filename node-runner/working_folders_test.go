package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func grantFixture(t *testing.T, c *config, paths ...string) {
	t.Helper()
	if c.folders == nil {
		if err := c.loadFolders(); err != nil {
			t.Fatal(err)
		}
	}
	if err := c.changeFolders(paths, ""); err != nil {
		t.Fatal(err)
	}
}

func TestDesktopAccountProfile(t *testing.T) {
	root := t.TempDir()
	user := strings.Repeat("a", 32)
	state := filepath.Join(root, "accounts", hash([]byte("one\x00"+user)), "node-state", user)
	c := config{StateDir: state, DeviceType: "desktop"}
	if c.desktopData() != root || !c.blockedFolder(filepath.Join(root, "accounts", hash([]byte("another")), "data")) {
		t.Fatal("sibling profile grant")
	}
	for _, id := range []string{"A", "B", "A"} {
		home := filepath.Join(root, id)
		t.Setenv("PAICO_MANAGED_HOME", home)
		t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
		for _, kind := range []string{"codex", "agy", "gemini", "claude"} {
			env := managedEnv(engine{managed: kind})
			if managedHome() != home || !slices.Contains(env, "HOME="+home) || !slices.Contains(env, "USERPROFILE="+home) || kind == "codex" && !slices.Contains(env, "CODEX_HOME="+filepath.Join(home, ".codex")) {
				t.Fatal(kind, "profile mismatch")
			}
		}
	}
}

func TestWorkingFoldersDeviceHome(t *testing.T) {
	f := newProjectFixture(t)
	c := f.c
	c.DeviceType = "desktop"
	private := testDir(t, filepath.Join(c.StateDir, "cli-home"))
	t.Setenv("PAICO_MANAGED_HOME", private)
	t.Setenv("CODEX_HOME", filepath.Join(f.home, ".codex"))
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(f.home, ".claude"))
	writeAgentFixture(t, f.home, ".codex/auth.json", `{"fixture":true}`, 0600)
	writeAgentFixture(t, f.home, ".codex/config.toml", `model="personal"`, 0600)
	probe := probeResolvedAgent(t.Context(), engine{Executable: "fixture"}, "codex", false, true, nil)
	if !codexAuthTime().IsZero() || probe.DefaultModel == "personal" {
		t.Fatal("personal profile leaked into managed probes")
	}
	for kind, dir := range map[string]string{"codex": "CODEX_HOME=.codex", "claude": "CLAUDE_CONFIG_DIR=.claude", "opencode": "XDG_CONFIG_HOME=.config"} {
		key, path, _ := strings.Cut(dir, "=")
		env := managedEnv(engine{managed: kind})
		if !slices.Contains(env, "HOME="+private) || !slices.Contains(env, key+"="+filepath.Join(private, path)) || slices.Contains(env, key+"="+filepath.Join(f.home, path)) {
			t.Fatal("private CLI config escaped", kind)
		}
	}
	root := testDir(t, filepath.Join(f.home, "Desktop"))
	job := protocol.Job{Path: "~/Desktop"}
	if _, path, err := resolveTaskDir(c, "", job); err != grantRequired || path != root {
		t.Fatal("ungranted home target", path, err)
	}
	grantFixture(t, &c, root)
	var heartbeat protocol.Message
	c.projectFolders(&heartbeat)
	if heartbeat.Metrics.UserHome != f.home || !slices.Contains(heartbeat.Metrics.WorkingFolders, root) {
		t.Fatal("wrong device paths")
	}
	if dir, _, err := resolveTaskDir(c, "", job); err != nil || dir != root {
		t.Fatal(dir, err)
	}
	if runtime.GOOS == "windows" {
		return
	}
	c.toolbox = newToolbox(c.StateDir)
	writeManagedFixture(t, c.toolbox, "codex", `#!/bin/sh
set -e
test "$CODEX_HOME" = "$HOME/.codex"
test "$HOME" = "`+private+`"
test "$PWD" != "`+root+`"
case "$(cat)" in *"~/Desktop"*) exit 2;; *"write $PWD/Project"*) ;; *) exit 3;; esac
printf written > Project
echo '{"type":"item.completed","item":{"type":"agent_message","text":"done"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":30,"output_tokens":6}}'
`)
	job.ID, job.Engine, job.Task = strings.Repeat("b", 32), "codex", "write ~/Desktop/Project"
	conn, frames := workerSocket(t)
	if q := runJob(t.Context(), c, &cache{}, conn, job); q != nil {
		t.Fatal(q)
	}
	requireFrame(t, frames, protocol.WorkerRunning, job.ID)
	if result := requireFrame(t, frames, protocol.WorkerResult, job.ID); result.Status != "succeeded" {
		t.Fatal(result)
	}
	if b, err := os.ReadFile(filepath.Join(root, "Project")); err != nil || string(b) != "written" {
		t.Fatal("missing authorized result", err)
	}
}

func TestWorkingFoldersIsolation(t *testing.T) {
	f := newProjectFixture(t)
	c := f.c
	c.DeviceType = "desktop"
	second := testDir(t, filepath.Join(f.home, "Desktop"))
	alias := filepath.Join(f.home, "alias")
	if err := os.Symlink(second, alias); err != nil {
		t.Fatal(err)
	}
	grantFixture(t, &c, alias, second)
	want := []string{f.repo, second}
	if !slices.Equal(c.folders.list(), want) {
		t.Fatal(c.folders.list())
	}
	if runtime.GOOS != "windows" {
		for path, perm := range map[string]os.FileMode{c.folders.file: 0600, filepath.Dir(c.folders.file): 0700} {
			if st, err := os.Stat(path); err != nil || st.Mode().Perm() != perm {
				t.Fatal(path, err)
			}
		}
	}
	c.toolbox = newToolbox(testDir(t, filepath.Join(f.base, "data")))
	for _, p := range []string{"/", f.home, f.c.StateDir, f.base, "/usr", testDir(t, c.toolbox.root), ".aws", ".ssh", ".codex", ".claude", ".gemini"} {
		if !filepath.IsAbs(p) {
			p = testDir(t, filepath.Join(f.home, p))
		}
		if c.changeFolders([]string{p}, "") == nil {
			t.Fatal("unsafe grant", p)
		}
	}
	for _, change := range []func(*config){func(c *config) { c.UserID = "other" }, func(c *config) { c.NodeID = "other" }, func(c *config) { c.Server = "other" }} {
		other := c
		change(&other)
		other.AllowedRepos = want
		if err := other.loadFolders(); err != nil || len(other.folders.list()) != 0 || other.grant(f.repo) != "" {
			t.Fatal("cross-account projection", err)
		}
	}
	if err := c.loadFolders(); err != nil || !slices.Equal(c.folders.list(), want) {
		t.Fatal(err)
	}
	if err := c.changeFolders(nil, second); err != nil {
		t.Fatal(err)
	}
	if err := c.loadFolders(); err != nil || !slices.Equal(c.folders.list(), want[:1]) {
		t.Fatal(err)
	}
	_, prompt, err := routerContextFor(c, false)
	if err != nil || strings.Contains(prompt, "Desktop:") || strings.Contains(prompt, "Volume:") || strings.Contains(prompt, "HOME:") {
		t.Fatal("host directory disclosure", err)
	}
}

func TestWorkingFoldersBoundaries(t *testing.T) {
	f := newProjectFixture(t)
	root := testDir(t, filepath.Join(f.repo, "permitted"))
	testDir(t, filepath.Join(f.repo, ".git"))
	c := f.c
	if err := c.changeFolders(nil, f.repo); err != nil {
		t.Fatal(err)
	}
	grantFixture(t, &c, root)
	writeCodexProjects(t, f.home, f.repo)
	writeAgyProject(t, f.home, "other", "multi", agyFolder(root), agyFolder(f.home))
	for _, kind := range []string{"codex", "agy"} {
		project := resolveNativeProject(c, f.router, root, kind)
		if project.dir != root || project.agyProjectID != "" {
			t.Fatal(project)
		}
	}
	escape := filepath.Join(root, "escape")
	if err := os.Symlink(f.home, escape); err != nil {
		t.Fatal(err)
	}
	for _, j := range []protocol.Job{{Path: f.repo}, {Path: escape}, {Path: root, ResumeHistory: []protocol.WorkerDecisionPayload{{OptionID: chooseTaskDirectory, CustomInput: f.home}}}} {
		if _, _, err := resolveTaskDir(c, "", j); err != grantRequired {
			t.Fatal(j.Path, err)
		}
	}
	d := deviceOperations{ctx: t.Context(), config: c}
	file := filepath.Join(f.repo, "file.txt")
	if err := os.WriteFile(file, []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	req := &protocol.ResourceRPC{Root: f.repo, Path: file}
	var out protocol.Message
	for _, op := range []string{"inspect", "read", "remove"} {
		req.Op = op
		if code := d.resourceSource(protocol.Message{Resource: req}, &out); code != "ACCESS_REVOKED" {
			t.Fatal(op, code)
		}
	}
	// A granted root does not authorize a symlink, or a forged path outside it.
	req.Root, req.Path, req.Op = root, filepath.Join(escape, "file.txt"), "inspect"
	if code := d.resourceSource(protocol.Message{Resource: req}, &out); code != "ACCESS_REVOKED" {
		t.Fatal(code)
	}
	req.Root, req.Path = f.repo, file
	c.selectFiles([]string{file})
	req.Op = "inspect"
	if code := d.resourceSource(protocol.Message{Resource: req}, &out); code != "" {
		t.Fatal(code)
	}
	req.Path = filepath.Join(f.repo, "sibling.txt")
	if code := d.resourceSource(protocol.Message{Resource: req}, &out); code != "ACCESS_REVOKED" {
		t.Fatal(code)
	}
}

func TestWorkingFolderGrantRPC(t *testing.T) {
	f := newProjectFixture(t)
	c := f.c
	c.DeviceType, c.NodeID, c.UserID = "server", "desk", strings.Repeat("a", 32)
	if err := c.loadFolders(); err != nil {
		t.Fatal(err)
	}
	conn, frames := workerSocket(t)
	conn.generation = strings.Repeat("b", 32)
	d := newDeviceOperations(t.Context(), c, "", conn)
	defer d.wg.Wait()
	dirs := []string{f.repo, testDir(t, filepath.Join(f.home, "two")), testDir(t, filepath.Join(f.home, "three"))}
	encode := func(paths []string, expiry time.Time) json.RawMessage {
		b, err := json.Marshal(protocol.FolderGrant{Paths: paths, ExpiresAt: expiry})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	expiry := time.Now().Add(30 * time.Second)
	m := protocol.Message{Type: protocol.GrantFolders, ConnectionID: conn.generation, NodeID: c.NodeID, UserID: c.UserID, DecisionID: strings.Repeat("c", 32), RequestID: strings.Repeat("d", 32), Payload: encode(dirs, expiry)}
	for _, bad := range []func(*protocol.Message){
		func(r *protocol.Message) { r.NodeID = "other" }, func(r *protocol.Message) { r.UserID = "other" }, func(r *protocol.Message) { r.ConnectionID = "old" }, func(r *protocol.Message) { r.Payload = encode(dirs, time.Now().Add(-time.Minute)) },
	} {
		r := m
		bad(&r)
		d.handle(r)
	}
	d.wg.Wait()
	if len(c.folders.list()) != 0 || len(frames) > 0 {
		t.Fatal("unbound grant")
	}
	send := func(r protocol.Message, want string) protocol.FolderGrantResult {
		t.Helper()
		d.handle(r)
		if want == "" {
			select {
			case <-frames:
				t.Fatal("success overtook working folder heartbeat")
			case sent := <-c.folders.changed:
				if sent == nil {
					t.Fatal("missing heartbeat fence")
				}
				close(sent)
			case <-time.After(3 * time.Second):
				t.Fatal("missing working folder heartbeat")
			}
		}
		d.wg.Wait()
		select {
		case reply := <-frames:
			var result protocol.FolderGrantResult
			if reply.Type != protocol.GrantFoldersResult || reply.DecisionID != r.DecisionID || reply.Error != want || json.Unmarshal(reply.Payload, &result) != nil {
				t.Fatal(reply.Error)
			}
			return result
		case <-time.After(3 * time.Second):
			t.Fatal("no receipt")
		}
		return protocol.FolderGrantResult{}
	}
	alias := filepath.Join(f.home, "alias")
	if err := os.Symlink(dirs[1], alias); err != nil {
		t.Fatal(err)
	}
	for n, item := range []struct{ path, code string }{{alias, "symlink"}, {filepath.Join(f.home, "missing"), "not_directory"}, {f.c.StateDir, protocol.GrantRequired}, {f.home, protocol.GrantRequired}} {
		r := m
		r.DecisionID = strings.Repeat(string(rune('0'+n)), 32)
		r.Payload = encode([]string{f.repo, item.path}, expiry)
		result := send(r, item.code)
		if len(result.Added) > 0 || result.FailedPath != item.path || len(c.folders.list()) != 0 {
			t.Fatal("partial grant")
		}
	}
	if result := send(m, ""); !slices.Equal(result.Added, dirs) {
		t.Fatal("missing batch")
	}
	generation := c.grant(f.repo)
	twice := m
	twice.DecisionID = strings.Repeat("e", 32)
	if result := send(twice, ""); len(result.Added) != 0 || generation == "" || generation != c.grant(f.repo) {
		t.Fatal("duplicate grant")
	}
	var heartbeat protocol.Message
	c.projectFolders(&heartbeat)
	if !slices.Equal(heartbeat.Metrics.WorkingFolders, dirs) {
		t.Fatal("missing server projection")
	}
	restored := c
	if err := restored.loadFolders(); err != nil || !slices.Equal(restored.folders.list(), dirs) {
		t.Fatal("not persisted", err)
	}
	if err := c.changeFolders(nil, f.repo); err != nil {
		t.Fatal(err)
	}
	d.handle(m)
	d.wg.Wait()
	if c.grant(f.repo) != "" {
		t.Fatal("replay restored revoked root")
	}
}

func TestWorkingFoldersCLI(t *testing.T) {
	for _, ref := range []string{"", "native-session"} {
		for _, kind := range []string{"agy", "codex", "claude", "gemini"} {
			j := protocol.Job{Engine: kind, SessionRef: ref, Task: "test"}
			args := executionArguments(j, engine{managed: kind}, nil, nil)
			flags := strings.Join(args, " ")
			if slices.Contains(args, "--add-dir") || strings.Contains(flags, "danger-full-access") || ref != "" && !slices.Contains(args, ref) {
				t.Fatal(args)
			}
			switch kind {
			case "codex":
				if !strings.HasPrefix(flags, "exec --sandbox workspace-write ") || !slices.Contains(args, "sandbox_workspace_write.writable_roots=[]") || (ref != "") != (args[3] == "resume") {
					t.Fatal(args)
				}
			case "claude":
				if !strings.Contains(flags, "--print --output-format stream-json --verbose") || !strings.Contains(flags, `--settings {"sandbox":{"enabled":true,"allowUnsandboxedCommands":false,"excludedCommands":[]},"permissions":{"additionalDirectories":[]}}`) {
					t.Fatal(args)
				}
			default:
				if !strings.Contains(flags, "--output-format stream-json") || slices.Contains(args, "--sandbox") != (kind == "agy" || runtime.GOOS == "darwin") {
					t.Fatal(args)
				}
			}
			if kind != "codex" && slices.Contains(executionArguments(j, engine{}, nil, &cloudPathBoundary{}), "--sandbox") {
				t.Fatal("local backend leaked into cloud")
			}
		}
	}
}

func requireFolderFailure(t *testing.T, frames <-chan protocol.Message, id string) protocol.Message {
	t.Helper()
	m := requireFrame(t, frames, protocol.WorkerResult, id)
	if m.Status != "failed" || m.Log != protocol.GrantRequired || m.Failure == nil || m.Failure.Code != "folder_grant_required" || !strings.Contains(m.Failure.SuggestedAction, "这台电脑") {
		t.Fatal(m)
	}
	return m
}

func TestWorkingFoldersSessionGeneration(t *testing.T) {
	c, j, _ := localFixture(t, "codex", "touch launched")
	j.SessionRef = "own"
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "q", OptionID: "retry"}}
	if err := saveWorkerSession(c, j.ID, j.Engine, j.SessionRef, nil, (nativeProject{dir: j.Path}).binding(c.grant(j.Path))); err != nil {
		t.Fatal(err)
	}
	if err := c.changeFolders(nil, j.Path); err != nil {
		t.Fatal(err)
	}
	grantFixture(t, &c, j.Path)
	conn, frames := workerSocket(t)
	runJob(t.Context(), c, &cache{}, conn, j)
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	requireFolderFailure(t, frames, j.ID)
	if _, err := os.Stat(filepath.Join(j.Path, "launched")); !os.IsNotExist(err) {
		t.Fatal("old session ran")
	}
}

func TestWorkingFoldersWaitingAfterReconnect(t *testing.T) {
	c, j, _ := localFixture(t, "codex", "exit 1")
	conn, frames := workerSocket(t)
	q := workerQueue{config: c, conn: conn, cache: &cache{}}
	q.ask(j, &protocol.WorkerQuestionPayload{Title: "choose"})
	requireFrame(t, frames, protocol.WorkerQuestion, j.ID)
	if err := c.changeFolders(nil, j.Path); err != nil {
		t.Fatal(err)
	}
	grantFixture(t, &c, j.Path)
	next := workerQueue{config: c, conn: conn, cache: &cache{}}
	if err := next.restoreCommands(); err != nil {
		t.Fatal(err)
	}
	requireFolderFailure(t, frames, j.ID)
	if state, err := loadCommandState(c, j.ID); err != nil || state.WaitingGrant != "" {
		t.Fatal(err, state)
	}
}

func TestWorkingFoldersRevoke(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX process fixture")
	}
	c, j, _ := localFixture(t, "codex", `sleep 60 & echo $! > started; wait`)
	other := testDir(t, filepath.Join(filepath.Dir(j.Path), "other"))
	grantFixture(t, &c, other)
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	conn, frames := workerSocket(t)
	q := workerQueue{ctx: ctx, config: c, cache: &cache{}, conn: conn, wg: &wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
	for i, path := range []string{j.Path, other, j.Path} {
		job := j
		job.ID = strings.Repeat(string("abc"[i]), 32)
		job.Path = path
		if i == 2 {
			q.mu.Lock()
			q.threshold, q.sample = 90, highLoad
			q.mu.Unlock()
		}
		q.submitDispatch(job, "")
	}
	for range 2 {
		requireFrame(t, frames, protocol.WorkerRunning, "")
	}
	for _, id := range []string{strings.Repeat("a", 32), j.ID} {
		dir := filepath.Join(workspaceRoot(c, id), "merged")
		deadline := time.Now().Add(4 * time.Second)
		for {
			if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("not started")
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	waiting := j
	waiting.ID = strings.Repeat("e", 32)
	q.mu.Lock()
	q.ask(waiting, &protocol.WorkerQuestionPayload{Title: "choose"})
	q.mu.Unlock()
	requireFrame(t, frames, protocol.WorkerQuestion, waiting.ID)
	ts := tokenSource{local: c, maintenance: &desktopCacheMaintenance{queue: &q}}
	ts.registered.Store(true)
	ts.handleFolders(folderRequest{ID: j.ID, Action: "remove", Paths: []string{j.Path}})
	seen := map[string]bool{}
	for range 3 {
		m := requireFolderFailure(t, frames, "")
		seen[m.WorkerID] = true
	}
	if len(seen) != 3 || !seen[waiting.ID] || seen[j.ID] {
		t.Fatal("unrelated worker stopped", seen)
	}
	j.ID = strings.Repeat("d", 32)
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "retry", OptionID: "retry"}}
	runJob(ctx, c, q.cache, conn, j)
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	requireFolderFailure(t, frames, j.ID)
}
