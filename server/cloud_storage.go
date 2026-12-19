package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"
)

// A single statement and MVCC snapshot for admission, workspace and admin reads.
// Use numeric for sums and saturate rather than wrapping on an oversized report.
const storageUsageSQL = `SELECT u.id user_id,u.subject,
 CASE WHEN strpos(u.subject,'@')>1 THEN u.subject ELSE '' END email, u.subject display_name,
 u.cloud_storage_quota_bytes custom_quota_bytes,
 coalesce(u.cloud_storage_quota_bytes,p.default_cloud_storage_quota_bytes) effective_quota_bytes,
 least(9223372036854775807,files.bot+files.worker)::bigint used_bytes,
 least(9223372036854775807,files.bot)::bigint bot_used_bytes,files.worker worker_used_bytes,
 greatest(0,coalesce(u.cloud_storage_quota_bytes,p.default_cloud_storage_quota_bytes)-files.bot-files.worker)::bigint free_bytes,
 greatest(u.cloud_storage_updated_at,CASE WHEN u.cloud_storage_quota_bytes IS NULL THEN p.updated_at END) updated_at
 FROM users u JOIN platform_settings p ON p.key='cloud_storage'
 CROSS JOIN LATERAL (SELECT
 coalesce((SELECT file_bytes FROM cloud_storage_reports WHERE user_id=u.id AND source='bot'),0)::numeric
 + (SELECT coalesce(sum(octet_length(v.content)),0) FROM skill_versions v JOIN skills s ON (s.user_id,s.id)=(v.user_id,v.skill_id) WHERE s.user_id=u.id AND NOT s.builtin)
 + (SELECT coalesce(sum(size_bytes),0) FROM session_attachments WHERE user_id=u.id)
 + (SELECT coalesce(sum(octet_length(body)),0) FROM artifact_versions WHERE user_id=u.id) bot,
 coalesce((SELECT file_bytes FROM cloud_storage_reports WHERE user_id=u.id AND source='worker'),0)
 + (SELECT coalesce(sum(reserved_bytes),0) FROM task_reports WHERE user_id=u.id) worker) files`

func storageSnapshot(ctx context.Context, q querier, user string) cloudStorage {
	var s cloudStorage
	err := q.QueryRowContext(ctx, `SELECT effective_quota_bytes,used_bytes,bot_used_bytes,worker_used_bytes,free_bytes FROM (`+storageUsageSQL+` WHERE u.id=$1) usage`, user).Scan(&s.QuotaBytes, &s.UsedBytes, &s.BotUsedBytes, &s.WorkerUsedBytes, &s.FreeBytes)
	require(err != sql.ErrNoRows, 404, "user not found")
	must(err)
	return s
}

func allowsStorage(s cloudStorage, delta int64) bool {
	return delta < 0 || (s.UsedBytes <= s.QuotaBytes && delta <= s.QuotaBytes-s.UsedBytes)
}

var errStaleReport = errors.New("stale or conflicting storage report")

// Only absolute, monotonic source reports can replace a count. An exact retry
// is harmless. The source row lock and its outbox write commit together.
func (a *app) storeReport(ctx context.Context, user, source string, revision, n int64) error {
	t, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	insert, err := t.ExecContext(ctx, `INSERT INTO cloud_storage_reports(user_id,source,revision,file_bytes) VALUES($1,$2,$3,$4) ON CONFLICT DO NOTHING`, user, source, revision, n)
	if err != nil {
		return err
	}
	inserted, err := insert.RowsAffected()
	if err != nil {
		return err
	}
	var oldRevision, previous int64
	if inserted == 0 {
		if err = t.QueryRowContext(ctx, `SELECT revision,file_bytes FROM cloud_storage_reports WHERE user_id=$1 AND source=$2 FOR UPDATE`, user, source).Scan(&oldRevision, &previous); err != nil {
			return err
		}
		if revision < oldRevision || revision == oldRevision && previous != n {
			return errStaleReport
		}
		if _, err = t.ExecContext(ctx, `UPDATE cloud_storage_reports SET revision=$3,file_bytes=$4 WHERE user_id=$1 AND source=$2`, user, source, revision, n); err != nil {
			return err
		}
	}
	if previous != n {
		if _, err = t.ExecContext(ctx, storageEventSQL, user); err != nil {
			return err
		}
	}
	return t.Commit()
}

const storageEventSQL = `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('cloud_storage.updated',$1,'workspace',$1,'{}')`

// Core leadership is exclusive. A closed channel wakes only writers for this
// account; the mutex never covers disk, SQL, network I/O or a backoff wait.
type storageLeases struct {
	sync.Mutex
	byUser  map[string]*storageLease
	byToken map[string]*storageLease
}
type storageLease struct {
	user, token string
	done        chan struct{}
	timer       *time.Timer
}

func (l *storageLeases) acquire(ctx context.Context, user string) (string, error) {
	for delay := 25 * time.Millisecond; ; delay = min(delay*2, 400*time.Millisecond) {
		l.Lock()
		if ctx.Err() != nil {
			l.Unlock()
			return "", ctx.Err()
		}
		if l.byUser == nil {
			l.byUser = map[string]*storageLease{}
			l.byToken = map[string]*storageLease{}
		}
		held := l.byUser[user]
		if held == nil {
			lease := &storageLease{user: user, token: id() + id(), done: make(chan struct{})}
			l.byUser[user] = lease
			l.byToken[lease.token] = lease
			l.Unlock()
			return lease.token, nil
		}
		l.Unlock()
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-held.done:
		case <-time.After(delay):
		}
	}
}

