package main

import (
	"net/url"
	"path/filepath"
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
