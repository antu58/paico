package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/secrets"
)

const googleID = "oauth_google"
const notFoundAccount = "CLOUD_ACCOUNT_NOT_FOUND: 模型账号不存在"

type loginProvider struct {
	provider string
	methods  []string
}

var loginProviders = []loginProvider{
	{"openai-codex", []string{"device_code", "browser"}},
	{"anthropic", []string{"browser", "copy_code"}},
	{"github-copilot", []string{"device_code"}},
	{"kimi-coding", []string{"device_code"}},
	{"xai", []string{"device_code"}},
	{"openrouter", []string{"browser"}},
	{"google", []string{"browser"}},
}

func loginFor(account string) loginProvider {
	for _, p := range loginProviders {
		if account == "oauth_"+p.provider {
			return p
		}
	}
	return loginProvider{}
}

var keyID = regexp.MustCompile(`^key_[0-9a-f]{32}$`)

func accountID(s string) bool { return keyID.MatchString(s) || loginFor(s).provider != "" }

type modelAccount struct {
	ID       string               `json:"id"`
	Revision string               `json:"revision,omitempty"`
	Provider string               `json:"provider"`
	Name     string               `json:"name,omitempty"`
	Status   string               `json:"status"`
	Added    bool                 `json:"added,omitempty"`
	Quota    *protocol.AgentQuota `json:"quota,omitempty"`
	Methods  []string             `json:"methods,omitempty"`
	URL      string               `json:"base_url,omitempty"`
	Model    string               `json:"model,omitempty"`
}
type modelOption struct {
	ID       string   `json:"id"`
	Thinking []string `json:"thinking,omitempty"`
}

type accountRecord struct {
	secrets.CloudModel
	Name, Model string
	Enabled     bool
}

func loadAccount(ctx context.Context, q querier, user, key string, lock bool) (accountRecord, bool) {
	r := accountRecord{CloudModel: secrets.CloudModel{Owner: user, ID: key}}
	query := `SELECT provider,name,base_url,model,enabled,binding,version FROM cloud_model_accounts WHERE user_id=$1 AND id=$2`
	columns := []any{&r.Provider, &r.Name, &r.URL, &r.Model, &r.Enabled, &r.Binding, &r.Version}
	if lock {
		query = `SELECT provider,name,base_url,model,enabled,binding,version,ciphertext,nonce,wrapped_dek FROM cloud_model_accounts WHERE user_id=$1 AND id=$2 FOR UPDATE`
		columns = append(columns, &r.Ciphertext, &r.Nonce, &r.Wrapped)
	}
	err := q.QueryRowContext(ctx, query, user, key).Scan(columns...)
	mustUnlessNoRows(err)
	return r, err == nil
}

func (r accountRecord) open(t *sql.Tx) []byte {
	b, err := r.Open(openVault(t))
	require(err == nil, 503, storeUnavailable)
	return b
}

func (r *accountRecord) save(ctx context.Context, t *sql.Tx, value []byte) {
	r.Version++
	require(r.Seal(openVault(t), value) == nil, 503, storeUnavailable)
	result, err := t.ExecContext(ctx, `INSERT INTO cloud_model_accounts(user_id,id,provider,name,base_url,model,enabled,binding,version,ciphertext,nonce,wrapped_dek)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)
 ON CONFLICT(user_id,id) DO UPDATE SET provider=$3,name=$4,base_url=$5,model=$6,enabled=$7,binding=$8,version=$9,ciphertext=$10,nonce=$11,wrapped_dek=$12
 WHERE cloud_model_accounts.version=excluded.version-1`, r.Owner, r.ID, r.Provider, r.Name, r.URL, r.Model, r.Enabled, r.Binding, r.Version, r.Ciphertext, r.Nonce, r.Wrapped)
	must(err)
	n, err := result.RowsAffected()
	must(err)
	require(n == 1, 409, "CLOUD_ACCOUNT_CHANGED")
}

