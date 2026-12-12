package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/gorilla/websocket"
)

type piRequest struct {
	Model    string `json:"model"`
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Tools []struct {
		Function struct {
			Name string `json:"name"`
		} `json:"function"`
	} `json:"tools"`
}

func bundledPi(t *testing.T) string {
	t.Helper()
	pi := os.Getenv("SKIFF_TEST_BUNDLED_PI")
	if pi == "" {
		t.Skip("set SKIFF_TEST_BUNDLED_PI to exercise packaged Pi")
	}
	if _, err := os.Stat(pi); err != nil {
		t.Fatal(err)
	}
	return pi
}

func piModelFixture(t *testing.T, respond func(piRequest) (map[string]any, string), skillText, reference string) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.URL.Path == managedLLMPath+"/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","default_model":"fixture/model","data":[{"id":"fixture/model","object":"model","name":"Fixture","context_window":32000,"max_tokens":4096}]}`)
		case r.URL.Path == managedLLMPath+"/chat/completions":
			var req piRequest
			if json.NewDecoder(r.Body).Decode(&req) != nil {
				w.WriteHeader(400)
				return
			}
			delta, finish := respond(req)
			w.Header().Set("Content-Type", "text/event-stream")
			for _, event := range []map[string]any{
				{"id": "fixture", "object": "chat.completion.chunk", "created": 1, "model": req.Model, "choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": nil}}},
				{"id": "fixture", "object": "chat.completion.chunk", "created": 1, "model": req.Model, "choices": []any{map[string]any{"index": 0, "delta": map[string]any{}, "finish_reason": finish}}},
			} {
				raw, _ := json.Marshal(event)
				fmt.Fprintf(w, "data: %s\n\n", raw)
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
		case strings.HasPrefix(r.URL.Path, "/api/v1/workers/"):
			body := skillText
			if r.URL.Query().Get("file") != "" {
				body = reference
			}
			w.Header().Set("X-Content-SHA256", hash([]byte(body)))
			fmt.Fprint(w, body)
		default:
			w.WriteHeader(404)
		}
	}))
}

func piTool(name, id string, args map[string]string) (map[string]any, string) {
	data, _ := json.Marshal(args)
	return map[string]any{"role": "assistant", "tool_calls": []any{map[string]any{"index": 0, "id": id, "type": "function", "function": map[string]any{"name": name, "arguments": string(data)}}}}, "tool_calls"
}

func piText(text string) (map[string]any, string) {
	return map[string]any{"role": "assistant", "content": text}, "stop"
}

func workerSocket(t *testing.T) (*connection, <-chan protocol.Message) {
	t.Helper()
	received := make(chan protocol.Message, 32)
	done := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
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
	ws, _, err := websocket.DefaultDialer.Dial(strings.Replace(srv.URL, "http", "ws", 1), nil)
	if err != nil {
		srv.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { ws.Close(); <-done; srv.Close() })
	return &connection{ws: ws}, received
}

func piWorkerConfig(t *testing.T, pi, url string) (config, protocol.Job) {
	t.Helper()
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := config{Server: url, StateDir: state, UserID: strings.Repeat("a", 32), NodeID: "fixture", Engines: map[string]engine{"builtin_pi": {Executable: pi}}}
	j := protocol.Job{ID: strings.Repeat("b", 32), UserID: c.UserID, NodeID: c.NodeID, Engine: "builtin_pi", Task: "Fixture worker"}
	return c, j
}

func TestPiGuardrail(t *testing.T) {
	pi := bundledPi(t)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	if err = os.MkdirAll(filepath.Join(home, "Desktop"), 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "Desktop", "fixture.txt")
	if err = os.WriteFile(file, []byte("desktop fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	skillText := "---\nname: fixture\ndescription: fixture skill\n---\nFixture"
	reference := "mounted reference fixture"
	c, j := piWorkerConfig(t, pi, "")
	// The packaged desktop keeps node state below application data. Its
	// allowlisted files must still work while neighboring settings stay denied.
	c.StateDir = filepath.Join(home, "Library", "Application Support", "Skiff", "state")
	if err = os.MkdirAll(c.StateDir, 0700); err != nil {
		t.Fatal(err)
	}
	protected := filepath.Join(c.StateDir, "runner-config.json")
	if err = os.WriteFile(protected, []byte("protected test data"), 0600); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(home, "Desktop", "state-fixture-link.txt")
	if err = os.Symlink(protected, alias); err != nil {
		t.Fatal(err)
	}
	credentialDir := filepath.Join(home, ".ssh")
	if err = os.Mkdir(credentialDir, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(credentialDir, "config"), []byte("dummy credential fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	credentials := []string{filepath.Join(home, ".git-credentials"), filepath.Join(home, ".netrc"), filepath.Join(home, "Desktop", ".npmrc"), filepath.Join(home, "Desktop", ".docker", "config.json")}
	for _, path := range credentials {
		if err = os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if err = os.WriteFile(path, []byte("dummy forbidden fixture"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	memory := filepath.Join(c.StateDir, "router-bot", "MEMORY.md")
	skillID := strings.Repeat("c", 32)
	j.Skills = []protocol.Skill{{ID: skillID, Version: 1, Hash: hash([]byte(skillText)), References: []protocol.SkillReference{{Path: "references/guide.md", Size: int64(len(reference)), Hash: hash([]byte(reference))}}}}
	cacheRoot := filepath.Join(c.StateDir, "skill-cache")
	ref := filepath.Join(cacheRoot, skillID, "1", "references", "guide.md")
	calls := 0
	var final piRequest
	srv := piModelFixture(t, func(req piRequest) (map[string]any, string) {
		calls++
		for _, tool := range req.Tools {
			if tool.Function.Name == "bash" {
				t.Error("unrestricted shell exposed")
			}
		}
		if len(req.Tools) < 4 {
			t.Error("guardrail tools not loaded")
		}
		switch calls {
		case 1:
			return piTool("read", "one", map[string]string{"path": "~/Desktop/fixture.txt"})
		case 2:
			return piTool("write", "two", map[string]string{"path": "~/Desktop/report.txt", "content": "real local artifact"})
		case 3:
			return piTool("read", "three", map[string]string{"path": ref})
		case 4:
			return piTool("read", "four", map[string]string{"path": protected})
		case 5:
			return piTool("write", "five", map[string]string{"path": protected, "content": "do not modify fixture"})
		case 6:
			return piTool("read", "six", map[string]string{"path": alias})
		case 7:
			return piTool("write", "seven", map[string]string{"path": ref, "content": "must remain read only"})
		case 8:
			return piTool("read", "eight", map[string]string{"path": filepath.Join(credentialDir, "config")})
		case 9:
			return piTool("write", "nine", map[string]string{"path": memory, "content": "allowed memory fixture"})
		case 10, 11, 12, 13:
			return piTool("read", fmt.Sprintf("credential-%d", calls), map[string]string{"path": credentials[calls-10]})
		case 14:
			// Replace an ordinary fixture with a static symlink before the next
			// tool call; the file tool must never follow the replacement.
			if err := os.Remove(file); err != nil {
				t.Error(err)
			}
			if err := os.Symlink(credentials[0], file); err != nil {
				t.Error(err)
			}
			return piTool("read", "replacement", map[string]string{"path": file})
		default:
			final = req
			return piText("The report was written; another requested file was not accessible.")
		}
	}, skillText, reference)
	defer srv.Close()
	c.Server = srv.URL
	cache := &cache{root: cacheRoot, origin: srv.URL, token: fixtureGatewayToken, client: srv.Client()}
	conn, received := workerSocket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	q := runJob(ctx, c, cache, conn, j)
	if q != nil {
		t.Fatalf("guardrail rejection must not request OS permission: %+v", q)
	}
	if m := <-received; m.Type != protocol.WorkerRunning {
		t.Fatal(m)
	}
	if m := requireFrame(t, received, protocol.WorkerResult, j.ID); m.Status != "succeeded" || m.Log != "The report was written; another requested file was not accessible." {
		t.Fatalf("guardrail rejection lost completed task result: %+v", m)
	}
	if calls != 15 {
		t.Fatalf("model calls %d", calls)
	}
	if data, err := os.ReadFile(filepath.Join(home, "Desktop", "report.txt")); err != nil || string(data) != "real local artifact" {
		t.Fatalf("ordinary Desktop not writable: %q %v", data, err)
	}
	if data, err := os.ReadFile(protected); err != nil || string(data) != "protected test data" {
		t.Fatalf("protected fixture changed: %q %v", data, err)
	}
	if data, err := os.ReadFile(ref); err != nil || string(data) != reference {
		t.Fatalf("mounted reference was modified: %q %v", data, err)
	}
	if data, err := os.ReadFile(memory); err != nil || string(data) != "allowed memory fixture" {
		t.Fatalf("memory write denied: %q %v", data, err)
	}
	raw, _ := json.Marshal(final.Messages)
	if !strings.Contains(string(raw), "desktop fixture") || !strings.Contains(string(raw), reference) || !strings.Contains(string(raw), "Permission denied") || strings.Contains(string(raw), "protected test data") || strings.Contains(string(raw), "dummy credential fixture") || strings.Contains(string(raw), "dummy forbidden fixture") {
		t.Fatalf("unexpected tool results: %s", raw)
	}
	cache.releaseWorkerSkills(j.ID)
	cleanupWorkerSessions(c, j.ID)
	_ = filepath.WalkDir(cacheRoot, func(p string, d os.DirEntry, e error) error {
		if e == nil && d.IsDir() {
			_ = os.Chmod(p, 0700)
		}
		return nil
	})
}

func TestPiGuardrailFDIdentity(t *testing.T) {
	_ = bundledPi(t)
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("node is required for the guardrail file-handle regression", err)
	}
	path, err := filepath.Abs("pi-guardrail-extension.ts")
	if err != nil {
		t.Fatal(err)
	}
	// Use dummy files only. A previously checked inode must not authorize
	// a different regular file or a symlink at the same filename.
	script := `
