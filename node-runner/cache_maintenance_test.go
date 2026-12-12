package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/skiff/packages/protocol"
)

func maintenanceFixture(t *testing.T) (string, string, protocol.Skill, func(int) string) {
	t.Helper()
	root := filepath.Join(t.TempDir(), "node-state")
	state := filepath.Join(root, strings.Repeat("a", 32))
	skill := protocol.Skill{ID: strings.Repeat("b", 32), Version: 1, Hash: hash([]byte("body"))}
	version := func(v int) string {
		dir := filepath.Join(state, "skill-cache", versionKey(skill.ID, v))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "SKILL.md"), []byte("body"), 0400); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(dir, 0500); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(dir, 0700) })
		return dir
	}
	return root, state, skill, version
}

func TestCacheMaintenanceLiveReferencesAndQueue(t *testing.T) {
	root, state, skill, version := maintenanceFixture(t)
	for v := 1; v <= 6; v++ {
		version(v)
	}
	withVersion := func(v int) protocol.Skill { s := skill; s.Version = v; return s }
	q := &workerQueue{
		cache:       &cache{active: map[string]int{versionKey(skill.ID, 1): 1}, workerPins: map[string][]protocol.Skill{"waiting": {withVersion(2)}}},
		runningJobs: map[string]protocol.Job{"prefetch": {Skills: []protocol.Skill{withVersion(3)}}},
		pending:     []queuedWorker{{job: protocol.Job{Skills: []protocol.Skill{withVersion(4)}}}},
		reconciling: map[string]workerCommandRecord{"reconnecting": {Job: &protocol.Job{Skills: []protocol.Skill{withVersion(5)}}}},
	}
	m := &desktopCacheMaintenance{stateDir: state, queue: q}
	stats, err := maintainDesktopCaches(root, m, false)
	if err != nil || stats.Versions != 6 || stats.ProtectedVersions != 5 || stats.Bytes != 24 {
		t.Fatalf("stats: %+v %v", stats, err)
	}
	result, err := m.run(true)
	if err != nil || result.ClearedVersions != 1 || result.ProtectedVersions != 5 || result.Bytes != 20 || result.ReleasedBytes != 4 {
		t.Fatalf("result: %+v %v", result, err)
	}
	for v := 1; v <= 5; v++ {
		path := filepath.Join(state, "skill-cache", versionKey(skill.ID, v), "SKILL.md")
		if b, err := os.ReadFile(path); err != nil || string(b) != "body" {
			t.Fatalf("protected version %d: %v", v, err)
		}
	}
}

func TestCacheMaintenanceSerializesWithLiveAcquisition(t *testing.T) {
	_, state, skill, version := maintenanceFixture(t)
	version(1)
	q := &workerQueue{cache: &cache{}}
	m := &desktopCacheMaintenance{stateDir: state, queue: q}
	q.cache.mu.Lock()
	started := make(chan struct{})
	done := make(chan skillCacheResult, 1)
	go func() {
		close(started)
		result, _ := m.run(true)
		done <- result
	}()
	<-started
	// Same critical section as get(): a successfully acquired skill must
	// become visible before maintenance can consider deleting the version.
	q.cache.mark(skill)
	q.cache.mu.Unlock()
	result := <-done
	if result.ClearedVersions != 0 || result.ProtectedVersions != 1 {
		t.Fatalf("raced acquisition: %+v", result)
	}
}

func TestCacheMaintenanceDurableQueuedAndRetiredPin(t *testing.T) {
	root, state, skill, version := maintenanceFixture(t)
	for v := 1; v <= 3; v++ {
		version(v)
	}
	c := config{StateDir: state, UserID: filepath.Base(state), NodeID: "desktop-node"}
	worker := strings.Repeat("c", 32)
	cache := &cache{root: filepath.Join(state, "skill-cache"), retired: map[string]bool{versionKey(skill.ID, 1): true}}
	data, _ := json.Marshal([]protocol.Skill{skill})
	if err := writePrivateFile(state, cache.workerPinPath(worker), data); err != nil {
		t.Fatal(err)
	}
	cache.saveRetiredSkills()
	skill.Version = 2
	job := &protocol.Job{ID: worker, UserID: c.UserID, NodeID: c.NodeID, Skills: []protocol.Skill{skill}}
	if err := saveCommandState(c, worker, workerCommandState{Records: []workerCommandRecord{{WorkerID: worker, CommandID: "fixture", CommandType: protocol.WorkerResume, Status: "accepted", Job: job}}}); err != nil {
		t.Fatal(err)
	}
	result, err := maintainDesktopCaches(root, nil, true)
	if err != nil || result.ProtectedVersions != 2 || result.ClearedVersions != 1 || result.ReleasedBytes != 4 {
		t.Fatalf("result: %+v %v", result, err)
	}
	if got, err := os.ReadFile(cache.workerPinPath(worker)); err != nil || string(got) != string(data) {
		t.Fatal("pin changed")
	}
}

func TestCacheMaintenanceBusyAndCorruptStateFailClosed(t *testing.T) {
	root, state, _, version := maintenanceFixture(t)
	version(1)
	dir, err := os.OpenRoot(state)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	lock, err := lockDesktopCache(dir)
	if err != nil {
		t.Fatal(err)
	}
	result, err := maintainDesktopCaches(root, nil, true)
	lock.Close()
	if err != nil || result.ClearedVersions != 0 || result.SkippedVersions != 1 || result.SkippedNodes != 1 {
		t.Fatalf("busy result: %+v %v", result, err)
	}
	for _, bad := range []string{`null`, `{`, `{"not-a-skill":true}`} {
		if err := writePrivateFile(state, filepath.Join(state, "retired-skills.json"), []byte(bad)); err != nil {
			t.Fatal(err)
		}
		result, err = maintainDesktopCaches(root, nil, true)
		if err != nil || result.ClearedVersions != 0 || result.SkippedVersions != 1 || result.SkippedNodes != 1 {
			t.Fatalf("corrupt result: %+v %v", result, err)
		}
	}
}
