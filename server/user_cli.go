package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const setupRequired = "CLOUD_AGENT_SETUP_REQUIRED: 云端模型不可用，请选择其他模型或联系管理员"
const cliUnavailable = "CLOUD_AGENT_UNAVAILABLE: 暂时无法连接云端模型"
const invalidSelection = "INVALID_CLOUD_SELECTION: 请选择可用的账号、模型和思考强度"

type cliPreferences struct {
	Chat           *platformChatDefaults       `json:"chat_selection"`
	Exec           *platformChatDefaults       `json:"exec_selection"`
	ExecBinding    string                      `json:"exec_binding,omitempty"`
	Agents         map[string]executionSetting `json:"exec_agents,omitempty"`
	AllDisabled    bool                        `json:"all_disabled,omitempty"`
	execInherited  bool
	piAccount      *accountRecord
	GoogleBinding  string `json:"google_binding,omitempty"`
	GooglePending  string `json:"google_pending,omitempty"`
	GoogleDisabled bool   `json:"google_disabled,omitempty"`
}
type cloudSetup struct {
	cliPreferences `json:"-"`
	UserManaged    bool   `json:"user_managed_models"`
	Mode           string `json:"auth_mode"`
	Required       bool   `json:"setup_required"`
	Count          int    `json:"logged_in_count"`
}
type cliEngine struct {
	protocol.AgentProbeStatus
	LoggedIn bool `json:"logged_in"`
}
type cliCatalog struct {
	Google     *cliEngine                              `json:"google"`
	Binding    string                                  `json:"binding,omitempty"`
	Omitted    map[string]struct{ Chat, Exec *string } `json:"omitted_thinking,omitempty"`
	incomplete []string
}
type cliSession struct {
	ID      string    `json:"session_id"`
	Status  string    `json:"status"`
	Flow    string    `json:"flow,omitempty"`
	URL     string    `json:"auth_url,omitempty"`
	Code    string    `json:"user_code,omitempty"`
	Expires time.Time `json:"expires_at"`
}
type chatChoice struct {
	ID       string `json:"account_id"`
	Model    string `json:"model"`
	Thinking string `json:"thinking,omitempty"`
}

func (a *app) publicChoice(d *platformChatDefaults) *chatChoice {
	if d == nil || !a.publicModelID(d.Model) {
		return nil
	}
	key := d.Engine
	if key == "agy" {
		key = googleID
	}
	if !accountID(key) {
		return nil
	}
	return &chatChoice{key, d.Model, d.Thinking}
}
func (d chatChoice) defaults() platformChatDefaults {
	return platformChatDefaults{d.ID, d.Model, d.Thinking}
}

