package main

import (
	"context"
	"encoding/json"

	"github.com/lib/pq"
)

// Only account-owned execution registrations and explicitly whitelisted fields
// are exposed. Browser presence and mobile devices are never execution nodes.
func (a *app) lookupNodes(ctx context.Context, q querier, p actor, project string, onlineOnly bool) json.RawMessage {
	snapshot := a.cloudAgentSnapshot()
	return cleanTelemetryRows(many(ctx, q, `SELECT n.id AS node_id,COALESCE(NULLIF(n.alias, ''), n.name) AS name,n.name AS original_name,n.alias,n.kind,n.device_type,n.online,n.os_version,
 ($2::text IS NULL AND false) AS associated_with_project,
 n.default_worker_engine,COALESCE((SELECT json_agg(json_build_object('engine',na.engine,'name',na.name,'ready',na.ready AND na.enabled AND n.online,'model',na.model,'thinking',na.thinking) ORDER BY CASE WHEN n.id='cloud' THEN na.is_builtin END DESC,na.engine) FROM node_agents na WHERE na.user_id=n.user_id AND na.node_id=n.id AND (n.id<>'cloud' OR (na.is_builtin AND $5) OR (na.enabled AND na.ready AND na.engine=ANY($4::text[])))),'[]') AS agents
 FROM agent_nodes n WHERE n.user_id=$1 AND n.supports_agents AND n.device_type IN ('cloud','desktop','server') AND (NOT $3 OR n.online)
 ORDER BY (n.id='cloud') DESC,n.name,n.id`, p.UserID, project, onlineOnly, pq.Array(snapshot.activeEngines()), snapshot.builtinOpen()), func(row map[string]json.RawMessage) {
		cleanCloudNodeRow(row, snapshot)
		a.projectSelection(ctx, q, p.UserID, row)
	})
}
