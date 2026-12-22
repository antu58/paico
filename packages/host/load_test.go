package host

import (
	"testing"
	"testing/fstest"
	"time"
)

func TestMaxWorkLoadPercent(t *testing.T) {
	t.Setenv("PAICO_MAX_WORK_LOAD_PERCENT", "")
	t.Setenv("PAICO_WORK_LOAD_LOCKED", "")
	if MaxWorkLoadPercent(nil, false) != 85 || MaxWorkLoadPercent(nil, true) != 85 {
		t.Fatal("wrong default")
	}
	for v, want := range map[int]int{-1: 50, 0: 50, 49: 50, 50: 50, 85: 85, 90: 90, 91: 90, 100: 90} {
		if got := MaxWorkLoadPercent(&v, false); got != want {
			t.Fatal(v, got)
		}
	}
	local := 80
	t.Setenv("PAICO_MAX_WORK_LOAD_PERCENT", "65")
	if MaxWorkLoadPercent(&local, true) != 65 || MaxWorkLoadPercent(&local, false) != 80 {
		t.Fatal("deployment override")
	}
	t.Setenv("PAICO_WORK_LOAD_LOCKED", "1")
	if MaxWorkLoadPercent(&local, false) != 65 {
		t.Fatal("lock bypassed")
	}
	t.Setenv("PAICO_MAX_WORK_LOAD_PERCENT", "0")
	if MaxWorkLoadPercent(nil, true) != 50 {
		t.Fatal("zero disabled protection")
	}
	t.Setenv("PAICO_MAX_WORK_LOAD_PERCENT", "101")
	if MaxWorkLoadPercent(nil, true) != 90 {
		t.Fatal("deployment upper bound bypassed")
	}
}

func TestQuotaCPU(t *testing.T) {
	v2 := fstest.MapFS{
		"cpu.max":  {Data: []byte("50000 100000\n")},
		"cpu.stat": {Data: []byte("usage_usec 42500\nuser_usec 30000\n")},
	}
	v1 := fstest.MapFS{
		"cpu/cpu.cfs_quota_us":  {Data: []byte("200000\n")},
		"cpu/cpu.cfs_period_us": {Data: []byte("100000\n")},
		"cpuacct/cpuacct.usage": {Data: []byte("170000000\n")},
	}
	for _, root := range []fstest.MapFS{v2, v1} {
		used, cores := quotaCPU(root)
		if quotaPercent(used, 100*time.Millisecond, cores) != 85 {
			t.Fatal(used, cores)
		}
	}
	v2["cpu.max"].Data = []byte("max 100000")
	v1["cpu/cpu.cfs_quota_us"].Data = []byte("-1")
	for _, root := range []fstest.MapFS{v2, v1, {}} {
		if _, cores := quotaCPU(root); cores != 0 {
			t.Fatal("missing host fallback")
		}
	}
}
