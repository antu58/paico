package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/antu58/paico/packages/protocol"
)

type localFiles struct {
	sync.RWMutex
	selected map[string]os.FileInfo
	reveal   map[string]localReveal
}

func newLocalFiles() *localFiles {
	return &localFiles{selected: make(map[string]os.FileInfo), reveal: make(map[string]localReveal)}
}
func (c config) blockedFolder(path string) bool {
	if unsafeRepo(c, path) || len(path) > 2048 || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return true
	}
	home, err := os.UserHomeDir()
	if err != nil || inside(path, canonicalProjectPath(home)) {
		return true
	}
	if c.DeviceType == "desktop" && inside(c.desktopData(), path) {
		return true
	}
	root := strings.TrimPrefix(path, filepath.VolumeName(path))
	if runtime.GOOS == "windows" && (strings.HasPrefix(path, `\\`) || strings.Contains(root, ":")) {
		return true
	}
	return protocol.BlockedFolder(filepath.ToSlash(root)) || inside(filepath.Join(home, "Library"), path)
}

func (c config) projectHome(m *protocol.Message) {
	if c.files == nil || c.DeviceType != "desktop" && c.DeviceType != "server" {
		return
	}
	var metrics protocol.NodeMetrics
	if m.Metrics != nil {
		metrics = *m.Metrics
	}
	metrics.UserHome, _ = os.UserHomeDir()
	m.Metrics = &metrics
}

// File selections are session-only and bind the exact file, not its parent.
func (c config) selectFiles(paths []string) {
	f := c.files
	f.Lock()
	defer f.Unlock()
	for _, path := range paths {
		if !filepath.IsAbs(path) || c.blockedFolder(path) || canonicalProjectPath(path) != path {
			continue
		}
		if info, err := os.Lstat(path); err == nil && (info.Mode().IsRegular() || info.IsDir()) {
			f.selected[path] = info
		}
	}
}
func (c config) selectedFile(path string, info os.FileInfo) bool {
	f := c.files
	if f == nil {
		return false
	}
	f.RLock()
	defer f.RUnlock()
	selected := f.selected[path]
	return selected != nil && (info == nil || os.SameFile(selected, info))
}

// Only the local desktop pipe can consume a reveal ticket.
// Reopen under the original scope and check the exact file identity again.
type localReveal struct {
	expires time.Time
	request protocol.ResourceRPC
}

func (c config) takeReveal(ticket string) string {
	f := c.files
	f.Lock()
	pending, ok := f.reveal[ticket]
	delete(f.reveal, ticket)
	f.Unlock()
	if !ok || ticket == "" || !time.Now().Before(pending.expires) {
		return ""
	}
	pending.request.Op = "stat"
	d := deviceOperations{config: c}
	if d.resourceSource(protocol.Message{Resource: &pending.request}, &protocol.Message{}) != "" {
		return ""
	}
	return pending.request.Path
}

type fileRequest struct {
	ID        string   `json:"id"`
	Action    string   `json:"action"`
	Paths     []string `json:"paths"`
	SessionID string   `json:"session_id"`
	Version   string   `json:"version"`
}

func (t *tokenSource) handleFiles(r fileRequest) {
	c := t.local
	if c.files == nil || !validID.MatchString(r.ID) {
		return
	}
	var err error
	paths := []string{}
	switch {
	case !t.registered.Load():
		err = os.ErrPermission
	case r.Action == "session" && validID.MatchString(r.SessionID) && len(r.Paths) == 0:
		conn := t.desktop.Load()
		body, _ := json.Marshal(r.Version)
		if conn != nil && conn.Send(protocol.Message{Type: protocol.SessionFiles, ConnectionID: conn.generation, RequestID: r.ID, SessionID: r.SessionID, Payload: body}) == nil {
			return
		}
		err = os.ErrPermission
	case r.Action == "check" && len(r.Paths) == 1:
		path := r.Paths[0]
		if !c.selectedFile(path, nil) {
			err = os.ErrPermission
			break
		}
		info, e := os.Lstat(path)
		if e != nil || info.Mode()&os.ModeSymlink != 0 || canonicalProjectPath(path) != path || !c.selectedFile(path, info) {
			err = os.ErrPermission
		}
	case r.Action == "reveal" && len(r.Paths) == 1:
		path := c.takeReveal(r.Paths[0])
		if path == "" {
			err = os.ErrPermission
		} else {
			paths = []string{path}
		}
	case r.Action == "select":
		c.selectFiles(r.Paths)
	default:
		err = os.ErrPermission
	}
	b, _ := json.Marshal(map[string]any{"id": r.ID, "ok": err == nil, "paths": paths})
	fmt.Fprintln(t.output(), "SKIFF_FILES", string(b))
}

func taskTarget(j protocol.Job) string {
	if dir := confirmedTaskDirectory(j.ResumeHistory); dir != "" {
		return expandUserHome(dir)
	}
	return expandUserHome(j.Path)
}
