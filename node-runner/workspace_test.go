package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func waitWorkerFile(t *testing.T, c config, id, name string) string {
	t.Helper()
	path := filepath.Join(workspaceRoot(c, id), "merged", name)
	for until := time.Now().Add(8 * time.Second); time.Now().Before(until); {
		if _, err := os.Stat(path); err == nil {
			return path
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("missing sandbox output", name)
	return ""
}

func testQueue(t *testing.T, c config) (*workerQueue, <-chan protocol.Message) {
	conn, frames := workerSocket(t)
	ctx, cancel := context.WithCancel(t.Context())
	q := &workerQueue{config: c, conn: conn, ctx: ctx, wg: &sync.WaitGroup{}, cache: &cache{}, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
	t.Cleanup(func() { cancel(); q.wg.Wait() })
	return q, frames
}

func writeFixture(t *testing.T, path, body string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(body), 0600); err != nil {
		t.Fatal(err)
	}
}

func checkFixture(t *testing.T, path, want string) {
	t.Helper()
	if b, e := os.ReadFile(path); e != nil || string(b) != want {
		t.Fatalf("%s: %q %v", path, b, e)
	}
}

func requireFrameOrChunk(t *testing.T, frames <-chan protocol.Message, reports map[string]string) protocol.Message {
	t.Helper()
	for {
		select {
		case m := <-frames:
			if m.Type == protocol.WorkerResult {
				return m
			}
			if m.Type != protocol.WorkerReportChunk {
				t.Fatal(m.Type)
			}
			reports[m.WorkerID] += m.ReportChunk
		case <-time.After(10 * time.Second):
			t.Fatal("missing result")
		}
	}
}

func TestWorkerIsolationConcurrent(t *testing.T) {
	for _, kind := range []string{"plain", "git", "conflict", "editor"} {
		t.Run(kind, func(t *testing.T) {
			const count = 4
			c, j, _ := localFixture(t, "zcode", `set -eu
for arg do task=$arg; done
n=$(printf '%s' "$task" | grep -o 'job[0-9]' | head -1)
test -f cache/data
test -f "$n"
printf "%s" "$n" > "$n"
mkdir "$n.dir"
printf new > "$n.dir/file"
rm "$n.old"
case "$task" in *collide*) printf "%s" "$n" > common ;; esac
touch ready
while [ ! -e release ]; do sleep 0.01; done
rm ready release
printf '%s\n' '{"type":"worker_result","summary":"done"}'`)
			if kind == "git" {
				if err := exec.Command("git", "-C", j.Path, "init", "-q").Run(); err != nil {
					t.Fatal(err)
				}
			}
			testDir(t, filepath.Join(j.Path, "cache"))
			writeFixture(t, filepath.Join(j.Path, "cache/data"), strings.Repeat("x", 1<<20))
			writeFixture(t, filepath.Join(j.Path, "common"), "base")
			jobs := make([]protocol.Job, count)
			for i := range jobs {
				name := fmt.Sprintf("job%d", i)
				writeFixture(t, filepath.Join(j.Path, name), "base")
				writeFixture(t, filepath.Join(j.Path, name+".old"), "delete")
				jobs[i] = j
				jobs[i].ID = fmt.Sprintf("%032x", i+1)
				jobs[i].Task = name
				if kind == "conflict" || kind == "editor" {
					jobs[i].Task += " collide"
				}
			}
			q, frames := testQueue(t, c)
			start := time.Now()
			for _, job := range jobs {
				q.submitDispatch(job, "", nil)
			}
			for range count {
				requireFrame(t, frames, protocol.WorkerRunning, "")
			}
			for i, job := range jobs {
				dir := filepath.Dir(waitWorkerFile(t, c, job.ID, "ready"))
				for k := range jobs {
					n := fmt.Sprintf("job%d", k)
					checkFixture(t, filepath.Join(j.Path, n), "base")
					want := "base"
					if k == i {
						want = n
					}
					checkFixture(t, filepath.Join(dir, n), want)
				}
			}
			t.Logf("%d real processes ready in %v", count, time.Since(start))
			if kind == "editor" {
				writeFixture(t, filepath.Join(j.Path, "common"), "user")
			}
			for _, job := range jobs {
				writeFixture(t, filepath.Join(workspaceRoot(c, job.ID), "merged/release"), "")
			}
			passed := 0
			winner := "user"
			reports := map[string]string{}
			for range jobs {
				m := requireFrameOrChunk(t, frames, reports)
				var r workspaceReceipt
				if err := json.Unmarshal(m.Payload, &r); err != nil || r.Mode == "" {
					t.Fatal("missing receipt", err, m)
				}
				if runtime.GOOS == "darwin" && r.Mode != "apfs_cow" {
					t.Fatal(r)
				}
				t.Log(m.WorkerID, r.Mode, m.Status)
				i := slices.IndexFunc(jobs, func(job protocol.Job) bool { return job.ID == m.WorkerID })
				n := fmt.Sprintf("job%d", i)
				if m.Status == "succeeded" {
					passed++
					winner = n
					checkFixture(t, filepath.Join(j.Path, n), n)
					checkFixture(t, filepath.Join(j.Path, n+".dir/file"), "new")
					if _, e := os.Stat(filepath.Join(j.Path, n+".old")); !os.IsNotExist(e) {
						t.Fatal("missing deletion")
					}
				} else {
					if !strings.Contains(reports[m.WorkerID], "common") || !strings.Contains(reports[m.WorkerID], r.Evidence) || m.Status != "failed" || !strings.Contains(m.Log, "common") || !slices.Contains(r.Conflicts, "common") || r.Evidence == "" {
						t.Fatal(m, r)
					}
					dir := filepath.Join(c.StateDir, "worker-conflicts", r.Evidence)
					checkFixture(t, filepath.Join(dir, "files/common"), n)
					if b, e := os.ReadFile(filepath.Join(dir, "manifest.json")); e != nil || !strings.Contains(string(b), n+".old") {
						t.Fatal("missing patch", e)
					}
					checkFixture(t, filepath.Join(j.Path, n), "base")
					checkFixture(t, filepath.Join(j.Path, n+".old"), "delete")
				}
			}
			q.wg.Wait()
			if entries, _ := os.ReadDir(filepath.Join(c.StateDir, "worker-work")); len(entries) != 0 {
				t.Fatal("sandbox retained")
			}
			want := count
			if kind == "conflict" {
				want = 1
			}
			if kind == "editor" {
				want = 0
			}
			if passed != want {
				t.Fatalf("success count %d want %d", passed, want)
			}
			if want < count {
				checkFixture(t, filepath.Join(j.Path, "common"), winner)
			}
		})
	}
}

func TestWorkerIsolationDiscard(t *testing.T) {
	for _, kind := range []string{"failed", "canceled", "revoked"} {
		t.Run(kind, func(t *testing.T) {
			script := "echo changed > file; rm delete; touch new; "
			if kind == "failed" {
				script += "exit 1"
			} else {
				script += "sleep 60 & echo $! > pid; wait"
			}
			c, j, _ := localFixture(t, "zcode", script)
			writeFixture(t, filepath.Join(j.Path, "file"), "base")
			writeFixture(t, filepath.Join(j.Path, "delete"), "base")
			q, frames := testQueue(t, c)
			q.submitDispatch(j, "", nil)
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if kind != "failed" {
				waitWorkerFile(t, c, j.ID, "pid")
				if kind == "canceled" {
					q.cancel(j.ID, nil)
				} else {
					if err := c.changeFolders(nil, j.Path); err != nil {
						t.Fatal(err)
					}
					q.revoke(j.Path)
				}
			}
			m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if m.Status == "succeeded" || kind == "revoked" && m.Log != protocol.GrantRequired || kind == "canceled" && m.Status != "canceled" {
				t.Fatal(m)
			}
			q.wg.Wait()
			if _, err := os.Stat(workspaceRoot(c, j.ID)); !os.IsNotExist(err) {
				t.Fatal("sandbox retained")
			}
			checkFixture(t, filepath.Join(j.Path, "file"), "base")
			checkFixture(t, filepath.Join(j.Path, "delete"), "base")
			if files, _ := os.ReadDir(j.Path); len(files) != 2 {
				t.Fatal("failed changes escaped")
			}
		})
	}
}

func TestWorkerLoadAdmission(t *testing.T) {
	for _, tc := range []struct {
		name     string
		cpu, gpu float64
		limit    int
		queue    bool
	}{
		{"low", 89, 89, 90, false}, {"cpu", 90, -1, 90, true}, {"gpu", 0, 90, 90, true}, {"custom", 65, 0, 65, true}, {"no-gpu", 89, -1, 90, false}, {"default", 85, 0, 85, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, j, _ := localFixture(t, "zcode", `touch ready
while [ ! -e release ]; do sleep 0.02; done
rm ready release
echo '{"type":"worker_result","summary":"done"}'`)
			q, frames := testQueue(t, c)
			var recovered atomic.Bool
			sampled := make(chan struct{}, 1)
			q.threshold = tc.limit
			q.sample = func(context.Context) (float64, float64) {
				if recovered.Load() {
					return 10, -1
				}
				select {
				case sampled <- struct{}{}:
				default:
				}
				return tc.cpu, tc.gpu
			}
			jobs := make([]protocol.Job, 6)
			for i := range jobs {
				jobs[i] = j
				jobs[i].ID = fmt.Sprintf("%032x", i)
				jobs[i].TaskID = "task-" + jobs[i].ID
				q.submitDispatch(jobs[i], "", nil)
			}
			if tc.queue {
				select {
				case <-sampled:
				case <-time.After(time.Second):
					t.Fatal("no sample")
				}
				q.cancel(jobs[5].ID, nil)
				q.mu.Lock()
				if len(q.pending) != 5 || len(q.running) != 0 {
					t.Error("incorrect admission")
				}
				q.mu.Unlock()
				jobs = jobs[:5]
				recovered.Store(true)
			}
			for range jobs {
				requireFrame(t, frames, protocol.WorkerRunning, "")
			}
			for _, job := range jobs {
				waitWorkerFile(t, c, job.ID, "ready")
			}
			q.submitDispatch(jobs[0], "", nil)
			dup := jobs[0]
			dup.ID = strings.Repeat("f", 32)
			q.submitDispatch(dup, "", nil)
			if m := requireFrame(t, frames, protocol.WorkerResult, dup.ID); m.Status != "failed" {
				t.Fatal("duplicate ran")
			}
			for _, job := range jobs {
				writeFixture(t, filepath.Join(workspaceRoot(c, job.ID), "merged/release"), "")
			}
			for range jobs {
				if m := requireFrame(t, frames, protocol.WorkerResult, ""); m.Status != "succeeded" {
					t.Fatal(m)
				}
			}
			q.wg.Wait()
		})
	}
}

func TestWorkerUnconfirmedExit(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "touch duplicate")
	j.TaskID = "in-flight"
	dir := testDir(t, filepath.Join(c.StateDir, "worker-active"))
	mark := filepath.Join(dir, hash([]byte(j.TaskID)))
	writeFixture(t, mark, "previous runner")
	conn, frames := workerSocket(t)
	runJob(t.Context(), c, &cache{}, conn, j)
	m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
	if m.Status != "failed" || !strings.Contains(m.Log, "退出") {
		t.Fatal(m)
	}
	checkFixture(t, mark, "previous runner")
}

