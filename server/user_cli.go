package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

const setupRequired = "CLOUD_AGENT_SETUP_REQUIRED: 请先登录云电脑智能体，确认对话和执行模型"
const cliUnavailable = "CLOUD_AGENT_UNAVAILABLE: 暂时无法连接云电脑智能体"
const invalidSelection = "INVALID_CLOUD_SELECTION: 请选择已登录智能体的可用模型和思考强度"

// Never store provider material, session IDs or login URLs in this document.
type cliPreferences struct {
	AuthKind  string                `json:"auth_kind,omitempty"`
	Completed bool                  `json:"onboarding_completed"`
	Chat      *platformChatDefaults `json:"chat_selection"`
	Exec      *platformChatDefaults `json:"exec_selection"`
}
type cloudSetup struct {
	cliPreferences
	UserManaged bool   `json:"user_managed_models"`
	Mode        string `json:"auth_mode"`
	Required    bool   `json:"setup_required"`
	Count       int    `json:"logged_in_count"`
}
type cliEngine struct {
	protocol.AgentProbeStatus
	Name     string                `json:"name"`
	AuthKind string                `json:"auth_kind"`
	LoggedIn bool                  `json:"logged_in"`
	Chat     *platformChatDefaults `json:"recommended_chat"`
	Exec     *platformChatDefaults `json:"recommended_exec"`
}

func (e cliEngine) MarshalJSON() ([]byte, error) {
	type wire cliEngine
	if e.Models == nil {
		e.Models = []protocol.AgentModelCapability{}
	}
	return json.Marshal(struct {
		wire
		Models []protocol.AgentModelCapability `json:"models"`
	}{wire(e), e.Models})
}

