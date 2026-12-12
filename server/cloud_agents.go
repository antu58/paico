package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/antu58/skiff/packages/protocol"
)

var cloudExternalEngines = []string{"codex", "claude", "agy", "zcode", "gemini"}

const cloudAgentRefreshInterval = 60 * time.Second
const cloudAgentManaged = "CLOUD_AGENT_ADMIN_MANAGED: 云电脑智能体由平台管理员统一管理"
const cloudBuiltinProtected = "BUILTIN_AGENT_PROTECTED: 云端内置默认智能体不可删除"
const cloudAgentUnavailable = "CLOUD_AGENT_UNAVAILABLE: 该云端外部智能体未安装或未登录就绪，无法开放"
const cloudDefaultInUse = "DEFAULT_CHAT_ENGINE_IN_USE: 请先保存一个可用的替代对话引擎，再关闭内置托管"
const cloudBuiltinClosed = "CLOUD_BUILTIN_CLOSED: 请先开放内置托管，再设为平台默认对话引擎"
const cloudWorkerBuiltinClosed = "CLOUD_BUILTIN_CLOSED: 内置托管已关闭，请选择已开放的执行引擎或其他设备"

// Snapshots are immutable once published. The projection gate serializes
// policy changes, refreshes, and cloud preference/dispatch transactions;
// the snapshot mutex is only held for copying/publishing in-memory state.
type cloudAgentSnapshot struct {
	scannedAt    time.Time
	checkedAt    time.Time
	reachable    bool
	probes       map[string]protocol.AgentProbeStatus
	quotas       map[string]*protocol.AgentQuota
	enabled      map[string]bool
	managedQuota *managedQuotaGroup
}

func (s cloudAgentSnapshot) active(engine string) bool {
	p := s.probes[engine]
	return s.reachable && s.enabled[engine] && p.Found && p.Available
}

func (s cloudAgentSnapshot) builtinOpen() bool {
	enabled, configured := s.enabled["pi"]
	return !configured || enabled
}

func (s cloudAgentSnapshot) activeEngines() []string {
	engines := []string{}
	for _, engine := range cloudExternalEngines {
		if s.enabled[engine] {
			engines = append(engines, engine)
		}
	}
	return engines
}

func (a *app) cloudAgentSnapshot() cloudAgentSnapshot {
	a.cloudAgentsMu.RLock()
	defer a.cloudAgentsMu.RUnlock()
	return a.cloudAgents
}

type cloudChatTarget struct {
	AuthKind                string
	Engine, Model, Thinking string
	ExternalSessionID       string
	Generation              int
	HandoffPending          bool
}

type sessionEngineUnavailable struct{ engine string }

func (e sessionEngineUnavailable) Error() string {
	if e.engine == "cli_login" {
		return setupRequired
	}
	if e.engine == "pi" {
		return "当前平台默认托管对话模型暂不可用，请稍后重试或联系管理员"
	}
	return "当前平台默认对话智能体暂不可用，请稍后重试或联系管理员"
}

// Only platform readiness errors are safe to surface verbatim in persisted
// queue failures. Never publish arbitrary runtime diagnostics.
func chatFailureReason(err error, fallback string) string {
	if unavailable, ok := err.(sessionEngineUnavailable); ok {
		return unavailable.Error()
	}
	return fallback
}

type cloudChatSessionState struct {
	Status                      string
	ActiveTurn, PendingProposal bool
}

func lockCloudChatSession(ctx context.Context, q querier, p actor, key string) cloudChatSessionState {
	var s cloudChatSessionState
	must(q.QueryRowContext(ctx, `SELECT status,active_turn_id IS NOT NULL,
        bootstrap_state IS NOT NULL OR group_state IS NOT NULL OR execution_state IS NOT NULL OR project_relation_state IS NOT NULL OR workspace_action_state IS NOT NULL
        FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3 FOR UPDATE`, p.UserID, p.Subject, key).
		Scan(&s.Status, &s.ActiveTurn, &s.PendingProposal))
	return s
}

// The runtime uses bounded, opaque CLI session references, never paths.
var externalChatSessionID = regexp.MustCompile("^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$")

func (target cloudChatTarget) apply(payload map[string]any, externalID string) {
	if target.AuthKind != "" {
		payload["auth_kind"] = target.AuthKind
	}
	payload["engine"], payload["model"], payload["thinking"] = target.Engine, target.Model, target.Thinking
	if target.Engine != "pi" && externalChatSessionID.MatchString(externalID) {
		payload["external_session_id"] = externalID
	}
}