var cliHTTP = &http.Client{Timeout: 25 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// Even on error, never forward request data or runtime diagnostics. GET and
// DELETE carry the authenticated owner in a private body, never a query URL.
func (a *app) cliCall(ctx context.Context, user, method, path string, body map[string]string, out any) int {
	if !validID.MatchString(user) || len(a.runtimeSecret) < 32 || a.runtimeURL == "" {
		return 503
	}
	if body == nil {
		body = map[string]string{}
	}
	body["user_id"] = user
	req, err := http.NewRequestWithContext(ctx, method, strings.TrimRight(a.runtimeURL, "/")+"/internal/user-cli"+path, bytes.NewReader(mustJSON(body)))
	if err != nil {
		return 503
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
	resp, err := cliHTTP.Do(req)
	if err != nil {
		return 503
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case 400, 404, 409, 429:
		return resp.StatusCode
	case 200:
		if out == nil || json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out) == nil {
			return 200
		}
	}
	return 503
}

func (a *app) cliProbe(ctx context.Context, user string, targets map[string]string) (cliCatalog, bool) {
	var wire struct {
		cliCatalog
		Incomplete bool `json:"incomplete"`
	}
	if a.cliCall(ctx, user, "POST", "/probe", targets, &wire) != 200 {
		return cliCatalog{}, false
	}
	if wire.Incomplete {
		wire.incomplete = []string{"agy", googleID}
	}
	if g := wire.Google; g != nil {
		g.AgentProbeStatus = a.cleanCloudProbe(g.AgentProbeStatus)
		g.LoggedIn = g.LoggedIn && g.Available && g.Engine == "agy"
	}
	return wire.cliCatalog, true
}
func readCLI(ctx context.Context, q querier, user string) cliPreferences {
	var b []byte
	var p cliPreferences
	// Only execution settings may override the pool. Ignore personal chat and login state.
	must(q.QueryRowContext(ctx, `SELECT coalesce(pool.cloud_preferences,'{}') ||
		jsonb_build_object('exec_agents',u.cloud_preferences#>'{shared,exec_agents}',
			'all_disabled',u.cloud_preferences#>'{shared,all_disabled}') ||
		CASE WHEN u.cloud_preferences#>>'{shared,exec_selection}' IS NULL THEN '{}'::jsonb
		ELSE jsonb_build_object('exec_selection',u.cloud_preferences#>'{shared,exec_selection}',
			'exec_binding',u.cloud_preferences#>'{shared,exec_binding}') END,
		u.cloud_preferences#>>'{shared,exec_selection}' IS NULL
		FROM users u LEFT JOIN users pool ON pool.id=$2 WHERE u.id=$1`, user, providerPool).Scan(&b, &p.execInherited))
	must(json.Unmarshal(b, &p))
	key := executionID(p.Exec)
	if !p.enabled(key) {
		p.Exec, p.ExecBinding, p.execInherited = nil, "", false
	} else if setting := p.Agents[key]; p.execInherited && setting.Model != "" {
		// Platform defaults can move onto a source with a personal model.
		p.Exec.Model, p.Exec.Thinking, p.execInherited = setting.Model, setting.Thinking, false
		if key != googleID {
			r, _ := loadAccount(ctx, q, providerPool, key, false)
			p.ExecBinding = r.executionBinding(*p.Exec)
		}
	}
	if p.Chat != nil {
		var v struct {
			Chat chatChoice `json:"chat_selection"`
		}
		must(json.Unmarshal(b, &v))
		if v.Chat.ID != "" {
			p.Chat.Engine = v.Chat.ID
		}
		if p.Chat.Engine == "agy" {
			p.Chat.Engine = googleID
		}
	}
	return p
}

const notifyCLISQL = `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) SELECT 'node.updated',id,'node','cloud','{}' FROM users WHERE deleted_at IS NULL AND ($1='' OR id=$1)`

func notifyCLI(ctx context.Context, q querier, user string) error {
	if user == providerPool {
		user = ""
	}
	_, err := q.ExecContext(ctx, notifyCLISQL, user)
	return err
}

func (p cliPreferences) googleAvailable() bool {
	return !p.GoogleDisabled && p.GoogleBinding != "" && p.GoogleBinding != "disconnected" && p.GooglePending == ""
}
func (c cliCatalog) googleReady(p cliPreferences) bool {
	return p.googleAvailable() && len(c.incomplete) == 0 && c.Binding == p.GoogleBinding && c.Google != nil && c.Google.LoggedIn
}
func (p cliPreferences) configured() bool {
	return p.Chat != nil && accountID(p.Chat.Engine) && p.Chat.Model != "" && !(p.Chat.Engine == googleID && !p.googleAvailable())
}
func (a *app) cloudPreference(ctx context.Context, q querier, user string) (cliPreferences, bool) {
	return a.boundExecution(ctx, q, readCLI(ctx, q, user))
}
func (a *app) boundExecution(ctx context.Context, q querier, p cliPreferences) (cliPreferences, bool) {
	if p.Exec == nil || p.Exec.Model == "" {
		return p, false
	}
	if !accountID(p.Exec.Engine) {
		return p, p.Exec.Engine == "agy" && p.googleAvailable() && p.ExecBinding == digest(p.GoogleBinding)
	}
	r, ok := loadAccount(ctx, q, providerPool, p.Exec.Engine, false)
	if !ok || !r.Enabled || !cloudStoreAvailable() || p.ExecBinding != r.executionBinding(*p.Exec) {
		return p, false
	}
	p.piAccount = &r
	d := *p.Exec
	d.Engine = "pi"
	p.Exec = &d
	return p, true
}

// Bind the validated selection, not the refreshable OAuth token version.
func (r accountRecord) executionBinding(d platformChatDefaults) string {
	return digest(r.Owner + ":" + r.Binding + ":" + r.Model + ":" + string(mustJSON(d)))
}

func (r *accountRecord) workerAuth() string {
	if r == nil {
		return "cli_login"
	}
	return "pi:" + digest(r.Owner+":"+r.ID+":"+r.Binding)
}

// Dispatch and resume hold userLock. Never wait for Runtime's refresh callback
// under that lock. Reject an expired snapshot and rewarm the account for retry.
func (a *app) requirePiGrant(ctx context.Context, t *sql.Tx, r *accountRecord) {
	if r == nil || keyID.MatchString(r.ID) {
		return
	}
	current, ok := loadAccount(ctx, t, r.Owner, r.ID, true)
	require(ok && current.Enabled && current.Binding == r.Binding, 409, setupRequired)
	grant := current.workerGrant(t)
	if grant.Expires <= time.Now().UnixMilli() {
		a.modelCatalog(current, true)
		fail(409, setupRequired)
	}
}

// An existing job owns its model and credential generation, not the current
// default. Only legacy single-selection clients fenced pending jobs on edit.
func (a *app) checkWorkerSelection(ctx context.Context, q querier, user, worker, kind string, d platformChatDefaults) cliPreferences {
	require(a.personalWorkerReady(ctx, q, user, d.Engine), 409, setupRequired)
	p := readCLI(ctx, q, user)
	if p.Agents == nil && exists(ctx, q, `SELECT FROM workers w JOIN users u ON u.id=w.user_id
		WHERE w.user_id=$1 AND w.id=$2 AND w.status<>'running'
		AND w.created_at < (u.cloud_preferences#>>'{shared,exec_changed_at}')::timestamptz`, user, worker) {
		current, ok := a.boundExecution(ctx, q, p)
		require(ok && *current.Exec == d && current.piAccount.workerAuth() == kind, 409, setupRequired)
		return current
	}
	if d.Engine == "agy" {
		require(kind == "cli_login" && p.googleAvailable(), 409, setupRequired)
		return p
	}
	require(d.Engine == "pi" && cloudStoreAvailable(), 409, setupRequired)
	var accounts []accountRecord
	must(json.Unmarshal(many(ctx, q, `SELECT user_id AS owner,id,binding,provider,base_url AS url,model,version,enabled
		FROM cloud_model_accounts WHERE user_id=$1 AND enabled`, providerPool), &accounts))
	for _, r := range accounts {
		if r.workerAuth() == kind {
			p.piAccount = &r
			return p
		}
	}
	fail(409, setupRequired)
	return p
}

func (a *app) chatChoice(ctx context.Context, raw json.RawMessage, binding *string, strict bool) *chatChoice {
	if string(raw) == "null" {
		return nil
	}
	d := new(chatChoice)
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	require(decoder.Decode(d) == nil && accountID(d.ID) && d.Model != "", 400, invalidSelection)
	validateThinking(d.Thinking)
	// Login publication can replace a grant while model discovery is in flight.
	if d.ID == googleID {
		*binding = readCLI(ctx, a.db, providerPool).GoogleBinding
	} else {
		r, found := loadAccount(ctx, a.db, providerPool, d.ID, false)
		require(found, 404, notFoundAccount)
		*binding = r.Binding
	}
	model := d.validateModels(func(refresh bool) []modelOption { return a.accountModels(ctx, providerPool, d.ID, refresh) })
	if strict && d.Thinking == "" {
		require(len(model.Thinking) == 0, 400, "INVALID_CLOUD_SELECTION: 请为该模型指定思考强度")
		var fields struct {
			Thinking json.RawMessage `json:"thinking"`
		}
		require(json.Unmarshal(raw, &fields) == nil && fields.Thinking == nil, 400, "INVALID_CLOUD_SELECTION: 该模型不可调节思考强度，请省略 thinking")
	}
	return d
}
func (d chatChoice) validateModels(load func(bool) []modelOption) modelOption {
	for refresh := false; ; refresh = true {
		for _, m := range load(refresh) {
			if m.ID == d.Model && (d.Thinking == "" || slices.Contains(m.Thinking, d.Thinking)) {
				return m
			}
		}
		// Only login catalogs and preset edits can need one revalidation.
		require(!refresh && !keyID.MatchString(d.ID), 400, invalidSelection)
	}
}
func checkSelection(ctx context.Context, t querier, d platformChatDefaults, binding string) string {
	if d.Engine == "agy" || d.Engine == googleID {
		p := readCLI(ctx, t, providerPool)
		require(p.googleAvailable() && p.GoogleBinding == binding, 409, invalidSelection)
		return digest(binding)
	}
	rec, found := loadAccount(ctx, t, providerPool, d.Engine, false)
	require(found && rec.Enabled && rec.Binding == binding && (rec.protocol() == "" || rec.discovered() || rec.Model == d.Model), 409, invalidSelection)
	return rec.executionBinding(d)
}

func saveCLI(ctx context.Context, t *sql.Tx, user string, patch map[string]any) {
	exec(ctx, t, `UPDATE users SET cloud_preferences=CASE WHEN id=$3 THEN jsonb_strip_nulls(cloud_preferences||$2::jsonb)
		ELSE jsonb_set(cloud_preferences,'{shared}',jsonb_strip_nulls(coalesce(cloud_preferences->'shared','{}')||$2::jsonb)) END
		WHERE id=$1`, user, string(mustJSON(patch)), providerPool)
	must(notifyCLI(ctx, t, user))
}

func (a *app) setPreferences(w http.ResponseWriter, r *http.Request, user string) {
	ctx := r.Context()
	i := readInputLimit(w, r, 16384)
	require(len(i) > 0, 400, invalidSelection)
	if raw, ok := i["agent"]; ok {
		require(user != providerPool && len(i) == 1, 400, invalidSelection)
		a.patchExecutionAgent(ctx, user, raw)
		w.WriteHeader(204)
		return
	}
	var binding, chatBinding string
	patch := map[string]any{}
	for k, raw := range i {
		switch k {
		case "chat":
			// Older clients send both roles together. Never validate or persist their chat choice.
			if user == providerPool {
				patch["chat_selection"] = a.chatChoice(ctx, raw, &chatBinding, true)
			}
		case "exec":
			var e *platformChatDefaults
			patch["exec_binding"] = nil
			if d := a.chatChoice(ctx, raw, &binding, user == providerPool); d != nil {
				target := d.defaults()
				e = &target
				if d.ID == googleID {
					e.Engine = "agy"
				}
			}
			patch["exec_selection"] = e
		default:
			fail(400, invalidSelection)
		}
	}
	if len(patch) == 0 {
		w.WriteHeader(204)
		return
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		if user == providerPool {
			providerLock(ctx, t)
		} else {
			providerReadLock(ctx, t)
		}
		userLock(ctx, t, user)
		if d, ok := patch["chat_selection"].(*chatChoice); ok && d != nil {
			checkSelection(ctx, t, d.defaults(), chatBinding)
		}
		if d, ok := patch["exec_selection"].(*platformChatDefaults); ok && d != nil {
			patch["exec_binding"] = checkSelection(ctx, t, *d, binding)
		}
		if user != providerPool {
			p := readCLI(ctx, t, user)
			d := patch["exec_selection"].(*platformChatDefaults)
			if d != nil {
				require(p.enabled(executionID(d)), 409, agentConflict)
			}
			if p.Agents == nil {
				var changed time.Time
				must(t.QueryRowContext(ctx, "SELECT clock_timestamp()").Scan(&changed))
				patch["exec_changed_at"] = changed
			} else {
				p.rememberExecution()
				if d == nil {
					d = readCLI(ctx, t, providerPool).Exec
				}
				if d != nil && p.enabled(executionID(d)) {
					delete(p.Agents, executionID(d))
				}
				patch["exec_agents"] = p.Agents
			}
		}
		saveCLI(ctx, t, user, patch)
	})
	a.workspaceCLI.invalidate(user)
	w.WriteHeader(204)
}

