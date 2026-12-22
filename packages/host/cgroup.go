package host

import (
	"io/fs"
	"strconv"
	"strings"
	"time"
)

// Docker's cgroup namespace exposes the container's own counters at the
// mount root. Unlimited quotas and unavailable controllers use host CPU.
func quotaCPU(root fs.FS) (time.Duration, float64) {
	read := func(path string) string {
		b, _ := fs.ReadFile(root, path)
		return strings.TrimSpace(string(b))
	}
	number := func(s string) int64 { v, _ := strconv.ParseInt(s, 10, 64); return v }
	if fields := strings.Fields(read("cpu.max")); len(fields) == 2 {
		quota, period := number(fields[0]), number(fields[1])
		if quota > 0 && period > 0 {
			for line := range strings.SplitSeq(read("cpu.stat"), "\n") {
				if v, ok := strings.CutPrefix(line, "usage_usec "); ok {
					if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
						return time.Duration(n) * time.Microsecond, float64(quota) / float64(period)
					}
				}
			}
		}
		return 0, 0
	}
	for _, dir := range []string{"cpu", "cpu,cpuacct", "cpuacct,cpu"} {
		quota := number(read(dir + "/cpu.cfs_quota_us"))
		period := number(read(dir + "/cpu.cfs_period_us"))
		if quota <= 0 || period <= 0 {
			continue
		}
		if dir == "cpu" {
			dir = "cpuacct"
		}
		if used, e := strconv.ParseInt(read(dir+"/cpuacct.usage"), 10, 64); e == nil && used >= 0 {
			return time.Duration(used), float64(quota) / float64(period)
		}
	}
	return 0, 0
}

func quotaPercent(delta, elapsed time.Duration, cores float64) float64 {
	return min(100, max(0, 100*float64(delta)/float64(elapsed)/cores))
}
