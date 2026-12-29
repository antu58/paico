package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha512"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/protocol"
)

type mirror func(*http.Request) (*http.Response, error)

func (f mirror) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func cliArchive(t *testing.T, path, body string) []byte {
	t.Helper()
	var b bytes.Buffer
	gz := gzip.NewWriter(&b)
	tw := tar.NewWriter(gz)
	if err := tw.WriteHeader(&tar.Header{Name: path, Mode: 0700, Size: int64(len(body))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tw.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestManagedCLI(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	ctx := context.Background()
	const external = "#!/bin/sh\necho shadowed\n"
	writeAgentFixture(t, home, "bin/codex", external, 0700)
	b := newToolbox(t.TempDir())
	c := config{toolbox: b, Engines: map[string]engine{"codex": {Executable: filepath.Join(home, "bin/codex")}}}
	if _, ok := resolveExecutionEngine(c, "codex"); ok {
		t.Fatal("system version accepted")
	}
	if p := b.probe(ctx, "codex", false, nil); p.Status != "not_installed" || p.Available {
		t.Fatal(p)
	}
	var version atomic.Int32
	version.Store(1)
	var corrupt, slow, invalid, mismatch atomic.Bool
	started := make(chan struct{}, 1)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v := fmt.Sprintf("1.2.%d", version.Load())
		body := fmt.Sprintf(`#!/bin/sh
case "$1" in
 --version) echo "codex-cli %s";;
 login) if [ -s "$HOME/.codex/auth.json" ]; then echo 'Logged in using ChatGPT' >&2;else echo 'Not logged in' >&2;exit 1;fi;;
 run) while [ ! -f "$HOME/finish" ]; do /bin/sleep 0.01;done; test -x "$0" && echo %s;;
esac
`, v, v)
		if mismatch.Load() {
			body = "#!/bin/sh\necho 1.0.0\n"
		}
		archive := cliArchive(t, "bin/codex", body)
		agy := cliArchive(t, "antigravity", body)
		switch {
		case strings.HasSuffix(r.URL.Path, "/latest"):
			_, file := githubAsset("codex")
			fmt.Fprintf(w, `{"tag_name":"rust-v%s","assets":[{"id":42,"name":"%s","digest":"sha256:%s","browser_download_url":"https://github.com/openai/codex/releases/download/rust-v%s/%s"}]}`, v, file, hash(archive), v, file)
		case strings.Contains(r.URL.Path, "/manifests/"):
			host := "storage.googleapis.com"
			if invalid.Load() {
				host = "untrusted.example"
			}
			fmt.Fprintf(w, `{"version":"%s","url":"https://%s/antigravity-public/antigravity-cli/%s-123/%s","sha512":"%x"}`, v, host, v, agyAsset(), sha512.Sum512(agy))
		default:
			if !strings.Contains(r.URL.Path, "antigravity") && (r.URL.Path != "/repos/openai/codex/releases/assets/42" || r.Header.Get("Accept") != "application/octet-stream") {
				t.Error("unexpected asset request", r.URL.Path)
			}
			if slow.Load() {
				started <- struct{}{}
				<-r.Context().Done()
				return
			}
			if corrupt.Load() {
				w.Write([]byte("tampered"))
				return
			}
			if strings.Contains(r.URL.Path, "antigravity") {
				archive = agy
			}
			w.Write(archive)
		}
	}))
	defer srv.Close()
	target, _ := url.Parse(srv.URL)
	transport := srv.Client().Transport
	b.client.Transport = mirror(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Host = target.Host
		return transport.RoundTrip(r)
	})
	var received int64
	report := func(n, total int64) { received = n }
	for _, name := range []string{"codex", "agy"} {
		stale := filepath.Join(name, "staging-123")
		writeAgentFixture(t, b.root, filepath.Join(stale, packageMarker), name, 0600)
		if err := b.install(ctx, name, "install", report); err != nil || received == 0 {
			t.Fatal(name, err)
		}
		if _, err := os.Stat(filepath.Join(b.root, stale)); !os.IsNotExist(err) {
			t.Fatal("stale package survived reinstall", err)
		}
		before, _ := b.slots(name)
		corrupt.Store(true)
		if !errors.Is(b.install(ctx, name, "install", report), errIntegrity) {
			t.Fatal("tampered release accepted", name)
		}
		corrupt.Store(false)
		if after, _ := b.slots(name); before != after {
			t.Fatal("failed update replaced active version")
		}
	}
	version.Store(0)
	if err := b.install(ctx, "codex", "update", report); err != errIntegrity {
		t.Fatal("accepted stale release", err)
	}
	version.Store(2)
	mismatch.Store(true)
	if err := b.install(ctx, "codex", "update", report); !errors.Is(err, errSelfTest) || err.Error() != "self_test_mismatch" {
		t.Fatal("accepted wrong executable version", err)
	}
	mismatch.Store(false)
	invalid.Store(true)
	if _, err := b.release(ctx, "agy"); err != errIntegrity {
		t.Fatal("off-list URL accepted")
	}
	if _, err := b.release(ctx, "../other"); err != errPlatform {
		t.Fatal("unknown package accepted")
	}
	if p := b.probe(ctx, "codex", false, nil); p.Status != "needs_login" || p.Available {
		t.Fatal(p)
	}
	writeAgentFixture(t, home, ".codex/auth.json", `{"fixture":true}`, 0600)
	if p := b.probe(ctx, "codex", false, nil); p.Status != "ready" || !p.Runnable || p.Version != "1.2.1" {
		t.Fatal(p)
	}
	version.Store(2)
	if p := b.probe(ctx, "codex", false, nil); p.LatestVersion != "1.2.1" {
		t.Fatal("background scan ignored TTL", p)
	}
	conn, frames := workerSocket(t)
	c.DeviceType, c.discovery = "desktop", &agentDiscovery{box: b}
	ops := newDeviceOperations(t.Context(), c, conn)
	ops.handleProbeAgents(protocol.Message{RequestID: strings.Repeat("a", 32)})
	resp := requireFrame(t, frames, protocol.ProbeAgentsResult, "")
	ops.wg.Wait()
	if resp.Error != "" || resp.AgentProbes == nil {
		t.Fatal("explicit rescan failed", resp.Error)
	}
	if p := b.probe(ctx, "codex", false, nil); p.Status != "update_available" || !p.Available || p.LatestVersion != "1.2.2" {
		t.Fatal(p)
	}
	old, release, ok := b.acquire("codex")
	if !ok {
		t.Fatal("missing managed binary")
	}
	cmd := exec.CommandContext(t.Context(), old.Executable, "run")
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	if err := b.uninstall("codex"); err == nil {
		t.Fatal("removed busy version")
	}
	for _, n := range []int32{2, 3} {
		version.Store(n)
		if err := b.install(ctx, "codex", "update", report); err != nil {
			t.Fatal(err)
		}
	}
	writeAgentFixture(t, home, "finish", "ok", 0600)
	if err := cmd.Wait(); err != nil || out.String() != "1.2.1\n" {
		t.Fatal("interrupted old process", err)
	}
	release()
	if _, err := os.Stat(old.Executable); !os.IsNotExist(err) {
		t.Fatal("old process version not collected")
	}
	dirs, _ := filepath.Glob(filepath.Join(b.root, "codex", "v-*"))
	if len(dirs) != 2 {
		t.Fatal(dirs)
	}
	if _, code := b.begin(ctx, "../bad", "install"); code != "unsupported" {
		t.Fatal(code)
	}
	child, code := b.begin(ctx, "codex", "update")
	if code != "" {
		t.Fatal(code)
	}
	if _, code = b.begin(ctx, "codex", "install"); code != "busy" {
		t.Fatal(code)
	}
	writeAgentFixture(t, home, "bin/gh", `#!/bin/sh
case "$*" in
 --version) echo "gh version 2.81.0";;
 "auth status"*) echo "fixture-user";;
 *) exit 1;;
esac
`, 0700)
	if !c.discovery.scanTools(ctx, false)[0].LoggedIn {
		t.Fatal("missing PATH account")
	}
	slow.Store(true)
	done := make(chan error)
	version.Store(4)
	go func() { done <- b.install(child, "codex", "update", report) }()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		t.Fatal("download not started")
	}
	// Removal must complete while the other package is still downloading.
	ops.handle(protocol.Message{Type: protocol.ToolManage, RequestID: strings.Repeat("b", 32), Tool: "github", Status: "uninstall"})
	requireFrame(t, frames, "heartbeat", "")
	removed := requireFrame(t, frames, protocol.ToolResult, "")
	b.begin(ctx, "codex", "cancel")
	if removed.Error != "" || len(removed.Tools) != 1 || removed.Tools[0].Status != "not_installed" {
		t.Fatal("parallel GitHub removal failed", removed.Error)
	}
	if <-done == nil {
		t.Fatal("cancel ignored")
	}
	if tmp, _ := filepath.Glob(filepath.Join(b.root, "codex", "staging-*")); len(tmp) > 0 {
		t.Fatal(tmp)
	}
	current, _ := resolveExecutionEngine(c, "codex")
	if v := managedVersion(ctx, current); v != "1.2.3" {
		t.Fatal(v)
	}
	for _, tc := range []struct{ body, status string }{{"echo 0.9.0", "update_required"}, {"echo 9.0.0;exit 1", "unavailable"}, {"echo 'private path or dependency missing'", "unavailable"}} {
		if err := os.WriteFile(current.Executable, []byte("#!/bin/sh\n"+tc.body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
		p := b.probe(ctx, "codex", false, nil)
		raw, _ := json.Marshal(p)
		if p.Available || p.Status != tc.status || bytes.Contains(raw, []byte("private")) {
			t.Fatal(p)
		}
	}
	if err := b.uninstall("codex"); err != nil {
		t.Fatal(err)
	}
	if p := b.probe(ctx, "codex", false, nil); p.Status != "not_installed" {
		t.Fatal(p)
	}
	if raw, _ := os.ReadFile(filepath.Join(home, "bin/codex")); string(raw) != external {
		t.Fatal("uninstall modified the system executable")
	}
	if raw, _ := os.ReadFile(filepath.Join(home, ".codex/auth.json")); string(raw) != `{"fixture":true}` {
		t.Fatal("uninstall modified credentials")
	}
}

func TestManagedCLINPMOverNodeSocket(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	writeAgentFixture(t, home, ".gemini/oauth_creds.json", `{"refresh_token":"synthetic"}`, 0600)
	// The fake runtime rejects a system npm, user prefix, package scripts and
	// missing entrypoint. The CLI phase must see the real profile again.
	runtimeArchive := cliArchive(t, "node-v24.1.0/bin/node", `#!/bin/sh
case "$1" in
 */npm-cli.js)
   test "$HOME" = "$PWD/npm-home" || exit 2
   case "$*" in *"install --offline --ignore-scripts"*"--prefix $PWD "*) ;; *) exit 3;; esac
   /bin/mkdir -p node_modules/@google/gemini-cli/bundle
   echo bundled > node_modules/@google/gemini-cli/bundle/gemini.js;;
 */gemini.js)
   test "$2" = --version && test -f "$HOME/.gemini/oauth_creds.json" && echo 1.2.3;;
 *) exit 9;;
esac
`)
	pkg := []byte("verified npm tarball")
	digest := sha512.Sum512(pkg)
	osName, arch := target()
	filename := "node-v24.1.0-" + osName + "-" + arch + ".tar.gz"
	var tamper atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/@google/gemini-cli/latest":
			v := "1.2.3"
			if tamper.Load() {
				v = "1.2.4"
			}
			fmt.Fprintf(w, `{"name":"@google/gemini-cli","version":"%s","dist":{"integrity":"sha512-%s","tarball":"https://registry.npmjs.org/@google/gemini-cli/-/gemini-cli-%s.tgz"}}`, v, base64.StdEncoding.EncodeToString(digest[:]), v)
		case "/@google/gemini-cli/-/gemini-cli-1.2.3.tgz", "/@google/gemini-cli/-/gemini-cli-1.2.4.tgz":
			if tamper.Load() {
				w.Write([]byte("tamper"))
			} else {
				w.Write(pkg)
			}
		case "/dist/latest-v24.x/SHASUMS256.txt":
			fmt.Fprintf(w, "%s  %s\n", hash(runtimeArchive), filename)
		case "/dist/v24.1.0/" + filename:
			w.Write(runtimeArchive)
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()
	b := newToolbox(t.TempDir())
	target, _ := url.Parse(srv.URL)
	b.client.Transport = mirror(func(r *http.Request) (*http.Response, error) {
		r = r.Clone(r.Context())
		r.URL.Scheme, r.URL.Host = target.Scheme, target.Host
		return http.DefaultTransport.RoundTrip(r)
	})
	conn, received := workerSocket(t)
	conn.discovery = &agentDiscovery{box: b}
	c := config{DeviceType: "desktop", toolbox: b, discovery: conn.discovery}
	reportAgentProbes(t.Context(), c, true)
	ops := newDeviceOperations(t.Context(), c, conn)
	send := func(action string) protocol.AgentProbeStatus {
		t.Helper()
		req := protocol.Message{Type: protocol.ManageCLI, RequestID: strings.Repeat("a", 32), Tool: "gemini", Status: action}
		if !ops.handle(req) {
			t.Fatal("unhandled request")
		}
		if m := requireFrame(t, received, protocol.ManageCLIResult, ""); m.RequestID != req.RequestID || m.Error != "" {
			t.Fatal(m)
		}
		ops.wg.Wait()
		var p protocol.AgentProbeStatus
		var progress bool
		for len(received) > 0 || p.Engine == "" || p.Progress != nil && p.Progress.Error == "" {
			select {
			case m := <-received:
				if m.Type != "heartbeat" || m.AgentProbes == nil {
					t.Fatal("missing heartbeat")
				}
				for _, row := range *m.AgentProbes {
					if row.Engine == "gemini" {
						p = row
						progress = progress || row.Progress != nil && row.Progress.Bytes > 0
					}
				}
			case <-time.After(3 * time.Second):
				t.Fatal("no completion")
			}
		}
		if action == "install" && !progress {
			t.Fatal("no download progress")
		}
		return p
	}
	if p := send("install"); !p.Available || p.Status != "ready" {
		t.Fatal(p)
	}
	before, _ := b.slots("gemini")
	if p := send("update"); !p.Available || p.LatestVersion != "1.2.3" || p.Progress != nil {
		t.Fatal(p)
	}
	if after, previous := b.slots("gemini"); after != before || previous != "" {
		t.Fatal("same-version update replaced rollback slots")
	}
	tamper.Store(true)
	if p := send("update"); p.Progress == nil || p.Progress.Error != "integrity" || !p.Available {
		t.Fatal(p)
	}
	if p := send("uninstall"); p.Status != "not_installed" || p.Found {
		t.Fatal(p)
	}
	if _, err := os.Stat(filepath.Join(home, ".gemini/oauth_creds.json")); err != nil {
		t.Fatal(err)
	}
}

func TestManagedCLIAuthSignals(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	home := isolatedAgentHome(t)
	b := newToolbox(t.TempDir())
	for _, name := range []string{"claude", "gemini", "agy"} {
		b.checked[name] = time.Now()
		writeAgentFixture(t, b.root, name+"/current", "v-1\n", 0600)
		tool := managedEngine(name, filepath.Join(b.root, name, "v-1"))
		if tool.script != "" {
			writeAgentFixture(t, filepath.Dir(tool.script), filepath.Base(tool.script), "fixture", 0600)
		}
		writeAgentFixture(t, filepath.Dir(tool.Executable), filepath.Base(tool.Executable), `#!/bin/sh
case "$1" in
 --version|*/gemini.js) echo 2.1.5;;
 auth) test "$*" = "auth status --json" && /bin/cat "$HOME/auth-response";;
 models) echo gemini-3-pro;;
esac
`, 0700)
	}
	check := func(name, status string) {
		t.Helper()
		if p := b.probe(t.Context(), name, false, nil); p.Status != status || p.Available != (status == "ready") {
			t.Fatal(p)
		}
	}
	writeManagedFixture(t, b, "codex", `#!/bin/sh
case "$1" in
 --version) echo 0.180.0;;
 login) echo 'API key configured - ***'; exit 1;;
esac
`)
	check("codex", "unavailable")
	writeAgentFixture(t, home, ".claude.json", `{"oauthAccount":{"accountUuid":"stale"}}`, 0600)
	writeAgentFixture(t, home, "auth-response", `{"loggedIn":false}`, 0600)
	check("claude", "needs_login")
	writeAgentFixture(t, home, "auth-response", `{"loggedIn":true}`, 0600)
	check("claude", "ready")
	check("agy", "needs_login")
	t.Setenv("GEMINI_API_KEY", "synthetic")
	check("agy", "ready")
	writeAgentFixture(t, home, ".gemini/settings.json", `{"security":{"auth":{"selectedType":"oauth-personal"}}}`, 0600)
	writeAgentFixture(t, home, ".gemini/oauth_creds.json", `{"access_token":"expired","expiry_date":1}`, 0600)
	check("gemini", "needs_login")
}

func TestManagedCLILoginAndDispatch(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX executable fixture")
	}
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	t.Setenv("ANTHROPIC_API_KEY", "unrelated-fixture")
	c, j, _ := localFixture(t, "codex", "exit 10")
	b := newToolbox(t.TempDir())
	c.toolbox = b
	c.discovery = &agentDiscovery{box: b}
	b.checked["codex"] = time.Now()
	writeAgentFixture(t, b.root, "codex/current", "v-1\n", 0600)
	writeAgentFixture(t, b.root, "codex/v-1/bin/codex", `#!/bin/sh
test -z "$ANTHROPIC_API_KEY" || exit 9
case "$1 $2" in
 "--version ") echo 1.2.3;;
 "login --device-auth") test "$HTTPS_PROXY" = fixture-device && test "$https_proxy" = "$HTTPS_PROXY" && test -z "$TASK_ONLY" || exit 31
 printf "%s" "$HTTPS_PROXY"
 echo signed-in > "$HOME/session";;
 "login status") test -f "$HOME/session" && echo "Logged in" || echo "Not logged in";;
 "exec "*) echo '{"type":"item.completed","item":{"type":"agent_message","text":"managed result"}}'; echo '{"type":"turn.completed"}';;
 *) exit 8;;
esac
`, 0700)
	if !unsafeRepo(c, filepath.Join(b.root, "codex")) {
		t.Fatal("toolbox exposed as task directory")
	}
	conn, frames := workerSocket(t)
	conn.discovery = c.discovery
	t.Setenv("https_proxy", "fixture-host")
	t.Setenv("HTTPS_PROXY", "fixture-host")
	store, err := devicesecrets.New(t.TempDir(), "test", "owner", "node")
	if err != nil {
		t.Fatal("store")
	}
	conn.secrets = store
	for _, name := range []string{"HTTPS_PROXY", "TASK_ONLY"} {
		req := protocol.SecretRequest{Method: "PUT", Name: name}
		if req.Seal(store.PublicKey(), []byte("fixture-device")) != nil || store.Reply(protocol.Message{Type: protocol.DeviceSecrets, SecretRequest: &req}).Error != "" {
			t.Fatal("write")
		}
	}
	var received bytes.Buffer
	ops := newDeviceOperations(t.Context(), c, conn)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if err := ops.loginCLI(ctx, nil, protocol.Message{Tool: "codex"}, func(data []byte) error { _, err := received.Write(data); return err }); err != nil {
		t.Fatal(err)
	}
	if received.Len() == 0 || strings.Contains(received.String(), "fixture-device") || os.Getenv("https_proxy") != "fixture-host" {
		t.Fatal("proxy isolation")
	}
	beat := requireFrame(t, frames, "heartbeat", "")
	ready := false
	for _, p := range *beat.AgentProbes {
		if p.Engine == "codex" {
			ready = p.Managed && p.Available && p.Status == "ready"
		}
	}
	if !ready {
		t.Fatal("login did not refresh readiness")
	}
	if q := runJob(ctx, c, &cache{}, conn, j); q != nil {
		t.Fatal(q)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if r := requireFrame(t, frames, protocol.WorkerResult, j.ID); r.Status != "succeeded" || r.Log != "managed result" {
		t.Fatal(r)
	}
	if err := b.uninstall("codex"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(b.root, "codex")); err != nil {
		t.Fatal(err)
	}
	if _, ok := b.resolve("codex"); ok || b.uninstall("codex") == nil {
		t.Fatal("redirected tool accepted")
	}
}

func TestManagedCLIArchiveBoundary(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "archive.gz")
	if err := os.WriteFile(path, cliArchive(t, "../other", "bad"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := unpack(t.Context(), path, filepath.Join(dir, "staging"), "codex"); err == nil {
		t.Fatal("traversal accepted")
	}
	for _, s := range []string{"pi", "unknown", "../codex", "https://example.org", "codex --help"} {
		if protocol.ManagedCLI(s) {
			t.Fatal(s)
		}
	}
}

func TestManagedCLIInterruptedRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX symlink fixture")
	}
	home := isolatedAgentHome(t)
	data := t.TempDir()
	b := newToolbox(data)
	dir := filepath.Join(b.root, "codex")
	writeAgentFixture(t, dir, "staging-111/"+packageMarker, "codex", 0600)
	writeAgentFixture(t, dir, "staging-111/bin/codex", "partial", 0700)
	writeAgentFixture(t, dir, "staging-222/download.gz", "partial", 0700)
	writeAgentFixture(t, dir, "current.next", "v-123\n", 0600)
	if p := b.probe(t.Context(), "codex", true, nil); p.Found || p.Status != "not_installed" {
		t.Fatal(p)
	}
	writeAgentFixture(t, dir, "current", "v-1\nv-2", 0600)
	for _, version := range []string{"v-1", "v-2"} {
		writeAgentFixture(t, dir, version+"/"+packageMarker, "codex", 0600)
	}
	protected := []string{
		"codex/v-1/bin/codex", "codex/v-2/bin/codex", "codex/v-456/manual",
		"codex/staging-333/notes", "codex/staging-333/download.gz",
		"codex/staging-444/" + packageMarker, "codex/staging-manual/download.gz",
		"claude/staging-222/download.tgz",
	}
	for _, file := range protected {
		writeAgentFixture(t, b.root, file, "other", 0600)
	}
	writeAgentFixture(t, home, ".codex/auth.json", "credential", 0600)
	if err := os.Symlink(home, filepath.Join(dir, "staging-555")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(home, filepath.Join(dir, "staging-111", "link")); err != nil {
		t.Fatal(err)
	}
	lock, err := b.lockPackage("codex")
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	restart := newToolbox(data)
	restart.client.Transport = mirror(func(*http.Request) (*http.Response, error) { return nil, errors.New("offline") })
	retry := func() error { return restart.install(t.Context(), "codex", "install", func(int64, int64) {}) }
	if err := retry(); err == nil || err.Error() != "busy" {
		t.Fatal(err)
	}
	if err := restart.uninstall("codex"); err == nil || err.Error() != "busy" {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "staging-111/bin/codex")); err != nil {
		t.Fatal(err)
	}
	lock.Close()
	if err := retry(); !errors.Is(err, errSource) {
		t.Fatal(err)
	}
	for _, file := range []string{"staging-111", "staging-222", "current.next"} {
		if _, err := os.Lstat(filepath.Join(dir, file)); !os.IsNotExist(err) {
			t.Fatal(file, err)
		}
	}
	restart.prune("codex")
	if current, previous := restart.slots("codex"); current != "v-1" || previous != "v-2" {
		t.Fatal("failed reinstall changed version slots")
	}
	for _, file := range protected {
		if string(readProbeFile(filepath.Join(b.root, file))) != "other" {
			t.Fatal(file)
		}
	}
	if _, err := os.Readlink(filepath.Join(dir, "staging-555")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(home, ".codex/auth.json"), filepath.Join(dir, "current.next")); err != nil {
		t.Fatal(err)
	}
	if err := retry(); !errors.Is(err, errPackage) {
		t.Fatal(err)
	}
	if _, err := os.Readlink(filepath.Join(dir, "current.next")); err != nil {
		t.Fatal(err)
	}
	if string(readProbeFile(filepath.Join(home, ".codex/auth.json"))) != "credential" {
		t.Fatal("credential modified")
	}
	// A release can trigger pruning even when the version pointer is unreadable.
	writeAgentFixture(t, dir, "current", "broken", 0600)
	restart.prune("codex")
	for _, version := range []string{"v-1", "v-2"} {
		if !ownedPackage(filepath.Join(dir, version), "codex") {
			t.Fatal("pruned a version without a valid pointer", version)
		}
	}
}
