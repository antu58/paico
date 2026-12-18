package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

type sharedNodeKey struct{}

func sharedNodeRequest(r *http.Request) bool { return r.Context().Value(sharedNodeKey{}) == true }

func tenantNodeToken(secret, user string) string {
	mac := hmac.New(sha256.New, []byte(secret))
	mac.Write([]byte("skiff/cloud-node/v1/" + user))
	return "node." + user + "." + hex.EncodeToString(mac.Sum(nil))
}
func (a *app) sharedUsers(w http.ResponseWriter, r *http.Request) {
	secret := os.Getenv("CLOUD_NODE_SECRET")
	require(len(secret) >= 32 && hmac.Equal([]byte(singleHeader(r, "Authorization")), []byte("Bearer "+secret)), 401, "shared node credential required")
	var revision string
	must(a.db.QueryRowContext(r.Context(), "SELECT value FROM platform_settings WHERE key='cloud_inventory'").Scan(&revision))
	tag := `"` + revision + `"`
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("ETag", tag)
	if r.Header.Get("If-None-Match") == tag {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	rows, err := a.db.QueryContext(r.Context(), "SELECT id FROM users WHERE deleted_at IS NULL ORDER BY id")
	must(err)
	defer rows.Close()
	users := map[string]string{}
	for rows.Next() {
		var user string
		must(rows.Scan(&user))
		users[user] = tenantNodeToken(secret, user)
	}
	must(rows.Err())
	jsonOut(w, 200, users)
}

func (a *app) nodeAuth(next http.HandlerFunc, fallback http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		header := singleHeader(r, "Authorization")
		if !strings.HasPrefix(header, "Bearer node.") && fallback != nil {
			fallback(w, r)
			return
		}
		pieces := strings.Split(strings.TrimPrefix(header, "Bearer "), ".")
		secret := os.Getenv("CLOUD_NODE_SECRET")
		require(len(secret) >= 32 && len(pieces) == 3 && validID.MatchString(pieces[1]) && hmac.Equal([]byte(header), []byte("Bearer "+tenantNodeToken(secret, pieces[1]))), 401, "invalid node credential")
		p := actor{UserID: pieces[1], Expires: time.Now().Add(24 * time.Hour)}
		require(a.db.QueryRowContext(r.Context(), "SELECT subject FROM users WHERE id=$1 AND deleted_at IS NULL", p.UserID).Scan(&p.Subject) == nil, 403, "unknown node owner")
		ctx := context.WithValue(r.Context(), contextKey{}, p)
		next(w, r.WithContext(context.WithValue(ctx, sharedNodeKey{}, true)))
	}
}

func (a *app) workerStorage(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	i := readInput(w, r)
	ctx := r.Context()
	switch r.PathValue("action") {
	case "lease":
		a.grantStorageLease(w, r, p.UserID)
		return
	case "release":
		a.leases.release(p.UserID, i.str("lease"))
		jsonOut(w, 200, struct{}{})
		return
	case "report":
		rev, n := i.integer("revision"), i.integer("file_bytes")
		require(rev > 0 && n >= 0, 400, "invalid storage report")
		err := a.storeReport(ctx, p.UserID, "worker", rev, n)
		require(err != errStaleReport, 409, errStaleReport.Error())
		must(err)
	case "check":
		s := storageSnapshot(ctx, a.db, p.UserID)
		if !allowsStorage(s, i.integer("incoming_bytes")) {
			panic(quotaExceeded{s})
		}
		jsonOut(w, 200, s)
		return
	default:
		fail(404, "unknown operation")
	}
	jsonOut(w, 200, storageSnapshot(ctx, a.db, p.UserID))
}

// Recheck the operations switch when a queued cloud job gets its slot.
func (a *app) admitCloudAgent(w http.ResponseWriter, r *http.Request) {
	a.cloudAgentSyncMu.RLock()
	defer a.cloudAgentSyncMu.RUnlock()
	if a.cloudPolicy.Load() != nil {
		user, ctx := who(r).UserID, r.Context()
		var d platformChatDefaults
		var kind string
		err := a.db.QueryRowContext(ctx, "SELECT auth_kind,engine,model,thinking FROM workers WHERE user_id=$1 AND id=$2 AND node_id='cloud' AND status IN ('queued','running')", user, safeID(r.PathValue("id"))).Scan(&kind, &d.Engine, &d.Model, &d.Thinking)
		require(err == nil && (kind == "cli_login") == a.userManaged(), 409, "cloud account changed")
		if a.userManaged() {
			require(readInput(w, r).str("auth_kind") == "cli_login", 409, setupRequired)
			p, ok := a.cloudPreference(ctx, a.db, user)
			require(ok && p.Exec != nil && *p.Exec == d && a.personalWorkerReady(ctx, a.db, user, d.Engine), 409, setupRequired)
			if d.Engine == "agy" {
				c, reachable := a.cliProbe(ctx, user, nil)
				require(reachable && c.googleReady(p), 409, setupRequired)
			}
			jsonOut(w, 200, struct{}{})
			return
		}
		require(d == a.execDefaults(), 409, "cloud account changed")
	}
	require(exists(r.Context(), a.db, "SELECT 1 FROM workers w JOIN node_agents a ON (a.user_id,a.node_id,a.engine)=(w.user_id,w.node_id,w.engine) JOIN platform_cloud_agents p ON p.engine=w.engine WHERE w.user_id=$1 AND w.id=$2 AND w.node_id='cloud' AND w.status IN ('queued','running') AND a.enabled AND a.ready AND p.enabled", who(r).UserID, safeID(r.PathValue("id"))), 409, "云电脑执行引擎未开放或不可用")
	jsonOut(w, 200, struct{}{})
}
func (a *app) pushWorkspaceCleanups(ctx context.Context, user string, n *nodeConn) bool {
	rows, err := a.db.QueryContext(ctx, "SELECT worker_id,remove_workspace FROM worker_workspace_cleanups WHERE user_id=$1 ORDER BY worker_id LIMIT 64", user)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var m protocol.Message
		m.Type = "worker_workspace_cleanup"
		if rows.Scan(&m.WorkerID, &m.RemoveWorkspace) != nil || n.send(m) != nil {
			return false
		}
	}
	return rows.Err() == nil
}
