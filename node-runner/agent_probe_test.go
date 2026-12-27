package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func probeAgents(ctx context.Context, configured map[string]engine, versions, localOnly bool) []protocol.AgentProbeStatus {
	resolved := make(map[string]engine, len(externalEngines))
	for _, name := range externalEngines {
		if e, ok := discoverEngine(configured, name, localOnly); ok {
			resolved[name] = e
		}
	}
	return probeResolvedAgents(ctx, externalEngines, resolved, versions, localOnly, nil, nil)
}

func probeAgentWithCache(ctx context.Context, configured map[string]engine, name string, versions, localOnly bool, cache *agyModelsCache) protocol.AgentProbeStatus {
	e, _ := discoverEngine(configured, name, localOnly)
	return probeResolvedAgent(ctx, e, name, versions, localOnly, cache)
}

func isolatedAgentHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	for _, key := range []string{"CODEX_HOME", "SKIFF_AGENT_CONFIG", "OPENAI_API_KEY", "ANTHROPIC_API_KEY", "GOOGLE_API_KEY", "GEMINI_API_KEY", "OPENROUTER_API_KEY", "DEEPSEEK_API_KEY", "DASHSCOPE_API_KEY", "GROQ_API_KEY", "MISTRAL_API_KEY", "ZCODE_API_KEY", "COPILOT_GITHUB_TOKEN", "GH_TOKEN", "GITHUB_TOKEN", "CURSOR_API_KEY", "KIMI_API_KEY"} {
		t.Setenv(key, "")
	}
	return home
}

func writeAgentFixture(t *testing.T, home, file, content string, mode os.FileMode) {
	t.Helper()
	path := filepath.Join(home, file)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), mode); err != nil {
		t.Fatal(err)
	}
}

