package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/antu58/skiff/packages/protocol"
)

var externalEngines = []string{"codex", "claude", "agy", "pi", "zcode", "gemini"}

func extendAgentPath() {
	home, _ := os.UserHomeDir()
	paths := filepath.SplitList(os.Getenv("PATH"))
	if filepath.IsAbs(home) {
		paths = append(paths, filepath.Join(home, ".local", "bin"), filepath.Join(home, "bin"), filepath.Join(home, ".npm-global", "bin"))
	}
	if runtime.GOOS == "windows" {
		if root := os.Getenv("APPDATA"); filepath.IsAbs(root) {
			paths = append(paths, filepath.Join(root, "npm"))
		}
		if root := os.Getenv("LOCALAPPDATA"); filepath.IsAbs(root) {
			paths = append(paths, filepath.Join(root, "Microsoft", "WinGet", "Links"))
		}
	} else {
		paths = append(paths, "/opt/homebrew/bin", "/usr/local/bin", "/usr/bin", "/bin")
	}
	_ = os.Setenv("PATH", strings.Join(paths, string(os.PathListSeparator)))
}

func resolveEngine(configured map[string]engine, name string) (engine, bool) {
	e, configuredEngine := configured[name]
	if !slices.Contains(externalEngines, name) && !(name == "builtin_pi" && configuredEngine) {
		return engine{}, false
	}
	if e.Executable == "" {
		e.Executable = name
	}
	path, err := exec.LookPath(e.Executable)
	if err != nil || !filepath.IsAbs(path) {
		return engine{}, false
	}
	e.Executable = path
	return e, true
}

func probeAgents(ctx context.Context, configured map[string]engine, versions, localOnly bool) []protocol.AgentProbeStatus {
	return probeAgentsWithCache(ctx, configured, versions, localOnly, nil)
}

func probeAgentsWithCache(ctx context.Context, configured map[string]engine, versions, localOnly bool, cache *agyModelsCache) []protocol.AgentProbeStatus {
	resolved := make(map[string]engine, len(externalEngines))
	for _, name := range externalEngines {
		if e, ok := resolveEngine(configured, name); ok {
			resolved[name] = e
		}
	}
	return probeResolvedAgents(ctx, resolved, versions, localOnly, cache)
}

func probeResolvedAgents(ctx context.Context, resolved map[string]engine, versions, localOnly bool, cache *agyModelsCache) []protocol.AgentProbeStatus {
	list := make([]protocol.AgentProbeStatus, len(externalEngines))
	var wg sync.WaitGroup
	for i, name := range externalEngines {
		wg.Go(func() { list[i] = probeResolvedAgent(ctx, resolved[name], name, versions, localOnly, cache) })
	}
	wg.Wait()
	return list
}

