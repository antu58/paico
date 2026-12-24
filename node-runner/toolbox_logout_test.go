package main

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestManagedCLICodexFirstLogin(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	isolatedAgentHome(t)
	b := newToolbox(t.TempDir())
	home := filepath.Join(filepath.Dir(b.root), "cli-home")
	t.Setenv("PAICO_MANAGED_HOME", home)
	t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
	writeAgentFixture(t, home, ".codex/auth.json", `{"fixture":true}`, 0600)
	writeAgentFixture(t, home, ".claude/.credentials.json", "sibling", 0600)
	script := `#!/bin/sh
case "$*" in
 'login status') if test -f "$CODEX_HOME/auth.json" || test -f "$CODEX_HOME/keyring-fixture"; then echo 'Logged in using ChatGPT'; else echo 'Not logged in';exit 1;fi;;
 *) if test -x "$HOME/codex"; then exec "$HOME/codex" "$@"; fi
 case "$*" in
 --version) echo 'codex-cli 0.180.0';;
 'debug models --bundled') echo 'notice' >&2; echo '{"models":[{"slug":"hidden","visibility":"hide"},{"slug":"first","visibility":"list","default_reasoning_level":"low","supported_reasoning_levels":[{"effort":"low"}]}]}';;
 esac;;
esac
`
	if exe := os.Getenv("PAICO_TEST_CODEX_BIN"); exe != "" {
		if err := os.Symlink(exe, filepath.Join(home, "codex")); err != nil {
			t.Fatal(err)
		}
	}
	writeManagedFixture(t, b, "codex", strings.ReplaceAll(script, "$HOME/codex", filepath.Join(home, "codex")))
	p := b.probe(t.Context(), "codex", false, nil)
	if !p.Available || len(p.Models) == 0 || p.DefaultModel == "" || p.DefaultModel == "hidden" || p.DefaultThinking != "low" {
		t.Fatalf("missing catalog %s %q %q", p.Status, p.DefaultModel, p.DefaultThinking)
	}
	if os.Getenv("PAICO_TEST_CODEX_BIN") != "" {
		t.Log(p.Version, p.SupportsChat, len(p.Models), p.DefaultModel)
		if !p.SupportsChat {
			t.Fatal("lost chat")
		}
	}
	writeAgentFixture(t, home, ".codex/models_cache.json", `{"models":[{"slug":"cached"}]}`, 0600)
	if p = b.probe(t.Context(), "codex", false, nil); p.DefaultModel != "cached" {
		t.Fatal("cache ignored")
	}
	if err := b.logout(t.Context(), "codex"); err != nil {
		t.Fatal(err)
	}
	if p = b.probe(t.Context(), "codex", false, nil); !p.Found || p.Available || p.Status != "needs_login" || len(p.Models) != 0 {
		t.Fatal(p)
	}
	writeAgentFixture(t, home, ".codex/keyring-fixture", "", 0600)
	if p = b.probe(t.Context(), "codex", false, nil); !p.Available || len(p.Models) == 0 {
		t.Fatal("CLI status without auth.json lost the model catalog")
	}
	if _, err := os.Stat(filepath.Join(home, ".claude/.credentials.json")); err != nil {
		t.Fatal(err)
	}
}

func TestManagedCLILogoutIsolation(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	personal := isolatedAgentHome(t)
	b := newToolbox(t.TempDir())
	home := filepath.Join(filepath.Dir(b.root), "cli-home")
	writeAgentFixture(t, personal, ".codex/auth.json", "personal", 0600)
	writeManagedFixture(t, b, "codex", "#!/bin/sh\nexit 0")
	if b.logout(t.Context(), "codex") == nil {
		t.Fatal("operator home accepted")
	}
	t.Setenv("PAICO_MANAGED_HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", filepath.Join(home, ".claude"))
	for name, files := range managedCredentials {
		writeManagedFixture(t, b, name, "#!/bin/sh\nexit 0")
		if script := b.engine(name, filepath.Join(b.root, name, "v-1")).script; script != "" {
			writeAgentFixture(t, filepath.Dir(script), filepath.Base(script), "fixture", 0600)
		}
		for _, rel := range files {
			writeAgentFixture(t, home, rel, "fixture", 0600)
		}
	}
	writeAgentFixture(t, home, ".qwen/settings.json", `{"security":{"auth":{"apiKey":"fixture"}},"model":{"name":"keep"}}`, 0600)
	for name, files := range managedCredentials {
		if err := b.logout(t.Context(), name); err != nil {
			t.Fatal(name, err)
		}
		for _, rel := range files {
			if _, err := os.Lstat(filepath.Join(home, rel)); !os.IsNotExist(err) {
				t.Fatal(name, rel)
			}
		}
		if _, ok := b.resolve(name); !ok {
			t.Fatal("uninstalled", name)
		}
	}
	if got := string(readProbeFile(filepath.Join(home, ".qwen/settings.json"))); got != `{"model":{"name":"keep"},"security":{"auth":{}}}` {
		t.Fatal("settings lost")
	}
	if err := os.Remove(filepath.Join(home, ".codex")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(personal, ".codex"), filepath.Join(home, ".codex")); err != nil {
		t.Fatal(err)
	}
	if b.logout(t.Context(), "codex") == nil {
		t.Fatal("followed symlink")
	}
	if _, err := os.Stat(filepath.Join(personal, ".codex/auth.json")); err != nil {
		t.Fatal(err)
	}
}
