package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestCodexRateLimits(t *testing.T) {
	now := time.Now().UTC()
	reset := now.Add(7 * 24 * time.Hour).Unix()
	event := func(at time.Time, limits string) string {
		return fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":%s}}`, at.Format(time.RFC3339Nano), limits)
	}
	valid := fmt.Sprintf(`{"limit_id":"codex","limit_name":null,"primary":{"used_percent":10.0,"window_minutes":10080,"resets_at":%d},"secondary":{"used_percent":0.0,"window_minutes":300,"resets_at":%d},"credits":null}`, reset, now.Add(time.Hour).Unix())
	_, q := parseCodexRateLimit([]byte(event(now.Add(-time.Second), valid)), now)
	if q == nil || len(q.Windows) != 2 || q.Windows[0].Name != "7天窗口" || q.Windows[0].Group != "" || *q.Windows[0].UsedPercent != 10 || q.Windows[1].Name != "5小时窗口" || q.Windows[1].Group != "" || *q.Windows[1].UsedPercent != 0 || q.Windows[0].ResetsAt.Unix() != reset {
		t.Fatalf("incorrect Codex quota %+v", q)
	}
	root := t.TempDir()
	dir := filepath.Join(root, "2026", "12", "06")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	older := filepath.Join(dir, "rollout-old.jsonl")
	newer := filepath.Join(dir, "rollout-new.jsonl")
	if err := os.WriteFile(older, []byte(event(now.Add(-time.Hour), `{"primary":{"used_percent":55,"window_minutes":300}}`)+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(newer, []byte(event(now.Add(-time.Second), valid)+"\n"+`{"type":"event_msg","payload":{"type":"token_count","rate_limits":null}}`+"\n{"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(older, now, now); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(newer, now.Add(-time.Second), now.Add(-time.Second)); err != nil {
		t.Fatal(err)
	}
	q = readCodexQuota(root, now)
	if q == nil || *q.Windows[0].UsedPercent != 10 {
		t.Fatalf("did not select latest event across rollouts: %+v", q)
	}
	if err := os.WriteFile(newer, []byte(event(now, fmt.Sprintf(`{"primary":{"used_percent":50,"window_minutes":300,"resets_at":%d},"secondary":{"window_minutes":300}}`, now.Add(-time.Second).Unix()))+"\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if q = readCodexQuota(root, now); q != nil {
		t.Fatal("expired/missing usage resurrected old quota")
	}
	if q = readCodexQuota(filepath.Join(root, "absent"), now); q != nil {
		t.Fatal("missing sessions returned quota")
	}
}

func TestAgyUsageRealFormat(t *testing.T) {
	now := time.Date(2026, 12, 7, 20, 0, 0, 0, time.UTC)
	output := "Gemini Models\tWeekly Limit Remaining\t91%\t2026-12-14T12:01:54Z\nGemini Models \tFive Hour Limit Remaining\t86%\t2026-12-07T22:01:54Z\nClaude and GPT models\tWeekly Limit Remaining\t100%\t2026-12-14T09:40:51Z\nClaude and GPT models\tFive Hour Limit Remaining\t100%\t1970-01-01T00:00:00Z\n"
	q := parseAgyQuota(output, now)
	if q == nil || len(q.Windows) != 4 || q.UpdatedAt == nil || !q.UpdatedAt.Equal(now) {
		t.Fatalf("invalid official agy usage: %+v", q)
	}
	for i, want := range []struct {
		group, name, reset string
		used               float64
	}{
		{"Gemini Models", "7天窗口", "2026-12-14T12:01:54Z", 9},
		{"Gemini Models", "5小时窗口", "2026-12-07T22:01:54Z", 14},
		{"Claude and GPT models", "7天窗口", "2026-12-14T09:40:51Z", 0},
		{"Claude and GPT models", "5小时窗口", "", 0},
	} {
		got := q.Windows[i]
		if got.Group != want.group || got.Name != want.name || got.UsedPercent == nil || *got.UsedPercent != want.used {
			t.Fatalf("incorrect window: %+v", got)
		}
		if want.reset == "" && got.ResetsAt != nil || want.reset != "" && (got.ResetsAt == nil || got.ResetsAt.Format(time.RFC3339) != want.reset) {
			t.Fatalf("incorrect reset: %+v", got)
		}
	}
	if duplicate := parseAgyQuota(output+" Gemini Models \tWeekly Limit Remaining\t10%\t2026-12-14T12:01:54Z\n"+output, now); duplicate == nil || len(duplicate.Windows) != 4 || *duplicate.Windows[0].UsedPercent != 9 {
		t.Fatalf("duplicate quota windows: %+v", duplicate)
	}
	if q = parseAgyQuota("command not available\nGemini Models\tWeekly Limit Remaining\tNaN%\t2026-12-13T00:24:49Z", now); q != nil {
		t.Fatal("fabricated quota from invalid output")
	}
	if q = parseAgyQuota("Gemini Models\tWeekly Limit Remaining\t96%\t2026-12-01T00:24:49Z", now); q != nil {
		t.Fatal("showed expired quota")
	}
}

func TestMobileTelemetryOmitted(t *testing.T) {
	for _, typ := range []string{"ios", "android"} {
		m := (&nodeTelemetry{}).snapshot(context.Background(), config{DeviceType: typ, StateDir: t.TempDir()}, true, false)
		if m.Metrics != nil || m.AgentQuotas != nil {
			t.Fatalf("mobile telemetry present for %s", typ)
		}
	}
}

// Optional local verification against actual installed sources; log only
// normalized usage metrics, never command output / transcript contents.
func TestRealAgentQuotaProbes(t *testing.T) {
	if os.Getenv("SKIFF_TEST_REAL_TELEMETRY") != "1" {
		t.Skip("optional local real-source check")
	}
	for _, engineName := range []string{"codex", "agy"} {
		path, err := exec.LookPath(engineName)
		if err != nil {
			t.Logf("%s not installed; omitted", engineName)
			continue
		}
		q := quotaProbes[engineName].query(context.Background(), engine{Executable: path}, time.Now().UTC())
		if q == nil {
			t.Logf("%s did not return an active verified window; omitted", engineName)
			continue
		}
		b, _ := json.Marshal(q)
		t.Logf("%s normalized real quota: %s", engineName, b)
	}
}
