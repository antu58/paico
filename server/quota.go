package main

import (
	"context"
	"crypto/subtle"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"path/filepath"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/packages/storageusage"
)

const quotaExceededCode = "CLOUD_STORAGE_QUOTA_EXCEEDED"

type cloudStorage = protocol.CloudStorage

type quotaExceeded struct{ cloudStorage }

func (e quotaExceeded) Error() string {
	return quotaExceededCode + ": Cloud storage quota exceeded. Free up projects or sessions."
}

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

func (a *app) reportBotFiles(ctx context.Context, user string) {
	require(a.publishBotFiles(ctx, user) == nil, 503, "Pai storage report unavailable")
}
func (a *app) publishBotFiles(ctx context.Context, user string) error {
	_, err := a.measureBotFiles(ctx, user)
	return err
}

func (a *app) measureBotFiles(ctx context.Context, user string) (int64, error) {
	defer a.reportLocks.lock(user)()
	measure := storageusage.FileBytes
	if a.measureFiles != nil {
		measure = a.measureFiles
	}
	n, err := measure(ctx, filepath.Join(a.root, user))
	if err != nil {
		return 0, err
	}
	return n, a.publishFileCount(ctx, user, n)
}

func (a *app) publishFileCount(ctx context.Context, user string, n int64) error {
	return a.storeReport(ctx, user, "bot", time.Now().UnixNano(), n)
}

// A memory edit holds the storage writer lease throughout. Measure once
// before opening the transaction, admit the aggregate byte delta and report
// the committed total before relinquishing the lease.
type memoryQuota struct {
	user                     string
	base, pending, committed int64
}
type memoryQuotaKey struct{}

func (a *app) beginMemoryWrite(ctx context.Context, user string) (context.Context, func(), error) {
	token, err := a.tryStorageLease(ctx, user)
	if err != nil {
		return ctx, nil, err
	}
	q := &memoryQuota{user: user}
	release := func() {
		defer a.releaseWriter(token)
		if q.committed != 0 {
			defer a.reportLocks.lock(user)()
			if err := a.publishFileCount(context.Background(), user, q.base+q.committed); err != nil {
				log.Print("memory storage report failed")
			}
		}
	}
	q.base, err = a.measureBotFiles(ctx, user)
	if err != nil {
		release()
		return ctx, nil, err
	}
	return context.WithValue(ctx, memoryQuotaKey{}, q), release, nil
}

func (a *app) memoryWrite(ctx context.Context, user string) (context.Context, func()) {
	ctx, release, err := a.beginMemoryWrite(ctx, user)
	requireWriter(err)
	return ctx, release
}

func (a *app) cloudStorage(ctx context.Context, q querier, user string) cloudStorage {
	a.reportBotFiles(ctx, user)
	return storageSnapshot(ctx, q, user)
}
func (a *app) reportedStorage(ctx context.Context, user string) cloudStorage {
	return storageSnapshot(ctx, a.db, user)
}
func (a *app) checkStorage(ctx context.Context, q querier, user string, delta int64, initial bool) cloudStorage {
	if m, ok := ctx.Value(memoryQuotaKey{}).(*memoryQuota); ok && m.user == user {
		m.pending += delta
		delta = m.pending
		onTransactionCommit(q.(*sql.Tx), func() { m.committed = m.pending })
	} else if _, inTransaction := q.(*sql.Tx); !initial && !inTransaction {
		a.reportBotFiles(ctx, user)
	}
	s := storageSnapshot(ctx, q, user)
	if !allowsStorage(s, delta) {
		panic(quotaExceeded{s})
	}
	return s
}

var errStorageBusy = errors.New("storage_busy")

func requireWriter(err error) {
	require(!errors.Is(err, errStorageBusy), 429, "云存储暂时繁忙，请稍后重试")
	require(err == nil, 503, "云存储服务暂不可用")
}

func (a *app) tryStorageLease(ctx context.Context, user string) (string, error) {
	wait, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	token, err := a.leases.acquire(wait, user)
	if err != nil && ctx.Err() == nil {
		return "", errStorageBusy
	}
	return token, err
}
func (a *app) storageLease(ctx context.Context, user string) string {
	token, err := a.tryStorageLease(ctx, user)
	requireWriter(err)
	return token
}
func (a *app) releaseWriter(token string) {
	a.leases.release("", token)
}
func (a *app) tryQuotaWriteLock(ctx context.Context, user string) (func(), error) {
	token, err := a.tryStorageLease(ctx, user)
	if err != nil {
		return nil, err
	}
	// Generic writers may change more than one subtree. Both reconciliations
	// run outside the authorization transaction. Memory edits use a net delta.
	if err = a.publishBotFiles(ctx, user); err != nil {
		a.releaseWriter(token)
		return nil, err
	}
	return func() {
		defer a.releaseWriter(token)
		if err := a.publishBotFiles(context.Background(), user); err != nil {
			log.Print("bot storage report failed")
		}
	}, nil
}
func (a *app) quotaWriteLock(ctx context.Context, user string) func() {
	release, err := a.tryQuotaWriteLock(ctx, user)
	requireWriter(err)
	return release
}
func (a *app) requireRuntimeCredential(r *http.Request) {
	require(len(a.runtimeSecret) >= 32 && subtle.ConstantTimeCompare([]byte(r.Header.Get("Authorization")), []byte("Bearer "+a.runtimeSecret)) == 1, 401, "runtime credential required")
}

func (a *app) runtimeQuotaLease(w http.ResponseWriter, r *http.Request) {
	a.requireRuntimeCredential(r)
	user := safeID(readInput(w, r).str("user_id"))
	require(activeUser(r.Context(), a.db, user), 404, "user not found")
	a.grantStorageLease(w, r, user)
}
func (a *app) runtimeQuotaRelease(w http.ResponseWriter, r *http.Request) {
	a.requireRuntimeCredential(r)
	i := readInput(w, r)
	user := safeID(i.str("user_id"))
	defer a.leases.release(user, i.str("lease"))
	a.reportBotFiles(r.Context(), user)
	w.WriteHeader(204)
}

func (a *app) checkQuota(ctx context.Context, q querier, user string, incoming int64) {
	a.checkStorage(ctx, q, user, incoming, false)
}

// DB cascade events may be dispatched before runtime filesystem cleanup.
// Announce the final storage snapshot only after that cleanup has finished.
func (a *app) storageCleanupEvent(user string) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if _, err := a.db.ExecContext(ctx, storageEventSQL, user); err != nil {
		log.Print("cloud storage cleanup invalidation failed")
	}
}

func quotaErrorResponse(w http.ResponseWriter, e quotaExceeded) {
	jsonOut(w, http.StatusRequestEntityTooLarge, map[string]any{"error": e.Error(), "code": quotaExceededCode, "used_bytes": e.UsedBytes, "quota_bytes": e.QuotaBytes, "bot_used_bytes": e.BotUsedBytes, "worker_used_bytes": e.WorkerUsedBytes, "free_bytes": e.FreeBytes})
}

// Runtime-only quota admission, using the same trusted service credential as
// server-to-runtime requests. The runtime must check storage immediately before
// materializing its own files.
func (a *app) runtimeQuota(w http.ResponseWriter, r *http.Request) {
	a.requireRuntimeCredential(r)
	i := readInput(w, r)
	user := safeID(i.str("user_id"))
	require(activeUser(r.Context(), a.db, user), 404, "user not found")
	incoming := i.integer("incoming_bytes")
	require(incoming >= 0, 400, "invalid incoming bytes")
	s := a.checkStorage(r.Context(), a.db, user, incoming, false)
	jsonOut(w, 200, s)
}
