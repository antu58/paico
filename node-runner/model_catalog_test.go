package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestModelChannelCodex(t *testing.T) {
	home := isolatedAgentHome(t)
	writeAgentFixture(t, home, ".codex/config.toml", `model_provider = "channel-7"
model = "same"
[model_providers.channel-7]
name = "飞天橙子"
base_url = "https://example.invalid/v1"
wire_api = "responses"
`, 0600)
	writeAgentFixture(t, home, ".codex/models_cache.json", `{"models":[{"slug":"same","display_name":"Sol","supported_reasoning_levels":["high"],"service_tiers":["fast"]},{"slug":"other"}]}`, 0600)
	p := probeResolvedAgent(t.Context(), engine{Executable: "codex"}, "codex", false, true, nil)
	raw, _ := json.Marshal(p)
	if len(p.Models) != 1 || !p.Models[0].Matches("channel-7", "same", "high", "fast") || p.Models[0].ModelLabel != "Sol" || !p.Models[0].CustomProvider || p.Models[0].ProviderLabel != "飞天橙子" || strings.Contains(string(raw), "example.invalid") {
		t.Fatal("wrong provider or private endpoint in probe")
	}
	args := executionArguments(protocol.Job{Engine: "codex", Provider: "channel-7", Model: "same"}, engine{})
	if !slices.Contains(args, `model_provider="channel-7"`) {
		t.Fatal("worker not pinned")
	}
}

func TestModelCatalogArguments(t *testing.T) {
	home := isolatedAgentHome(t)
	writeAgentFixture(t, home, ".codex/auth.json", `{"fixture":true}`, 0600)
	writeAgentFixture(t, home, ".codex/models_cache.json", `{"models":[{"slug":"fast-model","context_window":204800,"supported_reasoning_levels":["low","medium",{"effort":"high"},"xhigh",{"effort":"max"},"ultra","persistent","future_7","persistent","--option","a b","\u202e"],"service_tiers":[{"id":"priority"},{"id":"unexpected"}]},{"slug":"ordinary","context_window":-1},{"slug":"other","default_reasoning_level":"ultra","supported_reasoning_levels":["low","ultra"]}]}`, 0600)
	p := probeResolvedAgent(t.Context(), engine{Executable: "codex"}, "codex", false, true, nil)
	levels := []string{"low", "medium", "high", "xhigh", "max", "ultra", "persistent", "future_7"}
	if len(p.Models) != 3 || !slices.Equal(p.Models[0].ThinkingLevels, levels) ||
		p.Models[0].ContextWindow != 204800 || p.Models[1].ContextWindow != 0 ||
		!slices.Equal(p.Models[0].SpeedLevels, []string{"standard", "fast"}) || len(p.Models[1].SpeedLevels) != 0 ||
		len(p.Models[1].ThinkingLevels) != 0 || p.Models[2].DefaultThinking != "ultra" {
		t.Fatal(p.Models)
	}
	c := config{discovery: &agentDiscovery{probes: &[]protocol.AgentProbeStatus{p}}}
	for _, level := range levels {
		job := protocol.Job{Engine: "codex", Provider: "openai", Model: "fast-model", Thinking: level, Speed: "fast"}
		if !c.workerModelReady(job) || !slices.Contains(executionArguments(job, engine{}), `model_reasoning_effort="`+level+`"`) {
			t.Fatalf("lost effort %q", level)
		}
		job.Model, job.Speed = "ordinary", ""
		if c.workerModelReady(job) {
			t.Fatalf("effort %q crossed models", level)
		}
	}
	for _, speed := range []string{"", "standard"} {
		if !slices.Contains(executionArguments(protocol.Job{Engine: "codex", Speed: speed}, engine{}), `service_tier="default"`) {
			t.Fatal("implicit tier", speed)
		}
	}
	for _, tc := range []struct {
		job  protocol.Job
		want string
	}{
		{protocol.Job{Engine: "codex", Thinking: "max", SessionRef: "prior"}, `-c model_reasoning_effort="max"`},
		{protocol.Job{Engine: "codex", Model: "fast-model", Speed: "fast"}, `-c service_tier="fast"`},
		{protocol.Job{Engine: "opencode", Provider: "account-b", Model: "vendor/same"}, "--model account-b/vendor/same"},
		{protocol.Job{Engine: "pi-agent", Provider: "account-a", Model: "same", Thinking: "high"}, "--provider account-a --thinking high --model same"},
	} {
		if args := strings.Join(executionArguments(tc.job, engine{}), " "); !strings.Contains(args, tc.want) {
			t.Fatal(args)
		}
	}
}

