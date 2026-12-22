package main

import (
	"context"
	"regexp"
	"slices"
	"strings"
	"time"
)

type publicAccount struct {
	ID          string `json:"id"`
	Provider    string `json:"provider"`
	Name        string `json:"name,omitempty"`
	Status      string `json:"status"`
	Kind        string `json:"kind"`
	DisplayName string `json:"display_name"`
}

type effectiveModel struct {
	Status    string             `json:"status"`
	Inherited bool               `json:"inherited"`
	Account   string             `json:"account_id"`
	Kind      string             `json:"source_kind"`
	Name      string             `json:"source_display_name"`
	Model     string             `json:"model"`
	Thinking  thinkingResolution `json:"thinking"`
}

// Only login slots carry a brand. In particular a Google API Key is not Agy.
var loginNames = map[string]string{
	"openai-codex": "OpenAI", "google": "Google", "anthropic": "Claude", "github-copilot": "GitHub Copilot",
	"kimi-coding": "Kimi Code", "xai": "xAI", "openrouter": "OpenRouter",
}

var publicLabel = regexp.MustCompile(`^[A-Za-z\p{Han}][A-Za-z\p{Han} ()（）-]{0,39}$`)
var privateLabel = regexp.MustCompile(`(?i)token|secret|bearer|password|api[ -]?key|oauth|credential|密钥|令牌|编号|[a-z]{16}`)

func (a *app) publicSources(accounts []modelAccount) map[string]publicAccount {
	sources := make(map[string]publicAccount, len(accounts))
	counts := map[string]int{}
	for _, m := range accounts {
		s := publicAccount{ID: m.ID, Provider: m.Provider, Status: m.Status}
		if p := loginFor(m.ID).provider; p != "" {
			s.Kind = "oauth_" + strings.ReplaceAll(p, "-", "_")
			if p == "openai-codex" {
				s.Kind = "oauth_openai"
			}
			s.DisplayName = loginNames[p]
		} else {
			s.Kind = "api_key"
			name := strings.TrimSpace(m.Name)
			if publicLabel.MatchString(name) && !privateLabel.MatchString(name) && !cloudKeyMarker.MatchString(name) && a.cloudPublicText(name, false) {
				s.Name = name
			} else {
				s.Name = "自定义来源"
			}
			s.DisplayName = s.Name
		}
		counts[strings.ToLower(s.DisplayName)]++
		sources[m.ID] = s
	}
	// Count the entire pool, not just this request's successful probes.
	for id, s := range sources {
		if s.Kind == "api_key" && (s.Name == "自定义来源" || counts[strings.ToLower(s.Name)] > 1) {
			s.DisplayName += " · " + digest(id)[:8]
			sources[id] = s
		}
	}
	return sources
}

type pickerDirectory struct {
	models []modelOption
	status string
}

func (dir pickerDirectory) resolve(d platformChatDefaults, execution bool) (string, thinkingResolution) {
	unknown := thinkingResolution{State: "unknown"}
	if dir.status != "" {
		return dir.status, unknown
	}
	for _, m := range dir.models {
		if m.ID != d.Model {
			continue
		}
		if d.Thinking != "" {
			if !slices.Contains(m.Thinking, d.Thinking) {
				break
			}
			return "ready", thinkingResolution{"explicit", d.Thinking}
		}
		v := m.Chat
		if execution {
			v = m.Exec
		}
		if v.State == "unknown" {
			return "unverified", v
		}
		return "ready", v
	}
	return "invalid", unknown
}

// Isolate a failed directory from the other roles, without hiding DB or code errors.
func (a *app) pickerModels(ctx context.Context, id string) (d pickerDirectory) {
	defer func() {
		if v := recover(); v != nil {
			if ctx.Err() != nil {
				d.status = "unverified"
				return
			}
			e, ok := v.(apiError)
			if !ok {
				panic(v)
			}
			switch {
			case e.status == 503 || e.message == directoryUnsupported || e.message == accountChanged:
				d.status = "unverified"
			case e.status == 404 || e.status == 409 || e.status == 422:
				d.status = "invalid"
			default:
				panic(v)
			}
		}
	}()
	d.models = a.accountModels(ctx, providerPool, id, false)
	return d
}

func (a *app) projectPicker(ctx context.Context, user string, p cliPreferences, bot *platformChatDefaults, accounts []modelAccount, out map[string]any) {
	pool := p
	if !p.execInherited {
		pool = readCLI(ctx, a.db, providerPool)
	}
	sources := a.publicSources(accounts)
	list := make([]publicAccount, 0, len(accounts))
	for _, account := range accounts {
		if account.Status == "ready" {
			list = append(list, sources[account.ID])
		}
	}
	out["accounts"], out["chat_inherited"], out["exec_inherited"] = list, true, p.execInherited
	out["default_exec"] = a.publicChoice(pool.Exec)

	// Only resolve selected sources, once each and never under a transaction lock.
	probeCtx, cancel := context.WithTimeout(ctx, 25*time.Second)
	defer cancel()
	directories := map[string]pickerDirectory{}
	resolve := func(d *platformChatDefaults, inherited bool, execution *cliPreferences) effectiveModel {
		e := effectiveModel{Status: "unconfigured", Inherited: inherited, Thinking: thinkingResolution{State: "unknown"}}
		if d == nil {
			return e
		}
		e.Status = "invalid"
		c := a.publicChoice(d)
		if c == nil {
			return e
		}
		s := sources[c.ID]
		e.Account, e.Kind, e.Name, e.Model = c.ID, s.Kind, s.DisplayName, c.Model
		if s.Status == "unavailable" {
			e.Status = "unverified"
		}
		if s.Status != "ready" {
			return e
		}
		if execution != nil {
			if _, ok := a.boundExecution(ctx, a.db, *execution); !ok {
				return e
			}
		} else if _, err := a.personalChat(ctx, a.db, user, p, *d); err != nil {
			return e
		}
		dir, loaded := directories[c.ID]
		if !loaded {
			if probeCtx.Err() != nil {
				e.Status = "unverified"
				return e
			}
			dir = a.pickerModels(probeCtx, c.ID)
			directories[c.ID] = dir
		}
		e.Status, e.Thinking = dir.resolve(*d, execution != nil)
		return e
	}
	chat := resolve(p.Chat, true, nil)
	out["effective_chat"] = chat
	if bot != nil {
		if accountID(bot.Engine) {
			chat = resolve(bot, false, nil)
		}
		out["effective_bot_chat"] = chat
	}
	def := resolve(pool.Exec, true, &pool)
	out["effective_default_exec"], out["effective_exec"] = def, def
	if !p.execInherited {
		out["effective_exec"] = resolve(p.Exec, false, &p)
	}

	// Exclude the OAuth ciphertext version and all personal choices.
	parts := []any{p.Chat, pool.Exec, pool.GoogleDisabled, pool.GooglePending}
	for _, m := range accounts {
		models, _ := a.modelCatalogs.observed.Load(m.catalogSource())
		parts = append(parts, m.ID, m.Provider, m.Name, m.Model, m.Status == "disabled", m.binding, models)
	}
	out["catalog_revision"] = digest(string(mustJSON(parts)))
}
