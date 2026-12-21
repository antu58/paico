package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/packages/storageusage"
)

func TestUserContainerSettings(t *testing.T) {
	root := t.TempDir()
	t.Setenv(containerEnv+"MODE", "local")
	if m, err := containerSettings(root); m != nil || err != nil {
		t.Fatal("explicit local mode needs no Docker")
	}
	t.Setenv(containerEnv+"MODE", "fallback")
	if _, err := containerSettings(root); err == nil {
		t.Fatal("unknown mode silently accepted")
	}
	t.Setenv(containerEnv+"MODE", "docker")
	t.Setenv("PATH", root)
	if _, err := containerSettings(root); err == nil {
		t.Fatal("missing CLI must not downgrade Docker mode")
	}
	vol := mountRoot{volume: "project_worker-workspaces"}
	if got := vol.mount("user/skills", "/run/skills", true); got != "type=volume,src=project_worker-workspaces,volume-nocopy,volume-subpath=user/skills,readonly,dst=/run/skills" {
		t.Fatal(got)
	}
	paths := newCloudPathBoundary(config{shared: &sharedTenant{root: root}}, sharedWorkspace{})
	if q := paths.permissionQuestion("open /workspace: permission denied", ""); q == nil || strings.Contains(q.Summary, "无法访问 /") {
		t.Fatalf("false root permission diagnostic: %+v", q)
	}
}

func TestContainerMountTranslation(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "docker"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", root)
	for k, v := range map[string]string{
		"MODE": "", "WORKER_VOLUME": "skiff_worker-workspaces", "HOST_ROOT": "/fixture/workers",
		"HOST_AGENTS": "/fixture/agents", "AGENTS_VOLUME": "", "IMAGE": "fixture",
		"CPUS": "0.5", "MEMORY": "512m", "PIDS": "64", "IDLE_SECONDS": "",
	} {
		t.Setenv(containerEnv+k, v)
	}
	m, err := containerSettings(root)
	if err != nil || m == nil || m.idle != 15*time.Minute {
		t.Fatalf("Docker default: %v", err)
	}
	user := strings.Repeat("c", 32)
	if m.forUser("../") != nil {
		t.Fatal("invalid user accepted")
	}
	args := strings.Join(m.forUser(user).createArgs(), " ")
	for _, expected := range []string{"--cpus=0.5", "--memory=512m", "--pids-limit=64",
		"src=/fixture/workers/.sandboxes/" + user + "/workspace,", "src=/fixture/workers/user-tool-homes/" + user + ",",
		"src=/fixture/agents/bin,bind-recursive=disabled,readonly,dst=" + containerBin} {
		if !strings.Contains(args, expected) {
			t.Errorf("missing %s", expected)
		}
	}
	for _, forbidden := range []string{root, "docker.sock", "user-cli-homes", "volume-subpath", "CLOUD_NODE_SECRET"} {
		if strings.Contains(args, forbidden) {
			t.Errorf("unsafe binding %s", forbidden)
		}
	}
	for k, v := range map[string]string{"CPUS": "NaN", "MEMORY": "0", "PIDS": "-1", "IDLE_SECONDS": "0", "HOST_ROOT": "/tmp,src=/"} {
		t.Run(k, func(t *testing.T) {
			t.Setenv(containerEnv+k, v)
			if _, err := containerSettings(root); err == nil {
				t.Fatal("unsafe setting accepted")
			}
		})
	}
}

func TestUserContainerCommandProxyEnv(t *testing.T) {
	f := newOuterSandboxFixture(t)
	box, c := f.box, f.c
	proxies := []string{
		"HTTP_PROXY=http://proxy.invalid", "HTTPS_PROXY=http://proxy.invalid", "ALL_PROXY=socks5://proxy.invalid", "NO_PROXY=skiff-server,localhost",
		"http_proxy=http://proxy.invalid", "https_proxy=http://proxy.invalid", "all_proxy=socks5://proxy.invalid", "no_proxy=skiff-server,localhost",
	}
	env := append(slices.Clone(proxies), "HTTP_PROXY=", "https_proxy= \t", "ALL_PROXY=bad\nvalue", "no_proxy=bad\rvalue", "http_proxy=bad\x00value",
		"NO_PROXY", "Http_Proxy=invalid", "CUSTOM_PROXY=invalid", "PATH=/host", "CLOUD_NODE_SECRET=fixture", "OPENAI_API_KEY=fixture")
	if !slices.Equal(localProcessEnv(env), append(slices.Clone(proxies), "PATH=/host")) {
		t.Fatal("local CLI proxy allowlist mismatch")
	}
	j := protocol.Job{Engine: "agy", ID: c.workerID, UserID: c.UserID, NodeID: c.NodeID}
	args := arguments(j, engine{}, nil)
	cmd, err := f.command(t, j, "/usr/bin/agy", args, append(env, "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE=/host/selection.json")...)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{box.manager.docker, "exec"}
	for _, item := range proxies {
		want = append(want, "--env", item)
	}
	want = append(want, "--env", "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE="+containerHome+"/.zcode/v2/selection.json", box.id, "/usr/bin/setsid", "--wait", "--", "/usr/bin/agy", "--dangerously-skip-permissions")
	if !slices.Equal(cmd.Args, append(want, args...)) {
		t.Fatal("unexpected docker exec arguments or environment")
	}
}

