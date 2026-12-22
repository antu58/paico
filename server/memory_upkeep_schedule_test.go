package main

import (
	"testing"
	"time"
)

func defaultUpkeepScheduleForTest(t *testing.T) upkeepConfig {
	t.Helper()
	for _, key := range []string{"MEMORY_UPKEEP_ENABLED", "MEMORY_UPKEEP_TIMEZONE", "MEMORY_UPKEEP_HOUR", "MEMORY_UPKEEP_CHECK_INTERVAL", "MEMORY_UPKEEP_INTERVAL", "MEMORY_UPKEEP_COOLDOWN", "MEMORY_UPKEEP_PRESSURE_RATIO"} {
		t.Setenv(key, "")
	}
	return memoryUpkeepConfig()
}

func TestMemoryUpkeepNightlyWindow(t *testing.T) {
	c := defaultUpkeepScheduleForTest(t)
	if !c.enabled || c.hour != 3 || c.zone.String() != "Asia/Shanghai" || c.interval != 15*time.Minute || c.cooldown != 6*time.Hour || c.pressure != .85 {
		t.Fatalf("unexpected defaults: %+v", c)
	}
	for _, tc := range []struct{ now, window string }{
		{"2026-12-09T18:59:59Z", "2026-12-09T03:00:00+08:00"},
		{"2026-12-09T19:00:00Z", "2026-12-10T03:00:00+08:00"},
		{"2026-12-10T04:34:00Z", "2026-12-10T03:00:00+08:00"},
		{"2026-12-31T18:45:00Z", "2026-12-31T03:00:00+08:00"},
		{"2026-12-31T19:00:00Z", "2027-01-01T03:00:00+08:00"},
	} {
		now, err := time.Parse(time.RFC3339, tc.now)
		must(err)
		if got := c.windowStart(now).Format(time.RFC3339); got != tc.window {
			t.Errorf("windowStart(%s) = %s, want %s", tc.now, got, tc.window)
		}
	}

	t.Setenv("MEMORY_UPKEEP_TIMEZONE", "America/New_York")
	t.Setenv("MEMORY_UPKEEP_HOUR", "4")
	t.Setenv("MEMORY_UPKEEP_INTERVAL", "30m")
	c = memoryUpkeepConfig()
	if c.hour != 4 || c.zone.String() != "America/New_York" || c.interval != 30*time.Minute {
		t.Fatalf("configured schedule or legacy interval ignored: %+v", c)
	}
	for _, tc := range []struct{ now, window string }{
		{"2026-07-01T07:59:59Z", "2026-06-30T04:00:00-04:00"},
		{"2026-07-01T08:00:00Z", "2026-07-01T04:00:00-04:00"},
		// The most recent window is a local calendar day, not 24 hours ago.
		{"2026-11-01T08:30:00Z", "2026-10-31T04:00:00-04:00"},
		{"2026-11-01T09:00:00Z", "2026-11-01T04:00:00-05:00"},
	} {
		now, err := time.Parse(time.RFC3339, tc.now)
		must(err)
		if got := c.windowStart(now).Format(time.RFC3339); got != tc.window {
			t.Errorf("configured windowStart(%s) = %s, want %s", tc.now, got, tc.window)
		}
	}

	t.Setenv("MEMORY_UPKEEP_CHECK_INTERVAL", "7m")
	c = memoryUpkeepConfig()
	if c.interval != 7*time.Minute {
		t.Fatal("new interval must take precedence over legacy interval")
	}
	t.Setenv("MEMORY_UPKEEP_TIMEZONE", "Invalid/Timezone")
	t.Setenv("MEMORY_UPKEEP_HOUR", "24")
	t.Setenv("MEMORY_UPKEEP_CHECK_INTERVAL", "0s")
	t.Setenv("MEMORY_UPKEEP_COOLDOWN", "-3h")
	t.Setenv("MEMORY_UPKEEP_PRESSURE_RATIO", "1.1")
	t.Setenv("MEMORY_UPKEEP_ENABLED", "false")
	c = memoryUpkeepConfig()
	if c.enabled || c.hour != 3 || c.zone.String() != "Asia/Shanghai" || c.interval != 15*time.Minute || c.cooldown != 6*time.Hour || c.pressure != .85 {
		t.Fatalf("invalid configuration did not fall back to defaults: %+v", c)
	}
}
