package protocol

import (
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	ResolveModel  = "model.resolve"
	ModelResolved = "model.resolved"
)

type ModelQuery struct {
	Kind  string          `json:"kind"`
	Model *ModelSelection `json:"model,omitempty"`
}
type ModelResolution struct {
	ModelSelection
	// Opaque identity of a resolved managed route. Never accepted as a caller override.
	SelectionRevision string `json:"selection_revision,omitempty"`
	ContextWindow     int    `json:"context_window,omitempty"`
	ProviderLabel     string `json:"provider_label"`
	ModelLabel        string `json:"model_label"`
	Source            string `json:"source"`
}

const (
	MinContextWindow = 4096
	MaxContextWindow = 16 << 20
)

// Unknown or implausible token counts are equivalent to an omitted window.
func CleanContextWindow(n int) int {
	if n < MinContextWindow || n > MaxContextWindow {
		return 0
	}
	return n
}

// ModelSpeed preserves unknown input so callers can reject it.
func ModelSpeed(s string) string {
	switch s {
	case "", "default", "normal":
		return "standard"
	case "priority":
		return "fast"
	}
	return s
}

func (m ModelOption) SupportsSpeed(speed string) bool {
	switch ModelSpeed(speed) {
	case "standard":
		return true
	case "fast":
		return slices.Contains(m.SpeedLevels, "fast") || slices.Contains(m.SpeedLevels, "priority")
	}
	return false
}

func (m *ModelOption) NormalizeSpeed() {
	if m.SupportsSpeed("fast") {
		m.SpeedLevels = []string{"standard", "fast"}
	} else {
		m.SpeedLevels = []string{}
	}
	m.Speed = ModelSpeed(m.Speed)
	if !m.SupportsSpeed(m.Speed) {
		m.Speed = "standard"
	}
}

// ModelSelection identifies the credential source as well as the model.
// Managed hosts resolve provider IDs in their own pool, without a CLI.
type ModelSelection struct {
	Engine     string `json:"engine,omitempty"`
	Provider   string `json:"provider"`
	Model      string `json:"model"`
	Thinking   string `json:"thinking"`
	Speed      string `json:"speed"`
	Permission string `json:"permission,omitempty"`
}

// ThinkingOnly never allows a caller to choose a managed source or model.
func (m ModelSelection) ThinkingOnly() bool {
	return ValidThinkingLevel(m.Thinking) && m == (ModelSelection{Thinking: m.Thinking})
}

// PermissionMode describes a native execution choice, never a chat tool grant.
type PermissionMode struct {
	Key     string `json:"key"`
	Label   string `json:"label"`
	LabelEN string `json:"label_en"`
	Default bool   `json:"default,omitempty"`
}

func HasPermission(modes []PermissionMode, key string) bool {
	return slices.ContainsFunc(modes, func(m PermissionMode) bool { return m.Key == key })
}

var providerLabels = map[string]string{"openai": "OpenAI", "openai-codex": "OpenAI Codex", "anthropic": "Anthropic", "google": "Google", "alibaba": "Alibaba Cloud", "moonshot": "Moonshot AI", "deepseek": "DeepSeek"}

type ModelRegistration struct {
	ModelSelection
	ProviderName string `json:"provider_name"`
}

func PublicLabel(s string) bool {
	return s != "" && s == strings.TrimSpace(s) && utf8.RuneCountInString(s) <= 60 &&
		!strings.ContainsAny(s, "/\\\u2028\u2029") && !strings.ContainsFunc(s, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) })
}

func ValidProvider(s string) bool { return ValidAgentModelID(s) && !strings.Contains(s, "/") }

// An effort is a model-local identifier. Its spelling alone grants no capability.
var thinkingID = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,31}$`)

func ValidThinkingLevel(level string) bool {
	return thinkingID.MatchString(level)
}

const MaxThinkingLevels = 32

// Keep adapter order. Repeated or malformed entries do not consume a slot.
func AppendThinkingLevel(levels []string, level string) []string {
	if len(levels) >= MaxThinkingLevels || !ValidThinkingLevel(level) || slices.Contains(levels, level) {
		return levels
	}
	return append(levels, level)
}

func (m ModelOption) SupportsThinking(level string) bool {
	return level == "" || ValidThinkingLevel(level) && slices.Contains(m.ThinkingLevels, level)
}

func (m ModelOption) Accepts(r ModelRegistration) bool {
	return m.CustomProvider && m.Engine == r.Engine && m.Provider == r.Provider && m.Model == r.Model &&
		m.SupportsThinking(r.Thinking) && m.SupportsSpeed(r.Speed)
}

func SuggestedLevel(levels []string, neutral string, preferences ...string) string {
	for _, v := range preferences {
		if slices.Contains(levels, v) {
			return v
		}
	}
	if len(levels) > 0 {
		return levels[0]
	}
	return neutral
}

// Native adapters build their model options after checking the installation.
func (p *AgentProbeStatus) PopulateModels() {
	for i := range p.Models {
		m := &p.Models[i]
		m.SupportsChat, m.SupportsWorker = p.SupportsChat, p.Runnable
		m.PopulateOption(p.Engine)
	}
}

// PopulateOption converts a CLI selector into a source-qualified choice.
// The caller retains control of the allowed purposes for this model.
func (m *AgentModelCapability) PopulateOption(engine string) {
	m.Engine, m.Model, m.ModelLabel = engine, m.ID, m.Name
	switch engine {
	case "pi-agent", "opencode":
		m.Provider, m.Model, _ = strings.Cut(m.ID, "/")
		if m.Name == m.ID {
			m.ModelLabel = m.Model
		}
	case "codex":
		if m.Provider == "" {
			m.Provider = "openai"
		}
	case "claude":
		m.Provider = "anthropic"
	case "gemini", "agy":
		m.Provider = "google"
	case "qwen":
		m.Provider = "alibaba"
	case "kimi":
		m.Provider = "moonshot"
	default:
		m.Provider = engine
	}
	m.CustomProvider = m.CustomProvider && providerLabels[m.Provider] == "" && (engine == "codex" || engine == "pi-agent" || engine == "opencode")
	if !PublicLabel(m.ProviderLabel) || m.ProviderLabel == m.Provider {
		m.ProviderLabel = providerLabels[m.Provider]
	}
	if m.ProviderLabel == "" {
		m.ProviderLabel = m.Provider
	}
	m.ThinkingLevels = append([]string{}, m.SupportedThinkingLevels...)
	m.NormalizeSpeed()
	m.Thinking = SuggestedLevel(m.ThinkingLevels, "off", m.Thinking, m.DefaultThinking, "medium")
}

// Empty provider is accepted only for the qualified legacy selector.
func (m AgentModelCapability) Matches(provider, model, thinking, speed string) bool {
	return (provider == "" && m.ID == model || provider != "" && m.Provider == provider && m.Model == model) &&
		(thinking == "" || ValidThinkingLevel(thinking) && slices.Contains(m.SupportedThinkingLevels, thinking)) &&
		m.SupportsSpeed(speed)
}
