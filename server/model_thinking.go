package main

import "slices"

type thinkingResolution struct {
	State string `json:"state"`
	Value string `json:"value,omitempty"`
}

type modelThinking struct {
	Chat thinkingResolution `json:"chat_thinking"`
	Exec thinkingResolution `json:"exec_thinking"`
}

// API Key workers use Core's validated directory. Pi chat and OAuth workers
// instead report the choice made by the Runtime's own resolver.
func (m modelOption) workerThinking() string {
	if len(m.Thinking) == 0 {
		return "off"
	}
	return m.Thinking[0]
}

func (m modelOption) omitted(value *string) thinkingResolution {
	switch {
	case len(m.Thinking) == 0:
		return thinkingResolution{State: "unsupported"}
	case value == nil:
		return thinkingResolution{State: "unknown"}
	case *value == "":
		return thinkingResolution{State: "provider_default"}
	case slices.Contains(m.Thinking, *value):
		return thinkingResolution{"auto", *value}
	default:
		return thinkingResolution{State: "unknown"}
	}
}

func (c cliCatalog) googleModels() []modelOption {
	models := make([]modelOption, 0, len(c.Google.Models))
	for _, row := range c.Google.Models {
		m := modelOption{ID: row.ID, Thinking: row.SupportedThinkingLevels}
		v := c.Omitted[row.ID]
		m.modelThinking = &modelThinking{m.omitted(v.Chat), m.omitted(v.Exec)}
		models = append(models, m)
	}
	return models
}