func (r accountRecord) protocol() string {
	switch r.Provider {
	case "qwen", "zai", "openai-completions":
		return "openai-completions"
	case "anthropic-messages":
		return r.Provider
	}
	return ""
}
func (r accountRecord) endpoint() string {
	switch r.Provider {
	case "qwen":
		return "https://dashscope.aliyuncs.com/compatible-mode/v1"
	case "zai":
		return "https://api.z.ai/api/paas/v4"
	}
	return r.URL
}
func modelOptions(p protocol.AgentProbeStatus) []modelOption {
	out := []modelOption{}
	for _, m := range p.Models {
		out = append(out, modelOption{m.ID, m.SupportedThinkingLevels})
	}
	return out
}
func (a *app) accountModels(ctx context.Context, user, key string, refresh bool) []modelOption {
	if !a.userManaged() {
		s, d := a.chatDefaultsSnapshot()
		require(key == googleID && d.Engine == "agy", 404, notFoundAccount)
		return modelOptions(s.probes["agy"])
	}
	if key == googleID {
		p := readCLI(ctx, a.db, user)
		require(p.googleAvailable(), 409, invalidSelection)
		target := map[string]string{"engine": "agy", "binding": p.GoogleBinding}
		if refresh {
			target["validate"] = "true"
		}
		c, ok := a.cliProbe(ctx, user, target)
		require(ok && len(c.incomplete) == 0 && c.Google != nil && c.Google.Engine == "agy" && c.Google.Found, 503, cliUnavailable)
		require(c.Binding == p.GoogleBinding && c.googleReady(readCLI(ctx, a.db, user)), 409, invalidSelection)
		require(len(c.Google.Models) > 0, 503, cliUnavailable)
		return modelOptions(c.Google.AgentProbeStatus)
	}
	r, found := loadAccount(ctx, a.db, user, key, false)
	require(found, 404, notFoundAccount)
	require(r.Enabled, 409, invalidSelection)
	require(cloudStoreAvailable(), 503, storeUnavailable)
	return a.models(ctx, r, refresh)
}

// Public comparison tag only; never return a login session ID or the binding.
func cloudRevision(user, key, binding string, version int64) string {
	return digest(user + ":" + key + ":" + binding + ":" + strconv.FormatInt(version, 10))
}

func (a *app) accounts(ctx context.Context, user string) []modelAccount {
	accounts := make([]modelAccount, 0, len(loginProviders))
	if !a.userManaged() {
		s, d := a.chatDefaultsSnapshot()
		if d.Engine == "agy" {
			status := "unavailable"
			if _, problem := d.resolve(s); problem == nil {
				status = "ready"
			}
			accounts = append(accounts, modelAccount{ID: googleID, Provider: "google", Status: status})
		}
		return accounts
	}
	for _, p := range loginProviders {
		accounts = append(accounts, modelAccount{ID: "oauth_" + p.provider, Provider: p.provider, Methods: p.methods, Status: "disconnected"})
	}
	catalog, ok := a.cliProbe(ctx, user, nil)
	google := &accounts[len(accounts)-1]
	p := readCLI(ctx, a.db, user)
	google.Revision = cloudRevision(user, googleID, p.GoogleBinding, 0)
	if p.GoogleBinding == "disconnected" {
		google.Status = "disconnected"
	} else if !p.googleAvailable() || !ok || len(catalog.incomplete) > 0 || p.GoogleBinding != "" && (catalog.Google == nil || !catalog.Google.Found) {
		google.Status = "unavailable"
		google.Added = p.GoogleBinding != ""
	} else if catalog.googleReady(p) {
		google.Status = "ready"
		google.Added = true
	} else if p.GoogleBinding != "" {
		google.Status = "reauth"
		google.Added = true
	}
	rows, err := a.db.QueryContext(ctx, `SELECT id,provider,name,base_url,model,enabled,binding,version FROM cloud_model_accounts WHERE user_id=$1 ORDER BY id`, user)
	must(err)
	defer rows.Close()
	available := cloudStoreAvailable()
	for rows.Next() {
		var item modelAccount
		var enabled bool
		var binding string
		var version int64
		must(rows.Scan(&item.ID, &item.Provider, &item.Name, &item.URL, &item.Model, &enabled, &binding, &version))
		item.Revision = cloudRevision(user, item.ID, binding, version)
		item.Status = "ready"
		if !enabled {
			item.Status = "reauth"
			if keyID.MatchString(item.ID) {
				item.Status = "disabled"
			}
		} else if !available || !ok {
			item.Status = "unavailable"
		}
		if keyID.MatchString(item.ID) {
			accounts = append(accounts, item)
		} else {
			for i := range accounts {
				if accounts[i].ID == item.ID {
					accounts[i].Added = true
					accounts[i].Status = item.Status
					accounts[i].Revision = item.Revision
					break
				}
			}
		}
	}
	must(rows.Err())
	for i := range accounts {
		a.projectAccountQuota(user, p.GoogleBinding, &accounts[i])
	}
	return accounts
}

