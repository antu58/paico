package files

import "sync"

type uploadLockEntry struct {
	mu   sync.RWMutex
	refs int
}

// uploadLockTable provides fine-grained per-uploadID RWMutex locking with
// reference counting so unused entries are reclaimed automatically.
//
// Concurrent PutChunk calls on the same upload acquire RLock (shared) while
// FinalizeUpload, verifyUpload/verifyPacked, DeleteFile, DeleteBatch, and
// SweepExpired acquire Lock (exclusive). Different uploads never block each
// other.
type uploadLockTable struct {
	mu      sync.Mutex
	entries map[string]*uploadLockEntry
}

func newUploadLockTable() *uploadLockTable {
	return &uploadLockTable{entries: map[string]*uploadLockEntry{}}
}

func (t *uploadLockTable) acquire(uploadID string) *uploadLockEntry {
	t.mu.Lock()
	e := t.entries[uploadID]
	if e == nil {
		e = &uploadLockEntry{}
		t.entries[uploadID] = e
	}
	e.refs++
	t.mu.Unlock()
	return e
}

func (t *uploadLockTable) release(uploadID string, e *uploadLockEntry) {
	t.mu.Lock()
	e.refs--
	if e.refs == 0 {
		delete(t.entries, uploadID)
	}
	t.mu.Unlock()
}

// RLock acquires a shared lock on uploadID and returns its unlock function.
func (t *uploadLockTable) RLock(uploadID string) func() {
	e := t.acquire(uploadID)
	e.mu.RLock()
	return func() {
		e.mu.RUnlock()
		t.release(uploadID, e)
	}
}

// Lock acquires an exclusive lock on uploadID and returns its unlock function.
func (t *uploadLockTable) Lock(uploadID string) func() {
	e := t.acquire(uploadID)
	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		t.release(uploadID, e)
	}
}
