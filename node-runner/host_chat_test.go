package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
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

func TestCodexChatProbeCache(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal(err)
	}
	module, err := filepath.Abs("../runtime/bot-runtime/host.mjs")
	if err != nil {
		t.Fatal(err)
	}
	home := isolatedAgentHome(t)
	b := newToolbox(home)
	file := filepath.Join(home, "calls")
	body := `#!/bin/sh
record() { echo "$1" >> "` + file + `"; }
case "$1" in
 --version) record version; echo 0.180.0;;
 login)
  record login
  if test -f "` + home + `/signed-out"; then echo 'Not logged in'; exit 1; fi
  echo 'Logged in using ChatGPT';;
 app-server)
  if test "$2" = --help; then
    record permission
    test -f "` + home + `/no-approval" || echo '--listen stdio://'
    exit
  fi
  record chat
  read -r init
  echo '{"id":1,"result":{}}'
  read -r ready
  read -r start
  echo '{"id":2,"result":{"thread":{"id":"t"}}}'
  read -r turn
  echo '{"id":3,"result":{"turn":{"id":"r"}}}'
  echo '{"method":"item/completed","params":{"threadId":"t","turnId":"r","item":{"type":"agentMessage","id":"a","text":"done"}}}'
  echo '{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"r","status":"completed"}}}' ;;
 features) record features; echo '` + codexFeaturesFixture() + `';;
 exec)
  test "$2" = --help || exit 1
  record help; echo '` + chatHelpFixture("codex") + `';;
 *) exit 1;;
esac
`
	writeManagedFixture(t, b, "codex", body)
	ctx := t.Context()
	count := func(name string) int {
		t.Helper()
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		return strings.Count(string(data), name+"\n")
	}
	staticProbes := func() int { return count("version") + count("help") + count("features") }
	p := b.probe(ctx, "codex", false, nil)
	if !p.SupportsChat || len(p.Permissions) == 0 || staticProbes() != 3 {
		t.Fatal("cold probe did not establish all capabilities", p.Status, p.Reason, staticProbes())
	}
	c := config{UserID: "owner", StateDir: home, HostNode: node, HostModule: module, toolbox: b, discovery: &agentDiscovery{probes: &[]protocol.AgentProbeStatus{p}}}
	d := protocol.TurnStartPayload{BotID: "pai", SessionID: "one", TurnEngine: protocol.TurnEngine{Engine: "codex"}, Origin: "owner_workbench", MemoryMode: "read_write", Input: []byte(`{"message":"hello"}`), AllowedTools: []string{}}
	for range 2 {
		got, err := c.runChat(ctx, d, "", nil, func(string) {}, nil)
		if err != nil || got != "done" {
			t.Fatalf("chat failed: %v, %q", err, got)
		}
	}
	t.Logf("cold static calls 3, two warm turns %d, actual runs %d", staticProbes()-3, count("chat"))
	if staticProbes() != 3 || count("chat") != 2 {
		t.Error("re-probed unchanged installation")
	}
	writeAgentFixture(t, home, "no-approval", "", 0600)
	next := b.probe(ctx, "codex", false, nil)
	if !next.SupportsChat || len(next.Permissions) > 0 || count("permission") != 2 {
		t.Fatal("permission reused")
	}
	writeAgentFixture(t, home, "signed-out", "", 0600)
	signedOut := b.probe(ctx, "codex", false, nil)
	if signedOut.Available || signedOut.SupportsChat || count("login") != 3 {
		t.Fatal("login reused")
	}
	if staticProbes() != 3 {
		t.Error("periodic scan repeated static tests")
	}
	c.discovery.probes = &[]protocol.AgentProbeStatus{signedOut}
	if _, err := c.runChat(ctx, d, "", nil, func(string) {}, nil); err == nil {
		t.Fatal("admitted after logout")
	}
	if err := os.Remove(filepath.Join(home, "signed-out")); err != nil {
		t.Fatal(err)
	}
	c.discovery.probes = &[]protocol.AgentProbeStatus{b.probe(ctx, "codex", false, nil)}
	// A new slot, even with identical content, must establish its own proof.
	before := staticProbes()
	exe := managedEngine("codex", filepath.Join(b.root, "codex", "v-2")).Executable
	writeAgentFixture(t, filepath.Dir(exe), filepath.Base(exe), body, 0700)
	writeAgentFixture(t, b.root, "codex/current", "v-2\nv-1", 0600)
	if _, err := c.runChat(ctx, d, "", nil, func(string) {}, nil); err != nil || staticProbes() != before+3 {
		t.Fatal("slot change did not invalidate proof", err)
	}
	if err := os.Chmod(exe, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := c.runChat(ctx, d, "", nil, func(string) {}, nil); err == nil {
		t.Fatal("permission loss ignored")
	}
	writeAgentFixture(t, filepath.Dir(exe), "replacement", strings.Replace(body, "0.180.0", "0.178.0", 1), 0700)
	if err := os.Rename(filepath.Join(filepath.Dir(exe), "replacement"), exe); err != nil {
		t.Fatal(err)
	}
	if _, err := c.runChat(ctx, d, "", nil, func(string) {}, nil); err == nil {
		t.Fatal("replaced executable reused prior capabilities")
	}
}