// Read only bounded local metadata; credentials and filesystem paths never
// become part of a probe result.
func readProbeFile(path string) []byte {
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Size() > 2<<20 {
		return nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	b, _ := io.ReadAll(io.LimitReader(f, 2<<20))
	return b
}

func probeJSONFile(path string) map[string]any {
	return probeJSON(readProbeFile(path))
}

func probeJSON(data []byte) map[string]any {
	var v map[string]any
	if json.Unmarshal(data, &v) != nil {
		return nil
	}
	return v
}

func field(v map[string]any, key string) string {
	s, _ := v[key].(string)
	return strings.TrimSpace(s)
}

func hasEnv(keys ...string) bool {
	for _, key := range keys {
		if strings.TrimSpace(os.Getenv(key)) != "" {
			return true
		}
	}
	return false
}

func hasAuthFields(v map[string]any) bool {
	for _, key := range []string{"access_token", "accessToken", "refresh_token", "refreshToken", "apiKey", "api_key", "token", "id_token", "key", "access"} {
		if field(v, key) != "" {
			return true
		}
	}
	for _, key := range []string{"claudeAiOauth", "oauth", "token", "tokens", "credentials", "auth"} {
		if nested, ok := v[key].(map[string]any); ok && hasAuthFields(nested) {
			return true
		}
	}
	return false
}

var tomlSetting = regexp.MustCompile(`^\s*(model|model_reasoning_effort)\s*=\s*(?:"([^"]+)"|'([^']+)')\s*(?:#.*)?$`)

func probeTOML(path string) map[string]string {
	result := map[string]string{}
	s := bufio.NewScanner(bytes.NewReader(readProbeFile(path)))
	for s.Scan() {
		if strings.HasPrefix(strings.TrimSpace(s.Text()), "[") {
			break
		}
		if m := tomlSetting.FindStringSubmatch(s.Text()); m != nil {
			result[m[1]] = m[2] + m[3]
		}
	}
	return result
}

type modelDiscovery struct {
	models                        []string
	names                         map[string]string
	defaultModel, defaultThinking string
	limit                         int
}

func (d *modelDiscovery) modelLimit() int {
	if d.limit > 0 {
		return d.limit
	}
	return protocol.MaxAgentModelCapabilities
}

func (d *modelDiscovery) add(id string) {
	if len(d.models) < d.modelLimit() && protocol.ValidAgentModelID(id) && !slices.Contains(d.models, id) {
		d.models = append(d.models, id)
	}
}

func (d *modelDiscovery) addNamed(id, name string) {
	d.add(id)
	if slices.Contains(d.models, id) && name != "" && len(name) <= 128 && strings.IndexFunc(name, unicode.IsControl) == -1 && !strings.ContainsAny(name, "/\\") {
		if d.names == nil {
			d.names = map[string]string{}
		}
		d.names[id] = name
	}
}

func (d *modelDiscovery) addJSONModels(value any) {
	if rows, ok := value.([]any); ok {
		for _, row := range rows {
			switch m := row.(type) {
			case string:
				d.add(m)
			case map[string]any:
				id := field(m, "id")
				if id == "" {
					id = field(m, "slug")
				}
				if id == "" {
					id = field(m, "model")
				}
				if id == "" {
					id = field(m, "modelId")
				}
				d.addNamed(id, field(m, "name"))
				if (m["is_default"] == true || m["default"] == true) && d.defaultModel == "" {
					d.defaultModel = id
				}
			}
		}
	}
}

func probeCommand(ctx context.Context, path string, args ...string) []byte {
	timeout := 2 * time.Second
	if len(args) > 0 && (args[0] == "models" || args[0] == "usage") {
		timeout = 8 * time.Second
	}
	child, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(child, path, args...)
	cmd.Env = safeEnv()
	cmd.WaitDelay = 100 * time.Millisecond
	configureProcess(cmd)
	var out boundedProbeOutput
	var stderr boundedProbeOutput
	cmd.Stdout = &out
	cmd.Stderr = &stderr
	err := cmd.Run()
	if len(args) > 0 && args[0] == "models" && (loginError(stderr.buf.String()) || loginError(out.buf.String())) {
		return []byte("not logged in")
	}
	if err != nil || out.truncated {
		return nil
	}
	if len(args) > 0 && args[0] == "models" && stderr.truncated {
		return nil
	}
	return out.buf.Bytes()
}

func loginError(output string) bool {
	lower := strings.ToLower(output)
	for _, marker := range []string{"not logged in", "not authenticated", "please log in", "login required", "unauthorized", "sign in required"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

const agyModelsTTL = 5 * time.Minute

// The cache key contains only local identity and credential fingerprints, never
// tokens themselves. Content changes (including same-sized token refreshes)
// invalidate it immediately; a new executable or home must not reuse results.
type agyModelKey struct {
	home, executable string
	credentials      [5][sha256.Size]byte
}

type agyModelsCache struct {
	mu      sync.Mutex
	refresh chan struct{}
	key     agyModelKey
	at      time.Time
	data    []byte
}

func agyTokenPresent(data []byte) bool {
	data = bytes.TrimSpace(data)
	if len(data) == 0 {
		return false
	}
	var decoded any
	if json.Unmarshal(data, &decoded) == nil {
		switch v := decoded.(type) {
		case map[string]any:
			return hasAuthFields(v) || field(v, "auth") != ""
		case string:
			return strings.TrimSpace(v) != ""
		default:
			return false
		}
	}
	// A raw OAuth token is a single non-empty value, not blank text or
	// a malformed JSON document.
	return !strings.ContainsAny(string(data[:1]), "{[\"") &&
		strings.IndexFunc(string(data), func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) == -1
}

func agyCredentials(home, executable string) (agyModelKey, bool) {
	key := agyModelKey{home: home, executable: executable}
	root := filepath.Join(home, ".gemini")
	token := readProbeFile(filepath.Join(root, "antigravity-cli", "antigravity-oauth-token"))
	oauth := readProbeFile(filepath.Join(root, "oauth_creds.json"))
	legacy := readProbeFile(filepath.Join(root, "credentials.json"))
	for i, data := range [][]byte{token, oauth, legacy, []byte(os.Getenv("GEMINI_API_KEY")), []byte(os.Getenv("GOOGLE_API_KEY"))} {
		key.credentials[i] = sha256.Sum256(data)
	}
	return key, agyTokenPresent(token) || hasAuthFields(probeJSON(oauth)) || hasAuthFields(probeJSON(legacy)) || hasEnv("GEMINI_API_KEY", "GOOGLE_API_KEY")
}

// Lookup never holds the cache lock across a CLI invocation, so even a
// concurrent cold/slow discovery cannot stall the purely local path.
func (c *agyModelsCache) lookup(key agyModelKey) ([]byte, bool) {
	if c == nil {
		return nil, false
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == key && !c.at.IsZero() && time.Since(c.at) < agyModelsTTL {
		return c.data, true
	}
	return nil, false
}

func (c *agyModelsCache) discover(ctx context.Context, key agyModelKey, localOnly bool) []byte {
	if data, ok := c.lookup(key); ok || localOnly {
		return data
	}
	if c == nil {
		// Explicit -probe-agents scans bypass the daemon heartbeat cache.
		return probeCommand(ctx, key.executable, "models")
	}
	c.mu.Lock()
	if c.refresh == nil {
		c.refresh = make(chan struct{}, 1)
	}
	gate := c.refresh
	c.mu.Unlock()
	select {
	case gate <- struct{}{}:
		defer func() { <-gate }()
	case <-ctx.Done():
		return nil
	}
	if data, ok := c.lookup(key); ok {
		return data
	}
	data := probeCommand(ctx, key.executable, "models")
	if ctx.Err() == nil {
		c.mu.Lock()
		c.key, c.at, c.data = key, time.Now(), data
		c.mu.Unlock()
	}
	return data
}

func (c *agyModelsCache) invalidate() {
	c.mu.Lock()
	c.at = time.Time{}
	c.mu.Unlock()
}

// New Agy settings override individual legacy Gemini settings when present.
func agySettings(home string) (model, thinking string) {
	for _, path := range []string{filepath.Join(home, ".gemini", "settings.json"), filepath.Join(home, ".gemini", "antigravity-cli", "settings.json")} {
		cfg := probeJSONFile(path)
		if value := field(cfg, "defaultModel"); value != "" {
			model = value
		}
		if value := field(cfg, "model"); value != "" {
			model = value
		}
		if nested, ok := cfg["model"].(map[string]any); ok {
			if value := field(nested, "name"); value != "" {
				model = value
			}
			if value := field(nested, "effort"); value != "" {
				thinking = value
			}
		}
		for _, key := range []string{"effort", "thinking", "thinkingLevel", "defaultThinkingLevel", "reasoningEffort"} {
			if value := field(cfg, key); value != "" {
				thinking = value
				break
			}
		}
	}
	return model, thinking
}

func parseAgyModels(data []byte) modelDiscovery {
	// The public limit counts model families, not their raw effort variants.
	d := modelDiscovery{limit: protocol.MaxAgentModelCapabilities * 6}
	var response any
	if json.Unmarshal(data, &response) == nil {
		if m, ok := response.(map[string]any); ok {
			d.addJSONModels(m["models"])
			if model := field(m, "default_model"); model != "" {
				d.defaultModel = model
			}
			d.defaultThinking = field(m, "default_thinking")
		} else {
			d.addJSONModels(response)
		}
		return d
	}
	for _, line := range strings.Split(string(data), "\n") {
		id, display, _ := strings.Cut(strings.TrimSpace(line), "\t")
		id, display = strings.TrimSpace(id), strings.TrimSpace(display)
		if strings.HasPrefix(id, "gemini-") || strings.HasPrefix(id, "claude-") || strings.HasPrefix(id, "gpt-") {
			d.addNamed(id, display)
			if strings.HasSuffix(strings.ToLower(display), "(default)") && d.defaultModel == "" && protocol.ValidAgentModelID(id) {
				d.defaultModel = id
			}
		}
	}
	return d
}

type agyFamily struct {
	name  string
	raw   map[string]string
	plain bool
}

var agyDisplayLevel = regexp.MustCompile(`(?i)\s*\((low|medium|high|xhigh|max)\)\s*$`)
var agyDisplayDefault = regexp.MustCompile(`(?i)\s*\(default\)\s*$`)

func agyFamilies(d modelDiscovery) map[string]*agyFamily {
	families := map[string]*agyFamily{}
	for _, id := range d.models {
		family, level := protocol.AgyVariant(id)
		name := d.names[id]
		if name == "" || name == id {
			name = family
		} else if level != "" {
			name = strings.TrimSpace(agyDisplayLevel.ReplaceAllString(agyDisplayDefault.ReplaceAllString(name, ""), ""))
			if name == "" {
				name = family
			}
		}
		item := families[family]
		if item == nil {
			item = &agyFamily{name: name, raw: map[string]string{}}
			families[family] = item
		}
		if level == "" {
			item.plain, item.name = true, name
		} else {
			if item.raw[level] == "" {
				item.raw[level] = id
			}
			if item.name == family {
				item.name = name
			}
		}
	}
	return families
}

func agyCapabilities(d modelDiscovery, p *protocol.AgentProbeStatus) {
	families := agyFamilies(d)
	family, defaultLevel := protocol.AgyVariant(d.defaultModel)
	p.DefaultModel, p.DefaultThinking = family, d.defaultThinking
	ids := make([]string, 0, len(families))
	for _, raw := range d.models {
		id, _ := protocol.AgyVariant(raw)
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	if len(ids) > protocol.MaxAgentModelCapabilities {
		ids = ids[:protocol.MaxAgentModelCapabilities]
		if _, ok := families[family]; ok && !slices.Contains(ids, family) {
			ids[len(ids)-1] = family
		}
	}
	slices.Sort(ids)
	for _, id := range ids {
		item := families[id]
		m := protocol.AgentModelCapability{ID: id, Name: item.name, IsDefault: id == family, SupportedThinkingLevels: []string{}}
		if !protocol.AgyOrchestrator(id) {
			for _, level := range protocol.AgentThinkingLevels("agy") {
				if item.plain || item.raw[level] != "" {
					m.SupportedThinkingLevels = append(m.SupportedThinkingLevels, level)
				}
			}
			preferred := ""
			if m.IsDefault {
				preferred = defaultLevel
			}
			for _, level := range append([]string{preferred, d.defaultThinking, "medium", "high"}, m.SupportedThinkingLevels...) {
				if slices.Contains(m.SupportedThinkingLevels, level) {
					m.DefaultThinking = level
					break
				}
			}
		}
		if m.IsDefault {
			p.DefaultThinking = m.DefaultThinking
		}
		p.Models = append(p.Models, m)
	}
}

// Use the newest discovery for this executable and account, without invoking
// the CLI on dispatch or sharing results across different credential identities.
func (c *agyModelsCache) latest(key agyModelKey) []byte {
	if c == nil {
		return nil
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.key == key {
		return c.data
	}
	return nil
}

func (c *agyModelsCache) executionDiscovery(executable string) modelDiscovery {
	if c == nil {
		return modelDiscovery{}
	}
	home, _ := os.UserHomeDir()
	key, _ := agyCredentials(home, executable)
	d := parseAgyModels(c.latest(key))
	if model, thinking := agySettings(home); model != "" || thinking != "" {
		if model != "" {
			d.defaultModel = model
		}
		if thinking != "" {
			d.defaultThinking = thinking
		}
	}
	if d.defaultModel == "" && len(d.models) > 0 {
		d.defaultModel = d.models[0]
	}
	return d
}

func agyModelArguments(model, thinking string, d modelDiscovery) (string, string) {
	if protocol.AgyOrchestrator(model) {
		return model, ""
	}
	family, suffix := protocol.AgyVariant(model)
	item := agyFamilies(d)[family]
	effort := ""
	if slices.Contains(protocol.AgentThinkingLevels("agy"), thinking) {
		effort = thinking
	}
	if suffix != "" {
		if effort != "" && effort != suffix && item != nil && item.raw[effort] != "" {
			return item.raw[effort], effort
		}
		return model, suffix
	}
	if item != nil {
		if effort == "" && thinking == "" && !item.plain {
			var p protocol.AgentProbeStatus
			agyCapabilities(d, &p)
			for _, m := range p.Models {
				if m.ID == family {
					effort = m.DefaultThinking
					break
				}
			}
		}
		if raw := item.raw[effort]; raw != "" {
			return raw, effort
		}
	}
	return model, effort
}

type boundedProbeOutput struct {
	buf       bytes.Buffer
	truncated bool
}

func (b *boundedProbeOutput) Write(p []byte) (int, error) {
	if b.buf.Len()+len(p) > 128<<10 {
		b.truncated = true
	} else if !b.truncated {
		_, _ = b.buf.Write(p)
	}
	return len(p), nil
}

var probeVersion = regexp.MustCompile(`\b[0-9]+\.[0-9]+(?:\.[0-9]+)?(?:[-+][A-Za-z0-9.-]+)?\b`)

func probeAgent(ctx context.Context, configured map[string]engine, name string, versions, localOnly bool) protocol.AgentProbeStatus {
	return probeAgentWithCache(ctx, configured, name, versions, localOnly, nil)
}

func probeAgentWithCache(ctx context.Context, configured map[string]engine, name string, versions, localOnly bool, cache *agyModelsCache) protocol.AgentProbeStatus {
	e, _ := resolveEngine(configured, name)
	return probeResolvedAgent(ctx, e, name, versions, localOnly, cache)
}

func probeResolvedAgent(ctx context.Context, e engine, name string, versions, localOnly bool, cache *agyModelsCache) protocol.AgentProbeStatus {
	p := protocol.AgentProbeStatus{Engine: name, Status: "not_installed"}
	if e.Executable == "" {
		return p
	}
	p.Found, p.Status = true, "unavailable"
	home, _ := os.UserHomeDir()
	root := func(parts ...string) string { return filepath.Join(append([]string{home}, parts...)...) }
	var d modelDiscovery
	ready := false
	switch name {
	case "codex":
		dir := os.Getenv("CODEX_HOME")
		if dir == "" {
			dir = root(".codex")
		}
		ready = len(probeJSONFile(filepath.Join(dir, "auth.json"))) > 0 || hasEnv("OPENAI_API_KEY")
		cfg := probeTOML(filepath.Join(dir, "config.toml"))
		d.defaultModel, d.defaultThinking = cfg["model"], cfg["model_reasoning_effort"]
		d.addJSONModels(probeJSONFile(filepath.Join(dir, "models_cache.json"))["models"])
	case "claude":
		login := probeJSONFile(root(".claude.json"))
		account, _ := login["oauthAccount"].(map[string]any)
		ready = hasAuthFields(probeJSONFile(root(".claude", ".credentials.json"))) || hasAuthFields(login) || field(account, "accountUuid") != "" || hasEnv("ANTHROPIC_API_KEY")
		cfg := probeJSONFile(root(".claude", "settings.json"))
		d.defaultModel, d.defaultThinking = field(cfg, "model"), field(cfg, "effortLevel")
		for _, id := range []string{"sonnet", "opus", "haiku"} {
			d.add(id)
		}
		if d.defaultModel == "" {
			d.defaultModel = "sonnet"
		}
	case "gemini":
		ready = hasAuthFields(probeJSONFile(root(".gemini", "oauth_creds.json"))) || field(probeJSONFile(root(".gemini", "google_accounts.json")), "active") != "" || hasEnv("GEMINI_API_KEY", "GOOGLE_API_KEY")
		cfg := probeJSONFile(root(".gemini", "settings.json"))
		model, _ := cfg["model"].(map[string]any)
		d.defaultModel = field(model, "name")
		if d.defaultModel == "" {
			d.defaultModel = field(cfg, "model")
		}
		d.defaultThinking = strings.ToLower(field(model, "thinkingLevel"))
		d.addJSONModels(cfg["models"])
		d.addJSONModels(probeJSONFile(root(".gemini", "models.json"))["models"])
		if ready && !localOnly && len(d.models) == 0 {
			data := probeCommand(ctx, e.Executable, "models", "list", "--output-format", "json")
			d.addJSONModels(probeJSON(data)["models"])
			var rows []any
			if json.Unmarshal(data, &rows) == nil {
				d.addJSONModels(rows)
			}
		}
	case "agy":
		key, authenticated := agyCredentials(home, e.Executable)
		ready = authenticated
		data := cache.discover(ctx, key, localOnly)
		// Empty output (including timeout or network failure) must not
		// override valid local credentials. Only an explicit login error can.
		if loginError(string(data)) {
			data = nil
			ready = false
		}
		d = parseAgyModels(data)
		model, thinking := agySettings(home)
		if model != "" {
			d.defaultModel = model
		}
		if thinking != "" {
			d.defaultThinking = thinking
		}
		ready = ready || len(d.models) > 0
	case "pi":
		dir := os.Getenv("PI_CODING_AGENT_DIR")
		if dir == "" {
			dir = root(".pi", "agent")
		}
		for _, value := range probeJSONFile(filepath.Join(dir, "auth.json")) {
			if m, ok := value.(map[string]any); ok && hasAuthFields(m) {
				ready = true
			}
		}
		ready = ready || hasEnv("OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GOOGLE_API_KEY", "GEMINI_API_KEY", "OPENROUTER_API_KEY", "DEEPSEEK_API_KEY", "DASHSCOPE_API_KEY", "GROQ_API_KEY", "MISTRAL_API_KEY")
		cfg := probeJSONFile(filepath.Join(dir, "settings.json"))
		d.defaultModel, d.defaultThinking = field(cfg, "defaultModel"), field(cfg, "defaultThinkingLevel")
		if provider := field(cfg, "defaultProvider"); provider != "" && d.defaultModel != "" && !strings.Contains(d.defaultModel, "/") {
			d.defaultModel = provider + "/" + d.defaultModel
		}
		providers, _ := probeJSONFile(filepath.Join(dir, "models.json"))["providers"].(map[string]any)
		providerNames := make([]string, 0, len(providers))
		for provider := range providers {
			providerNames = append(providerNames, provider)
		}
		slices.Sort(providerNames)
		for _, provider := range providerNames {
			value := providers[provider]
			m, ok := value.(map[string]any)
			if !ok {
				continue
			}
			var models modelDiscovery
			models.addJSONModels(m["models"])
			for _, id := range models.models {
				d.add(provider + "/" + id)
			}
			key := field(m, "apiKey")
			if len(models.models) > 0 && (key != "" && piModelKeyConfigured(key) || key == "" && field(m, "baseUrl") != "") {
				ready = true
			}
		}
		if ready && !localOnly {
			for _, line := range strings.Split(string(probeCommand(ctx, e.Executable, "--list-models")), "\n") {
				columns := strings.Fields(line)
				if len(columns) >= 4 && columns[0] != "provider" && protocol.ValidAgentModelID(columns[0]) && protocol.ValidAgentModelID(columns[1]) {
					d.add(columns[0] + "/" + columns[1])
				}
			}
		}
	case "zcode":
		cfg := probeJSONFile(root(".zcode", "config.json"))
		if cfg == nil {
			cfg = probeJSONFile(root(".zcode", "settings.json"))
		}
		if cfg == nil {
			cfg = probeJSONFile(root(".config", "zcode", "config.json"))
		}
		ready = hasAuthFields(probeJSONFile(root(".zcode", "auth.json"))) || len(probeJSONFile(root(".zcode", "v2", "credentials.json"))) > 0 || hasAuthFields(cfg) || len(e.Args) > 0 || hasEnv("ZCODE_API_KEY")
		d.defaultModel, d.defaultThinking = field(cfg, "model"), field(cfg, "thinking")
		d.addJSONModels(cfg["models"])
	}
	if versions && !localOnly {
		p.Version = probeVersion.FindString(string(probeCommand(ctx, e.Executable, "--version")))
		if len(p.Version) > 64 {
			p.Version = ""
		}
	}
	if ready {
		p.Available, p.Runnable, p.Status = true, true, "available"
	}
	levels := protocol.AgentThinkingLevels(name)
	if !slices.Contains(levels, d.defaultThinking) {
		d.defaultThinking = "medium"
	}
	if !protocol.ValidAgentModelID(d.defaultModel) {
		d.defaultModel = ""
	}
	if d.defaultModel != "" && !slices.Contains(d.models, d.defaultModel) {
		family, _ := protocol.AgyVariant(d.defaultModel)
		// Settings can name a family or a variant absent from the raw list;
		// preserve the suffix for default selection without inventing levels.
		if name != "agy" || agyFamilies(d)[family] == nil {
			if len(d.models) == d.modelLimit() {
				d.models = d.models[:len(d.models)-1]
			}
			d.add(d.defaultModel)
		}
	}
	if d.defaultModel == "" && len(d.models) > 0 {
		d.defaultModel = d.models[0]
	}
	if name == "agy" {
		agyCapabilities(d, &p)
		return p
	}
	slices.Sort(d.models)
	p.DefaultModel, p.DefaultThinking = d.defaultModel, d.defaultThinking
	for _, id := range d.models {
		supported, effort := levels, d.defaultThinking
		if name == "gemini" {
			switch {
			case strings.HasPrefix(id, "gemini-3-pro"), strings.HasPrefix(id, "gemini-3.0-pro"):
				supported = []string{"low", "high"}
				if effort == "medium" {
					effort = "low"
				}
			case !strings.HasPrefix(id, "gemini-3") && !strings.HasPrefix(id, "gemini-4"):
				supported = nil
				effort = ""
			}
			if id == d.defaultModel {
				p.DefaultThinking = effort
			}
		}
		p.Models = append(p.Models, protocol.AgentModelCapability{ID: id, Name: id, IsDefault: id == d.defaultModel, SupportedThinkingLevels: supported, DefaultThinking: effort})
	}
	return p
}

var environmentKeyName = regexp.MustCompile(`^[A-Z_][A-Z0-9_]*$`)

func piModelKeyConfigured(key string) bool {
	if strings.HasPrefix(key, "$") || environmentKeyName.MatchString(key) {
		return hasEnv(strings.TrimPrefix(key, "$"))
	}
	// Pi also accepts an explicitly configured key or a local command.
	// Do not execute that command during installation probing.
	return true
}

func configuredAgents(c config) map[string]engine {
	configured := map[string]engine{}
	merge := func(engines map[string]engine) {
		if old, ok := engines["builtin_pi"]; ok {
			configured["pi"] = old
		}
		for name, e := range engines {
			if slices.Contains(externalEngines, name) {
				configured[name] = e
			}
		}
	}
	// This environment is local operator configuration, not a remote
	// dispatch field. Shared hosts must first explicitly configure their
	// sandboxed adapters; do not widen a tenant's engine set at dispatch.
	if c.shared == nil {
		var local map[string]engine
		_ = json.Unmarshal([]byte(os.Getenv("SKIFF_AGENT_CONFIG")), &local)
		merge(local)
	}
	merge(c.Engines)
	return configured
}

func reportAgentProbes(ctx context.Context, c config, localOnly bool) (*[]string, *[]protocol.AgentProbeStatus) {
	return reportAgentProbesWithCache(ctx, c, localOnly, nil)
}

func reportAgentProbesWithCache(ctx context.Context, c config, localOnly bool, cache *agyModelsCache) (*[]string, *[]protocol.AgentProbeStatus) {
	discovery := c.discovery
	if discovery == nil {
		discovery = &agentDiscovery{}
	}
	resolved, seq := discovery.scan(c)
	statuses := probeResolvedAgents(ctx, resolved, true, localOnly, cache)
	if c.DeviceType != "" {
		// A PATH-only Pi can be detected but is not a configured managed
		// adapter. Do not advertise it as ready for managed jobs.
		if _, explicit := configuredAgents(c)["pi"]; !explicit {
			for i := range statuses {
				if statuses[i].Engine == "pi" && statuses[i].Found {
					statuses[i].Available, statuses[i].Runnable = false, false
					statuses[i].Status = "unavailable"
				}
			}
		}
	}
	result := []string{}
	for _, p := range statuses {
		if p.Found {
			result = append(result, p.Engine)
		}
	}
	if ctx.Err() == nil {
		discovery.publish(seq, &result, &statuses)
	}
	return &result, &statuses
}
