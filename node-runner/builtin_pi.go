package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"unicode"

	"github.com/antu58/skiff/packages/protocol"
)

const (
	managedPiProvider = "skiff"
	managedPiToken    = "SKIFF_LLM_TOKEN"
	managedLLMPath    = "/api/v1/llm/v1"
)

// Only process necessities and the configured desktop proxy cross into Git or
// the managed Pi. The latter does not inherit any external Agent credentials.
func localProcessEnv(base []string) []string {
	out := []string{}
	for _, value := range base {
		key, _, ok := strings.Cut(value, "=")
		if !ok {
			continue
		}
		switch key {
		case "PATH", "HOME", "USER", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "SystemRoot", "COMSPEC", "PATHEXT", "APPDATA", "LOCALAPPDATA", "TMPDIR", "TMP", "TEMP", "LANG", "LC_ALL", "TERM",
			"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy":
			out = append(out, value)
		}
	}
	return out
}

func builtinPiEnv(base []string, profile, token string) []string {
	env := localProcessEnv(base)
	out := []string{}
	for _, value := range env {
		key, setting, _ := strings.Cut(value, "=")
		// Undici's SOCKS5 proxy resolves destinations remotely; it accepts
		// socks5:// rather than the curl/Go spelling socks5h://.
		if strings.HasSuffix(strings.ToUpper(key), "_PROXY") && strings.HasPrefix(setting, "socks5h://") {
			value = key + "=socks5://" + strings.TrimPrefix(setting, "socks5h://")
		}
		out = append(out, value)
	}
	return append(out,
		"PI_CODING_AGENT_DIR="+profile,
		"PI_CODING_AGENT_SESSION_DIR="+filepath.Join(profile, "sessions"),
		"PI_OFFLINE=1", // no upstream model-directory discovery or version checks
		managedPiToken+"="+token,
	)
}

func validModelArg(model string) bool {
	return len(model) <= 200 && !strings.HasPrefix(model, "-") && strings.IndexFunc(model, unicode.IsControl) == -1
}

func validThinking(thinking string) bool {
	switch thinking {
	case "off", "minimal", "low", "medium", "high", "xhigh", "max":
		return true
	default:
		return false
	}
}

func codexThinking(thinking string) string {
	switch thinking {
	case "off":
		return "none"
	case "max":
		return "xhigh"
	case "minimal", "low", "medium", "high", "xhigh":
		return thinking
	default:
		return ""
	}
}

// The server is the sole source of model IDs and their public metadata. The
// device sends its own authenticated login token, never an upstream key.
func managedModels(ctx context.Context, c config, client *http.Client, token string) (protocol.LLMModelList, error) {
	var models protocol.LLMModelList
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.Server+managedLLMPath+"/models", nil)
	if err != nil || token == "" {
		return models, errors.New("managed model catalogue unavailable")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Skiff-Node-Id", c.NodeID)
	resp, err := client.Do(req)
	if err != nil {
		return models, errors.New("managed model catalogue unavailable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return models, errors.New("managed model catalogue unavailable")
	}
	decoder := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	if err = decoder.Decode(&models); err != nil || decoder.Decode(new(any)) != io.EOF || models.Object != "list" || models.DefaultModel == "" || len(models.Data) == 0 || len(models.Data) > 1000 {
		return models, errors.New("invalid managed model catalogue")
	}
	return models, nil
}

// Each job gets a new private, credential-free profile. The gateway login
// bearer exists only in the child environment, not in models.json, auth.json,
// arguments or a shared profile. Settings select the server default without
// forcing --model or --thinking when dispatch leaves them empty.
func prepareBuiltinPi(ctx context.Context, c config, client *http.Client, token, requested string) (string, error) {
	return prepareBuiltinPiAt(ctx, c, client, token, requested, c.Server+managedLLMPath)
}
func prepareBuiltinPiAt(ctx context.Context, c config, client *http.Client, token, requested, modelBase string, granted ...*protocol.LLMModelList) (string, error) {
	var catalogue protocol.LLMModelList
	var err error
	if len(granted) > 0 && granted[0] != nil {
		catalogue = *granted[0]
	} else {
		catalogue, err = managedModels(ctx, c, client, token)
	}
	if err != nil {
		return "", err
	}
	models := []map[string]any{}
	enabled := []string{}
	found := map[string]bool{}
	for _, m := range catalogue.Data {
		// Disallow patterns or interpolation in CLI IDs. The exact server ID
		// is both the Pi model ID and the API model value.
		if m.ID == "" || !validModelArg(m.ID) || strings.ContainsAny(m.ID, "*?[]$!") || found[m.ID] {
			return "", errors.New("invalid managed model catalogue")
		}
		found[m.ID] = true
		name := m.Name
		if name == "" {
			name = m.ID
		}
		contextWindow, maxTokens := m.ContextWindow, m.MaxTokens
		if contextWindow <= 0 {
			contextWindow = 32000
		}
		if maxTokens <= 0 {
			maxTokens = 4096
		}
		inputs := []string{"text"}
		for _, input := range m.Input {
			if input == "image" {
				inputs = append(inputs, "image")
				break
			}
		}
		models = append(models, map[string]any{"id": m.ID, "name": name, "reasoning": m.Reasoning,
			"contextWindow": contextWindow, "maxTokens": maxTokens, "input": inputs})
		enabled = append(enabled, managedPiProvider+"/"+m.ID)
	}
	if !found[catalogue.DefaultModel] || (requested != "" && !found[requested]) {
		return "", errors.New("requested managed model unavailable")
	}
	profile, err := os.MkdirTemp(c.StateDir, "builtin-pi-session-")
	if err != nil {
		return "", err
	}
	complete := false
	defer func() {
		if !complete {
			_ = os.RemoveAll(profile)
		}
	}()
	config := map[string]any{"providers": map[string]any{managedPiProvider: map[string]any{
		"baseUrl": modelBase,
		"api":     "openai-completions", "apiKey": "$" + managedPiToken, "authHeader": true,
		"headers": map[string]string{"X-Skiff-Node-Id": c.NodeID},
		"compat":  map[string]any{"supportsStore": false, "supportsDeveloperRole": false, "maxTokensField": "max_tokens"},
		"models":  models,
	}}}
	settings := map[string]any{"defaultProvider": managedPiProvider, "defaultModel": catalogue.DefaultModel,
		"enabledModels": enabled, "defaultProjectTrust": "never", "cacheWarming": "off"}
	for _, model := range catalogue.Data {
		if (requested == "" && model.ID == catalogue.DefaultModel || model.ID == requested) && validThinking(model.DefaultThinking) {
			settings["defaultThinkingLevel"] = model.DefaultThinking
		}
	}
	for name, value := range map[string]any{"models.json": config, "settings.json": settings} {
		body, err := json.Marshal(value)
		if err != nil {
			return "", err
		}
		if err = os.WriteFile(filepath.Join(profile, name), body, 0600); err != nil {
			return "", err
		}
	}
	complete = true
	return profile, nil
}
