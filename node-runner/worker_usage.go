package main

import (
	"encoding/json"

	"github.com/antu58/paico/packages/protocol"
)

type usageCounts = protocol.TokenUsage

type workerUsage struct {
	model      string
	counts     *usageCounts
	cumulative bool
}

func (s *workerSummary) usageModel(raw json.RawMessage) {
	var model string
	if json.Unmarshal(raw, &model) == nil && protocol.ValidAgentModelID(model) && s.redactCredentials(model) == model {
		s.usage.model = model
	}
}

// Decode independently: unrecognized usage must never invalidate a CLI result.
func (u *workerUsage) read(engine string, raw json.RawMessage) {
	var v struct {
		Input                                                   *int64 `json:"input_tokens"`
		Output                                                  *int64 `json:"output_tokens"`
		Total                                                   *int64 `json:"total_tokens"`
		Read                                                    int64  `json:"cache_read_input_tokens"`
		Write                                                   int64  `json:"cache_creation_input_tokens"`
		InputTokens, OutputTokens, TotalTokens                  *int64
		PromptTokenCount, CandidatesTokenCount, TotalTokenCount *int64
		Scope                                                   string `json:"scope"`
		Cached                                                  int64  `json:"cached_input_tokens"`
		GeminiCached                                            int64  `json:"cached"`
		AgyCached                                               *int64 `json:"cache_read_tokens"`
		InputOther                                              *int64
		InputCacheRead, InputCacheCreation                      int64
		NativeInput                                             *int64 `json:"input"`
		NativeOutput                                            *int64 `json:"output"`
		CacheRead, CacheWrite, Reasoning                        int64
		Cache                                                   struct{ Read, Write int64 }
		Other                                                   *int64 `json:"input_other"`
		KimiRead                                                int64  `json:"input_cache_read"`
		KimiWrite                                               int64  `json:"input_cache_creation"`
	}
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return
	}
	switch engine {
	case "pi-agent":
		v.Input, v.Output, v.Read, v.Write = v.NativeInput, v.NativeOutput, v.CacheRead, v.CacheWrite
	case "opencode":
		v.Input, v.Output, v.Read, v.Write = v.NativeInput, v.NativeOutput, v.Cache.Read, v.Cache.Write
	case "kimi":
		if v.InputOther != nil {
			v.Other, v.KimiRead, v.KimiWrite = v.InputOther, v.InputCacheRead, v.InputCacheCreation
		}
		if v.Other != nil {
			v.Input, v.Output, v.Read, v.Write = v.Other, v.NativeOutput, v.KimiRead, v.KimiWrite
		}
	case "qwen":
		v.Cached = v.Read
	case "gemini":
		v.Cached = v.GeminiCached
	case "agy":
		if v.Input != nil {
			break
		}
		v.Input, v.Output, v.Total = v.InputTokens, v.OutputTokens, v.TotalTokens
		if v.Input == nil {
			v.Input, v.Output, v.Total = v.PromptTokenCount, v.CandidatesTokenCount, v.TotalTokenCount
		}
	}
	if v.Input == nil || *v.Input < 0 || *v.Input >= 1<<53 {
		return
	}
	input := *v.Input
	if engine == "claude" || engine == "pi-agent" || engine == "opencode" || engine == "kimi" && v.Other != nil {
		if v.Read < 0 || v.Write < 0 || v.Read >= 1<<53 || v.Write >= 1<<53 {
			return
		}
		input += v.Read + v.Write
		v.Cached = v.Read
	}
	var output int64
	switch {
	case (engine == "gemini" || engine == "agy" || engine == "qwen") && v.Total != nil:
		if *v.Total < input {
			return
		}
		output = *v.Total - input // includes thoughts, unlike candidate-only output
	case v.Output != nil:
		output = *v.Output
	default:
		return
	}
	// Agy excludes native cache reads from both input and total.
	if engine == "agy" && v.AgyCached != nil {
		v.Cached = *v.AgyCached
		input += v.Cached
	}
	if engine == "opencode" {
		if v.Reasoning < 0 || v.Reasoning >= 1<<53 || output < 0 {
			return
		}
		output += v.Reasoning
	}
	c := usageCounts{Input: input, Output: output, Cached: v.Cached}
	if !c.Valid() {
		return
	}
	if (engine == "pi-agent" || engine == "opencode" || engine == "kimi" && v.InputOther != nil) && u.counts != nil {
		c.Input += u.counts.Input
		c.Output += u.counts.Output
		c.Cached += u.counts.Cached
		if !c.Valid() {
			return
		}
	}
	u.counts = &c
	u.cumulative = engine == "codex" && v.Scope != "turn" || v.Scope == "session"
}

func (u workerUsage) baseline() *usageCounts {
	if u.cumulative {
		return u.counts
	}
	return nil
}

func (u workerUsage) snapshot(previous workerSession, index int) *protocol.WorkerUsage {
	if u.counts == nil {
		return nil
	}
	c := *u.counts
	if u.cumulative && previous.Ref != "" {
		// Codex exec resume can replay thread totals. No trusted baseline after
		// upgrading an older runner: skip rather than charge the previous launch.
		p := previous.Usage
		if p == nil {
			return nil
		}
		if c.Input >= p.Input && c.Output >= p.Output {
			c.Input -= p.Input
			c.Output -= p.Output
			c.Cached = min(c.Input, max(0, c.Cached-p.Cached))
		}
	}
	if c.Input+c.Output == 0 {
		return nil
	}
	return &protocol.WorkerUsage{Model: u.model, ResumeIndex: index, Input: c.Input, Cached: c.Cached, Output: c.Output, Seq: 1, Final: true}
}