func TestWorkspaceDirectoryRace(t *testing.T) {
	c, j, _ := localFixture(t, "zcode", "exit 0")
	dir := testDir(t, filepath.Join(j.Path, "dir"))
	writeFixture(t, filepath.Join(dir, "old"), "base")
	g := c.grant(j.Path)
	w, err := openTaskWorkspace(t.Context(), c, j.ID, j.Path, g, false)
	if err != nil {
		t.Fatal(err)
	}
	defer w.close()
	if err = os.RemoveAll(filepath.Join(w.dir, "dir")); err != nil {
		t.Fatal(err)
	}
	writeFixture(t, filepath.Join(dir, "extra"), "user")
	var receipt workspaceReceipt
	if err = w.commit(t.Context(), c, j.ID, j.Path, j.Path, g, &receipt); err == nil || !slices.Contains(receipt.Conflicts, filepath.Join("dir", "extra")) {
		t.Fatal(err, receipt)
	}
	checkFixture(t, filepath.Join(dir, "extra"), "user")
	checkFixture(t, filepath.Join(dir, "old"), "base")
}

func TestWorkerLaunchCircuit(t *testing.T) {
	c, j, file := localFixture(t, "zcode", "exit 0")
	j.TaskID = "same-task"
	q, frames := testQueue(t, c)
	writeFixture(t, file, "#!/nonexistent-interpreter\n")
	for i := range 4 {
		j.ID = fmt.Sprintf("%032x", i)
		if i == 3 {
			writeFixture(t, file, "#!/bin/sh\ntouch relaunched; echo '{\"type\":\"worker_result\",\"summary\":\"done\"}'")
		}
		q.submitDispatch(j, "", nil)
		if i < 3 {
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
		}
		m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
		if m.Status != "failed" || strings.Contains(m.Log, "circuit broken") != (i >= 2) {
			t.Fatal(i, m)
		}
		q.wg.Wait()
	}
	if _, err := os.Stat(filepath.Join(j.Path, "relaunched")); !os.IsNotExist(err) {
		t.Fatal("broken task relaunched")
	}
}

