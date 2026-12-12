package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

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
	var overQuota atomic.Bool
	storage := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/internal/cloud-node/storage/check" && overQuota.Load() {
			w.WriteHeader(413)
			return
		}
		fmt.Fprint(w, "{}")
	}))
	defer storage.Close()
	tenant := &sharedTenant{root: root}
	c := config{Server: storage.URL, StateDir: filepath.Join(root, "jobs", "first", "state"), shared: tenant}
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
	const token = "fixture-auth-token-not-stored"
	capability, stop, err := workspace.writeAdmission(context.Background(), c, token)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	post := func(expected, content string) int {
		t.Helper()
		payload, _ := json.Marshal(map[string]string{"expected": expected, "content": content})
		resp, err := storage.Client().Post(capability+"/memory-index", "application/json", bytes.NewReader(payload))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		return resp.StatusCode
	}
	hash := func(content string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(content))) }
	const first = "# 设备任务记忆\n- 2026-12-09 deployment fixture\n"
	if code := post(hash(routerMemory), first); code != 204 {
		t.Fatalf("initial memory write: %d", code)
	}
	if code := post(hash(routerMemory), "stale"); code != 409 {
		t.Fatalf("stale index replacement: %d", code)
	}
	if code := post(hash(first), strings.Repeat("a", (64<<10)+1)); code != 400 {
		t.Fatalf("oversize index: %d", code)
	}
	if code := post(hash(first), "token=DO_NOT_PERSIST"); code != 400 {
		t.Fatalf("credential content accepted: %d", code)
	}
	overQuota.Store(true)
	if code := post(hash(first), first+"another fact"); code != 413 {
		t.Fatalf("quota not enforced: %d", code)
	}
	overQuota.Store(false)
	// Run the actual Pi cloud index write route, using the same fixture
	// capability rather than granting the memory parent OS write access.
	if node, err := exec.LookPath("node"); err == nil {
		path, err := filepath.Abs("pi-guardrail-extension.ts")
		if err != nil {
			t.Fatal(err)
		}
		script := `
import assert from "node:assert/strict";
import {pathToFileURL} from "node:url";
import {join} from "node:path";
const {default:guard}=await import(pathToFileURL(process.argv[1]));
const tools=new Map();
guard({registerTool:t=>tools.set(t.name,t)});
const call=async(name,p)=>(await tools.get(name).execute("id",p)).content[0].text;
const router=join(process.env.SKIFF_NODE_STATE_DIR,"router-bot");
const index=join(router,"MEMORY.md"),topic=join(router,"memory","deploy.md");
await call("edit",{path:index,oldText:"deployment fixture",newText:"deployment updated"});
assert.match(await call("read",{path:index}),/deployment updated/);
await call("write",{path:topic,content:"persistent details"});
assert.equal(await call("read",{path:topic}),"persistent details");
`
		cmd := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", script, path)
		cmd.Dir = workspace.work
		cmd.Env = withEnv(os.Environ(), "SKIFF_NODE_STATE_DIR", root)
		cmd.Env = withEnv(cmd.Env, "SKIFF_WRITE_ADMISSION", capability)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("cloud topic tools: %s %v", out, err)
		}
	} else if err = os.WriteFile(filepath.Join(topics, "deploy.md"), []byte("persistent details"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, profile := range []string{filepath.Join(c.StateDir, "pi-profile"), ""} {
		cmd := sharedCommand(context.Background(), c, "fixture", nil, nil, workspace.work, "", profile)
		rules := map[string]string{}
		for i := 1; cmd.Args[i] != "--"; i += 2 {
			rules[cmd.Args[i+1]] = cmd.Args[i]
		}
		if rules[router] != "ro" || rules[topics] != "rw" || rules[c.StateDir] != "ro" || rules[root] != "" || rules[filepath.Join(router, "AGENTS.md")] == "rw" || rules[filepath.Join(router, "CLAUDE.md")] == "rw" {
			t.Fatalf("unexpected cloud sandbox access: %v", rules)
		}
		if profile != "" && rules[memory] == "rw" {
			t.Fatal("Pi index should use the atomic supervisor rather than broad write access")
		}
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
