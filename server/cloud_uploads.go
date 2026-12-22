package main

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
)

// Both writers hold userLock. A disconnect is not a deletion: only reset a
// preference that still names the removed registration. Invalidate the profile
// projection in the same transaction, including for other signed-in clients.
func setUploadTarget(ctx context.Context, t *sql.Tx, user, target, removed string) {
	exec(ctx, t, `WITH updated AS (
		UPDATE users SET default_upload_node_id=nullif($2,'') WHERE id=$1 AND default_upload_node_id IS DISTINCT FROM nullif($2,'')
		AND ($3='' OR default_upload_node_id=$3) RETURNING id
	) INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload)
	SELECT 'profile.updated',id,'profile',id,'{"operation":"update"}' FROM updated`, user, target, removed)
}

func (a *app) updateUploadTarget(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	i := readInput(w, r)
	node := i.raw("node_id")
	require(len(i) == 1 && (string(i["node_id"]) == "null" || validNode.MatchString(node) && !strings.HasPrefix(node, "browser-")), 400, "invalid upload target")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if node != "" {
			require(exists(ctx, t, `SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND owner_subject=$3
				AND supports_file_transfer AND (device_type IN ('desktop','server') OR device_type='cloud' AND host_protocol=1) FOR SHARE`, p.UserID, node, p.Subject), 404, "upload target not found")
		}
		setUploadTarget(ctx, t, p.UserID, node, "")
	})
	jsonOut(w, 200, map[string]any{"default_upload_node_id": i.nullable("node_id")})
}
