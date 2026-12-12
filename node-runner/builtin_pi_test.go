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
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

const fixtureGatewayToken = "fixture-login-token"

func managedFixture(t *testing.T, completions *atomic.Int32, selected *atomic.Value) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+fixtureGatewayToken || r.Header.Get("X-Skiff-Node-Id") != "desk" {
			t.Error("managed inference did not receive login Bearer and node identity")
			w.WriteHeader(401)
			return
		}
		switch r.URL.Path {
		case managedLLMPath + "/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"object":"list","default_model":"test/default","data":[{"id":"test/default","object":"model","name":"default","owned_by":"test","context_window":32000,"max_tokens":4096},{"id":"test/alternate","object":"model","name":"alternate","owned_by":"test"}]}`)
		case managedLLMPath + "/chat/completions":
			var request struct {
				Model  string `json:"model"`
				Stream bool   `json:"stream"`
			}
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil || !request.Stream {
				t.Error("unexpected inference request")
				w.WriteHeader(400)
				return
			}
			selected.Store(request.Model)
			completions.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, `data: {"id":"chatcmpl-fixture","object":"chat.completion.chunk","created":1,"model":%q,"choices":[{"index":0,"delta":{"role":"assistant","content":"Managed fixture worked"},"finish_reason":null}]}`+"\n\n", request.Model)
			fmt.Fprintf(w, `data: {"id":"chatcmpl-fixture","object":"chat.completion.chunk","created":1,"model":%q,"choices":[{"index":0,"delta":{},"finish_reason":"stop"}]}`+"\n\n", request.Model)
			fmt.Fprintf(w, `data: {"id":"chatcmpl-fixture","object":"chat.completion.chunk","created":1,"model":%q,"choices":[],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}`+"\n\n", request.Model)
			fmt.Fprint(w, "data: [DONE]\n\n")
		default:
			t.Errorf("unexpected gateway request: %s", r.URL.Path)
			w.WriteHeader(404)
		}
	}))
}

func TestBuiltinPiManagedProfile(t *testing.T) {
	var count atomic.Int32
	var selected atomic.Value
	srv := managedFixture(t, &count, &selected)
	defer srv.Close()
	c := config{Server: srv.URL, NodeID: "desk", StateDir: t.TempDir()}
	profile, err := prepareBuiltinPi(context.Background(), c, srv.Client(), fixtureGatewayToken, "")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(profile)
	raw, err := os.ReadFile(filepath.Join(profile, "models.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Providers map[string]struct {
			BaseURL    string            `json:"baseUrl"`
			APIKey     string            `json:"apiKey"`
			API        string            `json:"api"`
			AuthHeader bool              `json:"authHeader"`
			Headers    map[string]string `json:"headers"`
			Models     []struct {
				ID string `json:"id"`
			} `json:"models"`
		} `json:"providers"`
	}
	if err = json.Unmarshal(raw, &cfg); err != nil {
		t.Fatal(err)
	}
	provider := cfg.Providers[managedPiProvider]
	if len(cfg.Providers) != 1 || provider.BaseURL != srv.URL+managedLLMPath || provider.APIKey != "$SKIFF_LLM_TOKEN" || provider.API != "openai-completions" || !provider.AuthHeader || provider.Headers["X-Skiff-Node-Id"] != "desk" || len(provider.Models) != 2 || provider.Models[1].ID != "test/alternate" {
		t.Fatalf("unexpected managed profile: %s", raw)
	}
	settings, err := os.ReadFile(filepath.Join(profile, "settings.json"))
	if err != nil || !strings.Contains(string(settings), `"defaultModel":"test/default"`) || strings.Contains(string(raw)+string(settings), fixtureGatewayToken) {
		t.Fatal("profile must select server default without persisting credentials")
	}
	if _, err = prepareBuiltinPi(context.Background(), c, srv.Client(), fixtureGatewayToken, "foreign/model"); err == nil {
		t.Fatal("unlisted model accepted")
	}
}

func TestBuiltinPiStartsWithoutLocalCredentials(t *testing.T) {
	t.Setenv("SKIFF_DEFAULT_PI_API_KEY", "")
	t.Setenv("SKIFF_DEFAULT_PI_MODEL", "")
	t.Setenv("SKIFF_DEFAULT_PI_PROVIDER", "")
	state, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	legacy := filepath.Join(state, "builtin-pi")
	if err = os.MkdirAll(legacy, 0700); err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(legacy, "auth.json"), []byte("obsolete-local-key"), 0600); err != nil {
		t.Fatal(err)
	}
	cli, err := exec.LookPath("true")
	if err != nil {
		t.Fatal(err)
	}
	configPath := filepath.Join(state, "config.json")
	raw, _ := json.Marshal(config{Server: "http://127.0.0.1:28130", UserID: strings.Repeat("a", 32), NodeID: "desk", DeviceType: "desktop", StateDir: state, Engines: map[string]engine{"builtin_pi": {Executable: cli}}, ReceivedDir: filepath.Join(state, "received")})
	if err = os.WriteFile(configPath, raw, 0600); err != nil {
		t.Fatal(err)
	}
	c, err := parseConfig(configPath)
	if err != nil || c.Engines["pi"].Executable == "" {
		t.Fatalf("built-in agent was not enabled: %v", err)
	}
	if _, err = os.Stat(legacy); !os.IsNotExist(err) {
		t.Fatal("retired credential profile retained")
	}
}

