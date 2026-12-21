package main

import (
	"encoding/json"

	"github.com/antu58/paico/packages/protocol"
)

type usageCounts struct {
	Input  int64 `json:"input_tokens"`
	Output int64 `json:"output_tokens"`
}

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
	}
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil {
		return
	}
	if engine == "agy" && v.Input == nil {
		v.Input, v.Output, v.Total = v.InputTokens, v.OutputTokens, v.TotalTokens
		if v.Input == nil {
			v.Input, v.Output, v.Total = v.PromptTokenCount, v.CandidatesTokenCount, v.TotalTokenCount
		}
	}
	if v.Input == nil || *v.Input < 0 || *v.Input >= 1<<53 {
		return
	}
	input := *v.Input
	if engine == "claude" {
		if v.Read < 0 || v.Write < 0 || v.Read >= 1<<53 || v.Write >= 1<<53 {
			return
		}
		input += v.Read + v.Write
	}
	var output int64
	switch {
	case (engine == "gemini" || engine == "agy") && v.Total != nil:
		if *v.Total < input {
			return
		}
		output = *v.Total - input // includes thoughts, unlike candidate-only output
	case v.Output != nil:
		output = *v.Output
	default:
		return
	}
	if output < 0 || output >= 1<<53 || input+output == 0 || input+output >= 1<<53 {
		return
	}
	u.counts = &usageCounts{input, output}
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
		}
	}
	if c.Input+c.Output == 0 {
		return nil
	}
	return &protocol.WorkerUsage{Model: u.model, ResumeIndex: index, Input: c.Input, Output: c.Output, Seq: 1, Final: true}
}