var cloudKeyMarker = regexp.MustCompile(`(?i)(?:^|[^a-z0-9])(?:sk-|github_pat_|gh[pousr]_|AIza|ya29\.|xox[baprs]-)[a-z0-9_.-]{6,}`)
var basePath = regexp.MustCompile(`^(/[A-Za-z0-9._~-]+)*/?$`)

const invalidPublicBase = "public HTTPS URL required"

func normalizedBase(raw, problem string) string {
	u, err := url.Parse(raw)
	require(err == nil && len(raw) <= 512 && u.Scheme == "https" && u.User == nil && u.Hostname() != "" && (u.Port() == "" || u.Port() == "443") && !strings.ContainsAny(raw, "%?#\\") && basePath.MatchString(u.Path) && !strings.Contains("/"+u.Path+"/", "/../") && !strings.Contains("/"+u.Path+"/", "/./"), 400, problem)
	require(!strings.HasSuffix(u.Host, ":"), 400, problem)
	u.Host = strings.ToLower(strings.TrimSuffix(u.Host, ":443"))
	return strings.TrimSuffix(u.String(), "/")
}

func publicBase(ctx context.Context, raw string) string {
	return checkedPublicBase(ctx, raw, invalidPublicBase)
}

func checkedPublicBase(ctx context.Context, raw, problem string) string {
	base := normalizedBase(raw, problem)
	u, _ := url.Parse(base)
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	_, err := publicAddresses(ctx, u.Hostname())
	require(err == nil, 400, problem)
	return base
}

