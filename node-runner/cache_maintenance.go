package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"

	"github.com/antu58/paico/packages/protocol"
)

// Only immutable skill packages are disposable. All other state, including
// pins, retirements, command receipts and sessions, is read-only here.
type skillCacheResult struct {
	Bytes             int64 `json:"bytes"`
	Versions          int   `json:"versions"`
	ProtectedVersions int   `json:"protectedVersions"`
	SkippedVersions   int   `json:"skippedVersions"`
	SkippedNodes      int   `json:"skippedNodes"`
	ReleasedBytes     int64 `json:"releasedBytes"`
	ClearedVersions   int   `json:"clearedVersions"`
}

func (r *skillCacheResult) add(s skillCacheResult) {
	r.Bytes += s.Bytes
	r.Versions += s.Versions
	r.ProtectedVersions += s.ProtectedVersions
	r.SkippedVersions += s.SkippedVersions
	r.SkippedNodes += s.SkippedNodes
	r.ReleasedBytes += s.ReleasedBytes
	r.ClearedVersions += s.ClearedVersions
}

func versionKey(id string, v int) string { return id + "/" + strconv.Itoa(v) }

func cacheVersionNumber(name string) (int, bool) {
	v, err := strconv.Atoi(name)
	return v, err == nil && v > 0 && strconv.Itoa(v) == name
}

// Open only real directories, and compare the opened handle with lstat. Root
// confines every later operation even if a descendant path is replaced.
func openCacheDir(root *os.Root, name string) (*os.Root, error) {
	info, err := root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("not a real directory")
	}
	dir, err := root.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	actual, err := dir.Stat(".")
	if err != nil || !os.SameFile(info, actual) {
		dir.Close()
		return nil, errors.New("directory changed")
	}
	return dir, nil
}

func readCacheJSON(root *os.Root, name string, limit int64, value any) error {
	info, err := root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return errors.New("invalid cache record")
	}
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || !singleCacheLink(f) {
		return errors.New("cache record changed")
	}
	b, err := io.ReadAll(io.LimitReader(f, limit+1))
	if err != nil || int64(len(b)) > limit {
		return errors.New("invalid cache record size")
	}
	return json.Unmarshal(b, value)
}

func protectManifest(pins map[string]bool, skills []protocol.Skill) bool {
	if len(skills) > 50 {
		return false
	}
	for _, s := range skills {
		if !validID.MatchString(s.ID) || s.Version < 1 || !validHash.MatchString(s.Hash) || !validReferences(s.References) {
			return false
		}
		pins[versionKey(s.ID, s.Version)] = true
	}
	return true
}

func cacheStateRecords(state *os.Root, name string, visit func(*os.Root, string) bool) bool {
	dir, err := openCacheDir(state, name)
	if os.IsNotExist(err) {
		return true
	}
	if err != nil {
		return false
	}
	defer dir.Close()
	entries, err := fs.ReadDir(dir.FS(), ".")
	if err != nil {
		return false
	}
	for _, entry := range entries {
		id := strings.TrimSuffix(entry.Name(), ".json")
		// writePrivateFile atomically publishes .skiff-* temporary files.
		if entry.Name() != id+".json" || !validID.MatchString(id) {
			continue
		}
		if !visit(dir, id) {
			return false
		}
	}
	return true
}

