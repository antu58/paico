package main

import (
	"context"
	"slices"
)

type platformChatDefaults struct {
	Engine   string `json:"engine"`
	Model    string `json:"model"`
	Thinking string `json:"thinking"`
}

func validChatEngine(engine string) bool {
	return slices.Contains(cloudExternalEngines, engine)
}

// Session snapshots record the resolved target, never a separate preference.
func (a *app) initialChat(ctx context.Context, q querier, user, bot string) cloudChatTarget {
	target, err := a.resolveBackgroundChatTarget(ctx, q, user, bot, "")
	if err != nil {
		return cloudChatTarget{}
	}
	return target
}

func botChatSelection(ctx context.Context, q querier, user, bot string) (platformChatDefaults, error) {
	var d platformChatDefaults
	err := q.QueryRowContext(ctx, `SELECT chat_engine,chat_model,chat_thinking FROM bots
		WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL`, user, bot).Scan(&d.Engine, &d.Model, &d.Thinking)
	return d, err
}

// All callers (including retries and maintenance) resolve the same account.
func (a *app) resolveBackgroundChatTarget(ctx context.Context, q querier, user, bot, session string) (cloudChatTarget, error) {
	if a.hosted(ctx, q, user, bot) {
		return cloudChatTarget{}, sessionEngineUnavailable{"host"}
	}
	prefs := readCLI(ctx, q, user)
	d, err := botChatSelection(ctx, q, user, bot)
	if err != nil {
		return cloudChatTarget{}, err
	}
	if !accountID(d.Engine) {
		if !prefs.configured() {
			return cloudChatTarget{}, sessionEngineUnavailable{"cli_login"}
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
		target.Binding = digest("pool:agy:" + prefs.GoogleBinding)
	} else {
		r, ok := loadAccount(ctx, q, providerPool, d.Engine, false)
		if !ok || !r.Enabled || !cloudStoreAvailable() || r.protocol() != "" && !r.discovered() && r.Model != d.Model {
			return target, unavailable
		}
		// Only single-recipient builtins in the locked Pi catalog. Runtime
		// still verifies the actual API and context window before prompting.
		switch r.Provider {
		case "openai-codex", "openai", "anthropic", "google", "deepseek", "kimi-coding", "minimax", "xai":
			target.NativeSwitch = r.Binding != ""
		}
		target.AccountBinding = r.Binding
		target.Binding = digest("pool:pi-v1:" + d.Engine + ":" + r.Binding)
	}
	return target, nil
}
