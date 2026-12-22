package main

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
)

var sessionIDPattern = regexp.MustCompile("^[a-zA-Z0-9][a-zA-Z0-9_-]{0,127}$")

type workerSession struct {
	Engine    string       `json:"engine"`
	Ref       string       `json:"session_ref"`
	Binding   string       `json:"binding,omitempty"`
	PreLaunch bool         `json:"pre_launch,omitempty"`
	Usage     *usageCounts `json:"usage,omitempty"`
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
	if json.Unmarshal(data, &s) != nil || s.Engine != engine {
		return workerSession{}, errors.New("invalid worker session")
	}
	if s.PreLaunch {
		if s.Ref == "" {
			return s, nil
		}
		return workerSession{}, errors.New("invalid worker session")
	}
	if !sessionIDPattern.MatchString(s.Ref) {
		return workerSession{}, errors.New("invalid worker session")
	}
	return s, nil
}
func (s workerSession) firstLaunch(ref string) bool {
	return s.PreLaunch && s.Ref == "" && ref == ""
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
func saveWorkerSession(c config, id, engine, ref string, usage *usageCounts, binding string) error {
	if !validID.MatchString(id) || !sessionIDPattern.MatchString(ref) {
		return errors.New("invalid worker session")
	}
	body, _ := json.Marshal(workerSession{Engine: engine, Ref: ref, Usage: usage, Binding: binding})
	return writePrivateFile(c.StateDir, sessionRefPath(c, id), body)
}
func emptyWorkspace(c config, id string) string { return filepath.Join(c.StateDir, "empty-work", id) }
func cleanupWorkerSessions(c config, id string) {
	if validID.MatchString(id) {
		discardSuspended(c, id)
		if dir, err := privateStatePath(c.StateDir, workerSessionDir(c, id), false); err == nil {
			_ = os.RemoveAll(dir)
		}
		removePrivateState(c.StateDir, sessionRefPath(c, id))
		if dir, err := privateStatePath(c.StateDir, emptyWorkspace(c, id), false); err == nil {
			_ = os.RemoveAll(dir)
		}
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

const unrecoverableSession = "无法确认原任务会话，请先核实执行结果"