func durableCachePins(state *os.Root, userID string, pins map[string]bool) bool {
	valid := cacheStateRecords(state, "worker-skills", func(dir *os.Root, id string) bool {
		var skills []protocol.Skill
		return readCacheJSON(dir, id+".json", 5<<20, &skills) == nil && skills != nil && protectManifest(pins, skills)
	})
	if !valid {
		return false
	}
	valid = cacheStateRecords(state, "worker-state", func(dir *os.Root, id string) bool {
		var s workerCommandState
		if readCacheJSON(dir, id+".json", 16<<20, &s) != nil || s.UserID != userID || !nodeID.MatchString(s.NodeID) || s.Records == nil {
			return false
		}
		for _, r := range s.Records {
			if r.WorkerID != id || (r.CommandType != protocol.WorkerResume && r.CommandType != protocol.WorkerCancel) {
				return false
			}
			switch r.Status {
			case "accepted", "started":
				if r.CommandType == protocol.WorkerResume {
					if r.Job == nil || r.Job.ID != id || r.Job.UserID != userID || r.Job.NodeID != s.NodeID || !protectManifest(pins, r.Job.Skills) {
						return false
					}
				}
			case "handled":
				// Completed command receipts do not retain a job; waiting
				// Workers are protected by worker-skills independently.
				if r.Job != nil {
					return false
				}
			default:
				return false
			}
		}
		return true
	})
	if !valid {
		return false
	}
	var retired map[string]*bool
	if err := readCacheJSON(state, "retired-skills.json", 16<<20, &retired); os.IsNotExist(err) {
		return true
	} else if err != nil || retired == nil {
		return false
	}
	for key, value := range retired {
		if value == nil {
			return false
		}
		id, version, hasVersion := strings.Cut(key, "/")
		if !validID.MatchString(id) {
			return false
		}
		if hasVersion {
			if _, ok := cacheVersionNumber(version); !ok {
				return false
			}
		}
	}
	return true
}

type cacheEntry struct {
	name string
	info fs.FileInfo
}

// Count regular bytes, never symlink targets. A package can only be removed
// if its complete tree matches the runner's immutable package layout.
func inspectCacheVersion(dir *os.Root) (bytes int64, entries []cacheEntry, safe bool) {
	expected := map[string]bool{"SKILL.md": false}
	referenceFiles := map[string]protocol.SkillReference{}
	var refs []protocol.SkillReference
	if err := readCacheJSON(dir, ".skiff-references.json", 128<<10, &refs); !os.IsNotExist(err) {
		if err != nil || refs == nil || !validReferences(refs) {
			safe = false
		} else {
			expected[".skiff-references.json"] = false
			for _, ref := range refs {
				name := filepath.FromSlash(ref.Path)
				expected[name] = false
				referenceFiles[name] = ref
				for parent := filepath.Dir(name); parent != "."; parent = filepath.Dir(parent) {
					expected[parent] = true
				}
			}
			safe = true
		}
	} else {
		safe = true
	}
	seen := make(map[string]bool)
	var walk func(*os.Root, string)
	walk = func(current *os.Root, prefix string) {
		children, err := fs.ReadDir(current.FS(), ".")
		if err != nil {
			safe = false
			return
		}
		for _, child := range children {
			name := filepath.Join(prefix, child.Name())
			info, err := current.Lstat(child.Name())
			if err != nil {
				safe = false
				continue
			}
			wantDir, known := expected[name]
			if !known || wantDir != info.IsDir() {
				safe = false
			}
			seen[name] = true
			entries = append(entries, cacheEntry{name, info})
			if info.IsDir() {
				sub, err := openCacheDir(current, child.Name())
				if err != nil {
					safe = false
					continue
				}
				walk(sub, name)
				sub.Close()
			} else if info.Mode().IsRegular() {
				bytes += info.Size()
				if !known || info.Mode().Perm()&0222 != 0 {
					safe = false
					continue
				}
				f, err := current.Open(child.Name())
				if err != nil {
					safe = false
					continue
				}
				actual, err := f.Stat()
				if err != nil || !os.SameFile(info, actual) || !singleCacheLink(f) {
					safe = false
				} else if ref, ok := referenceFiles[name]; ok {
					b, err := io.ReadAll(io.LimitReader(f, maxSkill+1))
					if err != nil || int64(len(b)) != ref.Size || hash(b) != ref.Hash {
						safe = false
					}
				} else if name == "SKILL.md" && info.Size() > maxSkill {
					safe = false
				}
				f.Close()
			} else {
				safe = false
			}
		}
	}
	walk(dir, "")
	if len(seen) != len(expected) {
		safe = false
	}
	for name := range expected {
		if !seen[name] {
			safe = false
		}
	}
	return
}

// Change permissions on the verified open object, not a possibly substituted
// path. Restore original modes if cleanup cannot finish.
func chmodCacheEntry(dir *os.Root, e cacheEntry, mode fs.FileMode) error {
	info, err := dir.Lstat(e.name)
	if err != nil || !os.SameFile(e.info, info) {
		return errors.New("cache entry changed")
	}
	f, err := dir.Open(e.name)
	if err != nil {
		return err
	}
	defer f.Close()
	actual, err := f.Stat()
	if err != nil || !os.SameFile(info, actual) || (!info.IsDir() && !singleCacheLink(f)) {
		return errors.New("cache entry changed")
	}
	return chmodCacheFile(dir, e.name, f, mode)
}

