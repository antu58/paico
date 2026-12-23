package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

// Only the supervisor can read the credential volume. Workers receive a
// per-turn copy, never the source directory, a sibling or a provider API key.
var cliProfiles = map[string][]string{
	"copilot": {".copilot/config.json", ".copilot/settings.json", ".copilot/hosts.json", ".copilot/apps.json", ".copilot/oauth.json", ".copilot/auth.json", ".copilot/credentials.json", ".copilot/models.json"},
	"cursor":  {".config/cursor/auth.json", ".config/cursor/cli-config.json", ".config/cursor/credentials.json", ".config/cursor/models.json", ".cursor/auth.json", ".cursor/cli-config.json", ".cursor/credentials.json", ".cursor/models.json"},
	"kimi":    {".kimi/credentials/kimi-code.json", ".kimi/device_id", ".kimi/credentials.json", ".kimi/oauth.json", ".kimi/config.toml", ".kimi/config.json", ".kimi-code/credentials/kimi-code.json", ".kimi-code/device_id", ".kimi-code/credentials.json", ".kimi-code/oauth.json", ".kimi-code/config.toml", ".kimi-code/config.json"},
	"codex":   {".codex/auth.json", ".codex/config.toml"},
	"claude":  {".claude/.credentials.json", ".claude.json"},
	"gemini":  {".gemini/oauth_creds.json", ".gemini/google_accounts.json", ".gemini/settings.json"},
	"agy":     agyFiles,
	"zcode":   {".zcode/auth.json", ".zcode/v2/credentials.json", ".zcode/v2/credential-source", ".zcode/v2/credential-secret", ".zcode/v2/selection.json", ".zcode/config.json", ".zcode/settings.json", ".config/zcode/config.json"},
}

func removeProfile(state, engine string) error {
	paths := cliProfiles[engine]
	if engine == "agy" {
		paths = append(append([]string(nil), paths...), ".gemini/settings.json")
	}
	for _, rel := range paths {
		file, err := privateStatePath(state, filepath.Join(state, "home", rel), false)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if err = os.Remove(file); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return nil
}

func cliHomesRoot() string {
	if root := os.Getenv("SKIFF_USER_CLI_HOMES_DIR"); root != "" {
		return root
	}
	return "/data/user-cli-homes"
}

func prepareUserHome(c config, j protocol.Job) (string, error) {
	invalid := errors.New("invalid CLI profile")
	if c.shared == nil || j.AuthKind != "cli_login" || !validID.MatchString(c.UserID) || j.UserID != c.UserID || cliProfiles[j.Engine] == nil {
		return "", invalid
	}
	root := cliHomesRoot()
	if !filepath.IsAbs(root) || filepath.Clean(root) != root || root == "/" {
		return "", invalid
	}
	owner := c.UserID
	if j.Engine == "agy" {
		owner = protocol.ProviderPool
	}
	src := filepath.Join(root, owner, j.Engine)
	if real, err := filepath.EvalSymlinks(src); err != nil || real != src {
		return "", invalid
	}
	for _, dir := range []string{root, filepath.Dir(src), src} {
		st, err := os.Lstat(dir)
		if err != nil || !st.IsDir() || st.Mode().Perm()&0077 != 0 {
			return "", invalid
		}
	}
	if err := removeProfile(c.StateDir, j.Engine); err != nil {
		return "", invalid
	}
	home := filepath.Join(c.StateDir, "home")
	if j.Engine == "agy" {
		if _, err := privateStatePath(c.StateDir, filepath.Join(home, agyUnified), true); err != nil {
			return "", invalid
		}
		if err := stageAgyProfile(src, home, true); err != nil {
			_ = removeProfile(c.StateDir, j.Engine)
			return "", invalid
		}
		return home, nil
	}
	found := false
	for _, rel := range cliProfiles[j.Engine] {
		b, err := readPrivateState(src, filepath.Join(src, rel), 2<<20)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return "", invalid
		}
		if isolatedCLI(j.Engine) {
			found = found || len(profileSecrets(rel, b)) > 0 && !strings.HasSuffix(rel, "/device_id")
		} else if len(b) > 0 && (strings.HasSuffix(rel, "/auth.json") || strings.HasSuffix(rel, "credentials.json") || strings.HasSuffix(rel, "/oauth_creds.json") || strings.HasSuffix(rel, "/antigravity-oauth-token") || rel == ".claude.json" || j.Engine == "zcode" && strings.HasSuffix(rel, "/config.json")) {
			found = true
		}
		if j.Engine == "gemini" && rel == ".gemini/settings.json" {
			continue
		}
		dst, err := privateStatePath(c.StateDir, filepath.Join(home, rel), true)
		if err != nil {
			return "", invalid
		}
		f, err := os.OpenFile(dst, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return "", invalid
		}
		_, err = f.Write(b)
		closeErr := f.Close()
		if err != nil || closeErr != nil {
			return "", invalid
		}
	}
	if !found {
		return "", invalid
	}
	if j.Engine == "gemini" {
		settings := map[string]any{"security": map[string]any{"auth": map[string]string{"selectedType": "oauth-personal"}}}
		if j.Thinking != "" {
			settings["modelConfigs"] = map[string]any{"overrides": []any{map[string]any{"match": map[string]string{"model": j.Model}, "modelConfig": map[string]any{"generateContentConfig": map[string]any{"thinkingConfig": map[string]string{"thinkingLevel": strings.ToUpper(j.Thinking)}}}}}}
		}
		b, _ := json.Marshal(settings)
		if err := os.WriteFile(filepath.Join(home, ".gemini/settings.json"), b, 0600); err != nil {
			return "", invalid
		}
	}
	return home, nil
}

func cliSecrets(home, engine string) []string {
	var secrets []string
	for _, rel := range managedTools[engine].authFiles {
		if b, err := readPrivateState(home, filepath.Join(home, rel), 2<<20); err == nil {
			secrets = append(secrets, profileSecrets(rel, b)...)
		}
	}
	for _, rel := range cliProfiles[engine] {
		b, err := readPrivateState(home, filepath.Join(home, rel), 2<<20)
		if err != nil {
			continue
		}
		if isolatedCLI(engine) {
			secrets = append(secrets, profileSecrets(rel, b)...)
			continue
		}
		if engine == "agy" {
			secrets = append(secrets, profileSecrets(rel, b)...)
			if rel == agyUnified || strings.HasSuffix(rel, "oauth-token") {
				var raw string
				if json.Unmarshal(b, &raw) == nil {
					secrets = append(secrets, strings.TrimSpace(raw))
				}
			}
		}
		if rel == agyUnified || strings.HasSuffix(rel, "oauth-token") || strings.HasSuffix(rel, "/credential-secret") {
			secrets = append(secrets, strings.TrimSpace(string(b)))
		}
		dec := json.NewDecoder(strings.NewReader(string(b)))
		for len(secrets) < 256 {
			v, err := dec.Token()
			if err != nil {
				break
			}
			if s, ok := v.(string); ok && len(s) >= 12 {
				secrets = append(secrets, s)
			}
		}
	}
	return secrets
}
