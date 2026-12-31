package main

import (
	"bufio"
	"bytes"
	"cmp"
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
	files               *localFiles
	discovery           *agentDiscovery
	workerIdle          time.Duration
	workerLimit         time.Duration
	toolbox             *toolbox
	web                 *host.WebTools
	agyModels           *agyModelsCache
	Server              string            `json:"server"`
	UserID              string            `json:"user_id"`
	NodeID              string            `json:"node_id"`
	Name                string            `json:"name"`
	StateDir            string            `json:"state_dir"`
	MaxWorkLoadPercent  *int              `json:"max_work_load_percent,omitempty"`
	Engines             map[string]engine `json:"engines"`
	DeviceType          string            `json:"device_type,omitempty"`
	ReceivedDir         string            `json:"received_dir,omitempty"`
	VNCAddr             string            `json:"vnc_addr,omitempty"`
	EnableRemoteDesktop bool              `json:"enable_remote_desktop,omitempty"`
	DisableTerminal     bool              `json:"disable_terminal,omitempty"`
}

func hash(b []byte) string { sum := sha256.Sum256(b); return hex.EncodeToString(sum[:]) }

var validID = regexp.MustCompile("^[a-f0-9]{32}$")
var validHash = regexp.MustCompile("^[a-f0-9]{64}$")
var nodeID = regexp.MustCompile("^[A-Za-z0-9_-]{1,64}$")

const maxSkill = 1 << 20

