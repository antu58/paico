package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

type projectFixture struct {
	c                config
	home, base, repo string
	router           string
}

func testDir(t *testing.T, path string) string {
	t.Helper()
	if err := os.MkdirAll(path, 0700); err != nil {
		t.Fatal(err)
	}
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	return path
}

func newProjectFixture(t *testing.T) projectFixture {
	t.Helper()
	base := testDir(t, t.TempDir())
	home := testDir(t, filepath.Join(base, "home"))
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	state := testDir(t, filepath.Join(base, "state"))
	router := testDir(t, filepath.Join(state, "router-bot"))
	repo := testDir(t, filepath.Join(base, "repo"))
	c := config{StateDir: state}
	grantFixture(t, &c, repo)
	return projectFixture{c: c, home: home, base: base, repo: repo, router: router}
}

func writeCodexProjects(t *testing.T, home string, paths ...string) {
	t.Helper()
	var contents strings.Builder
	for _, path := range paths {
		fmt.Fprintf(&contents, "[projects.%s]\ntrust_level = \"trusted\"\n", strconv.Quote(path))
	}
	writeAgentFixture(t, home, ".codex/config.toml", contents.String(), 0600)
}

func folderURI(path string) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

func writeAgyProject(t *testing.T, home, filename, id string, resources ...map[string]any) {
	t.Helper()
	contents, err := json.Marshal(map[string]any{
		"id": id, "projectResources": map[string]any{"resources": resources},
	})
	if err != nil {
		t.Fatal(err)
	}
	writeAgentFixture(t, home, ".gemini/config/projects/"+filename+".json", string(contents), 0600)
}

func agyFolder(path string) map[string]any {
	return map[string]any{"folderUri": folderURI(path)}
}

func agyGitFolder(path string) map[string]any {
	return map[string]any{"gitFolder": agyFolder(path)}
}

func TestCodexNativeProjectRegisteredAndGitFallback(t *testing.T) {
	f := newProjectFixture(t)
	root := testDir(t, filepath.Join(f.repo, "project with \"quotes\""))
	child := testDir(t, filepath.Join(root, "apps", "mobile"))
	approved := testDir(t, filepath.Join(child, "ios"))
	testDir(t, filepath.Join(child, ".git"))
	writeCodexProjects(t, f.home, f.home, filepath.VolumeName(f.repo)+string(filepath.Separator), f.repo, root)
	if got := resolveNativeProject(f.c, f.router, approved, "codex"); got.dir != root {
		t.Fatalf("registered project must precede nearer Git root: %+v", got)
	}
	writeCodexProjects(t, f.home, f.repo, root, child)
	for _, path := range []string{approved, child} {
		if got := resolveNativeProject(f.c, f.router, path, "codex"); got.dir != child {
			t.Fatalf("most specific registered directory not chosen: %+v", got)
		}
	}
	// Table-looking content inside a multiline TOML string isn't a project.
	writeAgentFixture(t, f.home, ".codex/config.toml", "description = \"\"\"\n[projects."+strconv.Quote(root)+"]\n\"\"\"\n", 0600)
	if got := resolveNativeProject(f.c, f.router, approved, "codex"); got.dir != child {
		t.Fatalf("multiline TOML value was misread as a registration: %+v", got)
	}
	// Broken configuration must not prevent Git fallback, including worktrees
	// where .git is a file rather than a directory.
	writeAgentFixture(t, f.home, ".codex/config.toml", "[projects.invalid", 0600)
	if err := os.Remove(filepath.Join(child, ".git")); err != nil {
		t.Fatal(err)
	}
	writeAgentFixture(t, child, ".git", "gitdir: /fixture/worktrees/child\n", 0600)
	testDir(t, filepath.Join(root, ".git"))
	if got := resolveNativeProject(f.c, f.router, approved, "codex"); got.dir != child {
		t.Fatalf("nearest Git worktree fallback not chosen: %+v", got)
	}
	plain := testDir(t, filepath.Join(f.base, "plain"))
	if got := resolveNativeProject(f.c, f.router, plain, "codex"); got.dir != plain || got.agyNew || got.agyProjectID != "" {
		t.Fatalf("unregistered non-Git target changed: %+v", got)
	}
}

