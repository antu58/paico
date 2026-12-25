package main

import (
	"bufio"
	"bytes"
	"context"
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

	"github.com/antu58/paico/packages/devicesecrets"
	"github.com/antu58/paico/packages/host"
	"github.com/antu58/paico/packages/protocol"
)

type engine struct {
	managed    string
	home       string
	script     string
	Executable string `json:"executable"`
	// Legacy locally configured ZCode arguments; dispatch never supplies flags.
	Args []string `json:"args,omitempty"`
}
type config struct {
	protocol.NodeVersion
	HostNode            string `json:"host_node,omitempty"`
	HostModule          string `json:"host_module,omitempty"`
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
	MaxWorkLoadPercent  *int              `json:"max_work_load_percent,omitempty"`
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
	c.toolbox = newToolbox(c.StateDir)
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
func (c config) desktopData() string {
	if c.DeviceType != "desktop" || filepath.Base(filepath.Dir(c.StateDir)) != "node-state" {
		return c.StateDir
	}
	data := filepath.Dir(filepath.Dir(c.StateDir))
	if validHash.MatchString(filepath.Base(data)) && filepath.Base(filepath.Dir(data)) == "accounts" {
		return filepath.Dir(filepath.Dir(data))
	}
	return data
}

func inside(root, path string) bool {
	rel, err := filepath.Rel(root, path)
	return err == nil && (rel == "." || (!strings.HasPrefix(rel, ".."+string(filepath.Separator)) && rel != ".."))
}
func protectedTaskPath(path string) bool {
	return protocol.ProtectedTaskPath(filepath.ToSlash(path))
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
	home, _ := os.UserHomeDir()
	return protocol.ExpandDeviceHome(strings.TrimSpace(path), home)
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
	if j.Provider != "" {
		args = append(args, "-c", "model_provider="+strconv.Quote(j.Provider))
	}
	if j.Speed != "" {
		args = append(args, "-c", "service_tier="+strconv.Quote(j.Speed))
	}
	if effort := codexThinking(j.Thinking); effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+strconv.Quote(effort))
	}
	if prompt == "" {
		return append(args, "-")
	}
	return append(args, "--", prompt)
}

var piFlags = []string{"--no-approve", "--no-extensions", "--no-mcp", "--no-skills", "--no-prompt-templates", "--no-context-files", "--no-themes"}

func workerPrompt(j protocol.Job, skills []string, paths *cloudPathBoundary) string {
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
	return preamble + "\nTask:\n" + j.Task
}

