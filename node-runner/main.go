package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
	"github.com/gorilla/websocket"
)

type engine struct {
	managed    string
	script     string
	Executable string `json:"executable"`
	// Legacy locally configured ZCode arguments; dispatch never supplies flags.
	Args []string `json:"args,omitempty"`
}
type config struct {
	protocol.NodeVersion
	shared              *sharedTenant
	folders             *workingFolders
	turnDir             string
	workerID            string
	routerBase          string
	discovery           *agentDiscovery
	toolbox             *toolbox
	agyModels           *agyModelsCache
	Server              string            `json:"server"`
	UserID              string            `json:"user_id"`
	NodeID              string            `json:"node_id"`
	Name                string            `json:"name"`
	StateDir            string            `json:"state_dir"`
	AllowedRepos        []string          `json:"allowed_repos"`
	Engines             map[string]engine `json:"engines"`
	DeviceType          string            `json:"device_type,omitempty"`
	ReceivedDir         string            `json:"received_dir,omitempty"`
	VNCAddr             string            `json:"vnc_addr,omitempty"`
	EnableRemoteDesktop bool              `json:"enable_remote_desktop,omitempty"`
	DisableTerminal     bool              `json:"disable_terminal,omitempty"`
}

var validID = regexp.MustCompile("^[a-f0-9]{32}$")
var validHash = regexp.MustCompile("^[a-f0-9]{64}$")
var nodeID = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

const maxSkill = 1 << 20

func hash(b []byte) string { d := sha256.Sum256(b); return hex.EncodeToString(d[:]) }
func parseConfig(path string) (config, error) {
	var c config
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	if err = d.Decode(&c); err != nil {
		return c, err
	}
	u, err := url.Parse(c.Server)
	if err != nil || u == nil || u.Host == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" || u.Path != "" {
		return c, errors.New("server must be an HTTP(S) origin")
	}
	if u.Scheme != "https" && !(u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1")) {
		return c, errors.New("remote server must use HTTPS")
	}
	if !validID.MatchString(c.UserID) || !nodeID.MatchString(c.NodeID) || c.NodeID == "cloud" || len(c.Engines) > len(externalEngines) {
		return c, errors.New("invalid user, node or engines")
	}
	if !filepath.IsAbs(c.StateDir) || filepath.Clean(c.StateDir) != c.StateDir {
		return c, errors.New("absolute state_dir required")
	}
	if err = os.MkdirAll(c.StateDir, 0700); err != nil {
		return c, err
	}
	c.StateDir, err = filepath.EvalSymlinks(c.StateDir)
	if err != nil {
		return c, err
	}
	// Legacy allowed_repos whitelist is retired; tolerate it in old config files
	// without blocking startup on stale or unmounted entries.
	c.AllowedRepos = nil
	data := c.StateDir
	if c.DeviceType == "desktop" && filepath.Base(filepath.Dir(data)) == "node-state" {
		data = filepath.Dir(filepath.Dir(data))
	}
	c.toolbox = newToolbox(data)
	for name, e := range c.Engines {
		if !slices.Contains(externalEngines, name) {
			return c, fmt.Errorf("unsupported engine %s", name)
		}
		if e.Executable == "" {
			e.Executable = name
		}
		if c.DeviceType == "desktop" || protocol.ManagedCLI(name) {
			delete(c.Engines, name)
			continue
		}
		if resolved, available := resolveEngine(c.Engines, name); available {
			e.Executable = resolved.Executable
		}
		if isolatedCLI(name) && len(e.Args) > 0 {
			return c, fmt.Errorf("%s has built-in safe adapter; custom args not accepted", name)
		}
		c.Engines[name] = e
	}
	if err = deviceConfig(&c); err != nil {
		return c, err
	}
	err = c.loadFolders()
	return c, err
}
func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".."))
}
func protectedTaskPath(path string) bool {
	normalized := strings.ToLower(filepath.ToSlash(path))
	parts := strings.Split(normalized, "/")
	for _, part := range parts {
		switch strings.TrimRight(part, " .") {
		case ".git", ".ssh", ".aws", ".gnupg", ".azure", ".kube", ".docker", ".cargo", ".gem", ".config", ".pi", ".codex", ".claude", ".gemini", ".antigravity", ".password-store":
			return true
		}
	}
	normalized = "/" + strings.Join(parts, "/") + "/"
	for _, protected := range []string{"/.config/gh/", "/.config/gcloud/", "/library/keychains/", "/.local/share/keyrings/"} {
		if strings.Contains(normalized, protected) {
			return true
		}
	}
	return false
}
func unsafeRepo(c config, path string) bool {
	return filepath.Dir(path) == path || inside(path, c.StateDir) || inside(c.StateDir, path) ||
		c.toolbox != nil && (inside(path, c.toolbox.root) || inside(c.toolbox.root, path)) || protectedTaskPath(path)
}

// A one-time, explicitly selected task directory still cannot be the
// filesystem root, protected credential directories, the node's state directory or an ancestor of its state.
func validateSafePath(stateDir, path string) (string, error) {
	c := config{StateDir: stateDir}
	if !filepath.IsAbs(path) || filepath.Clean(path) != path || unsafeRepo(c, path) {
		return "", errors.New("工作目录必须是安全的绝对路径")
	}
	realState, err := filepath.EvalSymlinks(stateDir)
	if err != nil {
		return "", err
	}
	c.StateDir = realState
	actual, err := filepath.EvalSymlinks(path)
	if err != nil {
		return "", err
	}
	if unsafeRepo(c, actual) {
		return "", errors.New("工作目录与设备运行状态目录必须分离")
	}
	info, err := os.Stat(actual)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("工作目录必须是文件夹")
	}
	return actual, nil
}

func expandUserHome(path string) string {
	path = strings.TrimSpace(path)
	if path == "~" || strings.HasPrefix(path, "~/") {
		if home, err := os.UserHomeDir(); err == nil && home != "" {
			if path == "~" {
				return home
			}
			return filepath.Join(home, path[2:])
		}
	}
	return path
}

// Remote path hints and decisions select an existing grant, never create one.
func resolveTaskDir(c config, _ string, j protocol.Job) (string, string, error) {
	target := taskTarget(j)
	if target == "" {
		if !validID.MatchString(j.ID) {
			return "", "", grantRequired
		}
		dir := emptyWorkspace(c, j.ID)
		if _, err := privateStatePath(c.StateDir, dir, true); err != nil {
			return "", "", err
		}
		if err := ensureRouterDirectory(dir); err != nil {
			return "", "", err
		}
		actual := existingProjectDir(dir)
		if actual == "" || actual != filepath.Join(canonicalProjectPath(c.StateDir), "empty-work", j.ID) {
			return "", "", grantRequired
		}
		return actual, "", nil
	}
	generation := c.grant(target)
	if generation == "" || filepath.Clean(target) != target {
		return "", target, grantRequired
	}
	actual, err := validateSafePath(c.StateDir, target)
	if os.IsNotExist(err) || errors.Is(err, os.ErrPermission) {
		return "", target, err
	}
	if err != nil || c.grant(actual) != generation {
		return "", target, grantRequired
	}
	return actual, target, nil
}

type cache struct {
	root, origin, token string
	tokens              *tokenSource
	mu                  sync.Mutex
	client              *http.Client
	active              map[string]int
	retired             map[string]bool
	workerPins          map[string][]protocol.Skill
}

func (c *cache) turnCache(dir string) *cache {
	return &cache{root: filepath.Join(dir, "skill-cache"), origin: c.origin, client: c.client, token: c.bearer()}
}
func (c *cache) bearer() string {
	if c.tokens != nil {
		return c.tokens.get()
	}
	return c.token
}
func (c *cache) mark(s protocol.Skill) {
	if c.active == nil {
		c.active = map[string]int{}
	}
	c.active[s.ID+"/"+strconv.Itoa(s.Version)]++
}
func (c *cache) release(s protocol.Skill) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key := s.ID + "/" + strconv.Itoa(s.Version)
	c.active[key]--
	if c.active[key] <= 0 {
		delete(c.active, key)
		if c.retired[s.ID] || c.retired[key] {
			c.removeVersion(s.ID, s.Version)
		}
	}
}
func (c *cache) safePath(path string) bool {
	actual, err := filepath.EvalSymlinks(path)
	return err == nil && actual == path && inside(c.root, actual)
}

