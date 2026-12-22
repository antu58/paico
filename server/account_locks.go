package main

import "sync"

// Reference counting lets unrelated accounts proceed even if one writer
// blocks on disk. The map mutex never covers I/O.
type accountLocks struct {
	mu      sync.Mutex
	entries map[string]*accountLock
}
type accountLock struct {
	mu   sync.Mutex
	refs int
}

func (l *accountLocks) lock(user string) func() {
	l.mu.Lock()
	if l.entries == nil {
		l.entries = make(map[string]*accountLock)
	}
	e := l.entries[user]
	if e == nil {
		e = &accountLock{}
		l.entries[user] = e
	}
	e.refs++
	l.mu.Unlock()
	e.mu.Lock()
	return func() {
		e.mu.Unlock()
		l.mu.Lock()
		e.refs--
		if e.refs == 0 {
			delete(l.entries, user)
		}
		l.mu.Unlock()
	}
}
