package main

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestDesktopAccountProfile(t *testing.T) {
	root := t.TempDir()
	user := strings.Repeat("a", 32)
	state := filepath.Join(root, "accounts", hash([]byte("one\x00"+user)), "node-state", user)
	c := config{StateDir: state, DeviceType: "desktop"}
	if c.desktopData() != root || !c.blockedFolder(filepath.Join(root, "accounts", hash([]byte("another")), "data")) {
		t.Fatal("sibling profile grant")
	}
	for _, id := range []string{"A", "B", "A"} {
		home := filepath.Join(root, id)
		t.Setenv("PAICO_MANAGED_HOME", home)
		t.Setenv("CODEX_HOME", filepath.Join(home, ".codex"))
		for _, kind := range []string{"codex", "agy", "gemini", "claude"} {
			env := managedEnv(engine{managed: kind})
			if managedHome() != home || !slices.Contains(env, "HOME="+home) || !slices.Contains(env, "USERPROFILE="+home) || kind == "codex" && !slices.Contains(env, "CODEX_HOME="+filepath.Join(home, ".codex")) {
				t.Fatal(kind, "profile mismatch")
			}
		}
	}
}
