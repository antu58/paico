package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Only credentials owned by this CLI. In particular, Agy may discover Gemini
// OAuth files on a personal machine, but must never sign Gemini out.
var managedCredentials = map[string][]string{
	"codex":    {".codex/auth.json", ".codex/models_cache.json"},
	"claude":   {".claude/.credentials.json"},
	"gemini":   {".gemini/oauth_creds.json", ".gemini/google_accounts.json"},
	"agy":      {agySession, agyUnified, agyTokenFile, ".gemini/antigravity-cli/jetski-standalone-oauth-token", ".config/antigravity/antigravity-oauth-token"},
	"pi-agent": {".pi/agent/auth.json"},
	"opencode": {".local/share/opencode/auth.json"},
	"qwen":     {".qwen/oauth_creds.json", ".qwen/subscription_credentials.json"},
	"kimi":     {".kimi-code/credentials/kimi-code.json", ".kimi-code/credentials.json", ".kimi-code/oauth.json"},
}

func (b *toolbox) logout(ctx context.Context, name string) error {
	lock, err := b.lockPackage(name)
	if err != nil {
		return err
	}
	defer lock.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.resolve(name)
	if !ok || managedCredentials[name] == nil {
		return errPackage
	}
	if name == "pi-agent" {
		b.pi.invalidate("", "")
	}
	for path := range b.pins {
		if inside(filepath.Join(b.root, name), path) {
			return errors.New("busy")
		}
	}
	root := filepath.Dir(b.root)
	home := filepath.Join(root, "cli-home")
	// Standalone runners can inherit the operator's HOME. Never fall back to it.
	if e.home == "" {
		actual, err := filepath.EvalSymlinks(os.Getenv("PAICO_MANAGED_HOME"))
		if err != nil || actual != home {
			return errPackage
		}
	}
	var remove []string
	for _, rel := range managedCredentials[name] {
		path, err := privateStatePath(root, filepath.Join(home, rel), false)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		info, err := os.Lstat(path)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return errPackage
		}
		remove = append(remove, path)
	}
	if name == "claude" {
		// Claude's macOS Keychain service is scoped by CLAUDE_CONFIG_DIR.
		dir, err := filepath.EvalSymlinks(os.Getenv("CLAUDE_CONFIG_DIR"))
		if err != nil || dir != filepath.Join(home, ".claude") {
			return errPackage
		}
		if _, err := managedCommand(ctx, e, "auth", "logout"); err != nil {
			return err
		}
	}
	if name == "qwen" || name == "pi-agent" || name == "kimi" {
		if err := clearManagedKeys(root, home, name); err != nil {
			return err
		}
	}
	for _, path := range remove {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

// API-key login stores keys alongside model preferences. Keep the latter.
func clearManagedKeys(root, home, name string) error {
	for _, rel := range map[string][]string{"qwen": {".qwen/settings.json"}, "pi-agent": {".pi/agent/models.json"}, "kimi": {".kimi-code/config.json", ".kimi-code/config.toml"}}[name] {
		path := filepath.Join(home, rel)
		data, err := readPrivateState(root, path, 2<<20)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		changed := false
		if strings.HasSuffix(rel, ".toml") {
			data = profileTOML.ReplaceAllFunc(data, func(line []byte) []byte {
				if len(profileSecrets(rel, line)) == 0 {
					return line
				}
				changed = true
				return nil
			})
		} else {
			var cfg map[string]any
			if err = json.Unmarshal(data, &cfg); err != nil {
				return err
			}
			var clear func(any)
			clear = func(v any) {
				switch row := v.(type) {
				case map[string]any:
					for k, child := range row {
						if s, ok := child.(string); ok && profileKey.MatchString(k) && !strings.HasPrefix(s, "oauth/") {
							delete(row, k)
							changed = true
						} else {
							clear(child)
						}
					}
				case []any:
					for _, child := range row {
						clear(child)
					}
				}
			}
			clear(cfg)
			if changed {
				data, err = json.Marshal(cfg)
				if err != nil {
					return err
				}
			}
		}
		if changed {
			if err := writePrivateFile(root, path, data); err != nil {
				return err
			}
		}
	}
	return nil
}
