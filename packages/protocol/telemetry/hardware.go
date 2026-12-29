// Package telemetry provides low-cost, process-local hardware sampling.
// Callers reuse a sampler so CPU counters and slow GPU probes are cached.
package telemetry

import (
	"context"
	"encoding/csv"
	"math"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/disk"
	"github.com/shirou/gopsutil/v4/mem"
)

const HardwareInterval = 30 * time.Second
const GPUInterval = 60 * time.Second

type HardwareSampler struct {
	mu      sync.Mutex
	sampled time.Time
	value   *protocol.NodeMetrics
	gpuAt   time.Time
	gpu     *protocol.NodeMetrics
}

func ptr[T any](v T) *T { return &v }

// Snapshot uses CPU counter deltas (the first baseline is taken by gopsutil
// at process startup), local volume capacity queries and a memory syscall. It
// never walks files. Results are immutable and safe to share between requests.
func (s *HardwareSampler) Snapshot(ctx context.Context, partition, scope string, enableGPU bool) *protocol.NodeMetrics {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if !s.sampled.IsZero() && now.Sub(s.sampled) < HardwareInterval {
		return s.value
	}
	m := &protocol.NodeMetrics{}
	if values, err := cpu.PercentWithContext(ctx, 0, false); err == nil && len(values) == 1 && values[0] >= 0 && values[0] <= 100 && !math.IsNaN(values[0]) {
		m.CPUPercent = ptr(math.Round(values[0]*10) / 10)
	}
	if scope == "user" {
		m.Disks = localDisks()
	}
	if usage, err := disk.UsageWithContext(ctx, partition); err == nil && usage.Total > 0 && usage.Used <= usage.Total {
		m.DiskUsedBytes, m.DiskTotalBytes = ptr(usage.Used), ptr(usage.Total)
	}
	if usage, err := mem.VirtualMemoryWithContext(ctx); err == nil && usage.Total > 0 && usage.Used <= usage.Total {
		m.MemoryUsedBytes, m.MemoryTotalBytes = ptr(usage.Used), ptr(usage.Total)
	}
	if enableGPU && (runtime.GOOS == "linux" || runtime.GOOS == "windows") {
		if s.gpuAt.IsZero() || now.Sub(s.gpuAt) >= GPUInterval {
			s.gpuAt, s.gpu = now, probeNVIDIA(ctx)
		}
		if g := s.gpu; g != nil {
			m.GPUPercent, m.GPUName = g.GPUPercent, g.GPUName
			m.GPUMemoryUsedMB, m.GPUMemoryTotalMB = g.GPUMemoryUsedMB, g.GPUMemoryTotalMB
		}
	}
	if m.CPUPercent != nil || len(m.Disks) > 0 || m.DiskTotalBytes != nil || m.MemoryTotalBytes != nil || m.GPUPercent != nil {
		m.Scope, m.SampledAt = scope, ptr(now.UTC())
	}
	s.sampled, s.value = now, m
	return m
}

func probeNVIDIA(ctx context.Context) *protocol.NodeMetrics {
	path, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	output, err := host.BackgroundCommand(ctx, path, "--query-gpu=name,utilization.gpu,memory.used,memory.total", "--format=csv,noheader,nounits").Output()
	if err != nil {
		return nil
	}
	return parseNVIDIA(string(output))
}

// A machine with several NVIDIA cards shows the busiest valid card, with
// its matching name and memory values (never a mixture of different cards).
func parseNVIDIA(output string) *protocol.NodeMetrics {
	r := csv.NewReader(strings.NewReader(output))
	r.TrimLeadingSpace = true
	rows, err := r.ReadAll()
	if err != nil {
		return nil
	}
	var best *protocol.NodeMetrics
	for _, row := range rows {
		if len(row) != 4 {
			continue
		}
		name := strings.TrimSpace(row[0])
		percent, e := strconv.ParseFloat(strings.TrimSpace(row[1]), 64)
		if e != nil || name == "" || len(name) > 128 || math.IsNaN(percent) || percent < 0 || percent > 100 {
			continue
		}
		if best != nil && *best.GPUPercent >= percent {
			continue
		}
		best = &protocol.NodeMetrics{GPUName: name, GPUPercent: ptr(percent)}
		used, e1 := strconv.ParseUint(strings.TrimSpace(row[2]), 10, 64)
		total, e2 := strconv.ParseUint(strings.TrimSpace(row[3]), 10, 64)
		if e1 == nil && e2 == nil && total > 0 && used <= total {
			best.GPUMemoryUsedMB, best.GPUMemoryTotalMB = ptr(used), ptr(total)
		}
	}
	return best
}
