package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/antu58/paico/packages/protocol"
)

// State sidecars must not follow an unexpected symlink left by an older
// runner. The configured state root itself is resolved before walking its
// private descendants.
func privateStatePath(root, path string, createParents bool) (string, error) {
	if !filepath.IsAbs(root) {
		return "", errors.New("absolute worker state directory required")
	}
	rel, err := filepath.Rel(root, path)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return "", errors.New("invalid worker state path")
	}
	current, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	parts := strings.Split(rel, string(filepath.Separator))
	for _, part := range parts[:len(parts)-1] {
		current = filepath.Join(current, part)
		info, err := os.Lstat(current)
		if os.IsNotExist(err) && createParents {
			if err = os.Mkdir(current, 0700); err != nil && !os.IsExist(err) {
				return "", err
			}
			info, err = os.Lstat(current)
		}
		if err != nil {
			return "", err
		}
		if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
			return "", errors.New("invalid worker state directory")
		}
	}
	return filepath.Join(current, parts[len(parts)-1]), nil
}

// Never unlink a locked inode. Empty or foreign marks can belong to an
// older runner that still uses O_EXCL and must not be taken over.
func lockWorker(state, task string) (*os.File, error) {
	const version = "worker-lock-v1"
	path, err := privateStatePath(state, filepath.Join(state, "worker-active", hash([]byte(task))), true)
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	name := filepath.Base(path)
	if f, err := dir.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600); err == nil {
		_, err = f.WriteString(version)
		f.Close()
		if err != nil {
			return nil, err
		}
	} else if !os.IsExist(err) {
		return nil, err
	}
	f, err := lockStateFile(dir, name)
	if err != nil {
		return nil, err
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(len(version)+1)))
	if err != nil || string(data) != version {
		f.Close()
		return nil, errors.New("unknown worker lock")
	}
	return f, nil
}

func readPrivateState(root, path string, max int64) ([]byte, error) {
	f, err := openPrivateState(root, path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err == nil && int64(len(b)) > max {
		return nil, errors.New("worker state file too large")
	}
	return b, err
}

func openPrivateState(root, path string) (*os.File, error) {
	actual, err := privateStatePath(root, path, false)
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(actual)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("invalid worker state file")
	}
	f, err := os.Open(actual)
	if err != nil {
		return nil, err
	}
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || !singleCacheLink(f) {
		f.Close()
		return nil, errors.New("worker state file changed")
	}
	return f, nil
}

func removePrivateState(root, path string) {
	if actual, err := privateStatePath(root, path, false); err == nil {
		_ = os.Remove(actual)
	}
}

// One atomic record per worker keeps accepted commands, cancellation, and
// completed decision identities together. Only queued commands retain a job.
type workerCommandRecord struct {
	CommandID   string            `json:"command_id"`
	WorkerID    string            `json:"worker_id"`
	DecisionID  string            `json:"decision_id"`
	CommandType string            `json:"command_type"`
	Status      string            `json:"status"`
	AcceptedAt  int64             `json:"accepted_at"`
	Job         *protocol.Job     `json:"job,omitempty"`
	Outcome     *protocol.Message `json:"unsent_outcome,omitempty"`
}

var errCommandStateOwner = errors.New("worker command belongs to another node or user")

type workerCommandState struct {
	UserID   string                `json:"user_id"`
	NodeID   string                `json:"node_id"`
	Records  []workerCommandRecord `json:"commands"`
	Canceled bool                  `json:"canceled,omitempty"`
}

func commandStatePath(c config, id string) string {
	return filepath.Join(c.StateDir, "worker-state", id+".json")
}
func loadCommandState(c config, id string) (workerCommandState, error) {
	var state workerCommandState
	if !validID.MatchString(id) {
		return state, errors.New("invalid worker ID")
	}
	body, err := readPrivateState(c.StateDir, commandStatePath(c, id), 16<<20)
	if os.IsNotExist(err) {
		return state, nil
	}
	if err != nil {
		return state, errors.New("worker command read failed")
	}
	if json.Unmarshal(body, &state) != nil {
		return workerCommandState{}, errors.New("invalid worker command record")
	}
	if state.UserID != c.UserID || state.NodeID != c.NodeID {
		return workerCommandState{}, errCommandStateOwner
	}
	return state, nil
}
func saveCommandState(c config, id string, state workerCommandState) error {
	state.UserID, state.NodeID = c.UserID, c.NodeID
	body, err := json.Marshal(state)
	if err != nil || writePrivateFile(c.StateDir, commandStatePath(c, id), body) != nil {
		return errors.New("worker command write failed")
	}
	return nil
}
func commandMatch(r workerCommandRecord, m protocol.Message, decision string) bool {
	return m.CommandID != "" && r.CommandID == m.CommandID ||
		decision != "" && r.DecisionID == decision && r.CommandType == m.Type
}

func writePrivateFile(root, path string, body []byte) error {
	path, err := privateStatePath(root, path, true)
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".skiff-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(body)
	if err == nil {
		err = f.Sync()
	}
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	if err = os.Rename(f.Name(), path); err != nil {
		return err
	}
	// Sync the containing directory on Unix so a command receipt survives
	// a process or machine restart after the acknowledgement.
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
