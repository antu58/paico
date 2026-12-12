package resource

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/lib/pq"
)

type platformProvider struct {
	ID          string `json:"id"`
	Slug        string `json:"slug"`
	Name        string `json:"name"`
	API         string `json:"api"`
	BaseURL     string `json:"base_url"`
	KeyEnv      string `json:"api_key_env"`
	Cipher      string `json:"api_key_ciphertext"`
	Hint        string `json:"api_key_hint"`
	StreamUsage bool   `json:"supports_usage_in_streaming"`
	Enabled     bool   `json:"enabled"`
}

type platformModel struct {
	ID        string   `json:"id"`
	Provider  string   `json:"provider_id"`
	Upstream  string   `json:"upstream_id"`
	Name      string   `json:"name"`
	Context   int      `json:"context_window"`
	MaxTokens int      `json:"max_tokens"`
	Reasoning bool     `json:"reasoning"`
	Input     []string `json:"input"`
	Levels    []string `json:"supported_thinking_levels"`
	Thinking  string   `json:"default_thinking"`
	Default   bool     `json:"is_default"`
	Enabled   bool     `json:"enabled"`
	Sort      int      `json:"sort_order"`
}

func validProviderURL(s string) bool {
	u, err := url.Parse(s)
	if err != nil || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.ForceQuery || u.Fragment != "" || strings.ContainsAny(s, "\r\n") {
		return false
	}
	return u.Scheme == "https" || (u.Scheme == "http" && (u.Hostname() == "127.0.0.1" || u.Hostname() == "localhost" || u.Hostname() == "::1"))
}
func keyHint(key string) string {
	if len(key) <= 8 {
		return "****"
	}
	prefix := ""
	if strings.HasPrefix(key, "sk-") {
		prefix = "sk-"
	}
	return prefix + "****" + key[len(key)-4:]
}
func (a *Service) providerSecret(p platformProvider) string {
	if p.Cipher != "" {
		return a.decrypt(p.Cipher)
	}
	if p.KeyEnv != "" && validProviderKeyEnv(p.KeyEnv) {
		return strings.TrimSpace(os.Getenv(p.KeyEnv))
	}
	return ""
}

// Infrastructure credentials are never valid provider environment keys.
// The configured alias can point to deployment-managed LLM keys only.
func validProviderKeyEnv(key string) bool {
	if !llmEnvName.MatchString(key) {
		return false
	}
	switch key {
	case "RESOURCE_SERVICE_SECRET", "RESOURCE_ENCRYPTION_KEY", "RESOURCE_LEGACY_ENCRYPTION_KEY", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "DATABASE_URL", "REDIS_PASSWORD", "BOT_RUNTIME_SECRET", "PI_RUNTIME_SECRET", "CONNECTOR_ENCRYPTION_KEY", "FILE_SEED_CLIENT_SECRET", "FILE_AUTH_TOKEN", "GATEWAY_RESOURCE_SECRET", "SKIFF_DB_PASSWORD":
		return false
	}
	return true
}

func (a *Service) platformProviders(ctx context.Context, q querier) []platformProvider {
	var p []platformProvider
	must(json.Unmarshal(many(ctx, q, "SELECT * FROM platform_llm_providers ORDER BY slug"), &p))
	return p
}
func (a *Service) platformModels(ctx context.Context, q querier) []platformModel {
	var m []platformModel
	must(json.Unmarshal(many(ctx, q, "SELECT * FROM platform_llm_models ORDER BY sort_order,name,upstream_id,id"), &m))
	return m
}