func TestPiWorkerContainerAdmission(t *testing.T) {
	f := newOuterSandboxFixture(t)
	box, c := f.box, f.c
	c.StateDir = c.shared.root
	if err := os.Mkdir(c.StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	box.manager.piWorker = true
	writeAgentFixture(t, box.manager.root, "docker", `#!/bin/sh
set -eu
case "$1" in
 ps) echo running ;;
 inspect) cat "$0.state" ;;
 exec)
   [ "$2" = -i ] || exit 0
   case "$*" in *fixture-secret*) exit 1;; *"/usr/local/bin/node /opt/pi/pi-worker.mjs "*) ;; *) exit 1;; esac
   grep -q fixture-secret
   if [ -f "$HOME/limited" ]; then echo "HTTP 429" >&2; exit 1; fi
   echo '{"text":"fixture-"}'
   echo '{"text":"secret\n"}'
   echo '{"type":"worker_result","summary":"done fixture-secret"}' ;;
esac
`, 0700)
	job := protocol.Job{ID: c.workerID, UserID: c.UserID, NodeID: "cloud", Engine: "pi", AuthKind: "pi:binding", Model: "same", Thinking: "high", Task: "fixture"}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/admit") {
			var in map[string]string
			if json.NewDecoder(r.Body).Decode(&in) != nil || in["model"] != job.Model || in["thinking"] != job.Thinking || in["auth_kind"] != job.AuthKind {
				t.Error("wrong Pi account selection")
			}
			w.Write([]byte(`{"credential":{"type":"api_key","key":"fixture-secret"}}`))
			return
		}
		w.Write([]byte(`{"lease":"fixture"}`))
	}))
	defer srv.Close()
	c.Server = srv.URL
	conn, frames := workerSocket(t)
	conn.liveProgress.enqueue(job.ID, job.Engine, 1)
	runJob(t.Context(), c, &cache{}, conn, job)
	requireFrame(t, frames, protocol.WorkerRunning, job.ID)
	result := requireFrame(t, frames, protocol.WorkerResult, job.ID)
	if result.Status != "succeeded" || result.Log != "done [redacted]" || strings.Contains(conn.liveProgress.snapshot(job.ID).OutputTail, "fixture-") {
		t.Fatalf("Pi run or redaction failed: %s", result.Status)
	}
	if _, err := os.Lstat(box.runtimePath("home")); !os.IsNotExist(err) {
		t.Fatal("staged HOME survived Pi")
	}
	writeAgentFixture(t, box.manager.root, "limited", "1", 0600)
	runJob(t.Context(), c, &cache{}, conn, job)
	requireFrame(t, frames, protocol.WorkerRunning, job.ID)
	result = requireFrame(t, frames, protocol.WorkerResult, job.ID)
	if result.Status != "failed" || result.Failure == nil || result.Failure.Code != "agent_rate_limited" {
		t.Fatal("Pi rate limit was lost")
	}
}

func TestContainerAgyUnifiedProfileAtLaunch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Docker fixture requires /bin/sh")
	}
	for _, tc := range []struct{ name, change string }{
		{"unchanged", ":"},
		{"denied", `touch "$HOME/deny"`},
		{"expired", `touch "$HOME/expired"`},
		{"rotated", `mv "$HOME/replacement" "$source"`},
		{"revoked", `rm "$source" "$source-session"`},
		{"missing marker", `rm "$staged-session"`},
		{"nonempty marker", `echo invalid > "$staged-session"`},
		{"linked profile", `ln "$staged" "$HOME/alias"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOuterSandboxFixture(t)
			box, c := f.box, f.c
			root, user := box.manager.root, box.user
			t.Setenv("SKIFF_USER_CLI_HOMES_DIR", filepath.Join(root, "profiles"))
			src := filepath.Join(cliHomesRoot(), protocol.ProviderPool, "agy")
			writeAgentFixture(t, src, agyUnified, "synthetic-first", 0600)
			writeAgentFixture(t, src, agySession, "", 0600)
			writeAgentFixture(t, root, "replacement", "synthetic-second", 0600)
			// Docker ps runs after transfer but before the final login check.
			writeAgentFixture(t, root, "docker", `#!/bin/sh
set -eu
case "$1" in
  ps)
    source="$HOME/profiles/`+protocol.ProviderPool+`/agy/`+agyUnified+`"
    staged="$HOME/.sandboxes/`+user+`/runtime/home/`+agyUnified+`"
    test -s "$staged" && test -f "$staged-session" || exit 1
    `+tc.change+`
    echo running ;;
  inspect) cat "$0.state" ;;
  exec)
    if [ "$3" != /bin/bash ]; then
      touch "$HOME/launched"
      if [ -f "$HOME/expired" ]; then
        echo '{"event":"result","result":{"status":"ERROR","error":"401 Unauthorized token=private"}}'
      elif [ -f "$HOME/deny" ]; then
        echo '{"event":"result","result":{"status":"SUCCESS","conversation_id":"fixture-conversation","denied_actions":[{"action":"write_file"}]}}'
      else
        echo '{"event":"result","result":{"status":"SUCCESS","conversation_id":"fixture-conversation","response":"fixture completed"}}'
      fi
    fi ;;
