package main

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestManagedCLIReleaseAssets(t *testing.T) {
	if !supportedPlatform() {
		t.Skip("not a managed target")
	}
	for _, name := range protocol.ExternalEngines() {
		if (managedTools[name].minimum != "") != protocol.ManagedCLI(name) {
			t.Fatal(name)
		}
	}
	_, arch := target()
	for _, tc := range []struct{ name, repo, tool string }{{"pi-agent", "earendil-works/pi", "pi"}, {"opencode", "anomalyco/opencode", "opencode"}} {
		ext := ".tar.gz"
		if runtime.GOOS == "windows" || tc.name == "opencode" && runtime.GOOS == "darwin" {
			ext = ".zip"
		}
		file := tc.tool + "-" + runtime.GOOS + "-" + arch + ext
		url := "https://github.com/" + tc.repo + "/releases/download/v3.3.4/" + file
		for _, test := range []struct {
			url, digest string
			ok          bool
		}{{url, "sha256:" + strings.Repeat("a", 64), true}, {url, "", false}, {url + ".other", "sha256:" + strings.Repeat("a", 64), false}} {
			s := officialSources()
			s.client.Transport = mirror(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != "https://api.github.com/repos/"+tc.repo+"/releases/latest" {
					t.Fatal(req.URL)
				}
				body := fmt.Sprintf(`{"tag_name":"v3.3.4","assets":[{"id":123,"name":%q,"digest":%q,"browser_download_url":%q}]}`, file, test.digest, test.url)
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})
			d, err := s.release(t.Context(), tc.name)
			if (err == nil) != test.ok || test.ok && (d.url != "https://api.github.com/repos/"+tc.repo+"/releases/assets/123" || d.version != "3.3.4" || len(d.digest) != 32) {
				t.Fatal(tc.name, err)
			}
		}
	}
}

func TestManagedCLIPrivateAdapters(t *testing.T) {
	isolatedAgentHome(t)
	t.Setenv("KIMI_API_KEY", "outside")
	t.Setenv("DEEPSEEK_API_KEY", "outside")
	b := newToolbox(t.TempDir())
	home := filepath.Join(filepath.Dir(b.root), "cli-home")
	for _, tc := range []struct{ name, variable, subdir, flag, events string }{
		{"pi-agent", "PI_CODING_AGENT_DIR", ".pi/agent", "--no-mcp", `{"type":"session","id":"session-1"}
{"type":"message_end","message":{"role":"assistant","stopReason":"stop","content":[{"type":"thinking","text":"private"},{"type":"text","text":"done"}]}}`},
		{"opencode", "XDG_DATA_HOME", ".local/share", "--standalone", `{"type":"step_start","sessionID":"session-1"}
{"type":"text","part":{"text":"done"}}
{"type":"step_finish","part":{"reason":"stop"}}`},
		{"qwen", "QWEN_HOME", ".qwen", "--safe-mode", `{"type":"result","session_id":"session-1","result":"done","is_error":false}`},
		{"kimi", "KIMI_CODE_HOME", ".kimi-code", "-p", `{"role":"assistant","content":"done"}
{"role":"meta","type":"session.resume_hint","session_id":"session-1"}`},
	} {
		e := b.engine(tc.name, filepath.Join(b.root, tc.name, "v-1"))
		env := managedEnv(e)
		if !slices.Contains(env, "HOME="+home) || !slices.Contains(env, tc.variable+"="+filepath.Join(home, tc.subdir)) || strings.Contains(strings.Join(env, "\n"), "_API_KEY=") {
			t.Fatal(tc.name, "unsafe home or key inheritance")
		}
		args := executionArguments(protocol.Job{Engine: tc.name, Task: "--auto"}, e, nil, nil)
		if !slices.Contains(args, tc.flag) || slices.Contains(args, "--auto") || slices.Contains(args, "--yolo") || tc.name == "kimi" && slices.Contains(args, "--print") {
			t.Fatal(args)
		}
		s := newWorkerSummary(tc.name, nil, "")
		s.event([]byte(`{"type":"worker_result","summary":"untrusted"}`))
		if s.summary != "" {
			t.Fatal(tc.name, "accepted fabricated result")
		}
		io.WriteString(s, tc.events+"\n")
		if s.summary != "done" || s.sessionRef != "session-1" || s.failed {
			t.Fatal(tc.name, "lost result or session")
		}
		s.secrets = []string{"session-1"}
		s.sessionRef = ""
		io.WriteString(s, tc.events+"\n")
		if !s.failed || s.sessionRef != "" {
			t.Fatal(tc.name, "exported a credential as a session reference")
		}
		s.closeReports()
	}
	writeAgentFixture(t, home, ".kimi/config.toml", `default_model = "legacy"`, 0600)
	writeAgentFixture(t, home, ".kimi/credentials/kimi-code.json", `{"access_token":"fixture"}`, 0600)
	if p := probeResolvedAgent(t.Context(), b.engine("kimi", b.root), "kimi", false, true, nil); p.Available {
		t.Fatal("legacy Kimi profile authenticated the managed CLI")
	}
}
