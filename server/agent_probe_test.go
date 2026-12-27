package main

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestNodeProbeReadiness(t *testing.T) {
	p, ok := nodeAgentProbes(nil, []string{"agy", "zcode", "codex"}, map[string]bool{"agy": true})
	if !ok || !p[0].Runnable || p[1].Runnable || p[1].Reason != "" || !p[2].Runnable || p[1].Status != "unavailable" {
		t.Fatalf("legacy compatibility: %+v", p)
	}
	input := []protocol.AgentProbeStatus{{Engine: "agy", Found: true, Reason: "private configuration"}}
	p, ok = nodeAgentProbes(&input, []string{"agy"}, map[string]bool{"agy": true})
	if !ok || p[0].Runnable || p[0].Reason == input[0].Reason {
		t.Fatalf("authoritative sanitized probe: %+v", p)
	}
	invalid := []protocol.AgentProbeStatus{{Engine: "agy", Runnable: true}}
	if _, ok = nodeAgentProbes(&invalid, nil, nil); ok {
		t.Fatal("accepted runnable but not found")
	}
	input = []protocol.AgentProbeStatus{{Engine: "agy", Found: true, Available: true, Status: "available", Version: "1.2.3", DefaultModel: "gemini-test", DefaultThinking: "max", Models: []protocol.AgentModelCapability{{ID: "gemini-test", Name: "Gemini", IsDefault: true, SupportedThinkingLevels: []string{"low", "max"}, DefaultThinking: "max"}, {ID: "/private/bin/model", Name: "private"}}}}
	p, ok = nodeAgentProbes(&input, nil, nil)
	if !ok || !p[0].Available || !p[0].Runnable || p[0].Status != "available" || p[0].Version != "1.2.3" || p[0].DefaultThinking != "max" || p[0].DefaultModel != "gemini-test" || len(p[0].Models) != 1 || !p[0].Models[0].IsDefault {
		t.Fatalf("lost capabilities: %+v", p)
	}
	b, _ := json.Marshal(p)
	if strings.Contains(string(b), "private") || strings.Contains(string(b), `"path"`) {
		t.Fatal("private path exposed")
	}
}

func TestNodeModelCapabilities(t *testing.T) {
	levels := []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent", "future-2"}
	raw := protocol.AgentProbeStatus{Engine: "codex", Managed: true, SupportsChat: true, Found: true,
		Version: "0.180.0", Status: "ready", Available: true, Runnable: true}
	raw.Models = []protocol.AgentModelCapability{
		{ID: "same", ModelOption: protocol.ModelOption{Engine: "codex", Provider: "one", Model: "same", SupportsChat: true,
			ThinkingLevels: append(slices.Clone(levels), "high", "--help", "high\n", "UPPER", "a b", strings.Repeat("a", 33), "一")}},
		{ID: "same", ModelOption: protocol.ModelOption{Engine: "codex", Provider: "two", Model: "same", SupportsWorker: true, ThinkingLevels: []string{"low"}}},
		{ID: "disabled", ModelOption: protocol.ModelOption{Engine: "codex", Provider: "two", Model: "disabled"}},
	}
	for _, p := range []protocol.AgentProbeStatus{cleanAgentProbe(raw), cleanAgentProbe(cleanAgentProbe(raw))} {
		if len(p.Models) != 3 || !slices.Equal(p.Models[0].ThinkingLevels, levels) {
			t.Fatalf("per-model catalog changed: %+v", p.Models)
		}
		h := hostFacts{Probes: []protocol.AgentProbeStatus{p}, Agents: []hostAgent{{Engine: "codex", Enabled: true, Ready: true, Authorized: true}}}
		choice := protocol.ModelSelection{Engine: "codex", Provider: "one", Model: "same"}
		for _, level := range levels {
			choice.Thinking = level
			if !h.supports(choice, true) || h.supports(choice, false) {
				t.Errorf("wrong use for %q", level)
			}
		}
		choice.Provider = "two"
		if h.supports(choice, false) || h.supports(choice, true) {
			t.Error("cross-provider capability")
		}
		choice.Thinking = "low"
		if !h.supports(choice, false) || h.supports(choice, true) {
			t.Error("wrong worker capabilities")
		}
		choice.Model, choice.Thinking = "disabled", ""
		if h.supports(choice, false) || h.supports(choice, true) {
			t.Error("disabled purposes resurrected")
		}
	}
	for i := 0; i < 40; i++ {
		raw.Models[0].ThinkingLevels = append(raw.Models[0].ThinkingLevels, fmt.Sprintf("v%d", i))
	}
	if n := len(cleanAgentProbe(raw).Models[0].ThinkingLevels); n != 32 {
		t.Errorf("expected 32 distinct safe IDs, got %d", n)
	}
}
