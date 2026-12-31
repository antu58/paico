package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

// Socket tests exercise dispatch independently of build-machine contention.
// TestWorkerLoadAdmission covers queueing under CPU and GPU pressure.
func idleLoad(context.Context) (float64, float64) { return 0, -1 }

func runJob(ctx context.Context, c config, cache *cache, conn *connection, j protocol.Job) (question *protocol.WorkerQuestionPayload) {
	conn.liveProgress.enqueue(j.ID, j.Engine, 1)
	defer conn.liveProgress.remove(j.ID)
	return runJobStarted(ctx, c, cache, conn, j, nil)
}

func (q *workerQueue) cancel(id string, job *protocol.Job) {
	q.mu.Lock()
	defer q.mu.Unlock()
	q.cancelLocked(id, job)
}

func TestConnectTwoStageRegisterAndHeartbeat(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	b := newToolbox(home)
	writeManagedFixture(t, b, "agy", `#!/bin/sh
printf '%s\n' "$1" >> "$HOME/agy-calls"
case "$1" in
models)
  /bin/sleep 0.3
  printf 'gemini-local\tLocal model\ngpt-online\tOnline model\n'
  ;;
usage)
  /bin/sleep 0.3
  printf 'Gemini Models\tFive Hour Limit Remaining\t85%%\t1970-01-01T00:00:00Z\nClaude and GPT models\tWeekly Limit Remaining\t90%%\t1970-01-01T00:00:00Z\n'
  ;;
--version) printf 'agy 1.5.25\n';;
esac
`)
	writeManagedFixture(t, b, "codex", fakeCodexUsage)
	writeAgentFixture(t, home, "bin/zcode", "#!/bin/sh\nexit 0\n", 0700)
	writeAgentFixture(t, home, ".gemini/antigravity-cli/antigravity-oauth-token", "fixture", 0600)
	writeAgentFixture(t, home, ".gemini/antigravity-cli/settings.json", `{"model":"gemini-local","effort":"high"}`, 0600)
	writeAgentFixture(t, home, ".codex/auth.json", `{"tokens":{"access_token":"fixture"}}`, 0600)
	writeAgentFixture(t, home, ".codex/config.toml", "model = \"codex-local\"\n", 0600)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	sockets := make(chan *websocket.Conn, 1)
	upgrader := websocket.Upgrader{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ws/node" {
			http.NotFound(w, r)
			return
		}
		ws, err := upgrader.Upgrade(w, r, nil)
		if err != nil {
			return
		}
		defer ws.Close()
		sockets <- ws
		<-ctx.Done()
	}))
	defer server.Close()
	c := config{
		Server: server.URL, UserID: strings.Repeat("a", 32), NodeID: "two-stage", DeviceType: "desktop",
		StateDir: t.TempDir(), toolbox: b,
	}
	samples := &nodeTelemetry{}
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- connectWithTokens(ctx, c, newTokenSource("fixture-token"), samples, idleLoad) }()
	defer func() { cancel(); <-done }()
	var ws *websocket.Conn
	select {
	case ws = <-sockets:
	case <-ctx.Done():
		t.Fatal("runner did not dial")
	}
	defer ws.Close()
	read := func(m *protocol.Message) {
		t.Helper()
		_ = ws.SetReadDeadline(time.Now().Add(3 * time.Second))
		if err := ws.ReadJSON(m); err != nil {
			t.Fatal(err)
		}
	}
	agyProbe := func(m protocol.Message) protocol.AgentProbeStatus {
		t.Helper()
		if m.AgentProbes != nil {
			for _, p := range *m.AgentProbes {
				if p.Engine == "agy" {
					return p
				}
			}
		}
		t.Fatal("missing Agy probe")
		return protocol.AgentProbeStatus{}
	}

	var register protocol.Message
	read(&register)
	if elapsed := time.Since(start); elapsed >= time.Second {
		t.Fatalf("register took %s", elapsed)
	}
	if register.ProtocolVersion != protocol.NodeProtocol || register.ClientVersion == "" || register.SelfUpdate || register.Type != "register" || register.DetectedEngines == nil || len(register.Engines) != 0 || !slices.Equal(*register.DetectedEngines, []string{"codex", "agy"}) || register.AgentQuotas["agy"] != nil || register.Metrics == nil {
		t.Fatalf("unexpected registration: %+v", register)
	}
	if p := agyProbe(register); !p.Managed || !p.Found || p.Available || p.Runnable || p.Version != "" || p.Reason != "checking" || len(p.Models) != 0 {
		t.Fatalf("register should carry only local metadata: %+v", p)
	}
	if _, err := os.Stat(filepath.Join(home, "agy-calls")); !os.IsNotExist(err) {
		t.Fatalf("Agy CLI ran before registered acknowledgment: %v", err)
	}

	ack := time.Now()
	if err := ws.WriteJSON(protocol.Message{Type: "registered", NodeID: c.NodeID}); err != nil {
		t.Fatal(err)
	}
	var heartbeat protocol.Message
	read(&heartbeat)
	if elapsed := time.Since(ack); elapsed < 300*time.Millisecond || elapsed >= 3*time.Second {
		t.Fatalf("enriched heartbeat arrived after %s, expected immediate sync after slow probes", elapsed)
	}
	if heartbeat.Type != "heartbeat" || heartbeat.DetectedEngines == nil || !slices.Equal(*heartbeat.DetectedEngines, []string{"codex", "agy"}) || heartbeat.ActiveWorkerIDs == nil || len(*heartbeat.ActiveWorkerIDs) != 0 {
		t.Fatalf("unexpected second frame: %+v", heartbeat)
	}
	if q := heartbeat.AgentQuotas["codex"]; q == nil || len(q.Windows) != 2 {
		t.Fatal("no Codex quota on initial enrichment")
	}
	if p := agyProbe(heartbeat); !p.Available || p.Version != "1.5.25" || p.DefaultModel != "gemini-local" || len(p.Models) != 2 || p.Models[1].ID != "gpt-online" {
		t.Fatalf("second frame is missing enriched models: %+v", p)
	}
	q := heartbeat.AgentQuotas["agy"]
	if q == nil || len(q.Windows) != 2 || q.Windows[0].Group != "Gemini Models" || *q.Windows[0].UsedPercent != 15 || q.Windows[1].Group != "Claude and GPT models" || *q.Windows[1].UsedPercent != 10 {
		t.Fatalf("second frame is missing grouped quotas: %+v", q)
	}
}

