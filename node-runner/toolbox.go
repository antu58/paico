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

func managedHome() string {
	if home := os.Getenv("PAICO_MANAGED_HOME"); filepath.IsAbs(home) {
		return home
	}
	home, _ := os.UserHomeDir()
	return home
}

func managedEnv(e engine) []string {
	env := localProcessEnv(safeEnv())
	if home := os.Getenv("PAICO_MANAGED_HOME"); filepath.IsAbs(home) {
		for _, key := range []string{"HOME", "USERPROFILE", "APPDATA", "LOCALAPPDATA"} {
			env = withEnv(env, key, home)
		}
	}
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

// Different desktop accounts have separate runner processes but share the
// toolbox. Keep the lock outside the package so uninstall cannot unlink it.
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

func (b *toolbox) install(ctx context.Context, name string, progress downloadProgress) error {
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
	b.latest[name], b.checked[name] = d.version, time.Now()
	return nil
}

func managedCommand(ctx context.Context, e engine, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 6*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, e.Executable, e.commandArgs(args)...)
	cmd.Env = managedEnv(e)
	cmd.Dir = managedHome()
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
		if older(p.Version, p.LatestVersion) {
			p.Status = "update_available"
		}
	}
	return p
}
