package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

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
				writeAgyProject(t, home, "fixture", "project-fixture", agyFolder(j.Path))
			} else {
				testDir(t, filepath.Join(root, ".git"))
			}
			conn, frames := workerSocket(t)
			check := func(resume bool) {
				dir := j.Path
				t.Helper()
				cwd, err := os.ReadFile(filepath.Join(dir, "cwd.txt"))
				if err != nil || strings.TrimSpace(string(cwd)) != dir {
					t.Fatalf("wrong launch directory: %q %v", cwd, err)
				}
				body, err := os.ReadFile(filepath.Join(dir, "args.bin"))
				if err != nil {
					t.Fatal(err)
				}
				args := strings.Split(strings.TrimSuffix(string(body), "\x00"), "\x00")
				want := []string{"--output-format", "stream-json", "--dangerously-skip-permissions"}
				if resume {
					want = append(want, "--resume", ref)
				} else if tc.registered {
					want = append(want, "--project", "project-fixture")
				} else {
					want = append(want, "--new-project")
				}
				input, err := os.ReadFile(filepath.Join(dir, "input.txt"))
				task := j.Task
				if resume {
					task = "retry"
				}
				if err != nil || !slices.Equal(args, append(want, "--input-format=stream-json")) ||
					strings.TrimSpace(string(input)) != `{"event":"user","message":{"content":"`+task+`"}}` {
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
