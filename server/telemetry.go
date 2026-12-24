package main

import (
	"context"
	"encoding/json"
	"math"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func hardwareDevice(deviceType string) bool {
	return deviceType == "desktop" || deviceType == "server" || deviceType == "cloud"
}

func percentile(p *float64) bool {
	return p != nil && !math.IsNaN(*p) && *p >= 0 && *p <= 100
}

func validCapacity(used, total *uint64) bool {
	return used != nil && total != nil && *total > 0 && *used <= *total
}

// Validate optional data individually; malformed metrics never become zeroes
// and unsupported/mobile devices cannot store even forged snapshots.
func cleanMetrics(m *protocol.NodeMetrics, deviceType string) *protocol.NodeMetrics {
	if m == nil || !hardwareDevice(deviceType) {
		return nil
	}
	result := &protocol.NodeMetrics{SampledAt: m.SampledAt, Scope: "user"}
	if deviceType == "cloud" {
		result.Scope = "shared"
	} else if len(m.WorkingFolders) <= 64 {
		if home, ok := deviceDirectoryPath(m.UserHome); ok && len(home) <= 2048 && localFileText(home, 2048) {
			result.UserHome = home
		}
		for _, p := range m.WorkingFolders {
			if root, ok := deviceDirectoryPath(p); ok && len(root) <= 2048 && localFileText(root, 2048) {
				result.WorkingFolders = append(result.WorkingFolders, root)
			}
		}
	}
	if percentile(m.CPUPercent) {
		result.CPUPercent = m.CPUPercent
	}
	if percentile(m.GPUPercent) {
		result.GPUPercent = m.GPUPercent
		if len(m.GPUName) <= 128 && strings.TrimSpace(m.GPUName) != "" {
			result.GPUName = m.GPUName
		}
		if validCapacity(m.GPUMemoryUsedMB, m.GPUMemoryTotalMB) {
			result.GPUMemoryUsedMB, result.GPUMemoryTotalMB = m.GPUMemoryUsedMB, m.GPUMemoryTotalMB
		}
	}
	if deviceType == "cloud" {
		if m.Storage.Valid() {
			result.Storage = m.Storage
		}
	} else {
		if validCapacity(m.DiskUsedBytes, m.DiskTotalBytes) {
			result.DiskUsedBytes, result.DiskTotalBytes = m.DiskUsedBytes, m.DiskTotalBytes
		}
		seen := make(map[string]bool)
		for _, d := range m.Disks {
			if len(result.Disks) == protocol.MaxDisks {
				break
			}
			if !seen[d.ID] && d.Valid() {
				result.Disks = append(result.Disks, d)
				seen[d.ID] = true
			}
		}
	}
	if validCapacity(m.MemoryUsedBytes, m.MemoryTotalBytes) {
		result.MemoryUsedBytes, result.MemoryTotalBytes = m.MemoryUsedBytes, m.MemoryTotalBytes
	}
	if result.CPUPercent == nil && result.GPUPercent == nil && result.DiskTotalBytes == nil && len(result.Disks) == 0 && result.Storage == nil && result.MemoryTotalBytes == nil && len(result.WorkingFolders) == 0 && result.UserHome == "" {
		return nil
	}
	return result
}

func cleanQuota(q *protocol.AgentQuota, scope string, now time.Time) *protocol.AgentQuota {
	if q == nil {
		return nil
	}
	result := &protocol.AgentQuota{Scope: scope, UpdatedAt: q.UpdatedAt}
	if len(q.Label) <= 128 {
		result.Label = q.Label
	}
	if len(q.Summary) <= 256 {
		result.Summary = q.Summary
	}
	for _, w := range q.Windows {
		if len(result.Windows) >= 16 {
			break
		}
		w.Group = strings.TrimSpace(w.Group)
		// Older runners stored the model group as part of the window name.
		if w.Group == "" {
			if group, name, ok := strings.Cut(w.Name, " · "); ok && strings.TrimSpace(group) != "" && strings.TrimSpace(name) != "" {
				w.Group, w.Name = strings.TrimSpace(group), strings.TrimSpace(name)
			}
		}
		if len(w.Group) > 128 || strings.ContainsRune(w.Group, '\x00') {
			continue
		}
		if strings.TrimSpace(w.Name) == "" || len(w.Name) > 128 || !percentile(w.UsedPercent) || (w.ResetsAt != nil && !w.ResetsAt.After(now)) {
			continue
		}
		result.Windows = append(result.Windows, w)
	}
	if len(result.Windows) == 0 && strings.TrimSpace(result.Summary) == "" {
		return nil
	}
	return result
}

func telemetryJSON(v any) any {
	b, err := json.Marshal(v)
	must(err)
	if string(b) == "null" {
		return nil
	}
	return string(b)
}

// Called within the registration/user-locked heartbeat transaction, after
// the connection generation has been fenced. Only enabled, advertised agents
// can be updated; a node never creates a new agent by reporting quota.
func storeAgentQuotas(ctx context.Context, q querier, user, node string, seen map[string]bool, quotas map[string]*protocol.AgentQuota, register bool) {
	if register {
		exec(ctx, q, "UPDATE node_agents SET quota=NULL WHERE user_id=$1 AND node_id=$2 AND quota IS NOT NULL", user, node)
	}
	now := time.Now()
	for engine, snapshot := range quotas {
		if !seen[engine] {
			continue
		}
		exec(ctx, q, "UPDATE node_agents SET quota=$4::jsonb WHERE user_id=$1 AND node_id=$2 AND engine=$3 AND enabled AND quota IS DISTINCT FROM $4::jsonb", user, node, engine, telemetryJSON(cleanQuota(snapshot, "user", now)))
	}
}

// Keep existing API shapes intact, but omit telemetry when unavailable or
// expired instead of emitting null/empty objects. In particular, this guards
// old mobile registrations and cached quota whose reset has since passed.
func cleanAgentRow(row map[string]json.RawMessage, scope string) {
	var quota *protocol.AgentQuota
	var enabled bool
	_ = json.Unmarshal(row["enabled"], &enabled)
	_ = json.Unmarshal(row["quota"], &quota)
	delete(row, "quota")
	// A disconnected computer cannot send the explicit cache eviction.
	if quota != nil && string(row["engine"]) == `"codex"` && quota.UpdatedAt != nil && time.Since(*quota.UpdatedAt) >= 10*time.Minute {
		return
	}
	if enabled {
		if value := cleanQuota(quota, scope, time.Now()); value != nil {
			row["quota"], _ = json.Marshal(value)
		}
	}
}

func cleanNodeRow(row map[string]json.RawMessage) {
	// Historic probe records may still contain legacy reasons or arbitrary
	// fields. Apply the same public contract to persisted snapshots.
	var agy protocol.AgentProbeStatus
	if raw, ok := row["agent_probes"]; ok {
		var probes []protocol.AgentProbeStatus
		row["agent_probes"] = json.RawMessage("[]")
		if json.Unmarshal(raw, &probes) == nil {
			if clean, valid := nodeAgentProbes(&probes, nil, nil); valid {
				row["agent_probes"] = json.RawMessage(probeJSON(clean))
				for _, p := range clean {
					if p.Engine == "agy" {
						agy = p
						break
					}
				}
			}
		}
	}
	var typ string
	var metrics *protocol.NodeMetrics
	_ = json.Unmarshal(row["device_type"], &typ)
	if typ == "desktop" || typ == "server" {
		var meta input
		_ = json.Unmarshal(row["metrics"], &meta)
		row["auto_update"] = json.RawMessage("false") // Legacy clients still read this field.
		for _, key := range []string{"node_update", "update_status"} {
			if v := meta[key]; v != nil {
				row[key] = v
			}
		}
	}
	if hardwareDevice(typ) {
		var snapshot struct {
			Tools []protocol.DeviceTool `json:"tools"`
		}
		_ = json.Unmarshal(row["metrics"], &snapshot)
		row["tools"] = json.RawMessage("[]")
		if len(snapshot.Tools) > 0 {
			row["tools"] = mustJSON(protocol.PublicTools(snapshot.Tools, string(row["online"]) == "true"))
		}
	}
	_ = json.Unmarshal(row["metrics"], &metrics)
	delete(row, "metrics")
	if metrics != nil && string(row["owned"]) != "true" {
		metrics.Disks, metrics.Storage = nil, nil
	}
	if value := cleanMetrics(metrics, typ); value != nil {
		if len(value.WorkingFolders) > 0 && string(row["owned"]) == "true" {
			row["working_folders"] = mustJSON(value.WorkingFolders)
		}
		value.WorkingFolders = nil
		value.UserHome = ""
		row["metrics"], _ = json.Marshal(value)
	}
	if raw, ok := row["agents"]; ok {
		var agents []map[string]json.RawMessage
		must(json.Unmarshal(raw, &agents))
		for _, agent := range agents {
			normalizePreferenceRow(agent, agy, "")
			if typ == "cloud" || string(row["node_id"]) == `"cloud"` || !hardwareDevice(typ) {
				delete(agent, "quota")
			} else {
				cleanAgentRow(agent, "user")
			}
		}
		row["agents"], _ = json.Marshal(agents)
	}
}

func cleanTelemetryRows(raw json.RawMessage, clean func(map[string]json.RawMessage)) json.RawMessage {
	var rows []map[string]json.RawMessage
	must(json.Unmarshal(raw, &rows))
	for _, row := range rows {
		clean(row)
	}
	data, err := json.Marshal(rows)
	must(err)
	return data
}

func cleanTelemetryRow(raw json.RawMessage, clean func(map[string]json.RawMessage)) json.RawMessage {
	var row map[string]json.RawMessage
	must(json.Unmarshal(raw, &row))
	clean(row)
	data, err := json.Marshal(row)
	must(err)
	return data
}