// Delete only a known version's SKILL.md and empty version directory;
// do not recursively remove arbitrary files or follow symlinks.
func (c *cache) removeVersion(id string, version int) {
	dir := filepath.Join(c.root, id, strconv.Itoa(version))
	if !c.safePath(dir) {
		return
	}
	file := filepath.Join(dir, "SKILL.md")
	info, err := os.Lstat(file)
	if err != nil || !info.Mode().IsRegular() {
		return
	}
	if os.Chmod(dir, 0700) != nil {
		return
	}
	// References are deleted only from an immutable manifest, and only if
	// the corresponding file is still a regular hash-verified cache file.
	manifestPath := filepath.Join(dir, ".skiff-references.json")
	if c.safePath(manifestPath) {
		if b, err := os.ReadFile(manifestPath); err == nil && len(b) <= 128<<10 {
			var refs []protocol.SkillReference
			if json.Unmarshal(b, &refs) == nil && validReferences(refs) {
				for _, ref := range refs {
					p := filepath.Join(dir, filepath.FromSlash(ref.Path))
					if !c.safePath(p) {
						continue
					}
					info, err := os.Lstat(p)
					if err != nil || !info.Mode().IsRegular() || info.Size() != ref.Size {
						continue
					}
					if b, err := os.ReadFile(p); err == nil && int64(len(b)) == ref.Size && hash(b) == ref.Hash {
						for d := filepath.Dir(p); d != dir; d = filepath.Dir(d) {
							_ = os.Chmod(d, 0700)
						}
						_ = os.Remove(p)
						for d := filepath.Dir(p); d != dir; d = filepath.Dir(d) {
							_ = os.Remove(d)
						}
					}
				}
				_ = os.Remove(manifestPath)
			}
		}
	}
	if os.Remove(file) != nil {
		_ = os.Chmod(dir, 0500)
		return
	}
	if os.Remove(dir) != nil {
		_ = os.Chmod(dir, 0500)
	}
}