func (l *storageLeases) release(user, token string) {
	l.Lock()
	defer l.Unlock()
	if lease := l.byToken[token]; lease != nil && (user == "" || lease.user == user) {
		if lease.timer != nil {
			lease.timer.Stop()
		}
		delete(l.byToken, token)
		delete(l.byUser, lease.user)
		close(lease.done)
	}
}

func (a *app) grantStorageLease(w http.ResponseWriter, r *http.Request, user string) {
	token := a.storageLease(r.Context(), user)
	// Only remote leases need crash expiry. In-process writers always defer release.
	l := &a.leases
	l.Lock()
	l.byToken[token].timer = time.AfterFunc(12*time.Minute, func() { l.release(user, token) })
	l.Unlock()
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Content-Type", "application/json")
	if r.Context().Err() != nil || json.NewEncoder(w).Encode(map[string]string{"lease": token}) != nil {
		l.release(user, token)
	}
}

// Only bootstrap from the environment once. The first admin edit is also
// authoritative if an installation was provisioned before its first boot.
func (a *app) initCloudStorage(ctx context.Context) {
	tx(ctx, a.db, func(t *sql.Tx) {
		var initialized bool
		must(t.QueryRowContext(ctx, "SELECT value='initialized' FROM platform_settings WHERE key='cloud_storage' FOR UPDATE").Scan(&initialized))
		if initialized {
			return
		}
		n, err := strconv.ParseInt(env("SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES", "5368709120"), 10, 64)
		require(err == nil && n >= 64<<20 && n <= 10<<40, 500, "invalid SKIFF_DEFAULT_CLOUD_STORAGE_QUOTA_BYTES")
		exec(ctx, t, "UPDATE platform_settings SET value='initialized',default_cloud_storage_quota_bytes=$1 WHERE key='cloud_storage'", n)
	})
}

func requireCapacityRange(n int64) {
	require(n >= 64<<20 && n <= 10<<40, 400, "容量应在 64 MiB 到 10 TiB 之间 / Capacity must be between 64 MiB and 10 TiB")
}

func (a *app) adminCloudStorage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if r.Method == "GET" {
		query := strings.TrimSpace(r.URL.Query().Get("q"))
		jsonOut(w, 200, one(ctx, a.db, `SELECT default_cloud_storage_quota_bytes default_quota_bytes,
   coalesce((SELECT json_agg(x ORDER BY subject,user_id) FROM (`+storageUsageSQL+` WHERE strpos(lower(u.subject),lower($1))>0 OR strpos(u.id,lower($1))>0) x),'[]') users
   FROM platform_settings WHERE key='cloud_storage'`, query))
		return
	}
	i := readInput(w, r)
	require(len(i) == 1, 400, "invalid storage configuration")
	user := r.PathValue("user_id")
	if user == "" {
		n := i.integer("default_quota_bytes")
		requireCapacityRange(n)
		tx(ctx, a.db, func(t *sql.Tx) {
			changed(ctx, t, `UPDATE platform_settings SET value='initialized',default_cloud_storage_quota_bytes=$1,updated_at=clock_timestamp() WHERE key='cloud_storage'`, n)
			exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) SELECT 'cloud_storage.updated',id,'workspace',id,'{}' FROM users WHERE cloud_storage_quota_bytes IS NULL`)
		})
		jsonOut(w, 200, map[string]int64{"default_quota_bytes": n})
		return
	}
	safeID(user)
	var custom *int64
	if string(i["quota_bytes"]) != "null" {
		n := i.integer("quota_bytes")
		custom = &n
	}
	require(exists(ctx, a.db, "SELECT 1 FROM users WHERE id=$1", user), 404, "user not found")
	defer a.releaseWriter(a.storageLease(ctx, user))
	a.reportBotFiles(ctx, user)
	var effective, used int64
	tx(ctx, a.db, func(t *sql.Tx) {
		must(t.QueryRowContext(ctx, `SELECT default_cloud_storage_quota_bytes FROM platform_settings WHERE key='cloud_storage' FOR SHARE`).Scan(&effective))
		if custom != nil {
			effective = *custom
		}
		used = storageSnapshot(ctx, t, user).UsedBytes
		if effective <= used {
			return
		}
		requireCapacityRange(effective)
		changed(ctx, t, `UPDATE users SET cloud_storage_quota_bytes=$2,cloud_storage_updated_at=clock_timestamp() WHERE id=$1`, user, custom)
		exec(ctx, t, storageEventSQL, user)
	})
	if effective <= used {
		jsonOut(w, 400, map[string]any{"code": "QUOTA_BELOW_USED", "error": "新容量必须大于该用户当前已用空间 / New capacity must exceed this user’s current usage", "used_bytes": used})
		return
	}
	jsonOut(w, 200, map[string]any{"user_id": user, "custom_quota_bytes": custom, "effective_quota_bytes": effective})
}
