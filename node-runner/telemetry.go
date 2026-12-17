package main

import (
	"context"
	"math"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/packages/protocol/telemetry"
)

const cliQuotaInterval = 5 * time.Minute

type quotaProbe struct {
	interval time.Duration
	query    func(context.Context, engine, time.Time) *protocol.AgentQuota
}

// Add only probes verified against a real official usage source. Missing
// integrations (including API keys without a balance endpoint) stay absent.
var quotaProbes = map[string]quotaProbe{
	"agy": {cliQuotaInterval, func(ctx context.Context, e engine, now time.Time) *protocol.AgentQuota {
		return parseAgyQuota(string(probeCommand(ctx, e.Executable, "usage")), now)
	}},
}

type cachedQuota struct {
	at    time.Time
	value *protocol.AgentQuota
}

type nodeTelemetry struct {
	localHardware   telemetry.HardwareSampler
	hardware        telemetry.HardwareSampler
	quotas          map[string]cachedQuota
	agyModels       agyModelsCache
	codexMu         sync.Mutex
	officialCodex   *protocol.AgentQuota
	officialCodexAt time.Time
}

// Only official account responses may supply Codex quota. Unknown is not zero.
func (s *nodeTelemetry) codexQuotaLocked(q *protocol.AgentQuota) *protocol.AgentQuota {
	if !s.officialCodexAt.IsZero() {
		if q == nil || q.UpdatedAt == nil || !q.UpdatedAt.After(s.officialCodexAt) {
			return s.officialCodex
		}
		s.officialCodex = q
		s.officialCodexAt = *q.UpdatedAt
	}
	return q
}

func (s *nodeTelemetry) heartbeat(conn *connection, m protocol.Message) error {
	s.codexMu.Lock()
	defer s.codexMu.Unlock()
	if !s.officialCodexAt.IsZero() {
		quotas := make(map[string]*protocol.AgentQuota, len(m.AgentQuotas)+1)
		for name, q := range m.AgentQuotas {
			quotas[name] = q
		}
		quotas["codex"] = s.codexQuotaLocked(quotas["codex"])
		m.AgentQuotas = quotas
	}
	return conn.heartbeat(m)
}

func (s *nodeTelemetry) publishCodexResult(conn *connection, m protocol.Message) error {
	s.codexMu.Lock()
	defer s.codexMu.Unlock()
	if result := m.ResetCreditResult; result != nil && result.CodexResetCredits != nil {
		s.officialCodex = result.Quota
		s.officialCodexAt = time.Now().UTC()
		if result.Quota != nil && result.Quota.UpdatedAt != nil {
			s.officialCodexAt = *result.Quota.UpdatedAt
		}
	}
	return conn.send(m)
}

// Refresh installed agents (including those discovered on PATH). A nil value
// explicitly clears a previous snapshot if a probe fails or its windows expire.
func (s *nodeTelemetry) snapshot(ctx context.Context, c config, includeCached, localOnly bool) protocol.Message {
	if c.DeviceType != "desktop" && c.DeviceType != "server" {
		return protocol.Message{}
	}
	// The registration sampler excludes the potentially slow NVIDIA subprocess.
	// Keep its cache separate so the background sampler can add GPU metrics.
	hardware := &s.hardware
	if localOnly {
		hardware = &s.localHardware
	}
	m := protocol.Message{Metrics: hardware.Snapshot(ctx, c.StateDir, "user", !localOnly)}
	if s.quotas == nil {
		s.quotas = make(map[string]cachedQuota)
	}
	now := time.Now().UTC()
	for name, probe := range quotaProbes {
		if localOnly {
			continue
		}
		e, ok := resolveExecutionEngine(c, name)
		if !ok {
			continue
		}
		cached := s.quotas[name]
		refresh := cached.at.IsZero() || now.Sub(cached.at) >= probe.interval
		if refresh {
			cached = cachedQuota{now, probe.query(ctx, e, now)}
			// A disconnect cancels the active query, not the source's quota.
			// Do not cache that interruption across the next connection.
			if ctx.Err() == nil {
				s.quotas[name] = cached
			}
		}
		if refresh || includeCached {
			if m.AgentQuotas == nil {
				m.AgentQuotas = make(map[string]*protocol.AgentQuota)
			}
			m.AgentQuotas[name] = cached.value
		}
	}
	s.codexMu.Lock()
	if !s.officialCodexAt.IsZero() {
		if m.AgentQuotas == nil {
			m.AgentQuotas = make(map[string]*protocol.AgentQuota)
		}
		m.AgentQuotas["codex"] = s.codexQuotaLocked(nil)
	}
	s.codexMu.Unlock()
	return m
}