type chatModelReply struct {
	memorySeen        int64
	historyAudience   string
	Text              string `json:"text"`
	Thinking          string `json:"thinking"`
	ExternalSessionID string `json:"external_session_id"`
}

func (r *chatModelReply) sanitize(target cloudChatTarget) {
	if target.Engine == "pi" || !externalChatSessionID.MatchString(r.ExternalSessionID) {
		r.ExternalSessionID = ""
	}
}

// The shared quota is display metadata, not a channel for runtime diagnostics.
// In addition to the existing typed cleaners, discard path-like strings and
// recognizable credential-bearing text from optional display fields.
func (a *app) cloudPublicText(value string, modelID bool) bool {
	lower := strings.ToLower(value)
	if a.runtimeSecret != "" && strings.Contains(value, a.runtimeSecret) {
		return false
	}
	if strings.ContainsAny(value, "\\\x00\r\n\t") || (!modelID && strings.Contains(strings.ReplaceAll(value, " / ", " "), "/")) ||
		strings.ContainsFunc(value, unicode.IsControl) {
		return false
	}
	for _, marker := range []string{"bearer ", "api_key", "api-key", "apikey", "access_token", "refresh_token", "token=", "password", "secret="} {
		if strings.Contains(lower, marker) {
			return false
		}
	}
	for _, field := range strings.Fields(lower) {
		if strings.HasPrefix(field, "sk-") || strings.HasPrefix(field, "eyj") {
			return false
		}
	}
	return true
}

func (a *app) cleanCloudProbe(p protocol.AgentProbeStatus) protocol.AgentProbeStatus {
	// The cloud endpoint reports explicit availability, unlike legacy
	// local runners that used Runnable as its availability signal.
	p.Runnable = p.Runnable && p.Available
	p = cleanAgentProbe(p)
	if !a.cloudPublicText(p.DefaultModel, true) {
		p.DefaultModel, p.DefaultThinking = "", ""
	}
	p.Models = slices.DeleteFunc(p.Models, func(m protocol.AgentModelCapability) bool {
		return !a.cloudPublicText(m.ID, true)
	})
	for i := range p.Models {
		if !a.cloudPublicText(p.Models[i].Name, false) {
			p.Models[i].Name = p.Models[i].ID
		}
	}
	return p
}

func (a *app) cleanCloudQuota(q *protocol.AgentQuota, now time.Time) *protocol.AgentQuota {
	q = cleanQuota(q, "shared", now)
	if q == nil {
		return nil
	}
	if !a.cloudPublicText(q.Label, false) {
		q.Label = ""
	}
	if !a.cloudPublicText(q.Summary, false) {
		q.Summary = ""
	}
	q.Windows = slices.DeleteFunc(q.Windows, func(w protocol.QuotaWindow) bool {
		return !a.cloudPublicText(w.Group, false) || !a.cloudPublicText(w.Name, false)
	})
	if len(q.Windows) == 0 && strings.TrimSpace(q.Summary) == "" {
		return nil
	}
	return q
}

// Use the same disclosure for device details and both discovery tools.
func cloudAgentCapabilities(agent map[string]json.RawMessage) {
	if string(agent["engine"]) == `"pi"` {
		agent["shell"] = json.RawMessage("false")
		agent["capability"] = jsonString("仅支持工作目录内文件读写和检索，不支持执行 Shell 命令或脚本")
	}
}

// During startup the previous database projection may outlive the process's
// runtime snapshot. User-facing reads must also fail closed in this interval.
func cleanCloudNodeRow(row map[string]json.RawMessage, s cloudAgentSnapshot) {
	var node, engine string
	_ = json.Unmarshal(row["node_id"], &node)
	if node != "cloud" {
		return
	}
	if raw, ok := row["agents"]; ok {
		row["agents"] = cleanTelemetryRows(raw, cloudAgentCapabilities)
	}
	_ = json.Unmarshal(row["default_worker_engine"], &engine)
	if (engine == "pi" && !s.builtinOpen()) || (engine != "" && engine != "pi" && !s.enabled[engine]) {
		row["default_worker_engine"] = json.RawMessage("null")
	}
	if raw, ok := row["agent_probes"]; ok {
		var probes []protocol.AgentProbeStatus
		_ = json.Unmarshal(raw, &probes)
		visible := []protocol.AgentProbeStatus{}
		for _, p := range probes {
			if (p.Engine == "pi" && s.builtinOpen()) || s.enabled[p.Engine] {
				visible = append(visible, p)
			}
		}
		row["agent_probes"] = json.RawMessage(probeJSON(visible))
	}
}