func TestAgentProxyEnvironment(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7890")
	t.Setenv("http_proxy", "http://127.0.0.1:7890")
	t.Setenv("NO_PROXY", "localhost,127.0.0.1,::1")
	t.Setenv("ALL_PROXY", "")
	t.Setenv("all_proxy", " \t")
	t.Setenv("SKIFF_TOKEN", "fixture-not-for-agents")
	env := safeEnv()
	for _, e := range [][]string{
		env, localProcessEnv(env), processProxyEnv(), managedEnv(engine{managed: "pi-agent"}),
		(&agentDiscovery{}).GitHubCLI().Command(t.Context(), "gh").Env,
	} {
		for _, entry := range e {
			if strings.HasPrefix(entry, "all_proxy=") || strings.HasPrefix(entry, "ALL_PROXY=") {
				t.Fatal("blank or invalid proxy passed to CLI")
			}
		}
		joined := strings.Join(e, "\n")
		if !strings.Contains(joined, "HTTPS_PROXY=http://127.0.0.1:7890") || !strings.Contains(joined, "http_proxy=http://127.0.0.1:7890") || !strings.Contains(joined, "NO_PROXY=localhost,127.0.0.1,::1") || strings.Contains(joined, "SKIFF_TOKEN=") {
			t.Fatal("Agent proxy propagation must preserve proxy settings but isolate Skiff credentials")
		}
	}
}