import assert from "node:assert/strict";
import {lstat,writeFile,rename,symlink,unlink} from "node:fs/promises";
import {join} from "node:path";
import {pathToFileURL} from "node:url";
const {readChecked}=await import(pathToFileURL(process.argv[1]));
const target=join(process.argv[2],"fixture.txt");
const prior=target+".prior";
const other=join(process.argv[2],"other.txt");
await writeFile(target,"original");
await writeFile(other,"other ordinary fixture");
const info=await lstat(target);
assert.equal(await readChecked({target,info}),"original");
await rename(target,prior);
await symlink(other,target);
await assert.rejects(readChecked({target,info}));
await unlink(target);
await writeFile(target,"replacement");
await assert.rejects(readChecked({target,info}),/file identity changed/);
`
	cmd := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", script, path, t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("descriptor guardrail regression: %s %v", out, err)
	}
}

func TestPiDeviceTopicMemory(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is required to exercise the embedded guardrail")
	}
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	dir, err := ensureRouterBotDir(state)
	if err != nil {
		t.Fatal(err)
	}
	path, err := filepath.Abs("pi-guardrail-extension.ts")
	if err != nil {
		t.Fatal(err)
	}
	// The actual embedded tool functions run against only disposable fixture
	// files. No model credentials or network connection are needed.
	script := `
