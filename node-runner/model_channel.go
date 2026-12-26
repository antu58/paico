package main

import (
	"encoding/json"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/antu58/paico/packages/protocol"
	"github.com/pelletier/go-toml/v2"
)

// Only this active provider's non-secret transport settings may cross the
// local stdio boundary. Never re-enable Codex user config in restricted chat.
type codexChannel struct {
	ID                    string `json:"id"`
	URL                   string `json:"base_url"`
	Auth                  bool   `json:"requires_openai_auth"`
	Name, Model, Thinking string `json:"-"`
}

func activeCodexChannel() (codexChannel, bool) {
	var cfg struct {
		ID        string                    `toml:"model_provider"`
		Model     string                    `toml:"model"`
		Thinking  string                    `toml:"model_reasoning_effort"`
		Providers map[string]map[string]any `toml:"model_providers"`
	}
	data := readProbeFile(filepath.Join(codexHome(), "config.toml"))
	if len(data) > 0 && toml.Unmarshal(data, &cfg) != nil {
		return codexChannel{}, false
	}
	c := codexChannel{ID: cfg.ID, Model: cfg.Model, Thinking: cfg.Thinking}
	if cfg.ID == "" || cfg.ID == "openai" {
		c.ID = "openai"
		return c, true
	}
	p := cfg.Providers[cfg.ID]
	if !protocol.ValidProvider(cfg.ID) || p == nil || field(p, "base_url") == "" {
		return codexChannel{}, false
	}
	c.Name, c.URL, c.Auth = field(p, "name"), field(p, "base_url"), p["requires_openai_auth"] == true
	clean := newWorkerSummary("codex", nil, "")
	if clean.redactCredentials(c.ID) != c.ID || clean.redactCredentials(c.Model) != c.Model {
		return codexChannel{}, false
	}
	if clean.redactCredentials(c.Name) != c.Name {
		c.Name = ""
	}
	u, err := url.Parse(c.URL)
	if err != nil || clean.redactCredentials(c.URL) != c.URL || u.Scheme != "https" || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || strings.ContainsAny(cfg.ID, ".:+@") {
		c.URL = ""
	}
	for k, v := range p {
		switch k {
		case "name", "base_url", "requires_openai_auth":
		case "wire_api":
			if v != "responses" {
				c.URL = ""
			}
		default:
			c.URL = ""
		}
	}
	return c, true
}

// Preferences never introduce a new model, provider or capability. Scope them
// to the owner and node, and revalidate each row on every discovery snapshot.
func (c config) modelPreferences(probes []protocol.AgentProbeStatus, entry *protocol.ModelRegistration) bool {
	if c.StateDir == "" {
		return entry == nil
	}
	file := filepath.Join(c.StateDir, "models-"+hash([]byte(c.UserID+"\x00"+c.NodeID))+".json")
	var saved []protocol.ModelRegistration
	raw, err := readPrivateState(c.StateDir, file, 1<<20)
	if err == nil {
		if json.Unmarshal(raw, &saved) != nil {
			return false
		}
	} else if !os.IsNotExist(err) {
		return false
	}
	for i := range saved {
		saved[i].Speed = protocol.ModelSpeed(saved[i].Speed)
	}
	if entry != nil {
		entry.Speed = protocol.ModelSpeed(entry.Speed)
		if !protocol.PublicLabel(entry.ProviderName) || !slices.ContainsFunc(probes, func(p protocol.AgentProbeStatus) bool {
			return p.Available && p.Runnable && slices.ContainsFunc(p.Models, func(m protocol.AgentModelCapability) bool { return m.Accepts(*entry) })
		}) {
			return false
		}
		saved = slices.DeleteFunc(saved, func(v protocol.ModelRegistration) bool {
			return v.Engine == entry.Engine && v.Provider == entry.Provider && v.Model == entry.Model
		})
		saved = append(saved, *entry)
		raw, _ = json.Marshal(saved)
		if len(raw) > 1<<20 || writePrivateFile(c.StateDir, file, raw) != nil {
			return false
		}
	}
	for _, p := range probes {
		for i := range p.Models {
			m := &p.Models[i]
			if !m.CustomProvider {
				continue
			}
			for _, v := range saved {
				if v.Engine != m.Engine || v.Provider != m.Provider || !protocol.PublicLabel(v.ProviderName) {
					continue
				}
				m.ProviderLabel = v.ProviderName
				if m.Accepts(v) {
					if v.Thinking != "" {
						m.Thinking = v.Thinking
					}
					m.Speed = v.Speed
				}
			}
		}
	}
	return true
}
