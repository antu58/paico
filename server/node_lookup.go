package main

import (
	"context"
	"encoding/json"

	"github.com/antu58/paico/packages/protocol"
)

// Only account-owned execution registrations and explicitly whitelisted fields
// are exposed. Browser presence and mobile devices are never execution nodes.
func (a *app) lookupNodes(ctx context.Context, q querier, p actor, onlineOnly, direct bool) json.RawMessage {
	nodes := map[string]executionNode{}
	for _, n := range a.executionNodes(ctx, q, p) {
		if n.DeviceType != "cloud" && len(n.Engines) > 0 {
			nodes[n.ID] = n
		}
	}
	return cleanTelemetryRows(many(ctx, q, `SELECT n.id AS node_id,COALESCE(NULLIF(n.alias, ''), n.name) AS name,n.name AS original_name,n.alias,CASE WHEN n.device_type='cloud' THEN 'cloud' ELSE 'device' END AS kind,n.device_type,n.online,n.accepting_work,n.os_version,n.metrics,
 ($4 AND n.owner_subject=$3 AND n.device_type IN ('desktop','server')) AS owned,
 n.default_worker_engine,COALESCE((SELECT json_agg(json_build_object('engine',na.engine,'name',na.name,'ready',na.ready AND na.enabled AND n.online AND n.accepting_work,'model',na.model,'thinking',na.thinking) ORDER BY na.engine) FROM node_agents na WHERE na.user_id=n.user_id AND na.node_id=n.id),'[]') AS agents
 FROM agent_nodes n WHERE n.user_id=$1 AND n.supports_agents AND n.device_type IN ('cloud','desktop','server') AND (NOT $2 OR n.online)
 ORDER BY n.name,n.id`, p.UserID, onlineOnly, p.Subject, direct), func(row map[string]json.RawMessage) {
		if string(row["owned"]) == "true" {
			var m protocol.NodeMetrics
			if json.Unmarshal(row["metrics"], &m) == nil && m.UserHome != "" {
				row["user_home"] = mustJSON(m.UserHome)
			}
		}
		cleanNodeStatusAndAgents(row)
		var node string
		must(json.Unmarshal(row["node_id"], &node))
		if n, ok := nodes[node]; ok {
			var catalog []map[string]any
			for _, m := range n.facts.catalog() {
				c := protocol.ModelSelection{Engine: m.Engine, Provider: m.Provider, Model: m.Model}
				if _, status := n.worker(c); status == "ready" {
					catalog = append(catalog, map[string]any{"engine": m.Engine, "provider": m.Provider, "model": m.Model, "thinking_levels": m.ThinkingLevels})
				}
			}
			if len(catalog) > 0 {
				row["model_catalog"] = mustJSON(catalog)
				if c, status := n.worker(protocol.ModelSelection{}); status == "ready" {
					row["default_worker_model"] = mustJSON(map[string]string{"engine": c.Engine, "provider": c.Provider, "model": c.Model, "thinking": c.Thinking})
				}
			}
		}
		delete(row, "owned")
		delete(row, "metrics")
	})
}