func TestProbeAgentThreeStatesAndCapabilities(t *testing.T) {
	home := isolatedAgentHome(t)
	dir := filepath.Join(home, "bin")
	t.Setenv("PATH", dir)
	check := func(status string) []protocol.AgentProbeStatus {
		t.Helper()
		rows := probeAgents(context.Background(), nil, true, false)
		if len(rows) != len(externalEngines) {
			t.Fatalf("expected all probes: %+v", rows)
		}
		for _, p := range rows {
			if slices.Contains([]string{"pi-agent", "opencode", "qwen"}, p.Engine) {
				if p.Found || p.Status != "not_installed" {
					t.Fatalf("managed-only engine used PATH: %+v", p)
				}
				continue
			}
			if p.Status != status || p.Found != (status != "not_installed") || p.Runnable != (status == "available") || p.Available != p.Runnable || p.Reason != "" {
				t.Fatalf("unexpected probe: %+v", p)
			}
			if p.Found && p.Version != "1.2.3" {
				t.Fatalf("missing executable version: %+v", p)
			}
		}
		return rows
	}
	check("not_installed")
	for _, name := range externalEngines {
		writeAgentFixture(t, home, "bin/"+fixtureCLIName(name), "#!/bin/sh\ncase \"$1\" in --version) printf 'fixture 1.2.3\\n';; models) if [ -f \"$HOME/agy-ready\" ]; then printf '%s\\n' '{\"models\":[\"gemini-fixture\",\"claude-fixture\"],\"default_model\":\"gemini-fixture\",\"default_thinking\":\"xhigh\"}'; else printf 'not logged in\\n'; fi;; esac\n", 0700)
	}
	check("unavailable")
	seedAccountCLIs(t, home)
	for file, content := range map[string]string{
		".codex/auth.json":                      `{"tokens":{"access_token":"fixture-private"}}`,
		".codex/config.toml":                    "model = \"codex-fixture\" # comment\nmodel_reasoning_effort = 'xhigh'\n[projects.fixture]\nmodel = 'ignore'\n",
		".codex/models_cache.json":              `{"models":[{"slug":"codex-fixture"},{"slug":"codex-second"}]}`,
		".claude/.credentials.json":             `{"claudeAiOauth":{"accessToken":"fixture-private"}}`,
		".claude/settings.json":                 `{"model":"opus","effortLevel":"max"}`,
		".gemini/antigravity-cli/settings.json": `{"model":"gemini-fixture"}`,
		"agy-ready":                             "yes",
		".gemini/oauth_creds.json":              `{"refresh_token":"synthetic"}`,
		".gemini/settings.json":                 `{"model":{"name":"gemini-3-flash"},"models":["gemini-3-flash","gemini-4-pro"]}`,
		".zcode/config.json":                    `{"apiKey":"fixture-private","model":"zcode-fixture","thinking":"high","models":["zcode-fixture","zcode-second"]}`,
	} {
		writeAgentFixture(t, home, file, content, 0600)
	}
	rows := check("available")
	defaults := map[string][2]string{"copilot": {"gpt-mini", ""}, "cursor": {"auto", ""}, "kimi": {"kimi-code/flash", ""}, "gemini": {"gemini-3-flash", ""}, "codex": {"codex-fixture", ""}, "claude": {"opus", "max"}, "agy": {"gemini-fixture", "xhigh"}, "zcode": {"zcode-fixture", "high"}}
	for _, p := range rows {
		if !p.Found {
			continue
		}
		if [2]string{p.DefaultModel, p.DefaultThinking} != defaults[p.Engine] || len(p.Models) < 2 {
			t.Fatalf("capabilities missing: %+v", p)
		}
		count := 0
		for _, m := range p.Models {
			var levels []string
			effort := p.DefaultThinking
			switch p.Engine {
			case "agy":
				levels = protocol.AgyVariantLevels()
			case "zcode":
				levels = []string{"off", "low", "medium", "high", "max"}
				if !m.IsDefault {
					effort = "medium"
				}
			case "claude":
				switch m.ID {
				case "sonnet":
					levels, effort = []string{"low", "medium", "high"}, "medium"
				case "opus":
					levels = []string{"low", "medium", "high", "max"}
				case "haiku":
					levels, effort = nil, ""
				}
			}
			if !slices.Equal(m.SupportedThinkingLevels, levels) || m.DefaultThinking != effort {
				t.Fatalf("wrong model capabilities: %+v", m)
			}
			if m.IsDefault {
				count++
				if m.ID != p.DefaultModel {
					t.Fatal("incorrect default model")
				}
			}
		}
		if count != 1 {
			t.Fatalf("expected one default: %+v", p)
		}
	}
	detected, statuses := reportAgentProbes(context.Background(), config{}, false)
	if len(*detected) != len(defaults) {
		t.Fatalf("detected: %+v", *detected)
	}
	local, _ := json.Marshal(rows)
	wire, _ := json.Marshal(statuses)
	if string(local) != string(wire) {
		t.Fatalf("probe mismatch: %s vs %s", local, wire)
	}
	for _, forbidden := range []string{home, "fixture-private", `"path"`, `"command"`} {
		if strings.Contains(string(wire), forbidden) {
			t.Fatalf("probe leaked %q", forbidden)
		}
	}
	// The existing receive-directory default remains independent of probes.
	c := config{}
	t.Setenv("SKIFF_RECEIVED_DIR", "")
	if err := deviceConfig(&c); err != nil || c.ReceivedDir != filepath.Join(home, "Downloads") {
		t.Fatalf("receive directory: %+v %v", c, err)
	}
}

