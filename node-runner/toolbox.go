package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Only self-contained npm packages and official platform archives. An empty
// login command opens the vendor's interactive login/model picker.
var managedTools = map[string]struct {
	minimum, pkg, script, repo string
	login                      []string
	privateHome                bool
	authFiles                  []string
}{
	"github":   {minimum: "2.40.0", repo: "cli/cli"},
	"codex":    {minimum: "0.120.0", repo: "openai/codex", login: []string{"login", "--device-auth"}},
	"agy":      {minimum: "1.0.0", login: []string{"login", "--no-browser"}},
	"claude":   {minimum: "2.1.0", pkg: "@anthropic-ai/claude-code", login: []string{"auth", "login"}},
	"gemini":   {minimum: "0.30.0", pkg: "@google/gemini-cli", script: "bundle/gemini.js"},
	"pi-agent": {minimum: "1.11.0", repo: "earendil-works/pi", privateHome: true, authFiles: []string{".pi/agent/auth.json", ".pi/agent/models.json"}},
	"opencode": {minimum: "2.6.7", repo: "anomalyco/opencode", login: []string{"auth", "login", "--standalone"}, privateHome: true, authFiles: []string{".config/opencode/opencode.json"}},
	"qwen":     {minimum: "0.31.0", pkg: "@qwen-code/qwen-code", script: "cli-entry.js", privateHome: true, authFiles: []string{".qwen/settings.json", ".qwen/oauth_creds.json", ".qwen/subscription_credentials.json"}},
	"kimi":     {minimum: "2.11.0", pkg: "@moonshot-ai/kimi-code", script: "dist/main.mjs", privateHome: true},
}

var versionDirectory = regexp.MustCompile(`^v-[0-9]+$`)

type cliOperation struct {
	cancel   context.CancelFunc
	progress protocol.CLIProgress
}

type toolbox struct {
	chat                          chatPool
	piProbe, codexProbe, agyProbe chatProbe
	root                          string
	publisher
	mu         sync.Mutex
	pins       map[string]int
	operations map[string]*cliOperation
	latest     map[string]string
	checked    map[string]time.Time
}

func newToolbox(data string) *toolbox {
	if canonical, err := filepath.EvalSymlinks(data); err == nil {
		data = canonical
	}
	return &toolbox{root: filepath.Join(data, "cli-toolbox"), publisher: officialSources(), pins: map[string]int{}, operations: map[string]*cliOperation{}, latest: map[string]string{}, checked: map[string]time.Time{}}
}

func older(a, b string) bool {
	if !stableVersion.MatchString(a) || !stableVersion.MatchString(b) {
		return false
	}
	left, right := strings.Split(a, "."), strings.Split(b, ".")
	for i := range left {
		x, _ := strconv.Atoi(left[i])
		y, _ := strconv.Atoi(right[i])
		if x != y {
			return x < y
		}
	}
	return false
}

func managedEngine(name, dir string) engine {
	return managedEngineFor(name, dir, runtime.GOOS, runtime.GOARCH)
}

func managedEngineFor(name, dir, platform, arch string) engine {
	if p := managedTools[name]; p.script != "" {
		return engine{managed: name, Executable: nodeBinary(dir, platform), script: filepath.Join(dir, "node_modules", p.pkg, p.script)}
	}
	exe := name
	if name == "github" {
		exe = "gh"
	}
	if name == "pi-agent" {
		exe = "pi"
		// The Windows ZIP is flat; the Unix tarballs include a pi/ root.
		if platform != "windows" {
			dir = filepath.Join(dir, "pi")
		}
	}
	if platform == "windows" {
		exe += ".exe"
	}
	switch name {
	case "codex":
		dir = filepath.Join(dir, "bin")
	case "claude":
		osName, arch := packageTarget(platform, arch)
		dir = filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code-"+osName+"-"+arch)
	}
	return engine{managed: name, Executable: filepath.Join(dir, exe)}
}

