package main

import (
	"context"
	"encoding/json"
	"regexp"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/protocol"
	"github.com/lib/pq"
)

// Legacy runners send only installation names or found/runnable booleans.
// An explicit probe list, when present, is authoritative.
func nodeAgentProbes(input *[]protocol.AgentProbeStatus, detected []string, configured map[string]bool) ([]protocol.AgentProbeStatus, bool) {
	probes := []protocol.AgentProbeStatus{}
	seen := map[string]bool{}
	if input != nil {
		for _, p := range *input {
			if !validAgentKind(p.Engine) || seen[p.Engine] || ((p.Runnable || p.Available) && !p.Found) {
				return nil, false
			}
			seen[p.Engine] = true
			probes = append(probes, cleanAgentProbe(p))
		}
		return probes, true
	}
	for _, name := range detected {
		runnable := (name == "codex" || name == "claude" || name == "gemini") || configured[name]
		probes = append(probes, cleanAgentProbe(protocol.AgentProbeStatus{Engine: name, Found: true, Runnable: runnable}))
	}
	return probes, true
}

var agentVersionPattern = regexp.MustCompile(`\b[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:[-+][A-Za-z0-9.-]+)?\b`)

func cleanAgentProbe(input protocol.AgentProbeStatus) protocol.AgentProbeStatus {
	p := protocol.AgentProbeStatus{Engine: input.Engine, Found: input.Found, Status: "not_installed"}
	if input.Managed && protocol.ManagedCLI(input.Engine) {
		p.Managed = true
		p.SupportsChat = input.SupportsChat && (p.Engine == "codex" || p.Engine == "claude" || p.Engine == "gemini" || p.Engine == "agy" || p.Engine == "pi-agent")
		if q := input.Progress; q != nil && protocol.CLIAction(q.Action) && q.Action != "cancel" && q.Bytes >= 0 && q.Total >= 0 && q.Bytes <= 1<<30 && q.Total <= 1<<30 {
			clean := *q
			switch clean.Error {
			case "", "network", "integrity", "unsupported", "package", "busy", "storage", "auth_check":
			default:
				if !protocol.CLISelfTestFailure(clean.Error) {
					clean.Error = "storage"
				}
			}
			p.Progress = &clean
		}
		if input.Reason == "unsupported" || input.Reason == "checking" || input.Reason == "auth_check" || protocol.CLISelfTestFailure(input.Reason) {
			p.Reason = input.Reason
		}
		if p.Reason == "unsupported" {
			p.Status = "unavailable"
		}
	}
	if !p.Found {
		return p
	}
	p.Version = agentVersionPattern.FindString(input.Version)
	if len(p.Version) > 64 {
		p.Version = ""
	}
	p.Status = "unavailable"
	if p.Managed {
		if v := input.LatestVersion; len(v) <= 64 && agentVersionPattern.FindString(v) == v {
			p.LatestVersion = v
		}
		if p.Version != "" && p.Reason == "" {
			switch input.Status {
			case "ready", "update_available":
				if input.Available && input.Runnable {
					p.Status, p.Available = input.Status, true
					p.PiWebAccess = p.Engine == "pi-agent" && p.SupportsChat && input.PiWebAccess
				}
			case "needs_login", "update_required":
				p.Status = input.Status
			}
		}
	} else if input.Available || input.Runnable {
		p.Available, p.Status = true, "available"
	}
	p.Runnable = p.Available
	if p.Managed && p.Runnable && len(input.Permissions) <= 12 {
		defaults := 0
		for _, m := range input.Permissions {
			if !protocol.ValidProvider(m.Key) || !protocol.PublicLabel(m.Label) || !protocol.PublicLabel(m.LabelEN) || protocol.HasPermission(p.Permissions, m.Key) {
				p.Permissions = nil
				break
			}
			if m.Default {
				defaults++
			}
			p.Permissions = append(p.Permissions, m)
		}
		if defaults != 1 || len(p.Permissions) == 0 {
			p.Permissions = nil
		} else {
			p.InteractiveApproval = true
		}
	}
	if protocol.ValidThinkingLevel(input.DefaultThinking) {
		p.DefaultThinking = input.DefaultThinking
	}
	seen := map[string]bool{}
	multi := p.Engine == "pi-agent" || p.Engine == "opencode"
	qualified := false
	for _, model := range input.Models {
		if model.Engine != "" && model.Engine != p.Engine {
			continue
		}
		if model.ID == "" {
			model.ID, model.Name = model.Model, model.ModelLabel
			if multi {
				model.ID = model.Provider + "/" + model.Model
			}
		}
		if len(p.Models) >= protocol.MaxAgentModelCapabilities || !protocol.ValidAgentModelID(model.ID) {
			continue
		}
		if model.Provider != "" && (!protocol.ValidProvider(model.Provider) || multi && (!protocol.ValidAgentModelID(model.Model) || model.ID != model.Provider+"/"+model.Model) || !multi && model.Model != "" && model.Model != model.ID) {
			continue
		}
		key := model.ID
		if p.Engine == "codex" {
			key = firstConfigured(model.Provider, "openai") + "\x00" + model.ID
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		qualified = qualified || model.Provider != ""
		m := protocol.AgentModelCapability{ID: model.ID, Name: firstConfigured(model.Name, model.ModelLabel)}
		m.Provider, m.ProviderLabel, m.CustomProvider = model.Provider, model.ProviderLabel, model.CustomProvider
		m.Thinking, m.Speed = model.Thinking, model.Speed
		legacy := model.Engine == "" && !model.SupportsChat && !model.SupportsWorker
		m.SupportsChat = p.SupportsChat && (legacy || model.SupportsChat)
		m.SupportsWorker = p.Runnable && (legacy || model.SupportsWorker)
		m.ContextWindow = protocol.CleanContextWindow(model.ContextWindow)
		if len(m.Name) > 128 || m.Name == "" || strings.ContainsAny(m.Name, "/\\\x00\r\n\t") {
			m.Name = m.ID
		}
		if p.Engine == "codex" {
			m.SpeedLevels = model.SpeedLevels
		}
		if model.ThinkingLevels != nil {
			model.SupportedThinkingLevels = model.ThinkingLevels
		}
		for _, level := range model.SupportedThinkingLevels {
			m.SupportedThinkingLevels = protocol.AppendThinkingLevel(m.SupportedThinkingLevels, level)
			if len(m.SupportedThinkingLevels) == protocol.MaxThinkingLevels {
				break
			}
		}
		if slices.Contains(m.SupportedThinkingLevels, model.DefaultThinking) {
			m.DefaultThinking = model.DefaultThinking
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
	// Older multi-provider runners only understand a qualified model ID.
	// Never send them a bare model with a provider field they would ignore.
	if !multi || qualified {
		for i := range p.Models {
			p.Models[i].PopulateOption(p.Engine)
		}
	}
	return p
}

func probeJSON(probes []protocol.AgentProbeStatus) string {
	b, err := json.Marshal(probes)
	must(err)
	return string(b)
}

// Legacy nodes can advertise configured adapters without a full probe list.
// Preserve that execution capability in the same sanitized probe snapshot.
func legacyPersonalDetection(detected []string, reported map[string]bool) []string {
	for _, engine := range protocol.ExternalEngines() {
		if reported[engine] && !slices.Contains(detected, engine) {
			detected = append(detected, engine)
		}
	}
	return detected
}

func probeReadyEngines(probes []protocol.AgentProbeStatus) map[string]bool {
	next := map[string]bool{}
	for _, p := range probes {
		if p.Found && p.Available {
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
	exec(ctx, q, "UPDATE node_agents SET ready=COALESCE(enabled AND engine=ANY($3),false) WHERE user_id=$1 AND node_id=$2 AND ready IS DISTINCT FROM COALESCE(enabled AND engine=ANY($3),false)", user, node, pq.Array(ready))
}