func TestAgyAdapterArgumentsAndExecution(t *testing.T) {
	home := isolatedAgentHome(t)
	writeAgentFixture(t, home, "agy", "#!/bin/sh\nprintf '%s\\n' \"$@\"\n", 0700)
	const ref = "fixture-conversation"
	for _, tc := range []struct {
		model, thinking, session string
		flags                    []string
	}{
		{"gemini-fixture", "max", "", []string{"--model", "gemini-fixture", "--effort", "max"}},
		{"gemini-4-neon-high", "", "", []string{"--model", "gemini-4-neon-high", "--effort", "high"}},
		{"gemini-4-neon-high", "medium", ref, []string{"--resume", ref, "--model", "gemini-4-neon-high", "--effort", "high"}},
		{"gemini-pro-orchestrator-neon", "medium", "", []string{"--model", "gemini-pro-orchestrator-neon"}},
		{"", "", "", nil},
	} {
		args := executionArguments(protocol.Job{Engine: "agy", Model: tc.model, Thinking: tc.thinking, Task: "fixture", SessionRef: tc.session}, engine{})
		want := append([]string{"--output-format", "stream-json", "--dangerously-skip-permissions"}, tc.flags...)
		if !slices.Equal(args[:len(args)-1], want) || args[len(args)-1] != "--input-format=stream-json" {
			t.Fatalf("agy args: %q", args)
		}
		cmd := exec.Command(filepath.Join(home, "agy"), args...)
		cmd.Dir = home
		cmd.Env = []string{"HOME=" + home}
		output, err := cmd.Output()
		if err != nil || !strings.HasPrefix(string(output), strings.Join(want, "\n")+"\n--input-format=stream-json") {
			t.Fatalf("agy command: %s %v", output, err)
		}
	}
}

func TestAgyPublishedThinking(t *testing.T) {
	d := parseAgyModels([]byte(`{"models":["family-low","family-high","plain","gemini-pro-orchestrator-high"],"default_model":"family","default_thinking":"low"}`))
	for _, tc := range []struct{ model, raw, effort string }{
		{"family", "family-low", "low"},
		{"plain", "plain", ""},
		{"gemini-pro-orchestrator-high", "gemini-pro-orchestrator-high", ""},
	} {
		if raw, effort := agyModelArguments(tc.model, "", d); raw != tc.raw || effort != tc.effort {
			t.Errorf("%s: %s %s", tc.model, raw, effort)
		}
	}
}

func TestAgyProbeCredentials(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	writeAgentFixture(t, home, "agy", "#!/bin/sh\nexit 1\n", 0700)
	const token = ".gemini/antigravity-cli/antigravity-oauth-token"
	for _, tc := range []struct {
		token string
		ready bool
	}{
		{"\n \t", false}, {"{}", false}, {`" "`, false},
		{`{"auth":{"access_token":"fixture"}}`, true}, {`{"auth":"fixture"}`, true},
		{"  raw-fixture-token\n", true}, {`"json-token"`, true},
	} {
		writeAgentFixture(t, home, token, tc.token, 0600)
		p := probeAgentWithCache(context.Background(), nil, "agy", false, false, nil)
		if !p.Found || p.Available != tc.ready || p.Runnable != tc.ready || (p.Status == "available") != tc.ready {
			t.Fatalf("unexpected credential readiness (%v): %+v", tc.ready, p)
		}
	}
	writeAgentFixture(t, home, token, " ", 0600)
	for _, path := range []string{".gemini/oauth_creds.json", ".gemini/credentials.json"} {
		writeAgentFixture(t, home, path, `{"refresh_token":"fixture"}`, 0600)
		if p := probeAgentWithCache(context.Background(), nil, "agy", false, false, nil); !p.Available {
			t.Fatalf("legacy credential not recognized: %+v", p)
		}
		if err := os.Remove(filepath.Join(home, path)); err != nil {
			t.Fatal(err)
		}
	}
	for _, key := range []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"} {
		t.Setenv(key, "fixture")
		if p := probeAgentWithCache(context.Background(), nil, "agy", false, false, nil); !p.Available {
			t.Fatalf("API key not recognized: %+v", p)
		}
		t.Setenv(key, "")
	}
}