func TestCodexNativeProjectRejectsBroadAndHiddenRoots(t *testing.T) {
	f := newProjectFixture(t)
	root := testDir(t, filepath.Join(f.home, "work"))
	grantFixture(t, &f.c, root)
	approved := testDir(t, filepath.Join(root, "child"))
	testDir(t, filepath.Join(f.home, ".git"))
	// Neither home nor its Git marker is a project root; neither is a sibling
	// with an overlapping string prefix or a relative registration.
	testDir(t, filepath.Join(f.home, "work-other"))
	writeCodexProjects(t, f.home, f.home, f.router, filepath.Join(f.home, "work-other"), "work")
	if got := resolveNativeProject(f.c, f.router, approved, "codex"); got.dir != approved {
		t.Fatalf("unsafe or unrelated registration selected: %+v", got)
	}
	// A hidden ancestor must not be adopted even when explicitly registered.
	hidden := testDir(t, filepath.Join(f.home, ".hidden"))
	hiddenChild := testDir(t, filepath.Join(hidden, "child"))
	testDir(t, filepath.Join(hidden, ".git"))
	writeCodexProjects(t, f.home, hidden)
	if got := resolveNativeProject(f.c, f.router, hiddenChild, "codex"); got.dir != hiddenChild {
		t.Fatalf("hidden root adopted: %+v", got)
	}
	// A registration outside the grant is ignored, even if it links into it.
	visibleAlias := filepath.Join(f.home, "alias")
	if err := os.Symlink(root, visibleAlias); err != nil {
		t.Fatal(err)
	}
	writeCodexProjects(t, f.home, visibleAlias)
	if got := resolveNativeProject(f.c, f.router, approved, "codex"); got.dir != approved {
		t.Fatalf("ungranted alias adopted: %+v", got)
	}
	hiddenAlias := filepath.Join(f.home, ".alias")
	if err := os.Symlink(root, hiddenAlias); err != nil {
		t.Fatal(err)
	}
	writeCodexProjects(t, f.home, hiddenAlias)
	if got := resolveNativeProject(f.c, f.router, approved, "codex"); got.dir != approved {
		t.Fatalf("hidden symlink registration adopted: %+v", got)
	}
	// Simulate a system temporary-directory root without touching the real
	// temporary directory or home directory.
	temp := testDir(t, filepath.Join(f.base, "system-temp"))
	tempChild := testDir(t, filepath.Join(temp, "child"))
	t.Setenv("TMPDIR", temp)
	t.Setenv("TEMP", temp)
	t.Setenv("TMP", temp)
	testDir(t, filepath.Join(temp, ".git"))
	writeCodexProjects(t, f.home, temp, f.base)
	if got := resolveNativeProject(f.c, f.router, tempChild, "codex"); got.dir != tempChild {
		t.Fatalf("temporary root selected: %+v", got)
	}
	for _, dir := range []string{f.home, f.router, f.c.StateDir, temp, filepath.VolumeName(f.repo) + string(filepath.Separator), hidden} {
		if got := resolveNativeProject(f.c, f.router, dir, "agy"); got.dir != dir || got.agyNew || got.agyProjectID != "" {
			t.Fatalf("Agy registered an unsafe root for %s: %+v", dir, got)
		}
	}
}

