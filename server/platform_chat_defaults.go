package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"

	"github.com/antu58/paico/packages/protocol"
)

const platformChatDefaultsKey = "platform_chat_defaults"

type platformChatDefaults struct {
	Engine   string `json:"engine"`
	Model    string `json:"model"`
	Thinking string `json:"thinking"`
}

type platformChatDefaultsView struct {
	platformChatDefaults
	EffectiveEngine   string `json:"effective_engine"`
	EffectiveModel    string `json:"effective_model"`
	EffectiveThinking string `json:"effective_thinking"`
	Available         bool   `json:"available"`
}

func (a *app) chatDefaultsSnapshot() (cloudAgentSnapshot, platformChatDefaults) {
	a.cloudAgentsMu.RLock()
	defer a.cloudAgentsMu.RUnlock()
	d := a.chatDefaults
	return a.cloudAgents, d.normalized(a.cloudAgents)
}

func (a *app) platformChatDefaults() platformChatDefaults {
	_, d := a.chatDefaultsSnapshot()
	return d
}

func validChatEngine(engine string) bool {
	return slices.Contains(cloudExternalEngines, engine)
}

func (a *app) loadPlatformChatDefaults(ctx context.Context) {
	a.cloudAgentSyncMu.Lock()
	defer a.cloudAgentSyncMu.Unlock()
	var d platformChatDefaults
	var enabled map[string]bool
	tx(ctx, a.db, func(t *sql.Tx) {
		d = readPlatformChatDefaults(ctx, t)
		enabled = cloudAgentPolicy(ctx, t)
	})
	a.cloudAgentsMu.Lock()
	a.chatDefaults = d
	a.cloudAgents.enabled = enabled
	a.cloudAgentsMu.Unlock()
}

func readPlatformChatDefaults(ctx context.Context, q querier) platformChatDefaults {
	var d platformChatDefaults
	var raw string
	err := q.QueryRowContext(ctx, "SELECT value FROM platform_settings WHERE key=$1", platformChatDefaultsKey).Scan(&raw)
	if err != sql.ErrNoRows {
		must(err)
		must(json.Unmarshal([]byte(raw), &d))
		require(validChatEngine(d.Engine), 500, "invalid stored platform chat engine")
	}
	return d
}

// Bot runtime readiness is independent of the cloud computer policy.
func (s cloudAgentSnapshot) chatReady(engine string) bool {
	p := s.probes[engine]
	return s.reachable && p.Found && p.Available
}

func (d platformChatDefaults) normalized(s cloudAgentSnapshot) platformChatDefaults {
	if d.Engine == "agy" {
		d.Model, d.Thinking = protocol.NormalizeAgyPreference(s.probes[d.Engine], d.Model, d.Thinking)
	}
	return d
}

func (d platformChatDefaults) resolve(s cloudAgentSnapshot) (target cloudChatTarget, problem *apiError) {
	d = d.normalized(s)
	target.Engine, target.Model, target.Thinking = d.Engine, d.Model, d.Thinking
	var levels []string
	p := s.probes[d.Engine]
	ready := validChatEngine(d.Engine) && s.chatReady(d.Engine)
	target.Model = firstConfigured(d.Model, p.DefaultModel)
	fallback := p.DefaultThinking
	idx := slices.IndexFunc(p.Models, func(m protocol.AgentModelCapability) bool { return m.ID == target.Model })
	modelMissing := d.Model != "" && len(p.Models) > 0 && idx < 0
	if idx >= 0 {
		model := p.Models[idx]
		levels = model.SupportedThinkingLevels
		if d.Engine == "agy" || !slices.Contains(levels, fallback) {
			fallback = model.DefaultThinking
		}
	}
	if target.Thinking == "" && slices.Contains([]string{"off", "minimal", "low", "medium", "high", "xhigh", "max"}, fallback) {
		target.Thinking = fallback
	}
	if !ready {
		return target, &apiError{409, (sessionEngineUnavailable{d.Engine}).Error()}
	}
	if modelMissing {
		return target, &apiError{400, "对话模型不可用"}
	}
	if d.Thinking != "" && !slices.Contains(levels, d.Thinking) {
		return target, &apiError{400, "模型不支持该思考强度"}
	}
	return target, nil
}

func (d platformChatDefaults) describe(s cloudAgentSnapshot) platformChatDefaultsView {
	d = d.normalized(s)
	target, problem := d.resolve(s)
	return platformChatDefaultsView{d, target.Engine, target.Model, target.Thinking, problem == nil}
}

func (a *app) currentCloudChatTarget() (cloudChatTarget, error) {
	s, defaults := a.chatDefaultsSnapshot()
	target, problem := defaults.resolve(s)
	if problem != nil {
		return target, sessionEngineUnavailable{defaults.Engine}
	}
	return target, nil
}

