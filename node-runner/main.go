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
	"unicode"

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
	files               *localFiles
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
	c.files = newLocalFiles()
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

// Receiving files has a separate, stricter boundary than starting a process.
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

func resolveTaskDir(c config, j protocol.Job) (string, string, error) {
	target := taskTarget(j)
	home, err := os.UserHomeDir()
	if err != nil {
		return "", target, err
	}
	if target == "" {
		target = home
	}
	if len(target) > 2048 || !filepath.IsAbs(target) || strings.IndexFunc(target, unicode.IsControl) >= 0 || strings.HasPrefix(filepath.ToSlash(target), "//") || slices.Contains(strings.Split(filepath.ToSlash(target), "/"), "..") || runtime.GOOS == "windows" && strings.Contains(strings.TrimPrefix(target, filepath.VolumeName(target)), ":") {
		return "", target, os.ErrInvalid
	}
	actual, err := filepath.EvalSymlinks(target)
	if err != nil {
		return "", target, err
	}
	info, err := os.Stat(actual)
	if err != nil {
		return "", target, err
	}
	if !info.IsDir() || inside(canonicalProjectPath(c.StateDir), actual) || c.toolbox != nil && inside(canonicalProjectPath(c.toolbox.root), actual) {
		return "", target, os.ErrInvalid
	}
	for _, name := range []string{".ssh", ".aws", ".gnupg", "Library/Keychains", ".local/share/keyrings"} {
		root := filepath.Join(home, name)
		if inside(root, target) || inside(canonicalProjectPath(root), actual) {
			return "", target, os.ErrInvalid
		}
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
			tools := "read,edit,write,grep,find,ls"
			if paths == nil {
				tools = "read,edit,write,bash,grep,find,ls"
			}
			args = append(piFlags, "--mode", "json", "--print", "--tools", tools)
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
		if paths == nil {
			return codexArguments(j, prompt, "--sandbox", "danger-full-access", "-c", `approval_policy="never"`)
		}
		return codexArguments(j, prompt, "--sandbox", "workspace-write", "-c", "sandbox_workspace_write.writable_roots=[]", "-c", "project_root_markers=[]")
	case "claude":
		args = []string{"--print", "--output-format", "stream-json", "--verbose"}
		if paths == nil {
			args = append(args, "--dangerously-skip-permissions")
		} else {
			args = append(args, "--permission-mode", "default")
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
		if paths == nil {
			args = append(args, "--approval-mode", "yolo")
			if j.Engine == "qwen" {
				args = append(args, "--sandbox", "false")
			}
		} else if j.Engine == "qwen" {
			backend := "false"
			if runtime.GOOS == "darwin" {
				backend = "sandbox-exec"
			}
			args = append(args, "--safe-mode", "--approval-mode", "default", "--sandbox", backend)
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
			args = append(args, "--dangerously-skip-permissions")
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
			args = []string{"--output-format", "json"}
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
	*host.Connection
}

func (c *connection) finishWorker(id, status, summary string) {
	c.finishWorkerReport(id, status, summary, nil, nil)
}

func (c *connection) finishWorkerReport(id, status, summary string, report *reportSpool, failure *protocol.WorkerFailure, mode ...string) {
	frame := protocol.Message{WorkerID: id, Status: status, Log: summary, Failure: failure}
	if len(mode) > 0 && mode[0] != "" {
		frame.Payload, _ = json.Marshal(map[string]string{"isolation_mode": mode[0]})
	}
	if report != nil && status != "canceled" {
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
	var cwd string
	var report *reportSpool
	var failure *protocol.WorkerFailure
	var workspace sharedWorkspace
	failures := 0
	if conn.starts != nil {
		count, _ := conn.starts.Load(task)
		failures, _ = count.(int)
	}
	paths := newCloudPathBoundary(c, workspace)
	finish := func(status, reason string) {
		terminal = true
		if status == "failed" && failure != nil && (failure.Code == "agent_start_failed" || failure.Code == "agent_not_installed" || failure.Code == "agent_unhealthy") && failures < 3 && conn.starts != nil {
			conn.starts.Store(task, failures+1)
			if failures+1 >= 3 {
				reason = circuitBroken
			}
		}
		conn.finishWorkerReport(j.ID, status, protocol.BoundWorkerSummary(reason), report, failure, workspace.mode)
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
	if conn.Connection != nil && !conn.NativeAllowed(j) {
		failCode("device_update_required", 0)
		return
	}
	if j.LegacyDelivery != "" {
		fail("unsupported delivery mode")
		return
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
	_, rules, err := routerContextFor(c, withSecrets)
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
		cwd = workspace.work
		if err == nil && box == nil {
			defer workspace.close()
		}
	} else {
		stage = "directory"
		cwd, target, err = resolveTaskDir(c, j)
	}
	if err != nil {
		// A tenant cannot select or authorize a different host directory.
		// Cloud workspace setup failures are terminal, not local setup cards.
		if c.shared != nil {
			failCode("invalid_directory", 0)
			return
		}
		if errors.Is(err, os.ErrPermission) || os.IsNotExist(err) {
			diagnose("worker_directory", "invalid_directory", 0)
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
	project := nativeProject{dir: cwd}
	binding := ""
	if c.shared == nil {
		if j.Engine == "agy" {
			project.agyNew = true
			// A new project may have been registered between turns.
			if saved.Binding == "" || saved.Binding != project.binding(j.Engine) {
				project.agyProjectID = agyProject(cwd, managedHome())
			}
		}
		binding = project.binding(j.Engine)
		if binding == "" || promptJob.SessionRef != "" && saved.Binding != binding {
			fail(unrecoverableSession)
			return
		}
		userHome, _ := os.UserHomeDir()
		promptJob.Task += fmt.Sprintf("\nDevice user_home: %q. Working directory: %q. Changes are immediate; shell ~ may refer to a managed profile.", userHome, cwd)
		if j.Engine == "gemini" {
			agentEnv = withEnv(agentEnv, "GEMINI_SANDBOX", "false")
		}
		if e.managed == "agy" {
			help, err := managedCommand(ctx, e, "--help")
			if err != nil || !strings.Contains(help, "--dangerously-skip-permissions") || !strings.Contains(help, "--new-project") || !strings.Contains(help, "--input-format") {
				fail("当前 Agy 不支持非交互执行或流式输入，请更新后重试")
				return
			}
		}
	}
	stage = "launch"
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
			cmd = sharedCommand(stepCtx, c, e.Executable, args, files, cwd)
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
		cmd.Dir = cwd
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
	if c.shared == nil && (existingProjectDir(target) != cwd || project.binding(j.Engine) != binding) {
		fail(unrecoverableSession)
		return
	}
	err, cleanupErr := injection.run(cmd, box, func() {
		stage = "execute"
		if conn.starts != nil {
			conn.starts.Delete(task)
		}
		conn.liveProgress.running(j.ID)
	})
	result.flush()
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
		if q := paths.permissionQuestion(result.redactCredentials(diagnostics), cwd); q != nil {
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
	finish("succeeded", summary)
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
			Control      string       `json:"control"`
			Token        string       `json:"token"`
			UpdateStatus string       `json:"update_status"`
			ConnectionID string       `json:"connection_id"`
			RequestID    string       `json:"request_id"`
			CacheID      string       `json:"cache_id"`
			CacheAction  string       `json:"cache_action"`
			ToolboxID    string       `json:"toolbox_id"`
			Files        *fileRequest `json:"files"`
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
			if update.Files != nil {
				t.handleFiles(*update.Files)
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
	registration.NativeExecution = c.shared == nil
	if c.checkRuntime(ctx) {
		registration.HostProtocol = protocol.HostProtocol
	}
	c.projectHome(&registration)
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
	registration.WorkerSteerSupported = true
	registration.MessageResources = c.shared == nil || c.shared.box != nil
	registration.ChatUploads = registration.MessageResources
	registration.ProbeAgentsSupported = c.shared == nil
	registration.RegisterModels = c.shared == nil && c.StateDir != ""
	registration.ManagedCLISupported = c.toolbox != nil
	registration.UserCLISupported = c.shared != nil
	registration.PiWorkerSupported = c.shared != nil && c.shared.box != nil && c.shared.box.manager.piWorker
	client, m, err := host.Dial(ctx, c.Server, token, registration)
	if err != nil {
		return err
	}
	conn := &connection{Connection: client, generation: m.ConnectionID, starts: &tokens.starts, discovery: c.discovery, secrets: store, progress: m.WorkerProgress, workerUsage: m.SupportsWorkerUsage}
	tokens.registered.Store(true)
	log.Printf("registered device %s (%s)", c.NodeID, strings.Join(names, ", "))
	child, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	operations := newDeviceOperations(child, c, token, conn)
	operations.telemetry = samples
	operations.output = tokens.output()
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
		Initial:  initial,
		Sample:   func(ctx context.Context) protocol.Message { return samples.nodeSnapshot(ctx, c, false) },
		Heartbeat: func(message protocol.Message) error {
			message.RunnerBusy = operations.health(false).Busy
			c.projectHome(&message)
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