func TestAgyNativeProjectSingleMultiAndDecodedFolders(t *testing.T) {
	f := newProjectFixture(t)
	single := testDir(t, filepath.Join(f.repo, "single"))
	singleChild := testDir(t, filepath.Join(single, "child"))
	chinese := testDir(t, filepath.Join(f.repo, "中文资料 %20"))
	nested := testDir(t, filepath.Join(chinese, "inner"))
	approved := testDir(t, filepath.Join(nested, "app"))
	other := testDir(t, filepath.Join(f.base, "other"))
	otherChild := testDir(t, filepath.Join(other, "child"))
	writeAgyProject(t, f.home, "broad", "broad", agyFolder(f.repo))
	writeAgyProject(t, f.home, "single", "single", agyFolder(single))
	writeAgyProject(t, f.home, "multi", "multi", agyGitFolder(chinese), agyFolder(other))
	if got := resolveNativeProject(f.c, f.router, otherChild, "agy"); got.agyProjectID != "" || got.dir != otherChild {
		t.Fatal(got)
	}
	writeAgyProject(t, f.home, "specific", "specific", agyFolder(nested))
	writeAgyProject(t, f.home, "default", "default-cli-project", agyFolder(approved))
	writeAgyProject(t, f.home, "empty", "empty")
	writeAgyProject(t, f.home, "not-local", "not-local", map[string]any{"folderUri": "file://remote" + filepath.ToSlash(approved)})
	writeAgentFixture(t, f.home, ".gemini/config/projects/broken.json", "{not-json", 0600)
	for _, tc := range []struct{ path, root, id string }{
		{single, single, "single"},
		{singleChild, single, "single"},
		{chinese, f.repo, "broad"},
		{approved, nested, "specific"},
	} {
		got := resolveNativeProject(f.c, f.router, tc.path, "agy")
		if got != (nativeProject{dir: tc.root, agyProjectID: tc.id}) {
			t.Fatalf("wrong Agy project for %s: %+v", tc.path, got)
		}
		job := protocol.Job{Engine: "agy", Task: "fixture"}
		args := got.agyArguments(executionArguments(job, engine{}, nil, nil), "")
		if !slices.Equal(args[:len(args)-1], []string{"--output-format", "stream-json", "--sandbox", "--project", tc.id}) ||
			args[len(args)-1] != "--input-format=stream-json" {
			t.Fatalf("wrong Agy project flags: %q", args)
		}
	}
}

func TestNativeProjectFallbackAndCloudIsolation(t *testing.T) {
	f := newProjectFixture(t)
	child := testDir(t, filepath.Join(f.repo, "child"))
	testDir(t, filepath.Join(f.repo, ".git"))
	plain := testDir(t, filepath.Join(f.base, "plain"))
	grantFixture(t, &f.c, plain)
	writeAgyProject(t, f.home, "empty", "empty")
	writeAgyProject(t, f.home, "default", "default-cli-project", agyFolder(child))
	writeAgentFixture(t, f.home, ".gemini/config/projects/broken.json", "{broken", 0600)
	for _, tc := range []struct{ approved, root string }{{child, f.repo}, {plain, plain}} {
		p := resolveNativeProject(f.c, f.router, tc.approved, "agy")
		if p.dir != tc.root || !p.agyNew || p.agyProjectID != "" {
			t.Fatalf("Agy new-project fallback: %+v", p)
		}
		job := protocol.Job{Engine: "agy", Task: "fixture"}
		args := p.agyArguments(executionArguments(job, engine{}, nil, nil), "")
		if !slices.Equal(args[:len(args)-1], []string{"--output-format", "stream-json", "--sandbox", "--new-project"}) {
			t.Fatalf("wrong Agy new project flags: %q", args)
		}
		job.SessionRef = "saved"
		resume := executionArguments(job, engine{}, nil, nil)
		if got := p.agyArguments(resume, job.SessionRef); !slices.Equal(got, resume) {
			t.Fatalf("project flag leaked into resume: %q", got)
		}
	}
	// The same approved descendant matches both local project registries and
	// its enclosing Git root, but a cloud workspace may never adopt them.
	writeCodexProjects(t, f.home, f.repo)
	writeAgyProject(t, f.home, "registered", "registered", agyFolder(f.repo))
	c := f.c
	c.shared = &sharedTenant{}
	for _, kind := range []string{"codex", "agy"} {
		if got := resolveNativeProject(c, f.router, child, kind); got != (nativeProject{dir: child}) {
			t.Fatalf("cloud sandbox rebased for %s: %+v", kind, got)
		}
		if got := resolveNativeProject(f.c, f.router, f.router, kind); got != (nativeProject{dir: f.router}) {
			t.Fatalf("router directory treated as %s project: %+v", kind, got)
		}
	}
	if got := resolveNativeProject(f.c, f.router, child, "claude"); got != (nativeProject{dir: child}) {
		t.Fatalf("other engine affected: %+v", got)
	}
}