func (b *toolbox) engine(name, dir string) engine {
	e := managedEngine(name, dir)
	if managedTools[name].privateHome {
		e.home = filepath.Join(filepath.Dir(b.root), "cli-home")
	}
	return e
}

func (e engine) commandArgs(args []string) []string {
	if e.script != "" {
		return append([]string{e.script}, args...)
	}
	return args
}

func managedHome() string {
	if home := os.Getenv("PAICO_MANAGED_HOME"); filepath.IsAbs(home) {
		return home
	}
	home, _ := os.UserHomeDir()
	return home
}

// Probes must use the same private profile as the managed process, even
// when a parent shell exported a personal CODEX_HOME.
func codexHome() string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" && !filepath.IsAbs(os.Getenv("PAICO_MANAGED_HOME")) {
		return dir
	}
	if home := managedHome(); home != "" {
		return filepath.Join(home, ".codex")
	}
	return ""
}

func managedEnv(e engine) []string {
	env := localProcessEnv(safeEnv())
	home := e.home
	if home == "" {
		home = os.Getenv("PAICO_MANAGED_HOME")
	}
	if filepath.IsAbs(home) {
		for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
			env = withEnv(env, key, home)
		}
	}
	var keys []string
	switch e.managed {
	case "pi-agent":
		env = append(env, "PI_CODING_AGENT_DIR="+filepath.Join(home, ".pi", "agent"), "PI_OFFLINE=1")
	case "opencode":
		env = append(env, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "XDG_DATA_HOME="+filepath.Join(home, ".local", "share"), "XDG_STATE_HOME="+filepath.Join(home, ".local", "state"), "XDG_CACHE_HOME="+filepath.Join(home, ".cache"), "OPENCODE_DISABLE_AUTOUPDATE=1")
	case "qwen":
		env = append(env, "QWEN_HOME="+filepath.Join(home, ".qwen"))
	case "kimi":
		env = append(env, "KIMI_CODE_HOME="+filepath.Join(home, ".kimi-code"))
	case "codex":
		if filepath.IsAbs(home) {
			env = append(env, "CODEX_HOME="+filepath.Join(home, ".codex"))
		} else {
			keys = []string{"CODEX_HOME", "OPENAI_API_KEY"}
		}
	case "claude":
		if filepath.IsAbs(home) {
			env = append(env, "CLAUDE_CONFIG_DIR="+filepath.Join(home, ".claude"))
		} else {
			keys = []string{"CLAUDE_CONFIG_DIR", "ANTHROPIC_API_KEY"}
		}
	case "agy", "gemini":
		keys = []string{"GOOGLE_API_KEY", "GEMINI_API_KEY"}
	}
	for _, key := range keys {
		if value := os.Getenv(key); value != "" {
			env = append(env, key+"="+value)
		}
	}
	if e.script != "" {
		env = withEnv(env, "PATH", filepath.Dir(e.Executable)+string(os.PathListSeparator)+os.Getenv("PATH"))
	}
	return append(env, "DISABLE_AUTOUPDATER=1", "GEMINI_CLI_NO_UPDATE=1")
}

// current is one atomic file, including the rollback slot. Its contents are
// directory basenames generated locally, never commands or supplied paths.
func (b *toolbox) slots(name string) (current, previous string) {
	path := filepath.Join(b.root, name, "current")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() {
		return "", ""
	}
	data := readProbeFile(path)
	if len(data) == 0 {
		return "", ""
	}
	current, previous, _ = strings.Cut(string(data), "\n")
	if !versionDirectory.MatchString(current) {
		return "", ""
	}
	return current, previous
}