func TestModelChannelPi(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	home := isolatedAgentHome(t)
	writeAgentFixture(t, home, "pi", `#!/bin/sh
case "$*" in
 *--list-models) echo 'channel-7 same 8k 2k no no';;
 *--mode\ rpc) echo '{"data":{"models":[{"id":"same","provider":"channel-7","contextWindow":8192},{"id":"same","provider":"other","contextWindow":16384}]}}';;
 *) exit 1;;
esac
`, 0700)
	writeAgentFixture(t, home, ".pi/agent/models.json", `{"providers":{"channel-7":{"name":"飞天橙子","models":[{"id":"same","name":"Sol"}]}}}`, 0600)
	e := engine{Executable: filepath.Join(home, "pi"), managed: "pi-agent", home: home}
	p := probeResolvedAgent(t.Context(), e, e.managed, false, false, nil)
	if len(p.Models) != 1 || p.Models[0].ContextWindow != 8192 || p.Models[0].ProviderLabel != "飞天橙子" || p.Models[0].ModelLabel != "Sol" || !p.Models[0].CustomProvider {
		t.Fatal(p.Models)
	}
}

func TestModelChannelRegistration(t *testing.T) {
	c := config{StateDir: t.TempDir(), UserID: "owner", NodeID: "desk", discovery: &agentDiscovery{}}
	p := protocol.AgentProbeStatus{Engine: "pi-agent", Available: true, Runnable: true, Models: []protocol.AgentModelCapability{
		{ID: "one/same", ModelOption: protocol.ModelOption{CustomProvider: true}, SupportedThinkingLevels: []string{"low", "high"}}, {ID: "two/same", ModelOption: protocol.ModelOption{CustomProvider: true}}, {ID: "openai/same"}}}
	p.PopulateModels()
	entry := protocol.ModelRegistration{ModelSelection: protocol.ModelSelection{Engine: p.Engine, Provider: "one", Model: "same", Thinking: "high"}, ProviderName: "飞天橙子"}
	for _, bad := range []string{"missing", "openai", "two"} {
		wrong := entry
		wrong.Provider = bad
		if c.modelPreferences([]protocol.AgentProbeStatus{p}, &wrong) {
			t.Fatal("unverified capability")
		}
	}
	if !c.modelPreferences([]protocol.AgentProbeStatus{p}, &entry) {
		t.Fatal("valid request rejected")
	}
	p.Models[0].ProviderLabel = "one"
	p.Models[0].Thinking = "low"
	c.modelPreferences([]protocol.AgentProbeStatus{p}, nil)
	if p.Models[0].ProviderLabel != "飞天橙子" || p.Models[0].Thinking != "high" || p.Models[1].ProviderLabel != "two" {
		t.Fatal(p.Models)
	}
}

