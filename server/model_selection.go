package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// A live managed host resolves only public model metadata. Jobs still carry no
// provider credentials or caller-selected execution override.
func (a *app) managedResolution(ctx context.Context, p actor, node, kind string, override *protocol.ModelSelection) *protocol.ModelResolution {
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(p.UserID, node)]
	a.nodesMu.Unlock()
	if n == nil || !n.resolveModels || n.expiresAt.Load() <= time.Now().UnixNano() {
		return nil
	}
	var out protocol.ModelResolution
	code := n.askHost(ctx, protocol.Message{Type: protocol.ResolveModel, RequestID: id(), ConnectionID: n.generation, Payload: mustJSON(map[string]any{"kind": kind, "model": override})}, protocol.ModelResolved, 3*time.Second, &out)
	if code != "" || out.Engine != "" || !protocol.ValidProvider(out.Provider) || !protocol.ValidAgentModelID(out.Model) || !slices.Contains([]string{"bot", "device", "platform"}, out.Source) {
		return nil
	}
	out.Speed = protocol.ModelSpeed(out.Speed)
	if out.Speed != "standard" && out.Speed != "fast" {
		return nil
	}
	if override != nil && (out.Source != "bot" || out.Provider != override.Provider || out.Model != override.Model ||
		override.Thinking != "" && out.Thinking != override.Thinking || out.Speed != protocol.ModelSpeed(override.Speed)) {
		return nil
	}
	if !protocol.PublicLabel(out.ProviderLabel) {
		out.ProviderLabel = out.Provider
	}
	if !protocol.PublicLabel(out.ModelLabel) {
		out.ModelLabel = out.Model
	}
	return &out
}

func parseSelection(raw json.RawMessage, managed bool) *protocol.ModelSelection {
	if string(raw) == "null" {
		return nil
	}
	var c protocol.ModelSelection
	var fields input
	const invalid = "invalid model selection"
	require(json.Unmarshal(raw, &fields) == nil && json.Unmarshal(raw, &c) == nil, 400, invalid)
	for k, v := range fields {
		require((k == "engine" && !managed || k == "provider" || k == "model" || k == "thinking" || k == "reasoning" || k == "speed" || k == "permission" && !managed) && string(v) != "null", 400, invalid)
	}
	require((managed || validAgentKind(c.Engine)) && protocol.ValidProvider(c.Provider) && protocol.ValidAgentModelID(c.Model), 400, invalid)
	if v, ok := fields["reasoning"]; ok {
		var level string
		require(json.Unmarshal(v, &level) == nil && (fields["thinking"] == nil || c.Thinking == level), 400, invalid)
		c.Thinking = level
	}
	require(fields["permission"] == nil || c.Permission != "", 400, invalid)
	validateThinking(c.Thinking)
	c.Speed = protocol.ModelSpeed(c.Speed)
	require(c.Speed == "standard" || c.Speed == "fast", 400, invalid)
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
				option := m.ModelOption
				if m.SupportsWorker && !h.ManagedModels && h.DeviceType != "cloud" {
					option.Permissions = p.Permissions
				}
				out = append(out, option)
			}
		}
	}
	return out
}

// "off" and "standard" are neutral display values, not invented CLI flags.
func (h hostFacts) nativeModel(c *protocol.ModelSelection) {
	if c == nil || h.ManagedModels {
		return
	}
	for _, p := range h.Probes {
		if p.Engine != c.Engine {
			continue
		}
		for _, m := range p.Models {
			if m.Provider == c.Provider && m.Model == c.Model {
				if len(m.ThinkingLevels) == 0 && c.Thinking == "off" {
					c.Thinking = ""
				}
				c.Speed = protocol.ModelSpeed(c.Speed)
				return
			}
		}
	}
}

func (h hostFacts) supports(c protocol.ModelSelection, chat bool) bool {
	for _, m := range h.catalog() {
		if m.Engine == c.Engine && m.Provider == c.Provider && m.Model == c.Model && (chat && m.SupportsChat || !chat && m.SupportsWorker) &&
			(c.Thinking == "" || slices.Contains(m.ThinkingLevels, c.Thinking)) && m.SupportsSpeed(c.Speed) && (c.Permission == "" || !chat && protocol.HasPermission(m.Permissions, c.Permission)) {
			return true
		}
	}
	return false
}