func (a *app) userCloudAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a.requireOwner(r)
	user := who(r).UserID
	if r.Method == "GET" && r.URL.RawQuery == "view=execution" && strings.HasSuffix(r.URL.Path, "/cloud/agents") {
		require(r.ContentLength == 0, 400, invalidSelection)
		jsonOut(w, 200, a.executionAgents(r.Context(), user))
		return
	}
	if r.Method == "PATCH" {
		require(r.URL.RawQuery == "", 400, invalidSelection)
		defer a.cliSettingsLocks.lock(user)()
		a.setPreferences(w, r, user)
		return
	}
	a.cloudCatalog(w, r, user)
}

func (a *app) cloudCatalog(w http.ResponseWriter, r *http.Request, user string) {
	ctx := r.Context()
	require(r.ContentLength == 0, 400, invalidSelection)
	query := r.URL.Query()
	var bot *platformChatDefaults
	if query.Has("bot_id") {
		id := query.Get("bot_id")
		require(user != providerPool && r.URL.RawQuery == "bot_id="+id, 400, invalidSelection)
		require(validID.MatchString(id), 404, "派派不存在")
		d, err := botChatSelection(ctx, a.db, user, id)
		mustUnlessNoRows(err)
		require(err == nil, 404, "派派不存在")
		bot = &d
	} else if r.URL.RawQuery != "" {
		key := query.Get("account_id")
		account := "account_id=" + key
		refresh := r.URL.RawQuery == account+"&refresh=1" || r.URL.RawQuery == "refresh=1&"+account
		require(accountID(key) && (refresh || r.URL.RawQuery == account), 400, invalidSelection)
		jsonOut(w, 200, map[string]any{"id": key, "models": a.accountModels(ctx, providerPool, key, refresh)})
		return
	}
	accounts := a.accounts(ctx, providerPool)
	p := readCLI(ctx, a.db, user)
	ready := func(d *platformChatDefaults) *chatChoice {
		if c := a.publicChoice(d); c != nil && slices.ContainsFunc(accounts, func(m modelAccount) bool { return m.ID == c.ID && m.Status == "ready" }) {
			return c
		}
		return nil
	}
	if p.Agents != nil && !p.AllDisabled && ready(p.Exec) == nil {
		// A revoked default may leave only a per-source choice.
		sources := readySources(accounts)
		if s := sourceByID(sources, p.defaultSource(sources)); s.id != "" {
			d := s.choice(p, readCLI(ctx, a.db, providerPool), a.pickerModels(ctx, s.id))
			if d.Model != "" {
				p.Exec, p.ExecBinding, p.execInherited = &d, checkSelection(ctx, a.db, d, s.binding), false
			}
		}
	}
	out := map[string]any{"accounts": accounts, "chat": ready(p.Chat), "exec": ready(p.Exec)}
	if user == providerPool {
		for i := range accounts {
			a.projectAccountQuota(user, p.GoogleBinding, &accounts[i])
		}
	} else {
		a.projectPicker(ctx, user, p, bot, accounts, out)
	}
	jsonOut(w, 200, out)
}