type cliCatalog struct {
	incomplete []string              // Internal only; a timeout is not a confirmed logout.
	Engines    []cliEngine           `json:"available_engines"`
	Chat       *platformChatDefaults `json:"recommended_chat"`
	Exec       *platformChatDefaults `json:"recommended_exec"`
}
type cloudAgentsView struct {
	cloudSetup
	cliCatalog
}
type cliSession struct {
	ID           string `json:"session_id"`
	Engine       string `json:"engine"`
	Status       string `json:"status"`
	Flow         string `json:"flow,omitempty"`
	URL          string `json:"auth_url,omitempty"`
	Code         string `json:"user_code,omitempty"`
	Instructions *struct {
		ZH string `json:"zh"`
		EN string `json:"en"`
	} `json:"instructions,omitempty"`
	Expires          time.Time `json:"expires_at"`
	*cloudAgentsView `json:"agents,omitempty"`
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
func (c cliCatalog) engine(name string) *cliEngine {
	for i := range c.Engines {
		if c.Engines[i].Engine == name {
			return &c.Engines[i]
		}
	}
	return nil
}
func (e cliEngine) valid(d *platformChatDefaults) bool {
	if !e.LoggedIn || d == nil || d.Engine != e.Engine {
		return false
	}
	for _, m := range e.Models {
		if m.ID == d.Model {
			return len(m.SupportedThinkingLevels) == 0 && d.Thinking == "" || slices.Contains(m.SupportedThinkingLevels, d.Thinking)
		}
	}
	return false
}
func (c cliCatalog) valid(d *platformChatDefaults) bool {
	if d == nil {
		return false
	}
	e := c.engine(d.Engine)
	return e != nil && e.valid(d)
}

// A runtime recommendation is only a hint. Fall back within this account's
// sanitized catalog, not a model that the operator or another account saw.
func (e cliEngine) fallback(exec bool) *platformChatDefaults {
	if !e.LoggedIn || len(e.Models) == 0 {
		return nil
	}
	var chat, strong []string
	switch e.Engine {
	case "copilot":
		chat = []string{"mini", "haiku", "flash", "sonnet", "auto"}
		strong = []string{"opus", "codex", "pro", "sonnet"}
	case "cursor":
		chat = []string{"auto", "mini", "flash", "haiku"}
		strong = []string{"opus", "codex", "pro", "sonnet", "composer"}
	case "kimi":
		chat = []string{"flash", "turbo", "lite"}
		strong = []string{"thinking", "reason", "pro"}
	default:
		return nil
	}
	prefs := chat
	if exec {
		prefs = strong
	}
	best, score := e.Models[0], len(prefs)+2
	for _, m := range e.Models {
		rank := len(prefs) + 1
		if m.IsDefault {
			rank--
		}
		for i, part := range prefs {
			if strings.Contains(strings.ToLower(m.ID), part) {
				rank = i
				break
			}
		}
		if rank < score {
			best, score = m, rank
		}
	}
	return &platformChatDefaults{Engine: e.Engine, Model: best.ID}
}

func (a *app) cliProbe(ctx context.Context, user string, targets map[string]string) (cliCatalog, bool) {
	var wire struct {
		cliCatalog
		Incomplete []string `json:"incomplete_engines"`
	}
	result := cliCatalog{Engines: []cliEngine{}}
	if a.cliCall(ctx, user, "POST", "/probe", targets, &wire) != 200 || wire.Engines == nil {
		return result, false
	}
	result.incomplete = wire.Incomplete
	for _, e := range wire.Engines {
		if !e.Found || !slices.Contains(cloudExternalEngines, e.Engine) || result.engine(e.Engine) != nil {
			continue
		}
		e.AgentProbeStatus = a.cleanCloudProbe(e.AgentProbeStatus)
		e.Name, e.AuthKind = externalAgentNames[e.Engine], "cli_login"
		e.LoggedIn = e.LoggedIn && e.Available
		if !e.LoggedIn {
			e.Models = nil
		}
		if !e.valid(e.Chat) {
			e.Chat = e.fallback(false)
		}
		if !e.valid(e.Exec) {
			e.Exec = e.fallback(true)
		}
		if result.Chat == nil && e.Chat != nil && e.Exec != nil {
			result.Chat, result.Exec = e.Chat, e.Exec
		}
		result.Engines = append(result.Engines, e)
	}
	return result, true
}
func readCLI(ctx context.Context, q querier, user string) cliPreferences {
	var b []byte
	var p cliPreferences
	must(q.QueryRowContext(ctx, "SELECT cloud_preferences FROM users WHERE id=$1", user).Scan(&b))
	must(json.Unmarshal(b, &p))
	p.AuthKind = "cli_login"
	return p
}

const notifyCLISQL = `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) SELECT 'node.updated',id,'node','cloud','{}' FROM users WHERE $1='' OR id=$1`

func notifyCLI(ctx context.Context, q querier, user string) {
	exec(ctx, q, notifyCLISQL, user)
}
func saveCLI(ctx context.Context, t *sql.Tx, user string, p cliPreferences) {
	exec(ctx, t, "UPDATE users SET cloud_preferences=$2::jsonb WHERE id=$1", user, string(mustJSON(p)))
	notifyCLI(ctx, t, user)
}
func (c cliCatalog) view(p cliPreferences) cloudAgentsView {
	s := cloudSetup{cliPreferences: p, UserManaged: true, Mode: "user_cli"}
	for _, e := range c.Engines {
		if e.LoggedIn {
			s.Count++
		}
	}
	s.Required = !p.configured()
	return cloudAgentsView{s, c}
}
func (p cliPreferences) configured() bool {
	return p.Completed && p.Chat != nil && p.Chat.Engine != "" && p.Exec != nil && p.Exec.Engine != ""
}
func (a *app) cloudView(ctx context.Context, q querier, user string, targets map[string]string) cloudAgentsView {
	if !a.userManaged() {
		return a.platformView()
	}
	p := readCLI(ctx, q, user)
	c, ok := a.cliProbe(ctx, user, targets)
	if !ok {
		fail(503, cliUnavailable)
	}
	return c.view(p)
}
func (a *app) cloudPreference(ctx context.Context, q querier, user string) (cliPreferences, bool) {
	p := readCLI(ctx, q, user)
	return p, p.configured()
}
func (a *app) accountChat(ctx context.Context, q querier, user string) (cloudChatTarget, error) {
	if !a.userManaged() {
		return a.currentCloudChatTarget()
	}
	p, ok := a.cloudPreference(ctx, q, user)
	if !ok {
		return cloudChatTarget{}, sessionEngineUnavailable{"cli_login"}
	}
	return cloudChatTarget{Engine: p.Chat.Engine, Model: p.Chat.Model, Thinking: p.Chat.Thinking, AuthKind: "cli_login"}, nil
}
func (a *app) checkCLI(ctx context.Context, q querier, user string) {
	if a.userManaged() {
		_, ok := a.cloudPreference(ctx, q, user)
		require(ok, 409, setupRequired)
	}
}
func (a *app) userCloudAPI(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a.requireOwner(r)
	user, ctx := who(r).UserID, r.Context()
	a.cloudAgentSyncMu.RLock()
	defer a.cloudAgentSyncMu.RUnlock()
	if r.Method == "GET" && r.PathValue("session_id") == "" {
		started := time.Now()
		var targets map[string]string
		if engines, ok := r.URL.Query()["engine"]; ok {
			require(len(engines) == 1 && slices.Contains(cloudExternalEngines, engines[0]), 400, "invalid engine")
			targets = map[string]string{"engine": engines[0]}
		}
		view := a.cloudView(ctx, a.db, user, targets)
		projected := time.Now()
		out := &sizedJSONWriter{ResponseWriter: w}
		jsonOut(out, 200, view)
		if cloudAgentsTiming.due(started) {
			log.Printf("cloud_agents projection_ms=%d encode_write_ms=%d bytes=%d", projected.Sub(started).Milliseconds(), time.Since(projected).Milliseconds(), out.size)
		}
		return
	}
	require(a.userManaged(), 409, "CLOUD_MODE_PLATFORM_MANAGED: 当前由平台统一配置")
	engine := r.PathValue("engine")
	if engine != "" {
		require(slices.Contains(cloudExternalEngines, engine), 400, "invalid engine")
	}
	if r.Method == "PATCH" || r.Method == "DELETE" {
		var body struct {
			Chat     *platformChatDefaults `json:"chat"`
			Exec     *platformChatDefaults `json:"exec"`
			Complete bool                  `json:"complete_onboarding"`
		}
		var targets map[string]string
		if r.Method == "PATCH" {
			readCLIInput(w, r, &body)
			require(body.Chat != nil && body.Exec != nil && slices.Contains(cloudExternalEngines, body.Chat.Engine) && slices.Contains(cloudExternalEngines, body.Exec.Engine), 400, invalidSelection)
			targets = map[string]string{"engine": body.Chat.Engine, "validate": "true"}
			if body.Exec.Engine != body.Chat.Engine {
				targets["exec_engine"] = body.Exec.Engine
			}
		}
		// A slow target refresh must not hold the database admission lock.
		defer a.cliSettingsLocks.lock(user)()
		c, ok := a.cliProbe(ctx, user, targets)
		require(ok, 503, cliUnavailable)
		var result cloudAgentsView
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, user)
			p := readCLI(ctx, t, user)
			if r.Method == "PATCH" {
				require(c.valid(body.Chat) && c.valid(body.Exec), 400, invalidSelection)
				p.Chat, p.Exec = body.Chat, body.Exec
				p.Completed = p.Completed || body.Complete
			} else {
				view := c.view(p)
				e := c.engine(engine)
				require(e != nil && e.LoggedIn, 404, "CLOUD_AGENT_NOT_FOUND: 智能体未登录")
				require(view.Count > 1 || r.URL.Query().Get("confirm") == "true", 409, "LAST_CLOUD_AGENT_CONFIRM_REQUIRED: 删除后对话与云端执行功能将不可用")
				require(a.cliCall(ctx, user, "DELETE", "/accounts/"+user+"/"+engine, nil, nil) == 200, 503, cliUnavailable)
				a.workspaceCLI.invalidate(user) // External logout survives a DB rollback.
				e.LoggedIn, e.Available, e.Runnable = false, false, false
				e.Status = "unavailable"
				e.DefaultModel, e.DefaultThinking = "", ""
				e.Models = nil
				e.Chat = nil
				e.Exec = nil
				c.Chat, c.Exec = nil, nil
				for _, item := range c.Engines {
					if item.LoggedIn && item.Chat != nil && item.Exec != nil {
						c.Chat, c.Exec = item.Chat, item.Exec
						break
					}
				}
				if p.Chat != nil && p.Chat.Engine == engine {
					p.Chat = c.Chat
				}
				if p.Exec != nil && p.Exec.Engine == engine {
					p.Exec = c.Exec
				}
				if view.Count == 1 || p.Completed && (p.Chat == nil || p.Exec == nil) {
					p = cliPreferences{AuthKind: "cli_login"}
				}
			}
			saveCLI(ctx, t, user, p)
			result = c.view(p)
			a.installWorkspaceCLI(t, user, result.cloudSetup)
		})
		jsonOut(w, 200, result)
		return
	}
	var s cliSession
	path := "/login/start"
	body := map[string]string{"engine": engine}
	if engine == "" {
		id := safeID(r.PathValue("session_id"))
		path = "/login/" + id
		if r.Method == "POST" {
			if strings.HasSuffix(r.URL.Path, "/callback") {
				var cb struct {
					Value string `json:"callback"`
				}
				readCLIInput(w, r, &cb)
				require(len(cb.Value) > 0 && len(cb.Value) <= 8192, 400, "INVALID_CLI_CALLBACK: 请检查回调链接或授权码")
				body = map[string]string{"callback": cb.Value}
				path += "/callback"
			} else {
				path += "/cancel"
			}
		}
	}
	code := a.cliCall(ctx, user, r.Method, path, body, &s)
	if code == 400 {
		fail(400, "INVALID_CLI_CALLBACK: 请检查回调链接或授权码")
	}
	if code == 404 {
		fail(404, "CLI_LOGIN_NOT_FOUND: 登录会话或智能体不存在")
	}
	if code == 409 {
		fail(409, "CLI_LOGIN_NOT_PENDING: 登录会话已结束或已提交")
	}
	require(code == 200, code, cliUnavailable)
	require(validID.MatchString(s.ID) && slices.Contains(cloudExternalEngines, s.Engine) && slices.Contains([]string{"pending", "completed", "failed", "expired", "canceled"}, s.Status), 503, cliUnavailable)
	if s.Status != "pending" {
		s.Flow, s.URL, s.Code, s.Instructions = "", "", "", nil
	} else if s.Instructions != nil {
		s.Instructions.ZH = localized(userLanguage(ctx, a.db, user), s.Instructions.ZH, s.Instructions.EN)
	}
	if s.Status == "canceled" || strings.HasSuffix(path, "/cancel") {
		a.workspaceCLI.invalidate(user)
	}
	if s.Status == "completed" {
		a.workspaceCLI.invalidate(user)
		view := a.cloudView(ctx, a.db, user, nil)
		s.cloudAgentsView = &view
		if _, seen := a.completedLogins.LoadOrStore(s.ID, true); !seen {
			notifyCLI(ctx, a.db, user)
			time.AfterFunc(6*time.Minute, func() { a.completedLogins.Delete(s.ID) })
		}
	}
	jsonOut(w, 200, s)
}
func readCLIInput(w http.ResponseWriter, r *http.Request, out any) {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16384))
	d.DisallowUnknownFields()
	require(d.Decode(out) == nil && d.Decode(new(any)) == io.EOF, 400, "invalid request")
}
