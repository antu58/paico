package telemetry

import (
	"context"
	"runtime"
	"testing"
	"time"
)

func TestHardwareSamplingAndCaching(t *testing.T) {
	s := new(HardwareSampler)
	partition := t.TempDir()
	start := time.Now()
	m := s.Snapshot(context.Background(), partition, "user", true)
	if m.CPUPercent == nil || *m.CPUPercent < 0 || *m.CPUPercent > 100 || m.DiskTotalBytes == nil || *m.DiskTotalBytes == 0 || m.DiskUsedBytes == nil || *m.DiskUsedBytes > *m.DiskTotalBytes {
		t.Fatalf("invalid native sample: %+v", m)
	}
	if runtime.GOOS == "darwin" && (m.GPUPercent != nil || m.GPUName != "") {
		t.Fatal("Mac should omit GPU utilization")
	}
	if s.Snapshot(context.Background(), partition, "user", true) != m {
		t.Fatal("repeated sample not cached")
	}
	if runtime.GOOS == "darwin" && len(m.Disks) == 0 {
		t.Fatal("missing startup disk")
	}
	for _, d := range m.Disks {
		if !d.Valid() {
			t.Fatal("invalid native disk")
		}
	}
	t.Logf("real native sample (%v): %d local disks", time.Since(start), len(m.Disks))
}

func TestNVIDIACSV(t *testing.T) {
	for _, output := range []string{"", "No devices were found", "NVIDIA GPU, [N/A], [N/A], [N/A]", "NVIDIA GPU, 101, 20, 100"} {
		if got := parseNVIDIA(output); got != nil {
			t.Fatalf("unexpected GPU for invalid/no-device output %q: %+v", output, got)
		}
	}
	m := parseNVIDIA("NVIDIA RTX 4090, 42, 320, 24564\nNVIDIA RTX A6000, 85, 0, 49140\n")
	if m == nil || m.GPUName != "NVIDIA RTX A6000" || *m.GPUPercent != 85 || *m.GPUMemoryUsedMB != 0 || *m.GPUMemoryTotalMB != 49140 {
		t.Fatalf("wrong selected GPU: %+v", m)
	}
	m = parseNVIDIA("NVIDIA GPU, 0, [N/A], [N/A]")
	if m == nil || *m.GPUPercent != 0 || m.GPUMemoryUsedMB != nil || m.GPUMemoryTotalMB != nil {
		t.Fatalf("missing independent GPU attributes: %+v", m)
	}
}
