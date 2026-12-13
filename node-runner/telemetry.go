package main

import (
	"bytes"
	"context"
	"encoding/json"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/packages/protocol/telemetry"
)

const codexQuotaInterval = time.Minute
const cliQuotaInterval = 5 * time.Minute

type quotaProbe struct {
	interval time.Duration
	query    func(context.Context, engine, time.Time) *protocol.AgentQuota
}

// Add only probes verified against a real official usage source. Missing
// integrations (including API keys without a balance endpoint) stay absent.
var quotaProbes = map[string]quotaProbe{
	"codex": {codexQuotaInterval, func(_ context.Context, _ engine, now time.Time) *protocol.AgentQuota {
		home := os.Getenv("CODEX_HOME")
		if home == "" {
			userHome, err := os.UserHomeDir()
			if err != nil {
				return nil
			}
			home = filepath.Join(userHome, ".codex")
		}
		return readCodexQuota(filepath.Join(home, "sessions"), now)
	}},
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

// A session log can predate the last account reset. Preserve the newer
// official snapshot until a session actually observes a later quota.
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
		if localOnly && name != "codex" {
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
			value := cached.value
			if name == "codex" {
				s.codexMu.Lock()
				value = s.codexQuotaLocked(value)
				s.codexMu.Unlock()
			}
			m.AgentQuotas[name] = value
		}
	}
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

type codexWindow struct {
	UsedPercent   *float64 `json:"used_percent"`
	WindowMinutes int      `json:"window_minutes"`
	ResetsAt      int64    `json:"resets_at"`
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

// Parse only the rate-limit fields of a token_count event, never transcript
// contents or credentials. Return the event time even for unavailable limits
// so an empty newest event cannot resurrect older usage.
func parseCodexRateLimit(line []byte, now time.Time) (time.Time, *protocol.AgentQuota) {
	if !bytes.Contains(line, []byte(`"rate_limits"`)) {
		return time.Time{}, nil
	}
	var event struct {
		Timestamp time.Time `json:"timestamp"`
		Type      string    `json:"type"`
		Payload   struct {
			Type   string `json:"type"`
			Limits *struct {
				Primary   *codexWindow `json:"primary"`
				Secondary *codexWindow `json:"secondary"`
			} `json:"rate_limits"`
		} `json:"payload"`
	}
	if json.Unmarshal(line, &event) != nil || event.Type != "event_msg" || event.Payload.Type != "token_count" || event.Payload.Limits == nil || event.Timestamp.IsZero() || event.Timestamp.After(now.Add(time.Minute)) {
		return time.Time{}, nil
	}
	q := &protocol.AgentQuota{Scope: "user", UpdatedAt: &event.Timestamp}
	for _, w := range []*codexWindow{event.Payload.Limits.Primary, event.Payload.Limits.Secondary} {
		if w == nil || w.UsedPercent == nil || !validPercent(*w.UsedPercent) || w.WindowMinutes <= 0 {
			continue
		}
		win := protocol.QuotaWindow{Name: windowName(w.WindowMinutes), UsedPercent: w.UsedPercent}
		if w.ResetsAt > 0 {
			r := time.Unix(w.ResetsAt, 0).UTC()
			if !r.After(now) {
				continue
			}
			win.ResetsAt = &r
		} else if event.Timestamp.Add(time.Duration(w.WindowMinutes) * time.Minute).Before(now) {
			continue
		}
		q.Windows = append(q.Windows, win)
	}
	if len(q.Windows) == 0 {
		return event.Timestamp, nil
	}
	return event.Timestamp, q
}

// Scan only Codex's session directory metadata, then bounded tails of newest
// rollouts. The byte budget avoids reading large transcripts or all files.
const codexTailBytes int64 = 4 << 20
const codexReadBudget int64 = 16 << 20
const codexReadChunk int64 = 128 << 10

func latestCodexEvent(path string, size, budget int64, now time.Time) (time.Time, *protocol.AgentQuota, int64) {
	file, err := os.Open(path)
	if err != nil {
		return time.Time{}, nil, 0
	}
	defer file.Close()
	var carry []byte
	var read int64
	for offset := size; offset > 0 && read < budget; {
		n := min(offset, codexReadChunk, budget-read)
		offset -= n
		chunk := make([]byte, n)
		got, err := file.ReadAt(chunk, offset)
		read += int64(got)
		if err != nil || int64(got) != n {
			return time.Time{}, nil, read
		}
		data := append(chunk, carry...)
		for {
			idx := bytes.LastIndexByte(data, '\n')
			if idx < 0 {
				if offset == 0 {
					at, q := parseCodexRateLimit(data, now)
					return at, q, read
				}
				carry = data
				break
			}
			at, q := parseCodexRateLimit(data[idx+1:], now)
			if !at.IsZero() {
				return at, q, read
			}
			data = data[:idx]
		}
	}
	return time.Time{}, nil, read
}

func readCodexQuota(root string, now time.Time) *protocol.AgentQuota {
	type session struct {
		path     string
		modified time.Time
		size     int64
	}
	var files []session
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.Type().IsRegular() && strings.HasSuffix(d.Name(), ".jsonl") {
			if info, e := d.Info(); e == nil {
				files = append(files, session{path, info.ModTime(), info.Size()})
			}
		}
		return nil
	})
	if err != nil {
		return nil
	}
	sort.Slice(files, func(i, j int) bool { return files[i].modified.After(files[j].modified) })
	var bestTime time.Time
	var best *protocol.AgentQuota
	remaining := codexReadBudget
	for _, f := range files {
		if remaining <= 0 || (!bestTime.IsZero() && f.modified.Before(bestTime)) {
			break
		}
		limit := min(f.size, codexTailBytes, remaining)
		if limit <= 0 {
			continue
		}
		at, q, n := latestCodexEvent(f.path, f.size, limit, now)
		remaining -= n
		if at.After(bestTime) {
			bestTime, best = at, q
		}
	}
	return best
}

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