func TestOpenCodeProviderCatalog(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX fixture")
	}
	home := isolatedAgentHome(t)
	writeAgentFixture(t, home, "opencode", `#!/bin/sh
case "$*" in
 "auth list --standalone --format json") echo '[{"id":"one","connections":[{"type":"credential"}]},{"id":"two","connections":[{"type":"credential"}]}]';;
 "models --standalone") printf 'one/same\ntwo/same\ntwo/same#high\nother/same\n';;
 *) exit 1;;
esac
`, 0700)
	writeAgentFixture(t, home, ".config/opencode/opencode.json", `{"provider":{"two":{"name":"飞天橙子"}}}`, 0600)
	e := engine{Executable: filepath.Join(home, "opencode"), managed: "opencode", home: home}
	p := probeResolvedAgent(t.Context(), e, e.managed, false, false, nil)
	if len(p.Models) != 2 || p.Models[0].Provider != "one" || p.Models[0].SupportsChat || p.Models[1].Provider != "two" || p.Models[1].ProviderLabel != "飞天橙子" || !slices.Equal(p.Models[1].ThinkingLevels, []string{"high"}) {
		t.Fatalf("invalid catalog: %+v", p)
	}
	c := config{discovery: &agentDiscovery{probes: &[]protocol.AgentProbeStatus{p}}}
	j := protocol.Job{Engine: "opencode", Provider: "two", Model: "same", Thinking: "high"}
	if !c.workerModelReady(j) || !slices.Contains(executionArguments(j, e), "two/same#high") {
		t.Fatal("provider variant lost")
	}
	j.Provider = "one"
	if c.workerModelReady(j) {
		t.Fatal("variant crossed accounts")
	}
}