func (a *app) writeAccount(w http.ResponseWriter, r *http.Request, user, key string) {
	ctx := r.Context()
	create := r.Method == "POST"
	var record accountRecord
	if create {
		key = "key_" + id()
		record = accountRecord{CloudModel: secrets.CloudModel{Owner: user, ID: key}, Enabled: true}
	} else {
		var ok bool
		record, ok = loadAccount(ctx, a.db, user, key, false)
		require(ok && keyID.MatchString(key), 404, notFoundAccount)
	}
	i := readInputLimit(w, r, 16384)
	defer clear(i["api_key"])
	const invalid = "INVALID_CLOUD_ACCOUNT"
	require(len(i) > 0 && (len(i) > 1 || i["revision"] == nil) && (!create || i["name"] != nil), 400, invalid)
	oldProvider, oldURL, oldModel := record.Provider, record.URL, record.Model
	var value, revision string
	for k, raw := range i {
		var dest any
		switch k {
		case "revision":
			require(!create, 400, invalid)
			dest = &revision
		case "provider":
			dest = &record.Provider
		case "name":
			dest = &record.Name
		case "model":
			dest = &record.Model
		case "base_url":
			dest = &record.URL
		case "enabled":
			require(!create, 400, invalid)
			dest = &record.Enabled
		case "api_key":
			dest = &value
		default:
			fail(400, invalid)
		}
		require(string(raw) != "null" && json.Unmarshal(raw, dest) == nil, 400, invalid)
	}
	require(slices.Contains([]string{"deepseek", "minimax", "google", "openai", "anthropic", "openrouter", "qwen", "zai", "openai-completions", "anthropic-messages"}, record.Provider), 400, invalid)
	metadata := record.Name + " " + record.URL + " " + record.Model
	require(!cloudKeyMarker.MatchString(metadata) && !privateMemoryContent.MatchString(metadata) && (value == "" || !strings.Contains(metadata, value)), 400, invalid)
	require(!create || value != "", 400, "CLOUD_KEY_REQUIRED")
	require(cloudStoreAvailable(), 503, storeUnavailable)
	if i["revision"] != nil {
		require(revision == record.revision(), 409, accountChanged)
	}
	require(record.discovered() || protocol.ValidAgentModelID(record.Model) && a.cloudPublicText(record.Model, true), 400, invalid)
	require(len(record.Name) <= 120 && a.cloudPublicText(record.Name, false) && a.cloudPublicText(record.URL, true), 400, invalid)
	if record.Provider == "openai-completions" && !record.discovered() {
		// Existing pinned connections can be kept, never used to bypass discovery.
		require(oldProvider == record.Provider && oldURL == record.URL && oldModel == record.Model && i["api_key"] == nil, 400, invalid)
	}
	if record.Provider == "openai-completions" || record.Provider == "anthropic-messages" {
		if create || oldProvider != record.Provider || oldURL != record.URL {
			require(value != "", 400, "CLOUD_KEY_REQUIRED")
			if record.discovered() {
				record.URL = normalizedBase(record.URL, invalidPublicBase)
			} else {
				record.URL = publicBase(ctx, record.URL)
			}
		}
	} else {
		require(record.URL == "", 400, invalid)
	}
	changedTarget := oldURL != record.URL || oldProvider != record.Provider
	if i["api_key"] != nil {
		require(validCloudKey(value), 400, invalid)
		record.Binding = id()
	} else {
		require(!changedTarget, 400, "CLOUD_KEY_REQUIRED")
	}
	if record.discovered() && (create || changedTarget || i["model"] != nil || i["api_key"] != nil) {
		require(record.Enabled && i["model"] != nil, 400, invalid)
		account := key
		if create {
			account = ""
		}
		models := a.connectionModels(ctx, user, account, revision, record.URL, value)
		require(len(models) > 0, 422, "CLOUD_DIRECTORY_EMPTY: 暂无可用模型")
	} else if create || changedTarget || i["model"] != nil {
		require(record.Enabled, 409, invalidSelection)
		chatChoice{Model: record.Model}.validateModels(func(refresh bool) []modelOption { return a.models(ctx, record, refresh) })
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		prev, ok := loadAccount(ctx, t, user, key, true)
		require(create != ok && prev.Version == record.Version, 409, "CLOUD_ACCOUNT_CHANGED")
		require(activeUser(ctx, t, user), 404, notFoundAccount)
		if ok {
			old := prev.open(t)
			defer clear(old)
			if value == "" {
				value = string(old)
			}
			require(!changedTarget || string(old) != value, 400, "CLOUD_KEY_REQUIRED")
			require(!strings.Contains(record.Name+record.URL+record.Model, string(old)), 400, invalid)
		}
		require(!strings.Contains(record.Name+record.URL+record.Model, value), 400, invalid)
		b := []byte(value)
		defer clear(b)
		if ok && (!record.Enabled || prev.Binding != record.Binding || prev.Model != record.Model) {
			a.revokePiExecution(ctx, t, prev)
		}
		record.save(ctx, t, b)
		notifyCLI(ctx, t, user)
	})
	a.workspaceCLI.invalidate(user)
	if create {
		jsonOut(w, 201, map[string]string{"id": key})
	} else {
		w.WriteHeader(204)
	}
}

func (a *app) revokePiExecution(ctx context.Context, t *sql.Tx, r accountRecord) {
	exec(ctx, t, `UPDATE users SET cloud_preferences=cloud_preferences-'exec_selection'-'exec_binding' WHERE id=$1 AND cloud_preferences#>>'{exec_selection,engine}'=$2`, r.Owner, r.ID)
	// A running snapshot can outlive a change of default. Cancel by the original
	// account generation, not by the user's current preference or model name.
	var jobs []struct{ ID, Session, Path, Question string }
	must(json.Unmarshal(many(ctx, t, `SELECT id,session_id AS session,local_path AS path,pending_question_id AS question
		FROM workers WHERE user_id=$1 AND node_id='cloud' AND engine='pi' AND auth_kind=$2 AND status IN `+collaborationActive+` FOR UPDATE`, r.Owner, r.workerAuth()), &jobs))
	for _, row := range jobs {
		job := workerJob{Job: protocol.Job{ID: row.ID, UserID: r.Owner, NodeID: "cloud", Path: row.Path}}
		cancelWorkerTx(ctx, t, job, row.Session, firstConfigured(row.Question, id()))
	}
	if len(jobs) > 0 {
		onTransactionCommit(t, func() { a.workerCanceled(context.WithoutCancel(ctx), r.Owner, "cloud") })
	}
}

