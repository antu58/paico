package resource

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/antu58/skiff/resource/account"
)

func (a *Service) storageRoutes(m *http.ServeMux) {
	m.HandleFunc("GET /internal/users/{id}/policy", a.internal(func(w http.ResponseWriter, r *http.Request) {
		p, err := account.ResolveUserPolicy(r.Context(), a.db, safeID(r.PathValue("id")))
		must(err)
		jsonOut(w, 200, p)
	}))
	m.HandleFunc("GET /internal/users/{id}/llm-usage", a.internal(func(w http.ResponseWriter, r *http.Request) {
		s, err := (account.LLMQuotaGuard{DB: a.db}).Summary(r.Context(), safeID(r.PathValue("id")))
		must(err)
		jsonOut(w, 200, s)
	}))
	for _, route := range []string{"GET /internal/storage/{id}", "POST /internal/storage/{id}/check", "POST /internal/storage/{id}/initial-check"} {
		m.HandleFunc(route, a.internal(func(w http.ResponseWriter, r *http.Request) {
			user := safeID(r.PathValue("id"))
			var metadata *int64
			var incoming int64
			if r.Method == "POST" {
				i := readInput(w, r)
				incoming = i.integer("incoming_bytes")
				if _, ok := i["metadata_bytes"]; ok {
					v := i.integer("metadata_bytes")
					require(v >= 0, 400, "invalid metadata bytes")
					metadata = &v
				}
			}
			s, err := account.Snapshot(r.Context(), a.db, user, metadata, route == "POST /internal/storage/{id}/initial-check")
			must(err)
			if r.Method == "POST" && !account.Allows(s, incoming) {
				jsonOut(w, 413, struct {
					account.Storage
					Code  string `json:"code"`
					Error string `json:"error"`
				}{s, "CLOUD_STORAGE_QUOTA_EXCEEDED", "CLOUD_STORAGE_QUOTA_EXCEEDED: Cloud storage quota exceeded. Free up projects or sessions."})
				return
			}
			jsonOut(w, 200, s)
		}))
	}
	m.HandleFunc("PUT /internal/storage/{id}/reports/{source}", a.internal(a.reportStorage))
	m.HandleFunc("POST /internal/storage/{id}/lease", a.internal(func(w http.ResponseWriter, r *http.Request) {
		user := safeID(r.PathValue("id"))
		require(exists(r.Context(), a.db, "SELECT 1 FROM users WHERE id=$1", user), 404, "user not found")
		ch, _ := a.writers.LoadOrStore(user, make(chan struct{}, 1))
		lock := ch.(chan struct{})
		select {
		case lock <- struct{}{}:
		case <-time.After(250 * time.Millisecond):
			jsonOut(w, http.StatusTooManyRequests, map[string]string{"code": "storage_busy"})
			return
		case <-r.Context().Done():
			return
		}
		token := id() + id()
		a.leases.Store(token, lock)
		time.AfterFunc(12*time.Minute, func() { a.releaseStorage(token) })
		w.Header().Set("Content-Type", "application/json")
		if r.Context().Err() != nil || json.NewEncoder(w).Encode(map[string]string{"lease": token}) != nil {
			a.releaseStorage(token)
		}
	}))
	m.HandleFunc("POST /internal/storage/release", a.internal(func(w http.ResponseWriter, r *http.Request) {
		a.releaseStorage(readInput(w, r).str("lease"))
		jsonOut(w, 200, struct{}{})
	}))
}
func (a *Service) releaseStorage(token string) {
	if ch, ok := a.leases.LoadAndDelete(token); ok {
		<-ch.(chan struct{})
	}
}
func (a *Service) reportStorage(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	user, source := safeID(r.PathValue("id")), r.PathValue("source")
	require(source == "bot" || source == "worker", 400, "invalid storage source")
	i := readInput(w, r)
	revision, n := i.integer("revision"), i.integer("file_bytes")
	require(revision > 0 && n >= 0, 400, "invalid storage report")
	tx(ctx, a.db, func(t *sql.Tx) {
		_, err := account.ResolveUserPolicy(ctx, t, user)
		must(err)
		var previous int64
		err = t.QueryRowContext(ctx, "SELECT file_bytes FROM cloud_storage_reports WHERE user_id=$1 AND source=$2 FOR UPDATE", user, source).Scan(&previous)
		if err != nil && err != sql.ErrNoRows {
			must(err)
		}
		same := previous == n
		result, err := t.ExecContext(ctx, `INSERT INTO cloud_storage_reports(user_id,source,revision,file_bytes) VALUES($1,$2,$3,$4)
   ON CONFLICT(user_id,source) DO UPDATE SET revision=excluded.revision,file_bytes=excluded.file_bytes WHERE cloud_storage_reports.revision<excluded.revision`, user, source, revision, n)
		must(err)
		changed, err := result.RowsAffected()
		must(err)
		if changed == 0 {
			require(exists(ctx, t, "SELECT 1 FROM cloud_storage_reports WHERE user_id=$1 AND source=$2 AND revision=$3 AND file_bytes=$4", user, source, revision, n), 409, "stale or conflicting storage report")
			return
		}
		if same {
			return
		}
		exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('cloud_storage.updated',$1,'workspace',$1,'{}')`, user)
	})
	s, err := account.Snapshot(ctx, a.db, user, nil, false)
	must(err)
	jsonOut(w, 200, s)
}