func (a *app) refreshCloudAgents(ctx context.Context, rescan, forceRefresh bool) {
	a.cloudAgentRefreshMu.Lock()
	defer a.cloudAgentRefreshMu.Unlock()
	before := a.cloudAgentSnapshot()
	if !forceRefresh && !rescan && !before.checkedAt.IsZero() && time.Since(before.checkedAt) < cloudAgentRefreshInterval {
		return
	}
	// A disconnected administrator's browser must not make a healthy
	// runtime appear unavailable to every other user.
	probeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer cancel()
	raw, err := a.runtimeRequest(probeCtx, "/cloud-agents/probe", map[string]bool{"rescan": rescan})
	var wire struct {
		ScannedAt    time.Time                       `json:"scanned_at"`
		Probes       []protocol.AgentProbeStatus     `json:"probes"`
		Quotas       map[string]*protocol.AgentQuota `json:"quotas"`
		ManagedQuota json.RawMessage                 `json:"managed_quota"`
	}
	next := cloudAgentSnapshot{
		scannedAt: before.scannedAt,
		checkedAt: time.Now(),
		probes:    map[string]protocol.AgentProbeStatus{},
		quotas:    map[string]*protocol.AgentQuota{},
	}
	if err == nil && json.Unmarshal(raw, &wire) == nil && !wire.ScannedAt.IsZero() && wire.Probes != nil {
		next.scannedAt = wire.ScannedAt
		next.reachable = true
		seen := map[string]bool{}
		for _, p := range wire.Probes {
			if !slices.Contains(cloudExternalEngines, p.Engine) {
				continue
			}
			if seen[p.Engine] {
				// Ambiguous reports must not enable an engine.
				delete(next.probes, p.Engine)
				continue
			}
			seen[p.Engine] = true
			next.probes[p.Engine] = a.cleanCloudProbe(p)
		}
		for _, engine := range cloudExternalEngines {
			if quota := a.cleanCloudQuota(wire.Quotas[engine], next.checkedAt); quota != nil {
				next.quotas[engine] = quota
			}
		}
		var groups []managedQuotaGroup
		if len(wire.ManagedQuota) != 0 && json.Unmarshal(wire.ManagedQuota, &groups) != nil {
			next.managedQuota = &managedQuotaGroup{Provider: "bailian", Status: "unavailable"}
		} else {
			for _, group := range groups {
				if group.Provider != "bailian" {
					continue
				}
				if next.managedQuota != nil {
					next.managedQuota = &managedQuotaGroup{Provider: group.Provider, Status: "unavailable"}
					break
				}
				clean := cleanManagedQuota(group, next.checkedAt)
				next.managedQuota = &clean
			}
		}
	} else if before.managedQuota != nil && before.managedQuota.UpdatedAt != nil {
		stale := *before.managedQuota
		stale.Status = "stale"
		clean := cleanManagedQuota(stale, next.checkedAt)
		if clean.Status == "stale" {
			next.managedQuota = &clean
		}
	}
	// A canceled caller must not leave an unreachable runtime advertised as
	// ready. The bounded projection is independent of the HTTP request.
	syncCtx, finish := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
	defer finish()
	a.cloudAgentSyncMu.Lock()
	defer a.cloudAgentSyncMu.Unlock()
	a.commitCloudAgents(syncCtx, next, "", false)
}

