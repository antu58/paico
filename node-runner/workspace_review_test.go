//go:build darwin || linux

package main

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func reviewJob(t *testing.T, j protocol.Job) protocol.Job {
	t.Helper()
	if err := json.Unmarshal([]byte(`{"delivery_mode":"review_only","task_epoch":1}`), &j); err != nil {
		t.Fatal(err)
	}
	j.TaskID = j.ID
	return j
}

func TestAudit866ReviewOnly(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", `set -eu
for arg do task=$arg; done
n=$(printf '%s' "$task" | grep -o 'job[0-9]' | head -1)
printf "changed\\npassword=fixture-hidden\\n" > "$n"
printf private-body > "$n.new"
chmod 755 "$n.new"
rm "$n.old"
touch ready
while [ ! -e release ]; do sleep 0.01; done
rm ready release
echo '{"type":"worker_result","summary":"done"}'`)
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = j.Path
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
	}
	git("init", "-q")
	jobs := make([]protocol.Job, 2)
	for i := range jobs {
		j.ID = fmt.Sprintf("%032x", i+1)
		j.Task = fmt.Sprintf("job%d", i)
		jobs[i] = reviewJob(t, j)
		writeFixture(t, filepath.Join(j.Path, j.Task), "before")
		writeFixture(t, filepath.Join(j.Path, j.Task+".old"), "deleted")
	}
	git("add", ".")
	git("-c", "user.name=fixture", "-c", "user.email=fixture@example.org", "commit", "-qm", "base")
	writeFixture(t, filepath.Join(j.Path, "untracked"), "preserve")
	snapshot := func() tree {
		v, _, err := scanWorkspace(t.Context(), j.Path, "")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	before := snapshot()
	q, frames := testQueue(t, c)
	for _, job := range jobs {
		q.submitDispatch(job, "")
	}
	for range jobs {
		requireFrame(t, frames, protocol.WorkerRunning, "")
	}
	for _, job := range jobs {
		waitWorkerFile(t, c, job.ID, "ready")
	}
	for _, job := range jobs {
		writeFixture(t, filepath.Join(workspaceRoot(c, job.ID), "merged/release"), "")
	}
	versions := map[string]string{}
	for range jobs {
		m := requireFrame(t, frames, protocol.WorkerResult, "")
		var r workspaceReceipt
		if m.Status != "succeeded" || json.Unmarshal(m.Payload, &r) != nil || r.Review == nil || r.Review.ID != m.WorkerID || len(r.Review.Version) != 64 || len(r.Review.Baseline) != 64 || len(r.Review.Changes) != 3 || strings.Contains(string(m.Payload), "private-body") {
			t.Fatalf("missing sealed diff: %s", m.Status)
		}
		changes := r.Review.Changes
		if changes[0].Before == nil || changes[0].After == nil || changes[0].Before.SHA256 == changes[0].After.SHA256 || changes[1].Before != nil || changes[1].After == nil || changes[1].After.Mode != 0755 || changes[1].After.SHA256 != hash([]byte("private-body")) || changes[2].Before == nil || changes[2].After != nil || r.Review.ExpiresAt <= time.Now().Unix() || r.Review.Diff != "" {
			t.Fatal("incomplete or unredacted change list")
		}
		if runtime.GOOS == "darwin" && r.Mode != "apfs_cow" {
			t.Error(r.Mode)
		}
		t.Log(r.Mode, m.WorkerID)
		versions[m.WorkerID] = r.Review.Version
	}
	q.wg.Wait()
	if !maps.Equal(before, snapshot()) || len(versions) != 2 {
		t.Fatal("original worktree, untracked files, index or refs changed")
	}
	if err := c.loadFolders(); err != nil {
		t.Fatal(err)
	}
	for _, job := range []protocol.Job{jobs[1], jobs[0]} {
		view, err := reviewAction(t.Context(), c, job.ID, versions[job.ID], 1, "inspect")
		raw, _ := json.Marshal(view)
		if !strings.Contains(string(raw), "-before") || !strings.Contains(string(raw), "+changed") || strings.Contains(string(raw), "fixture-hidden") {
			t.Error("unsafe or missing read-only diff")
		}
		if err != nil || !maps.Equal(before, snapshot()) {
			t.Fatal("inspect changed source", err)
		}
		if _, err := reviewAction(t.Context(), c, job.ID, versions[job.ID], 1, "apply"); err != nil {
			t.Fatal(err)
		}
		if _, err := reviewAction(t.Context(), c, job.ID, versions[job.ID], 1, "apply"); err == nil {
			t.Fatal("duplicate apply")
		}
		checkFixture(t, filepath.Join(j.Path, job.Task), "changed\npassword=fixture-hidden\n")
		checkFixture(t, filepath.Join(j.Path, job.Task+".new"), "private-body")
		if info, err := os.Stat(filepath.Join(j.Path, job.Task+".new")); err != nil || info.Mode().Perm() != 0755 {
			t.Fatal("lost mode")
		}
		if _, err := os.Stat(filepath.Join(j.Path, job.Task+".old")); !os.IsNotExist(err) {
			t.Fatal("lost delete")
		}
		before = snapshot()
	}
}

func TestAudit866ReviewOnlyRefusal(t *testing.T) {
	for _, reason := range []string{"direct", "failure", "cancel"} {
		t.Run(reason, func(t *testing.T) {
			script := "touch output"
			if reason == "failure" {
				script += "; exit 23"
			}
			if reason == "cancel" {
				script += "; exec sleep 60"
			}
			c, j := workspaceAgent(t, script)
			j = reviewJob(t, j)
			if reason == "direct" {
				old := checkWorkspaceVolume
				t.Cleanup(func() { checkWorkspaceVolume = old })
				checkWorkspaceVolume = func(string, string) error { return syscall.EXDEV }
			}
			q, frames := testQueue(t, c)
			q.submitDispatch(j, "")
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if reason == "cancel" {
				waitWorkerFile(t, c, j.ID, "output")
				q.cancel(j.ID, nil)
			}
			m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if m.Status == "succeeded" || strings.Contains(string(m.Payload), `"review"`) {
				t.Fatal("false delivery", m.Status)
			}
			if _, err := os.Stat(filepath.Join(j.Path, "output")); !os.IsNotExist(err) {
				t.Fatal("direct fallback")
			}
		})
	}
}
