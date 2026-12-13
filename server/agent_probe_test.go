package main

import (
	"encoding/json"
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
