package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestManagedCLIWindows(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "中文 AppData", "v-1")
	bin := filepath.Join(dir, "fixture.exe")
	cmd := exec.Command("go", "build", "-o", bin, "./testdata/managed-cli")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}

	home := isolatedAgentHome(t)
	t.Setenv("PAICO_MANAGED_HOME", home)
	t.Setenv("PATH", dir) // No global Node, just untrusted shims.
	for _, shim := range []string{"codex.cmd", "codex.ps1", "node.cmd", "npm.cmd"} {
		writeAgentFixture(t, dir, shim, "exit 1", 0700)
	}
	for name, entry := range map[string]string{
		"codex": "bin/codex.exe", "claude": "node_modules/@anthropic-ai/claude-code-win32-x64/claude.exe",
		"agy": "agy.exe", "pi-agent": "pi.exe", "opencode": "opencode.exe",
		"gemini": "@google/gemini-cli/bundle/gemini.js", "qwen": "@qwen-code/qwen-code/cli-entry.js", "kimi": "@moonshot-ai/kimi-code/dist/main.mjs",
	} {
		e := managedEngineFor(name, dir, "windows", "amd64")
		if !strings.HasSuffix(entry, ".exe") {
			if e.script != filepath.Join(dir, "node_modules", entry) {
				t.Fatal(e.script)
			}
			writeAgentFixture(t, dir, filepath.Join("node_modules", entry), "// bundled", 0600)
			entry = "runtime/node.exe"
		}
		if e.Executable != filepath.Join(dir, entry) {
			t.Fatal(name, e.Executable)
		}
		if err := os.MkdirAll(filepath.Dir(e.Executable), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.Link(bin, e.Executable); err != nil && !os.IsExist(err) {
			t.Fatal(err)
		}
		if v, err := checkManagedVersion(t.Context(), e); err != nil || v != "0.180.0" {
			t.Fatal(name, v, err)
		}
	}
	e := managedEngineFor("codex", dir, "windows", "amd64")
	help := strings.ReplaceAll(chatHelpFixture("codex"), "--json", "\x1b[1m--json\x1b[0m")
	writeAgentFixture(t, dir, "bin/help", strings.ReplaceAll(help, "\n", "\r\n"), 0600)
	writeAgentFixture(t, dir, "bin/features", strings.ReplaceAll(codexFeaturesFixture(), "\n", "\r\n"), 0600)
	if !e.supportsChat(t.Context(), "0.180.0") {
		t.Fatal("ANSI/CRLF hid a required option")
	}
	writeAgentFixture(t, dir, "bin/help", strings.ReplaceAll(help, "--json", "--json-other"), 0600)
	if e.supportsChat(t.Context(), "0.180.0") {
		t.Fatal("accepted an undeclared option")
	}

	expired, cancel := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer cancel()
	if _, err := checkManagedVersion(expired, e); err != checkFailure("self_test_timeout") {
		t.Fatal(err)
	}
	if err := os.Remove(e.Executable); err != nil {
		t.Fatal(err)
	}
	if _, err := checkManagedVersion(t.Context(), e); err != checkFailure("self_test_missing") {
		t.Fatal("fell back to a shim or leaked private path", err)
	}
}
