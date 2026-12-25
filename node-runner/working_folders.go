package main

import (
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/antu58/paico/packages/protocol"
)

var grantRequired = errors.New(protocol.GrantRequired)

// Local selection and owner-approved RPCs share one list. A generation binds a
// suspended native session to the grant it started with, even after re-adding.
type folderGrant struct {
	Path, Generation string
	publish          chan struct{}
}
type workingFolders struct {
	sync.RWMutex
	file     string
	entries  []folderGrant
	selected map[string]os.FileInfo
	reveal   localReveal
	changed  chan chan struct{}
}

func (c *config) loadFolders() error {
	key := hash([]byte(c.Server + "\x00" + c.UserID + "\x00" + c.NodeID))
	f := &workingFolders{file: filepath.Join(c.StateDir, "working-folders", key+".json"), changed: make(chan chan struct{}, 1), selected: map[string]os.FileInfo{}}
	b, err := readPrivateState(c.StateDir, f.file, 1<<20)
	if err == nil {
		err = json.Unmarshal(b, &f.entries)
		for i := range f.entries {
			f.entries[i].publish = make(chan struct{}, 1)
		}
	}
	if err != nil && !os.IsNotExist(err) {
		return errors.New("无法读取工作文件夹授权")
	}
	c.folders = f
	return nil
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

func (c config) projectFolders(m *protocol.Message) {
	if c.shared != nil || c.folders == nil || c.DeviceType != "desktop" && c.DeviceType != "server" {
		return
	}
	var metrics protocol.NodeMetrics
	if m.Metrics != nil {
		metrics = *m.Metrics
	}
	metrics.UserHome, _ = os.UserHomeDir()
	metrics.WorkingFolders = c.folders.list()
	m.Metrics = &metrics
}

func (f *workingFolders) list() []string {
	f.RLock()
	defer f.RUnlock()
	paths := make([]string, len(f.entries))
	for i, g := range f.entries {
		paths[i] = g.Path
	}
	return paths
}

func (c config) grant(path string) string {
	f := c.folders
	if f == nil || !filepath.IsAbs(path) || c.blockedFolder(path) {
		return ""
	}
	f.RLock()
	defer f.RUnlock()
	return c.grantLocked(path)
}
func (c config) grantLocked(path string) string {
	for _, g := range c.folders.entries {
		if inside(g.Path, path) && !c.blockedFolder(g.Path) && existingProjectDir(g.Path) == g.Path {
			return g.Generation
		}
	}
	return ""
}

// All approved subdirectories of a grant share its publication lock.
func (c config) workspaceLock(generation string) chan struct{} {
	if c.folders != nil {
		c.folders.RLock()
		defer c.folders.RUnlock()
		for _, g := range c.folders.entries {
			if g.Generation == generation {
				return g.publish
			}
		}
	}
	return nil
}

func (c config) hasGrant(generation string) bool { return c.workspaceLock(generation) != nil }

func (c config) changeFolders(add []string, remove string) error {
	return c.applyFolders(add, remove, nil, time.Time{})
}

func (c config) applyFolders(add []string, remove string, remote *protocol.FolderGrantResult, deadline time.Time) error {
	f := c.folders
	f.Lock()
	defer f.Unlock()
	entries := slices.Clone(f.entries)
	if remove != "" {
		entries = slices.DeleteFunc(entries, func(g folderGrant) bool { return g.Path == remove })
		if len(entries) == len(f.entries) {
			return grantRequired
		}
	}
	home, _ := os.UserHomeDir()
	homeInfo, homeErr := os.Stat(home)
	for _, path := range add {
		if remote != nil {
			remote.FailedPath = path
		}
		if !filepath.IsAbs(path) || c.blockedFolder(path) {
			return grantRequired
		}
		real := existingProjectDir(path)
		if real == "" {
			return errors.New("not_directory")
		}
		// The owner saw this exact path, not the destination of a symlink.
		if remote != nil && real != path {
			return errors.New("symlink")
		}
		if c.blockedFolder(real) {
			return grantRequired
		}
		info, err := os.Stat(real)
		if err != nil || homeErr != nil || os.SameFile(info, homeInfo) {
			return grantRequired
		}
		duplicate := false
		for _, g := range entries {
			old, _ := os.Stat(g.Path)
			if g.Path == real || old != nil && os.SameFile(old, info) {
				duplicate = true
				break
			}
			// Overlapping entries would make revocation misleading.
			if inside(g.Path, real) || inside(real, g.Path) {
				return grantRequired
			}
		}
		if !duplicate {
			if len(entries) >= 64 {
				return errors.New("limit")
			}
			if remote != nil {
				remote.Added = append(remote.Added, real)
			}
			entries = append(entries, folderGrant{real, rand.Text(), make(chan struct{}, 1)})
		}
	}
	if remote != nil {
		remote.FailedPath = ""
		if !time.Now().Before(deadline) {
			return errors.New("expired")
		}
		if len(remote.Added) == 0 {
			return nil
		}
	}
	b, err := json.Marshal(entries)
	if err != nil || writePrivateFile(c.StateDir, f.file, b) != nil {
		return errors.New("persist")
	}
	f.entries = entries
	if c.toolbox != nil {
		c.toolbox.pi.invalidate("", "")
	}
	if remote == nil {
		select {
		case f.changed <- nil:
		default:
		}
	}
	return nil
}

// The authenticated socket reader owns the replay fence. A reconnect has a
// new generation, and consumed decisions remain fenced even after local removal.
func (d *deviceOperations) grantFolders(m protocol.Message) {
	c := d.config
	var grant protocol.FolderGrant
	now := time.Now()
	if c.shared != nil || c.folders == nil || (c.DeviceType != "desktop" && c.DeviceType != "server") ||
		!validID.MatchString(m.RequestID) || !validID.MatchString(m.DecisionID) ||
		m.ConnectionID == "" || m.ConnectionID != d.conn.generation || m.UserID != c.UserID || m.NodeID != c.NodeID ||
		json.Unmarshal(m.Payload, &grant) != nil || !now.Before(grant.ExpiresAt) || grant.ExpiresAt.After(now.Add(time.Minute)) ||
		len(grant.Paths) == 0 || !slices.Equal(protocol.GrantPaths(grant.Paths), grant.Paths) {
		return
	}
	if d.folderDecisions == nil {
		d.folderDecisions = map[string]time.Time{}
	}
	for key, until := range d.folderDecisions {
		if !now.Before(until) {
			delete(d.folderDecisions, key)
		}
	}
	if _, seen := d.folderDecisions[m.DecisionID]; seen {
		return
	}
	d.folderDecisions[m.DecisionID] = grant.ExpiresAt
	d.wg.Go(func() {
		reply := protocol.Message{Type: protocol.GrantFoldersResult, RequestID: m.RequestID, DecisionID: m.DecisionID, ConnectionID: m.ConnectionID}
		var result protocol.FolderGrantResult
		if d.ctx.Err() != nil || !time.Now().Before(grant.ExpiresAt) {
			return
		}
		if err := c.applyFolders(grant.Paths, "", &result, grant.ExpiresAt); err != nil {
			result.Added = nil
			reply.Error = err.Error()
		} else {
			// Core processes frames in order. Publish the authoritative list
			// before a successful receipt can wake a new dispatch.
			sent := make(chan struct{})
			select {
			case c.folders.changed <- sent:
			case <-d.ctx.Done():
				return
			}
			select {
			case <-sent:
			case <-d.ctx.Done():
				return
			}
			reply.Status = "granted"
		}
		reply.Payload, _ = json.Marshal(result)
		_ = d.conn.Send(reply)
	})
}

// File selections are session-only and bind the exact file, not its parent.
func (c config) selectFiles(paths []string) {
	f := c.folders
	f.Lock()
	defer f.Unlock()
	for _, path := range paths {
		if !filepath.IsAbs(path) || c.blockedFolder(path) || canonicalProjectPath(path) != path {
			continue
		}
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			f.selected[path] = info
		}
	}
}
func (c config) selectedFile(path string, info os.FileInfo) bool {
	f := c.folders
	if f == nil {
		return false
	}
	f.RLock()
	defer f.RUnlock()
	selected := f.selected[path]
	return selected != nil && (info == nil || os.SameFile(selected, info))
}

