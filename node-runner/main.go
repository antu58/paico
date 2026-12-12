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
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/gorilla/websocket"
)

type engine struct {
	Executable string `json:"executable"`
	// Legacy locally configured ZCode arguments; dispatch never supplies flags.
	Args []string `json:"args,omitempty"`
}
type config struct {
	shared              *sharedTenant
	turnDir             string
	workerID            string
	routerBase          string
	discovery           *agentDiscovery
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
	if !validID.MatchString(c.UserID) || !nodeID.MatchString(c.NodeID) || c.NodeID == "cloud" || len(c.Engines) > 6 {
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
	if legacy, ok := c.Engines["builtin_pi"]; ok {
		c.Engines["pi"] = legacy
		delete(c.Engines, "builtin_pi")
	}
	for name, e := range c.Engines {
		if name != "pi" && name != "codex" && name != "claude" && name != "agy" && name != "zcode" && name != "gemini" {
			return c, fmt.Errorf("unsupported engine %s", name)
		}
		if e.Executable == "" {
			e.Executable = name
		}
		if resolved, available := resolveEngine(c.Engines, name); available {
			e.Executable = resolved.Executable
		} else if name == "pi" {
			return c, fmt.Errorf("engine %s unavailable", name)
		}
		if name == "pi" && c.DeviceType != "" && c.DeviceType != "desktop" && c.DeviceType != "server" {
			return c, errors.New("built-in Pi requires a computer or server node")
		}
		if (name == "pi" || name == "codex" || name == "claude") && len(e.Args) > 0 {
			return c, fmt.Errorf("%s has built-in safe adapter; custom args not accepted", name)
		}
		c.Engines[name] = e
	}
	if c.DeviceType == "desktop" {
		// Remove the retired local credential profile without reading its contents.
		if err := os.RemoveAll(filepath.Join(c.StateDir, "builtin-pi")); err != nil {
			return c, errors.New("cannot remove obsolete built-in Pi profile")
		}
	}
	return c, deviceConfig(&c)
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
		case ".git", ".ssh", ".aws", ".gnupg", ".azure", ".kube", ".docker", ".cargo", ".gem", ".config", ".pi", ".codex", ".claude", ".password-store":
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
	return filepath.Dir(path) == path || inside(path, c.StateDir) || inside(c.StateDir, path) || protectedTaskPath(path)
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

// resolveTaskDir chooses the working directory for a dispatched task.
// Natural-language tasks with no explicit path run directly in the node's
// dedicated router-bot directory and rely on OS permissions rather than a
// manual allowed_repos whitelist. Explicit target paths only enforce the
// root/state_dir/credential safety guardrail.
func resolveTaskDir(c config, routerDir string, j protocol.Job) (string, string, error) {
	target := confirmedTaskDirectory(j.ResumeHistory)
	if target == "" {
		target = strings.TrimSpace(j.Path)
	}
	if target == "" {
		return routerDir, "", nil
	}
	target = expandUserHome(target)
	actual, err := validateSafePath(c.StateDir, target)
	return actual, target, err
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
	keys := []string{"PATH", "HOME", "USER", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "SystemRoot", "COMSPEC", "PATHEXT", "APPDATA", "LOCALAPPDATA", "TMPDIR", "TMP", "TEMP", "LANG", "LC_ALL", "TERM", "CODEX_HOME", "CLAUDE_CONFIG_DIR", "PI_CODING_AGENT_DIR", "ANTHROPIC_API_KEY", "OPENAI_API_KEY", "GOOGLE_API_KEY", "GEMINI_API_KEY", "OPENROUTER_API_KEY", "DEEPSEEK_API_KEY", "DASHSCOPE_API_KEY", "GROQ_API_KEY", "MISTRAL_API_KEY", "ZCODE_API_KEY", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy"}
	var env []string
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

func executionArguments(j protocol.Job, e engine, skills []string, paths *cloudPathBoundary, discovery ...modelDiscovery) []string {
	preamble := "You are a PaiCo device background task executor, not a Pai. Carry out tasks delegated by Pais and follow the supplied device rules.\n"
	for i, f := range skills {
		s := j.Skills[i]
		if paths == nil {
			preamble += fmt.Sprintf("Skill %s@%d (%s): %s; reference: %s\n", s.ID, s.Version, s.Name, s.Description, f)
		} else {
			binding := "$" + cloudSkillBinding(i)
			reference := fmt.Sprintf("read the skill file via %q (use its containing directory for references)", binding)
			if j.Engine == "pi" {
				reference = fmt.Sprintf("call read with %q for the skill file, or %q followed by a declared relative reference path", binding, binding+"/")
			}
			preamble += fmt.Sprintf("Skill %s@%d (%s): %s; %s\n", s.ID, s.Version, paths.clean(s.Name), paths.clean(s.Description), reference)
		}
	}
	prompt := preamble + "\nTask:\n" + j.Task
	var args []string
	switch protocol.CanonicalEngine(j.Engine) {
	case "pi":
		args = []string{"--mode", "json", "--print", "--no-extensions", "--no-mcp", "--no-context-files", "--no-approve", "--no-prompt-templates", "--no-skills", "--no-builtin-tools"}
		if j.Model != "" {
			args = append(args, "--provider", managedPiProvider)
			args = append(args, "--model", j.Model)
		}
		if validThinking(j.Thinking) {
			args = append(args, "--thinking", j.Thinking)
		}
		if paths == nil {
			for _, f := range skills {
				args = append(args, "--skill", f)
			}
		}
	case "codex":
		args = []string{"exec", "--skip-git-repo-check", "--sandbox", "workspace-write", "--json"}
		if j.SessionRef != "" {
			args = []string{"exec", "resume", j.SessionRef, "--skip-git-repo-check", "--json", "-c", `sandbox_mode="workspace-write"`}
		}
		// Codex --add-dir is a *writable* sandbox allowance. Never grant it
		// to the shared cache; the prompt uses the normal read-only access.
		if j.Model != "" {
			args = append(args, "-m", j.Model)
		}
		if effort := codexThinking(j.Thinking); effort != "" {
			args = append(args, "-c", "model_reasoning_effort="+strconv.Quote(effort))
		}
	case "claude":
		args = []string{"--print", "--output-format", "stream-json", "--verbose", "--permission-mode", "default"}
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
		if j.SessionRef != "" {
			args = append(args, "--resume", j.SessionRef)
		}
		if j.Model != "" {
			args = append(args, "--model", j.Model)
		}
		return append(args, "--prompt="+prompt)
	case "agy":
		args = []string{"--output-format", "stream-json"}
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
	liveProgress       liveProgressStore
	discovery          *agentDiscovery
	progress           bool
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
	c.liveProgress.remove(id)
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.canceledWorkers[id] {
		status = "canceled"
	}
	frame := protocol.Message{Type: protocol.WorkerResult, WorkerID: id, Status: status, Log: summary}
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
		return "\n本次任务在云电脑专属工作目录中执行，当前目录即根目录 /。汇报文件位置时，在实际读写的相对路径前只加一个 /，不要添加目录名或重复前缀（如 src/app.py 写作 /src/app.py）。严禁输出容器或宿主机绝对路径。"
	}
	if approved == routerDir {
		return ""
	}
	if projectDir != approved {
		return fmt.Sprintf("\n项目主目录为 %s，本次重点操作子目录为 %s。", projectDir, approved)
	}
	return fmt.Sprintf("\n本次任务的用户目标工作目录为 %s，直接在该目录完成任务。", approved)
}

func workerFailureClass(ctx context.Context, reason string) string {
	switch {
	case ctx.Err() != nil:
		return "canceled_or_timeout"
	case reason == commandCapabilityBlocked:
		return "capability_blocked"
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
	return runJobStarted(ctx, c, cache, conn, j, false)
}
func runJobStarted(ctx context.Context, c config, cache *cache, conn *connection, j protocol.Job, alreadyStarted bool) (question *protocol.WorkerQuestionPayload) {
	if j.UserID != c.UserID || j.NodeID != c.NodeID || !validID.MatchString(j.ID) {
		return
	}
	j.Engine = protocol.CanonicalEngine(j.Engine)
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
	var workspace sharedWorkspace
	paths := newCloudPathBoundary(c, workspace)
	finish := func(status, reason string) bool {
		terminal = true
		conn.finishWorker(j.ID, status, protocol.BoundWorkerSummary(reason))
		return status == "succeeded"
	}
	fail := func(reason string) {
		category := workerFailureClass(ctx, reason)
		log.Printf("event=worker_failure class=%s worker_id=%s elapsed_ms=%d attempt=1", category, j.ID, time.Since(started).Milliseconds())
		finish("failed", paths.clean(reason))
	}
	if c.shared != nil {
		// Preflight is advisory. The CLI only sees private copies; admit the
		// measured changes under the writer lease immediately before publish.
		incoming := int64(len(j.Task) + 2*len(cloudRouterRules) + len(routerMemory))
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
	e, ok := resolveExecutionEngine(c, j.Engine)
	if !ok {
		fail("engine is not configured or unavailable")
		return
	}
	routerDir, rules, err := routerContext(c)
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
	sessionEngine := j.Engine == "gemini" || j.Engine == "codex" || j.Engine == "claude" || j.Engine == "agy" || j.Engine == "pi"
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
		if err == nil {
			defer os.RemoveAll(approved)
		}
	} else {
		approved, target, err = resolveTaskDir(c, routerDir, j)
	}
	if err != nil {
		// A tenant cannot select or authorize a different host directory.
		// Cloud workspace setup failures are terminal, not local setup cards.
		if c.shared != nil {
			fail(err.Error())
			return
		}
		if errors.Is(err, os.ErrPermission) || os.IsNotExist(err) {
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
		fail(err.Error())
		return
	}
	agentEnv := safeEnv()
	var home, piProfile string
	if c.shared != nil {
		if j.AuthKind == "cli_login" {
			home, err = prepareUserHome(c, j)
		} else {
			home, err = prepareSharedHome(c, j.Engine)
		}
		if err != nil {
			fail("task login preparation failed")
			return
		}
		agentEnv = withEnv(localProcessEnv(agentEnv), "HOME", home)
		agentEnv = withEnv(agentEnv, "TMPDIR", home)
	}
	if j.Engine == "pi" {
		modelURL, modelToken := c.Server+managedLLMPath, cache.bearer()
		var catalog *protocol.LLMModelList
		if c.shared != nil {
			var grant protocol.FuelGrant
			if err = hostCall(ctx, "POST", c.Server+"/internal/cloud-node/workers/"+j.ID+"/fuel", cache.bearer(), nil, &grant); err != nil {
				fail("task fuel grant unavailable")
				return
			}
			catalog = &grant.Catalog.LLMModelList
			modelToken = grant.Token
			modelURL = c.shared.resource + "/v1"
		} else if cache.tokens != nil {
			var stop func()
			modelURL, modelToken, stop, err = managedRelay(ctx, c, cache.tokens)
			if err != nil {
				fail("managed model connection unavailable")
				return
			}
			defer stop()
		}
		profile, err := prepareBuiltinPiAt(ctx, c, cache.client, cache.bearer(), j.Model, modelURL, catalog)
		if err != nil {
			fail("managed Pi model or profile unavailable")
			return
		}
		piProfile = profile
		defer os.RemoveAll(profile)
		agentEnv = builtinPiEnv(agentEnv, profile, modelToken)
		if c.shared != nil {
			endpoint, stop, err := workspace.writeAdmission(ctx, c, cache.bearer())
			if err != nil {
				fail("task storage unavailable")
				return
			}
			defer stop()
			agentEnv = withEnv(agentEnv, "SKIFF_WRITE_ADMISSION", endpoint)
		}
		if cache.tokens != nil && c.shared == nil {
			agentEnv = append(agentEnv, "NO_PROXY=127.0.0.1,localhost", "no_proxy=127.0.0.1,localhost")
		}
	}
	paths = newCloudPathBoundary(c, workspace, home, piProfile, e.Executable)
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
	if resume && !firstLaunch && (j.Engine == "codex" || j.Engine == "claude") {
		promptJob.SessionRef = saved.Ref
		if refErr != nil || j.SessionRef != "" && j.SessionRef != promptJob.SessionRef || !externalSessionHistory(j.Engine, promptJob.SessionRef, agentEnv) {
			fail(unrecoverableSession)
			return
		}
	}
	if (j.Engine == "agy" || j.Engine == "gemini") && resume && !firstLaunch {
		// Agy's conversation database is owned and validated by the CLI.
		// Only pass the exact runner-recorded ID, never --continue (latest).
		promptJob.SessionRef = saved.Ref
		if refErr != nil || !sessionIDPattern.MatchString(saved.Ref) || j.SessionRef != "" && j.SessionRef != saved.Ref {
			fail(unrecoverableSession)
			return
		}
	}
	project := resolveNativeProject(c, routerDir, approved, j.Engine)
	if c.shared != nil && j.Engine == "pi" {
		promptJob.Task += "\n云电脑内置引擎仅支持工作目录内文件读写和检索，不支持执行 Shell 命令或脚本。如任务必须执行命令，明确说明没有命令执行能力，禁止声称实测完成。"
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
	if j.Engine == "codex" && approved != routerDir && promptJob.SessionRef != "" {
		extra := []string{"-c", "sandbox_workspace_write.writable_roots=[" + strconv.Quote(approved) + "]"}
		args = append(append(append([]string{}, args[:len(args)-2]...), extra...), args[len(args)-2:]...)
	}
	if j.Engine == "agy" && approved != routerDir && promptJob.SessionRef != "" {
		// On resume, explicitly include the checked target workspace only;
		// never grant the shared skill cache or state directory.
		args = append(append(append([]string{}, args[:len(args)-1]...), "--add-dir", approved), args[len(args)-1:]...)
	}
	var piSessionDir, piFile string
	if j.Engine == "pi" {
		sessionDir, previous, err := prepareWorkerSessionDir(c, j.ID)
		if err != nil {
			if len(j.ResumeHistory) > 0 {
				fail(unrecoverableSession)
				return
			}
			fail("task session preparation failed")
			return
		}
		extension, env, remove, err := preparePiGuardrail(c, j, files, agentEnv)
		if err != nil {
			fail("task guardrail preparation failed")
			return
		}
		defer remove()
		agentEnv = withEnv(env, "PI_CODING_AGENT_SESSION_DIR", sessionDir)
		flags := []string{"--extension", extension, "--session-dir", sessionDir}
		piSessionDir = sessionDir
		if resume && !firstLaunch {
			if refErr != nil || saved.Ref != j.ID || j.SessionRef != "" && j.SessionRef != j.ID {
				fail(unrecoverableSession)
				return
			}
			piFile, err = piSessionFile(sessionDir, previous, saved.SessionFile)
			if err != nil {
				fail(unrecoverableSession)
				return
			}
			flags = append(flags, "--session", piFile)
		}

		args = append(append(append([]string{}, args[:len(args)-2]...), flags...), args[len(args)-2:]...)
	}
	if firstLaunch {
		if err := consumePreLaunchSession(c, j.ID); err != nil {
			fail("task session persistence failed")
			return
		}
	}
	cmd := exec.CommandContext(ctx, e.Executable, args...)
	if c.shared != nil {
		if err := hostCall(ctx, "POST", c.Server+"/internal/cloud-node/workers/"+j.ID+"/admit", cache.bearer(), map[string]string{"auth_kind": j.AuthKind}, &struct{}{}); err != nil {
			fail("云电脑执行引擎未开放或不可用")
			return
		}
		cmd = sharedCommand(ctx, c, e.Executable, args, files, approved, piSessionDir, piProfile)
	}
	cmd.Dir = project.dir
	cmd.Env = agentEnv
	configureProcess(cmd)
	cmd.WaitDelay = 5 * time.Second
	result := newWorkerSummary(j.Engine, agentEnv, cache.bearer())
	result.paths, result.task = paths, j.Task
	if c.shared != nil && j.AuthKind == "cli_login" {
		result.secrets = append(result.secrets, cliSecrets(home, j.Engine)...)
	}
	result.live = &progressObserver{store: &conn.liveProgress, id: j.ID, redact: result.redactCredentials, paths: paths}
	if conn.progress {
		result.firstOutput = func() { _ = conn.send(protocol.Message{Type: "worker_progress", WorkerID: j.ID, Status: "output"}) }
	}
	diagnostic := &workerDiagnostic{}
	stdoutDiagnostic := &workerDiagnostic{}
	stderrProgress := &progressTextWriter{observer: &progressObserver{store: &conn.liveProgress, id: j.ID, redact: result.redactCredentials, paths: paths}}
	cmd.Stdout = io.MultiWriter(result, stdoutDiagnostic)
	cmd.Stderr = io.MultiWriter(diagnostic, stderrProgress)
	if c.shared != nil && j.AuthKind == "cli_login" {
		cmd.Stderr = io.Discard
	}
	if conn.progress {
		_ = conn.send(protocol.Message{Type: "worker_progress", WorkerID: j.ID, Status: "launch"})
	}
	conn.liveProgress.phase(j.ID, "launch", "正在启动执行器")
	if err = cmd.Start(); err == nil {
		conn.liveProgress.running(j.ID)
		err = cmd.Wait()
	}
	result.flush()
	stderrProgress.flush()
	conn.liveProgress.phase(j.ID, "finishing", "正在整理执行结果")
	if c.shared != nil {
		if e := workspace.publish(ctx, c, cache.bearer()); e != nil {
			fail(storageReason(e))
			return
		}
	}
	sessionRef := result.sessionRef
	if (j.Engine == "agy" || j.Engine == "gemini") && promptJob.SessionRef != "" && sessionRef != "" && sessionRef != promptJob.SessionRef {
		fail(unrecoverableSession)
		return
	}
	if sessionRef == "" {
		sessionRef = promptJob.SessionRef
	}
	if piSessionDir != "" {
		entries, readErr := os.ReadDir(piSessionDir)
		name := ""
		if piFile != "" {
			name = filepath.Base(piFile)
		}
		path, historyErr := piSessionFile(piSessionDir, entries, name)
		if readErr == nil && historyErr == nil {
			sessionRef = j.ID
			if err := savePiSession(c, j.ID, j.Engine, path); err != nil {
				fail("task session persistence failed")
				return
			}
		} else if err == nil {
			fail(unrecoverableSession)
			return
		}
	}
	if (j.Engine == "codex" || j.Engine == "claude" || j.Engine == "agy" || j.Engine == "gemini") && sessionRef != "" {
		if err := saveSessionRef(c, j.ID, j.Engine, sessionRef); err != nil {
			fail("task session persistence failed")
			return
		}
	}
	suspend := func(q *protocol.WorkerQuestionPayload) *protocol.WorkerQuestionPayload {
		if c.shared != nil {
			if j.AuthKind == "cli_login" {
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
	if ctx.Err() == nil {
		if result.blockedReason != "" {
			fail(result.blockedReason)
			return
		}
		if q := result.question; q != nil {
			return suspend(q)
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
			if c.shared == nil && j.Engine == "codex" && approved == routerDir && q.BlockedPath != "" {
				dir := q.BlockedPath
				if info, e := os.Stat(dir); e != nil || !info.IsDir() {
					dir = filepath.Dir(dir)
				}
				if safe, e := validateSafePath(c.StateDir, dir); e == nil {
					return suspend(directoryDecision(safe))
				}
			}
			return suspend(q)
		}
	}
	if err != nil {
		var exit *exec.ExitError
		switch {
		case ctx.Err() != nil:
			fail("task execution cancelled or timed out")
		case errors.As(err, &exit):
			fail(fmt.Sprintf("agent exited unsuccessfully (code %d)", exit.ExitCode()))
		default:
			fail("agent execution failed")
		}
		return
	}
	if ctx.Err() != nil {
		fail("task execution cancelled or timed out")
		return
	}
	if result.failed {
		fail("agent reported unsuccessful completion")
		return
	}
	summary := strings.TrimSpace(result.summary)
	if summary == "" {
		fail("执行器未返回有效结果")
		return
	}
	if finish("succeeded", summary) && c.shared == nil {
		rememberApprovedPath(c.StateDir, project.dir, j.Engine)
	}
	return
}

type tokenSource struct {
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
	scanner.Buffer(make([]byte, 4096), 64<<10)
	for scanner.Scan() {
		var update struct {
			Token       string `json:"token"`
			CacheID     string `json:"cache_id"`
			CacheAction string `json:"cache_action"`
		}
		if json.Unmarshal(scanner.Bytes(), &update) == nil {
			t.set(update.Token)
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
	c.discovery = &agentDiscovery{}
	c.agyModels = &samples.agyModels
	registration := samples.nodeSnapshot(ctx, c, true)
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
	if _, ok := resolveExecutionEngine(c, "pi"); ok {
		names = append(names, "pi")
	}
	for _, p := range *registration.AgentProbes {
		if p.Available && p.Engine != "pi" {
			names = append(names, p.Engine)
		}
	}
	sort.Strings(names)
	registration.Type, registration.UserID, registration.NodeID, registration.Name = "register", c.UserID, c.NodeID, c.Name
	registration.Engines, registration.Capabilities = names, c.capabilities()
	registration.WorkerLiveProgressSupported = true
	registration.ProbeAgentsSupported = c.shared == nil
	registration.UserCLISupported = c.shared != nil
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
	log.Printf("registered device %s (%s)", c.NodeID, strings.Join(names, ", "))
	conn.progress = m.WorkerProgress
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
	queue := &workerQueue{ctx: child, config: c, cache: cache, conn: conn, wg: &wg, running: map[string]context.CancelFunc{}, canceled: map[string]bool{}}
	if m := tokens.maintenance; m != nil {
		m.queue = queue
		m.mu.Unlock()
	}
	if err := queue.restoreCommands(); err != nil {
		return err
	}
	generation := m.ConnectionID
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
			}
			message := *latest.Load()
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
			queue.submit(j, key)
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
		var engines map[string]engine
		_ = json.Unmarshal([]byte(os.Getenv("SKIFF_AGENT_CONFIG")), &engines)
		_ = json.NewEncoder(os.Stdout).Encode(probeAgents(context.Background(), engines, true, *probeLocalOnly))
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
	// The built-in Pi receives only the scoped Skiff login bearer in its isolated profile.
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
		tokens.maintenance = &desktopCacheMaintenance{stateDir: c.StateDir, stateInfo: info}
	}
	go tokens.read(os.Stdin)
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