// Opt in with a real isolated Pi binary, never a developer login or provider.
func TestPiDualProviderLoopback(t *testing.T) {
	binary := os.Getenv("PAICO_TEST_PI")
	if binary == "" {
		t.Skip("set PAICO_TEST_PI to Pi >= 1.11.0; requires Node 24")
	}
	if !filepath.IsAbs(binary) {
		t.Fatal("absolute Pi executable required")
	}
	home := isolatedAgentHome(t)
	e := engine{managed: "pi-agent", Executable: binary, home: home}
	ctx, cancel := context.WithTimeout(t.Context(), 45*time.Second)
	defer cancel()
	version := managedVersion(ctx, e)
	if !e.supportsChat(ctx, version) {
		t.Fatal("restricted Pi chat unavailable", version)
	}
	providers := map[string]any{}
	auth := map[string]any{}
	type hit struct {
		path, model, thinking string
		authorized            bool
	}
	hits := make(chan hit, 8)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Model    string
			Thinking string `json:"reasoning_effort"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil {
			t.Error("invalid request")
		}
		provider := strings.Split(r.URL.Path, "/")[1]
		hits <- hit{provider, body.Model, body.Thinking, r.Header.Get("Authorization") == "Bearer fixture-"+provider}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: "+`{"id":"local","object":"chat.completion.chunk","model":"same","choices":[{"index":0,"delta":{"role":"assistant","content":"ok"},"finish_reason":null}]}`+"\n\ndata: "+`{"id":"local","object":"chat.completion.chunk","model":"same","choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()
	for _, provider := range []string{"alpha", "beta"} {
		auth[provider] = map[string]string{"type": "api_key", "key": "fixture-" + provider}
		providers[provider] = map[string]any{"baseUrl": srv.URL + "/" + provider + "/v1", "api": "openai-completions", "models": []any{map[string]any{"id": "same", "reasoning": true, "thinkingLevelMap": map[string]any{"minimal": nil, "off": nil, "medium": nil}, "compat": map[string]bool{"supportsReasoningEffort": true}}}}
	}
	for name, data := range map[string]any{"models": map[string]any{"providers": providers}, "auth": auth} {
		b, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		writeAgentFixture(t, home, ".pi/agent/"+name+".json", string(b), 0600)
	}
	p := probeResolvedAgent(ctx, e, e.managed, false, false, nil)
	p.SupportsChat = true
	p.PopulateModels()
	if !p.Runnable || len(p.Models) != 2 {
		t.Fatalf("expected two providers; got %d", len(p.Models))
	}
	adapter, err := filepath.Abs("../runtime/bot-runtime/host.mjs")
	if err != nil {
		t.Fatal(err)
	}
	for i, m := range p.Models {
		provider := []string{"alpha", "beta"}[i]
		thinking := []string{"low", "high"}[i]
		if m.Provider != provider || m.Model != "same" || !m.SupportsChat || !m.SupportsWorker || !slices.Equal(m.ThinkingLevels, []string{"low", "high"}) || len(m.SpeedLevels) != 0 {
			t.Fatalf("unexpected option: %+v", m.ModelOption)
		}
		j := protocol.Job{Engine: e.managed, Provider: provider, Model: m.Model, Thinking: thinking, Task: "reply ok"}
		for _, kind := range []string{"chat", "worker"} {
			var cmd *exec.Cmd
			if kind == "chat" {
				cmd = exec.CommandContext(ctx, "node", adapter)
				frame, _ := json.Marshal(map[string]any{"turn": map[string]any{"engine": j.Engine, "provider": provider, "model": j.Model, "thinking": thinking, "input": map[string]string{"message": j.Task}, "allowed_tools": []string{}}, "executable": binary, "memory": ""})
				cmd.Stdin = strings.NewReader(string(frame) + "\n")
			} else {
				cmd = exec.CommandContext(ctx, binary, executionArguments(j, e)...)
				cmd.Stdin = strings.NewReader(workerPrompt(j, nil))
			}
			cmd.Dir = t.TempDir()
			cmd.Env = managedEnv(e)
			if out, err := cmd.Output(); err != nil || !strings.Contains(string(out), `"ok"`) {
				t.Fatalf("%s failed: %v", kind, err)
			}
			select {
			case got := <-hits:
				if got != (hit{provider, "same", thinking, true}) {
					t.Fatalf("wrong routing: %+v", got)
				}
			default:
				t.Fatal("missing provider request")
			}
			t.Log(version, kind, provider, m.Model, thinking, "credential matched")
		}
	}
}

func TestModelSpeedWorkerRequests(t *testing.T) {
	binary := os.Getenv("PAICO_TEST_CODEX")
	if binary == "" {
		t.Skip("local Codex binary required")
	}
	for _, speed := range []string{"", "standard", "fast", "priority"} {
		t.Run(speed, func(t *testing.T) {
			home := t.TempDir()
			if err := os.WriteFile(filepath.Join(home, "config.toml"), []byte("service_tier = \"fast\"\n"), 0600); err != nil {
				t.Fatal(err)
			}
			requests := make(chan string, 1)
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != "POST" || r.URL.Path != "/v1/responses" {
					http.NotFound(w, r)
					return
				}
				var body struct {
					Tier string `json:"service_tier"`
				}
				if json.NewDecoder(r.Body).Decode(&body) != nil {
					t.Error("request body")
				}
				select {
				case requests <- body.Tier:
				default:
					t.Error("unexpected extra request")
				}
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprint(w, "data: "+`{"type":"response.output_item.done","output_index":0,"item":{"id":"msg_fixture","type":"message","role":"assistant","status":"completed","content":[{"type":"output_text","text":"ok"}]}}`+"\n\ndata: "+`{"type":"response.completed","response":{"id":"resp_fixture","status":"completed","output":[]}}`+"\n\n")
			}))
			args := codexArguments(protocol.Job{Model: "gpt-6.3-astra", Provider: "fixture", Speed: speed})
			args = append(args[:len(args)-1], "-c", `model_providers.fixture={name="fixture",base_url="`+srv.URL+`/v1",wire_api="responses"}`, "-")
			ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, binary, args...)
			cmd.Dir = home
			cmd.Env = []string{"HOME=" + home, "CODEX_HOME=" + home, "PATH=" + os.Getenv("PATH")}
			cmd.Stdin = strings.NewReader("test")
			err := cmd.Run()
			srv.Close()
			if err != nil {
				t.Fatal(err)
			}
			if len(requests) == 0 {
				t.Fatal("missing request")
			}
			tier := <-requests
			if speed == "fast" || speed == "priority" {
				if tier != "priority" {
					t.Errorf("expected accelerated request, got %q", tier)
				}
			} else if tier != "" && tier != "default" {
				t.Errorf("unexpected tier %q", tier)
			}
		})
	}
}
