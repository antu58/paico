package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func waitWorkerFile(t *testing.T, dir, name string) string {
	t.Helper()
	path := filepath.Join(dir, name)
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
				jobs[i].Path = testDir(t, filepath.Join(j.Path, jobs[i].ID))
				q.submitDispatch(jobs[i], "")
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
				waitWorkerFile(t, job.Path, "ready")
			}
			q.submitDispatch(jobs[0], "")
			dup := jobs[0]
			dup.ID = strings.Repeat("f", 32)
			q.submitDispatch(dup, "")
			if m := requireFrame(t, frames, protocol.WorkerResult, dup.ID); m.Status != "failed" {
				t.Fatal("duplicate ran")
			}
			for _, job := range jobs {
				writeFixture(t, filepath.Join(job.Path, "release"), "")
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
		q.submitDispatch(j, "")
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