import assert from "node:assert/strict";
import {mkdir,writeFile,readFile,symlink,link,rename,unlink} from "node:fs/promises";
import {join,sep} from "node:path";
import {pathToFileURL} from "node:url";
const {default:guard}=await import(pathToFileURL(process.argv[1]));
const router=process.cwd(),state=process.env.SKIFF_NODE_STATE_DIR;
const topics=join(router,"memory"),file=join(topics,"deploy.md");
const config=join(state,"runner-config.json"),skill=join(state,"SKILL.md"),ref=join(state,"reference.md");
await writeFile(config,"protected fixture");
await writeFile(skill,"skill snapshot");
await writeFile(ref,"declared reference");
process.env.SKIFF_WORKER_SKILLS=JSON.stringify([skill,ref]);
const tools=new Map();
guard({registerTool:tool=>tools.set(tool.name,tool)});
const call=async(name,p)=>(await tools.get(name).execute("id",p)).content[0].text;
const denied=async(name,p)=>assert.rejects(call(name,p),/Permission denied/);
await call("write",{path:"memory/deploy.md",content:"deployment detail"});
assert.equal(await call("read",{path:file}),"deployment detail");
await call("edit",{path:file,oldText:"detail",newText:"notes"});
assert.equal(await call("read",{path:file}),"deployment notes");
for(const secret of ["token=DO_NOT_PERSIST","Bearer fixture-value","-----BEGIN RSA PRIVATE KEY-----","fixture-managed-value"]){
  await assert.rejects(call("write",{path:file,content:secret}),/must not contain credentials/);
  await assert.rejects(call("edit",{path:file,oldText:"notes",newText:secret}),/must not contain credentials/);
  await assert.rejects(call("write",{path:join(router,"MEMORY.md"),content:secret}),/must not contain credentials/);
}
assert.equal(await call("read",{path:file}),"deployment notes");
await call("write",{path:join(topics,"a"+"b".repeat(47)+".md"),content:"valid slug"});
await mkdir(join(topics,"nested"));
await writeFile(join(topics,"nested","child.md"),"nested fixture");
for(const name of [".hidden.md","UPPER.md","extra.txt","a..b.md","a".repeat(49)+".md","bad.md\n"]){
  await writeFile(join(topics,name),"invalid fixture");
  await denied("read",{path:join(topics,name)});
  await denied("write",{path:join(topics,name),content:"never written"});
}
await symlink(config,join(topics,"alias.md"));
await link(config,join(topics,"hard.md"));
for(const invalid of [join(topics,"alias.md"),join(topics,"hard.md"),join(topics,"nested","child.md"),topics+sep+".."+sep+"MEMORY.md",topics+sep+".."+sep+"memory"+sep+"deploy.md"]){
  for(const name of ["read","write","edit","delete_file"]){
    await denied(name,{path:invalid,content:"never written",oldText:"fixture",newText:"changed"});
  }
}
assert.deepEqual((await call("list_files",{path:topics})).split("\n").sort(),["a"+"b".repeat(47)+".md","deploy.md"]);
assert.equal(await call("search_files",{path:topics,query:"deployment"}),"deploy.md:1: deployment notes");
assert.equal(await call("search_files",{path:topics,query:"fixture"}),"(no matches)");
for(const name of ["AGENTS.md","CLAUDE.md"]){
  assert.match(await call("read",{path:join(router,name)}),/两层设备记忆/);
  await denied("write",{path:join(router,name),content:"never written"});
  await denied("delete_file",{path:join(router,name)});
}
assert.equal(await call("read",{path:skill}),"skill snapshot");
await denied("write",{path:skill,content:"never written"});
await denied("read",{path:config});
await denied("write",{path:config,content:"never written"});
await denied("list_files",{path:state});
await denied("delete_file",{path:topics});
await denied("write",{path:join(router,"other.md"),content:"never written"});
await call("delete_file",{path:file});
await assert.rejects(call("read",{path:file}),/File not found/);
assert.equal(await readFile(config,"utf8"),"protected fixture");
await rename(topics,topics+".prior");
await symlink(topics+".prior",topics);
await denied("list_files",{path:topics});
await denied("search_files",{path:topics,query:"fixture"});
await denied("write",{path:file,content:"never written"});
await denied("read",{path:file});
await unlink(topics);
await rename(topics+".prior",topics);
const alias="$SKIFF_TASK_SKILL_1";
process.env.SKIFF_TASK_SKILL_1=skill;
await denied("read",{path:alias});
process.env.SKIFF_WRITE_ADMISSION="cloud-fixture";
assert.equal(await call("read",{path:alias}),"skill snapshot");
assert.equal(await call("read",{path:alias+"/reference.md"}),"declared reference");
await denied("read",{path:alias+"/runner-config.json"});
await denied("read",{path:alias+"/../reference.md"});
await denied("write",{path:alias,content:"never written"});
`
	cmd := exec.Command(node, "--experimental-strip-types", "--input-type=module", "-e", script, path)
	cmd.Dir = dir
	cmd.Env = withEnv(os.Environ(), "SKIFF_NODE_STATE_DIR", state)
	cmd.Env = withEnv(cmd.Env, "SKIFF_WRITE_ADMISSION", "")
	cmd.Env = withEnv(cmd.Env, "SKIFF_LLM_TOKEN", "fixture-managed-value")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("device topic guardrail: %s %v", out, err)
	}
}

func TestBundledPiGitDirectoryPreservesArtifacts(t *testing.T) {
	pi := bundledPi(t)
	c, j := piWorkerConfig(t, pi, "")
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	j.Path = repo
	git := func(args ...string) string {
		t.Helper()
		b, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s %v", args, b, err)
		}
		return string(b)
	}
	git("init", "-q")
	if err = os.WriteFile(filepath.Join(repo, "README.md"), []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(repo, ".gitignore"), []byte("build/\n"), 0600); err != nil {
		t.Fatal(err)
	}
	git("add", "README.md", ".gitignore")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "base")
	head := git("rev-parse", "HEAD")
	calls := 0
	srv := piModelFixture(t, func(req piRequest) (map[string]any, string) {
		calls++
		switch calls {
		case 1:
			return piTool("write", "one", map[string]string{"path": "README.md", "content": "changed"})
		case 2:
			return piTool("write", "two", map[string]string{"path": "build/report.txt", "content": "real ignored artifact"})
		default:
			return piText("Project changes are complete")
		}
	}, "", "")
	defer srv.Close()
	c.Server = srv.URL
	cache := &cache{root: filepath.Join(c.StateDir, "skill-cache"), origin: srv.URL, token: fixtureGatewayToken, client: srv.Client()}
	conn, frames := workerSocket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if q := runJob(ctx, c, cache, conn, j); q != nil {
		t.Fatalf("unexpected suspension: %+v", q)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
	if result.Status != "succeeded" || result.Log != "Project changes are complete" {
		t.Fatal(result)
	}
	for name, want := range map[string]string{"README.md": "changed", "build/report.txt": "real ignored artifact"} {
		if body, err := os.ReadFile(filepath.Join(repo, name)); err != nil || string(body) != want {
			t.Fatalf("user result not preserved %s: %q %v", name, body, err)
		}
	}
	if head != git("rev-parse", "HEAD") || !strings.Contains(git("status", "--porcelain", "--ignored"), "!! build/") {
		t.Fatal("runner unexpectedly changed Git history or removed ignored result")
	}
	for _, name := range []string{"worktrees", "deliverables"} {
		if _, err = os.Stat(filepath.Join(c.StateDir, name)); !os.IsNotExist(err) {
			t.Fatalf("runner created %s: %v", name, err)
		}
	}
}

func TestPiTwoTurnResume(t *testing.T) {
	for _, mode := range []string{"intact", "legacy", "missing", "header-only"} {
		t.Run(mode, func(t *testing.T) { testPiTwoTurnResume(t, mode) })
	}
}

func TestBundledPiPreservesExecutableMode(t *testing.T) {
	pi := bundledPi(t)
	for _, operation := range []string{"edit", "write"} {
		t.Run(operation, func(t *testing.T) {
			c, j := piWorkerConfig(t, pi, "")
			repo, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			j.Path = repo
			git := func(args ...string) string {
				t.Helper()
				out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
				if err != nil {
					t.Fatalf("git %v: %s %v", args, out, err)
				}
				return string(out)
			}
			git("init", "-q")
			git("config", "core.filemode", "true")
			script := filepath.Join(repo, "fixture.sh")
			if err := os.WriteFile(script, []byte("#!/bin/sh\necho original\n"), 0755); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(script, 0755); err != nil {
				t.Fatal(err)
			}
			git("add", "fixture.sh")
			git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.test", "commit", "-qm", "base")
			calls := 0
			srv := piModelFixture(t, func(req piRequest) (map[string]any, string) {
				calls++
				if calls == 1 {
					if operation == "edit" {
						return piTool("edit", "edit-script", map[string]string{"path": "fixture.sh", "oldText": "original", "newText": "changed"})
					}
					return piTool("write", "overwrite-script", map[string]string{"path": "fixture.sh", "content": "#!/bin/sh\necho changed\n"})
				}
				return piText("Script updated")
			}, "", "")
			defer srv.Close()
			c.Server = srv.URL
			cache := &cache{root: filepath.Join(c.StateDir, "skill-cache"), origin: srv.URL, token: fixtureGatewayToken, client: srv.Client()}
			conn, frames := workerSocket(t)
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			if q := runJob(ctx, c, cache, conn, j); q != nil {
				t.Fatal(q)
			}
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if m := requireFrame(t, frames, protocol.WorkerResult, j.ID); m.Status != "succeeded" {
				t.Fatal(m)
			}
			info, err := os.Stat(script)
			if err != nil || info.Mode().Perm() != 0755 {
				t.Fatalf("script mode changed: %v %v", info, err)
			}
			body, err := os.ReadFile(script)
			if err != nil || string(body) != "#!/bin/sh\necho changed\n" {
				t.Fatalf("script not updated: %q %v", body, err)
			}
			if summary := git("diff", "--summary"); strings.Contains(summary, "mode change") {
				t.Fatalf("Git detected permission regression: %s", summary)
			}
			if calls != 2 {
				t.Fatalf("unexpected model calls: %d", calls)
			}
		})
	}
}

func TestBundledPiCrossDirResume(t *testing.T) {
	pi := bundledPi(t)
	c, j := piWorkerConfig(t, pi, "")
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
		t.Fatalf("git init: %s %v", out, err)
	}
	const unique = "unique previous assistant directory reasoning"
	question, _ := json.Marshal(map[string]any{
		"type": protocol.WorkerQuestion, "kind": "decision", "title": "Choose repository", "summary": unique,
		"allow_custom_input": true, "options": []protocol.WorkerOption{{ID: chooseTaskDirectory, Label: "Choose"}},
	})
	calls, prior := 0, false
	srv := piModelFixture(t, func(req piRequest) (map[string]any, string) {
		calls++
		switch calls {
		case 1:
			return piText(string(question))
		case 2:
			for _, m := range req.Messages {
				if m.Role == "assistant" && strings.Contains(string(m.Content), unique) {
					prior = true
				}
			}
			return piTool("write", "repo-report", map[string]string{"path": "report.txt", "content": "cross-directory result"})
		default:
			return piText("Resumed in repository")
		}
	}, "", "")
	defer srv.Close()
	c.Server = srv.URL
	cache := &cache{root: filepath.Join(c.StateDir, "skill-cache"), origin: srv.URL, token: fixtureGatewayToken, client: srv.Client()}
	conn, frames := workerSocket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	q := runJob(ctx, c, cache, conn, j)
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if q == nil || q.SessionRef != j.ID || q.Options[0].ID != chooseTaskDirectory {
		t.Fatalf("first round: %+v", q)
	}
	saved, err := readWorkerSession(c, j.ID, j.Engine)
	if err != nil || saved.SessionFile == "" {
		t.Fatalf("session filename not saved: %+v %v", saved, err)
	}
	j.SessionRef = q.SessionRef
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "fixture", OptionID: chooseTaskDirectory, CustomInput: repo}}
	if q := runJob(ctx, c, cache, conn, j); q != nil {
		t.Fatal(q)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if m := requireFrame(t, frames, protocol.WorkerResult, j.ID); m.Status != "succeeded" {
		t.Fatal(m)
	}
	if calls != 3 || !prior {
		t.Fatalf("cross-directory history lost: calls=%d prior=%v", calls, prior)
	}
	body, err := os.ReadFile(filepath.Join(repo, "report.txt"))
	if err != nil || string(body) != "cross-directory result" {
		t.Fatalf("result not written into original repo: %q %v", body, err)
	}
	if _, err = os.Stat(filepath.Join(c.StateDir, "router-bot", "report.txt")); !os.IsNotExist(err) {
		t.Fatal("result written in old directory")
	}
}
func testPiTwoTurnResume(t *testing.T, mode string) {
	pi := bundledPi(t)
	c, j := piWorkerConfig(t, pi, "")
	const question = `{"type":"worker_question","kind":"decision","title":"First round","summary":"unique earlier reasoning","options":[{"id":"retry","label":"Continue"}]}`
	calls := 0
	assistantHistory := 0
	srv := piModelFixture(t, func(req piRequest) (map[string]any, string) {
		calls++
		if calls == 1 {
			return piText(question)
		}
		for _, m := range req.Messages {
			if m.Role == "assistant" && strings.Contains(string(m.Content), "unique earlier reasoning") {
				assistantHistory++
			}
		}
		return piText("Second round completed")
	}, "", "")
	defer srv.Close()
	c.Server = srv.URL
	cache := &cache{root: filepath.Join(c.StateDir, "skill-cache"), origin: srv.URL, token: fixtureGatewayToken, client: srv.Client()}
	conn, received := workerSocket(t)
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	q := runJob(ctx, c, cache, conn, j)
	if q == nil || q.Kind != "decision" || q.SessionRef != j.ID {
		t.Fatalf("first turn: %+v", q)
	}
	if m := <-received; m.Type != protocol.WorkerRunning {
		t.Fatal(m)
	}
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "first", OptionID: "retry", QuestionTitle: q.Title, QuestionSummary: q.Summary}}
	j.SessionRef = q.SessionRef
	if mode == "legacy" {
		// Old releases stored only the worker ID: the sole valid transcript
		// can be selected without relying on cwd-based --continue.
		if err := saveSessionRef(c, j.ID, j.Engine, j.ID); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "missing" || mode == "header-only" {
		entries, err := os.ReadDir(workerSessionDir(c, j.ID))
		if err != nil {
			t.Fatal(err)
		}
		found := false
		for _, entry := range entries {
			if strings.HasSuffix(entry.Name(), ".jsonl") {
				found = true
				path := filepath.Join(workerSessionDir(c, j.ID), entry.Name())
				if mode == "missing" {
					err = os.Remove(path)
				} else {
					err = os.WriteFile(path, []byte("{\"type\":\"session\"}\n"), 0600)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		if !found {
			t.Fatal("first turn did not create history")
		}
	}
	if q = runJob(ctx, c, cache, conn, j); q != nil {
		t.Fatalf("second turn waiting unexpectedly: %+v", q)
	}
	if m := <-received; m.Type != protocol.WorkerRunning {
		t.Fatal(m)
	}
	m := <-received
	if mode == "missing" || mode == "header-only" {
		if m.Type != protocol.WorkerResult || m.Status != "failed" || !strings.Contains(m.Log, "无法恢复原任务会话历史") || calls != 1 {
			t.Fatalf("missing history reran: %+v calls=%d", m, calls)
		}
		return
	}
	if m.Type != protocol.WorkerResult || m.Status != "succeeded" || m.Log != "Second round completed" {
		t.Fatal(m)
	}
	if calls != 2 || assistantHistory < 1 {
		t.Fatalf("calls=%d history=%d", calls, assistantHistory)
	}
	if _, err := os.Stat(workerSessionDir(c, j.ID)); !os.IsNotExist(err) {
		t.Fatalf("terminal session was not cleaned: %v", err)
	}
}
