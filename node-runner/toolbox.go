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

var minimumCLI = map[string]string{"codex": "0.120.0", "agy": "1.0.0", "claude": "2.1.0", "gemini": "0.30.0"}
var versionDirectory = regexp.MustCompile(`^v-[0-9]+$`)

type cliOperation struct {
	cancel   context.CancelFunc
	progress protocol.CLIProgress
}

type toolbox struct {
	root string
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
	exe := name
	if runtime.GOOS == "windows" {
		exe += ".exe"
	}
	switch name {
	case "codex":
		dir = filepath.Join(dir, "bin")
	case "gemini":
		return engine{managed: name, Executable: nodeBinary(dir), script: filepath.Join(dir, "node_modules", "@google", "gemini-cli", "bundle", "gemini.js")}
	case "claude":
		osName, arch := target()
		dir = filepath.Join(dir, "node_modules", "@anthropic-ai", "claude-code-"+osName+"-"+arch)
	}
	return engine{managed: name, Executable: filepath.Join(dir, exe)}
}

func (e engine) commandArgs(args []string) []string {
	if e.script != "" {
		return append([]string{e.script}, args...)
	}
	return args
}

func managedEnv(e engine) []string {
	env := localProcessEnv(safeEnv())
	var keys []string
	switch e.managed {
	case "codex":
		keys = []string{"CODEX_HOME", "OPENAI_API_KEY"}
	case "claude":
		keys = []string{"CLAUDE_CONFIG_DIR", "ANTHROPIC_API_KEY"}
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
	data := readProbeFile(filepath.Join(b.root, name, "current"))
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
	if !protocol.ManagedCLI(name) {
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
	e := managedEngine(name, filepath.Join(b.root, name, current))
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
			b.prune(name)
		}
	}, true
}

func (b *toolbox) prune(name string) {
	if !b.safePath(name) {
		return
	}
	current, previous := b.slots(name)
	dir := filepath.Join(b.root, name)
	entries, _ := os.ReadDir(dir)
	for _, entry := range entries {
		v := entry.Name()
		if !versionDirectory.MatchString(v) || v == current || v == previous {
			continue
		}
		path := filepath.Join(dir, v)
		if b.pins[managedEngine(name, path).Executable] == 0 {
			_ = os.RemoveAll(path)
		}
	}
}

func (b *toolbox) uninstall(name string) error {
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
	return os.RemoveAll(dir)
}

func (b *toolbox) install(ctx context.Context, name string, progress downloadProgress) error {
	if !b.safePath(name) {
		return errPackage
	}
	d, err := b.release(ctx, name)
	if err != nil {
		return err
	}
	dir := filepath.Join(b.root, name)
	if err = os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	// An abrupt power loss may leave a partial download or pointer behind.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() == "current.next" || strings.HasPrefix(entry.Name(), "staging-") {
			if err = os.RemoveAll(filepath.Join(dir, entry.Name())); err != nil {
				return err
			}
		}
	}
	stage, err := os.MkdirTemp(dir, "staging-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(stage)
	if err = b.stage(ctx, stage, name, d, progress); err != nil {
		return err
	}
	if version := managedVersion(ctx, managedEngine(name, stage)); version != d.version || older(version, minimumCLI[name]) {
		return errSelfTest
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
	defer os.Remove(tmp)
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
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
	b.latest[name], b.checked[name] = d.version, time.Now()
	return nil
}

func managedCommand(ctx context.Context, e engine, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.Executable, e.commandArgs(args)...)
	cmd.Env = managedEnv(e)
	cmd.Dir, _ = os.UserHomeDir()
	cmd.WaitDelay = 200 * time.Millisecond
	configureProcess(cmd)
	var out boundedProbeOutput
	cmd.Stdout = &out
	cmd.Stderr = &out
	err := cmd.Run()
	if out.truncated || ctx.Err() != nil {
		return "", errSelfTest
	}
	return strings.TrimSpace(out.buf.String()), err
}

func managedVersion(ctx context.Context, e engine) string {
	output, err := managedCommand(ctx, e, "--version")
	if err != nil {
		return ""
	}
	version := probeVersion.FindString(output)
	if !stableVersion.MatchString(version) {
		return ""
	}
	return version
}

func (b *toolbox) checkLatest(ctx context.Context, name string) string {
	b.mu.Lock()
	latest := b.latest[name]
	if time.Since(b.checked[name]) < 6*time.Hour {
		b.mu.Unlock()
		return latest
	}
	b.checked[name] = time.Now()
	b.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	release, err := b.release(ctx, name)
	b.mu.Lock()
	defer b.mu.Unlock()
	if err == nil {
		b.latest[name] = release.version
	} else {
		b.checked[name] = time.Now().Add(-6*time.Hour + 10*time.Minute)
	}
	return b.latest[name]
}

func (b *toolbox) probe(ctx context.Context, name string, localOnly bool, cache *agyModelsCache) protocol.AgentProbeStatus {
	p := protocol.AgentProbeStatus{Managed: true, Engine: name, Status: "not_installed"}
	if !supportedPlatform() {
		p.Status, p.Reason = "unavailable", "unsupported"
		return p
	}
	e, ok := b.resolve(name)
	if !ok {
		if _, err := os.Lstat(filepath.Join(b.root, name, "current")); !os.IsNotExist(err) {
			p.Found, p.Status, p.Reason = true, "unavailable", "self_test"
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
	p.Version = managedVersion(ctx, e)
	if p.Version == "" {
		p.Reason = "self_test"
		return p
	}
	if older(p.Version, minimumCLI[name]) {
		p.Status, p.LatestVersion = "update_required", <-latest
		return p
	}
	// Retain existing model discovery, but never infer a working installation
	// from an account name, stale settings or a nonempty credentials object.
	if name == "agy" && cache == nil {
		cache = &agyModelsCache{}
	}
	models := probeResolvedAgent(ctx, e, name, false, name != "agy", cache)
	p.Models, p.DefaultModel, p.DefaultThinking = models.Models, models.DefaultModel, models.DefaultThinking
	ready := false
	switch name {
	case "codex":
		out, err := managedCommand(ctx, e, "login", "status")
		ready = err == nil && strings.Contains(strings.ToLower(out), "logged in") && !loginError(out)
		if !ready && !loginError(out) {
			p.Reason = "auth_check"
			return p
		}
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
		home, _ := os.UserHomeDir()
		key, credentials := agyCredentials(home, e.Executable)
		data := cache.latest(key)
		if key.invalid || credentials && len(data) == 0 {
			p.Reason = "auth_check"
			return p
		}
		ready = credentials && models.Available && len(parseAgyModels(data).models) > 0
	case "gemini":
		home, _ := os.UserHomeDir()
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
		if older(p.Version, p.LatestVersion) {
			p.Status = "update_available"
		}
	}
	return p
}
