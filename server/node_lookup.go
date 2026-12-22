package main

import (
	"context"
	"encoding/json"
)

// Only account-owned execution registrations and explicitly whitelisted fields
// are exposed. Browser presence and mobile devices are never execution nodes.
func (a *app) lookupNodes(ctx context.Context, q querier, p actor, onlineOnly bool) json.RawMessage {
	return cleanTelemetryRows(many(ctx, q, `SELECT n.id AS node_id,COALESCE(NULLIF(n.alias, ''), n.name) AS name,n.name AS original_name,n.alias,CASE WHEN n.device_type='cloud' THEN 'cloud' ELSE 'device' END AS kind,n.device_type,n.online,n.os_version,n.metrics,
 n.default_worker_engine,COALESCE((SELECT json_agg(json_build_object('engine',na.engine,'name',na.name,'ready',na.ready AND na.enabled AND n.online,'model',na.model,'thinking',na.thinking) ORDER BY na.engine) FROM node_agents na WHERE na.user_id=n.user_id AND na.node_id=n.id),'[]') AS agents
 FROM agent_nodes n WHERE n.user_id=$1 AND n.supports_agents AND n.device_type IN ('cloud','desktop','server') AND (NOT $2 OR n.online)
 ORDER BY n.name,n.id`, p.UserID, onlineOnly), func(row map[string]json.RawMessage) {
		cleanNodeRow(row)
		delete(row, "tools")
		delete(row, "metrics")
	})
}