func TestAgySlowTSVModels(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	writeAgentFixture(t, home, "agy", `#!/bin/sh
case "$1" in
models)
  /bin/sleep 2.2
  printf 'Fetching available models...\n' >&2
  printf '%s\n' 'Fetching available models...' 'gemini-invalid..id	Invalid ID' 'gemini-4-neon-high	Gemini 4 Neon (High)' 'gemini-4-neon-LOW	Gemini 4 Neon (low)' 'claude-opus-5-5-low	Claude Opus 5.5 (Low)' 'gpt-fixture	GPT Fixture' 'gemini-pro-orchestrator-neon	Orchestrator (Neon)'
  ;;
--version) printf 'agy 1.5.25\n';;
esac
`, 0700)
	p := probeAgentWithCache(context.Background(), nil, "agy", true, false, nil)
	if !p.Found || !p.Available || !p.Runnable || p.Status != "available" || p.Version != "1.5.25" || p.DefaultModel != "gemini-4-neon" || p.DefaultThinking != "high" || len(p.Models) != 4 {
		t.Fatalf("slow TSV discovery failed: %+v", p)
	}
	for _, m := range p.Models {
		switch m.ID {
		case "gemini-4-neon":
			if m.Name != "Gemini 4 Neon" || !m.IsDefault || m.DefaultThinking != "high" || !slices.Equal(m.SupportedThinkingLevels, []string{"low", "high"}) {
				t.Fatal(m)
			}
		case "claude-opus-5-5":
			if m.Name != "Claude Opus 5.5" || m.IsDefault || m.DefaultThinking != "low" || !slices.Equal(m.SupportedThinkingLevels, []string{"low"}) {
				t.Fatal(m)
			}
		case "gpt-fixture":
			if m.Name != "GPT Fixture" || !slices.Equal(m.SupportedThinkingLevels, protocol.AgyVariantLevels()) {
				t.Fatal(m)
			}
		case "gemini-pro-orchestrator-neon":
			if m.Name != "Orchestrator (Neon)" || len(m.SupportedThinkingLevels) != 0 || m.DefaultThinking != "" {
				t.Fatal(m)
			}
		default:
			t.Fatalf("unexpected model: %+v", m)
		}
	}
}

func TestAgyCachedVariantArguments(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	writeAgentFixture(t, home, "agy", `#!/bin/sh
if [ "$1" = models ]; then
  printf '%s\n' '{"models":[{"id":"gemini-4-neon-high","name":"Gemini 4 Neon (High)","is_default":true},{"id":"gemini-4-neon-LOW","name":"Gemini 4 Neon (low)"},{"id":"gemini-pro-orchestrator-high"},{"id":"gpt-fixture"}]}'
fi
`, 0700)
	cache := &agyModelsCache{}
	p := probeAgentWithCache(context.Background(), nil, "agy", false, false, cache)
	if p.DefaultModel != "gemini-4-neon" || p.DefaultThinking != "high" || len(p.Models) != 3 {
		t.Fatal(p)
	}
	e := engine{Executable: filepath.Join(home, "agy")}
	d := cache.executionDiscovery(e.Executable)
	for _, tc := range []struct{ model, thinking, raw, effort string }{
		{"gemini-4-neon", "high", "gemini-4-neon-high", "high"},
		{"gemini-4-neon", "low", "gemini-4-neon-LOW", "low"},
		{"gemini-4-neon", "", "gemini-4-neon-high", "high"},
		{"gemini-4-neon-high", "", "gemini-4-neon-high", "high"},
		{"gemini-4-neon-high", "low", "gemini-4-neon-LOW", "low"},
		{"gemini-4-neon-high", "medium", "gemini-4-neon-high", "high"},
		{"gpt-fixture", "high", "gpt-fixture", "high"},
		{"gemini-pro-orchestrator-high", "high", "gemini-pro-orchestrator-high", ""},
	} {
		args := executionArguments(protocol.Job{Engine: "agy", Model: tc.model, Thinking: tc.thinking}, e, d)
		want := []string{"--output-format", "stream-json", "--dangerously-skip-permissions", "--model", tc.raw}
		if tc.effort != "" {
			want = append(want, "--effort", tc.effort)
		}
		if !slices.Equal(args[:len(args)-1], want) {
			t.Fatalf("%+v: %q", tc, args)
		}
	}
	t.Setenv("GEMINI_API_KEY", "different-fixture")
	if model, effort := agyModelArguments("gemini-4-neon", "high", cache.executionDiscovery(e.Executable)); model != "gemini-4-neon" || effort != "high" {
		t.Fatal(model, effort)
	}
}

