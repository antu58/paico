package protocol

import (
	"slices"
	"strings"
)

// Agy encodes a fixed suffix grammar in model names. Other adapters advertise
// effort IDs separately. An unknown suffix remains part of the exact model ID.
func AgyVariantLevels() []string {
	return []string{"low", "medium", "high", "xhigh", "max"}
}

func AgyOrchestrator(id string) bool {
	id = strings.ToLower(id)
	return id == "gemini-pro-orchestrator" || strings.HasPrefix(id, "gemini-pro-orchestrator-")
}

// AgyVariant identifies an effort-specific CLI model without changing the
// casing of the actual model ID. Orchestrators never encode an effort.
func AgyVariant(id string) (family, level string) {
	if !AgyOrchestrator(id) {
		for _, level := range AgyVariantLevels() {
			if strings.HasSuffix(strings.ToLower(id), "-"+level) {
				family = id[:len(id)-len(level)-1]
				if ValidAgentModelID(family) {
					return family, level
				}
			}
		}
	}
	return id, ""
}

// NormalizeAgyPreference adapts legacy IDs only against a matching family
// capability. An exact ID still advertised by an older runner wins. Explicit
// thinking is preserved for the caller's normal capability validation.
func NormalizeAgyPreference(p AgentProbeStatus, model, thinking string) (string, string) {
	if p.Engine != "agy" || !ValidAgentModelID(model) {
		return model, thinking
	}
	family, level := AgyVariant(model)
	if level == "" || slices.ContainsFunc(p.Models, func(m AgentModelCapability) bool { return m.ID == model }) {
		return model, thinking
	}
	for _, m := range p.Models {
		if m.ID == family && slices.Contains(m.SupportedThinkingLevels, level) {
			if thinking == "" {
				thinking = level
			}
			return family, thinking
		}
	}
	return model, thinking
}
