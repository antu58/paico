package protocol

import "testing"

func TestNormalizeAgyPreference(t *testing.T) {
	p := AgentProbeStatus{Engine: "agy", Models: []AgentModelCapability{
		{ID: "gemini-4-neon", SupportedThinkingLevels: []string{"low", "high"}},
		{ID: "gemini-pro-orchestrator-high"},
		{ID: "gpt-fixture", SupportedThinkingLevels: AgentThinkingLevels("agy")},
		{ID: "other", SupportedThinkingLevels: []string{"low", "high"}},
		{ID: "other-high", SupportedThinkingLevels: []string{"high"}},
	}}
	for _, tc := range []struct{ model, thinking, wantModel, wantThinking string }{
		{"gemini-4-neon-high", "", "gemini-4-neon", "high"},
		{"gemini-4-neon-HIGH", "high", "gemini-4-neon", "high"},
		{"gemini-4-neon-high", "low", "gemini-4-neon", "low"},
		{"gemini-4-neon-max", "", "gemini-4-neon-max", ""},
		{"absent-high", "", "absent-high", ""},
		{"gemini-pro-orchestrator-high", "", "gemini-pro-orchestrator-high", ""},
		{"gpt-fixture", "max", "gpt-fixture", "max"},
		{"other-high", "high", "other-high", "high"},
		// Validation must still see an explicitly invalid effort.
		{"gemini-4-neon-high", "max", "gemini-4-neon", "max"},
	} {
		if model, thinking := NormalizeAgyPreference(p, tc.model, tc.thinking); model != tc.wantModel || thinking != tc.wantThinking {
			t.Fatalf("%+v: got %s + %s", tc, model, thinking)
		}
	}
	p.Engine = "codex"
	if model, thinking := NormalizeAgyPreference(p, "gemini-4-neon-high", ""); model != "gemini-4-neon-high" || thinking != "" {
		t.Fatal("other engines must not be normalized", model, thinking)
	}
}