// A new conversation has no session override and may predate onboarding.
func (a *app) initialChat(ctx context.Context, q querier, user, bot string) platformChatDefaults {
	if !a.userManaged() {
		return a.platformChatDefaults()
	}
	target, err := a.resolveBackgroundChatTarget(ctx, q, user, bot, "")
	if err != nil {
		return platformChatDefaults{}
	}
	return platformChatDefaults{target.Engine, target.Model, target.Thinking}
}

// All callers (including retries and maintenance) resolve the same account.
func (a *app) resolveBackgroundChatTarget(ctx context.Context, q querier, user, bot, session string) (cloudChatTarget, error) {
	if !a.userManaged() {
		target, err := a.currentCloudChatTarget()
		target.Binding = digest("platform:" + target.Engine)
		return target, err
	}
	unavailable := sessionEngineUnavailable{"cli_login"}
	prefs := readCLI(ctx, q, user)
	var d platformChatDefaults
	var override []byte
	err := q.QueryRowContext(ctx, `SELECT b.chat_engine,b.chat_model,b.chat_thinking,s.chat_override
 FROM bots b LEFT JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(b.user_id,b.id,$3) AND s.deleting_at IS NULL
 WHERE b.user_id=$1 AND b.id=$2 AND b.deleted_at IS NULL AND b.deleting_at IS NULL`, user, bot, session).Scan(&d.Engine, &d.Model, &d.Thinking, &override)
	if err != nil {
		return cloudChatTarget{}, err
	}
	if len(override) > 0 {
		var v chatChoice
		must(json.Unmarshal(override, &v))
		d = v.defaults()
	} else if !accountID(d.Engine) {
		if !prefs.configured() {
			return cloudChatTarget{}, unavailable
		}
		d = *prefs.Chat
	}
	return a.personalChat(ctx, q, user, prefs, d)
}

func (a *app) personalChat(ctx context.Context, q querier, user string, prefs cliPreferences, d platformChatDefaults) (cloudChatTarget, error) {
	unavailable := sessionEngineUnavailable{"cli_login"}
	target := cloudChatTarget{Engine: d.Engine, Model: d.Model, Thinking: d.Thinking, AuthKind: "cli_login"}
	if d.Engine == googleID {
		c := &a.workspaceCLI
		c.mu.Lock()
		e := c.users[user]
		lost := e != nil && e.setup.GoogleBinding == prefs.GoogleBinding && e.googleLost
		c.mu.Unlock()
		if !prefs.googleAvailable() || lost {
			return target, unavailable
		}
		target.AccountBinding = prefs.GoogleBinding
		target.Binding = digest("personal:agy:" + prefs.GoogleBinding)
	} else {
		r, ok := loadAccount(ctx, q, user, d.Engine, false)
		if !ok || !r.Enabled || !cloudStoreAvailable() || r.protocol() != "" && !r.discovered() && r.Model != d.Model {
			return target, unavailable
		}
		target.AccountBinding = r.Binding
		target.Binding = digest("personal:pi-v1:" + d.Engine + ":" + r.Binding)
	}
	return target, nil
}

func (a *app) adminCloudChatDefaults(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	i := readInput(w, r)
	if i["user_managed_models"] != nil || i["exec"] != nil {
		a.adminModelPolicy(w, r, i)
		return
	}
	d := platformChatDefaults{Engine: configString(i, "engine"), Model: configString(i, "model"), Thinking: configString(i, "thinking")}
	require(validChatEngine(d.Engine), 400, "无效的默认对话智能体")
	validateWorkerModel(d.Model)
	require(a.cloudPublicText(d.Model, true), 400, "无效的默认对话模型")
	require(d.Model == "" || protocol.ValidAgentModelID(d.Model), 400, "无效的默认对话模型")
	a.refreshCloudAgents(ctx, false, false)
	a.cloudAgentSyncMu.Lock()
	defer a.cloudAgentSyncMu.Unlock()
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
		s := a.cloudAgentSnapshot()
		d = d.normalized(s)
		if _, problem := d.resolve(s); problem != nil {
			fail(problem.status, problem.message)
		}
		if a.cloudPolicy.Load() != nil && !a.userManaged() {
			require(a.usableDefaults(ctx, d, a.execDefaults()), 409, platformModelRequired)
			notifyCLI(ctx, t, "")
		}
		exec(ctx, t, `INSERT INTO platform_settings(key,value) VALUES($1,$2)
			ON CONFLICT(key) DO UPDATE SET value=excluded.value,updated_at=clock_timestamp()`, platformChatDefaultsKey, string(mustJSON(d)))
	})
	a.cloudAgentsMu.Lock()
	a.chatDefaults = d
	a.cloudAgentsMu.Unlock()
	a.cloudAgentList(ctx, w)
}
