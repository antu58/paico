package main

import (
	"context"
	"errors"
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
echo '{"type":"item.completed","item":{"type":"agent_message","text":"completed"}}'`)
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
	if _, _, err := scanWorkspace(context.Background(), dir, ""); !errors.Is(err, errWorkspaceUnsafe) {
		t.Fatalf("cloud scan: %v", err)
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