func (a *app) adminCloudProviders(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	user, key := providerPool, r.PathValue("engine")
	if r.Method == "GET" && r.PathValue("session_id") == "" {
		a.cloudCatalog(w, r, user)
		return
	}
	require(r.URL.RawQuery == "" || r.Method == "DELETE" && r.URL.RawQuery == "confirm="+r.URL.Query().Get("confirm"), 400, invalidSelection)
	if r.Method == "GET" || r.Method == "DELETE" || strings.HasSuffix(r.URL.Path, "/test") || strings.HasSuffix(r.URL.Path, "/cancel") {
		require(r.ContentLength == 0, 400, invalidSelection)
	}
	if strings.HasSuffix(r.URL.Path, "/discover") && r.Method == "POST" {
		a.discoverCloudModels(w, r, user)
		return
	}
	if strings.Contains(r.URL.Path, "/login/") {
		a.loginAPI(w, r, user, key)
		return
	}
	defer a.cliSettingsLocks.lock(user)()
	switch {
	case r.Method == "PATCH" && key == "":
		a.setPreferences(w, r, user)
	case r.Method == "DELETE":
		a.deleteAccount(w, r, user, key)
	case strings.HasSuffix(r.URL.Path, "/test"):
		a.testModel(w, r, user, key)
	case r.Method == "PATCH" && loginFor(key).provider != "":
		a.toggleLogin(w, r, key)
	default:
		a.writeAccount(w, r, user, key)
	}
}