esac
`, 0700)
			exe := filepath.Join(box.manager.agents.host, "bin", "agy")
			writeAgentFixture(t, box.manager.agents.host, "bin/agy", "#!/bin/sh\nexit 1\n", 0700)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				_, _ = w.Write([]byte(`{"lease":"fixture"}`))
			}))
			defer srv.Close()
			c.StateDir = c.shared.root
			if err := os.Mkdir(c.StateDir, 0700); err != nil {
				t.Fatal(err)
			}
			c.Engines = map[string]engine{"agy": {Executable: exe}}
			c.Server = srv.URL
			job := protocol.Job{ID: user, UserID: user, NodeID: c.NodeID, Engine: "agy", AuthKind: "cli_login", Task: "fixture"}
			conn, frames := workerSocket(t)
			runJob(t.Context(), c, &cache{}, conn, job)
			requireFrame(t, frames, protocol.WorkerRunning, job.ID)
			result := requireFrame(t, frames, protocol.WorkerResult, job.ID)
			if _, err := os.Lstat(box.runtimePath("home")); !os.IsNotExist(err) {
				t.Fatal("runtime retained the staged profile after the turn")
			}
			_, launchErr := os.Stat(filepath.Join(root, "launched"))
			if tc.name == "unchanged" {
				if launchErr != nil || result.Status != "succeeded" || result.Log != "fixture completed" {
					t.Fatalf("unchanged login rejected: %s %s", result.Status, result.Log)
				}
			} else if tc.name == "expired" {
				if result.Status != "failed" || result.Failure == nil || result.Failure.Code != "agent_auth_expired" || strings.Contains(result.Log, "private") {
					t.Fatal("Agy authentication failure lost")
				}
			} else if tc.name == "denied" {
				if launchErr != nil || result.Status != "failed" || result.Log != approvalFailure {
					t.Fatal("Agy SUCCESS masked a denied write")
				}
			} else if !os.IsNotExist(launchErr) || result.Status != "failed" || result.Log != "Agy 登录资料已变更" {
				t.Fatalf("changed login not blocked before launch: %s %s", result.Status, result.Log)
			}
		})
	}
}

type outerSandboxFixture struct {
	box    *userContainer
	c      config
	header string
	host   map[string]any
}

func newOuterSandboxFixture(t *testing.T) *outerSandboxFixture {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("Docker CLI fixture uses /bin/sh")
	}
	root, err := filepath.EvalSymlinks(isolatedAgentHome(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", root)
	m := &userContainers{root: root, workers: mountRoot{host: root}, agents: mountRoot{host: filepath.Join(root, "agents"), volume: "fixture_agents"},
		tools: mountRoot{host: filepath.Join(root, "tools")}, cpus: "1", memory: "1g", pids: "128",
		scope: "fixture", network: strings.Repeat("9", 64), docker: filepath.Join(root, "docker"), users: map[string]*userContainer{}, idle: time.Hour}
	m.lock, err = os.Create(filepath.Join(root, "lock"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { m.lock.Close() })
	box := m.forUser(strings.Repeat("a", 32))
	box.id = strings.Repeat("b", 64)
	t.Cleanup(box.disarm)
	c := config{NodeID: "cloud", UserID: box.user, shared: &sharedTenant{box: box, root: filepath.Join(root, box.user)}, workerID: strings.Repeat("c", 32)}
	// Stub only Docker transport. Build the inspected identity and mount set
	// separately from createArgs, including both supported mount types.
	const script = `#!/bin/sh
case "$1" in
 ps) echo running ;;
 inspect) cat "$0.state" ;;
 *) exit 1 ;;