func TestAgyModelsCacheAndSettings(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	writeAgentFixture(t, home, "agy", `#!/bin/sh
if [ "$1" = models ]; then
  printf x >> "$HOME/model-calls"
  printf 'gemini-fixture\tGemini Fixture\ngpt-fixture\tGPT Fixture\n'
fi
`, 0700)
	const token = ".gemini/antigravity-cli/antigravity-oauth-token"
	writeAgentFixture(t, home, token, "token-one", 0600)
	writeAgentFixture(t, home, ".gemini/settings.json", `{"model":"gemini-fixture","effort":"high"}`, 0600)
	cache := &agyModelsCache{}
	check := func(c *agyModelsCache, calls int, model, thinking string) {
		t.Helper()
		p := probeAgentWithCache(context.Background(), nil, "agy", false, false, c)
		count, err := os.ReadFile(filepath.Join(home, "model-calls"))
		if err != nil || len(count) != calls || !p.Available || p.DefaultModel != model || p.DefaultThinking != thinking || len(p.Models) != 2 {
			t.Fatalf("calls=%d (want %d), probe=%+v, err=%v", len(count), calls, p, err)
		}
	}
	check(cache, 1, "gemini-fixture", "high")
	check(cache, 1, "gemini-fixture", "high")
	if p := probeAgentWithCache(context.Background(), nil, "agy", true, true, cache); len(p.Models) != 2 || p.Version != "" || !p.Available {
		t.Fatalf("local-only scan did not reuse cached models: %+v", p)
	}
	writeAgentFixture(t, home, ".gemini/antigravity-cli/settings.json", `{"model":{"name":"gpt-fixture","effort":"xhigh"}}`, 0600)
	check(cache, 1, "gpt-fixture", "xhigh")
	writeAgentFixture(t, home, token, "token-two", 0600) // Same length; content still invalidates.
	check(cache, 2, "gpt-fixture", "xhigh")
	t.Setenv("GEMINI_API_KEY", "fixture-key")
	check(cache, 3, "gpt-fixture", "xhigh")
	check(nil, 4, "gpt-fixture", "xhigh") // Explicit scan is always fresh.
	cache.at = time.Now().Add(-agyModelsTTL)
	check(cache, 5, "gpt-fixture", "xhigh")
}

func TestAgyDiscoveryTimeout(t *testing.T) {
	home := isolatedAgentHome(t)
	writeAgentFixture(t, home, "agy", "#!/bin/sh\n/bin/sleep 5\n", 0700)
	t.Setenv("PATH", home)
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	start := time.Now()
	p := probeAgentWithCache(ctx, nil, "agy", true, false, nil)
	if time.Since(start) > time.Second || p.Status != "unavailable" {
		t.Fatalf("timeout not bounded: %+v", p)
	}
}