func TestAgyNativeProjectLaunchAndResume(t *testing.T) {
	const ref = "f184c0a1-1234-4321-abcd-112233445566"
	const question = `{"type":"worker_question","kind":"decision","title":"Continue?","summary":"First launch","options":[{"id":"retry","label":"Continue"}]}`
	for _, tc := range []struct {
		name       string
		registered bool
	}{
		{"registered", true},
		{"new", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			escaped := strings.ReplaceAll(question, `"`, `\"`)
			first := `{"event":"init","conversation_id":"` + ref + `"}` + "\n" +
				`{"event":"result","result":{"conversation_id":"` + ref + `","status":"SUCCESS","response":"` + escaped + `"}}`
			next := `{"event":"init","conversation_id":"` + ref + `"}` + "\n" +
				`{"event":"result","result":{"conversation_id":"` + ref + `","status":"SUCCESS","response":"resumed"}}`
			script := fmt.Sprintf(`pwd -P > cwd.txt
printf '%%s\0' "$@" > args.bin
cat > input.txt
case "$*" in
*'--resume '*) printf '%%s\n' '%s';;
*) printf '%%s\n' '%s';;
esac`, next, first)
			c, j, _ := localFixture(t, "agy", script)
			root := j.Path
			j.Path = testDir(t, filepath.Join(root, "apps", "mobile"))
			home := testDir(t, filepath.Join(filepath.Dir(root), "home"))
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			if tc.registered {
				writeAgyProject(t, home, "fixture", "project-fixture", agyFolder(root))
			} else {
				testDir(t, filepath.Join(root, ".git"))
			}
			conn, frames := workerSocket(t)
			merged := filepath.Join(workspaceRoot(c, j.ID), "merged")
			check := func(resume bool) {
				dir := merged
				if resume {
					dir = j.Path
				}
				t.Helper()
				cwd, err := os.ReadFile(filepath.Join(dir, "cwd.txt"))
				if err != nil || strings.TrimSpace(string(cwd)) != merged {
					t.Fatalf("wrong launch directory: %q %v", cwd, err)
				}
				body, err := os.ReadFile(filepath.Join(dir, "args.bin"))
				if err != nil {
					t.Fatal(err)
				}
				args := strings.Split(strings.TrimSuffix(string(body), "\x00"), "\x00")
				want := []string{"--output-format", "stream-json", "--sandbox"}
				if resume {
					want = append(want, "--resume", ref)
				} else {
					want = append(want, "--new-project")
				}
				input, err := os.ReadFile(filepath.Join(dir, "input.txt"))
				if err != nil || !slices.Equal(args, append(want, "--input-format=stream-json")) ||
					!strings.Contains(string(input), "Authorized task directory: "+merged) {
					t.Fatalf("wrong Agy launch args: %q", args)
				}
			}
			card := runJob(context.Background(), c, &cache{}, conn, j)
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if card == nil || card.SessionRef != ref {
				t.Fatalf("first launch lost session: %+v", card)
			}
			check(false)
			j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "first", OptionID: "retry"}}
			j.SessionRef = ref
			if card = runJob(context.Background(), c, &cache{}, conn, j); card != nil {
				t.Fatalf("resume unexpectedly suspended: %+v", card)
			}
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if got := requireFrame(t, frames, protocol.WorkerResult, j.ID); got.Status != "succeeded" || got.Log != "resumed" {
				t.Fatal(got)
			}
			check(true)
		})
	}
}

func TestCodexNativeProjectLaunchFocus(t *testing.T) {
	c, j, _ := localFixture(t, "codex", `pwd -P > cwd.txt
cat > input.txt
printf '%s\n' '{"type":"item.completed","item":{"type":"agent_message","text":"completed"}}'`)
	root := j.Path
	j.Path = testDir(t, filepath.Join(root, "apps", "mobile"))
	home := testDir(t, filepath.Join(filepath.Dir(root), "home"))
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	writeCodexProjects(t, home, root)
	conn, frames := workerSocket(t)
	if card := runJob(context.Background(), c, &cache{}, conn, j); card != nil {
		t.Fatal(card)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if got := requireFrame(t, frames, protocol.WorkerResult, j.ID); got.Status != "succeeded" {
		t.Fatal(got)
	}
	merged := filepath.Join(workspaceRoot(c, j.ID), "merged")
	cwd, err := os.ReadFile(filepath.Join(j.Path, "cwd.txt"))
	if err != nil || strings.TrimSpace(string(cwd)) != merged {
		t.Fatalf("wrong launch directory: %q %v", cwd, err)
	}
	body, err := os.ReadFile(filepath.Join(j.Path, "input.txt"))
	if err != nil || !strings.Contains(string(body), "Authorized task directory: "+merged) {
		t.Fatalf("Codex lost approved focus: %q %v", body, err)
	}
}
