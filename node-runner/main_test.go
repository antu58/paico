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

	"github.com/antu58/skiff/packages/protocol"
	"github.com/gorilla/websocket"
)

func TestConnectTwoStageRegisterAndHeartbeat(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	writeAgentFixture(t, home, "bin/agy", `#!/bin/sh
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
`, 0700)
	writeAgentFixture(t, home, "bin/codex", "#!/bin/sh\nprintf 'codex 1.2.3\\n'\n", 0700)
	writeAgentFixture(t, home, "bin/builtin-pi", "#!/bin/sh\nexit 0\n", 0700)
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
		StateDir: t.TempDir(),
		// External agents are discovered from PATH, not only this static map.
		Engines: map[string]engine{"builtin_pi": {Executable: filepath.Join(home, "bin", "builtin-pi")}},
	}
	samples := &nodeTelemetry{}
	done := make(chan error, 1)
	start := time.Now()
	go func() { done <- connect(ctx, c, "fixture-token", samples) }()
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
	if register.Type != "register" || register.DetectedEngines == nil || !slices.Equal(register.Engines, []string{"agy", "codex", "pi"}) || register.AgentQuotas["agy"] != nil || register.Metrics == nil {
		t.Fatalf("unexpected registration: %+v", register)
	}
	if p := agyProbe(register); !p.Found || !p.Available || !p.Runnable || p.Version != "" || p.DefaultModel != "gemini-local" || p.DefaultThinking != "high" || len(p.Models) != 1 {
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
	if heartbeat.Type != "heartbeat" || heartbeat.DetectedEngines == nil || !slices.Equal(*heartbeat.DetectedEngines, []string{"codex", "agy", "pi"}) || heartbeat.ActiveWorkerIDs == nil || len(*heartbeat.ActiveWorkerIDs) != 0 {
		t.Fatalf("unexpected second frame: %+v", heartbeat)
	}
	if p := agyProbe(heartbeat); !p.Available || p.Version != "1.5.25" || p.DefaultModel != "gemini-local" || len(p.Models) != 2 || p.Models[1].ID != "gpt-online" {
		t.Fatalf("second frame is missing enriched models: %+v", p)
	}
	q := heartbeat.AgentQuotas["agy"]
	if q == nil || len(q.Windows) != 2 || q.Windows[0].Group != "Gemini Models" || *q.Windows[0].UsedPercent != 15 || q.Windows[1].Group != "Claude and GPT models" || *q.Windows[1].UsedPercent != 10 {
		t.Fatalf("second frame is missing grouped quotas: %+v", q)
	}
}

func TestBuiltinPiCredentialIsolation(t *testing.T) {
	env := builtinPiEnv([]string{"HOME=/tmp", "OPENAI_API_KEY=external", "ANTHROPIC_API_KEY=external", "OTHER_API_KEY=external", "SKIFF_TOKEN=other", "SKIFF_LLM_TOKEN=old"}, "/tmp/skiff/profile", "login-token")
	joined := strings.Join(env, "\n")
	if !strings.Contains(joined, "SKIFF_LLM_TOKEN=login-token") || !strings.Contains(joined, "PI_CODING_AGENT_DIR=/tmp/skiff/profile") || !strings.Contains(joined, "PI_CODING_AGENT_SESSION_DIR=/tmp/skiff/profile/sessions") || !strings.Contains(joined, "HOME=/tmp\n") || strings.Contains(joined, "HOME=/tmp/skiff/profile") || strings.Contains(joined, "=external") || strings.Contains(joined, "SKIFF_TOKEN=") || strings.Contains(joined, "=old") {
		t.Fatal("built-in profile must isolate all external credentials")
	}
}

