package protocol

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestModelContextWindow(t *testing.T) {
	for _, n := range []int{-1, 0, 4095, 4096, 16384, 1000000, 1 << 30} {
		var opt ModelOption
		b, _ := json.Marshal(map[string]int{"context_window": n})
		if err := json.Unmarshal(b, &opt); err != nil {
			t.Fatal(err)
		}
		want := n
		if n < 4096 || n == 1<<30 {
			want = 0
		}
		opt.ContextWindow = CleanContextWindow(opt.ContextWindow)
		wire, _ := json.Marshal(opt)
		if opt.ContextWindow != want || strings.Contains(string(wire), "context_window") != (want > 0) {
			t.Errorf("window %d: %s", n, wire)
		}
	}
}

func TestModelChannel(t *testing.T) {
	for _, engine := range []string{"codex", "pi-agent", "opencode"} {
		id := "same"
		if engine != "codex" {
			id = "channel-7/same"
		}
		p := AgentProbeStatus{Engine: engine, Models: []AgentModelCapability{{ID: id, Name: "Sol", ModelOption: ModelOption{Provider: "channel-7", ProviderLabel: "飞天橙子"}}}}
		p.PopulateModels()
		p.PopulateModels()
		m := p.Models[0]
		if !m.Matches("channel-7", "same", "", "") || m.ProviderLabel != "飞天橙子" || m.ModelLabel != "Sol" || m.Engine != engine {
			t.Errorf("channel lost: %+v", m)
		}
	}
}