func (a *Service) initPlatformLLM(ctx context.Context) {
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
		force := strings.EqualFold(strings.TrimSpace(os.Getenv("SKIFF_FORCE_IMPORT_MODELS_FILE")), "true")
		if !force && exists(ctx, t, "SELECT 1 FROM platform_settings WHERE key='llm_file_imported'") {
			return
		}
		markImported := func() {
			exec(ctx, t, "INSERT INTO platform_settings(key,value) VALUES('llm_file_imported','true') ON CONFLICT(key) DO NOTHING")
		}
		if !force && exists(ctx, t, "SELECT 1 FROM platform_llm_providers") {
			markImported()
			return
		}
		b, err := os.ReadFile(os.Getenv("PI_MODELS_FILE"))
		if err != nil {
			return
		}
		var catalog piCatalog
		if json.Unmarshal(b, &catalog) != nil {
			return
		}
		for slug, p := range catalog.Providers {
			if !platformSlug.MatchString(slug) || !validProviderURL(p.BaseURL) {
				continue
			}
			key, name, cipher, hint := id(), strings.TrimPrefix(p.APIKey, "$"), "", ""
			if strings.HasPrefix(p.APIKey, "${") && strings.HasSuffix(p.APIKey, "}") {
				name = p.APIKey[2 : len(p.APIKey)-1]
			}
			if !llmEnvName.MatchString(name) {
				name = ""
				if p.APIKey != "" {
					cipher = a.encrypt(p.APIKey)
					hint = keyHint(p.APIKey)
				}
			}
			if name != "" && !validProviderKeyEnv(name) {
				continue
			}
			api := p.API
			if api == "" {
				api = "openai-completions"
			}
			exec(ctx, t, `INSERT INTO platform_llm_providers(id,slug,name,api,base_url,api_key_env,api_key_ciphertext,api_key_hint,supports_usage_in_streaming)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9) ON CONFLICT(slug) DO NOTHING`, key, slug, slug, api, p.BaseURL, name, cipher, hint, p.Compat.SupportsUsageInStreaming == nil || *p.Compat.SupportsUsageInStreaming)
			// Explicit import merges missing entries without overwriting administrator settings.
			must(t.QueryRowContext(ctx, "SELECT id FROM platform_llm_providers WHERE slug=$1", slug).Scan(&key))
			for _, m := range p.Models {
				if strings.TrimSpace(m.ID) == "" || len(m.ID) > 512 {
					continue
				}
				if m.Name == "" {
					m.Name = m.ID
				}
				if m.ContextWindow <= 0 {
					m.ContextWindow = 32000
				}
				if m.MaxTokens <= 0 {
					m.MaxTokens = 4096
				}
				if len(m.Input) == 0 {
					m.Input = []string{"text"}
				}
				m.SupportedThinkingLevels, m.DefaultThinking = managedThinking(m.ID, m.Reasoning, m.SupportedThinkingLevels, m.DefaultThinking)
				exec(ctx, t, `INSERT INTO platform_llm_models(id,provider_id,upstream_id,name,context_window,max_tokens,reasoning,input,supported_thinking_levels,default_thinking,is_default)
				VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) ON CONFLICT(provider_id,upstream_id) DO NOTHING`, id(), key, m.ID, m.Name, m.ContextWindow, m.MaxTokens, m.Reasoning, pq.Array(m.Input), pq.Array(m.SupportedThinkingLevels), m.DefaultThinking, slug+"/"+m.ID == strings.TrimSpace(os.Getenv("PI_DEFAULT_MODEL")) && !exists(ctx, t, "SELECT 1 FROM platform_llm_models WHERE is_default"))
			}
		}
		markImported()
	})
}

func (a *Service) loadProviders(ctx context.Context, q querier) *llmProxy {
	catalog := piCatalog{Providers: map[string]piProvider{}}
	keys := map[string]string{}
	providers := map[string]platformProvider{}
	for _, p := range a.platformProviders(ctx, q) {
		if !p.Enabled || !validProviderURL(p.BaseURL) || p.API != "openai-completions" {
			continue
		}
		key := a.providerSecret(p)
		if key == "" || strings.ContainsAny(key, "\r\n") {
			continue
		}
		providers[p.ID] = p
		keys[p.Slug] = key
		provider := piProvider{BaseURL: p.BaseURL, API: p.API}
		provider.Compat.SupportsUsageInStreaming = &p.StreamUsage
		catalog.Providers[p.Slug] = provider
	}
	defaultModel := ""
	for _, m := range a.platformModels(ctx, q) {
		p, ok := providers[m.Provider]
		if !ok || !m.Enabled {
			continue
		}
		provider := catalog.Providers[p.Slug]
		provider.Models = append(provider.Models, piModel{ID: m.Upstream, Name: m.Name, ContextWindow: m.Context, MaxTokens: m.MaxTokens, Reasoning: m.Reasoning, Input: m.Input, SupportedThinkingLevels: m.Levels, DefaultThinking: m.Thinking})
		catalog.Providers[p.Slug] = provider
		if defaultModel == "" || m.Default {
			defaultModel = p.Slug + "/" + m.Upstream
		}
	}
	return buildLLMProxy(catalog, defaultModel, keys)
}