func TestWorkspaceClone(t *testing.T) {
	src, dst := t.TempDir(), t.TempDir()
	writeFixture(t, filepath.Join(src, "data"), strings.Repeat("x", 8<<20))
	start := time.Now()
	_, mode, err := scanWorkspace(t.Context(), src, dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("8 MiB including SHA-256: %s %v", mode, time.Since(start))
	if runtime.GOOS == "darwin" && mode != "apfs_cow" {
		t.Fatal(mode)
	}
	writeFixture(t, filepath.Join(dst, "data"), "different")
	if fi, _ := os.Stat(filepath.Join(src, "data")); fi.Size() != 8<<20 {
		t.Fatal("shared writes")
	}
	if err = os.Symlink("../outside", filepath.Join(src, "link")); err != nil {
		t.Fatal(err)
	}
	if _, _, err = scanWorkspace(t.Context(), src, t.TempDir()); err == nil {
		t.Fatal("escaping link accepted")
	}
}

func TestWorkLoadSample(t *testing.T) {
	cpu, gpu := host.WorkLoad(t.Context())
	t.Logf("cpu=%.1f gpu=%.1f", cpu, gpu)
	if cpu < 0 || cpu > 100 || gpu > 100 {
		t.Fatal(cpu, gpu)
	}
}
