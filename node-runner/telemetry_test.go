package main

import (
	"context"
	"encoding/json"
	"github.com/antu58/paico/packages/protocol"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

const fakeCodexUsage = `#!/bin/sh
if [ "$1" = "--version" ]; then echo 'codex 1.2.3'; exit; fi
[ "$*" = "app-server --listen stdio://" ] || exit 1
read -r init
echo '{"id":1,"result":{}}'
read -r ready
read -r request
case "$request" in *account/rateLimits/read*'"excludeResetCreditDetails":true'*) ;; *) exit 1;; esac
echo invoked >> "$HOME/usage-calls"
[ ! -f "$HOME/slow" ] || /bin/sleep 0.25
if [ -f "$HOME/empty" ]; then echo '{"id":2,"result":{"rateLimits":{}}}'; exit; fi
echo '{"id":2,"result":{"rateLimits":{"primary":{"usedPercent":0,"windowDurationMins":300},"secondary":{"usedPercent":100,"windowDurationMins":10080}},"rateLimitResetCredits":"never decode me"}}'
`

func TestCodexQuotaNeverReadsPrivateHistory(t *testing.T) {
	home := isolatedAgentHome(t)
	b := newToolbox(home)
	writeAgentFixture(t, b.root, "codex/current", "v-1\n", 0600)
	writeAgentFixture(t, b.root, "codex/v-1/bin/codex", fakeCodexUsage, 0700)
	writeAgentFixture(t, home, ".codex/sessions/rollout.jsonl", `{"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":22,"window_minutes":300}}}}`, 0600)
	c := config{DeviceType: "desktop", StateDir: home, toolbox: b}
	s := nodeTelemetry{}
	if s.nodeSnapshot(t.Context(), c, true).AgentQuotas["codex"] != nil {
		t.Fatal("private history on register")
	}
	calls := filepath.Join(home, "usage-calls")
	if _, err := os.Stat(calls); !os.IsNotExist(err) {
		t.Fatal("queried before registration")
	}
	s.refreshCodex(t.Context(), c, true)
	s.refreshCodex(t.Context(), c, true)
	q := s.codex.value
	if v, _ := os.ReadFile(calls); string(v) != "invoked\n" || q == nil || len(q.Windows) != 2 || *q.Windows[0].UsedPercent != 0 || *q.Windows[1].UsedPercent != 100 {
		t.Fatal("missing or uncached official read")
	}
	writeAgentFixture(t, home, "empty", "", 0600)
	s.codexNext = time.Time{}
	s.refreshCodex(t.Context(), c, true)
	if s.codex.value != nil {
		t.Fatal("empty official response must clear")
	}
}

func TestCodexQuotaLateRead(t *testing.T) {
	home := isolatedAgentHome(t)
	exe := filepath.Join(home, "bin/codex")
	writeAgentFixture(t, home, "bin/codex", fakeCodexUsage, 0700)
	writeAgentFixture(t, home, "slow", "", 0600)
	c := config{DeviceType: "desktop", StateDir: home, Engines: map[string]engine{"codex": {Executable: exe}}}
	s := nodeTelemetry{}
	done := make(chan struct{})
	go func() { s.refreshCodex(t.Context(), c, true); close(done) }()
	for deadline := time.Now().Add(2 * time.Second); ; {
		if _, err := os.Stat(filepath.Join(home, "usage-calls")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("probe not started")
		}
		time.Sleep(time.Millisecond)
	}
	newer := &protocol.AgentQuota{}
	s.codexMu.Lock()
	s.setCodex(newer, time.Now())
	s.codexMu.Unlock()
	<-done
	if s.codex.value != newer {
		t.Fatal("late read overwrote manual reset")
	}
	s.codexChanged(true)
	if s.codex.value != nil {
		t.Fatal("login retained previous quota")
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
	for _, engineName := range []string{"agy"} {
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