func validReferences(refs []protocol.SkillReference) bool {
	if len(refs) > 128 {
		return false
	}
	var total int64
	seen := map[string]bool{}
	for _, ref := range refs {
		path := strings.ToLower(ref.Path)
		if !protocol.ValidSkillReferencePath(ref.Path) || !validHash.MatchString(ref.Hash) || ref.Size < 0 || ref.Size > maxSkill || seen[path] {
			return false
		}
		for old := range seen {
			if strings.HasPrefix(path, old+"/") || strings.HasPrefix(old, path+"/") {
				return false
			}
		}
		seen[path] = true
		total += ref.Size
		if total > 12<<20 {
			return false
		}
	}
	return true
}
func (c *cache) download(ctx context.Context, path, expected string, size int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, "GET", path, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.bearer())
	resp, err := c.client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("skill download HTTP %d", resp.StatusCode)
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxSkill+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxSkill || hash(b) != expected || resp.Header.Get("X-Content-SHA256") != expected || (size >= 0 && int64(len(b)) != size) {
		return nil, errors.New("downloaded skill hash mismatch")
	}
	return b, nil
}
func (c *cache) retire(id string, version int) {
	if !validID.MatchString(id) || version < 0 {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.retired == nil {
		c.retired = map[string]bool{}
	}
	if version > 0 {
		key := id + "/" + strconv.Itoa(version)
		c.retired[key] = true
		c.saveRetiredSkills()
		if c.active[key] == 0 {
			c.removeVersion(id, version)
		}
		return
	}
	c.retired[id] = true
	c.saveRetiredSkills()
	dir := filepath.Join(c.root, id)
	if !c.safePath(dir) {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, entry := range entries {
		v, e := strconv.Atoi(entry.Name())
		if e == nil && v > 0 && c.active[id+"/"+entry.Name()] == 0 {
			c.removeVersion(id, v)
		}
	}
}

func (c *cache) get(ctx context.Context, job protocol.Job, skill protocol.Skill) (string, bool, error) {
	if !validID.MatchString(skill.ID) || !validHash.MatchString(skill.Hash) || skill.Version < 1 || !validID.MatchString(job.ID) || !validID.MatchString(job.UserID) || !validReferences(skill.References) {
		return "", false, errors.New("invalid skill reference")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	// The cache is globally keyed by skill/version, content remains immutable.
	dir := filepath.Join(c.root, skill.ID, strconv.Itoa(skill.Version))
	file := filepath.Join(dir, "SKILL.md")
	if info, err := os.Lstat(file); err == nil {
		if !c.safePath(dir) || !info.Mode().IsRegular() || info.Mode().Perm()&0222 != 0 {
			return "", false, errors.New("cache path is not read-only regular file")
		}
		b, err := os.ReadFile(file)
		if err != nil {
			return "", false, err
		}
		if hash(b) != skill.Hash {
			return "", false, errors.New("cached skill hash mismatch")
		}
		for _, ref := range skill.References {
			p := filepath.Join(dir, filepath.FromSlash(ref.Path))
			info, err := os.Lstat(p)
			if err != nil || !c.safePath(p) || !info.Mode().IsRegular() || info.Mode().Perm()&0222 != 0 || info.Size() != ref.Size {
				return "", false, errors.New("invalid cached skill reference")
			}
			b, err := os.ReadFile(p)
			if err != nil || hash(b) != ref.Hash {
				return "", false, errors.New("cached skill reference hash mismatch")
			}
		}
		c.mark(skill)
		return file, true, nil
	} else if !os.IsNotExist(err) {
		return "", false, err
	}
	path := fmt.Sprintf("%s/api/v1/workers/%s/skills/%s/%d", c.origin, job.ID, skill.ID, skill.Version)
	b, err := c.download(ctx, path, skill.Hash, -1)
	if err != nil {
		return "", false, err
	}
	if err = os.MkdirAll(filepath.Dir(dir), 0700); err != nil {
		return "", false, err
	}
	if !c.safePath(filepath.Dir(dir)) {
		return "", false, errors.New("unsafe cache directory")
	}
	temp, err := os.MkdirTemp(filepath.Dir(dir), ".skill-")
	if err != nil {
		return "", false, err
	}
	defer func() {
		_ = filepath.WalkDir(temp, func(p string, d os.DirEntry, e error) error {
			if e == nil && d.IsDir() {
				_ = os.Chmod(p, 0700)
			}
			return nil
		})
		_ = os.RemoveAll(temp)
	}()
	if err = os.WriteFile(filepath.Join(temp, "SKILL.md"), b, 0400); err != nil {
		return "", false, err
	}
	for _, ref := range skill.References {
		b, err := c.download(ctx, path+"?file="+url.QueryEscape(ref.Path), ref.Hash, ref.Size)
		if err != nil {
			return "", false, err
		}
		p := filepath.Join(temp, filepath.FromSlash(ref.Path))
		if err = os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			return "", false, err
		}
		if err = os.WriteFile(p, b, 0400); err != nil {
			return "", false, err
		}
	}
	if len(skill.References) > 0 {
		b, err := json.Marshal(skill.References)
		if err != nil {
			return "", false, err
		}
		if err = os.WriteFile(filepath.Join(temp, ".skiff-references.json"), b, 0400); err != nil {
			return "", false, err
		}
		if err = filepath.WalkDir(temp, func(p string, d os.DirEntry, e error) error {
			if e != nil {
				return e
			}
			if d.IsDir() && p != temp {
				return os.Chmod(p, 0500)
			}
			return nil
		}); err != nil {
			return "", false, err
		}
	}
	if err = os.Chmod(temp, 0500); err != nil {
		return "", false, err
	}
	if err = os.Rename(temp, dir); err != nil {
		return "", false, err
	}
	c.mark(skill)
	return file, false, nil
}
func safeEnv() []string {
	keys := []string{"PATH", "HOME", "USER", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "SystemRoot", "COMSPEC", "PATHEXT", "APPDATA", "LOCALAPPDATA", "TMPDIR", "TMP", "TEMP", "LANG", "LC_ALL", "TERM", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GOOGLE_API_KEY", "GEMINI_API_KEY", "OPENROUTER_API_KEY", "DEEPSEEK_API_KEY", "DASHSCOPE_API_KEY", "GROQ_API_KEY", "MISTRAL_API_KEY", "ZCODE_API_KEY"}
	env := processProxyEnv()
	for _, k := range keys {
		if v, ok := os.LookupEnv(k); ok {
			env = append(env, k+"="+v)
		}
	}
	return env
}

func arguments(j protocol.Job, e engine, skills []string, discovery ...modelDiscovery) []string {
	return executionArguments(j, e, skills, nil, discovery...)
}

func cloudSkillBinding(index int) string { return "SKIFF_TASK_SKILL_" + strconv.Itoa(index+1) }

func codexArguments(j protocol.Job, prompt string, policy ...string) []string {
	args := []string{"exec"}
	// --sandbox belongs to exec, not the resume subcommand.
	if len(policy) >= 2 && policy[0] == "--sandbox" {
		args = append(args, policy[:2]...)
		policy = policy[2:]
	}
	if j.SessionRef != "" {
		args = append(args, "resume", j.SessionRef)
	}
	args = append(args, "--skip-git-repo-check", "--json")
	args = append(args, policy...)
	if j.Model != "" {
		args = append(args, "-m", j.Model)
	}
	if effort := codexThinking(j.Thinking); effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+strconv.Quote(effort))
	}
	return append(args, "--", prompt)
}

func executionArguments(j protocol.Job, e engine, skills []string, paths *cloudPathBoundary, discovery ...modelDiscovery) []string {
	preamble := ""
	for i, f := range skills {
		s := j.Skills[i]
		if paths == nil {
			preamble += fmt.Sprintf("Skill %s@%d (%s): %s; reference: %s\n", s.ID, s.Version, s.Name, s.Description, f)
		} else {
			binding := "$" + cloudSkillBinding(i)
			reference := fmt.Sprintf("Skill file: %q. References relative to its directory.", binding)
			preamble += fmt.Sprintf("Skill %s@%d (%s): %s; %s\n", s.ID, s.Version, paths.clean(s.Name), paths.clean(s.Description), reference)
		}
	}
	prompt := preamble + "\nTask:\n" + j.Task
	var args []string
	switch j.Engine {
	case "pi":
		return []string{"/opt/pi/pi-worker.mjs", prompt}
	case "codex":
		return codexArguments(j, prompt, "--sandbox", "workspace-write", "-c", "sandbox_workspace_write.writable_roots=[]", "-c", "project_root_markers=[]")
	case "claude":
		args = []string{"--print", "--output-format", "stream-json", "--verbose", "--permission-mode", "default"}
		if paths == nil {
			args = append(args, "--settings", `{"sandbox":{"enabled":true,"allowUnsandboxedCommands":false,"excludedCommands":[]},"permissions":{"additionalDirectories":[]}}`)
		}
		if j.SessionRef != "" {
			args = append(args, "--resume", j.SessionRef)
		}
		if j.Model != "" {
			args = append(args, "--model", j.Model)
		}
		if j.Thinking != "" {
			args = append(args, "--effort", j.Thinking)
		}
	case "gemini":
		args = []string{"--output-format", "stream-json"}
		if paths == nil && runtime.GOOS == "darwin" {
			args = append(args, "--sandbox")
		}
		if j.SessionRef != "" {
			args = append(args, "--resume", j.SessionRef)
		}
		if j.Model != "" {
			args = append(args, "--model", j.Model)
		}
		return append(args, "--prompt="+prompt)
	case "agy":
		args = []string{"--output-format", "stream-json"}
		if paths == nil {
			args = append(args, "--sandbox")
		}
		if j.SessionRef != "" {
			args = append(args, "--resume", j.SessionRef)
		}
		var d modelDiscovery
		if len(discovery) > 0 {
			d = discovery[0]
		}
		model, effort := agyModelArguments(j.Model, j.Thinking, d)
		if model != "" {
			args = append(args, "--model", model)
		}
		if effort != "" {
			args = append(args, "--effort", effort)
		}
		// Unlike the other CLIs, --print takes the prompt as its value.
		// Attach it so a subsequent flag can never be consumed as the prompt.
		return append(args, "--print="+prompt)
	case "copilot", "cursor", "kimi":
		switch j.Engine {
		case "copilot":
			args = []string{"--output-format", "json", "--allow-tool", "skiff"}
			if paths != nil {
				args = append(args, "--allow-all-tools")
			}
		case "cursor":
			args = []string{"--output-format", "stream-json"}
			if paths != nil {
				args = append(args, "--approve-mcps", "--trust", "--force")
			}
		case "kimi":
			args = []string{"--print", "--output-format", "stream-json", "--session", progressFirst(j.SessionRef, j.ID)}
		}
		if j.SessionRef != "" && j.Engine != "kimi" {
			args = append(args, "--resume", j.SessionRef)
		}
		if j.Model != "" && !(j.Engine == "kimi" && j.Model == "default") {
			args = append(args, "--model", j.Model)
		}
		return append(args, "-p", prompt)
	case "zcode":
		args = append([]string{}, e.Args...)
		if len(args) == 0 {
			args = []string{"--print"}
		}
		if j.Model != "" {
			args = append(args, "--model", j.Model)
		}
		if j.Thinking != "" {
			args = append(args, "--thinking", j.Thinking)
		}
	}
	return append(args, "--", prompt)
}

type connection struct {
	generation         string
	secretKey          *ecdh.PrivateKey
	liveProgress       liveProgressStore
	discovery          *agentDiscovery
	progress           bool
	workerUsage        bool
	ws                 *websocket.Conn
	mu                 sync.Mutex
	activeWorkers      map[string]bool
	canceledWorkers    map[string]bool
	unsentWorkerFrames map[string]protocol.Message
}

func (c *connection) sendLocked(m protocol.Message) error {
	_ = c.ws.SetWriteDeadline(time.Now().Add(10 * time.Second))
	return c.ws.WriteJSON(m)
}
func (c *connection) send(m protocol.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.sendLocked(m)
}

// Serialize lifecycle messages with the active-set snapshot. A heartbeat cannot
// overtake a start or terminal result on this connection.
func (c *connection) startWorker(id string) error {
	return c.startWorkerCommand(id, "", "")
}
func (c *connection) startWorkerCommand(id, commandID, decisionID string) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.canceledWorkers[id] {
		return context.Canceled
	}
	if err := c.sendLocked(protocol.Message{Type: protocol.WorkerRunning, WorkerID: id, CommandID: commandID, DecisionID: decisionID}); err != nil {
		_ = c.ws.Close()
		return err
	}
	if c.activeWorkers == nil {
		c.activeWorkers = make(map[string]bool)
	}
	c.activeWorkers[id] = true
	return nil
}
func (c *connection) finishWorker(id, status, summary string) {
	c.finishWorkerReport(id, status, summary, nil, nil)
}

