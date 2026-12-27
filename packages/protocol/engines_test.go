package protocol

import (
	"slices"
	"strings"
	"testing"
)

func TestExternalEngineCapabilities(t *testing.T) {
	ids := ExternalEngines()
	if !slices.Equal(ids, []string{"codex", "claude", "agy", "zcode", "gemini", "copilot", "cursor", "kimi", "pi-agent", "opencode", "qwen"}) {
		t.Fatal(ids)
	}
	if !ValidAgentModelID("kimi-code/kimi-for-coding") || ValidAgentModelID("--force") {
		t.Fatal("invalid engine/model boundary")
	}
}

func TestDeclaredThinking(t *testing.T) {
	m := ModelOption{Engine: "codex", Provider: "custom", Model: "model", CustomProvider: true,
		Thinking: "max", ThinkingLevels: []string{"low", "persistent", "future-2", "--unsafe", "a b"}}
	for _, level := range []string{"", "low", "persistent", "future-2", "max", "unknown", "--unsafe", "a b"} {
		got := m.Accepts(ModelRegistration{ModelSelection: ModelSelection{
			Engine: m.Engine, Provider: m.Provider, Model: m.Model, Thinking: level,
		}})
		if got != slices.Contains([]string{"", "low", "persistent", "future-2"}, level) {
			t.Errorf("effort %q accepted=%v", level, got)
		}
	}
}

func TestThinkingLevelBoundary(t *testing.T) {
	for _, level := range []string{"", "--help", "UPPER", "a b", "a\n", "ab/c", "ñ", "1", "a;id", strings.Repeat("a", 33)} {
		if ValidThinkingLevel(level) {
			t.Errorf("accepted unsafe effort %q", level)
		}
	}
	for _, level := range []string{"a", "future_7", "v8-slow", strings.Repeat("a", 32)} {
		if !ValidThinkingLevel(level) {
			t.Errorf("rejected valid effort %q", level)
		}
	}
}
