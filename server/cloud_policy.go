package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strconv"

	"github.com/antu58/skiff/packages/protocol"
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
	return platformChatDefaults{Engine: "pi"}
}
func putSetting(ctx context.Context, t *sql.Tx, key, value string) {
	exec(ctx, t, `INSERT INTO platform_settings(key,value) VALUES($1,$2) ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=clock_timestamp()`, key, value)
}

// The database is authoritative after first boot. Never use a stale env var
// to undo an operator's switch (or enable a platform with no working model).
func (a *app) loadCloudPolicy(ctx context.Context) {
	p := cloudModelPolicy{Personal: true, Exec: platformChatDefaults{Engine: "pi"}}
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
	a.cloudPolicy.Store(&p)
}
func validPlatformTarget(d platformChatDefaults, s cloudAgentSnapshot, catalog *modelCatalog, execution bool) bool {
	target, problem := d.resolve(s, catalog)
	if problem != nil || target.Model == "" {
		return false
	}
	if d.Engine == "pi" {
		return s.builtinOpen()
	}
	if execution && !s.active(d.Engine) {
		return false
	}
	return slices.ContainsFunc(s.probes[d.Engine].Models, func(m protocol.AgentModelCapability) bool { return m.ID == target.Model })
}
func (a *app) usableDefaults(ctx context.Context, chat, execution platformChatDefaults) bool {
	s := a.cloudAgentSnapshot()
	catalog := a.llmSnapshot()
	if chat.Engine == "pi" || execution.Engine == "pi" {
		// The resource service reads its own provider keys. The shared DB lock
		// serializes this validation with provider, model and default mutations.
		var fresh protocol.FuelCatalog
		if a.resource.call(ctx, "GET", "/internal/catalog/current", nil, &fresh) != nil {
			return false
		}
		catalog = newCatalog(fresh)
	}
	return validPlatformTarget(chat, s, catalog, false) && validPlatformTarget(execution, s, catalog, true)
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
			s := a.cloudAgentSnapshot()
			next.Exec = execution.normalized(s)
			require(validPlatformTarget(next.Exec, s, a.llmSnapshot(), true), 409, platformModelRequired)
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
	a.cloudPolicy.Store(&next)
	a.cloudAgentList(w)
}
func (a *app) platformView() cloudAgentsView {
	s, d := a.chatDefaultsSnapshot()
	catalog := a.llmSnapshot()
	selection := func(d platformChatDefaults) *platformChatDefaults {
		target, _ := d.resolve(s, catalog)
		return &platformChatDefaults{Engine: target.Engine, Model: target.Model, Thinking: target.Thinking}
	}
	return cloudAgentsView{cloudSetup: cloudSetup{Mode: "platform_managed", cliPreferences: cliPreferences{Completed: true, Chat: selection(d), Exec: selection(a.execDefaults())}}, cliCatalog: cliCatalog{Engines: []cliEngine{}}}
}

func (a *app) personalWorkerReady(ctx context.Context, q querier, user, engine string) bool {
	a.nodesMu.Lock()
	n := a.nodes[nodeKey(user, "cloud")]
	supported := n != nil && n.userCLISupported
	a.nodesMu.Unlock()
	return supported && exists(ctx, q, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id='cloud' AND online AND supports_agents AND $2=ANY(detected_engines)", user, engine)
}

// The platform's registration and quota probes must never stand in for a
// personal login. Keep legacy node readers in sync with the execution default.
func (a *app) projectSelection(ctx context.Context, q querier, user string, row map[string]json.RawMessage) {
	if a.cloudPolicy.Load() == nil || string(row["node_id"]) != `"cloud"` {
		return
	}
	var p cliPreferences
	if a.userManaged() {
		p = readCLI(ctx, q, user)
		row["agent_probes"] = json.RawMessage("[]")
	} else {
		p = a.platformView().cliPreferences
	}
	row["default_worker_engine"] = json.RawMessage("null")
	row["agents"] = json.RawMessage("[]")
	row["engines"] = json.RawMessage("[]")
	if !p.Completed || p.Exec == nil {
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
	var agentID string
	must(q.QueryRowContext(ctx, "SELECT md5($1::text||':cloud:'||$2::text)", user, d.Engine).Scan(&agentID))
	row["agents"] = mustJSON([]any{map[string]any{"id": agentID, "engine": d.Engine, "name": externalAgentNames[d.Engine], "model": d.Model, "thinking": d.Thinking, "ready": ready, "enabled": true, "is_builtin": d.Engine == "pi"}})
	row["agents"] = cleanTelemetryRows(row["agents"], cloudAgentCapabilities)
}
