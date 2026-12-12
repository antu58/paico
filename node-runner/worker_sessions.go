package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"github.com/antu58/skiff/packages/protocol"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
)

var sessionIDPattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$")

type workerSession struct {
	Engine      string `json:"engine"`
	Ref         string `json:"session_ref"`
	SessionFile string `json:"session_file,omitempty"`
	PreLaunch   bool   `json:"pre_launch,omitempty"`
}

func workerSessionDir(c config, id string) string {
	return filepath.Join(c.StateDir, "worker-sessions", id)
}
func sessionRefPath(c config, id string) string { return workerSessionDir(c, id) + ".json" }
func readWorkerSession(c config, id, engine string) (workerSession, error) {
	var s workerSession
	if !validID.MatchString(id) {
		return s, errors.New("invalid worker ID")
	}
	data, err := readPrivateState(c.StateDir, sessionRefPath(c, id), 4096)
	if os.IsNotExist(err) {
		return s, nil
	}
	if err != nil {
		return s, err
	}
	if json.Unmarshal(data, &s) != nil || protocol.CanonicalEngine(s.Engine) != protocol.CanonicalEngine(engine) {
		return workerSession{}, errors.New("invalid worker session")
	}
	if s.PreLaunch {
		if s.Ref == "" && s.SessionFile == "" {
			return s, nil
		}
		return workerSession{}, errors.New("invalid worker session")
	}
	if !sessionIDPattern.MatchString(s.Ref) || s.SessionFile != "" && !safeSessionFilename(s.SessionFile) {
		return workerSession{}, errors.New("invalid worker session")
	}
	return s, nil
}
func (s workerSession) firstLaunch(ref string) bool {
	return s.PreLaunch && s.Ref == "" && s.SessionFile == "" && ref == ""
}

func savePreLaunchSession(c config, id, engine string) error {
	s, err := readWorkerSession(c, id, engine)
	if err != nil {
		return err
	}
	if s.Engine != "" && !s.PreLaunch {
		return nil // Never replace a real engine session.
	}
	body, _ := json.Marshal(workerSession{Engine: engine, PreLaunch: true})
	return writePrivateFile(c.StateDir, sessionRefPath(c, id), body)
}

// Consume the marker before starting the CLI. A process that runs without
// returning a usable session reference must never look like a pre-launch card.
func consumePreLaunchSession(c config, id string) error {
	path, err := privateStatePath(c.StateDir, sessionRefPath(c, id), false)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	// As with sidecar writes, make the transition durable before executing.
	if runtime.GOOS != "windows" {
		dir, err := os.Open(filepath.Dir(path))
		if err != nil {
			return err
		}
		defer dir.Close()
		return dir.Sync()
	}
	return nil
}
func readSessionRef(c config, id, engine string) (string, error) {
	s, err := readWorkerSession(c, id, engine)
	return s.Ref, err
}
func safeSessionFilename(name string) bool {
	return name != "" && filepath.Base(name) == name && !strings.ContainsAny(name, "/\\:") && strings.HasSuffix(name, ".jsonl")
}
func savePiSession(c config, id, engine, path string) error {
	name := filepath.Base(path)
	if !validID.MatchString(id) || !safeSessionFilename(name) {
		return errors.New("invalid worker session")
	}
	body, _ := json.Marshal(workerSession{Engine: engine, Ref: id, SessionFile: name})
	return writePrivateFile(c.StateDir, sessionRefPath(c, id), body)
}
func saveSessionRef(c config, id, engine, ref string) error {
	if !validID.MatchString(id) || !sessionIDPattern.MatchString(ref) {
		return errors.New("invalid worker session")
	}
	body, _ := json.Marshal(workerSession{Engine: engine, Ref: ref})
	return writePrivateFile(c.StateDir, sessionRefPath(c, id), body)
}
func cleanupWorkerSessions(c config, id string) {
	if validID.MatchString(id) {
		if dir, err := privateStatePath(c.StateDir, workerSessionDir(c, id), false); err == nil {
			_ = os.RemoveAll(dir)
		}
		removePrivateState(c.StateDir, sessionRefPath(c, id))
	}
}

