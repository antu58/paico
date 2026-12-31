package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Mkdir atomically creates each private directory. An existing entry must
// be a real directory before its mode is adjusted.
func ensurePrivateDirectory(path string) error {
	if err := os.Mkdir(path, 0700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return os.ErrPermission
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !opened.IsDir() || !os.SameFile(info, opened) {
		return os.ErrPermission
	}
	return f.Chmod(0700)
}

func localAccountHome(c config, id, engine string) (string, error) {
	parent, err := privateStatePath(c.StateDir, workerSessionDir(c, id), true)
	if err != nil {
		return "", err
	}
	if err = ensurePrivateDirectory(parent); err != nil {
		return "", err
	}
	home := filepath.Join(parent, "home")
	if err = ensurePrivateDirectory(home); err != nil {
		return "", err
	}
	src, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	if err = removeProfile(parent, engine); err != nil {
		return "", err
	}
	return home, copyCLIProfile(src, home, engine)
}

// Only the selected physical CLI inherits its own optional authentication.
// Never add GitHub or provider credentials to safeEnv (Git, other engines).
var cliKeys = map[string][]string{
	"copilot": {"COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN"},
	"cursor":  {"CURSOR_API_KEY"},
	"kimi":    {"KIMI_API_KEY"},
}

func isolatedCLI(engine string) bool { return cliKeys[engine] != nil }
func withCLIKeys(env []string, engine string) []string {
	for _, key := range cliKeys[engine] {
		if v := os.Getenv(key); v != "" {
			env = withEnv(env, key, v)
		}
	}
	return env
}

var cursorHelp = regexp.MustCompile(`(?i)\bcursor(?:-agent| (?:cli|agent)|\.com)\b`)

// The generic 'agent' may belong to an unrelated application. Check help in
// an empty home, with no provider, proxy, user or supervisor credentials.
func cursorSignature(path string) bool {
	home, err := os.MkdirTemp("", "paico-probe-")
	if err != nil {
		return false
	}
	defer os.RemoveAll(home)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, "--help")
	cmd.Dir = home
	cmd.Env = []string{"HOME=" + home, "USERPROFILE=" + home, "PATH=" + os.Getenv("PATH"), "SystemRoot=" + os.Getenv("SystemRoot"), "NO_OPEN_BROWSER=1"}
	configureProcess(cmd)
	cmd.WaitDelay = 100 * time.Millisecond
	var out boundedProbeOutput
	cmd.Stdout = &out
	return cmd.Run() == nil && !out.truncated && cursorHelp.Match(out.buf.Bytes())
}

var profileKey = regexp.MustCompile(`(?i)^(?:.*token|api.?key|auth|authorization|access|refresh|password|secret|client.?secret|key)$`)
var profileTOML = regexp.MustCompile(`(?m)^\s*([\w-]+)\s*=\s*["']([^"']+)["']`)
var kimiModels = regexp.MustCompile(`(?m)^\s*\[models\.["']?([^\]"']+)["']?\]`)
var copilotChoices = regexp.MustCompile(`(?i)--model\s+<[^>]+>[^()]{0,256}\(choices:\s*([^)]+)\)`)
var copilotModel = regexp.MustCompile(`"([\w.+-]+)"`)
var cursorModel = regexp.MustCompile(`(?m)^\s*(?:[•*]\s*)?([\w.+-]+)\s+(?:-|–|—)\s+.+$`)

func profileSecrets(rel string, b []byte) []string {
	var secrets []string
	if strings.HasSuffix(rel, "/device_id") {
		return []string{strings.TrimSpace(string(b))}
	}
	if strings.HasSuffix(rel, ".toml") {
		for _, m := range profileTOML.FindAllStringSubmatch(string(b), -1) {
			if profileKey.MatchString(m[1]) && !(m[1] == "key" && strings.HasPrefix(m[2], "oauth/")) {
				secrets = append(secrets, m[2])
			}
		}
		return secrets
	}
	var v any
	if json.Unmarshal(b, &v) != nil {
		return nil
	}
	var visit func(any, bool)
	visit = func(value any, private bool) {
		switch x := value.(type) {
		case string:
			if private && strings.TrimSpace(x) != "" {
				secrets = append(secrets, strings.TrimSpace(x))
			}
		case map[string]any:
			for key, child := range x {
				value, scalar := child.(string)
				if key == "key" && x["storage"] != nil && strings.HasPrefix(value, "oauth/") {
					continue
				}
				visit(child, private || scalar && profileKey.MatchString(key) || strings.HasSuffix(strings.ToLower(key), "tokens"))
			}
		case []any:
			for _, child := range x {
				visit(child, private)
			}
		}
	}
	visit(v, false)
	return secrets
}