// Every CLI command would block, including --version; the fast path must
// never invoke one, even when all eight engines are installed and logged in.
func TestProbeLocalOnly(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	for _, name := range externalEngines {
		writeAgentFixture(t, home, "bin/"+fixtureCLIName(name), `#!/bin/sh
printf '%s %s\n' "$0" "$1" >> "$HOME/probe-calls"
/bin/sleep 5
`, 0700)
	}
	now := time.Now().UTC()
	seedAccountCLIs(t, home)
	for file, content := range map[string]string{
		".codex/auth.json":                                `{"tokens":{"access_token":"fixture"}}`,
		".codex/config.toml":                              "model = \"codex-fixture\"\nmodel_reasoning_effort = \"high\"\n",
		".codex/models_cache.json":                        `{"models":[{"slug":"codex-fixture"},{"slug":"codex-second"}]}`,
		".codex/sessions/rollout.jsonl":                   fmt.Sprintf(`{"timestamp":%q,"type":"event_msg","payload":{"type":"token_count","rate_limits":{"primary":{"used_percent":12,"window_minutes":300,"resets_at":%d}}}}`, now.Format(time.RFC3339), now.Add(time.Hour).Unix()) + "\n",
		".claude/.credentials.json":                       `{"claudeAiOauth":{"accessToken":"fixture"}}`,
		".claude/settings.json":                           `{"model":"opus","effortLevel":"max"}`,
		".gemini/antigravity-cli/antigravity-oauth-token": "fixture",

		".gemini/antigravity-cli/settings.json": `{"model":{"name":"gemini-local","effort":"xhigh"}}`,
		".gemini/oauth_creds.json":              `{"refresh_token":"synthetic"}`,
		".gemini/settings.json":                 `{"model":{"name":"gemini-3-flash"},"models":["gemini-3-flash","gemini-4-pro"]}`,
		".zcode/config.json":                    `{"apiKey":"fixture","model":"zcode-fixture","thinking":"high","models":["zcode-fixture","zcode-second"]}`,
	} {
		writeAgentFixture(t, home, file, content, 0600)
	}
	check := func(rows []protocol.AgentProbeStatus) {
		t.Helper()
		defaults := map[string][2]string{"copilot": {"gpt-mini", ""}, "cursor": {"auto", ""}, "kimi": {"kimi-code/flash", ""}, "gemini": {"gemini-3-flash", ""}, "codex": {"codex-fixture", ""}, "claude": {"opus", "max"}, "agy": {"gemini-local", "xhigh"}, "zcode": {"zcode-fixture", "high"}}
		modelCounts := map[string]int{"copilot": 2, "cursor": 2, "kimi": 2, "gemini": 2, "codex": 2, "claude": 3, "agy": 1, "zcode": 2}
		if len(rows) != len(externalEngines) {
			t.Fatalf("expected all engines: %+v", rows)
		}
		for _, p := range rows {
			if _, legacy := defaults[p.Engine]; !legacy && !p.Found {
				continue
			}
			if !p.Found || !p.Available || !p.Runnable || p.Status != "available" || p.Version != "" || [2]string{p.DefaultModel, p.DefaultThinking} != defaults[p.Engine] || len(p.Models) != modelCounts[p.Engine] {
				t.Fatalf("incorrect local probe: %+v", p)
			}
		}
	}
	checkFast := func(start time.Time) {
		t.Helper()
		if elapsed := time.Since(start); elapsed >= 500*time.Millisecond {
			t.Fatalf("local-only path took %s", elapsed)
		}
		if _, err := os.Stat(filepath.Join(home, "probe-calls")); !os.IsNotExist(err) {
			t.Fatalf("local-only path executed a CLI: %v", err)
		}
	}

	start := time.Now()
	check(probeAgents(context.Background(), nil, true, true))
	checkFast(start)

	samples := &nodeTelemetry{}
	start = time.Now()
	m := samples.snapshot(context.Background(), config{DeviceType: "desktop", StateDir: t.TempDir()}, true, true)
	checkFast(start)
	if m.Metrics == nil || m.AgentQuotas["codex"] != nil {
		t.Fatal("missing hardware or private session quota was read")
	}

	// Exercise the actual CLI entrypoint without rebuilding the executable or
	// counting the race detector's exit sleep against the deadline.
	t.Setenv("SKIFF_DESKTOP_DATA", home)
	t.Setenv("SKIFF_TEST_PROBE_CLI", "1")
	t.Setenv("GORACE", "atexit_sleep_ms=0")
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	start = time.Now()
	out, err := exec.CommandContext(ctx, self, "-test.run=^TestProbeCLIEntrypoint$", "--", "-probe-agents", "-probe-local-only").Output()
	if err != nil {
		t.Fatalf("probe CLI: %v: %s", err, out)
	}
	checkFast(start)
	var rows []protocol.AgentProbeStatus
	if err := json.Unmarshal(out, &rows); err != nil {
		t.Fatalf("probe CLI returned invalid JSON: %s: %v", out, err)
	}
	for _, p := range rows {
		if !protocol.ManagedCLI(p.Engine) || !p.Managed || p.Status != "not_installed" || p.Available || p.Found {
			t.Fatalf("system installation advertised: %+v", p)
		}
	}
}