// Sample models and quotas independently, then publish a single coherent
// snapshot. The connection owns the sampling loop; heartbeat writers only
// read completed snapshots, never the mutable caches.
func (s *nodeTelemetry) nodeSnapshot(ctx context.Context, c config, localOnly bool) protocol.Message {
	if c.shared != nil && c.shared.box != nil {
		// The Docker socket belongs to the orchestrator. Never run an adapter
		// (including --version and quota probes) in this namespace.
		detected, probes := reportAgentProbesWithCache(ctx, c, true, &s.agyModels)
		return protocol.Message{DetectedEngines: detected, AgentProbes: probes}
	}
	var m protocol.Message
	var wg sync.WaitGroup
	wg.Go(func() { m = s.snapshot(ctx, c, true, localOnly) })
	var tools []protocol.DeviceTool
	if c.shared == nil && c.discovery != nil {
		wg.Go(func() { tools = c.discovery.scanTools(ctx, localOnly) })
	}
	detected, probes := reportAgentProbesWithCache(ctx, c, localOnly, &s.agyModels)
	wg.Wait()
	m.DetectedEngines, m.AgentProbes, m.Tools = detected, probes, tools
	return m
}

func windowName(minutes int) string {
	switch {
	case minutes <= 0:
		return ""
	case minutes%1440 == 0:
		return strconv.Itoa(minutes/1440) + "天窗口"
	case minutes%60 == 0:
		return strconv.Itoa(minutes/60) + "小时窗口"
	default:
		return strconv.Itoa(minutes) + "分钟窗口"
	}
}

func validPercent(v float64) bool { return !math.IsNaN(v) && v >= 0 && v <= 100 }

// agy usage emits tab-separated model group, remaining-window label,
// percent remaining, and RFC3339 reset. Convert remaining to used. Epoch
// reset is the CLI's unknown/reset-not-started sentinel, not a real expiry.
func parseAgyQuota(output string, now time.Time) *protocol.AgentQuota {
	q := &protocol.AgentQuota{Scope: "user", UpdatedAt: &now}
	seen := map[string]bool{}
	for _, line := range strings.Split(output, "\n") {
		parts := strings.Split(strings.TrimSpace(line), "\t")
		if len(parts) != 4 {
			continue
		}
		group := strings.TrimSpace(parts[0])
		if group == "" || len(group) > 128 {
			continue
		}
		var name string
		switch parts[1] {
		case "Weekly Limit Remaining":
			name = "7天窗口"
		case "Five Hour Limit Remaining":
			name = "5小时窗口"
		default:
			continue
		}
		if !strings.HasSuffix(parts[2], "%") {
			continue
		}
		remaining, err := strconv.ParseFloat(strings.TrimSuffix(parts[2], "%"), 64)
		reset, e := time.Parse(time.RFC3339, parts[3])
		if err != nil || e != nil || !validPercent(remaining) {
			continue
		}
		used := 100 - remaining
		w := protocol.QuotaWindow{Group: group, Name: name, UsedPercent: &used}
		if reset.Unix() > 0 {
			if !reset.After(now) {
				continue
			}
			w.ResetsAt = &reset
		}
		key := w.Group + "\x00" + w.Name
		if seen[key] {
			continue
		}
		seen[key] = true
		q.Windows = append(q.Windows, w)
	}
	if len(q.Windows) == 0 {
		return nil
	}
	return q
}