func (a *Service) reloadLLMProxy(ctx context.Context) {
	proxy := a.loadProviders(ctx, a.db)
	proxy.version = id()
	a.llmMu.Lock()
	a.llm = proxy
	a.llmMu.Unlock()
	exec(ctx, a.db, "SELECT pg_notify('skiff_resource_catalog', '')")
}

func (a *Service) publicProvider(ctx context.Context, p platformProvider) map[string]any {
	source, masked := "none", ""
	if p.Cipher != "" {
		source, masked = "custom", p.Hint
	}
	if p.Cipher == "" && p.KeyEnv != "" {
		source, masked = "env", "env:$"+p.KeyEnv
	}
	return map[string]any{"id": p.ID, "slug": p.Slug, "name": p.Name, "api": p.API, "base_url": p.BaseURL, "api_key_env": p.KeyEnv, "supports_usage_in_streaming": p.StreamUsage, "enabled": p.Enabled, "has_api_key": a.providerSecret(p) != "", "api_key_masked": masked, "api_key_source": source}
}
func (a *Service) adminLLMConfig(w http.ResponseWriter, r *http.Request) {
	a.llmConfigMu.Lock()
	defer a.llmConfigMu.Unlock()
	ctx := r.Context()
	providers := []map[string]any{}
	for _, p := range a.platformProviders(ctx, a.db) {
		providers = append(providers, a.publicProvider(ctx, p))
	}
	a.llmMu.RLock()
	proxy := a.llm
	a.llmMu.RUnlock()
	jsonOut(w, 200, map[string]any{"version": proxy.version, "default_model": proxy.list.DefaultModel, "providers": providers, "models": a.platformModels(ctx, a.db)})
}