func executionArguments(j protocol.Job, e engine, skills []string, paths *cloudPathBoundary, discovery ...modelDiscovery) []string {
	// Shared containers have their own transport (Pi uses stdin for admission).
	prompt := ""
	if paths != nil || j.Engine == "pi" {
		prompt = workerPrompt(j, skills, paths)
	}
	var args []string
	switch j.Engine {
	case "pi":
		return []string{"/opt/pi/pi-worker.mjs", prompt}
	case "pi-agent", "opencode":
		if j.Engine == "pi-agent" {
			args = append(piFlags, "--mode", "json", "--print", "--tools", "read,edit,write,grep,find,ls")
			if j.Provider != "" {
				args = append(args, "--provider", j.Provider)
			}
			if j.Thinking != "" {
				args = append(args, "--thinking", j.Thinking)
			}
		} else {
			args = []string{"run", "--standalone", "--format", "json"}
			if j.Provider != "" {
				j.Model = j.Provider + "/" + j.Model
			}
			if j.Thinking != "" {
				j.Model += "#" + j.Thinking
			}
		}
		if j.SessionRef != "" {
			args = append(args, "--session", j.SessionRef)
		}
		if j.Model != "" {
			args = append(args, "--model", j.Model)
		}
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
	case "gemini", "qwen":
		args = []string{"--output-format", "stream-json"}
		if j.Engine == "qwen" {
			backend := "false"
			if runtime.GOOS == "darwin" {
				backend = "sandbox-exec"
			}
			args = append(args, "--safe-mode", "--approval-mode", "default", "--sandbox", backend)
		} else if paths == nil && runtime.GOOS == "darwin" {
			args = append(args, "--sandbox")
		}
		if j.SessionRef != "" {
			args = append(args, "--resume", j.SessionRef)
		}
		if j.Model != "" {
			args = append(args, "--model", j.Model)
		}
		if paths == nil {
			return append(args, "--prompt=Follow the input.")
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
		if paths == nil {
			return append(args, "--input-format=stream-json")
		}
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
			args = []string{"--output-format", "stream-json"}
			if e.managed == "" {
				args = append(args, "--print", "--session", progressFirst(j.SessionRef, j.ID))
			} else if j.SessionRef != "" {
				args = append(args, "--session", j.SessionRef)
			}
		}
		if j.SessionRef != "" && j.Engine != "kimi" {
			args = append(args, "--resume", j.SessionRef)
		}
		if j.Model != "" && !(j.Engine == "kimi" && j.Model == "default") {
			args = append(args, "--model", j.Model)
		}
		if paths == nil {
			switch j.Engine {
			case "cursor":
				return append(args, "-p")
			case "kimi":
				if e.managed != "" {
					return append(args, "-p", "--stdin")
				}
			}
			return args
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
	if paths == nil {
		return args
	}
	return append(args, "--", prompt)
}

type connection struct {
	starts       *sync.Map
	generation   string
	secrets      *devicesecrets.Store
	liveProgress liveProgressStore
	discovery    *agentDiscovery
	progress     bool
	workerUsage  bool
	milestones   bool
	milestoneSeq int64
	*host.Connection
}

func (c *connection) finishWorker(id, status, summary string) {
	c.finishWorkerReport(id, status, summary, nil, nil)
}

func (c *connection) finishWorkerReport(id, status, summary string, report *reportSpool, failure *protocol.WorkerFailure, meta ...workspaceReceipt) {
	frame := protocol.Message{WorkerID: id, Status: status, Log: summary, Failure: failure}
	if len(meta) != 0 && meta[0].Mode != "" {
		frame.Payload, _ = json.Marshal(meta[0])
	}
	// Core normalizes failed summaries. Also attach the redacted conflict
	// list as a regular report so the owner can inspect every path.
	if status == "failed" && len(meta) != 0 && len(meta[0].Conflicts) > 0 {
		text := meta[0].reason()
		frame.ReportUnavailable = c.SendReport(&frame, strings.NewReader(text), int64(len(text))) != nil
		if len(frame.Payload) > protocol.MaxReportChunkBytes {
			meta[0].Conflicts = nil
			frame.Payload, _ = json.Marshal(meta[0])
		}
	} else if report != nil && status != "canceled" {
		if report.err == nil {
			report.err = c.SendReport(&frame, report.section(0, report.size), report.size)
		}
		frame.ReportUnavailable = report.err != nil
	}
	c.liveProgress.remove(id)
	c.FinishWorker(frame)
}

func (c *connection) questionWorker(id string, q *protocol.WorkerQuestionPayload) {
	c.liveProgress.phase(id, "waiting_user", q.Title+": "+q.Summary)
	c.QuestionWorker(id, q)
}

func (c *connection) heartbeat(m protocol.Message) error {
	if c.discovery != nil {
		return c.Heartbeat(m, c.discovery.applyLatest)
	}
	return c.Heartbeat(m, nil)
}

// Only the granted project has a writable view. Never redirect the CLI's
// private HOME, or give it a second root outside the isolation boundary.
func workspacePrompt(task, root, view string) string {
	home, _ := os.UserHomeDir()
	if rel, err := filepath.Rel(home, root); home != "" && err == nil && filepath.IsLocal(rel) {
		task = strings.ReplaceAll(task, "~/"+filepath.ToSlash(rel), root)
		if runtime.GOOS == "windows" {
			task = strings.ReplaceAll(task, `~\`+rel, root)
		}
	}
	if root == view {
		return task + "\nOnly the authorized task directory is writable. Changes take effect immediately; shell ~ is private CLI state."
	}
	return strings.ReplaceAll(task, root, view) + fmt.Sprintf("\nDevice user_home: %q. Granted project: %q. Only its workspace copy %q is accessible; shell ~ is private CLI state.", home, root, view)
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
	circuitBroken        = "执行器连续启动失败 3 次，任务已熔断 (circuit broken)"
	retryWithCredentials = "请确认执行条件后重新提交，凭据不会保留"
	failureModelQuestion = "model_question"
	failurePermission    = "permission_diagnostic"
	failureApproval      = "approval_required"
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

func runJobStarted(ctx context.Context, c config, cache *cache, conn *connection, j protocol.Job, steps *workerSteps) (question *protocol.WorkerQuestionPayload) {
	if j.UserID != c.UserID || j.NodeID != c.NodeID || !validID.MatchString(j.ID) {
		return
	}
	task := host.TaskKey(j)
	// An interrupted runner cannot attest that its child exited. Do not
	// reclaim that task by timeout or PID alone, even after a restart.
	if c.shared == nil {
		mark, err := privateStatePath(c.StateDir, filepath.Join(c.StateDir, "worker-active", hash([]byte(task))), true)
		if err != nil {
			conn.finishWorker(j.ID, "failed", "无法确认任务进程状态")
			return
		}
		f, err := os.OpenFile(mark, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			conn.finishWorker(j.ID, "failed", "无法确认原任务进程已退出")
			return
		}
		f.Close()
		defer os.Remove(mark)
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
	var isolated *taskWorkspace
	var receipt workspaceReceipt
	failures := 0
	if conn.starts != nil {
		count, _ := conn.starts.Load(task)
		failures, _ = count.(int)
	}
	paths := newCloudPathBoundary(c, workspace)
	finish := func(status, reason string) bool {
		terminal = true
		// Revoking a grant stops the process, but is not a user cancellation.
		if context.Cause(ctx) == grantRequired {
			status, reason, report, failure = "failed", protocol.GrantRequired, nil, nil
			receipt.Conflicts = nil
			receipt.Evidence = ""
		}
		if status == "failed" && failure != nil && (failure.Code == "agent_start_failed" || failure.Code == "agent_not_installed" || failure.Code == "agent_unhealthy") && failures < 3 && conn.starts != nil {
			conn.starts.Store(task, failures+1)
			if failures+1 >= 3 {
				reason = circuitBroken
			}
		}
		if status != "succeeded" {
			receipt.Review = nil
		}
		conn.finishWorkerReport(j.ID, status, protocol.BoundWorkerSummary(reason), report, failure, receipt)
		return status == "succeeded"
	}
	stage := "preflight"
	diagnose := func(event, code string, exit int) {
		line := fmt.Sprintf("event=%s stage=%s class=%s worker_id=%s elapsed_ms=%d", event, stage, code, j.ID, time.Since(started).Milliseconds())
		if exit > 0 {
			line += fmt.Sprintf(" exit_code=%d", exit)
		}
		log.Print(line)
		// Desktop consumes stderr. Retain only the latest bounded, path-free diagnostic.
		if c.DeviceType == "desktop" && c.shared == nil {
			_ = writePrivateFile(c.StateDir, filepath.Join(c.StateDir, event+".log"), []byte(line+"\n"))
		}
	}
	failAs := func(category, reason string) {
		if ctx.Err() == context.DeadlineExceeded {
			failure = protocol.ExecutionFailure("execution_timeout", 0, false)
			reason = failure.Reason
		} else if ctx.Err() == context.Canceled && (failure == nil || failure.Code != "agent_auth_expired") {
			finish("canceled", "")
			return
		}
		if failure != nil {
			diagnose("worker_failure", failure.Code, failure.ExitCode)
		} else {
			diagnose("worker_failure", category, 0)
		}
		finish("failed", paths.clean(reason))
	}
	fail := func(reason string) { failAs(workerFailureClass(ctx, reason), reason) }
	failCode := func(code string, exit int) {
		failure = protocol.ExecutionFailure(code, exit, false)
		fail(failure.Reason)
	}
	if failures >= 3 {
		failure = protocol.ExecutionFailure("agent_start_failed", 0, false)
		fail(circuitBroken)
		return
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
	withSecrets := len(j.SecretRefs) > 0
	routerDir, rules, err := routerContextFor(c, withSecrets)
	if err != nil {
		fail("task memory preparation failed")
		return
	}
	if len(j.Skills) > 50 {
		fail("too many skills")
		return
	}
	if (j.Thinking != "" && !validThinking(j.Thinking)) || !validModelArg(j.Model) ||
		(j.Provider != "" && !c.workerModelReady(j)) ||
		(j.Speed != "" && (j.Engine != "codex" || !protocol.CodexSpeed(j.Speed))) {
		fail("invalid model or thinking configuration")
		return
	}
	if steps == nil || steps.current.commandID == "" {
		if err := conn.StartWorker(j.ID, "", ""); err != nil {
			return
		}
	}
	ctx, cancel := context.WithTimeout(ctx, 15*time.Minute)
	defer cancel()
	if conn.progress {
		_ = conn.Send(protocol.Message{Type: "worker_progress", WorkerID: j.ID, Status: "skills"})
	}
	files, err := cache.holdWorkerSkills(ctx, j)
	if err != nil {
		fail("skill retrieval or integrity verification failed")
		return
	}
	resume := len(j.ResumeHistory) > 0
	guidanceOnly := resume && j.SessionRef == "" && !slices.ContainsFunc(j.ResumeHistory, func(d protocol.WorkerDecisionPayload) bool { return d.Guidance == "" })
	sessionEngine := isolatedCLI(j.Engine) || protocol.ManagedCLI(j.Engine)
	var saved workerSession
	var refErr error
	if resume {
		saved, refErr = readWorkerSession(c, j.ID, j.Engine)
	}
	firstLaunch := resume && refErr == nil && saved.firstLaunch(j.SessionRef)
	fresh := guidanceOnly && refErr == nil && saved.Engine == ""
	var target string
	if c.shared != nil {
		workspace, err = prepareSharedWorkspace(ctx, c, j.ID)
		paths = newCloudPathBoundary(c, workspace, e.Executable)
		approved = workspace.work
		receipt.Mode = workspace.mode
		if err == nil && box == nil {
			defer workspace.close()
		}
	} else {
		stage = "directory"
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
			failure = protocol.ExecutionFailure("folder_grant_required", 0, false)
			fail(protocol.GrantRequired)
			return
		}
		if errors.Is(err, os.ErrPermission) || os.IsNotExist(err) {
			diagnose("worker_directory", workspaceCode(err), 0)
			if withSecrets {
				failAs(failurePreflight, retryWithCredentials)
				return
			}
			// An invalid directory on a later decision cannot manufacture
			// a new pre-launch marker after a real session record was lost.
			if sessionEngine && resume && !fresh && (refErr != nil || saved.Engine == "" || saved.PreLaunch && !firstLaunch) {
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
	stage = "profile"
	agentEnv := safeEnv()
	if c.toolbox != nil && protocol.ManagedCLI(j.Engine) {
		agentEnv = managedEnv(e)
	}
	home := e.home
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
	if isolatedCLI(j.Engine) && e.managed == "" {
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
		if err = installWorkerMCP(home, j.Engine, box != nil, c.shared != nil, withSecrets); err != nil {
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
	promptJob.Task = rules + "\n" + paths.clean(j.Task)
	// Resume only from the runner-owned record for this worker, never an
	// arbitrary remote-supplied CLI argument.
	promptJob.SessionRef = ""
	if sessionEngine && resume && !firstLaunch && !fresh {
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
	// A project registration or enclosing Git root never widens an explicit
	// task path. Only an exact Agy identity may participate in resume binding.
	project := nativeProject{dir: approved}
	if j.Engine == "agy" {
		project = resolveNativeProject(c, routerDir, approved, j.Engine)
		if project.dir != approved {
			project = nativeProject{dir: approved, agyNew: true}
		}
	}
	binding, generation := "", ""
	if c.shared == nil {
		binding = "empty"
		if target == "" {
			project.agyNew = j.Engine == "agy"
		} else {
			generation = c.grant(approved)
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
			if err != nil || !strings.Contains(help, "--sandbox") || !strings.Contains(help, "--new-project") || !strings.Contains(help, "--input-format") {
				fail("当前 Agy 不支持工作区沙箱或流式输入，请更新后重试")
				return
			}
		}
	}
	if j.DeliveryMode != "" && (j.DeliveryMode != protocol.ReviewOnly || generation == "" || j.TaskEpoch <= 0 || j.TaskID == "") {
		failCode("workspace_prepare_failed", 0)
		return
	}
	launchDir := approved
	if generation != "" {
		stage = "workspace"
		lock := c.workspaceLock(generation)
		if lock == nil {
			fail(protocol.GrantRequired)
			return
		}
		select {
		case lock <- struct{}{}:
		case <-ctx.Done():
			fail(ctx.Err().Error())
			return
		}
		if c.grant(approved) != generation || existingProjectDir(target) != approved {
			<-lock
			fail(protocol.GrantRequired)
			return
		}
		isolated, err = openTaskWorkspace(ctx, c, j.ID, approved, binding, resume)
		if e.allowsDirect(approved, j.DeliveryMode, err) {
			defer func() { <-lock }()
			receipt.Mode = "direct_locked"
			diagnose("worker_direct", workspaceCode(err), 0)
		} else {
			<-lock
			if err != nil {
				failCode(workspaceCode(err), 0)
				return
			}
			defer func() {
				if question == nil && isolated != nil {
					if e := isolated.close(); e != nil {
						log.Printf("event=workspace_cleanup_failed worker_id=%s", j.ID)
					}
				}
			}()
			if isolated.reviewEpoch != 0 && (j.DeliveryMode != protocol.ReviewOnly || isolated.reviewEpoch != j.TaskEpoch) {
				fail(protocol.GrantRequired)
				return
			}
			if j.DeliveryMode == protocol.ReviewOnly {
				isolated.reviewEpoch = j.TaskEpoch
			}
			receipt.Mode = isolated.mode
			launchDir = isolated.dir
		}
		promptJob.Task = workspacePrompt(promptJob.Task, approved, launchDir)
	}
	stage = "launch"
	promptJob.Task += taskDirectoryContext(c, routerDir, launchDir, launchDir)
	var d modelDiscovery
	if j.Engine == "agy" {
		if c.shared != nil && j.AuthKind == "cli_login" {
			d = parseAgyModels(readProbeFile(filepath.Join(home, ".paico-models.json")))
		} else {
			d = c.agyModels.executionDiscovery(e.Executable)
		}
	}
	if c.shared == nil && c.toolbox != nil {
		if gh, release, ok := c.toolbox.acquire("github"); ok {
			defer release()
			for i, entry := range agentEnv {
				if path, ok := strings.CutPrefix(entry, "PATH="); ok {
					agentEnv[i] = "PATH=" + filepath.Dir(gh.Executable) + string(os.PathListSeparator) + path
					break
				}
			}
		}
	}
	baseTask := promptJob.Task
	var progress string
launchStep:
	stepCtx, err := steps.begin(ctx, &j)
	if err != nil {
		// The accepted successor has not started. Keep the same private snapshot
		// for reconciliation; an incomplete snapshot must never be reopened.
		if errors.Is(err, context.Canceled) && isolated != nil {
			if isolated.suspend(context.WithoutCancel(ctx), c, binding) == nil {
				isolated = nil
			} else {
				// Never retry against a fresh copy after a failed snapshot.
				frame := &protocol.Message{Type: protocol.WorkerResult, WorkerID: j.ID, Status: "failed", Log: "无法保留任务工作区"}
				terminal = steps.q.updateCommandOutcome(j.ID, steps.pending.commandID, "handled", frame) == nil
				if !terminal {
					diagnose("worker_failure", "workspace_suspend_failed", 0)
				}
			}
		}
		_ = conn.Close()
		return
	}
	promptJob.Task = baseTask + progress + decisionContext(paths.cleanDecisionHistory(j.ResumeHistory))
	var injection secretInjection
	if withSecrets {
		injection.items, err = conn.secrets.Resolve(j.BotID, j.SecretRefs)
		if err != nil {
			fail("本机密钥不存在或未授权")
			return
		}
		defer injection.close()
		promptJob.Task += injection.prepare()
	} else if conn.milestones {
		promptJob.Task += "\nworker_milestone: optional standalone JSON assistant message for a frozen contract, not completion or a question. Fields: type=worker_milestone, milestone_key (e.g. contract.ready), version (positive increasing integer), digest (64 lowercase hex), summary (1–240 characters, no secrets)."
	}
	args := executionArguments(promptJob, e, files, paths, d)
	if c.shared != nil && j.AuthKind == "cli_login" && j.Engine == "zcode" {
		if _, err := os.Stat(filepath.Join(home, ".zcode/v2/credentials.json")); err == nil {
			agentEnv = withEnv(agentEnv, "ZCODE_PERSONAL_PROVIDER_CONFIG_FILE", filepath.Join(home, ".zcode/v2/selection.json"))
			args = []string{"--output-format", "stream-json", "--prompt=" + args[len(args)-1]}
		}
	}
	if j.Engine == "agy" {
		launch := project
		// A registered Agy project points back to the real directory.
		if isolated != nil {
			launch = nativeProject{dir: launchDir, agyNew: true}
		}
		args = launch.agyArguments(args, promptJob.SessionRef)
	}
	if box != nil && j.Engine == "agy" && promptJob.SessionRef != "" {
		args = slices.Insert(args, len(args)-1, "--add-dir", containerWork)
	}
	if firstLaunch {
		firstLaunch = false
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
		home = managedHome()
		if _, err := readAgyProfile(home); err != nil {
			fail("Agy 登录资料无效")
			return
		}
	}
	result := newWorkerSummary(j.Engine, agentEnv, cache.bearer())
	if conn.milestones && !withSecrets {
		result.milestone = func(p protocol.WorkerMilestonePayload) {
			if stepCtx.Err() != nil {
				return
			}
			_ = conn.SendLatest(protocol.Message{Type: protocol.WorkerMilestone, WorkerID: j.ID, ConnectionID: conn.generation}, func(m *protocol.Message) {
				conn.milestoneSeq++
				p.Seq = conn.milestoneSeq
				m.Payload, _ = json.Marshal(p)
			})
		}
	}
	defer result.closeReports()
	result.paths = paths
	result.injected = injection.matcher
	if !withSecrets && sessionEngine && promptJob.SessionRef == "" {
		result.persistSession = func(ref string) error {
			return saveWorkerSession(c, j.ID, j.Engine, ref, saved.Usage, binding)
		}
	}
	if home != "" {
		result.secrets = append(result.secrets, cliSecrets(home, j.Engine)...)
	}
	if e.home != "" || isolatedCLI(j.Engine) || j.Engine == "agy" {
		result.profileHome = home
		if box != nil {
			result.profileHome = box.runtimePath("home")
		}
	}
	if j.Engine == "kimi" && e.managed == "" {
		result.sessionRef = progressFirst(promptJob.SessionRef, j.ID)
	}
	var cmd *exec.Cmd
	if box != nil {
		cmd, err = box.command(stepCtx, c, promptJob, e.Executable, args, files, agentEnv, injection.items...)
		if err != nil {
			failCode("agent_start_failed", 0)
			return
		}
	} else {
		if c.shared != nil {
			cmd = sharedCommand(stepCtx, c, e.Executable, args, files, approved)
		} else {
			cmd = exec.CommandContext(stepCtx, e.Executable, e.commandArgs(args)...)
			prompt := workerPrompt(promptJob, files, nil)
			if j.Engine == "agy" {
				frame, _ := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"content": prompt}})
				cmd.Stdin = bytes.NewReader(append(frame, '\n'))
			} else {
				cmd.Stdin = strings.NewReader(prompt)
			}
			configureProcess(cmd)
		}
		cmd.Dir = launchDir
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
		result.firstOutput = func() { _ = conn.Send(protocol.Message{Type: "worker_progress", WorkerID: j.ID, Status: "output"}) }
	}
	diagnostic := &workerDiagnostic{}
	stdoutDiagnostic := &workerDiagnostic{}
	stderrProgress := &progressTextWriter{observer: &progressObserver{injected: injection.matcher, store: &conn.liveProgress, id: j.ID, redact: result.redactCredentials, paths: paths}}
	cmd.Stdout = io.MultiWriter(result, stdoutDiagnostic)
	cmd.Stderr = io.MultiWriter(&result.outcome, diagnostic, stderrProgress)
	if j.Engine == "pi" {
		cmd.Stderr = io.Discard
	} else if e.home != "" || isolatedCLI(j.Engine) || c.shared != nil && j.AuthKind == "cli_login" {
		cmd.Stderr = &result.outcome
	}
	if conn.progress {
		_ = conn.Send(protocol.Message{Type: "worker_progress", WorkerID: j.ID, Status: "launch"})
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
		if c.grant(approved) != generation || existingProjectDir(project.dir) != project.dir || existingProjectDir(target) != approved || project.binding(generation) != binding {
			fail(grantRequired.Error())
			return
		}
	}
	err, cleanupErr := injection.run(cmd, box, func() {
		stage = "execute"
		if conn.starts != nil {
			conn.starts.Delete(task)
		}
		conn.liveProgress.running(j.ID)
	})
	result.flush()
	if c.shared == nil && target != "" && project.binding(c.grant(approved)) != binding {
		fail(grantRequired.Error())
		return
	}
	if conn.workerUsage {
		if u := result.usage.snapshot(saved, len(j.ResumeHistory)); u != nil {
			_ = conn.Send(protocol.Message{Type: "worker_usage", WorkerID: j.ID, Usage: u})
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
	if withSecrets {
		result.live.finishDelta()
	}
	stderrProgress.flush()
	if box != nil {
		box.uncertain = box.drain() != nil
		if box.uncertain || ctx.Err() != nil || box.transfer(c, true) != nil {
			fail("云电脑任务已中断")
			return
		}
	}
	if result.sessionErr != nil {
		fail("task session persistence failed")
		return
	}
	again := steps.again() && (ctx.Err() == nil || c.shared == nil && steps.q.ctx.Err() != nil)
	sessionRef := result.sessionRef
	if promptJob.SessionRef != "" && (sessionRef != "" || !again && (j.Engine == "codex" || j.Engine == "claude")) && sessionRef != promptJob.SessionRef {
		fail(unrecoverableSession)
		return
	}
	if sessionRef == "" {
		sessionRef = promptJob.SessionRef
	}
	if !withSecrets && sessionEngine && sessionRef != "" {
		if err := saveWorkerSession(c, j.ID, j.Engine, sessionRef, result.usage.baseline(), binding); err != nil {
			fail("task session persistence failed")
			return
		}
	}
	if again {
		// The old process has exited and the container has been drained. Do not
		// publish, release or reopen the workspace between steps.
		if sessionEngine && !withSecrets && sessionRef != "" {
			promptJob.SessionRef = sessionRef
			saved.Ref, saved.Usage = sessionRef, result.usage.baseline()
		} else if !withSecrets {
			snapshot := conn.liveProgress.snapshot(j.ID)
			progress = "\nWork in progress in this workspace (reference only): " + snapshot.CurrentActivity + "\n" + snapshot.OutputTail
		}
		result.closeReports()
		injection.close()
		clear(material)
		goto launchStep
	}
	conn.liveProgress.phase(j.ID, "finishing", "正在整理执行结果")
	suspend := func(q *protocol.WorkerQuestionPayload, category string) *protocol.WorkerQuestionPayload {
		if withSecrets {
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
			if err := workspace.suspend(ctx, c); err != nil {
				fail(storageReason(err))
				return nil
			}
			if err := c.publishWorker(ctx, cache.bearer(), []workerChange{{c.StateDir, sharedStateDir(c, j.ID)}}); err != nil {
				fail(storageReason(err))
				return nil
			}
		}
		if isolated != nil {
			if err := isolated.suspend(ctx, c, binding); err != nil {
				fail("无法保留任务工作区")
				return nil
			}
			*q = cleanWorkerQuestionText(*q, func(s string) string { return strings.ReplaceAll(s, launchDir, project.dir) })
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
			failure = protocol.ExecutionFailure(protocol.LegacyFailure(reason, false).Code, exit, false)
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
	if isolated != nil {
		stage = "publish"
		if j.DeliveryMode == protocol.ReviewOnly {
			isolated.redact = result.redact
		}
		if err = isolated.commit(ctx, c, j.ID, target, approved, generation, &receipt); err != nil {
			if errors.Is(err, grantRequired) {
				fail(protocol.GrantRequired)
				return
			}
			for i, p := range receipt.Conflicts {
				receipt.Conflicts[i] = result.redact(p)
			}
			failure = protocol.ExecutionFailure("write_failed", 0, false)
			fail(receipt.reason())
			return
		}
		summary = strings.ReplaceAll(summary, launchDir, project.dir)
	}
	if c.shared != nil {
		if err = workspace.publish(ctx, c, cache.bearer()); err != nil {
			fail(storageReason(err))
			return
		}
		if box != nil {
			box.published = true
		}
	}
	report = result.report
	if finish("succeeded", summary) && c.shared == nil && target != "" {
		rememberApprovedPath(c.StateDir, project.dir, j.Engine)
	}
	return
}

type tokenSource struct {
	control     *desktopControl
	starts      sync.Map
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
			Control      string         `json:"control"`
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
			if t.control != nil && update.Control != "" {
				t.control.command(update.Control)
			}
			t.set(update.Token)
			if validID.MatchString(update.ToolboxID) && t.local.toolbox != nil && t.registered.Load() {
				rows := t.local.toolboxStatus()
				data, _ := json.Marshal(rows)
				fmt.Fprintln(t.output(), "SKIFF_TOOLBOX", update.ToolboxID, string(data))
			}
			if update.Folders != nil {
				t.handleFolders(*update.Folders)
			}
			if c := t.updater.Load(); c != nil && update.UpdateStatus != "" && c.generation == update.ConnectionID {
				_ = c.Send(protocol.Message{Type: "update_status", Status: update.UpdateStatus, RequestID: update.RequestID})
			}
			if update.CacheID != "" {
				t.respondCacheMaintenance(update.CacheID, update.CacheAction)
			}
		}
	}
}
func connectWithTokens(ctx context.Context, c config, tokens *tokenSource, samples *nodeTelemetry, load host.LoadSample) error {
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
	if c.checkRuntime(ctx) {
		registration.HostProtocol = protocol.HostProtocol
	}
	c.projectFolders(&registration)
	osVersion := cachedOSVersion()
	registration.OSVersion = osVersion
	token := tokens.get()
	var names []string
	for _, p := range *registration.AgentProbes {
		if p.Available {
			names = append(names, p.Engine)
		}
	}
	sort.Strings(names)
	registration.UserID, registration.NodeID, registration.Name = c.UserID, c.NodeID, c.Name
	registration.Engines, registration.Capabilities = names, c.capabilities()
	registration.NodeVersion = c.NodeVersion
	if registration.ClientVersion == "" {
		registration.ClientVersion = "1.0.2"
	}
	registration.SelfUpdate = c.SelfUpdate && c.DeviceType == "desktop" && (runtime.GOOS == "darwin" || runtime.GOOS == "windows")
	store, err := devicesecrets.New(c.StateDir, c.Server, c.UserID, c.NodeID)
	if err != nil {
		return errors.New("credential channel unavailable")
	}
	registration.DeviceSecretKey = store.PublicKey()
	registration.WorkerLiveProgressSupported = true
	registration.ReviewSupported = c.shared == nil && c.folders != nil && (runtime.GOOS == "darwin" || runtime.GOOS == "linux")
	registration.WorkerSteerSupported = true
	registration.MessageResources = c.shared == nil || c.shared.box != nil
	registration.ChatUploads = registration.MessageResources
	registration.ProbeAgentsSupported = c.shared == nil
	registration.RegisterModels = c.shared == nil && c.StateDir != ""
	registration.ManagedCLISupported = c.toolbox != nil
	registration.FolderGrantSupported = c.shared == nil && c.folders != nil
	registration.UserCLISupported = c.shared != nil
	registration.PiWorkerSupported = c.shared != nil && c.shared.box != nil && c.shared.box.manager.piWorker
	client, m, err := host.Dial(ctx, c.Server, token, registration)
	if err != nil {
		return err
	}
	conn := &connection{Connection: client, generation: m.ConnectionID, starts: &tokens.starts, discovery: c.discovery, secrets: store, progress: m.WorkerProgress, workerUsage: m.SupportsWorkerUsage, milestones: m.WorkerMilestoneSupported}
	tokens.registered.Store(true)
	log.Printf("registered device %s (%s)", c.NodeID, strings.Join(names, ", "))
	child, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	operations := newDeviceOperations(child, c, token, conn)
	operations.telemetry = samples
	operations.output = tokens.output()
	if registration.ReviewSupported {
		wg.Go(func() {
			timer := time.NewTicker(time.Hour)
			defer timer.Stop()
			for {
				expireReviews(c, time.Now())
				select {
				case <-child.Done():
					return
				case <-timer.C:
				}
			}
		})
	}
	defer func() {
		cancel()
		conn.Close()
		wg.Wait()
		operations.wg.Wait()
		if m := tokens.maintenance; m != nil {
			m.mu.Lock()
			m.queue = nil
			m.mu.Unlock()
		}
	}()
	initial := protocol.Message{
		DetectedEngines: registration.DetectedEngines,
		AgentProbes:     registration.AgentProbes,
		Metrics:         registration.Metrics,
		AgentQuotas:     registration.AgentQuotas,
	}
	var folderChanges <-chan chan struct{}
	if c.folders != nil {
		folderChanges = c.folders.changed
	}
	cache := &cache{root: filepath.Join(c.StateDir, "skill-cache"), origin: c.Server, token: token, tokens: tokens, client: &http.Client{Timeout: 30 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
	if m := tokens.maintenance; m != nil {
		m.mu.Lock()
	}
	cache.restoreWorkerPins()
	queue := &workerQueue{sample: load, threshold: host.MaxWorkLoadPercent(c.MaxWorkLoadPercent, c.shared != nil), telemetry: samples, ctx: child, config: c, cache: cache, conn: conn, wg: &wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
	if m := tokens.maintenance; m != nil {
		m.queue = queue
		m.mu.Unlock()
	}
	if err := queue.restoreCommands(); err != nil {
		return err
	}
	generation := m.ConnectionID
	var kernel *host.Kernel
	if m.HostProtocol == protocol.HostProtocol && registration.HostProtocol == protocol.HostProtocol {
		kernel, err = host.NewKernel(child, c.StateDir, c.Server, c.UserID, c.NodeID, generation, host.Runtime{Ready: c.chatReady, Run: c.runChat, ContainsSecret: store.ContainsValue, Invalidate: c.toolbox.pi.invalidate}, client.Send)
		if err != nil {
			return err
		}
		defer kernel.Close()
	}
	selfUpdate := registration.SelfUpdate && validID.MatchString(generation)
	if selfUpdate {
		tokens.updater.Store(conn)
	}
	operations.kernel = kernel
	if ctrl := tokens.control; ctrl != nil {
		operations.config.SelfUpdate = selfUpdate
		ctrl.operations.Store(operations)
		defer ctrl.operations.Store(nil)
		if ctrl.draining.Load() {
			ctrl.cancel()
			return nil
		}
	}
	if selfUpdate {
		fmt.Fprintln(tokens.output(), "SKIFF_UPDATE registered", generation)
		defer func() {
			tokens.updater.Store(nil)
			fmt.Fprintln(tokens.output(), "SKIFF_UPDATE disconnected", generation)
		}()
	}
	wg.Go(func() {
		host.Renew(child, cache.client, c.Server, c.NodeID, generation, token, tokens.get, tokens.updates)
	})
	return conn.Run(child, host.Loop{
		OwnQueue: true,
		Initial:  initial, Changes: folderChanges,
		Sample: func(ctx context.Context) protocol.Message { return samples.nodeSnapshot(ctx, c, false) },
		Heartbeat: func(message protocol.Message) error {
			message.RunnerBusy = operations.health(false).Busy
			c.projectFolders(&message)
			message.OSVersion = osVersion
			return samples.heartbeat(conn, message)
		},
		Reconcile: queue.reconcile, Accept: queue.accept,
		Dispatch: func(j protocol.Job) { operations.dispatch(queue, j) },
		Handle: func(m protocol.Message) bool {
			if (m.Type == "seat_drain" || m.Type == "seat_resume") && m.ConnectionID == generation && validID.MatchString(m.RequestID) {
				if operations.seatFence(m.RequestID, m.Type == "seat_drain") {
					wg.Go(func() { operations.reportSeat(m.RequestID) })
				}
				return true
			}
			if m.Type == protocol.ReviewRequest && registration.ReviewSupported {
				wg.Go(func() { _ = conn.Send(reviewReply(child, c, conn.generation, m)) })
				return true
			}
			if m.Type == protocol.DeviceSecrets {
				_ = conn.Send(store.Reply(m))
				return true
			}
			if kernel != nil && kernel.Handle(m) {
				return true
			}
			if m.Type == "trigger_update" || m.Type == "update_idle" {
				if !registration.SelfUpdate {
					_ = conn.Send(protocol.Message{Type: "update_status", Status: "failed", Error: "remote update unsupported"})
				} else if m.ConnectionID == conn.generation && conn.generation != "" {
					if m.Type == "trigger_update" {
						if _, err := fmt.Fprintln(tokens.output(), "SKIFF_UPDATE trigger", conn.generation); err != nil {
							_ = conn.Send(protocol.Message{Type: "update_status", Status: "failed", Error: "desktop unavailable"})
						}
					} else if ctrl := tokens.control; ctrl != nil {
						ctrl.confirmIdle(m.RequestID)
					} else if validID.MatchString(m.RequestID) && !operations.health(false).Busy {
						fmt.Fprintln(tokens.output(), "SKIFF_UPDATE idle", conn.generation, m.RequestID)
					}
				}
				return true
			}
			if m.Type == "worker_workspace_cleanup" && c.shared != nil && validID.MatchString(m.WorkerID) {
				if err := queue.cleanSharedWorkspace(child, m, tokens.get()); err != nil {
					log.Printf("workspace cleanup deferred: %v", err)
				}
				return true
			}
			if m.Type == "retire_skill" && m.UserID == c.UserID {
				cache.retire(m.SkillID, m.Version)
				return true
			}
			return operations.handle(m)
		},
	})
}
func main() {
	detached := flag.Bool("desktop-control", false, "use authenticated detached desktop control")
	probe := flag.Bool("probe-agents", false, "scan supported local Agent CLIs")
	probeLocalOnly := flag.Bool("probe-local-only", false, "with -probe-agents, scan local metadata without running Agent CLIs")
	file := flag.String("config", "", "path to local JSON config")
	cacheRoot := flag.String("skill-cache-root", "", "inspect local desktop node-state caches without connecting to a server")
	clearCache := flag.Bool("skill-cache-clear", false, "with -skill-cache-root, remove safe unused skill versions")
	action := flag.String("local-cli", "", "local Server action: install, update, login, probe or enable")
	cli := flag.String("agent", "", "managed Agent for -local-cli")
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
	c, err := parseConfig(*file)
	if err != nil {
		log.Fatal(err)
	}
	token := os.Getenv("SKIFF_TOKEN")
	_ = os.Unsetenv("SKIFF_TOKEN")
	if *action != "" {
		if err := c.localCLI(context.Background(), *action, *cli, token); err != nil {
			log.Fatal(err)
		}
		return
	}
	if token == "" {
		log.Fatal("SKIFF_TOKEN required")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()
	samples := &nodeTelemetry{}
	// Detect once before the first connection; reconnects and heartbeats
	// reuse the same local system metadata without executing commands.
	cachedOSVersion()
	tokens := newTokenSource(token)
	if c.DeviceType == "server" || c.DeviceType == "desktop" && filepath.Base(filepath.Dir(c.StateDir)) == "node-state" && filepath.Base(c.StateDir) == c.UserID {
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
	if *detached {
		if tokens.local.DeviceType != "desktop" {
			log.Fatal("detached control requires a desktop profile")
		}
		ctrl, err := listenDesktop(tokens, cancel)
		if err != nil {
			log.Fatal("desktop control unavailable")
		}
		defer ctrl.close()
	} else {
		go func() {
			tokens.read(os.Stdin)
			if c.DeviceType == "desktop" && (c.SelfUpdate || os.Getenv("PAICO_MANAGED_HOME") != "") {
				cancel()
			}
		}()
	}
	for ctx.Err() == nil {
		if err = connectWithTokens(ctx, c, tokens, samples, host.WorkLoad); err != nil && ctx.Err() == nil {
			if deviceRevoked(err) {
				fmt.Fprintln(tokens.output(), "SKIFF_REVOKED")
				return
			}
			if ctrl := tokens.control; ctrl != nil && ctrl.draining.Load() {
				return
			}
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