func TestAgentProxyEnvironment(t *testing.T) {
	t.Setenv("HTTPS_PROXY", "http://127.0.0.1:7890")
	t.Setenv("http_proxy", "http://127.0.0.1:7890")
	t.Setenv("NO_PROXY", "localhost,127.0.0.1,::1")
	t.Setenv("SKIFF_TOKEN", "fixture-not-for-agents")
	env := safeEnv()
	for _, e := range [][]string{env, builtinPiEnv(env, "/tmp/skiff", "builtin-only-token")} {
		joined := strings.Join(e, "\n")
		if !strings.Contains(joined, "HTTPS_PROXY=http://127.0.0.1:7890") || !strings.Contains(joined, "http_proxy=http://127.0.0.1:7890") || !strings.Contains(joined, "NO_PROXY=localhost,127.0.0.1,::1") || strings.Contains(joined, "SKIFF_TOKEN=") {
			t.Fatal("Agent proxy propagation must preserve proxy settings but isolate Skiff credentials")
		}
	}
	if strings.Contains(strings.Join(env, "\n"), "SKIFF_LLM_TOKEN=") {
		t.Fatal("external Agents must not receive managed inference bearer")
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
	actual, _, err := resolveTaskDir(c, "", protocol.Job{Path: project})
	if err != nil || actual != project {
		t.Fatalf("explicit target: %q %v", actual, err)
	}
	alias := filepath.Join(project, "credential-alias")
	if err = os.Symlink(credentials, alias); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{state, root, credentials, alias, filepath.VolumeName(root) + string(filepath.Separator)} {
		if _, err = validateSafePath(state, path); err == nil {
			t.Fatalf("unsafe target accepted: %s", path)
		}
	}
}
func TestArgumentBoundaries(t *testing.T) {
	j := protocol.Job{Engine: "pi", Task: "-untrusted", Skills: []protocol.Skill{{ID: "test", Version: 1}}}
	args := arguments(j, engine{}, []string{"/tmp/SKILL.md"})
	if args[len(args)-2] != "--" || !strings.Contains(strings.Join(args, " "), "--skill /tmp/SKILL.md") {
		t.Fatalf("unexpected arguments %v", args)
	}
	j.Engine = "codex"
	args = arguments(j, engine{}, []string{"/tmp/SKILL.md"})
	if strings.Contains(strings.Join(args, " "), "--add-dir") || !strings.Contains(strings.Join(args, " "), "--sandbox workspace-write") {
		t.Fatal("cache writable or sandbox missing")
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
	routerDir, err := ensureRouterBotDir(state)
	if err != nil {
		t.Fatal(err)
	}
	escaped := filepath.Join(desktop, "escape")
	if err := os.Symlink(state, escaped); err != nil {
		t.Fatal(err)
	}
	c := config{StateDir: state}
	// Empty path launches directly in router-bot/ without any whitelist.
	if got, _, err := resolveTaskDir(c, routerDir, protocol.Job{}); err != nil || got != routerDir {
		t.Fatalf("default router dir: %q %v", got, err)
	}
	// Explicit normal paths work without allowed_repos whitelist.
	for _, path := range []string{desktop, child, sibling} {
		got, _, err := resolveTaskDir(c, routerDir, protocol.Job{Path: path})
		if err != nil || got != path {
			t.Fatalf("explicit path %q: %q %v", path, got, err)
		}
	}
	// Safety guardrails still reject /, state_dir, ancestors of state_dir, and symlink escapes into state_dir.
	for _, path := range []string{"/", root, state, escaped, desktop + "/Project/.."} {
		if _, _, err := resolveTaskDir(c, routerDir, protocol.Job{Path: path}); err == nil {
			t.Fatalf("unexpectedly accepted unsafe path %q", path)
		}
	}
	// Missing/unmounted explicit path returns os.ErrNotExist.
	if _, _, err := resolveTaskDir(c, routerDir, protocol.Job{Path: disk}); !os.IsNotExist(err) {
		t.Fatalf("unmounted path: %v", err)
	}
	file := filepath.Join(root, "config.json")
	save := func(repos []string) (config, error) {
		input := config{Server: "http://localhost:1234", UserID: strings.Repeat("a", 32), NodeID: "fixture", StateDir: state, AllowedRepos: repos, ReceivedDir: filepath.Join(root, "downloads")}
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
	c, err = save([]string{disk, desktop, "/", state})
	if err != nil || len(c.AllowedRepos) != 0 {
		t.Fatalf("legacy config should parse cleanly and retire allowed_repos: %+v %v", c.AllowedRepos, err)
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
	c := config{StateDir: state, AllowedRepos: []string{approved}}
	j := protocol.Job{ID: strings.Repeat("b", 32), Path: approved}
	dir, _, err := resolveTaskDir(c, "", j)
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
