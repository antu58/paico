package main

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/lib/pq"
)

// Legacy runners send only installation names or found/runnable booleans.
// An explicit probe list, when present, is authoritative.
func nodeAgentProbes(input *[]protocol.AgentProbeStatus, detected []string, configured map[string]bool) ([]protocol.AgentProbeStatus, bool) {
	probes := []protocol.AgentProbeStatus{}
	seen := map[string]bool{}
	if input != nil {
		for _, p := range *input {
			if p.Engine == "builtin_pi" && slices.ContainsFunc(*input, func(other protocol.AgentProbeStatus) bool { return other.Engine == "pi" }) {
				continue
			}
			p.Engine = protocol.CanonicalEngine(p.Engine)
			if !validAgentKind(p.Engine) || seen[p.Engine] || ((p.Runnable || p.Available) && !p.Found) {
				return nil, false
			}
			seen[p.Engine] = true
			probes = append(probes, cleanAgentProbe(p))
		}
		return probes, true
	}
	for _, name := range detected {
		runnable := (name != "agy" && name != "zcode") || configured[name]
		probes = append(probes, cleanAgentProbe(protocol.AgentProbeStatus{Engine: name, Found: true, Runnable: runnable}))
	}
	return probes, true
}

var agentVersionPattern = regexp.MustCompile(`\b[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:[-+][A-Za-z0-9.-]+)?\b`)

func cleanAgentProbe(input protocol.AgentProbeStatus) protocol.AgentProbeStatus {
	p := protocol.AgentProbeStatus{Engine: input.Engine, Found: input.Found, Status: "not_installed"}
	if !p.Found {
		return p
	}
	p.Available = input.Available || input.Runnable
	p.Runnable = p.Available
	p.Status = "unavailable"
	if p.Available {
		p.Status = "available"
	}
	p.Version = agentVersionPattern.FindString(input.Version)
	if len(p.Version) > 64 {
		p.Version = ""
	}
	levels := protocol.AgentThinkingLevels(p.Engine)
	cleanThinking := func(level string) string {
		if slices.Contains(levels, level) {
			return level
		}
		return ""
	}
	p.DefaultThinking = cleanThinking(input.DefaultThinking)
	seen := map[string]bool{}
	for _, model := range input.Models {
		if len(p.Models) >= protocol.MaxAgentModelCapabilities || !protocol.ValidAgentModelID(model.ID) || seen[model.ID] {
			continue
		}
		seen[model.ID] = true
		m := protocol.AgentModelCapability{ID: model.ID, Name: model.Name}
		if len(m.Name) > 128 || m.Name == "" || strings.ContainsAny(m.Name, "/\\\x00\r\n\t") {
			m.Name = m.ID
		}
		for _, level := range model.SupportedThinkingLevels {
			if slices.Contains(levels, level) && !slices.Contains(m.SupportedThinkingLevels, level) {
				m.SupportedThinkingLevels = append(m.SupportedThinkingLevels, level)
			}
		}
		m.DefaultThinking = cleanThinking(model.DefaultThinking)
		if !slices.Contains(m.SupportedThinkingLevels, m.DefaultThinking) {
			m.DefaultThinking = ""
		}
		p.Models = append(p.Models, m)
		if model.IsDefault && p.DefaultModel == "" {
			p.DefaultModel = model.ID
		}
	}
	if protocol.ValidAgentModelID(input.DefaultModel) {
		p.DefaultModel = input.DefaultModel
	}
	for i := range p.Models {
		p.Models[i].IsDefault = p.Models[i].ID == p.DefaultModel
		if p.Models[i].IsDefault && !slices.Contains(p.Models[i].SupportedThinkingLevels, p.DefaultThinking) {
			p.DefaultThinking = p.Models[i].DefaultThinking
		}
	}
	return p
}

func probeJSON(probes []protocol.AgentProbeStatus) string {
	b, err := json.Marshal(probes)
	must(err)
	return string(b)
}

func foundProbeEngines(probes []protocol.AgentProbeStatus) []string {
	detected := []string{}
	for _, p := range probes {
		if p.Found {
			detected = append(detected, p.Engine)
		}
	}
	return detected
}

// Legacy nodes can advertise configured adapters without a full probe list.
// Preserve that execution capability in the same sanitized probe snapshot.
func legacyPersonalDetection(detected []string, reported map[string]bool) []string {
	for _, engine := range []string{"codex", "claude", "agy", "zcode", "gemini"} {
		if reported[engine] && !slices.Contains(detected, engine) {
			detected = append(detected, engine)
		}
	}
	return detected
}

// A full snapshot replaces external readiness, without consulting local
// enable switches. Only the existing register/heartbeat path can establish
// pi capability.
func probeReadyEngines(base map[string]bool, probes []protocol.AgentProbeStatus, includePi bool) map[string]bool {
	next := map[string]bool{}
	if base["pi"] {
		next["pi"] = true
	}
	for _, p := range probes {
		if p.Found && p.Available && (p.Engine != "pi" || includePi) {
			next[p.Engine] = true
		}
	}
	return next
}

func refreshExternalAgentReadiness(ctx context.Context, q querier, user, node string, engines map[string]bool) {
	ready := []string{}
	for engine := range engines {
		ready = append(ready, engine)
	}
	exec(ctx, q, "UPDATE node_agents SET ready=COALESCE(enabled AND engine=ANY($3),false) WHERE user_id=$1 AND node_id=$2 AND engine<>'pi' AND ready IS DISTINCT FROM COALESCE(enabled AND engine=ANY($3),false)", user, node, pq.Array(ready))
}