func (c *connection) finishWorkerReport(id, status, summary string, report *reportSpool, failure *protocol.WorkerFailure) {
	// Release the write lock between chunks so heartbeats, cancellation and
	// unrelated executions are never queued behind a large attachment.
	var offset int64
	digest := sha256.New()
	if report != nil && status != "canceled" && report.err == nil {
		reader := bufio.NewReaderSize(report.section(0, report.size), protocol.MaxReportChunkBytes+1)
		for offset < report.size {
			buf, err := reader.Peek(int(min(report.size-offset, protocol.MaxReportChunkBytes+1)))
			if err != nil {
				report.err = err
				break
			}
			end := min(len(buf), protocol.MaxReportChunkBytes)
			for end < len(buf) && !utf8.RuneStart(buf[end]) {
				end--
			}
			c.mu.Lock()
			if c.canceledWorkers[id] {
				c.mu.Unlock()
				break
			}
			err = c.sendLocked(protocol.Message{Type: protocol.WorkerReportChunk, WorkerID: id, ReportBytes: report.size, ReportOffset: offset, ReportChunk: string(buf[:end])})
			c.mu.Unlock()
			if err != nil {
				_ = c.ws.Close()
				report.err = err
				break
			}
			digest.Write(buf[:end])
			reader.Discard(end)
			offset += int64(end)
		}
	}
	c.liveProgress.remove(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.canceledWorkers[id] {
		status = "canceled"
	}
	if status == "canceled" {
		failure = protocol.ExecutionFailure("execution_canceled", 0, false)
		summary = failure.Reason
	} else if status == "failed" && failure == nil {
		failure = protocol.LegacyFailure(summary, false)
	}
	frame := protocol.Message{Type: protocol.WorkerResult, WorkerID: id, Status: status, Log: summary, Failure: failure}
	if status != "canceled" && report != nil {
		frame.ReportBytes = offset
		frame.ReportDigest = hex.EncodeToString(digest.Sum(nil))
		frame.ReportUnavailable = report.err != nil || offset != report.size
	}
	if err := c.sendLocked(frame); err != nil {
		if c.unsentWorkerFrames == nil {
			c.unsentWorkerFrames = map[string]protocol.Message{}
		}
		c.unsentWorkerFrames[id] = frame
		_ = c.ws.Close()
	}
	delete(c.activeWorkers, id)
}
func (c *connection) questionWorker(id string, q *protocol.WorkerQuestionPayload) {
	c.liveProgress.phase(id, "waiting_user", q.Title+": "+q.Summary)
	c.mu.Lock()
	defer c.mu.Unlock()
	frame := protocol.Message{Type: protocol.WorkerQuestion, WorkerID: id, Question: q, SessionRef: q.SessionRef}
	if err := c.sendLocked(frame); err != nil {
		if c.unsentWorkerFrames == nil {
			c.unsentWorkerFrames = map[string]protocol.Message{}
		}
		c.unsentWorkerFrames[id] = frame
		_ = c.ws.Close()
	}
}
func (c *connection) heartbeat(m protocol.Message) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.discovery != nil {
		c.discovery.applyLatest(&m)
	}
	ids := make([]string, 0, len(c.activeWorkers))
	for id := range c.activeWorkers {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	m.Type = "heartbeat"
	m.ActiveWorkerIDs = &ids
	return c.sendLocked(m)
}
func taskDirectoryContext(c config, routerDir, approved, projectDir string) string {
	if c.shared != nil {
		return ""
	}
	if approved == routerDir {
		return ""
	}
	if projectDir != approved {
		return fmt.Sprintf("\nProject root: %s. Task directory: %s.", projectDir, approved)
	}
	return fmt.Sprintf("\nAuthorized task directory: %s.", approved)
}

const (
	retryWithCredentials = "请确认执行条件后重新提交，凭据不会保留"
	failureModelQuestion = "model_question"
	failurePermission    = "permission_diagnostic"
	failureApproval      = "engine_approval"
	failurePreflight     = "preflight"
)

func workerFailureClass(ctx context.Context, reason string) string {
	switch {
	case ctx.Err() != nil:
		return "canceled_or_timeout"
	case reason == approvalFailure:
		return failureApproval
	case reason == errStorageExceeded.Error():
		return "quota_exceeded"
	case reason == errCloudBusy.Error():
		return "storage_busy"
	case reason == errCloudUnavailable.Error():
		return "storage_unavailable"
	default:
		return "execution_failed"
	}
}

func runJob(ctx context.Context, c config, cache *cache, conn *connection, j protocol.Job) (question *protocol.WorkerQuestionPayload) {
	conn.liveProgress.enqueue(j.ID, j.Engine, 1)
	defer conn.liveProgress.remove(j.ID)
	return runJobStarted(ctx, c, cache, conn, j, false, nil)
}
func runJobStarted(ctx context.Context, c config, cache *cache, conn *connection, j protocol.Job, alreadyStarted bool, sealed *protocol.SecretBox) (question *protocol.WorkerQuestionPayload) {
	if j.UserID != c.UserID || j.NodeID != c.NodeID || !validID.MatchString(j.ID) {
		return
	}
	conn.liveProgress.phase(j.ID, "skills", "正在准备任务和技能")
	started := time.Now()
	terminal := false
	defer func() {
		if c.shared != nil && terminal {
			_ = os.RemoveAll(sharedStateDir(c, j.ID))
			if err := c.shared.report(context.Background(), c, cache.bearer()); err != nil {
				log.Printf("event=worker_storage class=report_failed worker_id=%s elapsed_ms=%d attempt=1", j.ID, time.Since(started).Milliseconds())
			}
		}
		if terminal {
			cleanupWorkerSessions(c, j.ID)
			cache.releaseWorkerSkills(j.ID)
		}
	}()
	var approved string
	var report *reportSpool
	var failure *protocol.WorkerFailure
	var workspace sharedWorkspace
	paths := newCloudPathBoundary(c, workspace)
	finish := func(status, reason string) bool {
		terminal = true
		// Revoking a grant stops the process, but is not a user cancellation.
		if context.Cause(ctx) == grantRequired {
			status, reason, report, failure = "failed", protocol.GrantRequired, nil, nil
		}
		conn.finishWorkerReport(j.ID, status, protocol.BoundWorkerSummary(reason), report, failure)
		return status == "succeeded"
	}
	failAs := func(category, reason string) {
		log.Printf("event=worker_failure class=%s worker_id=%s elapsed_ms=%d attempt=1", category, j.ID, time.Since(started).Milliseconds())
		if ctx.Err() == context.DeadlineExceeded {
			failure = protocol.ExecutionFailure("execution_timeout", 0, false)
			reason = failure.Reason
		} else if ctx.Err() == context.Canceled && (failure == nil || failure.Code != "agent_auth_expired") {
			finish("canceled", "")
			return
		}
		finish("failed", paths.clean(reason))
	}
	fail := func(reason string) { failAs(workerFailureClass(ctx, reason), reason) }
	failCode := func(code string, exit int) {
		failure = protocol.ExecutionFailure(code, exit, false)
		fail(failure.Reason)
	}
	// A resumed native conversation could replay tool history without the
	// one-shot matcher. Never publish or resume a credential-bearing session.
	var box *userContainer
	if c.shared != nil {
		box = c.shared.box
		if box != nil {
			if err := box.begin(c); err != nil {
				fail("云电脑运行环境不可用")
				return
			}
			defer box.end()
		}
		// Preflight is advisory. The CLI only sees private copies; admit the
		// measured changes under the writer lease immediately before publish.
		incoming := int64(len(j.Task) + len(routerMemory))
		for _, s := range j.Skills {
			for _, ref := range s.References {
				incoming += ref.Size
			}
		}
		if err := c.shared.check(ctx, c, cache.bearer(), incoming); err != nil {
			fail(storageReason(err))
			return
		}
		if err := c.stageWorker(j.ID); err != nil {
			fail("任务暂存目录不可用")
			return
		}
		defer removeTurn(c.turnDir)
		// Downloads and pins are private to this turn, not unadmitted writes
		// to the account's persistent skill cache.
		cache = cache.turnCache(c.turnDir)
	}
	var e engine
	var ok bool
	if c.toolbox != nil && protocol.ManagedCLI(j.Engine) {
		var release func()
		e, release, ok = c.toolbox.acquire(j.Engine)
		if ok {
			defer release()
		}
	} else if j.Engine == "pi" {
		e = engine{Executable: "/usr/local/bin/node"}
		ok = box != nil && box.manager.piWorker && strings.HasPrefix(j.AuthKind, "pi:")
	} else {
		e, ok = resolveExecutionEngine(c, j.Engine)
	}
	if !ok {
		code := "agent_not_installed"
		if c.shared != nil {
			code = "cloud_provider_unavailable"
		} else if c.toolbox != nil && protocol.ManagedCLI(j.Engine) && c.toolbox.probe(ctx, j.Engine, true, nil).Found {
			code = "agent_unhealthy"
		} else if path := c.Engines[j.Engine].Executable; path != "" {
			if _, err := os.Stat(path); err == nil {
				code = "agent_start_failed"
			}
		}
		failCode(code, 0)
		return
	}
	routerDir, rules, err := routerContextFor(c, sealed != nil)
	if err != nil {
		fail("task memory preparation failed")
		return
	}
	if len(j.Skills) > 50 {
		fail("too many skills")
		return
	}
	if (j.Thinking != "" && !validThinking(j.Thinking)) || !validModelArg(j.Model) {
		fail("invalid model or thinking configuration")
		return
	}
	if !alreadyStarted {
		if err := conn.startWorker(j.ID); err != nil {
			return
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if conn.progress {
		_ = conn.send(protocol.Message{Type: "worker_progress", WorkerID: j.ID, Status: "skills"})
	}
	files, err := cache.holdWorkerSkills(ctx, j)
	if err != nil {
		fail("skill retrieval or integrity verification failed")
		return
	}
	resume := len(j.ResumeHistory) > 0
	sessionEngine := isolatedCLI(j.Engine) || j.Engine == "gemini" || j.Engine == "codex" || j.Engine == "claude" || j.Engine == "agy"
	var saved workerSession
	var refErr error
	if resume {
		saved, refErr = readWorkerSession(c, j.ID, j.Engine)
	}
	firstLaunch := resume && refErr == nil && saved.firstLaunch(j.SessionRef)
	var target string
	if c.shared != nil {
		workspace, err = prepareSharedWorkspace(ctx, c, j.ID)
		paths = newCloudPathBoundary(c, workspace, e.Executable)
		approved = workspace.work
		if err == nil && box == nil {
			defer os.RemoveAll(approved)
		}
	} else {
		approved, target, err = resolveTaskDir(c, routerDir, j)
	}
	if err != nil {
		// A tenant cannot select or authorize a different host directory.
		// Cloud workspace setup failures are terminal, not local setup cards.
		if c.shared != nil {
			failCode("invalid_directory", 0)
			return
		}
		if errors.Is(err, grantRequired) {
			fail(protocol.GrantRequired)
			return
		}
		if errors.Is(err, os.ErrPermission) || os.IsNotExist(err) {
			if sealed != nil {
				failAs(failurePreflight, retryWithCredentials)
				return
			}
			// An invalid directory on a later decision cannot manufacture
			// a new pre-launch marker after a real session record was lost.
			if sessionEngine && resume && (refErr != nil || saved.Engine == "" || saved.PreLaunch && !firstLaunch) {
				fail(unrecoverableSession)
				return
			}
			if err := savePreLaunchSession(c, j.ID, j.Engine); err != nil {
				fail("task session persistence failed")
				return
			}
		}
		if errors.Is(err, os.ErrPermission) {
			return permissionQuestion("permission denied", target)
		}
		if os.IsNotExist(err) {
			return directoryDecision(target)
		}
		failCode("invalid_directory", 0)
		return
	}
	agentEnv := safeEnv()
	if c.toolbox != nil && protocol.ManagedCLI(j.Engine) {
		agentEnv = managedEnv(e)
	}
	var home string
	if c.shared != nil {
		if j.Engine == "pi" {
			home = filepath.Join(c.StateDir, "home")
			err = ensureRouterDirectory(home)
		} else if j.AuthKind == "cli_login" {
			home, err = prepareUserHome(c, j)
		} else {
			home, err = prepareSharedHome(c, j.Engine)
		}
		if err != nil {
			fail("task login preparation failed")
			return
		}
		if j.Engine == "agy" {
			defer removeProfile(c.StateDir, j.Engine)
		}
		agentEnv = withEnv(localProcessEnv(agentEnv), "HOME", home)
		agentEnv = withEnv(agentEnv, "TMPDIR", home)
	}
	if isolatedCLI(j.Engine) {
		if c.shared == nil {
			home, err = localAccountHome(c, j.ID, j.Engine)
			defer removeProfile(workerSessionDir(c, j.ID), j.Engine)
			if err != nil {
				fail("task login preparation failed")
				return
			}
			agentEnv = withCLIKeys(withEnv(localProcessEnv(agentEnv), "HOME", home), j.Engine)
			agentEnv = withEnv(agentEnv, "USERPROFILE", home)
		}
		if err = installWorkerMCP(home, j.Engine, box != nil, c.shared != nil, sealed != nil); err != nil {
			fail("task MCP preparation failed")
			return
		}
	}
	paths = newCloudPathBoundary(c, workspace, home, e.Executable)
	if c.shared != nil {
		for i, file := range files {
			agentEnv = withEnv(agentEnv, cloudSkillBinding(i), file)
		}
	}
	promptJob := j
	promptJob.Task = rules + "\n" + paths.clean(j.Task) + decisionContext(paths.cleanDecisionHistory(j.ResumeHistory))
	// Resume only from the runner-owned record for this worker, never an
	// arbitrary remote-supplied CLI argument.
	promptJob.SessionRef = ""
	if sessionEngine && resume && !firstLaunch {
		// Resume only by the exact runner-owned ID. Never consult a private
		// transcript and never fall back to launching the job again.
		promptJob.SessionRef = saved.Ref
		if refErr != nil || !sessionIDPattern.MatchString(saved.Ref) || j.SessionRef != "" && j.SessionRef != saved.Ref {
			fail(unrecoverableSession)
			return
		}
	}
	if c.shared == nil && target == "" {
		routerDir = approved
	}
	project := resolveNativeProject(c, routerDir, approved, j.Engine)
	binding := ""
	if c.shared == nil {
		binding = "empty"
		if target == "" {
			project.agyNew = j.Engine == "agy"
		} else {
			generation := c.grant(approved)
			if generation == "" || c.grant(project.dir) != generation {
				fail(grantRequired.Error())
				return
			}
			// Agy may register the initially new project between turns. Resume
			// by conversation, not by a newly discovered project identifier.
			if project.agyProjectID != "" && saved.Binding == (nativeProject{dir: project.dir}).binding(generation) {
				project.agyProjectID = ""
			}
			binding = project.binding(generation)
		}
		if promptJob.SessionRef != "" && saved.Binding != binding && !(saved.Binding == "empty" && j.Engine == "codex") {
			fail(grantRequired.Error())
			return
		}
		if j.Engine == "gemini" {
			// Never let --sandbox auto-select a container backend.
			backend := "false"
			if runtime.GOOS == "darwin" {
				backend = "sandbox-exec"
				agentEnv = withEnv(agentEnv, "SEATBELT_PROFILE", "permissive-open")
			}
			agentEnv = withEnv(agentEnv, "GEMINI_SANDBOX", backend)
		}
		if e.managed == "agy" {
			help, err := managedCommand(ctx, e, "--help")
			if err != nil || !strings.Contains(help, "--sandbox") || !strings.Contains(help, "--new-project") {
				fail("当前 Agy 不支持工作区沙箱，请更新后重试")
				return
			}
		}
	}
	promptJob.Task += taskDirectoryContext(c, routerDir, approved, project.dir)
	var d modelDiscovery
	if j.Engine == "agy" {
		if c.shared != nil && j.AuthKind == "cli_login" {
			d = parseAgyModels(readProbeFile(filepath.Join(home, ".paico-models.json")))
		} else {
			d = c.agyModels.executionDiscovery(e.Executable)
		}
	}
	var injection secretInjection
	if sealed != nil {
		injection.items, err = sealed.Open(conn.secretKey, j)
		if err != nil {
			fail("凭据传递失败")
			return
		}
		defer injection.close()
		notice, prepareErr := injection.prepare(box)
		if prepareErr != nil {
			fail("凭据准备失败")
			return
		}
		promptJob.Task += notice
	}
	args := executionArguments(promptJob, e, files, paths, d)
	if c.shared != nil && j.AuthKind == "cli_login" && j.Engine == "zcode" {
		if _, err := os.Stat(filepath.Join(home, ".zcode/v2/credentials.json")); err == nil {
			agentEnv = withEnv(agentEnv, "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE", filepath.Join(home, ".zcode/v2/selection.json"))
			args = []string{"--output-format", "stream-json", "--prompt=" + args[len(args)-1]}
		}
	}
	if j.Engine == "agy" {
		args = project.agyArguments(args, promptJob.SessionRef)
	}
	if box != nil && j.Engine == "agy" && promptJob.SessionRef != "" {
		args = slices.Insert(args, len(args)-1, "--add-dir", containerWork)
	}
	if firstLaunch {
		if err := consumePreLaunchSession(c, j.ID); err != nil {
			fail("task session persistence failed")
			return
		}
	}
	var material json.RawMessage
	if c.shared != nil {
		request := map[string]string{"auth_kind": j.AuthKind}
		if j.Engine == "pi" {
			request["model"], request["thinking"] = j.Model, j.Thinking
		}
		if err := hostCall(ctx, "POST", c.Server+"/internal/cloud-node/workers/"+j.ID+"/admit", cache.bearer(), request, &material); err != nil {
			fail("云电脑执行引擎未开放或不可用")
			return
		}
	}
	defer clear(material)
	if j.Engine == "agy" && c.shared == nil {
		home, _ = os.UserHomeDir()
		if _, err := readAgyProfile(home); err != nil {
			fail("Agy 登录资料无效")
			return
		}
	}
	result := newWorkerSummary(j.Engine, agentEnv, cache.bearer())
	defer result.closeReports()
	result.paths = paths
	result.injected = injection.matcher
	if home != "" {
		result.secrets = append(result.secrets, cliSecrets(home, j.Engine)...)
	}
	if isolatedCLI(j.Engine) || j.Engine == "agy" {
		result.profileHome = home
		if box != nil {
			result.profileHome = box.runtimePath("home")
		}
	}
	if j.Engine == "kimi" {
		result.sessionRef = progressFirst(promptJob.SessionRef, j.ID)
	}
	var cmd *exec.Cmd
	if box != nil {
		cmd, err = box.command(ctx, c, promptJob, e.Executable, args, files, agentEnv, injection.items...)
		if err != nil {
			fail("云电脑执行环境启动失败")
			return
		}
	} else {
		if c.shared != nil {
			for _, file := range injection.files {
				files = append(files, file.f.Name())
			}
			cmd = sharedCommand(ctx, c, e.Executable, args, files, approved)
		} else {
			cmd = exec.CommandContext(ctx, e.Executable, e.commandArgs(args)...)
			configureProcess(cmd)
		}
		cmd.Dir = project.dir
		cmd.Env = agentEnv
	}
	if j.Engine == "pi" {
		var snapshot struct{ Credential struct{ Key, Access string } }
		if json.Unmarshal(material, &snapshot) != nil || snapshot.Credential.Key == "" && snapshot.Credential.Access == "" {
			fail("云电脑执行账号不可用")
			return
		}
		result.secrets = append(result.secrets, snapshot.Credential.Key, snapshot.Credential.Access)
		cmd.Stdin = bytes.NewReader(material)
	}
	cmd.WaitDelay = 5 * time.Second
	result.live = &progressObserver{injected: injection.matcher, store: &conn.liveProgress, id: j.ID, redact: result.redactCredentials, paths: paths}
	if conn.progress {
		result.firstOutput = func() { _ = conn.send(protocol.Message{Type: "worker_progress", WorkerID: j.ID, Status: "output"}) }
	}
	diagnostic := &workerDiagnostic{}
	stdoutDiagnostic := &workerDiagnostic{}
	stderrProgress := &progressTextWriter{observer: &progressObserver{injected: injection.matcher, store: &conn.liveProgress, id: j.ID, redact: result.redactCredentials, paths: paths}}
	cmd.Stdout = io.MultiWriter(result, stdoutDiagnostic)
	cmd.Stderr = io.MultiWriter(&result.outcome, diagnostic, stderrProgress)
	if j.Engine == "pi" {
		cmd.Stderr = io.Discard
	} else if isolatedCLI(j.Engine) || c.shared != nil && j.AuthKind == "cli_login" {
		cmd.Stderr = &result.outcome
	}
	if conn.progress {
		_ = conn.send(protocol.Message{Type: "worker_progress", WorkerID: j.ID, Status: "launch"})
	}
	conn.liveProgress.phase(j.ID, "launch", "正在启动执行器")
	var authOut, authErr agyAuthWatch
	if j.Engine == "agy" {
		// box.command has already moved the staged HOME into the runtime mount.
		if c.shared != nil && j.AuthKind == "cli_login" && !sameAgyProfile(filepath.Join(cliHomesRoot(), protocol.ProviderPool, "agy"), result.profileHome) {
			fail("Agy 登录资料已变更")
			return
		}
		authOut.stop, authErr.stop = cancel, cancel
		cmd.Stdout = io.MultiWriter(&authOut, cmd.Stdout)
		cmd.Stderr = io.MultiWriter(&authErr, &result.outcome)
	}
	if box != nil {
		// Pre-launch rejection has no writer: let box.end clear the moved HOME.
		box.uncertain = true
	}
	// Keep a bounded prefix for first-cause classification even when private
	// adapters suppress all stderr from live progress and permission prompts.
	var stderr boundedProbeOutput
	cmd.Stderr = io.MultiWriter(cmd.Stderr, &stderr)
	if c.shared == nil && target == "" && existingProjectDir(project.dir) != approved {
		fail(grantRequired.Error())
		return
	}
	if c.shared == nil && target != "" {
		generation := c.grant(approved)
		if generation == "" || existingProjectDir(project.dir) != project.dir || existingProjectDir(target) != approved || project.binding(generation) != binding {
			fail(grantRequired.Error())
			return
		}
	}
	err, cleanupErr := injection.run(cmd, box, func() { conn.liveProgress.running(j.ID) })
	result.flush()
	if c.shared == nil && target != "" && project.binding(c.grant(approved)) != binding {
		fail(grantRequired.Error())
		return
	}
	if conn.workerUsage {
		if u := result.usage.snapshot(saved, len(j.ResumeHistory)); u != nil {
			_ = conn.send(protocol.Message{Type: "worker_usage", WorkerID: j.ID, Usage: u})
		}
	}
	if cleanupErr != nil {
		fail("凭据清理或输出处理失败")
		return
	}
	if authOut.detected || authErr.detected {
		failCode("agent_auth_expired", 0)
		return
	}
	if sealed != nil {
		result.live.finishDelta()
	}
	stderrProgress.flush()
	conn.liveProgress.phase(j.ID, "finishing", "正在整理执行结果")
	if box != nil {
		box.uncertain = box.drain() != nil
		if box.uncertain || ctx.Err() != nil || box.transfer(c, true) != nil {
			fail("云电脑任务已中断")
			return
		}
	}
	if c.shared != nil {
		if e := workspace.publish(ctx, c, cache.bearer()); e != nil {
			fail(storageReason(e))
			return
		}
		if box != nil {
			box.published = true
		}
	}
	sessionRef := result.sessionRef
	if promptJob.SessionRef != "" && (sessionRef != "" || j.Engine == "codex" || j.Engine == "claude") && sessionRef != promptJob.SessionRef {
		fail(unrecoverableSession)
		return
	}
	if sessionRef == "" {
		sessionRef = promptJob.SessionRef
	}
	if sealed == nil && sessionEngine && sessionRef != "" {
		if err := saveWorkerSession(c, j.ID, j.Engine, sessionRef, result.usage.baseline(), binding); err != nil {
			fail("task session persistence failed")
			return
		}
	}
	suspend := func(q *protocol.WorkerQuestionPayload, category string) *protocol.WorkerQuestionPayload {
		if sealed != nil {
			failAs(category, retryWithCredentials)
			return nil
		}
		if c.shared != nil {
			if box != nil || j.AuthKind == "cli_login" || isolatedCLI(j.Engine) || j.Engine == "agy" {
				if err := removeProfile(c.StateDir, j.Engine); err != nil {
					fail("task login cleanup failed")
					return nil
				}
			}
			if err := c.publishWorker(ctx, cache.bearer(), []workerChange{{c.StateDir, sharedStateDir(c, j.ID)}}); err != nil {
				fail(storageReason(err))
				return nil
			}
		}
		q.SessionRef = sessionRef
		return q
	}
	exit := result.exitCode
	var process *exec.ExitError
	if errors.As(err, &process) {
		exit = process.ExitCode()
	}
	if ctx.Err() == nil {
		if reason := result.outcome.failure(); reason != "" {
			fail(reason)
			return
		}
		if err != nil || result.failed || exit != 0 || result.summary == "" && result.question == nil {
			if err != nil && process == nil {
				failCode("agent_start_failed", 0)
				return
			}
			code := protocol.DiagnosticCode(result.redactCredentials(stderr.buf.String() + "\n" + result.failureDiagnostic))
			if exit != 0 && result.summary != "" {
				report = result.report
				if code == "" {
					code = "agent_exit_nonzero"
				}
				if protocol.WorkerSummaryFailure(result.summary) != "" && protocol.SafeFailureConclusion(result.summary) {
					failure = protocol.ExecutionFailure(code, exit, false)
					fail(fmt.Sprintf("Exit code: %d\n%s", exit, result.summary))
					return
				}
			}
			if code != "" {
				failCode(code, exit)
				return
			}
		}
		if result.summary != "" && protocol.WorkerSummaryFailure(result.summary) != "" {
			report = result.report
			if protocol.SafeFailureConclusion(result.summary) {
				fail(result.summary)
			} else {
				failCode("execution_failed", protocol.WorkerExitCode(result.summary))
			}
			return
		}
		if result.blockedReason != "" {
			fail(result.blockedReason)
			return
		}
		if q := result.question; q != nil {
			return suspend(q, failureModelQuestion)
		}
		diagnostics := result.permissionDiagnostic()
		if err != nil || result.failed {
			diagnostics += "\n" + string(diagnostic.text) + "\n" + result.failureDiagnostic + "\n" + string(stdoutDiagnostic.text)
		}
		fallback := approved
		if approved == routerDir {
			fallback = ""
		}
		if q := paths.permissionQuestion(result.redactCredentials(diagnostics), fallback); q != nil {
			if c.shared == nil && j.Engine == "codex" && approved == routerDir && c.grant(q.BlockedPath) != "" {
				dir := q.BlockedPath
				if info, e := os.Stat(dir); e != nil || !info.IsDir() {
					dir = filepath.Dir(dir)
				}
				if c.grant(dir) != "" {
					return suspend(directoryDecision(dir), failurePermission)
				}
			}
			return suspend(q, failurePermission)
		}
	}
	if exit != 0 {
		failure = protocol.ExecutionFailure("agent_exit_nonzero", exit, false)
		fail(fmt.Sprintf("agent exited unsuccessfully (code %d)", exit))
		return
	}
	if ctx.Err() != nil || err != nil || result.failed {
		failCode("execution_failed", 0)
		return
	}
	summary := strings.TrimSpace(result.summary)
	if summary == "" {
		fail("执行器未返回有效结果")
		return
	}
	report = result.report
	if finish("succeeded", summary) && c.shared == nil && target != "" {
		rememberApprovedPath(c.StateDir, project.dir, j.Engine)
	}
	return
}

type tokenSource struct {
	registered  atomic.Bool
	local       config
	updater     atomic.Pointer[connection]
	current     atomic.Value
	updates     chan struct{}
	maintenance *desktopCacheMaintenance
}

func newTokenSource(token string) *tokenSource {
	t := &tokenSource{updates: make(chan struct{}, 1)}
	t.current.Store(token)
	return t
}
func (t *tokenSource) get() string { return t.current.Load().(string) }
func (t *tokenSource) set(token string) {
	if token == "" || len(token) > 32768 || strings.ContainsAny(token, "\r\n\x00") {
		return
	}
	t.current.Store(token)
	select {
	case t.updates <- struct{}{}:
	default:
	}
}
func (t *tokenSource) read(r io.Reader) {
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		var update struct {
			Token        string         `json:"token"`
			UpdateStatus string         `json:"update_status"`
			ConnectionID string         `json:"connection_id"`
			RequestID    string         `json:"request_id"`
			CacheID      string         `json:"cache_id"`
			CacheAction  string         `json:"cache_action"`
			ToolboxID    string         `json:"toolbox_id"`
			Folders      *folderRequest `json:"folders"`
		}
		if json.Unmarshal(scanner.Bytes(), &update) == nil {
			t.set(update.Token)
			if validID.MatchString(update.ToolboxID) && t.local.toolbox != nil && t.registered.Load() {
				rows := t.local.toolboxStatus()
				data, _ := json.Marshal(rows)
				fmt.Println("SKIFF_TOOLBOX", update.ToolboxID, string(data))
			}
			if update.Folders != nil {
				t.handleFolders(*update.Folders)
			}
			if c := t.updater.Load(); c != nil && update.UpdateStatus != "" && c.generation == update.ConnectionID {
				_ = c.send(protocol.Message{Type: "update_status", Status: update.UpdateStatus, RequestID: update.RequestID})
			}
			if update.CacheID != "" {
				respondCacheMaintenance(t.maintenance, update.CacheID, update.CacheAction)
			}
		}
	}
}
func connect(ctx context.Context, c config, token string, samples *nodeTelemetry) error {
	return connectWithTokens(ctx, c, newTokenSource(token), samples)
}
func connectWithTokens(ctx context.Context, c config, tokens *tokenSource, samples *nodeTelemetry) error {
	if c.shared == nil {
		if _, err := ensureRouterBotDir(c.StateDir); err != nil {
			return err
		}
	}
	// Register immediately with purely local metadata. Optional CLI queries
	// are deferred until the server acknowledges the connection.
	c.discovery = &agentDiscovery{box: c.toolbox}
	c.agyModels = &samples.agyModels
	registration := samples.nodeSnapshot(ctx, c, true)
	c.projectFolders(&registration)
	osVersion := cachedOSVersion()
	registration.OSVersion = osVersion
	u, _ := url.Parse(c.Server)
	if u.Scheme == "https" {
		u.Scheme = "wss"
	} else {
		u.Scheme = "ws"
	}
	u.Path = "/ws/node"
	token := tokens.get()
	h := http.Header{"Authorization": []string{"Bearer " + token}}
	ws, _, err := websocket.DefaultDialer.DialContext(ctx, u.String(), h)
	if err != nil {
		return err
	}
	defer ws.Close()
	// A job may carry up to 50 bounded skill manifests, not their bodies.
	ws.SetReadLimit(5 << 20)
	conn := &connection{ws: ws, activeWorkers: map[string]bool{}, discovery: c.discovery}
	names := []string{}
	for _, p := range *registration.AgentProbes {
		if p.Available {
			names = append(names, p.Engine)
		}
	}
	sort.Strings(names)
	registration.Type, registration.UserID, registration.NodeID, registration.Name = "register", c.UserID, c.NodeID, c.Name
	registration.Engines, registration.Capabilities = names, c.capabilities()
	registration.NodeVersion = c.NodeVersion
	registration.ProtocolVersion = protocol.NodeProtocol
	if registration.ClientVersion == "" {
		registration.ClientVersion = "1.0.2"
	}
	registration.SelfUpdate = c.SelfUpdate && c.DeviceType == "desktop" && (runtime.GOOS == "darwin" || runtime.GOOS == "windows")
	conn.secretKey, err = ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return errors.New("credential channel unavailable")
	}
	registration.SecretPublicKey = conn.secretKey.PublicKey().Bytes()
	registration.WorkerLiveProgressSupported = true
	registration.MessageResources = c.shared == nil || c.shared.box != nil
	registration.ProbeAgentsSupported = c.shared == nil
	registration.ManagedCLISupported = c.toolbox != nil
	registration.UserCLISupported = c.shared != nil
	registration.PiWorkerSupported = c.shared != nil && c.shared.box != nil && c.shared.box.manager.piWorker
	if err = conn.send(registration); err != nil {
		return err
	}
	_ = ws.SetReadDeadline(time.Now().Add(10 * time.Second))
	var m protocol.Message
	if err = ws.ReadJSON(&m); err != nil {
		return err
	}
	if m.Type != "registered" || m.NodeID != c.NodeID {
		return errors.New("registration rejected")
	}
	tokens.registered.Store(true)
	log.Printf("registered device %s (%s)", c.NodeID, strings.Join(names, ", "))
	conn.progress = m.WorkerProgress
	conn.workerUsage = m.SupportsWorkerUsage
	child, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	operations := newDeviceOperations(child, c, token, conn)
	operations.telemetry = samples
	defer func() {
		cancel()
		ws.Close()
		wg.Wait()
		operations.wg.Wait()
		if m := tokens.maintenance; m != nil {
			m.mu.Lock()
			m.queue = nil
			m.mu.Unlock()
		}
	}()
	// The sampling loop owns all mutable telemetry caches. The heartbeat
	// writer stays responsive even while a network-backed CLI is stalled.
	var latest atomic.Pointer[protocol.Message]
	initial := protocol.Message{
		DetectedEngines: registration.DetectedEngines,
		AgentProbes:     registration.AgentProbes,
		Metrics:         registration.Metrics,
		AgentQuotas:     registration.AgentQuotas,
	}
	latest.Store(&initial)
	syncNow := make(chan struct{}, 1)
	var folderChanges <-chan struct{}
	if c.folders != nil {
		folderChanges = c.folders.changed
	}
	wg.Go(func() {
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		refresh := func() {
			snapshot := samples.nodeSnapshot(child, c, false)
			latest.Store(&snapshot)
		}
		refresh()
		if child.Err() != nil {
			return
		}
		// Publish the initial enrichment as soon as it has completed,
		// rather than waiting for the regular heartbeat.
		syncNow <- struct{}{}
		for {
			select {
			case <-child.Done():
				return
			case <-ticker.C:
				refresh()
			}
		}
	})
	cache := &cache{root: filepath.Join(c.StateDir, "skill-cache"), origin: c.Server, token: token, tokens: tokens, client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if m := tokens.maintenance; m != nil {
		m.mu.Lock()
	}
	cache.restoreWorkerPins()
	queue := &workerQueue{telemetry: samples, ctx: child, config: c, cache: cache, conn: conn, wg: &wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
	if m := tokens.maintenance; m != nil {
		m.queue = queue
		m.mu.Unlock()
	}
	if err := queue.restoreCommands(); err != nil {
		return err
	}
	generation := m.ConnectionID
	if registration.SelfUpdate && validID.MatchString(generation) {
		conn.generation = generation
		tokens.updater.Store(conn)
		fmt.Println("SKIFF_UPDATE registered", generation)
		defer func() {
			tokens.updater.Store(nil)
			fmt.Println("SKIFF_UPDATE disconnected", generation)
		}()
	}
	// Renew the authenticated WS generation via a fresh bearer REST request.
	// Older servers omit the generation, in which case reconnect uses the latest token.
	if generation != "" {
		wg.Add(1)
		go func() {
			defer wg.Done()
			last := token
			renew := func() {
				next := tokens.get()
				if next == last {
					return
				}
				body, _ := json.Marshal(map[string]string{"connection_id": generation})
				req, err := http.NewRequestWithContext(child, "POST", c.Server+"/api/v1/nodes/"+url.PathEscape(c.NodeID)+"/renew-connection", bytes.NewReader(body))
				if err != nil {
					return
				}
				req.Header.Set("Content-Type", "application/json")
				req.Header.Set("Authorization", "Bearer "+next)
				res, err := cache.client.Do(req)
				if err == nil {
					res.Body.Close()
					if res.StatusCode == 204 {
						last = next
					}
				}
			}
			ticker := time.NewTicker(5 * time.Second)
			defer ticker.Stop()
			for {
				renew()
				select {
				case <-child.Done():
					return
				case <-tokens.updates:
				case <-ticker.C:
				}
			}
		}()
	}

	wg.Add(1)
	go func() {
		defer wg.Done()
		ticker := time.NewTicker(15 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-child.Done():
				ws.Close()
				return
			case <-ticker.C:
			case <-syncNow:
			case <-folderChanges:
			}
			message := *latest.Load()
			c.projectFolders(&message)
			message.OSVersion = osVersion
			if samples.heartbeat(conn, message) != nil {
				ws.Close()
				return
			}
		}
	}()
	for {
		_ = ws.SetReadDeadline(time.Now().Add(45 * time.Second))
		m = protocol.Message{}
		if err = ws.ReadJSON(&m); err != nil {
			return err
		}
		if m.Type == "heartbeat" {
			continue
		}
		if m.Type == "trigger_update" || m.Type == "update_idle" {
			if !registration.SelfUpdate {
				_ = conn.send(protocol.Message{Type: "update_status", Status: "failed", Error: "remote update unsupported"})
			} else if m.ConnectionID == conn.generation && conn.generation != "" {
				if m.Type == "trigger_update" {
					fmt.Println("SKIFF_UPDATE trigger", conn.generation)
				} else if validID.MatchString(m.RequestID) && operations.idleForUpdate() {
					fmt.Println("SKIFF_UPDATE idle", conn.generation, m.RequestID)
				}
			}
			continue
		}
		if m.Type == "worker_workspace_cleanup" && c.shared != nil && validID.MatchString(m.WorkerID) {
			if err := queue.cleanSharedWorkspace(child, m, tokens.get()); err != nil {
				log.Printf("workspace cleanup deferred: %v", err)
			}
			continue
		}
		if m.Type == "retire_skill" && m.UserID == c.UserID {
			cache.retire(m.SkillID, m.Version)
			continue
		}
		if operations.handle(m) {
			continue
		}
		if m.Type == protocol.WorkerReconcileResult {
			if err := queue.reconcile(m.Reconcile); err != nil {
				return err
			}
			continue
		}
		if m.Type == protocol.WorkerCancel {
			if validID.MatchString(m.WorkerID) {
				if err := queue.accept(m); err != nil {
					return err
				}
			}
			continue
		}
		if (m.Type != "dispatch" && m.Type != protocol.WorkerResume) || m.Job == nil {
			return errors.New("unknown message")
		}
		j := *m.Job
		if !validID.MatchString(j.ID) || j.NodeID != c.NodeID || j.UserID != c.UserID {
			continue
		}
		if m.Type == protocol.WorkerResume {
			if m.WorkerID != j.ID || m.Decision == nil || len(j.ResumeHistory) == 0 || j.ResumeHistory[len(j.ResumeHistory)-1] != *m.Decision {
				continue
			}
		}
		key := ""
		if m.Type == protocol.WorkerResume {
			key = m.Decision.QuestionID
			if key == "" {
				continue
			}
		}
		if m.Type == protocol.WorkerResume {
			if err := queue.accept(m); err != nil {
				return err
			}
		} else {
			queue.submitDispatch(j, key, m.SecretBox)
		}
	}
}
func main() {
	probe := flag.Bool("probe-agents", false, "scan supported local Agent CLIs")
	probeLocalOnly := flag.Bool("probe-local-only", false, "with -probe-agents, scan local metadata without running Agent CLIs")
	file := flag.String("config", "", "path to local JSON config")
	cacheRoot := flag.String("skill-cache-root", "", "inspect local desktop node-state caches without connecting to a server")
	clearCache := flag.Bool("skill-cache-clear", false, "with -skill-cache-root, remove safe unused skill versions")
	flag.Parse()
	if *cacheRoot != "" {
		result, err := maintainDesktopCaches(*cacheRoot, nil, *clearCache)
		if err != nil {
			log.Fatal("could not inspect local skill cache")
		}
		_ = json.NewEncoder(os.Stdout).Encode(result)
		return
	}
	extendAgentPath()
	if *probe {
		data := os.Getenv("SKIFF_DESKTOP_DATA")
		if !filepath.IsAbs(data) {
			root, err := os.UserConfigDir()
			if err != nil {
				log.Fatal(err)
			}
			data = filepath.Join(root, "PaiCo")
		}
		_, probes := reportAgentProbes(context.Background(), config{DeviceType: "desktop", toolbox: newToolbox(data)}, *probeLocalOnly)
		_ = json.NewEncoder(os.Stdout).Encode(probes)
		return
	}
	if os.Getenv("CLOUD_NODE_SECRET") != "" {
		ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
		defer stop()
		if err := runSharedHost(ctx); err != nil {
			log.Fatal(err)
		}
		return
	}
	c, err := parseConfig(*file)
	if err != nil {
		log.Fatal(err)
	}
	token := os.Getenv("SKIFF_TOKEN")
	if token == "" {
		log.Fatal("SKIFF_TOKEN required")
	}
	// Do not inherit the device credential in Git or external Agent processes.
	_ = os.Unsetenv("SKIFF_TOKEN")
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	samples := &nodeTelemetry{}
	// Detect once before the first connection; reconnects and heartbeats
	// reuse the same local system metadata without executing commands.
	cachedOSVersion()
	tokens := newTokenSource(token)
	if c.DeviceType == "desktop" && filepath.Base(filepath.Dir(c.StateDir)) == "node-state" && filepath.Base(c.StateDir) == c.UserID {
		state, err := os.OpenRoot(c.StateDir)
		if err != nil {
			log.Fatal("could not open local desktop state")
		}
		lock, err := lockDesktopCache(state)
		info, statErr := state.Stat(".")
		state.Close()
		if err != nil || statErr != nil {
			log.Fatal("local desktop skill cache is busy")
		}
		defer lock.Close()
		tokens.local = c
		tokens.maintenance = &desktopCacheMaintenance{stateDir: c.StateDir, stateInfo: info}
	}
	go func() {
		tokens.read(os.Stdin)
		// A failed desktop startup must release the device lock before rollback.
		if c.DeviceType == "desktop" && c.SelfUpdate {
			cancel()
		}
	}()
	for ctx.Err() == nil {
		if err = connectWithTokens(ctx, c, tokens, samples); err != nil && ctx.Err() == nil {
			log.Printf("connection lost: %v", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-tokens.updates:
		case <-time.After(5 * time.Second):
		}
	}
}
