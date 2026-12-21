package main

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/json"
	"fmt"

	"github.com/antu58/paico/packages/protocol"
)

// The reserved, non-login principal exists only for the credential FK and
// encrypted owner namespace. It has no Identity subject, node or workspace.
const providerPool = protocol.ProviderPool

func (a *app) loadCloudPolicy(ctx context.Context) {
	ensureProviderPool(ctx, a.db)
}

func ensureProviderPool(ctx context.Context, q querier) {
	exec(ctx, q, `INSERT INTO users(id,subject,deleted_at,memory_upkeep_enabled)
		VALUES($1,'',now(),false) ON CONFLICT(id) DO NOTHING`, providerPool)
	require(exists(ctx, q, "SELECT FROM users WHERE id=$1 AND subject='' AND deleted_at IS NOT NULL", providerPool), 500, "invalid provider namespace")
}

// Dispatch, resume and preference commits cannot straddle revocation.
func providerLock(ctx context.Context, t *sql.Tx) {
	exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
}

func providerReadLock(ctx context.Context, t *sql.Tx) {
	exec(ctx, t, "SELECT pg_advisory_xact_lock_shared(4075140)")
}

// Platform execution uses the registered shared host, never a chat probe.
// Each tenant connection reports the same host's installation.
func (a *app) workerSnapshot(ctx context.Context) cloudAgentSnapshot {
	s := cloudAgentSnapshot{enabled: a.cloudAgentSnapshot().enabled, probes: map[string]protocol.AgentProbeStatus{}}
	var raw []byte
	err := a.db.QueryRowContext(ctx, `SELECT agent_probes FROM agent_nodes WHERE id='cloud' AND online AND supports_agents ORDER BY last_seen DESC LIMIT 1`).Scan(&raw)
	mustUnlessNoRows(err)
	var probes []protocol.AgentProbeStatus
	if err == nil && json.Unmarshal(raw, &probes) == nil {
		s.reachable = true
		for _, p := range probes {
			if validChatEngine(p.Engine) {
				s.probes[p.Engine] = a.cleanCloudProbe(p)
			}
		}
	}
	return s
}
func (a *app) personalWorkerReady(ctx context.Context, q querier, user, engine string) bool {
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(user, "cloud")]
	if engine == "pi" {
		defer a.nodesMu.Unlock()
		return n != nil && n.piWorkerSupported
	}
	supported := n != nil && n.userCLISupported
	a.nodesMu.Unlock()
	return supported && exists(ctx, q, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='cloud' AND online AND supports_agents AND agent_probes @> jsonb_build_array(jsonb_build_object('engine',$2::text,'found',true))", user, engine)
}

// The platform's registration and quota probes must never stand in for a
// personal login. Keep legacy node readers in sync with the execution default.
func (a *app) projectSelection(ctx context.Context, q querier, user string, row map[string]json.RawMessage) {
	if string(row["node_id"]) != `"cloud"` {
		return
	}
	row["agent_probes"] = json.RawMessage("[]")
	p, ok := a.cloudPreference(ctx, q, user)
	row["default_worker_engine"] = json.RawMessage("null")
	row["agents"] = json.RawMessage("[]")
	row["engines"] = json.RawMessage("[]")
	if !ok {
		return
	}
	d := p.Exec
	row["default_worker_engine"] = mustJSON(d.Engine)
	ready := string(row["online"]) == "true" && a.personalWorkerReady(ctx, q, user, d.Engine)
	if ready {
		row["engines"] = mustJSON([]string{d.Engine})
	}
	// Non-security identifier, byte-compatible with the historical PG projection.
	agentID := fmt.Sprintf("%x", md5.Sum([]byte(user+":cloud:"+d.Engine)))
	name := externalAgentNames[d.Engine]
	if d.Engine == "pi" {
		name = "Pi"
	}
	row["agents"] = mustJSON([]map[string]any{{
		"id": agentID, "engine": d.Engine, "name": name,
		"command": "", "auth_status": "not_required", "enabled": true, "ready": ready,
		"model": d.Model, "thinking": d.Thinking,
	}})
}