func removeCacheVersion(parent *os.Root, name string, dir *os.Root, entries []cacheEntry) bool {
	info, err := dir.Stat(".")
	if err != nil {
		return false
	}
	entries = append([]cacheEntry{{".", info}}, entries...)
	changed := []cacheEntry{}
	defer func() {
		for i := len(changed) - 1; i >= 0; i-- {
			_ = chmodCacheEntry(dir, changed[i], changed[i].info.Mode().Perm())
		}
	}()
	for _, entry := range entries {
		mode := fs.FileMode(0600)
		if entry.info.IsDir() {
			mode = 0700
		}
		if chmodCacheEntry(dir, entry, mode) != nil {
			return false
		}
		changed = append(changed, entry)
	}
	for i := len(entries) - 1; i > 0; i-- {
		e := entries[i]
		actual, err := dir.Lstat(e.name)
		if err != nil || !os.SameFile(e.info, actual) || dir.Remove(e.name) != nil {
			return false
		}
	}
	actual, err := parent.Lstat(name)
	return err == nil && os.SameFile(info, actual) && parent.Remove(name) == nil
}

func inspectNodeCache(state *os.Root, pins map[string]bool, trusted, clear bool) (result skillCacheResult) {
	root, err := openCacheDir(state, "skill-cache")
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		result.SkippedNodes++
		return
	}
	defer root.Close()
	if !trusted {
		result.SkippedNodes++
	}
	skills, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		result.SkippedNodes = 1
		return
	}
	for _, skill := range skills {
		if !validID.MatchString(skill.Name()) || !skill.IsDir() {
			continue
		}
		parent, err := openCacheDir(root, skill.Name())
		if err != nil {
			result.SkippedNodes = 1
			continue
		}
		versions, err := fs.ReadDir(parent.FS(), ".")
		if err != nil {
			parent.Close()
			result.SkippedNodes = 1
			continue
		}
		for _, version := range versions {
			v, ok := cacheVersionNumber(version.Name())
			if !ok || !version.IsDir() {
				continue
			}
			dir, err := openCacheDir(parent, version.Name())
			if err != nil {
				result.Versions++
				result.SkippedVersions++
				continue
			}
			bytes, entries, safe := inspectCacheVersion(dir)
			pinned := pins[versionKey(skill.Name(), v)]
			if clear && trusted && !pinned && safe {
				if removeCacheVersion(parent, version.Name(), dir, entries) {
					result.ReleasedBytes += bytes
					result.ClearedVersions++
					dir.Close()
					continue
				}
				// Account for any partial removal, without claiming a version
				// was cleared when an unexpected file or permission prevented it.
				remaining, _, _ := inspectCacheVersion(dir)
				result.ReleasedBytes += max(0, bytes-remaining)
				bytes, safe = remaining, false
			}
			result.Bytes += bytes
			result.Versions++
			if pinned {
				result.ProtectedVersions++
			} else if !trusted || !safe {
				result.SkippedVersions++
			}
			dir.Close()
		}
		parent.Close()
		if clear && trusted {
			// Remove only an empty skill ID directory; never the root.
			_ = root.Remove(skill.Name())
		}
	}
	return
}

// The managed runner owns its node for its entire lifetime. A separate CLI
// maintenance process may only clear nodes whose OS lock it can acquire.
// The live runner serves requests under the scheduler/cache locks instead.
type desktopCacheMaintenance struct {
	mu        sync.Mutex
	stateDir  string
	stateInfo fs.FileInfo
	queue     *workerQueue
}

func lockDesktopCache(state *os.Root) (*os.File, error) {
	return lockStateFile(state, ".skill-cache.lock")
}

