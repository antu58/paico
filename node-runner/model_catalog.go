package main

import (
	"context"
	"encoding/json"
	"maps"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

// Only advertise effort and service tier IDs actually listed for this model.
func (d *modelDiscovery) codexModels(raw any, only string) {
	if d.efforts == nil {
		d.efforts = make(map[string]string)
	}
	rows, _ := raw.([]any)
	for _, r := range rows {
		m, _ := r.(map[string]any)
		if visibility := field(m, "visibility"); visibility != "" && visibility != "list" {
			continue
		}
		id := progressFirst(field(m, "slug"), field(m, "id"))
		if only != "" && id != only {
			continue
		}
		d.addJSONModels([]any{r})
		if label := field(m, "display_name"); label != "" {
			d.addNamed(id, label)
		}
		if !slices.Contains(d.models, id) {
			continue
		}
		effort := field(m, "default_reasoning_level")
		if effort == "none" {
			effort = "off"
		}
		if protocol.ValidThinkingLevel(effort) {
			d.efforts[id] = effort
		}
		for _, k := range []string{"supported_reasoning_levels", "service_tiers", "additional_speed_tiers"} {
			vals, _ := m[k].([]any)
			for _, v := range vals {
				s, _ := v.(string)
				if obj, ok := v.(map[string]any); ok {
					s = progressFirst(field(obj, "effort"), field(obj, "id"))
				}
				if k == "supported_reasoning_levels" {
					if s == "none" {
						s = "off"
					}
					d.thinking[id] = protocol.AppendThinkingLevel(d.thinking[id], s)
				} else if protocol.ModelSpeed(s) == "fast" {
					d.speeds[id] = []string{"fast"}
				}
			}
		}
	}
}

// Pi resolves both auth.json and models.json inside the managed profile.
// The table rounds windows and only flags reasoning; ask for exact capabilities
// (including built-ins and provider overrides), never assume a common set.
func (d *modelDiscovery) piModels(ctx context.Context, e engine) {
	list, err := managedCommand(ctx, e, append(piFlags, "--list-models")...)
	if err != nil {
		return
	}
	reasoning := map[string]bool{}
	for line := range strings.SplitSeq(list, "\n") {
		f := strings.Fields(line)
		if len(f) != 6 || (f[4] != "yes" && f[4] != "no") || (f[5] != "yes" && f[5] != "no") {
			continue
		}
		id := f[0] + "/" + f[1]
		d.add(id)
		if f[4] == "yes" {
			reasoning[id] = true
		}
	}
	if len(d.models) == 0 {
		return
	}
	out, err := managedInput(ctx, e, "{\"type\":\"get_available_models\"}\n", append(piFlags, "--offline", "--no-session", "--no-tools", "--mode", "rpc")...)
	if err != nil {
		return
	}
	for line := range strings.SplitSeq(out, "\n") {
		var reply struct {
			Data struct {
				Models []struct {
					Provider, ID, Name      string
					ContextWindow           any
					ThinkingLevelMap        map[string]*string
					SupportedThinkingLevels []string
				}
			}
		}
		if json.Unmarshal([]byte(line), &reply) != nil {
			continue
		}
		for _, m := range reply.Data.Models {
			id := m.Provider + "/" + m.ID
			if slices.Contains(d.models, id) {
				d.addNamed(id, m.Name)
				d.addWindow(id, m.ContextWindow)
			}
			if !reasoning[id] {
				continue
			}
			levels := m.SupportedThinkingLevels
			if levels == nil {
				// Older Pi RPC versions return a sparse map. Null removes a
				// built-in effort, explicit keys can declare additional levels.
				levels = append([]string{"off", "minimal", "low", "medium", "high"}, slices.Sorted(maps.Keys(m.ThinkingLevelMap))...)
			}
			for _, level := range levels {
				if value, set := m.ThinkingLevelMap[level]; !set || value != nil {
					d.thinking[id] = protocol.AppendThinkingLevel(d.thinking[id], level)
				}
			}
		}
	}
}

func (d *modelDiscovery) openCodeModels(ctx context.Context, e engine, cfg map[string]any) bool {
	out, err := managedCommand(ctx, e, "auth", "list", "--standalone", "--format", "json")
	var providers []struct {
		ID          string
		Connections []struct{ Type string }
	}
	if err != nil || json.Unmarshal([]byte(out), &providers) != nil {
		return false
	}
	logged := map[string]bool{}
	for _, p := range providers {
		for _, c := range p.Connections {
			if c.Type == "credential" && protocol.ValidAgentModelID(p.ID) {
				logged[p.ID] = true
			}
		}
	}
	if len(logged) == 0 {
		return false
	}
	add := func(id string) bool {
		id, variant, _ := strings.Cut(id, "#")
		provider, model, _ := strings.Cut(id, "/")
		if !logged[provider] || !protocol.ValidAgentModelID(model) {
			return false
		}
		d.add(id)
		if variant != "" {
			d.thinking[id] = protocol.AppendThinkingLevel(d.thinking[id], variant)
		}
		return true
	}
	if id, _, _ := strings.Cut(field(cfg, "model"), "#"); add(id) {
		d.defaultModel = id
	}
	if out, err = managedCommand(ctx, e, "models", "--standalone"); err == nil {
		for line := range strings.SplitSeq(out, "\n") {
			add(strings.TrimSpace(line))
		}
	}
	return true
}