// The app data parent may be a symlink (e.g. macOS /var). Nothing
// inside the toolbox may redirect a managed command or cleanup elsewhere.
func (b *toolbox) safePath(name string) bool {
	if !protocol.ManagedCLI(name) && !protocol.RegisteredTool(name) {
		return false
	}
	for _, path := range []string{b.root, filepath.Join(b.root, name)} {
		info, err := os.Lstat(path)
		if !os.IsNotExist(err) && (err != nil || !info.IsDir()) {
			return false
		}
	}
	return true
}

func (b *toolbox) resolve(name string) (engine, bool) {
	if !b.safePath(name) {
		return engine{}, false
	}
	current, _ := b.slots(name)
	if current == "" {
		return engine{}, false
	}
	e := b.engine(name, filepath.Join(b.root, name, current))
	if e.home != "" {
		if info, err := os.Lstat(e.home); err != nil || !info.IsDir() {
			return engine{}, false
		}
	}
	if _, err := exec.LookPath(e.Executable); err != nil {
		return engine{}, false
	}
	for _, path := range []string{e.Executable, e.script} {
		if path == "" {
			continue
		}
		resolved, err := filepath.EvalSymlinks(path)
		if err != nil || resolved != path {
			return engine{}, false
		}
	}
	return e, true
}

// Pin the exact version before resolving a worker/login command. A second
// upgrade cannot remove lazily loaded modules from an in-flight process.
func (b *toolbox) acquire(name string) (engine, func(), bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	e, ok := b.resolve(name)
	if !ok {
		return engine{}, nil, false
	}
	b.pins[e.Executable]++
	return e, func() {
		b.mu.Lock()
		defer b.mu.Unlock()
		b.pins[e.Executable]--
		if b.pins[e.Executable] == 0 {
			delete(b.pins, e.Executable)
			if lock, err := b.lockPackage(name); err == nil {
				b.prune(name)
				lock.Close()
			}
		}
	}, true
}

func (b *toolbox) prune(name string) {
	if !b.safePath(name) {
		return
	}
	current, previous := b.slots(name)
	if current == "" || previous != "" && !versionDirectory.MatchString(previous) {
		return
	}
	dir := filepath.Join(b.root, name)
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		v := entry.Name()
		if !entry.IsDir() || !versionDirectory.MatchString(v) || v == current || v == previous {
			continue
		}
		path := filepath.Join(dir, v)
		if b.pins[managedEngine(name, path).Executable] == 0 && ownedPackage(path, name) {
			_ = os.RemoveAll(path)
		}
	}
}

