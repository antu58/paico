package main

import (
	"bufio"
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestSharedHomeIsolatedCLIProfiles(t *testing.T) {
	src := t.TempDir()
	t.Setenv("HOME", src)
	profiles := map[string]string{"copilot": ".copilot/hosts.json", "cursor": ".config/cursor/auth.json", "kimi": ".kimi/credentials/kimi-code.json"}
	for _, rel := range profiles {
		path := filepath.Join(src, rel)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for engine := range profiles {
		home, err := prepareSharedHome(config{StateDir: t.TempDir()}, engine)
		if err != nil {
			t.Fatal(err)
		}
		for other, rel := range profiles {
			_, err := os.Stat(filepath.Join(home, rel))
			if other == engine && err != nil || other != engine && !os.IsNotExist(err) {
				t.Errorf("%s: unexpected profile scope for %s: %v", engine, other, err)
			}
		}
	}
}

func TestSharedSandboxCancellationLetsSupervisorReap(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Linux sandbox")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := sharedCommand(ctx, config{shared: &sharedTenant{}}, "fixture", nil, nil, "")
	cmd.Path = "/bin/sh"
	cmd.Args = []string{"sh", "-c", `trap 'exit 42' TERM; echo ready; while :; do sleep 0.1; done`}
	cmd.WaitDelay = time.Second
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	ready, err := bufio.NewReader(out).ReadString('\n')
	cancel()
	waitErr := cmd.Wait()
	if err != nil || ready != "ready\n" || cmd.ProcessState.ExitCode() != 42 {
		t.Fatalf("sandbox did not receive TERM: ready=%q, read=%v, wait=%v", ready, err, waitErr)
	}
}

func TestSharedHostHealth(t *testing.T) {
	h := &sharedHostHealth{}
	status := func(path string) int {
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code
	}
	if got := status("/healthz"); got != http.StatusServiceUnavailable {
		t.Fatalf("before authenticated refresh: %d", got)
	}
	now := time.Now()
	h.markReady(now)
	if got := status("/healthz"); got != http.StatusOK {
		t.Fatalf("after refresh: %d", got)
	}
	if h.ready(now.Add(sharedHealthFreshness)) {
		t.Fatal("stalled refresh must expire readiness")
	}
	if got := status("/"); got != http.StatusNotFound {
		t.Fatalf("unexpected route: %d", got)
	}
	h.markUnavailable()
	if got := status("/healthz"); got != http.StatusServiceUnavailable {
		t.Fatalf("failed refresh: %d", got)
	}
	h.markReady(time.Now())
	if got := status("/healthz"); got != http.StatusOK {
		t.Fatalf("recovered refresh: %d", got)
	}
}

func TestSharedRouterMemory(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	tenant := &sharedTenant{root: root}
	c := config{StateDir: filepath.Join(root, "jobs", "first", "state"), shared: tenant}
	if err = os.MkdirAll(c.StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	router, err := ensureRouterBotDir(routerStateDir(c))
	if err != nil {
		t.Fatal(err)
	}
	memory := filepath.Join(router, "MEMORY.md")
	topics := filepath.Join(router, "memory")
	workspace := sharedWorkspace{work: t.TempDir()}
	if err = os.WriteFile(memory, []byte("# 设备任务记忆\n- deployment fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(topics, "deploy.md"), []byte("persistent details"), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := sharedCommand(context.Background(), c, "fixture", nil, nil, workspace.work)
	rules := map[string]string{}
	for i := 1; cmd.Args[i] != "--"; i += 2 {
		rules[cmd.Args[i+1]] = cmd.Args[i]
	}
	if rules[router] != "ro" || rules[topics] != "rw" || rules[c.StateDir] != "ro" || rules[root] != "" || rules[filepath.Join(router, "AGENTS.md")] == "rw" || rules[filepath.Join(router, "CLAUDE.md")] == "rw" {
		t.Fatalf("unexpected cloud sandbox access: %v", rules)
	}
	if rules[memory] != "rw" {
		t.Fatal("CLI cannot update its memory index")
	}
	// Job terminal cleanup must not delete device memory; another engine
	// reads the same index and retains its topic directory.
	if err = os.RemoveAll(c.StateDir); err != nil {
		t.Fatal(err)
	}
	c.StateDir = filepath.Join(root, "jobs", "second", "state")
	_, ctx, err := routerContext(c)
	if err != nil || !strings.Contains(ctx, "deployment") {
		t.Fatalf("new job lost memory: %v", err)
	}
	if strings.Contains(ctx, "persistent details") {
		t.Fatal("topic contents were injected eagerly")
	}
	if b, err := os.ReadFile(filepath.Join(topics, "deploy.md")); err != nil || string(b) != "persistent details" {
		t.Fatalf("new job lost topic: %q %v", b, err)
	}
}
