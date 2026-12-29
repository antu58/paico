package host

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/shirou/gopsutil/v4/cpu"
)

// 最大工作占用: managed hosts take the deployment setting only.
func MaxWorkLoadPercent(local *int, managed bool) int {
	n, err := strconv.Atoi(os.Getenv("PAICO_MAX_WORK_LOAD_PERCENT"))
	if err != nil {
		n = 85
	}
	locked, _ := strconv.ParseBool(os.Getenv("PAICO_WORK_LOAD_LOCKED"))
	if local != nil && !managed && !locked {
		n = *local
	}
	return min(90, max(50, n))
}

const WorkerQueueTimeout = 5 * time.Minute

type LoadSample func(context.Context) (cpu, gpu float64)

func WorkLoad(ctx context.Context) (float64, float64) {
	var before time.Duration
	var cores float64
	root := os.DirFS("/sys/fs/cgroup")
	if runtime.GOOS == "linux" {
		before, cores = quotaCPU(root)
	}
	start := time.Now()
	// An independent delta avoids consuming the heartbeat sampler's baseline.
	values, err := cpu.PercentWithContext(ctx, 100*time.Millisecond, runtime.GOOS == "darwin")
	var usage float64
	if err == nil && len(values) > 0 {
		// Divide once: summing 100/15 per core can exceed 100% on a busy Mac.
		for _, v := range values {
			usage += v
		}
		usage /= float64(len(values))
	}
	if cores > 0 {
		if after, limit := quotaCPU(root); limit == cores && after >= before {
			usage = quotaPercent(after-before, time.Since(start), cores)
		}
	}
	return usage, gpuPercent(ctx)
}

var utilization = regexp.MustCompile(`"Device Utilization %"\s*=\s*([0-9]+)`)

func gpuPercent(ctx context.Context) float64 {
	ctx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	peak := -1
	add := func(v string) {
		if n, err := strconv.Atoi(strings.TrimSpace(v)); err == nil && n >= 0 && n <= 100 {
			peak = max(peak, n)
		}
	}
	if runtime.GOOS == "darwin" {
		if out, err := exec.CommandContext(ctx, "/usr/sbin/ioreg", "-r", "-c", "IOAccelerator", "-l", "-w0").Output(); err == nil {
			for _, match := range utilization.FindAllSubmatch(out, -1) {
				add(string(match[1]))
			}
		}
	} else {
		files, _ := filepath.Glob("/sys/class/drm/card*/device/gpu_busy_percent")
		for _, f := range files {
			if b, e := os.ReadFile(f); e == nil {
				add(string(b))
			}
		}
		if out, e := exec.CommandContext(ctx, "nvidia-smi", "--query-gpu=utilization.gpu", "--format=csv,noheader,nounits").Output(); e == nil {
			for line := range strings.SplitSeq(string(out), "\n") {
				add(line)
			}
		}
	}
	return float64(peak)
}

// Wait samples outside the scheduler lock. The queue stops the probe when
// it drains, including when all pending requests were canceled.
func (sample LoadSample) Wait(ctx context.Context, limit int, drain func(ready bool) bool) {
	for ctx.Err() == nil {
		cpu, gpu := sample(ctx)
		ready := max(cpu, gpu) < float64(limit)
		if ctx.Err() != nil || drain(ready) {
			return
		}
		if ready {
			continue
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(time.Second):
		}
	}
}
