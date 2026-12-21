package main

import (
	"context"
	"crypto/md5"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"

	"github.com/antu58/paico/packages/protocol"
)

const platformModelRequired = "PLATFORM_MODEL_REQUIRED: 请先在后台至少配置一个可用模型或智能体，并设置可用的对话和执行模型，再开启平台统一配置"

type cloudModelPolicy struct {
	Personal bool
	Exec     platformChatDefaults
}

func (a *app) userManaged() bool { p := a.cloudPolicy.Load(); return p != nil && p.Personal }
func (a *app) execDefaults() platformChatDefaults {
	if p := a.cloudPolicy.Load(); p != nil {
		return p.Exec
	}
	return platformChatDefaults{}
}
func putSetting(ctx context.Context, t *sql.Tx, key, value string) {
	exec(ctx, t, `INSERT INTO platform_settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=clock_timestamp()`, key, value)
}

// The database is authoritative after first boot. Never use a stale env var
// to undo an operator's switch (or enable a platform with no working model).
func (a *app) loadCloudPolicy(ctx context.Context) {
	p := cloudModelPolicy{Personal: true, Exec: platformChatDefaults{}}
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
		must(t.QueryRowContext(ctx, "SELECT value::boolean FROM platform_settings WHERE key='user_managed_models' FOR UPDATE").Scan(&p.Personal))
		var raw string
		err := t.QueryRowContext(ctx, "SELECT value FROM platform_settings WHERE key='platform_exec_defaults'").Scan(&raw)
		if err == nil {
			must(json.Unmarshal([]byte(raw), &p.Exec))
		} else if err != sql.ErrNoRows {
			must(err)
		}
		if !exists(ctx, t, "SELECT 1 FROM platform_settings WHERE key='cloud_policy_initialized'") {
			mode := env("SKIFF_CLOUD_AUTH_MODE", "user_cli")
			require(mode == "user_cli" || mode == "platform_managed", 500, "invalid SKIFF_CLOUD_AUTH_MODE")
			if mode == "platform_managed" && p.Personal && a.usableDefaults(ctx, a.platformChatDefaults(), p.Exec) {
				p.Personal = false
				putSetting(ctx, t, "user_managed_models", "false")
			}
			putSetting(ctx, t, "cloud_policy_initialized", "true")
		}
	})
	a.setCloudPolicy(&p)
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
func validPlatformTarget(d platformChatDefaults, s cloudAgentSnapshot, execution bool) bool {
	target, problem := d.resolve(s)
	if problem != nil || target.Model == "" {
		return false
	}
	if execution && !s.active(d.Engine) {
		return false
	}
	return slices.ContainsFunc(s.probes[d.Engine].Models, func(m protocol.AgentModelCapability) bool { return m.ID == target.Model })
}
func (a *app) usableDefaults(ctx context.Context, chat, execution platformChatDefaults) bool {
	s := a.cloudAgentSnapshot()
	return validPlatformTarget(chat, s, false) && validPlatformTarget(execution, a.workerSnapshot(ctx), true)
}
func (a *app) adminModelPolicy(w http.ResponseWriter, r *http.Request, i input) {
	ctx := r.Context()
	var managed *bool
	var execution *platformChatDefaults
	if raw, ok := i["user_managed_models"]; ok {
		require(json.Unmarshal(raw, &managed) == nil && managed != nil, 400, "invalid user_managed_models")
	}
	if raw, ok := i["exec"]; ok {
		require(json.Unmarshal(raw, &execution) == nil && execution != nil && validChatEngine(execution.Engine), 400, "invalid execution default")
	}
	require(len(i) == 1 || (len(i) == 2 && managed != nil && execution != nil), 400, "invalid platform configuration")
	if execution != nil || managed != nil && !*managed {
		a.refreshCloudAgents(ctx, true, true)
	}
	a.cloudAgentSyncMu.Lock()
	defer a.cloudAgentSyncMu.Unlock()
	next := cloudModelPolicy{Personal: a.userManaged(), Exec: a.execDefaults()}
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
		if execution != nil {
			s := a.workerSnapshot(ctx)
			next.Exec = execution.normalized(s)
			require(validPlatformTarget(next.Exec, s, true), 409, platformModelRequired)
			putSetting(ctx, t, "platform_exec_defaults", string(mustJSON(next.Exec)))
		}
		if managed != nil {
			next.Personal = *managed
		}
		if !next.Personal {
			require(a.usableDefaults(ctx, readPlatformChatDefaults(ctx, t), next.Exec), 409, platformModelRequired)
		}
		putSetting(ctx, t, "user_managed_models", strconv.FormatBool(next.Personal))
		putSetting(ctx, t, "cloud_policy_initialized", "true")
		notifyCLI(ctx, t, "")
	})
	a.setCloudPolicy(&next)
	a.cloudAgentList(ctx, w)
}
func (a *app) platformView() cloudSetup {
	s, d := a.chatDefaultsSnapshot()
	target, _ := d.resolve(s)
	chat := platformChatDefaults{target.Engine, target.Model, target.Thinking}
	execution := a.execDefaults()
	return cloudSetup{Mode: "platform_managed", cliPreferences: cliPreferences{Completed: true, Chat: &chat, Exec: &execution}}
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
	var p cliPreferences
	if a.userManaged() {
		row["agent_probes"] = json.RawMessage("[]")
		if pref, ok := a.cloudPreference(ctx, q, user); ok {
			p = pref
		}
	} else {
		p = a.platformView().cliPreferences
	}
	row["default_worker_engine"] = json.RawMessage("null")
	row["agents"] = json.RawMessage("[]")
	row["engines"] = json.RawMessage("[]")
	if p.Exec == nil || p.Exec.Model == "" {
		return
	}
	d := p.Exec
	row["default_worker_engine"] = mustJSON(d.Engine)
	ready := string(row["online"]) == "true"
	if a.userManaged() {
		ready = ready && a.personalWorkerReady(ctx, q, user, d.Engine)
	} else {
		ready = ready && a.agentReady(ctx, q, user, "cloud", d.Engine, true)
	}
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