func lockStateFile(state *os.Root, name string) (*os.File, error) {
	// The inode is stable and never removed, so an OS-released lock also
	// handles killed runners without unsafe stale-PID/lockfile heuristics.
	info, err := state.Lstat(name)
	if err == nil && !info.Mode().IsRegular() {
		return nil, errors.New("invalid skill cache lock")
	}
	if err != nil && !os.IsNotExist(err) {
		return nil, err
	}
	f, err := state.OpenFile(name, os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return nil, err
	}
	actual, err := f.Stat()
	if err == nil && actual.Mode().IsRegular() && singleCacheLink(f) {
		current, e := state.Lstat(name)
		if e == nil && os.SameFile(current, actual) && (info == nil || os.SameFile(info, actual)) {
			if err = tryCacheLock(f); err == nil {
				return f, nil
			}
		}
	}
	f.Close()
	return nil, errors.New("skill cache lock unavailable")
}

func (m *desktopCacheMaintenance) run(clear bool) (skillCacheResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maintainDesktopCaches(filepath.Dir(m.stateDir), m, clear)
}

func maintainDesktopCaches(path string, live *desktopCacheMaintenance, clear bool) (result skillCacheResult, err error) {
	if !filepath.IsAbs(path) || filepath.Base(path) != "node-state" {
		return result, errors.New("invalid desktop state root")
	}
	parentInfo, err := os.Lstat(filepath.Dir(path))
	if err != nil || !parentInfo.IsDir() {
		return result, errors.New("invalid desktop data directory")
	}
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return result, err
	}
	defer parent.Close()
	if actual, err := parent.Stat("."); err != nil || !os.SameFile(parentInfo, actual) {
		return result, errors.New("desktop data directory changed")
	}
	root, err := openCacheDir(parent, "node-state")
	if os.IsNotExist(err) {
		return result, nil
	}
	if err != nil {
		return result, err
	}
	defer root.Close()
	nodes, err := fs.ReadDir(root.FS(), ".")
	if err != nil {
		return result, err
	}
	for _, node := range nodes {
		if !node.IsDir() || !validID.MatchString(node.Name()) {
			continue
		}
		state, err := openCacheDir(root, node.Name())
		if err != nil {
			result.SkippedNodes++
			continue
		}
		if live != nil && filepath.Base(live.stateDir) == node.Name() {
			result.add(live.inspect(state, node.Name(), clear))
		} else {
			// No lock file is needed for nodes without a skill cache.
			if _, err := state.Lstat("skill-cache"); !os.IsNotExist(err) {
				lock, err := lockDesktopCache(state)
				pins := map[string]bool{}
				trusted := err == nil && durableCachePins(state, node.Name(), pins)
				result.add(inspectNodeCache(state, pins, trusted, clear))
				if lock != nil {
					lock.Close()
				}
			}
		}
		state.Close()
	}
	return result, nil
}

func (m *desktopCacheMaintenance) inspect(state *os.Root, id string, clear bool) skillCacheResult {
	pins := map[string]bool{}
	trusted := true
	if m.stateInfo != nil {
		if actual, err := state.Stat("."); err != nil || !os.SameFile(m.stateInfo, actual) {
			return inspectNodeCache(state, pins, false, clear)
		}
	}
	if q := m.queue; q != nil {
		q.mu.Lock()
		defer q.mu.Unlock()
		q.cache.mu.Lock()
		defer q.cache.mu.Unlock()
		for key, count := range q.cache.active {
			if count > 0 {
				pins[key] = true
			}
		}
		for _, skills := range q.cache.workerPins {
			trusted = protectManifest(pins, skills) && trusted
		}
		for _, job := range q.runningJobs {
			trusted = protectManifest(pins, job.Skills) && trusted
		}
		for _, job := range q.pending {
			trusted = protectManifest(pins, job.job.Skills) && trusted
		}
		for _, record := range q.reconciling {
			trusted = record.Job != nil && protectManifest(pins, record.Job.Skills) && trusted
		}
	}
	trusted = durableCachePins(state, id, pins) && trusted
	return inspectNodeCache(state, pins, trusted, clear)
}

func (t *tokenSource) respondCacheMaintenance(id, action string) {
	m := t.maintenance
	if m == nil || !validID.MatchString(id) || (action != "stats" && action != "clear") {
		return
	}
	result, err := m.run(action == "clear")
	response := struct {
		ID     string           `json:"id"`
		Result skillCacheResult `json:"result"`
		Failed bool             `json:"failed"`
	}{id, result, err != nil}
	body, _ := json.Marshal(response)
	fmt.Fprintf(t.output(), "SKIFF_CACHE_RESULT %s\n", body)
}