// Keep the lock outside the package so uninstall cannot unlink it.
func (b *toolbox) lockPackage(name string) (*os.File, error) {
	if !b.safePath(name) {
		return nil, errPackage
	}
	if err := os.MkdirAll(b.root, 0700); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(b.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	lock, err := lockStateFile(root, "."+name+".lock")
	if err != nil {
		return nil, errors.New("busy")
	}
	return lock, nil
}

func (b *toolbox) uninstall(name string) error {
	lock, err := b.lockPackage(name)
	if err != nil {
		return err
	}
	defer lock.Close()
	b.mu.Lock()
	defer b.mu.Unlock()
	if !b.safePath(name) {
		return errPackage
	}
	dir := filepath.Join(b.root, name)
	for path := range b.pins {
		if inside(dir, path) {
			return errors.New("busy")
		}
	}
	b.chat.stopEngine(name)
	return os.RemoveAll(dir)
}

const packageMarker = ".paico-package"

func ownedPackage(dir, name string) bool {
	path := filepath.Join(dir, packageMarker)
	info, err := os.Lstat(path)
	return err == nil && info.Mode().IsRegular() && info.Size() == int64(len(name)) && string(readProbeFile(path)) == name
}

var stagingDirectory = regexp.MustCompile(`^staging-[0-9]{1,10}$`)
var packagePointer = regexp.MustCompile(`^v-[0-9]{1,10}\n(v-[0-9]{1,10})?$`)

// Older packages had no marker. Only recognize their interrupted download,
// never arbitrary contents under a staging-like name.
func cleanInterrupted(dir, name string) error {
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != dir {
		return errPackage
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		base := entry.Name()
		path := filepath.Join(dir, base)
		switch {
		case base == "current" || base == "current.next":
			if !entry.Type().IsRegular() || !packagePointer.Match(readProbeFile(path)) {
				return errPackage
			}
			if base == "current" {
				continue
			}
			if err := root.Remove(base); err != nil {
				return err
			}
		case entry.IsDir() && stagingDirectory.MatchString(base):
			if !ownedPackage(path, name) {
				files, err := os.ReadDir(path)
				if err != nil || len(files) != 1 || !files[0].Type().IsRegular() {
					continue
				}
				download := "download.gz"
				if name == "claude" || name == "gemini" {
					download = "download.tgz"
				}
				if name == "agy" && runtime.GOOS == "windows" {
					download = "agy.exe"
				}
				if files[0].Name() != download {
					continue
				}
			}
			if err := root.RemoveAll(base); err != nil {
				return err
			}
		}
	}
	return nil
}

func (b *toolbox) install(ctx context.Context, name, action string, progress downloadProgress) error {
	lock, err := b.lockPackage(name)
	if err != nil {
		return err
	}
	defer lock.Close()
	dir := filepath.Join(b.root, name)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	if err = cleanInterrupted(dir, name); err != nil {
		return err
	}
	d, err := b.release(ctx, name)
	if err != nil {
		return err
	}
	// A stale registry response must not roll back a working installation.
	if current, ok := b.resolve(name); ok {
		installed := managedVersion(ctx, current)
		if older(d.version, installed) {
			return errIntegrity
		}
		// A repeated update must not replace the rollback slot. An explicit
		// install can still repair a damaged copy of the same version.
		if action == "update" && installed == d.version {
			b.mu.Lock()
			b.latest[name], b.checked[name] = d.version, time.Now()
			b.mu.Unlock()
			return nil
		}
	}
	stage, err := os.MkdirTemp(dir, "staging-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err = os.WriteFile(filepath.Join(stage, packageMarker), []byte(name), 0600); err != nil {
		return err
	}
	if err = b.stage(ctx, stage, name, d, progress); err != nil {
		return err
	}
	e := b.engine(name, stage)
	if e.home != "" {
		if err = ensurePrivateDirectory(e.home); err != nil {
			return err
		}
	}
	if actual, err := checkManagedVersion(ctx, e); err != nil {
		return err
	} else if actual != d.version {
		return checkFailure("self_test_mismatch")
	}
	version := "v-" + strings.TrimPrefix(filepath.Base(stage), "staging-")
	b.mu.Lock()
	defer b.mu.Unlock()
	if err = ctx.Err(); err != nil {
		return err
	}
	current, _ := b.slots(name)
	if err = os.Rename(stage, filepath.Join(dir, version)); err != nil {
		return err
	}
	defer b.prune(name)
	tmp := filepath.Join(dir, "current.next")
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer os.Remove(tmp)
	_, err = f.WriteString(version + "\n" + current)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if err = os.Rename(tmp, filepath.Join(dir, "current")); err != nil {
		return err
	}
	b.chat.stopEngine(name)
	b.latest[name], b.checked[name] = d.version, time.Now()
	return nil
}

func managedCommand(ctx context.Context, e engine, args ...string) (string, error) {
	return managedInput(ctx, e, "", args...)
}

func managedInput(ctx context.Context, e engine, input string, args ...string) (string, error) {
	timeout := 6 * time.Second
	// The first launch on Windows includes scanning newly unpacked binaries.
	if runtime.GOOS == "windows" && len(args) > 0 && (args[0] == "--version" || args[0] == "--help" || args[0] == "exec" || args[0] == "features") {
		timeout = 30 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.Executable, e.commandArgs(args)...)
	if input != "" {
		cmd.Stdin = strings.NewReader(input)
	}
	cmd.Env = managedEnv(e)
	cmd.Dir = progressFirst(e.home, managedHome())
	cmd.WaitDelay = 200 * time.Millisecond
	configureProcess(cmd)
	var out, warnings boundedProbeOutput
	cmd.Stdout = &out
	cmd.Stderr = &out
	version := len(args) == 1 && args[0] == "--version"
	if version || len(args) > 0 && args[0] == "debug" {
		// Do not mistake paths or dependency versions in stderr for the CLI.
		cmd.Stderr = &warnings
	}
	err := cmd.Run()
	if ctx.Err() != nil {
		return "", ctx.Err()
	}
	if out.truncated || warnings.truncated {
		return "", errSelfTest
	}
	if version && out.buf.Len() == 0 {
		out = warnings
	}
	return strings.TrimSpace(ansiControl.ReplaceAllString(out.buf.String(), "")), err
}

func managedVersion(ctx context.Context, e engine) string {
	version, _ := checkManagedVersion(ctx, e)
	return version
}

type checkFailure string

func (c checkFailure) Error() string { return string(c) }
func (c checkFailure) Unwrap() error { return errSelfTest }

// Only fixed codes leave the runner; command errors may include private paths.
func checkManagedVersion(ctx context.Context, e engine) (string, error) {
	output, err := managedCommand(ctx, e, "--version")
	switch {
	case errors.Is(err, context.DeadlineExceeded):
		return "", checkFailure("self_test_timeout")
	case errors.Is(err, os.ErrPermission):
		return "", checkFailure("self_test_denied")
	case errors.Is(err, os.ErrNotExist):
		return "", checkFailure("self_test_missing")
	case errors.Is(err, errSelfTest):
		return "", checkFailure("self_test_output")
	case err != nil:
		if _, ok := err.(*exec.ExitError); ok {
			return "", checkFailure("self_test_exit")
		}
		return "", checkFailure("self_test_launch")
	}
	for _, token := range strings.Fields(output) {
		if version := strings.TrimPrefix(token, "v"); stableVersion.MatchString(version) {
			return version, nil
		}
	}
	return "", checkFailure("self_test_output")
}

func (b *toolbox) checkLatest(ctx context.Context, name string) string {
	b.mu.Lock()
	latest := b.latest[name]
	if time.Since(b.checked[name]) < 6*time.Hour {
		b.mu.Unlock()
		return latest
	}
	started := time.Now()
	b.checked[name] = started
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	release, err := b.release(ctx, name)
	b.mu.Lock()
	defer b.mu.Unlock()
	// A newer explicit scan or install supersedes this in-flight lookup.
	if b.checked[name] != started {
		return b.latest[name]
	}
	if err == nil {
		b.latest[name] = release.version
	} else {
		b.checked[name] = time.Now().Add(-6*time.Hour + 10*time.Minute)
	}
	return b.latest[name]
}

func (b *toolbox) probe(ctx context.Context, name string, localOnly bool, cache *agyModelsCache) protocol.AgentProbeStatus {
	p := protocol.AgentProbeStatus{Managed: true, Engine: name, Status: "not_installed"}
	defer func() {
		if !localOnly && !p.SupportsChat && ctx.Err() == nil {
			b.chat.stopEngine(name)
		}
	}()
	if !supportedPlatform() {
		p.Status, p.Reason = "unavailable", "unsupported"
		return p
	}
	e, ok := b.resolve(name)
	if !ok {
		if _, err := os.Lstat(filepath.Join(b.root, name, "current")); !os.IsNotExist(err) {
			p.Found, p.Status, p.Reason = true, "unavailable", "self_test_missing"
		}
		return p
	}
	p.Found, p.Status = true, "unavailable"
	if localOnly {
		p.Reason = "checking"
		return p
	}
	latest := make(chan string, 1)
	go func() { latest <- b.checkLatest(ctx, name) }()
	var err error
	var chat bool
	cached := name == "pi-agent" || name == "codex" || name == "agy"
	if cached {
		p.Version, chat, err = b.probeChat(ctx, e)
	} else {
		p.Version, err = checkManagedVersion(ctx, e)
	}
	if err != nil {
		p.Reason = err.Error()
		return p
	}
	if older(p.Version, managedTools[name].minimum) {
		p.Status, p.LatestVersion = "update_required", <-latest
		return p
	}
	// Retain existing model discovery, but never infer a working installation
	// from an account name, stale settings or a nonempty credentials object.
	if name == "agy" && cache == nil {
		cache = &agyModelsCache{}
	}
	// A keyring-backed Codex login may have no auth.json. Resolve its
	// authoritative status before deciding whether to read a bundled catalog.
	codexReady := false
	if name == "codex" {
		out, err := managedCommand(ctx, e, "login", "status")
		// New Codex releases distinguish configured API keys from ChatGPT
		// sessions. Trust only a successful CLI status, not an auth file.
		codexReady = err == nil && !loginError(out) && (strings.Contains(strings.ToLower(out), "logged in") || strings.Contains("\n"+out, "\nAPI key configured - "))
		if !codexReady && !loginError(out) {
			p.Reason = "auth_check"
			return p
		}
	}
	models := probeResolvedAgent(ctx, e, name, false, name != "agy" && name != "gemini" && !codexReady && e.home == "", cache)
	p.Models, p.DefaultModel, p.DefaultThinking = models.Models, models.DefaultModel, models.DefaultThinking
	ready := models.Available
	switch name {
	case "codex":
		ready = codexReady
	case "claude":
		out, err := managedCommand(ctx, e, "auth", "status", "--json")
		var result struct {
			LoggedIn *bool `json:"loggedIn"`
		}
		if json.Unmarshal([]byte(out), &result) != nil || result.LoggedIn == nil || *result.LoggedIn && err != nil {
			p.Reason = "auth_check"
			return p
		}
		ready = *result.LoggedIn
	case "agy":
		home := managedHome()
		key, credentials := agyCredentials(home, e.Executable)
		data := cache.latest(key)
		if key.invalid || credentials && len(data) == 0 {
			p.Reason = "auth_check"
			return p
		}
		ready = credentials && models.Available && len(parseAgyModels(data).models) > 0
	case "gemini":
		home := managedHome()
		auth := probeJSONFile(filepath.Join(home, ".gemini", "oauth_creds.json"))
		expiry, _ := auth["expiry_date"].(float64)
		oauth := field(auth, "refresh_token") != "" || field(auth, "access_token") != "" && expiry > float64(time.Now().UnixMilli())
		settings := probeJSONFile(filepath.Join(home, ".gemini", "settings.json"))
		security, _ := settings["security"].(map[string]any)
		selection, _ := security["auth"].(map[string]any)
		switch field(selection, "selectedType") {
		case "oauth-personal":
			ready = oauth
		case "gemini-api-key":
			ready = hasEnv("GEMINI_API_KEY")
		case "vertex-ai":
			ready = hasEnv("GOOGLE_API_KEY")
		case "":
			ready = oauth || hasEnv("GEMINI_API_KEY", "GOOGLE_API_KEY")
		}
	}
	p.LatestVersion = <-latest
	p.Status = "needs_login"
	if ready {
		p.Status, p.Available, p.Runnable = "ready", true, true
		p.Permissions = e.permissionModes(ctx, p.Version)
		p.InteractiveApproval = len(p.Permissions) > 0
		p.SupportsChat = chat || !cached && e.supportsChat(ctx, p.Version)
		if name == "codex" {
			ch, ok := activeCodexChannel()
			p.SupportsChat = p.SupportsChat && ok && (ch.ID == "openai" || ch.URL != "")
		}
		if older(p.Version, p.LatestVersion) {
			p.Status = "update_available"
		}
	}
	p.PopulateModels()
	return p
}