func (a *app) runCloudAgents(ctx context.Context) {
	ticker := time.NewTicker(cloudAgentRefreshInterval)
	defer ticker.Stop()
	for {
		func() {
			defer func() {
				if recover() != nil {
					log.Print("cloud agent synchronization failed")
				}
			}()
			a.refreshCloudAgents(ctx, false, true)
		}()
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func cloudAgentPolicy(ctx context.Context, q querier) map[string]bool {
	var enabled map[string]bool
	var raw []byte
	must(q.QueryRowContext(ctx, "SELECT COALESCE(json_object_agg(engine,enabled),'{}') FROM platform_cloud_agents").Scan(&raw))
	must(json.Unmarshal(raw, &enabled))
	return enabled
}

// Used for a fresh runtime snapshot, an administrator policy change, and
// explicit reconciliation. The policy and all user projections commit together.
// Caller holds cloudAgentSyncMu.
func (a *app) commitCloudAgents(ctx context.Context, next cloudAgentSnapshot, engine string, enabled bool) {
	tx(ctx, a.db, func(t *sql.Tx) {
		if engine != "" {
			exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
			if !enabled && a.cloudPolicy.Load() != nil && !a.userManaged() {
				require(engine != a.execDefaults().Engine && engine != a.platformChatDefaults().Engine, 409, "PLATFORM_MODEL_REQUIRED: 请先选择可用的替代模型，或切回用户自行配置")
			}
			if engine == "pi" && !enabled && !a.userManaged() && lockBuiltinCloudPolicy(ctx, t) {
				defaults := readPlatformChatDefaults(ctx, t)
				_, problem := defaults.resolve(next, a.llmSnapshot())
				require(defaults.Engine != "pi" && problem == nil, 409, cloudDefaultInUse)
			}
			exec(ctx, t, "UPDATE platform_cloud_agents SET enabled=$2,updated_at=clock_timestamp() WHERE engine=$1 AND enabled IS DISTINCT FROM $2", engine, enabled)
		}
		next.enabled = cloudAgentPolicy(ctx, t)
		projectCloudAgents(ctx, t, next, "")
	})
	a.cloudAgentsMu.Lock()
	a.cloudAgents = next
	a.cloudAgentsMu.Unlock()
}

func (a *app) syncCloudAgents(ctx context.Context) {
	a.cloudAgentSyncMu.Lock()
	defer a.cloudAgentSyncMu.Unlock()
	a.commitCloudAgents(ctx, a.cloudAgentSnapshot(), "", false)
}

func (a *app) cloudAgentTx(ctx context.Context, fn func(*sql.Tx)) {
	a.cloudAgentSyncMu.RLock()
	defer a.cloudAgentSyncMu.RUnlock()
	tx(ctx, a.db, fn)
}

// An empty user projects every cloud computer. Never update model/thinking:
// these are personal settings, even when a platform engine is disabled.
func projectCloudAgents(ctx context.Context, q querier, s cloudAgentSnapshot, user string) {
	exec(ctx, q, `UPDATE node_agents a SET enabled=$1,ready=$1 AND n.online AND a.auth_status='authenticated'
		FROM agent_nodes n WHERE a.user_id=n.user_id AND a.node_id=n.id AND n.id='cloud'
		AND a.engine='pi' AND ($2='' OR a.user_id=$2) AND a.enabled IS DISTINCT FROM $1`, s.builtinOpen(), user)
	// Worker capabilities originate on the node's socket. The Bot runtime
	// contributes only the operations policy shared by both surfaces.
	for _, engine := range cloudExternalEngines {
		exec(ctx, q, `INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready,auth_status)
      SELECT n.user_id,'cloud',md5(n.user_id||':cloud:'||$1),$1,$2,$3,$3 AND n.online AND n.agent_probes @> jsonb_build_array(jsonb_build_object('engine',$1::text,'available',true)), 'not_required'
      FROM agent_nodes n WHERE n.id='cloud' AND ($4='' OR n.user_id=$4)
      ON CONFLICT(user_id,node_id,engine) DO UPDATE SET enabled=excluded.enabled,ready=excluded.ready
      WHERE (node_agents.enabled,node_agents.ready) IS DISTINCT FROM (excluded.enabled,excluded.ready)`,
			engine, externalAgentNames[engine], s.enabled[engine], user)
	}
}

type adminCloudAgent struct {
	Engine          string                          `json:"engine"`
	Name            string                          `json:"name"`
	IsBuiltin       bool                            `json:"is_builtin"`
	Protected       bool                            `json:"protected"`
	Enabled         bool                            `json:"enabled"`
	Found           bool                            `json:"found"`
	Runnable        bool                            `json:"runnable"`
	Available       bool                            `json:"available"`
	Status          string                          `json:"status"`
	Version         string                          `json:"version"`
	DefaultModel    string                          `json:"default_model"`
	DefaultThinking string                          `json:"default_thinking"`
	ModelCount      int                             `json:"model_count"`
	Models          []protocol.AgentModelCapability `json:"models"`
	Quota           *protocol.AgentQuota            `json:"quota"`
	SharedQuota     []managedQuotaGroup             `json:"shared_quota,omitempty"`
}

func (a *app) cloudAgentList(w http.ResponseWriter) { jsonOut(w, 200, a.agentCatalog(false)) }
func (a *app) chatResources(w http.ResponseWriter, r *http.Request) {
	if a.userManaged() {
		a.userCloudAPI(w, r)
		return
	}
	catalog := a.agentCatalog(true)
	catalog["llm_usage"] = a.userModelUsage(r.Context(), who(r).UserID)
	jsonOut(w, 200, catalog)
}
func (a *app) agentCatalog(availableOnly bool) map[string]any {
	s, defaults := a.chatDefaultsSnapshot()
	proxy := a.llmSnapshot()
	builtin := adminCloudAgent{Engine: "pi", Name: "默认", IsBuiltin: true, Protected: true, Enabled: s.builtinOpen(), Found: true,
		Status: "unavailable", Models: []protocol.AgentModelCapability{}}
	if proxy != nil && len(proxy.models) > 0 {
		builtin.Available, builtin.Runnable, builtin.Status = true, true, "available"
		builtin.DefaultModel, builtin.DefaultThinking = proxy.list.DefaultModel, proxy.list.DefaultThinking
		for _, m := range proxy.list.Data {
			builtin.Models = append(builtin.Models, protocol.AgentModelCapability{
				ID: m.ID, Name: m.Name, IsDefault: m.IsDefault, DefaultThinking: m.DefaultThinking, SupportedThinkingLevels: m.SupportedThinkingLevels,
			})
		}
		builtin.ModelCount = len(builtin.Models)
	}
	agents := []adminCloudAgent{}
	if !availableOnly {
		builtin.SharedQuota = managedQuotaForCatalog(proxy, s, time.Now())
	}
	if !availableOnly || builtin.Enabled {
		agents = append(agents, builtin)
	}
	for _, engine := range cloudExternalEngines {
		if engine == "gemini" && !s.probes[engine].Found && !s.enabled[engine] {
			continue
		}
		if availableOnly && !s.active(engine) && !(defaults.Engine == engine && s.chatReady(engine)) {
			continue
		}
		p := s.probes[engine]
		if p.Status == "" {
			p.Status = "not_installed"
			if !s.reachable {
				p.Status = "unavailable"
			}
		}
		if p.Models == nil {
			p.Models = []protocol.AgentModelCapability{}
		}
		agents = append(agents, adminCloudAgent{
			Engine: engine, Name: externalAgentNames[engine], Enabled: s.enabled[engine],
			Found: p.Found, Available: s.reachable && p.Available, Runnable: s.reachable && p.Runnable, Status: p.Status, Version: p.Version,
			DefaultModel: p.DefaultModel, DefaultThinking: p.DefaultThinking, ModelCount: len(p.Models), Models: p.Models,
			Quota: cleanQuota(s.quotas[engine], "shared", time.Now()),
		})
	}
	var scannedAt *time.Time
	if !s.scannedAt.IsZero() {
		scannedAt = &s.scannedAt
	}
	execution := a.execDefaults()
	detail := execution.describe(s, proxy)
	detail.Available = validPlatformTarget(execution, s, proxy, true)
	return map[string]any{"user_managed_models": a.userManaged(), "exec_defaults": detail, "scanned_at": scannedAt, "runtime_reachable": s.reachable, "agents": agents, "chat_defaults": defaults.describe(s, proxy)}
}

func (a *app) adminCloudAgents(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	switch r.Method {
	case "GET":
		a.refreshCloudAgents(ctx, false, false)
	case "POST":
		a.refreshCloudAgents(ctx, true, true)
	case "PATCH", "DELETE":
		engine := r.PathValue("engine")
		if r.Method == "DELETE" {
			require(protocol.CanonicalEngine(engine) != "pi" && engine != "default", 409, cloudBuiltinProtected)
		}
		require(r.Method != "DELETE", 409, "云端智能体仅支持启用或关闭，不支持删除")
		require(validChatEngine(engine), 400, "invalid cloud agent engine")
		i := readInput(w, r)
		var enabled *bool
		require(json.Unmarshal(i["enabled"], &enabled) == nil && enabled != nil, 400, "enabled must be an explicit boolean")
		if (*enabled && engine != "pi") || (!*enabled && engine == "pi" && a.platformChatDefaults().Engine != "pi") {
			a.refreshCloudAgents(ctx, false, false)
		}
		a.cloudAgentSyncMu.Lock()
		defer a.cloudAgentSyncMu.Unlock()
		s := a.cloudAgentSnapshot()
		p := s.probes[engine]
		require(engine == "pi" || !*enabled || s.reachable && p.Found && p.Available || exists(ctx, a.db, "SELECT 1 FROM agent_nodes WHERE id='cloud' AND online AND agent_probes @> jsonb_build_array(jsonb_build_object('engine',$1::text,'available',true))", engine), 409, cloudAgentUnavailable)
		a.commitCloudAgents(ctx, s, engine, *enabled)
	}
	a.cloudAgentList(w)
}
