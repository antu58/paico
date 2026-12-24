package main

import (
	"cmp"
	"slices"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Inputs are Core facts, never a client-supplied projection. Online includes
// ticket validity; probes and runtime state belong to ConnectionID only.
// Keep telemetry, quotas and private data out of this revision input.
type hostFacts struct {
	NodeID, DeviceType, ConnectionID, DefaultWorkerEngine string
	Protocol                                              int
	Owned, TrustedCloud, Online, RuntimeReady             bool
	ConfiguredAt                                          time.Time
	Capabilities                                          hostCapabilities
	DefaultChatModel, DefaultWorkerModel                  *protocol.ModelSelection
	ManagedModels, ManagedReady                           bool
	Agents                                                []hostAgent
	Probes                                                []protocol.AgentProbeStatus
}

type hostCapabilities struct {
	Chat, MemoryRead, Worker, ManageCLI, ProbeAgents, ConfigureAgents, ConfigureChat, WorkingFolders, Move bool
}

type hostAgent struct {
	Engine, Model, Thinking    string
	Enabled, Ready, Authorized bool
}

type hostView struct {
	Attached          bool    `json:"host_attached"`
	Configured        bool    `json:"host_configured"`
	AllAgentsDisabled bool    `json:"all_agents_disabled"`
	Ready             bool    `json:"host_ready"`
	Revision          string  `json:"host_revision"`
	DefaultChatEngine *string `json:"default_chat_engine"`
}

func (h hostFacts) usable(a hostAgent) bool {
	if !a.Ready || !a.Authorized {
		return false
	}
	if h.DeviceType == "cloud" {
		return a.Engine == protocol.ManagedEngine
	}
	for _, p := range h.Probes {
		if p.Engine != a.Engine || !p.Managed || !p.Found || !p.Available || !p.Runnable || !p.SupportsChat || (p.Status != "ready" && p.Status != "update_available") {
			continue
		}
		if a.Model == "" && a.Thinking == "" {
			return true
		}
		for _, m := range p.Models {
			if m.ID == firstConfigured(a.Model, p.DefaultModel) && (a.Thinking == "" || slices.Contains(m.SupportedThinkingLevels, a.Thinking)) {
				return true
			}
		}
	}
	return false
}

func (h hostFacts) project() hostView {
	physical := h.DeviceType == "desktop" || h.DeviceType == "server"
	trusted := physical || h.DeviceType == "cloud" && h.TrustedCloud
	if !trusted || !h.Owned || h.Protocol != protocol.HostProtocol || !validNode.MatchString(h.NodeID) || strings.HasPrefix(h.NodeID, "browser-") {
		return hostView{}
	}
	// Action and failure affect availability. Byte counters only drive the UI.
	h.Probes = slices.Clone(h.Probes)
	for i, p := range h.Probes {
		if p.Progress != nil {
			progress := *p.Progress
			progress.Bytes, progress.Total = 0, 0
			h.Probes[i].Progress = &progress
		}
	}
	v := hostView{Attached: true, Configured: !h.ConfiguredAt.IsZero(), Revision: digest(string(mustJSON(h)))}
	if h.ManagedModels && h.TrustedCloud {
		v.Ready = h.Online && h.ConnectionID != "" && h.RuntimeReady && h.ManagedReady
		return v
	}
	var disabled, enabled bool
	for _, a := range h.Agents {
		if physical && !protocol.ManagedCLI(a.Engine) || !physical && a.Engine != protocol.ManagedEngine {
			continue
		}
		if !a.Enabled {
			disabled = true
			continue
		}
		enabled = true
		if h.DefaultChatModel != nil {
			c := h.DefaultChatModel
			if a.Engine == c.Engine && h.Capabilities.Chat && h.supports(*c, true) {
				v.DefaultChatEngine = &c.Engine
			}
			continue
		}
		if !h.Capabilities.Chat || !h.usable(a) {
			continue
		}
		current := v.DefaultChatEngine
		preferred := h.DefaultWorkerEngine
		if h.DefaultWorkerModel != nil {
			preferred = ""
		}
		if current == nil || a.Engine == preferred || *current != preferred && a.Engine < *current {
			v.DefaultChatEngine = &a.Engine
		}
	}
	v.AllAgentsDisabled = disabled && !enabled
	v.Ready = h.Online && h.ConnectionID != "" && h.RuntimeReady && v.DefaultChatEngine != nil
	if !v.Ready {
		v.DefaultChatEngine = nil
	}
	return v
}

type hostExtensions struct {
	HostAcquisition   bool `json:"host_acquisition"`
	NodeDetail        bool `json:"node_detail"`
	AccountExtensions bool `json:"account_extensions"`
	OperationsPanels  bool `json:"operations_panels"`
	NodeListBanner    bool `json:"node.list.banner"`
}

type onboarding struct {
	Stage           string         `json:"stage"`
	EverConfigured  bool           `json:"ever_configured"`
	SetupHostNodeID *string        `json:"setup_host_node_id"`
	Configured      []string       `json:"configured_host_node_ids"`
	Ready           []string       `json:"ready_host_node_ids"`
	FirstBotID      *string        `json:"first_bot_id"`
	FirstSessionID  *string        `json:"first_session_id"`
	CanCreateFirst  bool           `json:"can_create_first"`
	Extensions      hostExtensions `json:"extensions"`
}

// Call with the remaining registrations after applying first-ready timestamps.
// The account watermark survives removal; only an accessible welcome session
// is supplied. No authorization or onboarding state is written here.
func projectOnboarding(owner, everConfigured bool, firstBot, firstSession string, hosts []hostFacts) onboarding {
	o := onboarding{Stage: "host_required", EverConfigured: everConfigured, Configured: []string{}, Ready: []string{}}
	hosts = slices.Clone(hosts)
	slices.SortFunc(hosts, func(a, b hostFacts) int {
		return cmp.Or(a.ConfiguredAt.Compare(b.ConfiguredAt), cmp.Compare(a.NodeID, b.NodeID))
	})
	for _, h := range hosts {
		v := h.project()
		if !v.Configured {
			continue
		}
		o.Configured = append(o.Configured, h.NodeID)
		if v.Ready {
			o.Ready = append(o.Ready, h.NodeID)
		}
	}
	if len(o.Configured) > 0 {
		o.SetupHostNodeID = &o.Configured[0]
		o.Stage = "first_pai_required"
	}
	if firstBot != "" {
		o.Stage = "complete"
		o.FirstBotID = &firstBot
		if firstSession != "" {
			o.FirstSessionID = &firstSession
		}
	}
	o.CanCreateFirst = owner && firstBot == "" && len(o.Ready) > 0
	return o
}