esac
`
	if err := os.WriteFile(m.docker, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	var mounts []map[string]any
	for dir, target := range map[string]string{"workspace": containerWork, "runtime": "/run/skiff", "tmp": "/tmp", "skills": "/run/skills", "tools": "/data/user-tool-home"} {
		src := filepath.Join(box.dir, dir)
		if dir == "tools" {
			src = filepath.Join(root, "user-tool-homes", box.user)
		}
		mounts = append(mounts, map[string]any{"Type": "bind", "Source": src, "Target": target, "ReadOnly": dir == "skills" || dir == "tools", "BindOptions": map[string]bool{"NonRecursive": true}})
	}
	mounts = append(mounts, map[string]any{"Type": "volume", "Source": "fixture_agents", "Target": containerBin, "ReadOnly": true, "VolumeOptions": map[string]any{"Subpath": "bin", "NoCopy": true}})
	host := map[string]any{"Mounts": mounts, "ReadonlyRootfs": true, "IpcMode": "none", "SecurityOpt": []string{"no-new-privileges:true"}, "CapDrop": []string{"ALL"}, "Memory": 1 << 30, "NanoCpus": 1e9, "PidsLimit": 128}
	header := box.id + " /" + box.name() + " true 1000:1000 /workspace 6 " + m.scope + " 1 " + m.network + " "
	f := &outerSandboxFixture{box: box, c: c, header: header, host: host}
	f.save(t)
	return f
}

func (f *outerSandboxFixture) save(t *testing.T) {
	t.Helper()
	data, err := json.Marshal(f.host)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.box.manager.docker+".state", append([]byte(f.header), data...), 0600); err != nil {
		t.Fatal(err)
	}
}

func (f *outerSandboxFixture) command(t *testing.T, j protocol.Job, exe string, args []string, env ...string) (*exec.Cmd, error) {
	t.Helper()
	box, c := f.box, f.c
	if err := box.begin(c); err != nil {
		t.Fatal(err)
	}
	defer box.disarm()
	defer box.end()
	c.turnDir = t.TempDir()
	c.StateDir = filepath.Join(c.turnDir, "state")
	for _, dir := range []string{"state/home", "router-bot/memory"} {
		if err := os.MkdirAll(filepath.Join(c.turnDir, dir), 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(c.turnDir, "router-bot/MEMORY.md"), nil, 0600); err != nil {
		t.Fatal(err)
	}
	return box.command(t.Context(), c, j, exe, args, nil, env)
}

func TestCodexOuterSandboxOnlyInVerifiedUserContainer(t *testing.T) {
	f := newOuterSandboxFixture(t)
	box, c, m := f.box, f.c, f.box.manager
	if !slices.Contains(box.createArgs(), "--network="+m.network) {
		t.Fatal("missing dedicated network")
	}
	j := protocol.Job{UserID: box.user, NodeID: "cloud", ID: c.workerID, Engine: "codex", Model: "fixture", Thinking: "medium", Task: "private goal"}
	exe := containerBin + "/codex"
	for _, ref := range []string{"", "fixture-session"} {
		j.SessionRef = ref
		args := executionArguments(j, engine{}, nil, newCloudPathBoundary(c, sharedWorkspace{}))
		for _, safe := range [][]string{args, arguments(j, engine{}, nil)} {
			flags := strings.Join(safe, " ")
			if !strings.Contains(flags, "workspace-write") || strings.Contains(flags, "danger-full-access") || strings.Contains(flags, "approval_policy") {
				t.Fatal("unsafe host policy")
			}
		}
		cmd, err := f.command(t, j, exe, args)
		if err != nil {
			t.Fatal(err)
		}
		flags := strings.Join(cmd.Args, " ")
		if cmd.Path != m.docker || !strings.Contains(flags, box.id+" /usr/bin/setsid --wait -- "+exe+" exec ") || strings.Contains(flags, "workspace-write") ||
			!strings.Contains(flags, `-c sandbox_mode="danger-full-access" -c approval_policy="never"`) || strings.Contains(flags, "resume") != (ref != "") ||
			!strings.HasSuffix(flags, j.Task) || strings.Contains(flags, "GH_CONFIG_DIR") {
			t.Fatal("wrong Docker exec policy")
		}
	}
}

func TestAgyOuterSandboxOnlyInVerifiedUserContainer(t *testing.T) {
	f := newOuterSandboxFixture(t)
	box, c := f.box, f.c
	// A valid tool login must not widen the sandbox or add GitHub env.
	for _, name := range []string{"account", ".gitconfig", "gh/hosts.yml"} {
		writeAgentFixture(t, box.manager.tools.host, filepath.Join(box.user, "github", name), "", 0600)
	}
	if ready, err := box.githubReady(); !ready || err != nil {
		t.Fatal("incomplete tool fixture")
	}
	j := protocol.Job{UserID: c.UserID, NodeID: c.NodeID, ID: c.workerID, Engine: "agy", Model: "fixture", Thinking: "medium", Task: "fixture\n--flag-like text"}
	exe := containerBin + "/agy"
	for _, ref := range []string{"", "fixture-session"} {
		j.SessionRef = ref
		// Neither a device nor a shared host without Docker gains permission.
		host := arguments(j, engine{}, nil)
		local := c
		local.shared = &sharedTenant{root: c.shared.root}
		args := executionArguments(j, engine{}, nil, newCloudPathBoundary(local, sharedWorkspace{}))
		want := []string{"--output-format", "stream-json"}
		if ref != "" {
			want = append(want, "--resume", ref)
		}
		want = append(want, "--model", "fixture", "--effort", "medium")
		printArg := "--print=\nTask:\n" + j.Task
		if !slices.Contains(host, "--sandbox") || !slices.Equal(args, append(want, printArg)) {
			t.Fatal("unexpected non-container Agy policy")
		}
		project := nativeProject{agyProjectID: "fixture-project"}
		args = project.agyArguments(args, ref)
		if ref == "" {
			want = append(want, "--project", project.agyProjectID)
		} else {
			args = slices.Insert(args, len(args)-1, "--add-dir", containerWork)
			want = append(want, "--add-dir", containerWork)
		}
		want = append(want, printArg)
		cmd, err := f.command(t, j, exe, args)
		if err != nil {
			t.Fatal(err)
		}
		prefix := []string{box.manager.docker, "exec", box.id, "/usr/bin/setsid", "--wait", "--", exe, "--dangerously-skip-permissions"}
		if box.toolMount || cmd.Path != box.manager.docker || !slices.Equal(cmd.Args, append(prefix, want...)) || !slices.Equal(args, want) {
			t.Fatal("Docker-only Agy policy changed host argv, prompt, or mounts")
		}
	}
	for _, args := range [][]string{nil, {"--print=fixture", "--interactive"}} {
		if cmd, err := f.command(t, j, exe, args); err == nil || cmd != nil {
			t.Fatal("unsafe Agy invocation admitted")
		}
	}
}

func TestOuterSandboxRejectsUnverifiedExec(t *testing.T) {
	for _, engineName := range []string{"codex", "agy", "pi"} {
		t.Run(engineName, func(t *testing.T) {
			f := newOuterSandboxFixture(t)
			box, c := f.box, f.c
			j := protocol.Job{UserID: c.UserID, NodeID: c.NodeID, ID: c.workerID, Engine: engineName}
			exe := containerBin + "/" + engineName
			args := arguments(j, engine{}, nil)
			original := slices.Clone(args)
			reject := func(reason string) {
				t.Helper()
				cmd, err := f.command(t, j, exe, args)
				if err == nil || cmd != nil || !slices.Equal(args, original) {
					t.Fatal("unsafe exec or host argv mutation: " + reason)
				}
			}
			for _, bad := range []config{{}, {NodeID: "cloud", UserID: c.UserID}, {NodeID: "local", shared: c.shared, UserID: c.UserID}, {NodeID: "cloud", shared: c.shared, UserID: strings.Repeat("d", 32)}} {
				if box.owns(bad) || box.verifiedOuterSandbox(t.Context(), bad, j, exe) {
					t.Fatal("foreign caller admitted")
				}
			}
			if (*userContainer)(nil).verifiedOuterSandbox(t.Context(), c, j, exe) || box.verifiedOuterSandbox(t.Context(), c, j, "/workspace/tool") {
				t.Fatal("missing container or untrusted executable admitted")
			}
			for _, field := range []*string{&j.ID, &j.NodeID, &j.UserID} {
				before := *field
				*field = strings.Repeat("f", 32)
				reject("foreign job")
				*field = before
			}
			box.toolMount = true
			if box.verifiedOuterSandbox(t.Context(), c, j, exe) {
				t.Fatal("private tool mount admitted")
			}
			reject("cannot replace previous tool mount")
			box.toolMount = false
			header := f.header
			for _, field := range []string{box.id, box.name(), " true ", "1000:1000", "/workspace", " 6 ", box.manager.scope, " 1 ", box.manager.network} {
				f.header = strings.Replace(header, field, " invalid ", 1)
				f.save(t)
				reject(field)
			}
			f.header = header
			for field, bad := range map[string]any{
				"Privileged": true, "ReadonlyRootfs": false, "IpcMode": "host", "PidMode": "host",
				"CapAdd": []string{"SYS_ADMIN"}, "CapDrop": []string{"ALL", "CHOWN"}, "SecurityOpt": []string{"no-new-privileges:false"},
				"Binds": []string{"/extra"}, "Devices": []string{"extra"}, "Mounts": nil,
				"Memory": 2 << 30, "NanoCpus": 2e9, "PidsLimit": 256,
			} {
				before := f.host[field]
				f.host[field] = bad
				f.save(t)
				reject(field)
				f.host[field] = before
			}
			mounts := f.host["Mounts"].([]map[string]any)
			for _, mount := range mounts {
				before := mount["Source"]
				mount["Source"] = box.manager.root
				f.save(t)
				reject(mount["Target"].(string))
				mount["Source"] = before
			}
			if err := os.Remove(box.manager.docker + ".state"); err != nil {
				t.Fatal(err)
			}
			reject("Docker inspect failed")
		})
	}
}

func TestToolMountFences(t *testing.T) {
	root := t.TempDir()
	m := &userContainers{tools: mountRoot{host: root, volume: "test_user-tool-homes"}, users: map[string]*userContainer{}}
	box := m.forUser(strings.Repeat("a", 32))
	box.toolMount = true
	args := strings.Join(box.createArgs(), " ")
	if !strings.Contains(args, "src=test_user-tool-homes,volume-nocopy,volume-subpath="+box.user+",readonly,dst=/data/user-tool-home") {
		t.Fatal("missing private subpath")
	}
	if ok, err := box.githubReady(); ok || err != nil {
		t.Fatal("missing profile should not be injected")
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(root, box.user)); err != nil {
		t.Skip("symlink unavailable")
	}
	if ok, err := box.githubReady(); ok || err == nil {
		t.Fatal("tool root symlink accepted")
	}
}

// Run with SKIFF_TEST_USER_CONTAINER_IMAGE set to a local sandbox image. No
// real CLI account or Core instance is used. All mounts live under t.TempDir.
func TestDockerUserContainerLifecycle(t *testing.T) {
	image := os.Getenv("SKIFF_TEST_USER_CONTAINER_IMAGE")
	if image == "" {
		t.Skip("set SKIFF_TEST_USER_CONTAINER_IMAGE to run the real Docker integration")
	}
	check := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	check(err)
	workers, agents, profiles := filepath.Join(base, "workers"), filepath.Join(base, "agents"), filepath.Join(base, "profiles")
	check(os.MkdirAll(filepath.Join(agents, "bin"), 0700))
	check(os.MkdirAll(workers, 0700))
	t.Setenv("SKIFF_USER_CLI_HOMES_DIR", profiles)
	tools := filepath.Join(base, "tools")
	t.Setenv("SKIFF_USER_TOOL_HOMES_DIR", tools)
	t.Setenv(containerEnv+"TOOLS_VOLUME", "")
	for k, v := range map[string]string{"MODE": "docker", "HOST_ROOT": workers, "HOST_AGENTS": agents, "WORKER_VOLUME": "", "AGENTS_VOLUME": "", "IMAGE": image, "IDLE_SECONDS": "2", "CPUS": "", "MEMORY": "", "PIDS": ""} {
		t.Setenv(containerEnv+k, v)
	}
	m, err := containerSettings(workers)
	check(err)
	check(m.recover(t.Context()))
	t.Cleanup(m.close)
	other, err := containerSettings(workers)
	check(err)
	if err := other.recover(t.Context()); err == nil {
		t.Fatal("two supervisors acquired the same volume")
	}
	exe := filepath.Join(agents, "bin", "zcode")
	check(os.WriteFile(exe, []byte(`#!/bin/bash