func TestImmutableCache(t *testing.T) {
	body := []byte("# skill\nreference")
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		w.Header().Set("X-Content-SHA256", hash(body))
		w.Write(body)
	}))
	defer server.Close()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &cache{root: root, origin: server.URL, token: "test", client: server.Client()}
	j := protocol.Job{ID: strings.Repeat("a", 32), UserID: strings.Repeat("b", 32)}
	s := protocol.Skill{ID: strings.Repeat("c", 32), Version: 1, Hash: hash(body)}
	file, hit, err := c.get(context.Background(), j, s)
	if err != nil || hit {
		t.Fatalf("first read: %v %v", hit, err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(file), 0700) })
	_, hit, err = c.get(context.Background(), j, s)
	if err != nil || !hit || requests.Load() != 1 {
		t.Fatalf("cache reuse: %v %v downloads=%d", hit, err, requests.Load())
	}
	if err = os.Chmod(file, 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(file, []byte("corrupt"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = c.get(context.Background(), j, s); err == nil {
		t.Fatal("corrupt cache accepted")
	}
}
func TestBadHashRejected(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-SHA256", strings.Repeat("a", 64))
		w.Write([]byte("not matching"))
	}))
	defer server.Close()
	c := &cache{root: t.TempDir(), origin: server.URL, token: "test", client: server.Client()}
	j := protocol.Job{ID: strings.Repeat("a", 32), UserID: strings.Repeat("b", 32)}
	s := protocol.Skill{ID: strings.Repeat("c", 32), Version: 1, Hash: strings.Repeat("a", 64)}
	if _, _, err := c.get(context.Background(), j, s); err == nil {
		t.Fatal("hash mismatch accepted")
	}
}

