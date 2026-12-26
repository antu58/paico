package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func chatHelpFixture(name string) string {
	switch name {
	case "codex":
		return "  -c, --config <key=value>\n      --disable <FEATURE>\n      --web-search <MODE> disabled\n  -s, --sandbox <MODE> read-only\n      --strict-config\n      --json\n      --ignore-user-config\n      --ignore-rules\n      --ephemeral\n      --skip-git-repo-check\n  -i, --image <FILE>..."
	case "gemini":
		return "  -p, --prompt\n      --skip-trust\n      --admin-policy\n  -o, --output-format"
	default:
		return "  -p, --print\n  --output-format\n  --verbose\n  --include-partial-messages\n  --tools <tools...>\n  --disable-slash-commands\n  --permission-mode <mode> dontAsk\n  --strict-mcp-config\n  --mcp-config\n  --setting-sources\n  --no-session-persistence\n  --input-format <format>"
	}
}

func codexFeaturesFixture() string {
	return strings.Join(codexChatDisabled, " stable false\n") + " stable false"
}

func TestHostChatCapabilities(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	isolatedAgentHome(t)
	for name, version := range map[string]string{"codex": "0.180.0", "gemini": "0.75.1", "claude": "2.1.358"} {
		t.Run(name, func(t *testing.T) {
			box := newToolbox(t.TempDir())
			e := managedEngine(name, filepath.Join(box.root, name, "v-1"))
			if e.script != "" {
				t.Setenv("GEMINI_API_KEY", "synthetic")
				writeAgentFixture(t, filepath.Dir(e.script), filepath.Base(e.script), "// fixture", 0600)
			}
			probe := func(help, features string, fail bool) bool {
				body := `#!/bin/sh
case "$1" in */gemini.js) shift;; esac
case "$*" in
 --version) echo ` + version + `; exit;;
 'login status') echo 'API key configured - ***'; exit;;
 'auth status --json') echo '{"loggedIn":true}'; exit;;
 'exec --help'|--help) echo '` + help + `';;
 'features list '*) echo '` + features + `';;
 *) exit 1;;
esac
`
				if fail {
					body += "exit 1\n"
				}
				writeManagedFixture(t, box, name, body)
				p := box.probe(t.Context(), name, false, nil)
				if !p.Runnable || p.Status != "ready" || p.Version != version {
					t.Fatal("Worker readiness lost", p)
				}
				return p.SupportsChat
			}
			help, features := chatHelpFixture(name), codexFeaturesFixture()
			if !probe(help, features, false) || probe(help, features, true) {
				t.Fatal("valid or failed capability probe misclassified")
			}
			for _, flag := range chatRequirements[name].options {
				missing := strings.Replace(help, flag, flag+"-obsolete", 1) + "\nexample " + flag
				if probe(missing, features, false) {
					t.Fatal("accepted missing", flag)
				}
			}
			for _, choice := range []string{"dontAsk", "read-only", "disabled"} {
				if strings.Contains(help, choice) && probe(strings.Replace(help, choice, "", 1)+"\n  --other "+choice, features, false) {
					t.Fatal("accepted option missing choice", choice)
				}
			}
			if name == "codex" {
				for _, bad := range []string{strings.Replace(features, "view_image", "view_image_alt", 1), strings.Replace(features, "shell_tool stable false", "shell_tool stable true", 1)} {
					if probe(help, bad, false) {
						t.Fatal("accepted missing or enabled native feature")
					}
				}
			}
		})
	}
}

// Opt in only with freshly installed, isolated managed CLIs. The real adapter
// is exercised against synthetic loopback responses, never a vendor account.
func TestHostChatInstalled(t *testing.T) {
	state := os.Getenv("PAICO_TEST_CHAT_STATE")
	if state == "" {
		t.Skip("requires an isolated managed toolbox and Node 24")
	}
	if !filepath.IsAbs(state) {
		t.Fatal("absolute state_dir required")
	}
	home := isolatedAgentHome(t)
	t.Setenv("PAICO_MANAGED_HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", home)
	box := newToolbox(state)
	for _, name := range []string{"codex", "claude", "gemini", "pi-agent", "agy"} {
		t.Run(name, func(t *testing.T) {
			e, ok := box.resolve(name)
			if !ok {
				t.Fatal("missing managed CLI")
			}
			version := managedVersion(t.Context(), e)
			chat := e.supportsChat(t.Context(), version)
			t.Logf("version=%s chat=%t", version, chat)
			if version == "" || chat != (name != "agy") {
				t.Fatal("unexpected chat admission")
			}
			if !chat {
				return
			}
			if name == "codex" {
				// Only the local login-status contract is under test. Never call
				// the vendor or use this synthetic key for inference.
				writeAgentFixture(t, home, ".codex/auth.json", `{"OPENAI_API_KEY":"synthetic"}`, 0600)
				box.checked[name] = time.Now()
				p := box.probe(t.Context(), name, false, nil)
				if !p.SupportsChat || p.Status != "ready" || !p.Runnable {
					t.Fatal("local onboarding did not admit Codex", p.Status, p.Reason)
				}
				t.Log("local synthetic login: ready, supports_chat=true")
			}
			cmd := exec.CommandContext(t.Context(), "node", "../tests/fixtures/chat/restricted-cli.mjs", name, e.Executable, e.script)
			cmd.Env = []string{"HOME=" + home, "PATH=" + os.Getenv("PATH")}
			out, err := cmd.CombinedOutput()
			t.Log(string(out))
			if err != nil {
				t.Fatal(err)
			}
		})
	}
}