func prepareWorkerSessionDir(c config, id string) (string, []os.DirEntry, error) {
	dir, err := privateStatePath(c.StateDir, workerSessionDir(c, id), true)
	if err != nil {
		return "", nil, err
	}
	if err = os.Mkdir(dir, 0700); err != nil && !os.IsExist(err) {
		return "", nil, err
	}
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return "", nil, errors.New("invalid worker session directory")
	}
	previous, err := os.ReadDir(dir)
	for _, entry := range previous {
		if !entry.Type().IsRegular() {
			return "", nil, errors.New("invalid worker session entry")
		}
	}
	return dir, previous, err
}

const unrecoverableSession = "无法恢复原任务会话历史，请重新发起任务"

// Read the target transcript through an identity-checked regular file.
func hasConversation(path, engine string) (bool, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, errors.New("invalid worker history file")
	}
	f, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return false, errors.New("worker history file changed")
	}
	reader := bufio.NewReaderSize(f, 64*1024)
	var line []byte
	oversized := false
	for {
		chunk, err := reader.ReadSlice('\n')
		if !oversized {
			if len(line)+len(chunk) > maxAgentEventBytes {
				oversized = true
				line = line[:0]
			} else {
				line = append(line, chunk...)
			}
		}
		if err == bufio.ErrBufferFull {
			continue // Drain just this record; do not allocate for its tail.
		}
		if err != nil && err != io.EOF {
			return false, err
		}
		var rec struct {
			Type    string
			Message struct{ Role string }
			Payload struct{ Type, Role string }
		}
		if !oversized && json.Unmarshal(line, &rec) == nil {
			switch engine {
			case "codex":
				if rec.Type == "response_item" && (rec.Payload.Type == "message" && rec.Payload.Role == "assistant" || rec.Payload.Type == "function_call" || rec.Payload.Type == "custom_tool_call") {
					return true, nil
				}
			case "claude":
				if rec.Type == "assistant" || rec.Message.Role == "assistant" {
					return true, nil
				}
			default:
				if rec.Type == "message" && (rec.Message.Role == "assistant" || rec.Message.Role == "user") {
					return true, nil
				}
			}
		}
		if err == io.EOF {
			return false, nil
		}
		line = line[:0]
		oversized = false
	}
}

// Old records without a filename can resume only an unambiguous transcript.
func piSessionFile(dir string, entries []os.DirEntry, name string) (string, error) {
	if name == "" {
		for _, entry := range entries {
			if !strings.HasSuffix(entry.Name(), ".jsonl") {
				continue
			}
			if name != "" {
				return "", errors.New("ambiguous Pi history")
			}
			name = entry.Name()
		}
	}
	if !safeSessionFilename(name) {
		return "", errors.New("missing Pi history")
	}
	path := filepath.Join(dir, name)
	ok, err := hasConversation(path, "pi")
	if err != nil {
		return "", err
	}
	if !ok {
		return "", errors.New("empty Pi history")
	}
	return path, nil
}

func sessionEnv(env []string, key string) string {
	for _, item := range env {
		if strings.HasPrefix(item, key+"=") {
			return strings.TrimPrefix(item, key+"=")
		}
	}
	return ""
}

func externalSessionHistory(engine, ref string, env []string) bool {
	if !sessionIDPattern.MatchString(ref) {
		return false
	}
	home := sessionEnv(env, "HOME")
	if home == "" {
		home = sessionEnv(env, "USERPROFILE")
	}
	var roots []string
	switch engine {
	case "codex":
		base := sessionEnv(env, "CODEX_HOME")
		if base == "" {
			if home == "" {
				return false
			}
			base = filepath.Join(home, ".codex")
		}
		roots = []string{filepath.Join(base, "sessions"), filepath.Join(base, "archived_sessions")}
	case "claude":
		base := sessionEnv(env, "CLAUDE_CONFIG_DIR")
		if base == "" {
			if home == "" {
				return false
			}
			base = filepath.Join(home, ".claude")
		}
		roots = []string{filepath.Join(base, "projects")}
	default:
		return false
	}
	for _, root := range roots {
		found := false
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() {
				return nil
			}
			name := d.Name()
			if !d.Type().IsRegular() {
				return nil
			}
			match := name == ref+".jsonl"
			if engine == "codex" {
				match = match || strings.HasPrefix(name, "rollout-") && strings.HasSuffix(name, "-"+ref+".jsonl")
			}
			if engine == "claude" {
				match = match && filepath.Dir(filepath.Dir(path)) == root
			}
			if match {
				if ok, err := hasConversation(path, engine); err == nil && ok {
					found = true
					return filepath.SkipAll
				}
			}
			return nil
		})
		if found {
			return true
		}
	}
	return false
}