set -eu
[[ $PWD == /workspace && $HOME == /run/skiff/home ]]
[[ $(id -u) == 1000 && $(id -g) == 1000 ]]
grep -qE '^CapEff:[[:space:]]+0+$' /proc/self/status
grep -qE '^NoNewPrivs:[[:space:]]+1$' /proc/self/status
[[ ! -S /var/run/docker.sock && ! -e /data/user-cli-homes && ! -e /data/worker-workspaces && ! -e /data/cloud-agents/home ]]
[[ ! -w /data/cloud-agents/bin && ! -w /data/user-tool-home && -z ${CLOUD_NODE_SECRET:-} ]]
case "$*" in
 *fixture-alpha*) owner=alpha; other=bravo;;
 *fixture-bravo*) owner=bravo; other=alpha;;
esac
[[ ! -e /data/user-tool-homes && ! -w "$GH_CONFIG_DIR" && ! -w "$GIT_CONFIG_GLOBAL" ]]
[[ $(git config --global user.name) == "$owner" && $(gh config get user --host github.com) == "$owner" ]]
[[ -e "$GH_CONFIG_DIR/$owner" && ! -e "$GH_CONFIG_DIR/$other" ]]
grep -q "$owner" "$HOME/.zcode/auth.json"
[[ ! -w $SKIFF_TASK_SKILL_1 && $(<"$SKIFF_TASK_SKILL_1") == "skill-$owner" ]]
[[ ! -e "$HOME/.codex/auth.json" && ! -e "$other" ]]
case "$*" in
 *fixture-block*)
   printf %s "$owner" > "$owner"
   printf %s "$owner" > /run/skiff/memory/test.md
   bash -c 'exec -a "$0" sleep 60' "child-$owner" &
   printf '{"text":"ready /workspace/%s /run/skiff/home/private"}\n' "$owner"
   while [[ ! -f /tmp/release ]]; do sleep .05; done;;
 *fixture-resume*) [[ $(<"$owner") == "$owner" && $(</run/skiff/memory/test.md) == "$owner" ]]; printf xyz >> "$owner";;
 *fixture-overflow*) printf overflow >> "$owner";;
