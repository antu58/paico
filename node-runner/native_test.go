package main

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestNative917(t *testing.T) {
	c, j, _ := localFixture(t, "codex", `
set -e
test "$(cat absolute)" = marker
test "$(cat relative)" = marker
echo written > output
echo '{"type":"item.completed","item":{"type":"agent_message","text":"completed"}}'
echo '{"type":"turn.completed"}'`)
	home := filepath.Dir(j.Path)
	t.Setenv("HOME", home)
	dir := filepath.Join(home, ".orca", "bots", "bot-5")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "source")
	if err := os.WriteFile(file, []byte("marker"), 0600); err != nil {
		t.Fatal(err)
	}
	for name, target := range map[string]string{"absolute": file, "relative": "source", "broken": "missing", "alias": dir} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	j.Path = "~/.orca/bots/bot-5/alias"
	conn, frames := workerSocket(t)
	if q := runJob(context.Background(), c, &cache{}, conn, j); q != nil {
		t.Fatalf("unexpected question %v", q)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if m := requireFrame(t, frames, protocol.WorkerResult, j.ID); m.Status != "succeeded" {
		t.Fatal(m)
	}
	cleanupWorkerSessions(c, j.ID)
	if b, err := os.ReadFile(filepath.Join(dir, "output")); err != nil || string(b) != "written\n" {
		t.Fatal(err)
	}
}

func TestNativeReadReplay(t *testing.T) {
	for _, task := range []string{"read bot-5", "which bot", "missing file", "blocked reason", "two plus two"} {
		t.Run(task, func(t *testing.T) {
			home := isolatedAgentHome(t)
			t.Setenv("PAICO_MANAGED_HOME", t.TempDir())
			dir := filepath.Join(home, ".orca", "bots", "bot-5")
			writeAgentFixture(t, dir, "MEMORY.md", "fixture", 0600)
			if err := os.Symlink("MEMORY.md", filepath.Join(dir, "link")); err != nil {
				t.Fatal(err)
			}
			c, j, _ := localFixture(t, "codex", "exit 1")
			c.DeviceType, c.toolbox = "desktop", newToolbox(c.StateDir)
			j.Path, j.Task = "", task
			writeManagedFixture(t, c.toolbox, "codex", `#!/bin/sh
set -eu
prompt=$(cat)
echo '{"type":"thread.started","thread_id":"native-replay"}'
case "$prompt" in
  *"two plus two"*) answer=4 ;;
  *"blocked reason"*) answer='{\"type\":\"device_blocked\",\"reason\":\"文件不存在 token=private\"}' ;;
  *"missing file"*) if cat .orca/bots/bot-5/missing 2>/dev/null; then exit 1; fi; answer='{\"type\":\"device_blocked\"}' ;;
  *"which bot"*'"custom_input":"bot-5"'*)
    test "$4" = resume; test "$5" = native-replay
    case "$prompt" in *"No new permissions."*) exit 1;; esac ;;
  *"which bot"*) answer='{\"type\":\"device_question\",\"kind\":\"decision\",\"title\":\"Which bot?\",\"summary\":\"Choose a bot\",\"allow_custom_input\":true}' ;;
  *"read bot-5"*) ;;
  *) exit 1 ;;
esac
if test -z "${answer:-}"; then
  cd .orca/bots/bot-5
  answer=$(cat MEMORY.md link)
fi
printf '{"type":"item.completed","item":{"type":"agent_message","text":"%s"}}\n' "$answer"
echo '{"type":"turn.completed"}'`)
			conn, frames := workerSocket(t)
			run := func() *protocol.WorkerQuestionPayload {
				q := runJob(t.Context(), c, &cache{}, conn, j)
				requireFrame(t, frames, protocol.WorkerRunning, j.ID)
				return q
			}
			if task == "which bot" {
				q := run()
				if q == nil || q.Kind != "decision" || !q.AllowCustomInput {
					t.Fatalf("expected clarification, got %+v", q)
				}
				j.SessionRef = q.SessionRef
				j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "first", OptionID: "custom", CustomInput: "bot-5"}}
			}
			if q := run(); q != nil {
				t.Fatalf("unexpected question %+v", q)
			}
			m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			want := "fixturefixture"
			if task == "two plus two" {
				want = "4"
			}
			if task == "blocked reason" {
				if m.Status != "failed" || m.Log != "文件不存在" || m.Failure == nil || m.Failure.Code != protocol.DeviceBlocked || m.Failure.Reason != m.Log {
					t.Fatalf("lost or unsafe reason: %s %q %+v", m.Status, m.Log, m.Failure)
				}
			} else if task == "missing file" {
				if m.Status != "failed" {
					t.Fatal(m)
				}
			} else if m.Status != "succeeded" || m.Log != want {
				t.Fatal(m)
			}
		})
	}
}

func TestNativeHomeCancel(t *testing.T) {
	c, j, _ := localFixture(t, "codex", `set -e
cat left/source >right/result
echo ready > ready
exec /bin/sleep 60`)
	home := j.Path
	t.Setenv("HOME", home)
	j.Path = ""
	testDir(t, filepath.Join(home, "left"))
	testDir(t, filepath.Join(home, "right"))
	writeFixture(t, filepath.Join(home, "left", "source"), "marker")
	q, frames := testQueue(t, c)
	q.submitDispatch(j, "")
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	waitWorkerFile(t, home, "ready")
	q.cancel(j.ID, nil)
	q.wg.Wait()
	checkFixture(t, filepath.Join(home, "left", "source"), "marker")
	checkFixture(t, filepath.Join(home, "right", "result"), "marker")
}

func TestLegacyReviewCannotWrite(t *testing.T) {
	c, j, _ := localFixture(t, "codex", "echo changed > original")
	path := filepath.Join(j.Path, "original")
	writeFixture(t, path, "untouched")
	j.LegacyDelivery = "review_only"
	conn, frames := workerSocket(t)
	runJob(t.Context(), c, &cache{}, conn, j)
	if m := requireFrame(t, frames, protocol.WorkerResult, j.ID); m.Status != "failed" {
		t.Fatal(m)
	}
	checkFixture(t, path, "untouched")
}

func TestNativeBinding(t *testing.T) {
	dir := t.TempDir()
	p := nativeProject{dir: dir}
	initial := p.binding("codex")
	if initial == "" || initial == p.binding("claude") {
		t.Fatal("unbound engine")
	}
	writeFixture(t, filepath.Join(dir, "file"), "new work")
	if initial != p.binding("codex") {
		t.Fatal("ordinary edit invalidated resume")
	}
	if err := os.Rename(dir, dir+".old"); err != nil {
		t.Fatal(err)
	}
	testDir(t, dir)
	if initial == p.binding("codex") {
		t.Fatal("directory replaced")
	}
}