func copyCLIProfile(src, home, engine string) error {
	if engine == "agy" {
		return stageAgyProfile(src, home)
	}
	for _, rel := range cliProfiles[engine] {
		data, err := readPrivateState(src, filepath.Join(src, rel), 2<<20)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err = writePrivateFile(home, filepath.Join(home, rel), data); err != nil {
			return err
		}
	}
	return nil
}

func probeIsolatedCLI(ctx context.Context, home, name, exe string, localOnly, managed bool) (modelDiscovery, bool) {
	var d modelDiscovery
	ready := !managed && hasEnv(cliKeys[name]...)
	var env []string
	if !managed {
		env = withCLIKeys(nil, name)
	}
	clean := newWorkerSummary(name, env, "")
	for _, rel := range cliProfiles[name] {
		if managed && !strings.HasPrefix(rel, ".kimi-code/") {
			continue
		}
		b, err := readPrivateState(home, filepath.Join(home, rel), 2<<20)
		if err != nil {
			continue
		}
		secrets := profileSecrets(rel, b)
		clean.secrets = append(clean.secrets, secrets...)
		ready = ready || len(secrets) > 0 && !strings.HasSuffix(rel, "/device_id")
		if strings.HasSuffix(rel, ".toml") {
			for _, m := range profileTOML.FindAllStringSubmatch(string(b), -1) {
				if m[1] == "default_model" {
					d.defaultModel = m[2]
				}
			}
			for _, m := range kimiModels.FindAllStringSubmatch(string(b), -1) {
				d.add(m[1])
			}
			continue
		}
		cfg := probeJSON(b)
		model, _ := cfg["model"].(map[string]any)
		if d.defaultModel == "" {
			d.defaultModel = progressFirst(field(cfg, "default_model"), field(cfg, "model"), field(model, "modelId"), field(model, "id"))
		}
		d.addJSONModels(cfg["models"])
		var rows []any
		if json.Unmarshal(b, &rows) == nil {
			d.addJSONModels(rows)
		}
		if models, ok := cfg["models"].(map[string]any); ok && name == "kimi" {
			ids := make([]string, 0, len(models))
			for id := range models {
				ids = append(ids, id)
			}
			slices.Sort(ids)
			for _, id := range ids {
				d.add(id)
			}
		}
	}
	if ready && !localOnly && name == "copilot" && len(d.models) == 0 {
		if help := copilotChoices.FindSubmatch(probeAccountCommand(ctx, exe, name, "--help")); help != nil {
			for _, m := range copilotModel.FindAllSubmatch(help[1], -1) {
				d.add(string(m[1]))
			}
		}
	}
	if ready && !localOnly && name == "cursor" {
		data := probeAccountCommand(ctx, exe, name, "--list-models")
		if loginError(string(data)) {
			ready = false
		}
		d.addJSONModels(probeJSON(data)["models"])
		var rows []any
		if json.Unmarshal(data, &rows) == nil {
			d.addJSONModels(rows)
		}
		for _, m := range cursorModel.FindAllStringSubmatch(string(data), -1) {
			d.add(m[1])
		}
	}
	d.models = slices.DeleteFunc(d.models, func(id string) bool { return clean.redactCredentials(id) != id })
	if !ready {
		return modelDiscovery{}, false
	}
	if clean.redactCredentials(d.defaultModel) != d.defaultModel || len(d.models) > 0 && !slices.Contains(d.models, d.defaultModel) {
		d.defaultModel = ""
	}
	if managed && d.defaultModel == "" {
		return modelDiscovery{}, false
	}
	if len(d.models) == 0 && d.defaultModel == "" {
		d.defaultModel = "auto"
		if name == "kimi" {
			d.defaultModel = "default"
		}
	}
	return d, ready
}