func (a *app) loginAPI(w http.ResponseWriter, r *http.Request, user, key string) {
	ctx := r.Context()
	path := "/login/start"
	body := map[string]string{}
	var lease string
	if key != "" {
		p := loginFor(key)
		require(p.provider != "", 404, notFoundAccount)
		var in struct {
			Method string `json:"method"`
		}
		if r.ContentLength != 0 {
			readCLIInput(w, r, &in)
		}
		if in.Method == "" && len(p.methods) == 1 {
			in.Method = p.methods[0]
		}
		require(slices.Contains(p.methods, in.Method), 400, "invalid login method")
		body["provider"], body["method"] = p.provider, in.Method
		var binding string
		if key == googleID {
			binding = readCLI(ctx, a.db, user).GoogleBinding
		} else {
			require(cloudStoreAvailable(), 503, storeUnavailable)
			rec, _ := loadAccount(ctx, a.db, user, key, false)
			binding = rec.Binding
		}
		lease = a.issueModelLease(&modelLease{User: user, Account: key, Binding: binding, Login: true})
		body["lease"] = lease
		time.AfterFunc(5*time.Minute, func() { a.modelLeases.Delete(lease) })
	} else {
		path = "/login/" + safeID(r.PathValue("session_id"))
		if r.Method == "POST" {
			if strings.HasSuffix(r.URL.Path, "/callback") {
				var cb struct {
					Value string `json:"callback"`
				}
				readCLIInput(w, r, &cb)
				require(len(cb.Value) > 0 && len(cb.Value) <= 8192, 400, "INVALID_CLI_CALLBACK")
				body["callback"] = cb.Value
				path += "/callback"
			} else {
				path += "/cancel"
			}
		}
	}
	var s struct {
		cliSession
		Provider string `json:"provider"`
	}
	code := a.cliCall(ctx, user, r.Method, path, body, &s)
	if code != 200 && lease != "" {
		a.modelLeases.Delete(lease)
	}
	if strings.HasSuffix(path, "/callback") {
		require(code != 400, 400, "INVALID_CLI_CALLBACK: 请检查回调链接或授权码")
		require(code != 409, 409, "CLI_LOGIN_NOT_PENDING: 登录状态已变化")
	}
	require(code == 200, code, "CLOUD_LOGIN_FAILED: 登录请求失败")
	require(validID.MatchString(s.ID) && (key == "" && s.ID == r.PathValue("session_id") || key == "oauth_"+s.Provider) && loginFor("oauth_"+s.Provider).provider != "" && slices.Contains([]string{"pending", "completed", "failed", "expired", "canceled"}, s.Status), 503, cliUnavailable)
	if s.Status != "pending" {
		s.Flow, s.URL, s.Code = "", "", ""
	}
	jsonOut(w, 200, s.cliSession)
}
func readCLIInput(w http.ResponseWriter, r *http.Request, out any) {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	d.DisallowUnknownFields()
	require(d.Decode(out) == nil && d.Decode(new(any)) == io.EOF, 400, "invalid request")
}
