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
func (n *nodeConn) managedResolution(ctx context.Context, kind string, override *protocol.ModelSelection) *protocol.ModelResolution {
	if n == nil || n.host == nil || !n.resolveModels || n.expiresAt.Load() <= time.Now().UnixNano() {
		return nil
	}
	var out protocol.ModelResolution
	code := n.askHost(ctx, protocol.Message{Type: protocol.ResolveModel, RequestID: id(), ConnectionID: n.generation, Payload: mustJSON(map[string]any{"kind": kind, "model": override})}, protocol.ModelResolved, 3*time.Second, &out)
	if code != "" || out.Engine != "" || out.Permission != "" || !protocol.ValidProvider(out.Provider) || !protocol.ValidAgentModelID(out.Model) || out.Thinking != "" && !protocol.ValidThinkingLevel(out.Thinking) || !slices.Contains([]string{"bot", "device", "platform"}, out.Source) {
		return nil
	}
	if !approvalHash.MatchString(out.SelectionRevision) || kind == "worker" && out.Source == "bot" {
		return nil
	}
	if kind == "chat" && override == nil && out.Source != "platform" {
		return nil
	}
	out.Speed = protocol.ModelSpeed(out.Speed)
	if out.Speed != "standard" && out.Speed != "fast" {
		return nil
	}
	if kind == "worker" && override != nil {
		if !override.ThinkingOnly() || out.Thinking != override.Thinking {
			return nil
		}
	} else if override != nil && (out.Source != "bot" || out.Provider != override.Provider || out.Model != override.Model ||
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

func (h hostFacts) enabledAgent(p protocol.AgentProbeStatus) *hostAgent {
	if !p.Found || !p.Available || !p.Runnable {
		return nil
	}
	for i := range h.Agents {
		a := &h.Agents[i]
		if a.Engine == p.Engine && a.Enabled && a.Ready && a.Authorized {
			return a
		}
	}
	return nil
}

// Both the projection and writes use the enabled, authenticated host snapshot.
func (h hostFacts) catalog() []protocol.ModelOption {
	out := []protocol.ModelOption{}
	for _, p := range h.Probes {
		if h.enabledAgent(p) == nil {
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
	for _, p := range h.Probes {
		if p.Engine != c.Engine || h.enabledAgent(p) == nil {
			continue
		}
		if c.Permission != "" && (chat || h.ManagedModels || h.DeviceType == "cloud" || !protocol.HasPermission(p.Permissions, c.Permission)) {
			return false
		}
		for _, m := range p.Models {
			if m.Provider == c.Provider && m.Model == c.Model && m.Engine == c.Engine {
				return (chat && m.SupportsChat || !chat && m.SupportsWorker) && m.SupportsThinking(c.Thinking) && m.SupportsSpeed(c.Speed)
			}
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
		h.DefaultWorkerEngine = c.Engine
		h.WorkerSelectionRequired = false
		base = h.resolveDefault(nil, false)
	}
	if base != nil {
		c.Permission = base.Permission
		c.Provider = firstConfigured(c.Provider, base.Provider)
		if c.Provider == base.Provider {
			c.Model = firstConfigured(c.Model, base.Model)
		}
	}
	if c.Provider == "" || c.Model == "" {
		return nil, "model_unavailable"
	}
	m := h.modelOption(c)
	if !m.SupportsWorker {
		return nil, "model_unavailable"
	}
	if !m.SupportsThinking(c.Thinking) {
		return nil, "thinking_unsupported"
	}
	if base != nil && c.Provider == base.Provider && c.Model == base.Model {
		c.Speed = base.Speed
		c.Thinking = firstConfigured(c.Thinking, base.Thinking)
	} else {
		c.Thinking = firstConfigured(c.Thinking, m.Thinking)
	}
	h.nativeModel(&c)
	return &c, ""
}

// A catalog refresh may fill a first choice, never replace one. An engine
// binding still counts as a choice even on runners predating provider IDs.
func (h hostFacts) resolveDefault(old *protocol.ModelSelection, chat bool) *protocol.ModelSelection {
	if old != nil {
		c := *old
		if c.Speed != "" {
			c.Speed = protocol.ModelSpeed(c.Speed)
		}
		return &c
	}
	if !chat && h.WorkerSelectionRequired {
		return nil
	}
	var choice *protocol.ModelSelection
	for _, p := range h.Probes {
		if chat && !p.SupportsChat {
			continue
		}
		if !chat && h.DefaultWorkerEngine != "" && h.DefaultWorkerEngine != p.Engine {
			continue
		}
		agent := h.enabledAgent(p)
		if agent == nil {
			continue
		}
		model, thinking := protocol.NormalizeAgyPreference(p, agent.Model, agent.Thinking)
		var candidate *protocol.AgentModelCapability
		matches := 0
		for i := range p.Models {
			m := &p.Models[i]
			if m.Provider == "" || m.Model == "" || chat && !m.SupportsChat || !chat && !m.SupportsWorker {
				continue
			}
			if model != "" && model != m.ID {
				continue
			}
			matches++
			if candidate != nil {
				if m.Provider != candidate.Provider || m.IsDefault && candidate.IsDefault {
					return nil
				}
				if !m.IsDefault {
					continue
				}
			}
			candidate = m
		}
		if candidate == nil {
			// A second, enabled legacy engine is also a candidate for execution.
			if !chat && h.DefaultWorkerEngine == "" && len(p.Models) == 0 {
				return nil
			}
			continue
		}
		if choice != nil || matches > 1 && !candidate.IsDefault || !candidate.SupportsThinking(thinking) {
			return nil
		}
		choice = &protocol.ModelSelection{Engine: p.Engine, Provider: candidate.Provider, Model: candidate.Model,
			Thinking: protocol.SuggestedLevel(candidate.ThinkingLevels, "", thinking, candidate.DefaultThinking, "medium"), Speed: "standard"}
	}
	return choice
}

func (a *app) reconcileDefaults(ctx context.Context, t *sql.Tx, p actor, h *hostSnapshot) {
	if h == nil || !h.Owned || h.DeviceType == "cloud" || h.Protocol != protocol.HostProtocol {
		return
	}
	chat := h.resolveDefault(h.DefaultChatModel, true)
	worker := h.resolveDefault(h.DefaultWorkerModel, false)
	engine := h.DefaultWorkerEngine
	if worker != nil {
		engine = worker.Engine
	}
	if engine == h.DefaultWorkerEngine && sameModel(chat, h.DefaultChatModel) && sameModel(worker, h.DefaultWorkerModel) {
		return
	}
	h.DefaultChatModel, h.DefaultWorkerModel, h.DefaultWorkerEngine = chat, worker, engine
	exec(ctx, t, `UPDATE agent_nodes SET default_chat_model=nullif($3::jsonb,'null'),default_worker_model=nullif($4::jsonb,'null'),default_worker_engine=nullif($5,'') WHERE user_id=$1 AND id=$2`, p.UserID, h.NodeID, string(mustJSON(chat)), string(mustJSON(worker)), engine)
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
	h := a.hosts(ctx, t, p, node)[node]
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
			if k == "default_worker_model" && c.Thinking == "" {
				m := h.modelOption(*c)
				c.Thinking = protocol.SuggestedLevel(m.ThinkingLevels, "", m.Thinking)
			}
			value = string(mustJSON(c))
		}
		if k == "default_chat_model" {
			exec(ctx, t, "UPDATE agent_nodes SET default_chat_model=$3 WHERE user_id=$1 AND id=$2", p.UserID, node, value)
		} else {
			exec(ctx, t, "UPDATE agent_nodes SET default_worker_model=$3,default_worker_engine=$3::jsonb->>'engine',worker_selection_required=($3::jsonb IS NULL) WHERE user_id=$1 AND id=$2", p.UserID, node, value)
		}
	}
}