// Resolve only within the selected engine and account. A new model gets its
// own advertised effort, never an alias or a fallback to another model.
func (h hostFacts) workerSelection(c protocol.ModelSelection) (*protocol.ModelSelection, string) {
	base := h.DefaultWorkerModel
	if base != nil && base.Engine != c.Engine && base.Permission != "" {
		return nil, "permission_unavailable"
	}
	if base == nil || base.Engine != c.Engine {
		base = nil
		for _, probe := range h.Probes {
			if probe.Engine == c.Engine {
				h.Probes = []protocol.AgentProbeStatus{probe}
				base = h.resolveDefault(nil, false)
				break
			}
		}
	}
	if base == nil {
		return nil, "model_unavailable"
	}
	c.Provider = firstConfigured(c.Provider, base.Provider)
	c.Model = firstConfigured(c.Model, base.Model)
	c.Permission = base.Permission
	m := h.modelOption(c)
	if !m.SupportsWorker {
		return nil, "model_unavailable"
	}
	if c.Thinking != "" && (c.Engine == "gemini" || !slices.Contains(m.ThinkingLevels, c.Thinking)) {
		return nil, "thinking_unsupported"
	}
	if c.Provider == base.Provider && c.Model == base.Model {
		c.Speed = base.Speed
		c.Thinking = firstConfigured(c.Thinking, base.Thinking)
	} else {
		c.Thinking = firstConfigured(c.Thinking, m.Thinking)
	}
	h.nativeModel(&c)
	return &c, ""
}

// Keep a valid explicit model. Otherwise prefer the configured agent and its
// advertised default; never derive provider IDs from unqualified CLI names.
func (h hostFacts) resolveDefault(old *protocol.ModelSelection, chat bool) *protocol.ModelSelection {
	var best *protocol.ModelSelection
	score := -1
	for _, p := range h.Probes {
		if !p.Found || !p.Available || !p.Runnable || chat && !p.SupportsChat {
			continue
		}
		idx := slices.IndexFunc(h.Agents, func(a hostAgent) bool { return a.Engine == p.Engine && a.Enabled && a.Ready && a.Authorized })
		if idx < 0 {
			continue
		}
		a := h.Agents[idx]
		for _, m := range p.Models {
			if m.Provider == "" || m.Model == "" || chat && !m.SupportsChat || !chat && !m.SupportsWorker {
				continue
			}
			rank := 0
			if p.Engine == h.DefaultWorkerEngine {
				rank += 4
			}
			if m.IsDefault || m.ID == p.DefaultModel {
				rank++
			}
			if a.Model == m.ID {
				rank += 2
			}
			thinking, speed := a.Thinking, ""
			if old != nil && old.Engine == p.Engine && old.Model == m.Model && old.Provider == m.Provider {
				if !m.SupportsSpeed(old.Speed) || old.Thinking != "" && !slices.Contains(m.ThinkingLevels, old.Thinking) {
					return old
				}
				rank = 8
				speed = old.Speed
				thinking = old.Thinking
			}
			if rank <= score {
				continue
			}
			score = rank
			best = &protocol.ModelSelection{Engine: p.Engine, Provider: m.Provider, Model: m.Model,
				Thinking: protocol.SuggestedLevel(m.ThinkingLevels, "", thinking, m.DefaultThinking, p.DefaultThinking, "medium"),
				Speed:    protocol.ModelSpeed(speed)}
		}
	}
	if old != nil && (old.Provider != "" || old.Permission != "") {
		// A missing account or permission is not consent to switch routes.
		if score != 8 {
			return old
		}
		best.Permission = old.Permission
	}
	return best
}