// Only the local desktop pipe can consume the most recent reveal ticket.
// Reopen under the current grant and check the exact file identity again.
type localReveal struct {
	ticket  string
	expires time.Time
	request protocol.ResourceRPC
}

func (c config) takeReveal(ticket string) string {
	f := c.folders
	f.Lock()
	pending := f.reveal
	if ticket == "" || ticket != pending.ticket || time.Now().After(pending.expires) {
		f.Unlock()
		return ""
	}
	f.reveal = localReveal{}
	f.Unlock()
	pending.request.Op = "stat"
	d := deviceOperations{config: c}
	if d.resourceSource(protocol.Message{Resource: &pending.request}, &protocol.Message{}) != "" {
		return ""
	}
	return pending.request.Path
}

type folderRequest struct {
	ID     string   `json:"id"`
	Action string   `json:"action"`
	Paths  []string `json:"paths"`
}

func (t *tokenSource) handleFolders(r folderRequest) {
	c := t.local
	if c.folders == nil || !validID.MatchString(r.ID) {
		return
	}
	var err error
	var paths []string
	switch {
	case !t.registered.Load():
		err = grantRequired
	case r.Action == "list":
	case r.Action == "add" && len(r.Paths) > 0:
		err = c.changeFolders(r.Paths, "")
	case r.Action == "remove" && len(r.Paths) == 1 && r.Paths[0] != "":
		err = c.changeFolders(nil, r.Paths[0])
		if m := t.maintenance; err == nil && m != nil {
			m.mu.Lock()
			if m.queue != nil {
				m.queue.revoke(r.Paths[0])
			}
			m.mu.Unlock()
		}
	case r.Action == "check" && len(r.Paths) == 1:
		path := r.Paths[0]
		if c.grant(path) == "" && !c.selectedFile(path, nil) {
			err = grantRequired
			break
		}
		info, e := os.Lstat(path)
		if e != nil || info.Mode()&os.ModeSymlink != 0 || canonicalProjectPath(path) != path || c.grant(path) == "" && !c.selectedFile(path, info) {
			err = grantRequired
		}
	case r.Action == "reveal" && len(r.Paths) == 1:
		path := c.takeReveal(r.Paths[0])
		if path == "" {
			err = grantRequired
		} else {
			paths = []string{path}
		}
	case r.Action == "select":
		c.selectFiles(r.Paths)
	default:
		err = grantRequired
	}
	if err == nil && paths == nil {
		paths = c.folders.list()
	}
	b, _ := json.Marshal(map[string]any{"id": r.ID, "ok": err == nil, "paths": paths})
	fmt.Fprintln(t.output(), "SKIFF_FOLDERS", string(b))
}