esac
printf '{"type":"worker_result","summary":"done /workspace/%s /run/skiff/home/private"}\n' "$owner"
`), 0700))
	type account struct {
		q                  *workerQueue
		job                protocol.Job
		frames             <-chan protocol.Message
		name               string
		mu                 sync.Mutex
		reported, incoming int64
		leased             bool
	}
	makeAccount := func(letter, name string) *account {
		user := strings.Repeat(letter, 32)
		github := filepath.Join(tools, user, "github")
		check(os.MkdirAll(filepath.Join(github, "gh"), 0700))
		check(os.WriteFile(filepath.Join(github, "gh", "hosts.yml"), []byte("github.com:\n    user: "+name+"\n"), 0600))
		check(os.WriteFile(filepath.Join(github, "gh", name), nil, 0600))
		check(os.WriteFile(filepath.Join(github, "account"), []byte(name), 0600))
		check(os.WriteFile(filepath.Join(github, ".gitconfig"), []byte("[user]\nname = "+name+"\n"), 0600))
		profile := filepath.Join(profiles, user, "zcode", ".zcode")
		check(os.MkdirAll(profile, 0700))
		check(os.WriteFile(filepath.Join(profile, "auth.json"), []byte(`{"fixture":"`+name+`"}`), 0600))
		root := filepath.Join(workers, user)
		check(os.Mkdir(root, 0700))
		box := m.forUser(user)
		conn, frames := workerSocket(t)
		skill := protocol.Skill{ID: user, Version: 1, Hash: hash([]byte("skill-" + name))}
		a := &account{frames: frames, name: box.name(), job: protocol.Job{UserID: user, NodeID: "cloud", ID: user, Engine: "zcode", AuthKind: "cli_login", Task: "fixture-" + name + " fixture-block", Skills: []protocol.Skill{skill}}}
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			a.mu.Lock()
			defer a.mu.Unlock()
			if r.Header.Get("Authorization") != "Bearer fixture-"+name {
				t.Error("incorrect storage owner")
			}
			if strings.HasPrefix(r.URL.Path, "/api/v1/workers/") {
				w.Header().Set("X-Content-SHA256", skill.Hash)
				_, _ = w.Write([]byte("skill-" + name))
				return
			}
			var body struct {
				FileBytes int64 `json:"file_bytes"`
				Incoming  int64 `json:"incoming_bytes"`
			}
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Error(err)
			}
			switch filepath.Base(r.URL.Path) {
			case "lease":
				a.leased = true
			case "release":
				a.leased = false
			case "report":
				a.reported = body.FileBytes
			case "check":
				if a.leased {
					a.incoming = body.Incoming
					if body.Incoming == 8 {
						w.WriteHeader(http.StatusRequestEntityTooLarge)
						return
					}
				}
			case "admit":
			default:
				t.Error("unexpected Core request")
			}
			_, _ = w.Write([]byte(`{"lease":"fixture"}`))
		}))
		t.Cleanup(srv.Close)
		ctx, cancel := context.WithCancel(context.Background())
		c := config{UserID: user, NodeID: "cloud", StateDir: root, shared: &sharedTenant{root: root, box: box}, Engines: map[string]engine{"zcode": {Executable: exe}}, Server: srv.URL}
		a.q = &workerQueue{ctx: ctx, config: c, conn: conn, wg: &sync.WaitGroup{}, cache: &cache{origin: srv.URL, client: srv.Client(), root: filepath.Join(root, "skill-cache"), token: "fixture-" + name}, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
		t.Cleanup(func() { cancel(); a.q.wg.Wait() })
		return a
	}
	docker := func(args ...string) string {
		t.Helper()
		out, err := exec.Command(m.docker, args...).CombinedOutput()
		if err != nil {
			t.Fatalf("Docker %s: %v: %s", args[0], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	a, b := makeAccount("a", "alpha"), makeAccount("b", "bravo")
	for _, u := range []*account{a, b} {
		u.q.submit(u.job, "")
	}
	for _, u := range []*account{a, b} {
		requireFrame(t, u.frames, protocol.WorkerRunning, u.job.ID)
		deadline := time.Now().Add(12 * time.Second)
		for {
			live := u.q.conn.liveProgress.snapshot(u.job.ID)
			if strings.Contains(live.OutputTail, "ready /") {
				if strings.Contains(live.OutputTail, "/workspace") || strings.Contains(live.OutputTail, "/run/") {
					t.Fatal(live.OutputTail)
				}
				break
			}
			select {
			case result := <-u.frames:
				t.Fatalf("job ended before isolation checks: %+v", result)
			default:
			}
			if time.Now().After(deadline) {
				t.Fatalf("no live output: %+v", live)
			}
			time.Sleep(30 * time.Millisecond)
		}
		limits := docker("inspect", "-f", "{{.Config.User}} {{.HostConfig.NanoCpus}} {{.HostConfig.Memory}} {{.HostConfig.PidsLimit}}", u.name)
		if limits != "1000:1000 2000000000 2147483648 256" {
			t.Fatal(limits)
		}
	}
	if a.name == b.name {
		t.Fatal("shared container")
	}
	for _, pair := range []struct {
		u          *account
		own, other string
	}{{a, "alpha", "bravo"}, {b, "bravo", "alpha"}} {
		u := pair.u
		procs := docker("top", u.name, "-eo", "pid,args")
		if !strings.Contains(procs, "child-"+pair.own) || strings.Contains(procs, "child-"+pair.other) {
			t.Fatal("process namespace mismatch")
		}
		docker("exec", u.name, "bash", "-c", `test -f "$1" && test ! -e "$2" && grep -q "$1" "$HOME/.zcode/auth.json" && ! grep -q "$2" "$HOME/.zcode/auth.json"`, "--", pair.own, pair.other)
	}
	a.q.cancel(a.job.ID, nil)
	if f := requireFrame(t, a.frames, protocol.WorkerResult, a.job.ID); f.Status != "canceled" {
		t.Fatal(f.Status)
	}
	a.q.wg.Wait()
	if strings.Contains(docker("top", a.name, "-eo", "pid,args"), "child-alpha") || !strings.Contains(docker("top", b.name, "-eo", "pid,args"), "child-bravo") {
		t.Fatal("group cancellation escaped account or leaked child")
	}
	waitStopped := func(name string) {
		t.Helper()
		deadline := time.Now().Add(10 * time.Second)
		for docker("inspect", "-f", "{{.State.Running}}", name) != "false" {
			if time.Now().After(deadline) {
				t.Fatal("idle container did not stop")
			}
			time.Sleep(100 * time.Millisecond)
		}
	}
	waitStopped(a.name) // B must remain active beyond the same idle timeout.
	id := docker("inspect", "-f", "{{.Id}}", b.name)
	docker("exec", b.name, "touch", "/tmp/release")
	finish := func(status string) {
		t.Helper()
		f := requireFrame(t, b.frames, protocol.WorkerResult, b.job.ID)
		b.q.wg.Wait()
		if f.Status != status || status == "succeeded" && f.Log != "done /bravo [redacted-path]" || status == "failed" && f.Log != errStorageExceeded.Error() {
			t.Fatalf("unexpected result: %+v", f)
		}
		n, err := storageusage.FileBytes(t.Context(), b.q.config.StateDir)
		check(err)
		b.mu.Lock()
		defer b.mu.Unlock()
		if n != b.reported || b.leased {
			t.Fatalf("misreported usage %d/%d or lease not released", n, b.reported)
		}
	}
	finish("succeeded")
	if strings.Contains(docker("top", b.name, "-eo", "pid,args"), "child-bravo") {
		t.Fatal("writer survived a successful job")
	}
	docker("exec", b.name, "test", "!", "-e", containerHome+"/.zcode/auth.json")
	docker("exec", b.name, "test", "-f", "/workspace/bravo")
	waitStopped(b.name)
	for _, tc := range []struct {
		job, task, status string
		delta             int64
	}{{"c", "resume", "succeeded", 3}, {"d", "overflow", "failed", 8}} {
		b.job.ID = strings.Repeat(tc.job, 32)
		b.job.Task = "fixture-bravo fixture-" + tc.task
		b.q.submit(b.job, "")
		requireFrame(t, b.frames, protocol.WorkerRunning, b.job.ID)
		finish(tc.status)
		b.mu.Lock()
		delta := b.incoming
		b.mu.Unlock()
		if delta != tc.delta {
			t.Fatalf("wrong net growth %d", delta)
		}
		if got := docker("inspect", "-f", "{{.Id}} {{.State.Running}}", b.name); got != id+" true" {
			t.Fatal("restart did not reuse container")
		}
		data, err := os.ReadFile(filepath.Join(b.q.config.StateDir, "workspace", "bravo"))
		check(err)
		if string(data) != "bravoxyz" {
			t.Fatal("lost persistent workspace or committed rejected bytes")
		}
	}
	// Reuse the exact container across engines. Each new turn must receive
	// only the selected account's private profile and task-local MCP server.
	for i, kind := range []string{"copilot", "cursor", "kimi"} {
		rel := accountFiles[kind]
		owner := filepath.Join(profiles, b.job.UserID, kind)
		writeAgentFixture(t, owner, rel, `{"access_token":"bravo-private"}`, 0600)
		bin := filepath.Join(agents, "bin", fixtureCLIName(kind))
		script := `#!/bin/bash
