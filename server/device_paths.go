package main

import (
	"context"
	"database/sql"

	"github.com/antu58/paico/packages/protocol"
)

func executionDirectory(ctx context.Context, t *sql.Tx, p actor, node *nodeConn, nodeID, raw string) string {
	var home string
	err := t.QueryRowContext(ctx, `SELECT coalesce(metrics->>'user_home','')
	 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$3 AND online AND owner_subject=$4`, p.UserID, nodeID, node.generation, p.Subject).Scan(&home)
	require(err != sql.ErrNoRows, 409, "device reconnecting")
	must(err)
	if raw == "" {
		return ""
	}
	target, ok := deviceDirectoryPath(protocol.ExpandDeviceHome(raw, home))
	require(ok && len(target) <= 2048 && localFileText(target, 2048), 400, "absolute execution directory required")
	return target
}

func deviceHome(ctx context.Context, q querier, p actor, node string) string {
	var home string
	mustUnlessNoRows(q.QueryRowContext(ctx, `SELECT coalesce(metrics->>'user_home','') FROM agent_nodes WHERE user_id=$1 AND owner_subject=$2 AND id=$3 AND device_type IN ('desktop','server')`, p.UserID, p.Subject, node).Scan(&home))
	return home
}
