package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

func parseSelection(raw json.RawMessage, managed bool) *protocol.ModelSelection {
	if string(raw) == "null" {
		return nil
	}
	var c protocol.ModelSelection
	var fields input
	const invalid = "invalid model selection"
	require(json.Unmarshal(raw, &fields) == nil && json.Unmarshal(raw, &c) == nil, 400, invalid)
	for k, v := range fields {
		require((k == "engine" && !managed || k == "provider" || k == "model" || k == "thinking" || k == "speed") && string(v) != "null", 400, invalid)
	}
	require((managed || validAgentKind(c.Engine)) && protocol.ValidAgentModelID(c.Provider) && !strings.Contains(c.Provider, "/") && protocol.ValidAgentModelID(c.Model), 400, invalid)
	validateThinking(c.Thinking)
	require(c.Speed == "" || len(c.Speed) <= 32 && protocol.ValidAgentModelID(c.Speed), 400, invalid)
	return &c
}

// Both the projection and writes use the enabled, authenticated host snapshot.
func (h hostFacts) catalog() []protocol.ModelOption {
	out := []protocol.ModelOption{}
	for _, p := range h.Probes {
		if !p.Found || !p.Available || !p.Runnable || !slices.ContainsFunc(h.Agents, func(a hostAgent) bool { return a.Engine == p.Engine && a.Enabled && a.Ready && a.Authorized }) {
			continue
		}
		for _, m := range p.Models {
			if m.Provider != "" && m.Model != "" {
				out = append(out, m.ModelOption)
			}
		}
	}
	return out
}

func (h hostFacts) supports(c protocol.ModelSelection, chat bool) bool {
	for _, m := range h.catalog() {
		if m.Engine == c.Engine && m.Provider == c.Provider && m.Model == c.Model && (chat && m.SupportsChat || !chat && m.SupportsWorker) &&
			(c.Thinking == "" || slices.Contains(m.ThinkingLevels, c.Thinking)) && (c.Speed == "" || slices.Contains(m.SpeedLevels, c.Speed)) {
			return true
		}
	}
	return false
}

func (a *app) updateModels(ctx context.Context, t *sql.Tx, p actor, node string, i input) {
	require(a.owner(ctx, t, p), 403, "owner required")
	require(i["default_worker_engine"] == nil, 400, "duplicate execution default")
	h := a.hosts(ctx, t, p)[node]
	require(h != nil && h.Online, 409, "host offline")
	require(h.DeviceType == "desktop" || h.DeviceType == "server", 409, "use managed model directory")
	for _, k := range []string{"default_chat_model", "default_worker_model"} {
		raw := i[k]
		if raw == nil {
			continue
		}
		c := parseSelection(raw, false)
		if c != nil && !h.supports(*c, k == "default_chat_model") {
			panic(hostError{"HOST_MODEL_UNAVAILABLE", node, false})
		}
		var value any
		if c != nil {
			value = string(mustJSON(c))
		}
		if k == "default_chat_model" {
			exec(ctx, t, "UPDATE agent_nodes SET default_chat_model=$3 WHERE user_id=$1 AND id=$2", p.UserID, node, value)
		} else {
			exec(ctx, t, "UPDATE agent_nodes SET default_worker_model=$3,default_worker_engine=$3::jsonb->>'engine' WHERE user_id=$1 AND id=$2", p.UserID, node, value)
		}
	}
}
