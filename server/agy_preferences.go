package main

import (
	"context"
	"encoding/json"

	"github.com/antu58/paico/packages/protocol"
)

// Normalize only preference fields, not arbitrary user content or historical
// worker results. The probe must actually advertise the corresponding family.
func normalizePreferenceRow(row map[string]json.RawMessage, p protocol.AgentProbeStatus, prefix string) {
	var engine, model, thinking string
	_ = json.Unmarshal(row[prefix+"engine"], &engine)
	if engine != "agy" {
		return
	}
	_ = json.Unmarshal(row[prefix+"model"], &model)
	_ = json.Unmarshal(row[prefix+"thinking"], &thinking)
	m, t := protocol.NormalizeAgyPreference(p, model, thinking)
	if m != model || t != thinking {
		row[prefix+"model"], row[prefix+"thinking"] = mustJSON(m), mustJSON(t)
	}
}

func (a *app) chatPreferenceRow(raw json.RawMessage) json.RawMessage {
	if a.userManaged() {
		return raw
	}
	p := a.cloudAgentSnapshot().probes["agy"]
	if len(p.Models) == 0 {
		return raw
	}
	return cleanTelemetryRow(raw, func(row map[string]json.RawMessage) { normalizePreferenceRow(row, p, "chat_") })
}

func (a *app) chatPreferenceRows(raw json.RawMessage) json.RawMessage {
	if a.userManaged() {
		return raw
	}
	p := a.cloudAgentSnapshot().probes["agy"]
	if len(p.Models) == 0 {
		return raw
	}
	return cleanTelemetryRows(raw, func(row map[string]json.RawMessage) { normalizePreferenceRow(row, p, "chat_") })
}

func normalizeNodePreference(ctx context.Context, q querier, user, node, engine, model, thinking string) (string, string) {
	if engine != "agy" {
		return model, thinking
	}
	p, _, _ := agentProbeFor(ctx, q, user, node, engine)
	return protocol.NormalizeAgyPreference(p, model, thinking)
}