// All writers hold the same advisory lock as Core's mode switch. Validate
// the post-mutation catalog before commit (including provider cascades).
func (a *Service) protectPlatformDefaults(ctx context.Context, t *sql.Tx) {
	if !exists(ctx, t, "SELECT 1 FROM platform_settings WHERE key='user_managed_models' AND value='false'") {
		return
	}
	proxy := a.loadProviders(ctx, t)
	for _, key := range []string{"platform_chat_defaults", "platform_exec_defaults"} {
		var raw string
		must(t.QueryRowContext(ctx, "SELECT coalesce((SELECT value FROM platform_settings WHERE key=$1),'{}')", key).Scan(&raw))
		var d struct{ Engine, Model, Thinking string }
		must(json.Unmarshal([]byte(raw), &d))
		if d.Engine != "" && d.Engine != "pi" {
			continue
		}
		if d.Model == "" {
			d.Model = proxy.list.DefaultModel
		}
		m, ok := proxy.models[d.Model]
		require(ok && (d.Thinking == "" || slices.Contains(m.public.SupportedThinkingLevels, d.Thinking)), 409, "PLATFORM_MODEL_REQUIRED: 请先保留可用的对话和执行模型，或切回用户自行配置")
	}
}
func (a *Service) adminLLMProvider(w http.ResponseWriter, r *http.Request) {
	a.llmConfigMu.Lock()
	defer a.llmConfigMu.Unlock()
	ctx := r.Context()
	key := r.PathValue("id")
	if r.Method == "DELETE" {
		tx(ctx, a.db, func(t *sql.Tx) {
			exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
			changed(ctx, t, "DELETE FROM platform_llm_providers WHERE id=$1", safeID(key))
			a.protectPlatformDefaults(ctx, t)
			exec(ctx, t, "INSERT INTO platform_settings(key,value) VALUES('llm_file_imported','true') ON CONFLICT DO NOTHING")
		})
		a.reloadLLMProxy(context.WithoutCancel(ctx))
		w.WriteHeader(204)
		return
	}
	i := readInput(w, r)
	create := r.Method == "POST"
	var p platformProvider
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
		if create {
			key = id()
			p = platformProvider{ID: key, Slug: i.str("slug"), Name: i.def("name", i.str("slug")), API: i.def("api", "openai-completions"), Enabled: true, StreamUsage: true, BaseURL: i.str("base_url")}
		} else {
			safeID(key)
			must(json.Unmarshal(one(ctx, t, "SELECT * FROM platform_llm_providers WHERE id=$1 FOR UPDATE", key), &p))
		}
		for _, field := range []struct {
			k string
			v *string
		}{{"slug", &p.Slug}, {"name", &p.Name}, {"api", &p.API}, {"base_url", &p.BaseURL}, {"api_key_env", &p.KeyEnv}} {
			if _, ok := i[field.k]; ok {
				*field.v = i.str(field.k)
			}
		}
		p.KeyEnv = strings.TrimPrefix(p.KeyEnv, "$")
		require(platformSlug.MatchString(p.Slug) && validProviderURL(p.BaseURL) && p.API != "" && len(p.API) <= 64, 400, "invalid provider configuration")
		require(p.KeyEnv == "" || validProviderKeyEnv(p.KeyEnv), 400, "invalid environment variable")
		p.Name = required(p.Name)
		p.Enabled = boolField(i, "enabled", p.Enabled)
		p.StreamUsage = boolField(i, "supports_usage_in_streaming", p.StreamUsage)
		if _, ok := i["api_key"]; ok {
			var secret string
			require(json.Unmarshal(i["api_key"], &secret) == nil && len(secret) <= 4096 && !strings.ContainsAny(secret, "\r\n"), 400, "invalid provider credential")
			p.Cipher = a.encrypt(secret)
			p.Hint = ""
			if secret != "" {
				p.Hint = keyHint(secret)
			}
		}
		if boolField(i, "clear_api_key", false) {
			p.Cipher = ""
			p.Hint = ""
		}
		exec(ctx, t, "INSERT INTO platform_settings(key,value) VALUES('llm_file_imported','true') ON CONFLICT DO NOTHING")
		if create {
			exec(ctx, t, `INSERT INTO platform_llm_providers(id,slug,name,api,base_url,api_key_env,api_key_ciphertext,api_key_hint,supports_usage_in_streaming,enabled) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, key, p.Slug, p.Name, p.API, p.BaseURL, p.KeyEnv, p.Cipher, p.Hint, p.StreamUsage, p.Enabled)
		} else {
			exec(ctx, t, `UPDATE platform_llm_providers SET slug=$2,name=$3,api=$4,base_url=$5,api_key_env=$6,api_key_ciphertext=$7,api_key_hint=$8,supports_usage_in_streaming=$9,enabled=$10,updated_at=now() WHERE id=$1`, key, p.Slug, p.Name, p.API, p.BaseURL, p.KeyEnv, p.Cipher, p.Hint, p.StreamUsage, p.Enabled)
		}
		a.protectPlatformDefaults(ctx, t)
	})
	a.reloadLLMProxy(context.WithoutCancel(ctx))
	status := 200
	if create {
		status = 201
	}
	jsonOut(w, status, a.publicProvider(ctx, p))
}

func (a *Service) adminLLMModel(w http.ResponseWriter, r *http.Request) {
	a.llmConfigMu.Lock()
	defer a.llmConfigMu.Unlock()
	ctx := r.Context()
	key := r.PathValue("id")
	if r.Method == "DELETE" {
		tx(ctx, a.db, func(t *sql.Tx) {
			exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
			changed(ctx, t, "DELETE FROM platform_llm_models WHERE id=$1", safeID(key))
			a.protectPlatformDefaults(ctx, t)
		})
		a.reloadLLMProxy(context.WithoutCancel(ctx))
		w.WriteHeader(204)
		return
	}
	i := readInput(w, r)
	create := r.Method == "POST"
	var m platformModel
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
		if create {
			key = id()
			m = platformModel{ID: key, Provider: i.str("provider_id"), Upstream: i.str("upstream_id"), Name: i.def("name", i.str("upstream_id")), Context: 32000, MaxTokens: 4096, Input: []string{"text"}, Thinking: "off", Enabled: true, Sort: 100}
		} else {
			safeID(key)
			must(json.Unmarshal(one(ctx, t, "SELECT * FROM platform_llm_models WHERE id=$1 FOR UPDATE", key), &m))
		}
		for _, f := range []struct {
			k string
			v *string
		}{{"provider_id", &m.Provider}, {"upstream_id", &m.Upstream}, {"name", &m.Name}, {"default_thinking", &m.Thinking}} {
			if _, ok := i[f.k]; ok {
				*f.v = i.str(f.k)
			}
		}
		safeID(m.Provider)
		require(exists(ctx, t, "SELECT 1 FROM platform_llm_providers WHERE id=$1", m.Provider), 404, "provider not found")
		m.Name = required(m.Name)
		m.Upstream = required(m.Upstream)
		require(!strings.ContainsAny(m.Upstream, "\r\n"), 400, "invalid upstream model")
		m.Context = intField(i, "context_window", m.Context)
		m.MaxTokens = intField(i, "max_tokens", m.MaxTokens)
		require(m.Context > 0 && m.MaxTokens > 0 && m.MaxTokens <= m.Context, 400, "invalid model token limits")
		m.Sort = intField(i, "sort_order", m.Sort)
		m.Enabled = boolField(i, "enabled", m.Enabled)
		m.Reasoning = boolField(i, "reasoning", m.Reasoning)
		m.Default = boolField(i, "is_default", m.Default)
		if _, ok := i["input"]; ok {
			m.Input = metadataList(i, "input")
		}
		require(len(m.Input) > 0, 400, "model input required")
		for _, v := range m.Input {
			require(v == "text" || v == "image", 400, "invalid model input")
		}
		if _, ok := i["supported_thinking_levels"]; ok {
			m.Levels = metadataList(i, "supported_thinking_levels")
		}
		for _, v := range m.Levels {
			validateThinking(v)
		}
		validateThinking(m.Thinking)
		m.Levels, m.Thinking = managedThinking(m.Upstream, m.Reasoning, m.Levels, m.Thinking)
		if m.Default {
			exec(ctx, t, "UPDATE platform_llm_models SET is_default=false,updated_at=now() WHERE is_default AND id<>$1", key)
		}
		args := []any{key, m.Provider, m.Upstream, m.Name, m.Context, m.MaxTokens, m.Reasoning, pq.Array(m.Input), pq.Array(m.Levels), m.Thinking, m.Default, m.Enabled, m.Sort}
		if create {
			exec(ctx, t, `INSERT INTO platform_llm_models(id,provider_id,upstream_id,name,context_window,max_tokens,reasoning,input,supported_thinking_levels,default_thinking,is_default,enabled,sort_order) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13)`, args...)
		} else {
			exec(ctx, t, `UPDATE platform_llm_models SET provider_id=$2,upstream_id=$3,name=$4,context_window=$5,max_tokens=$6,reasoning=$7,input=$8,supported_thinking_levels=$9,default_thinking=$10,is_default=$11,enabled=$12,sort_order=$13,updated_at=now() WHERE id=$1`, args...)
		}
		a.protectPlatformDefaults(ctx, t)
	})
	a.reloadLLMProxy(context.WithoutCancel(ctx))
	status := 200
	if create {
		status = 201
	}
	jsonOut(w, status, m)
}
