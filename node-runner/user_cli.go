package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// Profiles staged for local execution must be scrubbed from reports and removed after use.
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