func (a *app) deleteAccount(w http.ResponseWriter, r *http.Request, user, key string) {
	ctx := r.Context()
	require(accountID(key), 404, notFoundAccount)
	// Never wait for Runtime while holding userLock: login publication
	// takes the per-home lock first and calls back into Core.
	catalog, reachable := a.cliProbe(ctx, user, nil)
	var binding string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		p := readCLI(ctx, t, user)
		var version int64
		var rec accountRecord
		if key == googleID {
			requireGoogleIdle(ctx, t, user)
			require(reachable, 503, cliUnavailable)
			require(p.GooglePending == "" || p.GooglePending == "removing", 409, "CLOUD_ACCOUNT_CHANGED")
			require(p.GoogleBinding != "disconnected" && (p.GoogleBinding != "" || p.GooglePending == "removing" || catalog.Google != nil && catalog.Google.LoggedIn), 404, notFoundAccount)
			binding = p.GoogleBinding
		} else {
			var ok bool
			rec, ok = loadAccount(ctx, t, user, key, true)
			require(ok, 404, notFoundAccount)
			binding, version = rec.Binding, rec.Version
		}
		var ready int
		if reachable && cloudStoreAvailable() {
			must(t.QueryRowContext(ctx, "SELECT count(*) FROM cloud_model_accounts WHERE user_id=$1 AND id<>$2 AND enabled", user, key).Scan(&ready))
		}
		if key != googleID && catalog.googleReady(p) {
			ready++
		}
		used := p.Chat != nil && p.Chat.Engine == key || p.Exec != nil && (p.Exec.Engine == key || key == googleID && p.Exec.Engine == "agy") ||
			exists(ctx, t, `SELECT FROM bots WHERE user_id=$1 AND chat_engine=$2 UNION ALL SELECT FROM bot_sessions WHERE user_id=$1 AND (chat_override->>'account_id'=$2 OR chat_engine=$2)`, user, key)
		if r.URL.RawQuery != "" {
			require(r.URL.Query().Get("confirm") == cloudRevision(user, key, binding, version), 409, "CLOUD_ACCOUNT_CHANGED")
		} else {
			require(!used && ready > 0, 409, "LAST_CLOUD_AGENT_CONFIRM_REQUIRED: 请确认删除账号")
		}
		a.accountQuotas.Delete(cloudRevision(user, key, binding, version))
		if key == googleID {
			exec(ctx, t, `UPDATE users SET cloud_preferences=(CASE WHEN cloud_preferences#>>'{exec_selection,engine}'='agy' THEN cloud_preferences-'exec_selection' ELSE cloud_preferences END)||'{"google_pending":"removing"}'::jsonb WHERE id=$1`, user)
		} else {
			a.revokePiExecution(ctx, t, rec)
			changed(ctx, t, "DELETE FROM cloud_model_accounts WHERE user_id=$1 AND id=$2", user, key)
		}
		notifyCLI(ctx, t, user)
	})
	a.workspaceCLI.invalidate(user)
	if key == googleID {
		// A failed cleanup stays fenced and retryable. A later publication
		// owns a different marker and must not be disconnected by this RPC.
		ctx = context.WithoutCancel(ctx)
		require(a.cliCall(ctx, user, "DELETE", "/accounts/"+user+"/agy", map[string]string{"binding": binding}, nil) == 200, 503, cliUnavailable)
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, user)
			exec(ctx, t, `UPDATE users SET cloud_preferences=(cloud_preferences-'google_pending')||'{"google_binding":"disconnected"}'::jsonb WHERE id=$1 AND cloud_preferences->>'google_pending'='removing'`, user)
			notifyCLI(ctx, t, user)
		})
		a.workspaceCLI.invalidate(user)
	}
	w.WriteHeader(204)
}