func taskTarget(j protocol.Job) string {
	if dir := confirmedTaskDirectory(j.ResumeHistory); dir != "" {
		return expandUserHome(dir)
	}
	return expandUserHome(j.Path)
}

// Persist just a grant generation with the decision receipt so that a
// reconnect (even after remove + re-add) cannot resurrect the old card.
func (q *workerQueue) trackWaiting(id, generation string) {
	if q.waiting == nil {
		q.waiting = map[string]string{}
	}
	q.waiting[id] = generation
}

func (q *workerQueue) revokeWaiting(id string) {
	q.conn.finishWorker(id, "failed", protocol.GrantRequired)
	q.cleanup(id)
	if q.conn.TakeUnsent(id) != nil {
		return // Retry from the receipt on reconnect.
	}
	state, err := loadCommandState(q.config, id)
	if err != nil {
		return
	}
	state.WaitingGrant = ""
	for i := range state.Records {
		state.Records[i].Outcome = nil
	}
	if saveCommandState(q.config, id, state) != nil {
		_ = q.conn.Close()
	}
}

func (q *workerQueue) revoke(root string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	matches := func(j protocol.Job) bool { return inside(root, taskTarget(j)) }
	for id, j := range q.runningJobs {
		if matches(j) {
			q.running[id](grantRequired)
		}
	}
	for id, generation := range q.waiting {
		if !q.config.hasGrant(generation) {
			q.revokeWaiting(id)
		}
	}
	for id, r := range q.reconciling {
		if r.Job != nil && matches(*r.Job) {
			delete(q.reconciling, id)
			q.pending = append(q.pending, queuedWorker{job: *r.Job, decisionKey: r.DecisionID, commandID: r.CommandID})
		}
	}
	q.pending = slices.DeleteFunc(q.pending, func(p queuedWorker) bool {
		if !matches(p.job) {
			return false
		}
		id := p.job.ID
		if p.commandID != "" {
			if q.updateCommand(id, p.commandID, "started") != nil || q.conn.StartWorker(id, p.commandID, p.decisionKey) != nil {
				_ = q.conn.Close()
				return true
			}
		}
		q.conn.finishWorker(id, "failed", grantRequired.Error())
		if p.commandID != "" && q.updateCommandOutcome(id, p.commandID, "handled", q.conn.TakeUnsent(id)) != nil {
			_ = q.conn.Close()
		}
		q.cleanup(id)
		return true
	})
	q.conn.liveProgress.queuePositions(q.pending)
}
