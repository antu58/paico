package main

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/antu58/skiff/packages/protocol"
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
	rows, err := a.db.QueryContext(r.Context(), "SELECT id FROM users ORDER BY id")
	must(err)
	defer rows.Close()
	users := map[string]string{}
	for rows.Next() {
		var user string
		must(rows.Scan(&user))
		users[user] = tenantNodeToken(secret, user)
	}
	must(rows.Err())
	w.Header().Set("Cache-Control", "no-store")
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
		require(a.db.QueryRowContext(r.Context(), "SELECT subject FROM users WHERE id=$1", p.UserID).Scan(&p.Subject) == nil, 403, "unknown node owner")
		ctx := context.WithValue(r.Context(), contextKey{}, p)
		next(w, r.WithContext(context.WithValue(ctx, sharedNodeKey{}, true)))
	}
}

func (a *app) workerStorage(w http.ResponseWriter, r *http.Request) {
	p := who(r)
	i := readInput(w, r)
	path := "/internal/storage/" + p.UserID
	var out protocol.CloudStorage
	var err error
	switch r.PathValue("action") {
	case "lease":
		jsonOut(w, 200, map[string]string{"lease": a.storageLease(r.Context(), p.UserID)})
		return
	case "release":
		require(a.releaseQuotaLease(r.Context(), i.str("lease")) == nil, 503, "worker lease unavailable")
		jsonOut(w, 200, struct{}{})
		return
	case "report":
		err = a.resource.call(r.Context(), "PUT", path+"/reports/worker", map[string]int64{"revision": i.integer("revision"), "file_bytes": i.integer("file_bytes")}, &out)
	case "check":
		err = a.resource.call(r.Context(), "POST", path+"/check", map[string]int64{"incoming_bytes": i.integer("incoming_bytes")}, &out)
	default:
		fail(404, "unknown operation")
	}
	if d, ok := err.(resourceDenial); ok {
		jsonOut(w, d.status, d.body)
		return
	}
	require(err == nil, 503, "worker storage unavailable")
	jsonOut(w, 200, out)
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
			v := a.cloudView(ctx, a.db, user, true)
			require(!v.Required && v.valid(&d), 409, setupRequired)
			jsonOut(w, 200, struct{}{})
			return
		}
	}
	require(exists(r.Context(), a.db, "SELECT 1 FROM workers w JOIN node_agents a ON (a.user_id,a.node_id,a.engine)=(w.user_id,w.node_id,w.engine) JOIN platform_cloud_agents p ON p.engine=w.engine WHERE w.user_id=$1 AND w.id=$2 AND w.node_id='cloud' AND w.status IN ('queued','running') AND a.enabled AND a.ready AND p.enabled", who(r).UserID, safeID(r.PathValue("id"))), 409, "云电脑执行引擎未开放或不可用")
	jsonOut(w, 200, struct{}{})
}
func (a *app) workerFuel(w http.ResponseWriter, r *http.Request) {
	require(!a.userManaged(), 409, setupRequired)
	p := who(r)
	require(exists(r.Context(), a.db, "SELECT 1 FROM workers WHERE user_id=$1 AND id=$2 AND node_id='cloud' AND engine='pi' AND status IN ('queued','running')", p.UserID, safeID(r.PathValue("id"))), 403, "active worker required")
	require(exists(r.Context(), a.db, "SELECT 1 FROM platform_cloud_agents WHERE engine='pi' AND enabled"), 409, cloudWorkerBuiltinClosed)
	grant, err := a.resource.grant(r.Context(), p, "worker")
	if d, ok := err.(resourceDenial); ok {
		jsonOut(w, d.status, d.body)
		return
	}
	require(err == nil, 503, "worker fuel unavailable")
	w.Header().Set("Cache-Control", "no-store")
	jsonOut(w, 200, grant)
}

// Only translate the engine field of outbound jobs for pre-canonical runners.
func legacyNodeFrame(value any) any {
	switch m := value.(type) {
	case protocol.Message:
		if m.Job != nil && m.Job.Engine == "pi" {
			j := *m.Job
			j.Engine = "builtin_pi"
			m.Job = &j
		}
		return m
	case json.RawMessage:
		var cmd workerCommand
		if json.Unmarshal(m, &cmd) == nil && cmd.Job != nil && cmd.Job.Engine == "pi" {
			cmd.Job.Engine = "builtin_pi"
			return cmd
		}
	}
	return value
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