func TestProbeCLIEntrypoint(t *testing.T) {
	if os.Getenv("SKIFF_TEST_PROBE_CLI") != "1" {
		return
	}
	i := slices.Index(os.Args, "--")
	if i < 0 {
		t.Fatal("missing CLI args")
	}
	os.Args = append([]string{os.Args[0]}, os.Args[i+1:]...)
	flag.CommandLine = flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	main()
	os.Exit(0)
}

func TestAgyProbeNetworkFailureKeepsLocalReadiness(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	writeAgentFixture(t, home, ".gemini/antigravity-cli/antigravity-oauth-token", "fixture", 0600)
	writeAgentFixture(t, home, ".gemini/antigravity-cli/settings.json", `{"model":"gemini-local","effort":"high"}`, 0600)
	writeAgentFixture(t, home, "codex", "#!/bin/sh\nprintf 'codex 1.2.3\\n'\n", 0700)
	writeAgentFixture(t, home, ".codex/auth.json", `{"tokens":{"access_token":"fixture"}}`, 0600)
	writeAgentFixture(t, home, ".codex/config.toml", "model = \"codex-local\"\n", 0600)
	for _, tc := range []struct {
		name, models string
		available    bool
	}{
		{"timeout", "exec /bin/sleep 5", true},
		{"failure", "exit 1", true},
		{"loginError", "printf 'please log in\\n' >&2; exit 1", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			writeAgentFixture(t, home, "agy", "#!/bin/sh\nif [ \"$1\" = models ]; then "+tc.models+"; fi\n", 0700)
			ctx := t.Context()
			if tc.name == "timeout" {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, 150*time.Millisecond)
				defer cancel()
			}
			rows := probeAgents(ctx, nil, true, false)
			codex, agy := rows[0], rows[2]
			if !codex.Available || codex.DefaultModel != "codex-local" {
				t.Fatalf("Agy failure affected Codex: %+v", codex)
			}
			if !agy.Found || agy.Available != tc.available || agy.Runnable != tc.available || (agy.Status == "available") != tc.available || agy.DefaultModel != "gemini-local" || agy.DefaultThinking != "high" {
				t.Fatalf("unexpected Agy fallback: %+v", agy)
			}
		})
	}
}

func TestAgyProbeLocalCacheDoesNotWaitForRefresh(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	writeAgentFixture(t, home, "agy", "#!/bin/sh\nprintf x > \"$HOME/models-started\"\n/bin/sleep 5\n", 0700)
	writeAgentFixture(t, home, ".gemini/antigravity-cli/antigravity-oauth-token", "fixture", 0600)
	writeAgentFixture(t, home, ".gemini/settings.json", `{"model":"gemini-local"}`, 0600)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	cache := &agyModelsCache{}
	done := make(chan struct{})
	go func() {
		defer close(done)
		probeAgentWithCache(ctx, nil, "agy", false, false, cache)
	}()
	defer func() { cancel(); <-done }()
	for {
		if _, err := os.Stat(filepath.Join(home, "models-started")); err == nil {
			break
		}
		select {
		case <-ctx.Done():
			t.Fatal("model discovery did not start")
		case <-time.After(10 * time.Millisecond):
		}
	}
	start := time.Now()
	p := probeAgentWithCache(context.Background(), nil, "agy", true, true, cache)
	if time.Since(start) >= 500*time.Millisecond || !p.Available || p.DefaultModel != "gemini-local" {
		t.Fatalf("local cache lookup waited for refresh: %+v", p)
	}
}

func TestAgyTokenPresentNestedTokenObject(t *testing.T) {
	if !agyTokenPresent([]byte(`{"token":{"access_token":"ya29.test","refresh_token":"1//test","token_type":"Bearer"},"auth_method":"oauth","id_token_email":"user@example.com"}`)) {
		t.Fatal("expected nested token object from agy oauth file to be detected as authenticated")
	}
	if agyTokenPresent([]byte(`{"token":{},"auth_method":"oauth"}`)) {
		t.Fatal("expected empty nested token object to be rejected")
	}
}
