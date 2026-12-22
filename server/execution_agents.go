package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"
	"time"
)

const agentConflict = "CLOUD_AGENT_CONFLICT: 智能体状态已变化，请刷新后重试"

// The default still lives in exec_selection/exec_binding. Only disabled rows
// and per-source overrides not currently the default need extra storage.
type executionSetting struct {
	Disabled bool   `json:"disabled,omitempty"`
	Model    string `json:"model,omitempty"`
	Thinking string `json:"thinking,omitempty"`
}

func executionID(d *platformChatDefaults) string {
	if d == nil {
		return ""
	}
	if d.Engine == "agy" {
		return googleID
	}
	return d.Engine
}

func (p cliPreferences) enabled(id string) bool { return !p.AllDisabled && !p.Agents[id].Disabled }

func (p cliPreferences) rememberExecution() {
	if !p.execInherited && p.Exec != nil {
		id := executionID(p.Exec)
		setting := p.Agents[id]
		setting.Model, setting.Thinking = p.Exec.Model, p.Exec.Thinking
		p.Agents[id] = setting
	}
}

type executionSource struct{ id, binding, model string }

// The Runtime observation is taken before any transaction. Rebuild the
// ordered ready set under providerReadLock to fence changes during discovery.
func readySources(accounts []modelAccount) []executionSource {
	var ready []executionSource
	for _, m := range accounts {
		if m.Status == "ready" {
			ready = append(ready, executionSource{m.ID, m.binding, m.Model})
		}
	}
	return ready
}

func (p cliPreferences) defaultSource(ready []executionSource) string {
	first := ""
	for _, s := range ready {
		if !p.enabled(s.id) {
			continue
		}
		if executionID(p.Exec) == s.id {
			return s.id
		}
		if first == "" {
			first = s.id
		}
	}
	return first
}

func sourceByID(ready []executionSource, id string) executionSource {
	for _, s := range ready {
		if s.id == id {
			return s
		}
	}
	return executionSource{}
}

func (s executionSource) choice(p, pool cliPreferences, dir pickerDirectory) platformChatDefaults {
	if executionID(p.Exec) == s.id {
		return *p.Exec
	}
	setting := p.Agents[s.id]
	if setting.Model == "" {
		if executionID(pool.Exec) == s.id {
			return *pool.Exec
		}
		setting.Model = s.model
		if setting.Model == "" && len(dir.models) > 0 {
			setting.Model = dir.models[0].ID
		}
	}
	engine := s.id
	if engine == googleID {
		engine = "agy"
	}
	return platformChatDefaults{engine, setting.Model, setting.Thinking}
}

func (i input) executionAccount() string {
	id := i.raw("account_id")
	_, present := i["account_id"]
	require(!present || accountID(id), 400, invalidSelection)
	return id
}

// Resolve the directory outside the dispatch locks: discovery can call back
// into Core for credentials. Re-check the selection and binding on commit.
type executionPlan struct {
	requested, selected string
	disabled            bool
	catalog             cliCatalog
	ready               []executionSource
	dir                 pickerDirectory
}

func (a *app) prepareExecution(ctx context.Context, user, node, requested string) *executionPlan {
	require(requested == "" || node == "cloud", 400, invalidSelection)
	a.nodesMu.Lock()
	cloud := a.nodes[nodeKey(user, "cloud")] != nil
	a.nodesMu.Unlock()
	if !cloud || node != "" && node != "cloud" && !exists(ctx, a.db, `SELECT FROM agent_nodes WHERE user_id=$1 AND id='cloud' AND strpos(lower(coalesce(nullif(alias,''),name)),lower($2))>0`, user, node) {
		return nil
	}
	plan := &executionPlan{requested: requested}
	p := readCLI(ctx, a.db, user)
	if !p.enabled(requested) {
		plan.disabled = true
		return plan
	}
	catalog, ok := a.cliProbe(ctx, providerPool, nil)
	plan.catalog = catalog
	plan.ready = readySources(accountRows(ctx, a.db, providerPool, catalog, ok))
	plan.selected = firstConfigured(requested, p.defaultSource(plan.ready))
	if sourceByID(plan.ready, plan.selected).id != "" {
		plan.dir = a.pickerModels(ctx, plan.selected)
	}
	return plan
}

func (a *app) plannedExecution(ctx context.Context, q querier, user string, plan *executionPlan) (cliPreferences, bool) {
	if plan == nil {
		return a.cloudPreference(ctx, q, user)
	}
	p := readCLI(ctx, q, user)
	s := sourceByID(plan.ready, plan.selected)
	if s.id == "" || !p.enabled(s.id) || plan.requested == "" && p.defaultSource(plan.ready) != s.id ||
		!slices.Equal(plan.ready, readySources(accountRows(ctx, q, providerPool, plan.catalog, true))) {
		return p, false
	}
	d := s.choice(p, readCLI(ctx, q, providerPool), plan.dir)
	if status, _ := plan.dir.resolve(d, true); status != "ready" {
		return p, false
	}
	if executionID(p.Exec) != s.id {
		p.Exec = &d
		p.ExecBinding = checkSelection(ctx, q, d, s.binding)
	}
	return a.boundExecution(ctx, q, p)
}

type executionAgent struct {
	ID          string             `json:"id"`
	Kind        string             `json:"kind"`
	DisplayName string             `json:"display_name"`
	Enabled     bool               `json:"enabled"`
	Default     bool               `json:"is_default"`
	Model       string             `json:"model"`
	Thinking    thinkingResolution `json:"thinking"`
	Status      string             `json:"status"`
}