func parseConfig(path string) (config, error) {
	var c config
	f, err := os.Open(path)
	if err != nil {
		return c, err
	}
	defer f.Close()
	d := json.NewDecoder(f)
	d.DisallowUnknownFields()
	// Accept the retired whitelist only at the legacy config boundary.
	if err = d.Decode(&struct {
		*config
		Ignored json.RawMessage `json:"allowed_repos"`
	}{config: &c}); err != nil {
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
	if runtime.GOOS != "linux" || c.DeviceType == "desktop" {
		if err = os.MkdirAll(c.StateDir, 0700); err != nil {
			return c, err
		}
		c.StateDir, err = filepath.EvalSymlinks(c.StateDir)
		if err != nil {
			return c, err
		}
		c.toolbox = newToolbox(c.StateDir)
	}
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

func (c config) workerWorkspacesDir(home string) string {
	for _, root := range []string{filepath.Clean(protocol.ExpandDeviceHome(strings.TrimSpace(os.Getenv(host.WorkspacesEnv)), home)), filepath.Join(home, ".paico", "workspaces")} {
		if !filepath.IsAbs(root) || strings.IndexFunc(root, unicode.IsControl) >= 0 || unsafeRepo(c, root) {
			continue
		}
		// A new root can still alias session storage through an existing parent.
		base := root
		for filepath.Dir(base) != base {
			if _, err := os.Lstat(base); !os.IsNotExist(err) {
				break
			}
			base = filepath.Dir(base)
		}
		if real := existingProjectDir(base); real != "" {
			actual := filepath.Join(real, strings.TrimPrefix(root, base))
			if !unsafeRepo(c, actual) {
				return actual
			}
		}
	}
	return ""
}

func resolveTaskDir(c config, j protocol.Job) (string, string, error) {
	target := taskTarget(j)
	home, err := os.UserHomeDir()
	if err != nil {
		return "", target, err
	}
	if target == "" {
		root, key := c.workerWorkspacesDir(home), host.TaskKey(j)
		if root == "" || !validID.MatchString(key) {
			return "", "", os.ErrInvalid
		}
		if err := os.MkdirAll(root, 0700); err != nil {
			return "", "", err
		}
		dir, err := host.ManagedDirectory(root, true, key)
		if err != nil {
			return "", "", err
		}
		defer dir.Close()
		info, err := dir.Stat(".")
		if err != nil || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
			return "", "", os.ErrPermission
		}
		target = filepath.Join(root, key)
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

func codexArguments(j protocol.Job) []string {
	// --sandbox belongs to exec, not the resume subcommand.
	if j.Permission != "" && j.Permission != "danger-full-access" {
		return []string{"app-server", "--listen", "stdio://"}
	}
	args := []string{"exec", "--sandbox", "danger-full-access"}
	if j.SessionRef != "" {
		args = append(args, "resume", j.SessionRef)
	}
	args = append(args, "--skip-git-repo-check", "--json")
	args = append(args, "-c", `approval_policy="never"`)
	if j.Model != "" {
		args = append(args, "-m", j.Model)
	}
	if j.Provider != "" {
		args = append(args, "-c", "model_provider="+strconv.Quote(j.Provider))
	}
	// Omission inherits the user's Codex fast preference even for standard jobs.
	tier := "default"
	if protocol.ModelSpeed(j.Speed) == "fast" {
		tier = "fast"
	}
	args = append(args, "-c", "service_tier="+strconv.Quote(tier))
	if effort := codexThinking(j.Thinking); effort != "" {
		args = append(args, "-c", "model_reasoning_effort="+strconv.Quote(effort))
	}
	return append(args, "-")
}

var piFlags = []string{"--no-approve", "--no-extensions", "--no-mcp", "--no-skills", "--no-prompt-templates", "--no-context-files", "--no-themes"}

func workerPrompt(j protocol.Job, skills []string) string {
	preamble := ""
	for i, f := range skills {
		s := j.Skills[i]
		preamble += fmt.Sprintf("Skill %s@%d (%s): %s; reference: %s\n", s.ID, s.Version, s.Name, s.Description, f)
	}
	return preamble + j.Task
}

func executionArguments(j protocol.Job, e engine, discovery ...modelDiscovery) []string {
	var args []string
	switch j.Engine {
	case "pi-agent", "opencode":
		if j.Engine == "pi-agent" {
			args = append(piFlags, "--mode", "json", "--print", "--tools", "read,edit,write,bash,grep,find,ls")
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
		return codexArguments(j)
	case "claude":
		args = []string{"--print", "--output-format", "stream-json", "--verbose"}
		if j.Permission == "" || j.Permission == "bypassPermissions" {
			args = append(args, "--dangerously-skip-permissions")
		} else {
			args = append(args, "--permission-mode", j.Permission, "--input-format", "stream-json", "--permission-prompt-tool", "stdio")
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
		args = []string{"--output-format", "stream-json", "--approval-mode", "yolo"}
		if j.Engine == "qwen" {
			args = append(args, "--sandbox", "false")
		}
		if j.SessionRef != "" {
			args = append(args, "--resume", j.SessionRef)
		}
		if j.Model != "" {
			args = append(args, "--model", j.Model)
		}
		return args
	case "agy":
		args = []string{"--output-format", "stream-json", "--dangerously-skip-permissions"}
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
		return append(args, "--input-format=stream-json")
	case "copilot", "cursor", "kimi":
		switch j.Engine {
		case "copilot":
			args = []string{"--output-format", "json"}
		case "cursor":
			args = []string{"--output-format", "stream-json"}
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
		switch j.Engine {
		case "cursor":
			return append(args, "-p")
		case "kimi":
			if e.managed != "" {
				return append(args, "-p", "--stdin")
			}
		}
		return args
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
	return args
}

type connection struct {
	permissions  sync.Map
	starts       *sync.Map
	generation   string
	secrets      *devicesecrets.Store
	liveProgress liveProgressStore
	discovery    *agentDiscovery
	progress     bool
	workerUsage  bool
	*host.Connection
}

func (c *connection) finishWorkerReport(job *protocol.Job, status, summary string, report *reportSpool, failure *protocol.WorkerFailure) {
	frame := protocol.Message{WorkerID: job.ID, DecisionID: job.AttemptID(), Status: status, Log: summary, Failure: failure}
	c.liveProgress.remove(job.ID)
	if report != nil && status != "canceled" {
		if report.err == nil {
			// Transfer the spool, including any private spill file, to the ACK queue.
			owned := *report
			*report = reportSpool{}
			c.FinishWorkerReport(frame, owned.section(0, owned.size), owned.reset)
			return
		}
		frame.ReportUnavailable = true
	}
	c.FinishWorker(frame)
}

func (c *connection) questionWorker(id, decision string, q *protocol.WorkerQuestionPayload) {
	c.liveProgress.phase(id, "waiting_user", q.Title+": "+q.Summary)
	c.QuestionWorker(id, decision, q)
}

func (c *connection) heartbeat(m protocol.Message) error {
	_, err := c.sendHeartbeat(m, nil)
	return err
}

const (
	circuitBroken        = "执行器连续启动失败 3 次，任务已熔断 (circuit broken)"
	retryWithCredentials = "请确认执行条件后重新提交，凭据不会保留"
)

func runJobStarted(ctx context.Context, c config, cache *cache, conn *connection, j protocol.Job, steps *workerSteps) (question *protocol.WorkerQuestionPayload) {
	if j.UserID != c.UserID || j.NodeID != c.NodeID || !validID.MatchString(j.ID) {
		return
	}
	task := host.TaskKey(j)
	lock, err := lockWorker(c.StateDir, task)
	if err != nil {
		f := protocol.ExecutionFailure("stale_lock_conflict", 0, false).WithDiagnostics(protocol.WorkerDiagnostics{Stage: "preflight"})
		conn.finishWorkerReport(&j, "failed", f.Reason, nil, f)
		return
	}
	defer lock.Close()
	conn.liveProgress.phase(j.ID, "skills", "正在准备任务和技能")
	started := time.Now()
	terminal := false
	defer func() {
		if terminal {
			cleanupWorkerSessions(c, j.ID)
			cache.releaseWorkerSkills(j.ID)
		}
	}()
	var report *reportSpool
	failures := 0
	if conn.starts != nil {
		count, _ := conn.starts.Load(task)
		failures, _ = count.(int)
	}
	stage := "preflight"
	var facts protocol.WorkerDiagnostics
	var processExit int
	diagnose := func(event, code string, exit int) {
		line := fmt.Sprintf("event=%s stage=%s class=%s worker_id=%s elapsed_ms=%d", event, stage, code, j.ID, time.Since(started).Milliseconds())
		if facts.ProcessExitCode != nil || exit != 0 {
			line += fmt.Sprintf(" exit_code=%d", exit)
		}
		log.Print(line)
		// Desktop consumes stderr. Retain only the latest bounded, path-free diagnostic.
		if c.DeviceType == "desktop" {
			if err := writePrivateFile(c.StateDir, filepath.Join(c.StateDir, event+".log"), []byte(line+"\n")); err != nil {
				log.Printf("worker diagnostic unavailable: %T", err)
			}
		}
	}
	// Every failure carries its cause. The optional display text preserves
	// a bounded conclusion for older clients, never input to classification.
	fail := func(f *protocol.WorkerFailure, detail string) {
		terminal = true
		if context.Cause(ctx) == context.DeadlineExceeded {
			f = protocol.ExecutionFailure("execution_timeout", 0, false)
			detail = ""
		} else if ctx.Err() == context.Canceled && f.Code != "agent_auth_expired" {
			f = protocol.ExecutionFailure("execution_canceled", 0, false)
			stage = "cancel"
			detail = ""
		}
		if (f.Code == "agent_start_failed" || f.Code == "agent_not_installed" || f.Code == "agent_unhealthy") && failures < 3 && conn.starts != nil {
			conn.starts.Store(task, failures+1)
			if failures+1 >= 3 {
				detail = circuitBroken
			}
		}
		if f.ExitCode == 0 && facts.ProcessExitCode != nil {
			f.ExitCode = processExit
		}
		facts.Stage = stage
		facts.ElapsedMS = time.Since(started).Milliseconds()
		f.WithDiagnostics(facts)
		diagnose("worker_failure", f.Code, f.ExitCode)
		if f.Code == "execution_canceled" {
			conn.finishWorkerReport(&j, "canceled", f.Reason, nil, f)
			return
		}
		if detail == "" {
			detail = f.Reason
		}
		conn.finishWorkerReport(&j, "failed", protocol.BoundWorkerSummary(detail), report, f)
	}
	if conn.Connection != nil && !conn.NativeAllowed(j) {
		fail(protocol.ExecutionFailure("device_update_required", 0, false), "")
		return
	}
	if j.LegacyDelivery != "" {
		fail(protocol.ExecutionFailure("device_update_required", 0, false), "unsupported delivery mode")
		return
	}
	if failures >= 3 {
		fail(protocol.ExecutionFailure("agent_start_failed", 0, false), circuitBroken)
		return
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
		// Internal Pi jobs require a managed Host, never a physical adapter.
	} else {
		e, ok = resolveExecutionEngine(c, j.Engine)
	}
	if !ok {
		code := "agent_not_installed"
		if c.toolbox != nil && protocol.ManagedCLI(j.Engine) && c.toolbox.probe(ctx, j.Engine, true, nil).Found {
			code = "agent_unhealthy"
		} else if path := c.Engines[j.Engine].Executable; path != "" {
			if _, err := os.Stat(path); err == nil {
				code = "agent_start_failed"
			}
		}
		fail(protocol.ExecutionFailure(code, 0, false), "")
		return
	}
	var interactive bool
	if j.Permission != "" {
		modes := e.permissionModes(ctx, managedVersion(ctx, e))
		if !protocol.HasPermission(modes, j.Permission) {
			fail(protocol.ExecutionFailure("permission_unavailable", 0, false), "native permission unavailable")
			return
		}
		interactive = j.Permission != modes[0].Key
	}
	withSecrets := len(j.SecretRefs) > 0
	if len(j.Skills) > 50 {
		fail(protocol.ExecutionFailure("skill_unavailable", 0, false), "too many skills")
		return
	}
	speed := protocol.ModelSpeed(j.Speed)
	if (j.Thinking != "" && !protocol.ValidThinkingLevel(j.Thinking)) || !validModelArg(j.Model) ||
		((j.Provider != "" || j.Thinking != "" || speed == "fast") && !c.workerModelReady(j)) ||
		(speed != "standard" && (j.Engine != "codex" || speed != "fast" || j.Provider == "")) {
		fail(protocol.ExecutionFailure("model_unavailable", 0, false), "")
		return
	}
	if steps == nil || steps.current.commandID == "" {
		if err := conn.StartWorker(j.ID, "", j.AttemptID()); err != nil {
			return
		}
	}
	ctx, cancel := context.WithTimeout(ctx, cmp.Or(c.workerLimit, host.WorkerMaxDuration))
	defer cancel()
	ctx, expire := context.WithCancelCause(ctx)
	defer expire(nil)
	if conn.progress {
		_ = conn.SendWorker(protocol.Message{Type: "worker_progress", WorkerID: j.ID, DecisionID: j.AttemptID(), Status: "skills"})
	}
	files, err := cache.holdWorkerSkills(ctx, j)
	if err != nil {
		fail(protocol.ExecutionFailure("skill_unavailable", 0, false), "skill retrieval or integrity verification failed")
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
	cwd, target, err := resolveTaskDir(c, j)
	if err != nil {
		if errors.Is(err, os.ErrPermission) || os.IsNotExist(err) {
			diagnose("worker_directory", "invalid_directory", 0)
			if withSecrets {
				fail(protocol.ExecutionFailure("invalid_directory", 0, false), retryWithCredentials)
				return
			}
			// An invalid directory on a later decision cannot manufacture
			// a new pre-launch marker after a real session record was lost.
			if sessionEngine && resume && !fresh && (refErr != nil || saved.Engine == "" || saved.PreLaunch && !firstLaunch) {
				fail(protocol.ExecutionFailure("execution_interrupted", 0, false), unrecoverableSession)
				return
			}
			if err := savePreLaunchSession(c, j.ID, j.Engine); err != nil {
				fail(protocol.ExecutionFailure("execution_interrupted", 0, false), "task session persistence failed")
				return
			}
		}
		if errors.Is(err, os.ErrPermission) {
			fail(protocol.ExecutionFailure("workspace_permission_denied", 0, false), "")
			return
		}
		if os.IsNotExist(err) {
			return directoryDecision(target)
		}
		fail(protocol.ExecutionFailure("invalid_directory", 0, false), "")
		return
	}
	agentEnv := safeEnv()
	if c.toolbox != nil && protocol.ManagedCLI(j.Engine) {
		agentEnv = managedEnv(e)
	}
	home := e.home
	if isolatedCLI(j.Engine) && e.managed == "" {
		home, err = localAccountHome(c, j.ID, j.Engine)
		defer removeProfile(workerSessionDir(c, j.ID), j.Engine)
		if err != nil {
			fail(protocol.ExecutionFailure("agent_unhealthy", 0, false), "task login preparation failed")
			return
		}
		agentEnv = withCLIKeys(withEnv(localProcessEnv(agentEnv), "HOME", home), j.Engine)
		agentEnv = withEnv(agentEnv, "USERPROFILE", home)
	}
	agentEnv, temp, err := c.sessionEnv(agentEnv, j.BotID, j.SessionID, j.CacheID)
	if err != nil {
		fail(protocol.ExecutionFailure("workspace_unavailable", 0, false), "worker cache unavailable")
		return
	}
	if temp != nil {
		defer temp.Close()
	}
	promptJob := j
	instruction, cleanup, err := host.WorkerDocument(j.Task, temp)
	if err != nil {
		fail(protocol.ExecutionFailure("workspace_unavailable", 0, false), "task document unavailable")
		return
	}
	defer cleanup()
	promptJob.Task = instruction
	taskText, err := c.sessionStore().WorkerTask(promptJob)
	if err != nil {
		fail(protocol.ExecutionFailure("image_unavailable", 0, false), "")
		return
	}
	promptJob.Task = taskText
	baseTask := workerPrompt(promptJob, files)
	// Resume only from the runner-owned record for this worker, never an
	// arbitrary remote-supplied CLI argument.
	promptJob.SessionRef = ""
	if sessionEngine && resume && !firstLaunch && !fresh {
		// Resume only by the exact runner-owned ID. Never consult a private
		// transcript and never fall back to launching the job again.
		promptJob.SessionRef = saved.Ref
		if refErr != nil || !sessionIDPattern.MatchString(saved.Ref) || j.SessionRef != "" && j.SessionRef != saved.Ref {
			fail(protocol.ExecutionFailure("execution_interrupted", 0, false), unrecoverableSession)
			return
		}
	}
	project := nativeProject{dir: cwd}
	if j.Engine == "agy" {
		project.agyNew = true
		// A new project may have been registered between turns.
		if saved.Binding == "" || saved.Binding != project.binding(j.Engine) {
			project.agyProjectID = agyProject(cwd, managedHome())
		}
	}
	binding := project.binding(j.Engine)
	if binding == "" || promptJob.SessionRef != "" && saved.Binding != binding {
		fail(protocol.ExecutionFailure("execution_interrupted", 0, false), unrecoverableSession)
		return
	}
	userHome, _ := os.UserHomeDir()
	agentEnv = withEnv(agentEnv, host.WorkspacesEnv, c.workerWorkspacesDir(userHome))
	if j.Engine == "gemini" {
		agentEnv = withEnv(agentEnv, "GEMINI_SANDBOX", "false")
	}
	if e.managed == "agy" {
		help, err := managedCommand(ctx, e, "--help")
		if err != nil || !strings.Contains(help, "--dangerously-skip-permissions") || !strings.Contains(help, "--new-project") || !strings.Contains(help, "--input-format") {
			fail(protocol.ExecutionFailure("agent_update_required", 0, false), "当前 Agy 不支持非交互执行或流式输入，请更新后重试")
			return
		}
	}
	var d modelDiscovery
	if j.Engine == "agy" {
		d = c.agyModels.executionDiscovery(e.Executable)
	}
	if c.toolbox != nil {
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

launchStep:
	stage, facts = "preflight", protocol.WorkerDiagnostics{}
	stepCtx, err := steps.begin(ctx, &j)
	if err != nil {
		conn.Untrack(j.ID)
		if !errors.Is(err, context.Canceled) {
			_ = conn.CloseWorkerConnection()
		}
		return
	}
	history := j.ResumeHistory
	if promptJob.SessionRef != "" && saved.Answers > 0 && saved.Answers <= len(history) {
		history = history[saved.Answers:]
	}
	decisions, remove, err := host.WorkerDocument(decisionContext(history), temp)
	if err != nil {
		fail(protocol.ExecutionFailure("confirmation_unavailable", 0, false), "decision document unavailable")
		return
	}
	defer remove()
	prompt := decisions
	if promptJob.SessionRef == "" {
		prompt = baseTask
		if decisions != "" {
			prompt += "\n" + decisions
		}
	}
	var injection secretInjection
	if withSecrets {
		injection.items, err = conn.secrets.Resolve(j.BotID, j.SecretRefs)
		if err != nil {
			fail(protocol.ExecutionFailure("secret_unavailable", 0, false), "本机密钥不存在或未授权")
			return
		}
		defer injection.close()
		injection.matcher = devicesecrets.NewMatcher(injection.items)
	}
	args := executionArguments(promptJob, e, d)
	if e.managed == "pi-agent" {
		args, agentEnv = c.piWeb(args, agentEnv)
	}
	if j.Engine == "agy" {
		args = project.agyArguments(args, promptJob.SessionRef)
	}
	if firstLaunch {
		firstLaunch = false
		if err := consumePreLaunchSession(c, j.ID); err != nil {
			fail(protocol.ExecutionFailure("execution_interrupted", 0, false), "task session persistence failed")
			return
		}
	}
	if j.Engine == "agy" {
		home = managedHome()
		if _, err := readAgyProfile(home); err != nil {
			fail(protocol.ExecutionFailure("agent_not_logged_in", 0, false), "Agy 登录资料无效")
			return
		}
	}
	result := newWorkerSummary(j.Engine, agentEnv, cache.bearer())
	defer result.closeReports()
	result.outcome.cwd = cwd
	result.injected = injection.matcher
	if !withSecrets && sessionEngine && promptJob.SessionRef == "" {
		result.persistSession = func(ref string) error {
			return saveWorkerSession(c, j.ID, j.Engine, ref, saved.Usage, binding, len(j.ResumeHistory))
		}
	}
	if home != "" {
		result.secrets = append(result.secrets, cliSecrets(home, j.Engine)...)
	}
	if e.home != "" || isolatedCLI(j.Engine) || j.Engine == "agy" {
		result.profileHome = home
	}
	if j.Engine == "kimi" && e.managed == "" {
		result.sessionRef = progressFirst(promptJob.SessionRef, j.ID)
	}
	processCtx, stopProcess := context.WithCancel(stepCtx)
	defer stopProcess()
	cmd := exec.CommandContext(processCtx, e.Executable, e.commandArgs(args)...)
	if j.Engine == "agy" {
		frame, _ := json.Marshal(map[string]any{"event": "user", "message": map[string]string{"content": prompt}})
		cmd.Stdin = bytes.NewReader(append(frame, '\n'))
	} else {
		cmd.Stdin = strings.NewReader(prompt)
	}
	stage = "spawn"
	configureProcess(cmd)
	if err := inheritWorkerLock(cmd, lock); err != nil {
		fail(protocol.ExecutionFailure("stale_lock_conflict", 0, false), "")
		return
	}
	cmd.Dir = cwd
	cmd.Env = agentEnv
	cmd.WaitDelay = 5 * time.Second
	result.live = &progressObserver{injected: injection.matcher, store: &conn.liveProgress, id: j.ID, redact: result.redactCredentials}
	if conn.progress {
		result.firstOutput = func() {
			_ = conn.SendWorker(protocol.Message{Type: "worker_progress", WorkerID: j.ID, DecisionID: j.AttemptID(), Status: "output"})
		}
	}
	stderrProgress := &progressTextWriter{observer: &progressObserver{injected: injection.matcher, store: &conn.liveProgress, id: j.ID, redact: result.redactCredentials}}
	cmd.Stdout = result
	// The bounded stderr prefix is diagnostic input on failure only.
	var stderr boundedProbeOutput
	cmd.Stderr = &stderr
	if e.home == "" && !isolatedCLI(j.Engine) {
		cmd.Stderr = io.MultiWriter(&stderr, stderrProgress)
	}
	if conn.progress {
		_ = conn.SendWorker(protocol.Message{Type: "worker_progress", WorkerID: j.ID, DecisionID: j.AttemptID(), Status: "launch"})
	}
	conn.liveProgress.phase(j.ID, "launch", "正在启动执行器")
	var authOut, authErr agyAuthWatch
	if j.Engine == "agy" {
		authOut.stop, authErr.stop = cancel, cancel
		cmd.Stdout = io.MultiWriter(&authOut, cmd.Stdout)
		cmd.Stderr = io.MultiWriter(&stderr, &authErr)
	}
	if existingProjectDir(target) != cwd || project.binding(j.Engine) != binding {
		fail(protocol.ExecutionFailure("execution_interrupted", 0, false), unrecoverableSession)
		return
	}
	idle := cmp.Or(c.workerIdle, host.WorkerIdleTimeout)
	timer := time.AfterFunc(idle, func() { expire(context.DeadlineExceeded) })
	var session *nativeSession
	if interactive {
		session = &nativeSession{ctx: processCtx, cancel: stopProcess, job: promptJob, prompt: prompt, ask: func(live context.Context, detail string, turn bool) (bool, error) {
			if detail == "" || len(detail) > 1200 || result.redactCredentials(detail) != detail {
				return false, nil
			}
			return conn.requestPermission(live, j.ID, j.AttemptID(), detail, turn)
		}}
	}
	var stdoutBytes, stderrBytes byteCount
	cmd.Stdout = io.MultiWriter(&stdoutBytes, cmd.Stdout)
	cmd.Stderr = io.MultiWriter(&stderrBytes, cmd.Stderr)
	err, cleanupErr := injection.run(cmd, workerActivity{timer, idle}, session, func() {
		stage = "run"
		if conn.starts != nil {
			conn.starts.Delete(task)
		}
		conn.liveProgress.running(j.ID)
	})
	timer.Stop()
	result.flush()
	facts = protocol.WorkerDiagnostics{
		TerminalFrameSeen: result.terminalSeen, SummaryPresent: result.summary != "", ReportPresent: result.report != nil,
		StdoutBytes: int64(stdoutBytes), StderrBytes: int64(stderrBytes),
	}
	if cmd.ProcessState != nil {
		processExit = cmd.ProcessState.ExitCode()
		facts.ProcessExitCode = &processExit
		facts.Signal = workerSignal(cmd.ProcessState)
	}
	if conn.workerUsage {
		if u := result.usage.snapshot(saved, len(j.ResumeHistory)); u != nil {
			_ = conn.SendWorker(protocol.Message{Type: "worker_usage", WorkerID: j.ID, Usage: u})
		}
	}
	if cleanupErr != nil {
		stage = "report"
		fail(protocol.ExecutionFailure("output_processing_failed", 0, false), "凭据清理或输出处理失败")
		return
	}
	if authOut.detected || authErr.detected {
		fail(protocol.ExecutionFailure("agent_auth_expired", 0, false), "")
		return
	}
	if withSecrets {
		result.live.finishDelta()
	}
	stderrProgress.flush()
	if result.sessionErr != nil {
		fail(protocol.ExecutionFailure("execution_interrupted", 0, false), "task session persistence failed")
		return
	}
	again := steps.again() && (ctx.Err() == nil || steps.q.ctx.Err() != nil)
	sessionRef := result.sessionRef
	if promptJob.SessionRef != "" && (sessionRef != "" || !again && (j.Engine == "codex" || j.Engine == "claude")) && sessionRef != promptJob.SessionRef {
		fail(protocol.ExecutionFailure("execution_interrupted", 0, false), unrecoverableSession)
		return
	}
	if sessionRef == "" {
		sessionRef = promptJob.SessionRef
	}
	if !withSecrets && sessionEngine && sessionRef != "" {
		if err := saveWorkerSession(c, j.ID, j.Engine, sessionRef, result.usage.baseline(), binding, len(j.ResumeHistory)); err != nil {
			fail(protocol.ExecutionFailure("execution_interrupted", 0, false), "task session persistence failed")
			return
		}
	}
	if again {
		if sessionEngine && !withSecrets && sessionRef != "" {
			promptJob.SessionRef = sessionRef
			saved.Ref, saved.Usage = sessionRef, result.usage.baseline()
			saved.Answers = len(j.ResumeHistory)
		}
		result.closeReports()
		injection.close()
		goto launchStep
	}
	conn.liveProgress.phase(j.ID, "finishing", "正在整理执行结果")
	exit := result.exitCode
	var process *exec.ExitError
	if errors.As(err, &process) {
		exit = process.ExitCode()
	}
	if ctx.Err() == nil {
		if session != nil && errors.Is(err, context.DeadlineExceeded) {
			fail(protocol.ExecutionFailure("approval_expired", 0, false), "")
			return
		}
		if session != nil && errors.Is(err, context.Canceled) {
			fail(protocol.ExecutionFailure("approval_unavailable", 0, false), "")
			return
		}
		if facts.Signal != "" {
			fail(protocol.ExecutionFailure("agent_signaled", processExit, false), "")
			return
		}
		if code := result.outcome.failure(); code != "" {
			fail(protocol.ExecutionFailure(code, exit, false), "")
			return
		}
		if result.blocked != nil {
			fail(result.blocked, "")
			return
		}
		failed := err != nil || result.failed || exit != 0 || result.summary == "" && result.question == nil
		if failed {
			if err != nil && process == nil {
				fail(protocol.ExecutionFailure("agent_start_failed", 0, false), "")
				return
			}
			// A final adapter error wins over older tool diagnostics. Stderr
			// is bounded and considered only after a real terminal failure.
			diagnostic := result.redactCredentials(result.failureDiagnostic)
			code := failedOperationCode(diagnostic)
			if code == "" {
				code = failedOperationCode(result.redactCredentials(stderr.buf.String()))
			}
			if code == "" && diagnostic == "" {
				code = result.lastToolPermission
			}
			if withSecrets && (code == "access_denied" || code == "workspace_permission_denied") {
				fail(protocol.ExecutionFailure(code, exit, false), retryWithCredentials)
				return
			}
			if code == "" && result.failed && result.exitCode == 0 {
				code = "turn_failed"
			}
			if exit != 0 && result.summary != "" {
				report = result.report
				if code == "" {
					code = "agent_exit_nonzero"
				}
				if protocol.WorkerSummaryFailure(result.summary) != "" && protocol.SafeFailureConclusion(result.summary) {
					fail(protocol.ExecutionFailure(code, exit, false), fmt.Sprintf("Exit code: %d\n%s", exit, result.summary))
					return
				}
			}
			if code != "" {
				fail(protocol.ExecutionFailure(code, exit, false), "")
				return
			}
		}
		if j.Engine == "codex" && !result.terminalSeen && err == nil && !result.failed && exit == 0 {
			stage = "parse"
			fail(protocol.ExecutionFailure(result.parseCode(), 0, false), "")
			return
		}
		if result.summary != "" && protocol.WorkerSummaryFailure(result.summary) != "" {
			report = result.report
			if protocol.SafeFailureConclusion(result.summary) {
				fail(protocol.ExecutionFailure(failedOperationCode(result.summary), protocol.WorkerExitCode(result.summary), false), result.summary)
			} else {
				fail(protocol.ExecutionFailure("execution_failed", protocol.WorkerExitCode(result.summary), false), "")
			}
			return
		}
		if result.blockedReason != "" {
			fail(protocol.ExecutionFailure("confirmation_unavailable", 0, false), result.blockedReason)
			return
		}
		if q := result.question; q != nil {
			// A durable decision may start a new step. A completed process
			// cannot receive a permission response, even if it printed JSON.
			if q.Kind == "permission" {
				fail(protocol.ExecutionFailure("approval_unavailable", exit, false), "")
				return
			}
			if !failed {
				if withSecrets {
					fail(protocol.ExecutionFailure("confirmation_unavailable", 0, false), retryWithCredentials)
					return
				}
				q.SessionRef = sessionRef
				return q
			}
		}
	}
	if exit != 0 {
		fail(protocol.ExecutionFailure("agent_exit_nonzero", exit, false), fmt.Sprintf("agent exited unsuccessfully (code %d)", exit))
		return
	}
	if ctx.Err() != nil || err != nil || result.failed {
		fail(protocol.ExecutionFailure("turn_failed", 0, false), "")
		return
	}
	summary := strings.TrimSpace(result.summary)
	if summary == "" {
		stage = "parse"
		fail(protocol.ExecutionFailure(result.parseCode(), 0, false), "")
		return
	}
	report = result.report
	terminal = true
	conn.finishWorkerReport(&j, "succeeded", protocol.BoundWorkerSummary(summary), report, nil)
	return
}

type byteCount int64

func (n *byteCount) Write(p []byte) (int, error) { *n += byteCount(len(p)); return len(p), nil }

// Only bytes from the child count, including partial lines and protocol heartbeats.
type workerActivity struct {
	timer *time.Timer
	idle  time.Duration
}

func (a workerActivity) Write(p []byte) (int, error) {
	if len(p) > 0 {
		a.timer.Reset(a.idle)
	}
	return len(p), nil
}

type tokenSource struct {
	control     *desktopControl
	starts      sync.Map
	registered  atomic.Bool
	local       config
	desktop     atomic.Pointer[connection]
	current     atomic.Value
	updates     chan struct{}
	maintenance *desktopCacheMaintenance
	workers     *workerQueue // owned by the authenticated reconnect loop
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
			if c := t.desktop.Load(); c != nil && t.local.SelfUpdate && update.UpdateStatus != "" && c.generation == update.ConnectionID {
				_ = c.Send(protocol.Message{Type: "update_status", Status: update.UpdateStatus, RequestID: update.RequestID})
			}
			if update.CacheID != "" {
				t.respondCacheMaintenance(update.CacheID, update.CacheAction)
			}
		}
	}
}
func connectWithTokens(ctx context.Context, c config, tokens *tokenSource, samples *nodeTelemetry, load host.LoadSample) error {
	// Register immediately with purely local metadata. Optional CLI queries
	// are deferred until the server acknowledges the connection.
	c.Name = registrationName(ctx, c)
	c.discovery = &agentDiscovery{box: c.toolbox}
	c.agyModels = &samples.agyModels
	registration := samples.nodeSnapshot(ctx, c, true)
	registration.NativeExecution = true
	if samples.runtime.prepare(ctx, &c) {
		registration.HostProtocol = protocol.HostProtocol
		registration.PiWebAccess = c.web != nil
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
	registration.WorkerPermissions = true
	registration.WorkerRuntimeV1 = true
	if q := tokens.workers; q != nil {
		q.conn.WorkerSnapshot(&registration)
	} else {
		registration.ActiveWorkerIDs = &[]string{}
	}
	registration.MessageResources = true
	registration.WorkerImages = true
	registration.ChatUploads = registration.MessageResources
	registration.SessionCache = registration.ChatUploads
	registration.SessionArtifacts = true
	registration.ProbeAgentsSupported = true
	registration.ManagedCLISupported = c.toolbox != nil
	client, m, err := host.Dial(ctx, c.Server, token, registration)
	if err != nil {
		return err
	}
	conn := &connection{Connection: client, generation: m.ConnectionID, starts: &tokens.starts, discovery: c.discovery, secrets: store, progress: m.WorkerProgress, workerUsage: m.SupportsWorkerUsage}
	tokens.registered.Store(true)
	log.Printf("registered device %s (%s)", c.NodeID, strings.Join(names, ", "))
	child, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	operations := newDeviceOperations(child, c, conn)
	operations.telemetry = samples
	operations.output = tokens.output()
	defer func() {
		cancel()
		conn.Close()
		wg.Wait()
		operations.wg.Wait()
		if m := tokens.maintenance; m != nil && tokens.workers == nil {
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
	queue := tokens.workers
	if m.WorkerRuntimeV1 {
		var previous *host.Connection
		if queue != nil {
			previous = queue.conn.Connection
		}
		if err := client.BindWorkers(previous); err != nil {
			return err
		}
	} else if queue != nil {
		// A legacy peer cannot acknowledge a previous generation's results.
		// A drained scheduler, however, has no ownership left to transfer.
		queue.mu.Lock()
		idle := len(queue.running)+len(queue.pending)+len(queue.reconciling) == 0 && queue.conn.Idle(nil)
		queue.mu.Unlock()
		if !idle {
			return errors.New("worker reconciliation requires a compatible server")
		}
		tokens.releaseWorkers()
		queue = nil
	}
	if queue == nil {
		lifetime, workers := child, &wg
		if m.WorkerRuntimeV1 {
			lifetime, workers = ctx, &sync.WaitGroup{}
		}
		queue = &workerQueue{sample: load, threshold: host.MaxWorkLoadPercent(c.MaxWorkLoadPercent, false), telemetry: samples, ctx: lifetime, config: c, cache: cache, conn: conn, wg: workers, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
		if live := tokens.maintenance; live != nil {
			live.mu.Lock()
		}
		cache.restoreWorkerPins()
		if live := tokens.maintenance; live != nil {
			live.queue = queue
			live.mu.Unlock()
		}
		if err := queue.restoreCommands(); err != nil {
			return err
		}
		if m.WorkerRuntimeV1 {
			tokens.workers = queue
		}
	} else {
		cache = queue.cache
		operations.workers = queue.conn
		if err := queue.reconnect(m.Reconcile); err != nil {
			queue.disconnected()
			return err
		}
		wg.Go(client.ReplayWorkerResults)
	}
	if m.WorkerRuntimeV1 {
		if ctrl := tokens.control; ctrl != nil {
			ctrl.workers.Store(queue.conn)
		}
		defer queue.disconnected()
	}
	generation := m.ConnectionID
	var kernel *host.Kernel
	if m.HostProtocol == protocol.HostProtocol && registration.HostProtocol == protocol.HostProtocol {
		kernel, err = host.NewKernel(child, c.StateDir, c.Server, c.UserID, c.NodeID, generation, host.Runtime{MaxContextBytes: protocol.MaxContextBytes, Web: c.web, Ready: c.chatReady, Run: c.runChat, ContainsSecret: store.ContainsValue, Invalidate: c.toolbox.chat.invalidate}, client.Send)
		if err != nil {
			return err
		}
		defer kernel.Close()
	}
	selfUpdate := registration.SelfUpdate && validID.MatchString(generation)
	if c.DeviceType == "desktop" {
		tokens.desktop.Store(conn)
		defer tokens.desktop.Store(nil)
	}
	operations.kernel = kernel
	operations.queue = queue
	if ctrl := tokens.control; ctrl != nil {
		operations.config.SelfUpdate = selfUpdate
		ctrl.operations.Store(operations)
		defer ctrl.operations.Store(nil)
		if ctrl.draining.Load() {
			ctrl.drain(operations)
		}
	}
	if selfUpdate {
		fmt.Fprintln(tokens.output(), "SKIFF_UPDATE registered", generation)
		defer func() {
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
			if m.Type == protocol.SessionFilesResult && m.ConnectionID == generation && validID.MatchString(m.RequestID) {
				var result protocol.SessionFileInfo
				if json.Unmarshal(m.Payload, &result) == nil {
					body, _ := json.Marshal(result)
					fmt.Fprintf(tokens.output(), "SKIFF_SESSION_FILES %s %s\n", m.RequestID, body)
				}
				return true
			}
			if m.Type == protocol.WorkerPermissionResult {
				queue.conn.answerPermission(m)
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
			if m.Type == "retire_skill" && m.UserID == c.UserID {
				cache.retire(m.SkillID, m.Version)
				return true
			}
			return operations.handle(m)
		},
	})
}
func main() {
	session := flag.String("session", "", "Linux Server: login, logout or reset")
	detached := flag.Bool("desktop-control", false, "use authenticated detached desktop control")
	reap := flag.Int("desktop-reap", 0, "reap a stalled sibling desktop runner on Unix")
	parent := flag.Bool("desktop-parent", false, "stop on desktop stdin EOF")
	probe := flag.Bool("probe-agents", false, "scan supported local Agent CLIs")
	probeLocalOnly := flag.Bool("probe-local-only", false, "with -probe-agents, scan local metadata without running Agent CLIs")
	file := flag.String("config", "", "path to local JSON config")
	cacheRoot := flag.String("skill-cache-root", "", "inspect local desktop node-state caches without connecting to a server")
	clearCache := flag.Bool("skill-cache-clear", false, "with -skill-cache-root, remove safe unused skill versions")
	action := flag.String("local-cli", "", "local Server action: install, update, login, probe or enable")
	cli := flag.String("agent", "", "managed Agent for -local-cli")
	flag.Parse()
	if *reap != 0 {
		if err := reapDesktopTree(*reap); err != nil && !errors.Is(err, os.ErrProcessDone) {
			log.Fatal(err)
		}
		return
	}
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
	if runtime.GOOS == "linux" && c.DeviceType == "server" {
		_ = os.Unsetenv("SKIFF_TOKEN")
		if err := runServerSession(c, *session, *action, *cli); err != nil {
			log.Print(err)
			os.Exit(2)
		}
		return
	}
	if *session != "" {
		log.Fatal("session requires Linux Server")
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
	if *detached && *parent {
		if err := ownDesktopTree(); err != nil {
			log.Fatal("desktop process containment unavailable")
		}
	}
	samples := &nodeTelemetry{}
	// Detect once before the first connection; reconnects and heartbeats
	// reuse the same local system metadata without executing commands.
	cachedOSVersion()
	tokens := newTokenSource(token)
	if c.DeviceType == "server" || c.DeviceType == "desktop" && filepath.Base(filepath.Dir(c.StateDir)) == "node-state" && filepath.Base(c.StateDir) == c.UserID {
		lock, err := tokens.lockCache(c)
		if err != nil {
			log.Fatal("local desktop skill cache is busy")
		}
		defer lock.Close()
	}
	if runtime.GOOS == "windows" {
		c.recoverShortChats()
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
		if *parent {
			go func() {
				// The inherited pipe belongs to the launcher, unlike the reconnectable socket.
				io.Copy(io.Discard, os.Stdin)
				// Shutdown is not an upgrade: never wait for a remote idle fence.
				cancel()
				time.AfterFunc(4*time.Second, func() { os.Exit(1) })
			}()
		}
	} else {
		go func() {
			tokens.read(os.Stdin)
			if c.DeviceType == "desktop" && (c.SelfUpdate || os.Getenv("PAICO_MANAGED_HOME") != "") {
				cancel()
			}
		}()
	}
	runConnections(ctx, c, tokens, samples, nil)
}

func (t *tokenSource) lockCache(c config) (*os.File, error) {
	state, err := os.OpenRoot(c.StateDir)
	if err != nil {
		return nil, err
	}
	defer state.Close()
	info, err := state.Stat(".")
	if err != nil {
		return nil, err
	}
	lock, err := lockDesktopCache(state)
	if err != nil {
		return nil, err
	}
	t.local = c
	t.maintenance = &desktopCacheMaintenance{stateDir: c.StateDir, stateInfo: info}
	return lock, nil
}

func (tokens *tokenSource) releaseWorkers() {
	q := tokens.workers
	if q == nil {
		return
	}
	q.mu.Lock()
	if q.offline != nil {
		q.offline.Stop()
		q.offline = nil
	}
	q.mu.Unlock()
	q.wg.Wait()
	q.conn.DiscardWorkerResults()
	tokens.workers = nil
	if ctrl := tokens.control; ctrl != nil {
		ctrl.workers.Store(nil)
	}
	if live := tokens.maintenance; live != nil {
		live.mu.Lock()
		live.queue = nil
		live.mu.Unlock()
	}
}

func runConnections(ctx context.Context, c config, tokens *tokenSource, samples *nodeTelemetry, rejected chan<- struct{}) error {
	ctx, cancel := context.WithCancel(ctx)
	defer tokens.releaseWorkers()
	defer cancel()
	retry := 5 * time.Second
	for ctx.Err() == nil {
		started := time.Now()
		if err := connectWithTokens(ctx, c, tokens, samples, host.WorkLoad); err != nil && ctx.Err() == nil {
			if deviceRevoked(err) {
				if rejected != nil {
					return err
				}
				fmt.Fprintln(tokens.output(), "SKIFF_REVOKED")
				return nil
			}
			if ctrl := tokens.control; ctrl != nil && ctrl.draining.Load() && !ctrl.health().Busy {
				return nil
			}
			if rejected == nil {
				log.Printf("connection lost: %v", err)
			} else {
				log.Print("节点连接中断，稍后重试")
				if errors.Is(err, host.ErrUnauthorized) {
					select {
					case rejected <- struct{}{}:
					default:
					}
				}
			}
		}
		if time.Since(started) >= time.Minute {
			retry = 5 * time.Second
		}
		select {
		case <-ctx.Done():
			return nil
		case <-tokens.updates:
			retry = 5 * time.Second
		case <-time.After(retry):
			retry = min(retry*2, time.Minute)
		}
	}
	return nil
}