func (a *app) reconcileDefaults(ctx context.Context, t *sql.Tx, p actor, h *hostSnapshot) {
	if h == nil || !h.Owned || h.DeviceType == "cloud" || h.Protocol != protocol.HostProtocol {
		return
	}
	chat := h.resolveDefault(h.DefaultChatModel, true)
	worker := h.resolveDefault(h.DefaultWorkerModel, false)
	engine := h.DefaultWorkerEngine
	if worker != nil && h.supports(*worker, false) {
		engine = worker.Engine
	} else if h.DefaultWorkerModel != nil {
		engine = ""
	}
	if engine == h.DefaultWorkerEngine && sameModel(chat, h.DefaultChatModel) && sameModel(worker, h.DefaultWorkerModel) {
		return
	}
	h.DefaultChatModel, h.DefaultWorkerModel, h.DefaultWorkerEngine = chat, worker, engine
	exec(ctx, t, `UPDATE agent_nodes SET default_chat_model=nullif($3::jsonb,'null'),default_worker_model=nullif($4::jsonb,'null'),default_worker_engine=nullif($5,'') WHERE user_id=$1 AND id=$2`, p.UserID, h.NodeID, string(mustJSON(publicModel(chat))), string(mustJSON(publicModel(worker))), engine)
}

func sameModel(x, y *protocol.ModelSelection) bool { return x == y || x != nil && y != nil && *x == *y }

func (h hostFacts) modelOption(c protocol.ModelSelection) protocol.ModelOption {
	for _, p := range h.Probes {
		if p.Engine != c.Engine {
			continue
		}
		for _, m := range p.Models {
			if m.Matches(c.Provider, c.Model, "", "") {
				return m.ModelOption
			}
		}
	}
	return protocol.ModelOption{}
}

// The wire format makes non-configurable dimensions explicit without passing
// unsupported flags to a native CLI.
// Only resolved models carry inheritance. Keep these display fields out of saved selections.
func (h hostFacts) effectiveModel(c *protocol.ModelSelection, source string) any {
	if c == nil {
		return nil
	}
	m := h.modelOption(*c)
	return effectiveModel(protocol.ModelResolution{ModelSelection: *c, Source: source, ProviderLabel: m.ProviderLabel, ModelLabel: m.ModelLabel})
}
func effectiveModel(resolved protocol.ModelResolution) any {
	v, source := resolved.ModelSelection, resolved.Source
	if v.Provider == "" || v.Model == "" {
		return nil
	}
	v.Thinking = firstConfigured(v.Thinking, "off")
	v.Speed = protocol.ModelSpeed(v.Speed)
	if source == "host_default" {
		source = "device"
	} else if source == "bot" {
		source = ""
	}
	return struct {
		protocol.ModelSelection
		ProviderLabel string `json:"provider_label"`
		ModelLabel    string `json:"model_label"`
		Reasoning     string `json:"reasoning"`
		Effort        string `json:"reasoning_effort"`
		Inherited     bool   `json:"inherited"`
		Source        string `json:"inherited_from,omitempty"`
	}{v, firstConfigured(resolved.ProviderLabel, v.Provider), firstConfigured(resolved.ModelLabel, v.Model), v.Thinking, v.Thinking, source != "", source}
}

func publicModel(c *protocol.ModelSelection) any {
	if c == nil {
		return nil
	}
	v := *c
	v.Thinking = firstConfigured(v.Thinking, "off")
	v.Speed = protocol.ModelSpeed(v.Speed)
	return struct {
		protocol.ModelSelection
		Reasoning string `json:"reasoning"`
	}{v, v.Thinking}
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
		if k == "default_worker_model" && c != nil && h.DefaultWorkerModel != nil && h.DefaultWorkerModel.Permission != "" && c.Permission == "" {
			if c.Engine != h.DefaultWorkerModel.Engine {
				panic(hostError{"HOST_MODEL_UNAVAILABLE", node, false})
			}
			c.Permission = h.DefaultWorkerModel.Permission
		}
		h.nativeModel(c)
		if c != nil && !h.supports(*c, k == "default_chat_model") {
			panic(hostError{"HOST_MODEL_UNAVAILABLE", node, false})
		}
		var value any
		if c != nil {
			value = string(mustJSON(publicModel(c)))
		}
		if k == "default_chat_model" {
			exec(ctx, t, "UPDATE agent_nodes SET default_chat_model=$3 WHERE user_id=$1 AND id=$2", p.UserID, node, value)
		} else {
			exec(ctx, t, "UPDATE agent_nodes SET default_worker_model=$3,default_worker_engine=$3::jsonb->>'engine' WHERE user_id=$1 AND id=$2", p.UserID, node, value)
		}
	}
}