func TestSkillReferenceCache(t *testing.T) {
	body, refBody := []byte("# skill"), []byte("reference")
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		b := body
		if r.URL.Query().Get("file") == "references/guide.md" {
			b = refBody
		}
		w.Header().Set("X-Content-SHA256", hash(b))
		_, _ = w.Write(b)
	}))
	defer srv.Close()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &cache{root: root, origin: srv.URL, token: "fixture", client: srv.Client()}
	j := protocol.Job{ID: strings.Repeat("a", 32), UserID: strings.Repeat("b", 32)}
	s := protocol.Skill{ID: strings.Repeat("c", 32), Version: 1, Hash: hash(body), References: []protocol.SkillReference{{Path: "references/guide.md", Hash: hash(refBody), Size: int64(len(refBody))}}}
	file, hit, err := c.get(context.Background(), j, s)
	if err != nil || hit {
		t.Fatal(hit, err)
	}
	dir := filepath.Dir(file)
	t.Cleanup(func() { _ = os.Chmod(dir, 0700); _ = os.Chmod(filepath.Join(dir, "references"), 0700) })
	b, err := os.ReadFile(filepath.Join(dir, "references", "guide.md"))
	if err != nil || string(b) != string(refBody) {
		t.Fatal(err, string(b))
	}
	_, hit, err = c.get(context.Background(), j, s)
	if err != nil || !hit || requests.Load() != 2 {
		t.Fatal(hit, err, requests.Load())
	}
	sBad := s
	sBad.References = []protocol.SkillReference{{Path: "../escape", Hash: hash(refBody), Size: int64(len(refBody))}}
	if _, _, err = c.get(context.Background(), j, sBad); err == nil {
		t.Fatal("unsafe skill path accepted")
	}
	c.retire(s.ID, 0)
	c.release(s)
	c.release(s)
	if _, err = os.Stat(dir); !os.IsNotExist(err) {
		t.Fatal("retired package retained", err)
	}
}
func TestRetirementWaitsForActiveReferences(t *testing.T) {
	body := []byte("reference")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Content-SHA256", hash(body))
		w.Write(body)
	}))
	defer srv.Close()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &cache{root: root, origin: srv.URL, token: "test", client: srv.Client()}
	j := protocol.Job{ID: strings.Repeat("a", 32), UserID: strings.Repeat("b", 32)}
	s := protocol.Skill{ID: strings.Repeat("c", 32), Version: 1, Hash: hash(body)}
	file, _, err := c.get(context.Background(), j, s)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(filepath.Dir(file), 0700) })
	_, _, err = c.get(context.Background(), j, s)
	if err != nil {
		t.Fatal(err)
	}
	c.retire(s.ID, 0)
	if _, err = os.Stat(file); err != nil {
		t.Fatal("active snapshot prematurely removed")
	}
	c.release(s)
	if _, err = os.Stat(file); err != nil {
		t.Fatal("other active snapshot prematurely removed")
	}
	c.release(s)
	if _, err = os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("retired cache was not removed")
	}
}
func TestExplicitTaskDirectorySafety(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	state, project, credentials := filepath.Join(root, "state"), filepath.Join(root, "project"), filepath.Join(root, ".ssh")
	for _, dir := range []string{state, project, credentials} {
		if err = os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	c := config{StateDir: state}
	t.Setenv("HOME", root)
	actual, _, err := resolveTaskDir(c, protocol.Job{Path: project})
	if err != nil || actual != project {
		t.Fatalf("explicit target: %q %v", actual, err)
	}
	alias := filepath.Join(project, "credential-alias")
	if err = os.Symlink(credentials, alias); err != nil {
		t.Fatal(err)
	}
	c.toolbox = newToolbox(testDir(t, filepath.Join(root, "tools")))
	testDir(t, c.toolbox.root)
	for _, path := range []string{state, c.toolbox.root, credentials, alias, testDir(t, filepath.Join(root, ".aws")), testDir(t, filepath.Join(root, ".gnupg")), testDir(t, filepath.Join(root, "Library", "Keychains"))} {
		if _, _, err = resolveTaskDir(c, protocol.Job{Path: path}); err == nil {
			t.Fatalf("unsafe target accepted: %s", path)
		}
	}
}
func TestArgumentBoundaries(t *testing.T) {
	j := protocol.Job{Engine: "codex", Task: "-untrusted", Skills: []protocol.Skill{{ID: "test", Version: 1}}}
	args := executionArguments(j, engine{})
	if strings.Contains(strings.Join(args, " "), "--add-dir") || !strings.Contains(strings.Join(args, " "), "--sandbox danger-full-access") {
		t.Fatal("unexpected Codex native flags")
	}
}

func TestTaskWorkspace(t *testing.T) {
	c, j, _ := localFixture(t, "codex", "")
	home := filepath.Dir(j.Path)
	t.Setenv("HOME", home)
	t.Setenv("PAICO_WORKSPACES_DIR", "")
	j.Path = ""
	resolve := func(want string) string {
		t.Helper()
		dir, _, err := resolveTaskDir(c, j)
		if err != nil || dir != want {
			t.Fatalf("workspace: %q want %q: %v", dir, want, err)
		}
		if info, err := os.Stat(dir); err != nil || !info.IsDir() || info.Mode().Perm() != 0700 {
			t.Fatal("not a private directory")
		}
		return dir
	}
	resolve(filepath.Join(home, ".paico", "workspaces", j.ID))
	root := filepath.Join(home, "custom")
	t.Setenv("PAICO_WORKSPACES_DIR", root)
	j.TaskID = strings.Repeat("c", 32)
	dir := resolve(filepath.Join(root, j.TaskID))
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatal("not empty")
	}
	writeFixture(t, filepath.Join(dir, "output"), "first")
	alias := filepath.Join(home, "workspace-link")
	if err := os.Symlink(root, alias); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PAICO_WORKSPACES_DIR", alias)
	j.ID = strings.Repeat("d", 32)
	checkFixture(t, filepath.Join(resolve(dir), "output"), "first")
	j.TaskID = strings.Repeat("e", 32)
	if other := resolve(filepath.Join(root, j.TaskID)); other == dir {
		t.Fatal("shared directory")
	}
	j.TaskID = strings.Repeat("f", 32)
	if err := os.Symlink(home, filepath.Join(root, j.TaskID)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{j.TaskID, "../state"} {
		j.TaskID = id
		if _, _, err := resolveTaskDir(c, j); err == nil {
			t.Fatal("unsafe workspace")
		}
	}
	j.TaskID = ""
	t.Setenv("PAICO_WORKSPACES_DIR", filepath.Join(c.StateDir, "unsafe"))
	resolve(filepath.Join(home, ".paico", "workspaces", j.ID))
	if _, err := os.Stat(filepath.Join(c.StateDir, "unsafe")); !os.IsNotExist(err) {
		t.Fatal("created a workspace inside state")
	}
}

func TestTaskDirectoryBoundariesAndLegacyAllowedRepos(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	desktop, sibling, state, disk := filepath.Join(root, "Desktop"), filepath.Join(root, "Desktop2"), filepath.Join(root, "state"), filepath.Join(root, "Volumes", "FanXiang")
	child := filepath.Join(desktop, "Project")
	for _, dir := range []string{child, sibling, state} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	escaped := filepath.Join(desktop, "escape")
	if err := os.Symlink(state, escaped); err != nil {
		t.Fatal(err)
	}
	c := config{StateDir: state}
	t.Setenv("HOME", root)
	for _, path := range []string{desktop, child, sibling} {
		got, _, err := resolveTaskDir(c, protocol.Job{Path: path})
		if err != nil || got != path {
			t.Fatalf("explicit path %q: %q %v", path, got, err)
		}
	}
	for _, path := range []string{state, escaped, desktop + "/Project/.."} {
		if _, _, err := resolveTaskDir(c, protocol.Job{Path: path}); err == nil {
			t.Fatalf("unexpectedly accepted unsafe path %q", path)
		}
	}
	if _, _, err := resolveTaskDir(c, protocol.Job{Path: disk}); !os.IsNotExist(err) {
		t.Fatalf("unmounted path: %v", err)
	}
	file := filepath.Join(root, "config.json")
	save := func(repos []string) (config, error) {
		input := map[string]any{"server": "http://localhost:1234", "user_id": strings.Repeat("a", 32), "node_id": "fixture", "state_dir": state, "allowed_repos": repos, "received_dir": filepath.Join(root, "downloads")}
		b, err := json.Marshal(input)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, b, 0600); err != nil {
			t.Fatal(err)
		}
		return parseConfig(file)
	}
	// Legacy allowed_repos entries (even stale/invalid ones) never block startup.
	if _, err = save([]string{disk, desktop, "/", state}); err != nil {
		t.Fatal(err)
	}
	if b, _ := json.Marshal(protocol.Message{Type: "register"}); strings.Contains(string(b), "allowed_repos") {
		t.Fatalf("obsolete field remained: %s", b)
	}
}

func TestNonGitWorkDirectory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	approved, state := filepath.Join(root, "Project"), filepath.Join(root, "state")
	if err = os.Mkdir(approved, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(state, 0700); err != nil {
		t.Fatal(err)
	}
	c := config{StateDir: state}
	j := protocol.Job{ID: strings.Repeat("b", 32), Path: approved}
	dir, _, err := resolveTaskDir(c, j)
	if err != nil || dir != approved {
		t.Fatalf("non-Git work directory: %s %v", dir, err)
	}
	if err = os.WriteFile(filepath.Join(dir, "fixture"), []byte("preserve"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(approved, "fixture")); err != nil {
		t.Fatal(err)
	}
}