set -eu
[[ "$HOME" == /run/skiff/home && ! -e "$HOME/.zcode/auth.json" && ! -e /data/user-cli-homes ]]
grep -q bravo-private "$HOME/` + rel + `"
grep -q skiff "$HOME/` + workerMCPPath[kind] + `"
echo '{"jsonrpc":"2.0","id":1,"method":"tools/list"}' | node "$HOME/.paico/mcp.cjs" | grep -q read_device_rules
echo 'modified' > "$HOME/` + rel + `"
printf '%s\n' '` + accountRecord(kind, "done bravo-private") + `'
`
		check(os.WriteFile(bin, []byte(script), 0700))
		b.q.config.Engines[kind] = engine{Executable: bin}
		b.job.Engine = kind
		b.job.ID = strings.Repeat(string("ef1"[i]), 32)
		b.job.Task = "fixture-bravo"
		b.q.submit(b.job, "")
		requireFrame(t, b.frames, protocol.WorkerRunning, b.job.ID)
		result := requireFrame(t, b.frames, protocol.WorkerResult, b.job.ID)
		b.q.wg.Wait()
		if result.Status != "succeeded" || result.Log != "done [redacted]" {
			t.Fatalf("unexpected %s result: %+v", kind, result)
		}
		docker("exec", b.name, "test", "!", "-e", containerHome+"/"+rel)
		data, err := os.ReadFile(filepath.Join(owner, rel))
		check(err)
		if !strings.Contains(string(data), "bravo-private") {
			t.Fatal("source login changed")
		}
	}
}
