package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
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

func setupNightlyScheduleFixture(t *testing.T, f *collaborationFixture) *atomic.Int32 {
	t.Helper()
	a := f.a
	configureTestCLI(a)
	a.cloudAgentsMu.Lock()
	a.cloudAgents = cloudAgentSnapshot{reachable: true, probes: map[string]protocol.AgentProbeStatus{
		"agy": {Found: true, Available: true, DefaultModel: "upkeep-model", DefaultThinking: "low"},
	}}
	a.chatDefaults = platformChatDefaults{Engine: "agy"}
	exec(f.ctx, a.db, "UPDATE bot_sessions SET chat_engine=NULL WHERE user_id=$1", f.p.UserID)
	a.cloudAgentsMu.Unlock()
	count := new(atomic.Int32)
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		count.Add(1)
		if r.URL.Path != "/memory-upkeep" || body["permission"] != "memory_upkeep" || body["engine"] != "agy" || body["bot_id"] != f.bots[0] || body["turn_id"] == f.turn {
			t.Errorf("unexpected background request: path=%s, bot=%v, permission=%v", r.URL.Path, body["bot_id"], body["permission"])
		}
		// No writes, so a persistently pressured index must rely on cooldown.
		jsonOut(w, http.StatusOK, map[string]string{"text": "无需改动"})
	}))
	t.Cleanup(model.Close)
	a.runtimeURL = model.URL
	exec(f.ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
	return count
}

func assertUpkeepWatermarks(t *testing.T, db *sql.DB, bot string, last, after time.Time) {
	t.Helper()
	var gotLast, gotAfter time.Time
	if err := db.QueryRow("SELECT last_memory_upkeep_at,last_memory_upkeep_message_at FROM bots WHERE id=$1", bot).Scan(&gotLast, &gotAfter); err != nil {
		t.Fatal(err)
	}
	if !gotLast.Equal(last) || !gotAfter.Equal(after) {
		t.Fatalf("watermarks = (%s, %s), want (%s, %s)", gotLast, gotAfter, last, after)
	}
}

func TestMemoryUpkeepNightlyWindowCatchUpAndNoEmptyInference(t *testing.T) {
	c := defaultUpkeepScheduleForTest(t)
	f, _, mid := personalFixture(t)
	a, ctx, bot := f.a, f.ctx, f.bots[0]
	count := setupNightlyScheduleFixture(t, f)
	local := func(day, hour, minute int) time.Time {
		return time.Date(2026, time.December, day, hour, minute, 0, 0, c.zone)
	}
	now := local(10, 2, 59)
	c.now = func() time.Time { return now }
	last, after := local(9, 3, 15), local(9, 2, 45)
	msgAt := local(10, 1, 45)
	exec(ctx, a.db, "UPDATE bots SET last_memory_upkeep_at=$2,last_memory_upkeep_message_at=$3 WHERE id=$1", bot, last, after)
	exec(ctx, a.db, "UPDATE session_messages SET created_at=$2 WHERE id=$1", mid, msgAt)

	check := func(label string, want int32, last, after time.Time) {
		t.Helper()
		a.memoryUpkeepCycle(ctx, c)
		if got := count.Load(); got != want {
			t.Fatalf("%s: model calls = %d, want %d", label, got, want)
		}
		assertUpkeepWatermarks(t, a.db, bot, last, after)
	}
	check("before 03:00, preceding window completed", 0, last, after)
	now = local(10, 11, 34)
	check("missed 03:00 window catches up", 1, now, msgAt)
	last, after = now, msgAt

	msgAt = local(10, 17, 0)
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at)
		VALUES($1,$2,'user','新的长期偏好','{"owner_workbench":true}',$3)`, id(), f.origin, msgAt)
	now = local(10, 20, 0)
	check("new owner input cannot trigger another run in same window", 1, last, after)

	now = local(11, 13, 0)
	check("next missed window processes the remaining input", 2, now, msgAt)
	last, after = now, msgAt
	now = local(12, 12, 0)
	check("new window with no unprocessed owner input makes zero model calls", 2, last, after)
}

func TestMemoryUpkeepCapacityPressureAndCooldown(t *testing.T) {
	// Cover both independent thresholds, including the exact 85% boundary.
	countAtPressure := int(math.Ceil(.85 * memoryHotFactLimit))
	bytesAtPressure := int(math.Ceil(.85 * memoryHotIndexBytes))
	contentByCount := func(n int) string {
		var b strings.Builder
		b.WriteString("# Memory\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&b, "- 2026-12-10 约定 %d\n", i)
		}
		return b.String()
	}
	contentByBytes := func(n int) string {
		var b strings.Builder
		b.WriteString("# Memory\n")
		for n > 0 {
			length := min(300, n)
			if n-length == 1 {
				length--
			}
			b.WriteString(strings.Repeat("x", length-1) + "\n")
			n -= length
		}
		return b.String()
	}
	for _, tc := range []struct {
		name        string
		below, edge string
	}{
		{"fact count", contentByCount(countAtPressure - 1), contentByCount(countAtPressure)},
		{"index bytes", contentByBytes(bytesAtPressure - 1), contentByBytes(bytesAtPressure)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := defaultUpkeepScheduleForTest(t)
			f, dir, mid := personalFixture(t)
			a, ctx, bot := f.a, f.ctx, f.bots[0]
			count := setupNightlyScheduleFixture(t, f)
			now := time.Date(2026, time.December, 10, 12, 0, 0, 0, c.zone)
			c.now = func() time.Time { return now }
			last, after := now.Add(-8*time.Hour), now.Add(-10*time.Hour)
			// Last successful run belongs to the current window; no owner
			// message remains to process. Only pressure can cause inference.
			exec(ctx, a.db, "UPDATE bots SET last_memory_upkeep_at=$2,last_memory_upkeep_message_at=$3 WHERE id=$1", bot, last, after)
			exec(ctx, a.db, "UPDATE session_messages SET created_at=$2 WHERE id=$1", mid, after)
			path := filepath.Join(dir, "MEMORY.md")
			check := func(label string, want int32, last time.Time) {
				t.Helper()
				a.memoryUpkeepCycle(ctx, c)
				if got := count.Load(); got != want {
					t.Fatalf("%s: model calls = %d, want %d", label, got, want)
				}
				assertUpkeepWatermarks(t, a.db, bot, last, after)
			}
			must(os.WriteFile(path, []byte(tc.below), 0600))
			check("below 85%", 0, last)
			must(os.WriteFile(path, []byte(tc.edge), 0600))
			check("at 85% with no unseen conversation", 1, now)
			last = now
			now = last.Add(c.cooldown - time.Second)
			check("still cooling, pressure cannot cause repeated inference", 1, last)
			now = last.Add(c.cooldown)
			check("unchanged pressure is not new input", 1, last)
			must(os.WriteFile(path, []byte(tc.edge+"- 新素材\n"), 0600))
			check("changed pressure after cooldown", 2, now)
		})
	}
}
