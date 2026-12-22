package main

import (
	"testing"
	"time"
)

func TestMemoryUpkeepNightlyWindow(t *testing.T) {
	t.Setenv("MEMORY_UPKEEP_ENABLED", "true")
	t.Setenv("MEMORY_UPKEEP_HOUR", "4")
	t.Setenv("MEMORY_UPKEEP_INTERVAL", "30m")
	t.Setenv("MEMORY_UPKEEP_CHECK_INTERVAL", "7m")
	if c := memoryUpkeepConfig(); !c.enabled || c.hour != 4 || c.interval != 7*time.Minute {
		t.Fatalf("configured schedule ignored: %+v", c)
	}
	t.Setenv("MEMORY_UPKEEP_HOUR", "24")
	t.Setenv("MEMORY_UPKEEP_CHECK_INTERVAL", "0s")
	t.Setenv("MEMORY_UPKEEP_ENABLED", "false")
	if c := memoryUpkeepConfig(); c.enabled || c.hour != 3 || c.interval != 15*time.Minute {
		t.Fatalf("invalid schedule: %+v", c)
	}
}
