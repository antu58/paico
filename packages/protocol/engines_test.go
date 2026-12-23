package protocol

import (
	"slices"
	"testing"
)

func TestExternalEngineCapabilities(t *testing.T) {
	ids := ExternalEngines()
	if !slices.Equal(ids, []string{"codex", "claude", "agy", "zcode", "gemini", "copilot", "cursor", "kimi", "pi-agent", "opencode", "qwen"}) {
		t.Fatal(ids)
	}
	for _, id := range ids {
		levels := AgentThinkingLevels(id)
		if levels == nil || len(levels) == 0 != slices.Contains([]string{"copilot", "cursor", "kimi", "pi-agent", "opencode", "qwen"}, id) {
			t.Fatalf("unexpected capabilities %s: %v", id, levels)
		}
	}
	if AgentThinkingLevels("agent") != nil || !ValidAgentModelID("kimi-code/kimi-for-coding") || ValidAgentModelID("--force") {
		t.Fatal("invalid engine/model boundary")
	}
}
