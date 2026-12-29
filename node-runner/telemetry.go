package main

import (
	"context"
	"math"
	"os"
	"path/filepath"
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
	runtime         runtimeProbe
	localHardware   telemetry.HardwareSampler
	hardware        telemetry.HardwareSampler
	quotas          map[string]cachedQuota
	agyModels       agyModelsCache
	codexMu         sync.Mutex
	codex           cachedQuota
	codexNext       time.Time
	codexGeneration uint64
	codexAuth       time.Time
}

// File metadata fences a local account switch. No credential or session reads.
func codexAuthTime() time.Time {
	dir := codexHome()
	if dir == "" {
		return time.Time{}
	}
	if info, err := os.Stat(filepath.Join(dir, "auth.json")); err == nil {
		return info.ModTime()
	}
	return time.Time{}
}

func (s *nodeTelemetry) setCodex(q *protocol.AgentQuota, now time.Time) {
	s.codexGeneration++
	s.codex = cachedQuota{now, q}
	s.codexNext = now.Add(cliQuotaInterval)
	if q != nil {
		for _, w := range q.Windows {
			if w.ResetsAt != nil && w.ResetsAt.Before(s.codexNext) {
				s.codexNext = *w.ResetsAt
			}
		}
	}
}

func (s *nodeTelemetry) codexChanged(login bool) {
	s.codexMu.Lock()
	defer s.codexMu.Unlock()
	if login {
		s.setCodex(nil, time.Now())
		s.codexNext = time.Time{}
	} else if next := s.codex.at.Add(time.Minute); next.Before(s.codexNext) && s.codexNext.After(time.Now().Add(time.Minute)) {
		s.codexNext = next
	}
}

func (s *nodeTelemetry) refreshCodex(ctx context.Context, c config, ready bool) {
	auth := codexAuthTime()
	now := time.Now()
	s.codexMu.Lock()
	if auth != s.codexAuth || !ready {
		s.codexAuth = auth
		s.setCodex(nil, now)
		s.codexNext = time.Time{}
	}
	if !ready || now.Before(s.codexNext) {
		s.codexMu.Unlock()
		return
	}
	gen := s.codexGeneration
	s.codexMu.Unlock()

	result, err := codexAccountRead(ctx, c, nil, true, 8*time.Second)
	current := codexAuthTime()
	s.codexMu.Lock()
	defer s.codexMu.Unlock()
	if ctx.Err() != nil || gen != s.codexGeneration {
		return
	}
	now = time.Now()
	if current != auth {
		s.codexAuth = current
		s.setCodex(nil, now)
		s.codexNext = now.Add(time.Minute)
	} else if err == nil {
		s.setCodex(result.Quota, now)
	} else {
		// A temporary failure is not an authoritative empty response.
		s.codexNext = now.Add(time.Minute)
	}
}

// A prepared heartbeat must not supersede a newer account read.
func (s *nodeTelemetry) applyCodex(m *protocol.Message) {
	if s.codex.at.IsZero() {
		return
	}
	now := time.Now()
	if now.Sub(s.codex.at) >= 2*cliQuotaInterval {
		s.codex.value = nil
	}
	quotas := make(map[string]*protocol.AgentQuota, len(m.AgentQuotas)+1)
	for name, q := range m.AgentQuotas {
		quotas[name] = q
	}
	quotas["codex"] = s.codex.value
	m.AgentQuotas = quotas
}

func (s *nodeTelemetry) heartbeat(conn *connection, m protocol.Message) error {
	_, err := conn.sendHeartbeat(m, s)
	return err
}

// Capture the exact probes selected under the connection's send lock. A
// concurrent scan can supersede the login scan before or after this frame.
func (conn *connection) sendHeartbeat(m protocol.Message, s *nodeTelemetry) (*[]protocol.AgentProbeStatus, error) {
	if s != nil {
		s.codexMu.Lock()
		defer s.codexMu.Unlock()
		s.applyCodex(&m)
	}
	var probes *[]protocol.AgentProbeStatus
	err := conn.Heartbeat(m, func(frame *protocol.Message) {
		if conn.discovery != nil {
			conn.discovery.applyLatest(frame)
		}
		probes = frame.AgentProbes
	})
	return probes, err
}

func (s *nodeTelemetry) publishCodexResult(conn *connection, m protocol.Message) error {
	auth := codexAuthTime()
	s.codexMu.Lock()
	defer s.codexMu.Unlock()
	if result := m.ResetCreditResult; result != nil && result.CodexResetCredits != nil {
		s.codexAuth = auth
		s.setCodex(result.Quota, time.Now())
	}
	return conn.Send(m)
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
	if localOnly {
		auth := codexAuthTime()
		s.codexMu.Lock()
		if auth != s.codexAuth {
			s.setCodex(nil, now)
			s.codexNext = time.Time{}
		}
		s.applyCodex(&m)
		s.codexMu.Unlock()
	}
	return m
}

// Sample models and quotas independently, then publish a single coherent
// snapshot. The connection owns the sampling loop; heartbeat writers only
// read completed snapshots, never the mutable caches.
func (s *nodeTelemetry) nodeSnapshot(ctx context.Context, c config, localOnly bool) protocol.Message {
	var m protocol.Message
	var wg sync.WaitGroup
	wg.Go(func() { m = s.snapshot(ctx, c, true, localOnly) })
	var tools []protocol.DeviceTool
	if c.discovery != nil {
		wg.Go(func() { tools = c.discovery.scanTools(ctx, localOnly) })
	}
	detected, probes := reportAgentProbesWithCache(ctx, c, localOnly, &s.agyModels)
	if !localOnly && (c.DeviceType == "desktop" || c.DeviceType == "server") {
		for _, p := range *probes {
			if p.Engine == "codex" {
				s.refreshCodex(ctx, c, p.Available)
				break
			}
		}
	}
	wg.Wait()
	if !localOnly {
		s.codexMu.Lock()
		s.applyCodex(&m)
		s.codexMu.Unlock()
	}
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