func (a *app) executionAgents(ctx context.Context, user string) map[string]any {
	accounts := a.accounts(ctx, providerPool)
	ready := readySources(accounts)
	labels := a.publicSources(accounts)
	p, pool := readCLI(ctx, a.db, user), readCLI(ctx, a.db, providerPool)
	primary := p.defaultSource(ready)
	rows := make([]executionAgent, 0, len(ready))
	probe, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	for _, s := range ready {
		label := labels[s.id]
		dir := a.pickerModels(probe, s.id)
		d := s.choice(p, pool, dir)
		status, thinking := dir.resolve(d, true)
		if executionID(p.Exec) == s.id {
			if _, ok := a.boundExecution(ctx, a.db, p); !ok {
				status, thinking = "invalid", thinkingResolution{State: "unknown"}
			}
		}
		if !a.publicModelID(d.Model) {
			d.Model = ""
		}
		rows = append(rows, executionAgent{s.id, label.Kind, label.DisplayName, p.enabled(s.id), s.id == primary, d.Model, thinking, status})
	}
	return map[string]any{"agents": rows, "all_disabled": p.AllDisabled}
}

func (a *app) patchExecutionAgent(ctx context.Context, user string, raw json.RawMessage) {
	var in input
	require(json.Unmarshal(raw, &in) == nil, 400, invalidSelection)
	id, next := in.raw("account_id"), in.raw("next_default_id")
	require(accountID(id), 400, invalidSelection)
	confirm := in.yes("confirm_disable_all")
	var choice *chatChoice
	var binding string
	switch {
	case in["model"] != nil:
		choice = a.chatChoice(ctx, raw, &binding, true)
		require(choice.ID == id, 400, invalidSelection)
	case in["enabled"] != nil:
		require(len(in) == 2 || len(in) == 3 && !in.yes("enabled") && (accountID(next) || confirm), 400, invalidSelection)
		require(string(in["enabled"]) == "false" || in.yes("enabled"), 400, invalidSelection)
	default:
		require(len(in) == 2 && in.yes("is_default"), 400, invalidSelection)
	}
	catalog, ok := a.cliProbe(ctx, providerPool, nil)
	require(ok, 503, cliUnavailable)
	ready := readySources(accountRows(ctx, a.db, providerPool, catalog, ok))
	s := sourceByID(ready, id)
	require(s.id != "", 409, agentConflict)
	var dir pickerDirectory
	targetID := firstConfigured(next, id)
	if in.yes("enabled") {
		p := readCLI(ctx, a.db, user)
		targetID = firstConfigured(p.defaultSource(ready), id)
	}
	if choice == nil && (in.yes("enabled") || in.yes("is_default") || next != "") {
		require(sourceByID(ready, targetID).id != "", 409, agentConflict)
		dir = a.pickerModels(ctx, targetID)
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		providerReadLock(ctx, t)
		userLock(ctx, t, user)
		require(slices.Equal(ready, readySources(accountRows(ctx, t, providerPool, catalog, ok))), 409, agentConflict)
		p := readCLI(ctx, t, user)
		if p.Agents == nil {
			p.Agents = map[string]executionSetting{}
		}
		primary := p.defaultSource(ready)
		previous := primary
		setting := p.Agents[id]
		switch {
		case choice != nil:
			require(binding == s.binding, 409, accountChanged)
			setting.Model, setting.Thinking = choice.Model, choice.Thinking
		case in.yes("is_default"):
			require(p.enabled(id), 409, agentConflict)
			primary = id
		case in.yes("enabled"):
			if p.AllDisabled {
				for _, other := range ready {
					v := p.Agents[other.id]
					v.Disabled = true
					p.Agents[other.id] = v
				}
				p.AllDisabled = false
			}
			setting.Disabled = false
			if primary == "" {
				primary = id
			}
		default:
			require(p.enabled(id), 409, agentConflict)
			if primary == id {
				other := slices.ContainsFunc(ready, func(m executionSource) bool { return m.id != id && p.enabled(m.id) })
				if other {
					require(next != id && sourceByID(ready, next).id != "" && p.enabled(next), 409, "CLOUD_NEXT_DEFAULT_REQUIRED: 请选择另一已启用的智能体")
				} else {
					require(confirm, 409, "CLOUD_DISABLE_ALL_CONFIRMATION_REQUIRED: 请确认停用最后一个智能体")
					p.AllDisabled = true
				}
				primary = next
			} else {
				require(next == "" && !confirm, 409, agentConflict)
			}
			setting.Disabled = true
		}
		patch := map[string]any{"exec_agents": p.Agents, "all_disabled": p.AllDisabled, "exec_changed_at": nil}
		if setting == (executionSetting{}) {
			delete(p.Agents, id)
		} else {
			p.Agents[id] = setting
		}
		// A re-enabled platform default or earlier row must not take over.
		pin := in.yes("enabled") && primary != executionID(p.Exec)
		if primary != previous || pin || primary == id && (choice != nil || in.yes("is_default")) {
			if primary != executionID(p.Exec) {
				p.rememberExecution()
			}
			patch["exec_selection"], patch["exec_binding"] = nil, nil
			if primary != "" {
				target := sourceByID(ready, primary)
				pool := readCLI(ctx, t, providerPool)
				if choice != nil {
					p.Exec = nil
				}
				d := target.choice(p, pool, dir)
				if choice == nil {
					status, _ := dir.resolve(d, true)
					require(primary == targetID && status == "ready", 409, agentConflict)
				}
				patch["exec_selection"], patch["exec_binding"] = d, checkSelection(ctx, t, d, target.binding)
			}
			delete(p.Agents, primary)
		}
		saveCLI(ctx, t, user, patch)
	})
	a.workspaceCLI.invalidate(user)
}