func TestWorkerModelThinkingArguments(t *testing.T) {
	for _, test := range []struct{ engine, model, thinking, modelFlag, effort string }{
		{"builtin_pi", "", "", "", ""},
		{"builtin_pi", "test/alternate", "high", "--model", "--thinking high"},
		{"pi", "", "", "", ""},
		{"pi", "local/model", "minimal", "--model", "--thinking minimal"},
		{"codex", "", "", "", ""},
		{"codex", "model-x", "max", "-m", `model_reasoning_effort="xhigh"`},
		{"codex", "model-x", "off", "-m", `model_reasoning_effort="none"`},
		{"codex", "model-x", "low", "-m", `model_reasoning_effort="low"`},
		{"claude", "opus", "max", "--model", "--effort max"},
		{"agy", "gemini-fixture", "high", "--model", "--effort high"},
		{"zcode", "model-x", "medium", "--model", "--thinking medium"},
	} {
		args := arguments(protocol.Job{Engine: test.engine, Model: test.model, Thinking: test.thinking}, engine{}, nil)
		promptArgs := 2
		if test.engine == "agy" {
			promptArgs = 1
		}
		prefix := strings.Join(args[:len(args)-promptArgs], " ")
		if test.model == "" && (strings.Contains(prefix, " --model ") || strings.Contains(prefix, " -m ") || strings.Contains(prefix, " --provider ")) {
			t.Errorf("default model overwritten: %s", prefix)
		}
		if test.model != "" && !strings.Contains(prefix, test.modelFlag+" "+test.model) {
			t.Errorf("model not passed: %s", prefix)
		}
		if test.effort == "" && (strings.Contains(prefix, "--thinking") || strings.Contains(prefix, "model_reasoning_effort")) {
			t.Errorf("default thinking overwritten: %s", prefix)
		}
		if test.effort != "" && !strings.Contains(prefix, test.effort) {
			t.Errorf("thinking not mapped: %s", prefix)
		}
	}
}

// Exercises the actual Pi CLI against a deterministic OpenAI-compatible local
// gateway. Set SKIFF_TEST_BUNDLED_PI to the desktop's installed Pi executable.
func TestBundledPiManagedInference(t *testing.T) {
	pi := os.Getenv("SKIFF_TEST_BUNDLED_PI")
	if pi == "" {
		t.Skip("set SKIFF_TEST_BUNDLED_PI to exercise packaged Pi")
	}
	pi, err := filepath.Abs(pi)
	if err != nil {
		t.Fatal(err)
	}
	var count atomic.Int32
	var selected atomic.Value
	srv := managedFixture(t, &count, &selected)
	defer srv.Close()
	c := config{Server: srv.URL, NodeID: "desk", StateDir: t.TempDir()}
	for _, model := range []string{"", "test/alternate"} {
		ctx, cancel := context.WithTimeout(context.Background(), 40*time.Second)
		profile, err := prepareBuiltinPi(ctx, c, srv.Client(), fixtureGatewayToken, model)
		if err != nil {
			cancel()
			t.Fatal(err)
		}
		args := arguments(protocol.Job{Engine: "builtin_pi", Model: model, Task: "Say test only."}, engine{}, nil)
		cmd := exec.CommandContext(ctx, pi, args...)
		cmd.Dir = t.TempDir()
		cmd.Env = builtinPiEnv(safeEnv(), profile, fixtureGatewayToken)
		out, err := cmd.CombinedOutput()
		cancel()
		defer os.RemoveAll(profile)
		if err != nil || !strings.Contains(string(out), "Managed fixture worked") {
			t.Fatalf("packaged Pi inference failed: %v\n%s", err, out)
		}
		expected := model
		if expected == "" {
			expected = "test/default"
		}
		if got := selected.Load(); got != expected {
			t.Fatalf("selected %v want %s", got, expected)
		}
		if strings.Contains(string(out), fixtureGatewayToken) {
			t.Fatal("login bearer in CLI output")
		}
		summary := newWorkerSummary("builtin_pi", cmd.Env, fixtureGatewayToken)
		_, _ = summary.Write(out)
		summary.flush()
		if summary.failed || summary.summary != "Managed fixture worked" {
			t.Fatalf("unexpected final answer extracted from actual Pi JSON events: %q", summary.summary)
		}
		if err := filepath.WalkDir(profile, func(path string, info os.DirEntry, err error) error {
			if err != nil || info.IsDir() || !info.Type().IsRegular() {
				return err
			}
			body, err := os.ReadFile(path)
			if err == nil && strings.Contains(string(body), fixtureGatewayToken) {
				t.Errorf("login bearer persisted in %s", info.Name())
			}
			return err
		}); err != nil {
			t.Fatal(err)
		}
	}
	if count.Load() != 2 {
		t.Fatalf("expected two requests, got %d", count.Load())
	}
}
