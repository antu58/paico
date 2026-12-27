package main

import (
	"encoding/base64"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

func TestManagedCLILatestMetadata(t *testing.T) {
	if !supportedPlatform() {
		t.Skip("not a managed target")
	}
	s := officialSources()
	responses := map[string]string{}
	s.client.Transport = mirror(func(req *http.Request) (*http.Response, error) {
		body, ok := responses[req.URL.String()]
		if !ok {
			t.Fatal("unexpected source", req.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
	})
	integrity := "sha512-" + base64.StdEncoding.EncodeToString(make([]byte, 64))
	npm := func(pkg, v string) string {
		return fmt.Sprintf(`{"name":%q,"version":%q,"dist":{"integrity":%q,"tarball":"https://registry.npmjs.org/%s/-/%s-%s.tgz"}}`, pkg, v, integrity, pkg, filepath.Base(pkg), v)
	}
	for name, pkg := range map[string]string{"gemini": "@google/gemini-cli", "qwen": "@qwen-code/qwen-code", "kimi": "@moonshot-ai/kimi-code", "claude": "@anthropic-ai/claude-code"} {
		url := npmRegistry + pkg + "/latest"
		osName, arch := target()
		native := pkg + "-" + osName + "-" + arch
		if name == "claude" {
			responses[npmRegistry+native+"/3.12.0"] = npm(native, "3.12.0")
		}
		body := npm(pkg, "3.12.0")
		responses[url] = body
		d, err := s.release(t.Context(), name)
		if err != nil || d.version != "3.12.0" || len(d.digest) != 64 || name == "claude" && !strings.HasPrefix(d.url, npmRegistry+native+"/-/") {
			t.Fatal(name, d.url, err)
		}
		if name == "claude" {
			responses[npmRegistry+native+"/3.12.0"] = npm(native, "3.12.1")
			if _, err := s.release(t.Context(), name); err != errIntegrity {
				t.Fatal("mismatched Claude native package", err)
			}
		}
		for _, invalid := range []string{
			npm(pkg, "3.13.0-rc.2"), npm(pkg, "3.13.0-alpha"), npm(pkg, "3.13.0-beta.1"),
			strings.Replace(body, npmRegistry, "https://registry.npmjs.org.example/", 1),
			strings.Replace(body, npmRegistry+pkg, npmRegistry+"@other/"+filepath.Base(pkg), 1),
			strings.Replace(body, pkg, "@other/pkg", 1), strings.Replace(body, "3.12.0.tgz", "3.13.0.tgz", 1),
			strings.Replace(body, integrity, "sha512-YQ==", 1), strings.Replace(body, "sha512-", "sha256-", 1),
		} {
			responses[url] = invalid
			if _, err := s.release(t.Context(), name); err != errIntegrity {
				t.Fatal(name, "accepted invalid metadata", invalid, err)
			}
		}
	}
	responses[npmRegistry+"@google/gemini-cli/latest"] = npm("@google/gemini-cli", "0.29.99")
	if _, err := s.release(t.Context(), "gemini"); err != errSelfTest {
		t.Fatal("release below compatibility floor", err)
	}
	_, asset := githubAsset("codex")
	body := fmt.Sprintf(`{"tag_name":"rust-v1.2.3","assets":[{"id":12,"name":%q,"digest":"sha256:%s","browser_download_url":"https://github.com/openai/codex/releases/download/rust-v1.2.3/%s"}]}`, asset, strings.Repeat("f", 64), asset)
	for _, bad := range []string{
		`{"draft":true,` + body[1:], `{"prerelease":true,` + body[1:],
		strings.ReplaceAll(body, "1.2.3", "1.2.3-rc.1"), strings.Replace(body, "openai/", "fork/", 1),
		strings.Replace(body, "github.com/", "github.com.example/", 1), strings.Replace(body, "sha256:", "sha512:", 1),
		strings.Replace(body, `"id":12`, `"id":0`, 1),
	} {
		responses["https://api.github.com/repos/openai/codex/releases/latest"] = bad
		if _, err := s.release(t.Context(), "codex"); err != errIntegrity {
			t.Fatal("accepted invalid release", bad, err)
		}
	}
	responses[agyManifests+runtime.GOOS+"_"+runtime.GOARCH+".json"] = fmt.Sprintf(`{"version":"1.6.3","sha512":"%s","url":"https://storage.googleapis.com/antigravity-public/antigravity-cli/1.6.3-123/other-x64/cli_other_x64.tar.gz"}`, strings.Repeat("f", 128))
	if _, err := s.release(t.Context(), "agy"); err != errIntegrity {
		t.Fatal("wrong platform", err)
	}
}

func TestManagedCLIAssetRedirect(t *testing.T) {
	const asset = "https://api.github.com/repos/earendil-works/pi/releases/assets/123"
	const cdn = "https://release-assets.githubusercontent.com/object"
	for _, tc := range []struct {
		from, to string
		allowed  bool
	}{
		{asset, cdn, true},
		{asset, "http://release-assets.githubusercontent.com/object", false},
		{asset, "https://release-assets.githubusercontent.com.example/object", false},
		{npmRegistry + "@google/gemini-cli/latest", cdn, false},
		{"https://api.github.com/repos/earendil-works/pi/releases/latest", cdn, false},
	} {
		s := officialSources()
		s.client.Transport = mirror(func(req *http.Request) (*http.Response, error) {
			if req.URL.String() == tc.from {
				return &http.Response{StatusCode: 302, Header: http.Header{"Location": {tc.to}}, Body: http.NoBody}, nil
			}
			if !tc.allowed || req.URL.String() != cdn {
				t.Fatal("unsafe redirect", req.URL)
			}
			return &http.Response{StatusCode: 200, Body: http.NoBody}, nil
		})
		res, err := s.get(t.Context(), tc.from)
		if err == nil {
			res.Body.Close()
		}
		if (err == nil) != tc.allowed {
			t.Fatal(tc, err)
		}
	}
}

func TestManagedCLIPiChatCapabilities(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	isolatedAgentHome(t)
	b := newToolbox(t.TempDir())
	c := config{toolbox: b, DeviceType: "desktop", HostModule: "host.mjs", discovery: &agentDiscovery{}}
	if err := os.Mkdir(b.engine("pi-agent", b.root).home, 0700); err != nil {
		t.Fatal(err)
	}
	flags := "  --mode <mode>\n  --print, -p\n  --offline\n  --no-session\n  --no-tools, -nt\n  --extension, -e\n  --tools\n  --no-extensions\n  --no-mcp\n  --no-skills\n  --no-prompt-templates\n  --no-context-files\n  --no-themes\n  --no-approve"
	for _, tc := range []struct {
		version, help string
		chat          bool
	}{
		{"1.11.0", flags, true}, {"1.12.1", flags, true},
		{"2.0.0", strings.Replace(flags, "--no-tools,", "--no-tools-ui,", 1) + "\npi --no-tools", false},
		{"1.12.2", strings.Replace(flags, "--no-mcp", "", 1), false}, {"1.12.2", "", false}, {"1.12.2", strings.Replace(flags, "--extension,", "--extension-list,", 1), false},
	} {
		writeManagedFixture(t, b, "pi-agent", fmt.Sprintf(`#!/bin/sh
case "$1" in
 --version) echo %s;;
 --help) echo '%s';;
 *) echo 'example model 1k 1k no yes';;
esac
`, tc.version, tc.help))
		_, rows := reportAgentProbes(t.Context(), c, false)
		var p protocol.AgentProbeStatus
		for _, row := range *rows {
			if row.Engine == "pi-agent" {
				p = row
			}
		}
		if !p.Runnable || p.Version != tc.version || p.SupportsChat != tc.chat || c.chatReady(protocol.TurnEngine{Engine: "pi-agent"}) != tc.chat {
			t.Fatal(tc.version, tc.chat, p)
		}
		if tc.chat {
			// A new current slot cannot borrow an earlier ready probe.
			writeAgentFixture(t, b.root, "pi-agent/v-2/pi/pi", "#!/bin/sh\necho 2.0.0\n", 0700)
			writeAgentFixture(t, b.root, "pi-agent/current", "v-2\nv-1", 0600)
			start := protocol.TurnStartPayload{TurnEngine: protocol.TurnEngine{Engine: "pi-agent"}}
			if _, err := c.runChat(t.Context(), start, "", nil, nil, nil); err != (host.RuntimeFailure{Code: protocol.CodeHostAgentUnavailable, Stage: "setup"}) {
				t.Fatal("stale chat eligibility", err)
			}
		}
	}
}
