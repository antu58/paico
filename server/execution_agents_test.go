package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func workerGoogleFixture() cliCatalog {
	g := protocol.AgentProbeStatus{Engine: "agy", Found: true, Available: true, Runnable: true, Models: []protocol.AgentModelCapability{{ID: "fixture/withdrawn", SupportedThinkingLevels: []string{"high", "low"}}, {ID: "fixed"}}}
	return cliCatalog{Google: &cliEngine{g, true}, Binding: "verified"}
}

const execView = directoryRoot + "?view=execution"
const preferencesPath = "/api/v1/cloud/preferences"

type executionFixture struct {
	*app
	user     actor
	bot, key string
	offline  atomic.Bool
}

func newExecutionFixture(t *testing.T) *executionFixture {
	t.Helper()
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("a", 64))
	f := &executionFixture{app: platformTestApp(t)}
	f.user, f.bot = reauditOwner(t, f.app)
	f.loadCloudPolicy(t.Context())
	exec(t.Context(), f.db, `UPDATE users SET cloud_preferences='{"google_binding":"verified"}' WHERE id=$1`, providerPool)
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if f.offline.Load() {
			w.WriteHeader(503)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/models") {
			jsonOut(w, 200, map[string]any{"models": []modelOption{{ID: "key-model", Thinking: []string{"off", "high"}}, {ID: "key-fixed"}}})
			return
		}
		jsonOut(w, 200, workerGoogleFixture())
	}))
	t.Cleanup(rt.Close)
	f.runtimeURL = rt.URL
	f.key = f.add(t)
	callPlatform(t, f.app, "PATCH", providerRoot+"/defaults", "", `{"exec":{"account_id":"oauth_google","model":"fixture/withdrawn","thinking":"high"}}`, true, 204)
	return f
}

func (f *executionFixture) add(t *testing.T) string {
	return platformObject(t, callPlatform(t, f.app, "POST", providerRoot, "", `{"name":"owner@example.invalid","provider":"google","model":"key-model","api_key":"fixture-private"}`, true, 201))["id"].(string)
}

func (f *executionFixture) patch(t *testing.T, id, fields string, status int) *httptest.ResponseRecorder {
	t.Helper()
	return callPlatform(t, f.app, "PATCH", preferencesPath, "updateCloudPreferences", `{"agent":{"account_id":"`+id+`",`+fields+`}}`, false, status)
}

func (f *executionFixture) view(t *testing.T, subject, primary string, off bool) map[string]executionAgent {
	t.Helper()
	w := callPlatformAs(t, f.app, subject, "GET", execView, "listUserCloudAgents", "", false, 200)
	for _, bad := range []string{"example.invalid", "binding", "fixture-private", "base_url", "quota", "engine", "provider\""} {
		if strings.Contains(w.Body.String(), bad) {
			t.Fatal("unsafe field", bad)
		}
	}
	var v struct {
		Agents []executionAgent
		Off    bool `json:"all_disabled"`
	}
	must(json.Unmarshal(w.Body.Bytes(), &v))
	rows := map[string]executionAgent{}
	for _, r := range v.Agents {
		if r.Default != (r.ID == primary) || r.Default && !r.Enabled || off && r.Enabled || rows[r.ID].ID != "" {
			t.Fatal(v)
		}
		rows[r.ID] = r
	}
	if primary != "" && !rows[primary].Default || v.Off != off {
		t.Fatal(v)
	}
	return rows
}

func TestExecutionAgentPreferences(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := t.Context()
	owner, key := f.user.Subject, f.key
	other := f.initUser(ctx, "other")
	count := func(user string) int {
		var n int
		must(f.db.QueryRow(`SELECT count(*) FROM event_outbox WHERE user_id=$1 AND type='node.updated' AND resource_id='cloud'`, user).Scan(&n))
		return n
	}
	callPlatform(t, f.app, "GET", execView, "wrong", "", false, 401)
	callPlatform(t, f.app, "GET", execView+"&user_id="+other, "listUserCloudAgents", "", false, 400)
	callPlatform(t, f.app, "PATCH", preferencesPath, "updateCloudPreferences", `{"agent":{"account_id":"oauth_google","enabled":false},"user_id":"`+other+`"}`, false, 400)
	rows := f.view(t, owner, googleID, false)
	if len(rows) != 2 || !rows[key].Enabled || rows[key].Kind != "api_key" || rows[googleID].Kind != "oauth_google" || rows[key].Thinking != (thinkingResolution{"auto", "off"}) || rows[googleID].Thinking != (thinkingResolution{"explicit", "high"}) {
		t.Fatal(rows)
	}
	before, others := count(f.user.UserID), count(other)
	for _, bad := range []string{`"model":"key-model"`, `"model":"key-model","thinking":null`, `"model":"key-model","thinking":"low"`, `"model":"key-fixed","thinking":""`, `"model":"key-fixed","thinking":"off"`, `"model":"fixed"`, `"enabled":null`, `"enabled":true,"is_default":true`, `"is_default":false`, `"enabled":false,"user_id":"other"`} {
		f.patch(t, key, bad, 400)
	}
	f.patch(t, googleID, `"enabled":false`, 409)
	f.patch(t, googleID, `"enabled":false,"next_default_id":"oauth_google"`, 409)
	f.patch(t, googleID, `"enabled":false,"confirm_disable_all":true`, 409)
	if count(f.user.UserID) != before {
		t.Fatal("failed edits published")
	}
	f.patch(t, key, `"model":"key-model","thinking":"high"`, 204)
	if count(f.user.UserID) != before+1 || count(other) != others {
		t.Fatal("wrong SSE scope")
	}
	f.patch(t, key, `"enabled":false`, 204)
	f.patch(t, key, `"is_default":true`, 409)
	f.patch(t, googleID, `"enabled":false,"next_default_id":"`+key+`"`, 409)
	f.patch(t, key, `"enabled":true`, 204)
	f.view(t, owner, googleID, false)
	f.patch(t, googleID, `"enabled":false,"next_default_id":"`+key+`"`, 204)
	if rows = f.view(t, owner, key, false); rows[googleID].Enabled || rows[key].Thinking.Value != "high" {
		t.Fatal(rows)
	}
	f.patch(t, key, `"enabled":false`, 409)
	f.patch(t, key, `"enabled":false,"confirm_disable_all":true`, 204)
	f.view(t, owner, "", true)
	legacy := func(body string, code int) {
		callPlatform(t, f.app, "PATCH", preferencesPath, "updateCloudPreferences", body, false, code)
	}
	legacy(`{"exec":null}`, 204)
	legacy(`{"exec":{"account_id":"oauth_google","model":"fixed"}}`, 409)
	if p, ok := f.cloudPreference(ctx, f.db, f.user.UserID); ok || p.Exec != nil || p.execInherited {
		t.Fatal("inherited while all off")
	}
	f.view(t, "other", googleID, false)
	third := f.add(t)
	f.view(t, owner, "", true)
	f.patch(t, key, `"enabled":true`, 204)
	if rows = f.view(t, owner, key, false); rows[third].Enabled || rows[googleID].Enabled || rows[key].Thinking.Value != "high" {
		t.Fatal(rows)
	}
	f.patch(t, googleID, `"enabled":true`, 204)
	legacy(`{"exec":{"account_id":"oauth_google","model":"fixed"}}`, 204)
	if rows = f.view(t, owner, googleID, false); rows[googleID].Thinking.State != "unsupported" || rows[key].Thinking.Value != "high" {
		t.Fatal(rows)
	}
	legacy(`{"exec":null}`, 204)
	if rows = f.view(t, owner, googleID, false); rows[googleID].Model != "fixture/withdrawn" {
		t.Fatal(rows)
	}
	f.patch(t, key, `"is_default":true`, 204)
	callPlatform(t, f.app, "PATCH", providerRoot+"/"+key, "", `{"enabled":false}`, true, 204)
	if rows = f.view(t, owner, googleID, false); len(rows) != 2 || rows[key].ID != "" {
		t.Fatal(rows)
	}
	f.patch(t, key, `"is_default":true`, 409)
	f.patch(t, googleID, `"enabled":false,"confirm_disable_all":true`, 204)
	callPlatform(t, f.app, "PATCH", providerRoot+"/"+third, "", `{"api_key":"replacement-fixture"}`, true, 204)
	if exists(ctx, f.db, `SELECT FROM users WHERE id=$1 AND cloud_preferences#>'{shared,exec_agents}' ? $2`, f.user.UserID, third) {
		t.Fatal("rebind left stale preference")
	}
	f.view(t, owner, "", true)
}

func TestExecutionAgentRouting(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := t.Context()
	connect, closeNode := reauditSocket(t, f.app, f.user, "claude")
	ws := connect("cloud")
	defer closeNode(ws, "cloud")
	f.nodesMu.Lock()
	f.nodes[nodeKey(f.user.UserID, "cloud")].piWorkerSupported = true
	f.nodesMu.Unlock()
	desk := connect("desk")
	defer closeNode(desk, "desk")
	callPlatform(t, f.app, "PATCH", "/api/v1/bots/"+f.bot, "update_bots", `{"chat":{"account_id":"oauth_google","model":"fixed"}}`, false, 200)
	work := func(account string, status int) *protocol.Job {
		t.Helper()
		body := map[string]string{"node_id": "cloud", "task": "fixture", "model": "ignored"}
		if account != "" {
			body["account_id"] = account
		}
		w := callPlatform(t, f.app, "POST", "/api/v1/bots/"+f.bot+"/workers", "dispatchWorker", string(mustJSON(body)), false, status)
		if status == 202 {
			return readSharedDispatch(t, ws).Job
		}
		if platformObject(t, w)["code"] != "CLOUD_AGENT_SETUP_REQUIRED" {
			t.Fatal(w.Body.String())
		}
		return nil
	}
	first := work("", 202)
	if first.Engine != "agy" || first.Thinking != "high" {
		t.Fatal("wrong default")
	}
	session := id()
	exec(ctx, f.db, "INSERT INTO bot_sessions(id,user_id,bot_id,status) VALUES($1,$2,$3,'idle')", session, f.user.UserID, f.bot)
	exec(ctx, f.db, "UPDATE workers SET session_id=$2 WHERE id=$1", first.ID, session)
	qid := reauditAsk(t, f.app, f.user, "cloud", first.ID)
	f.patch(t, f.key, `"model":"key-model","thinking":"off"`, 204)
	j := work(f.key, 202)
	if j.Engine != "pi" || j.Model != "key-model" || j.Thinking != "off" {
		t.Fatal("wrong explicit source")
	}
	f.patch(t, f.key, `"model":"key-fixed"`, 204)
	pre := f.prepareExecution(ctx, f.user.UserID, "cloud", f.key)
	f.patch(t, f.key, `"enabled":false`, 204)
	if _, ok := f.plannedExecution(ctx, f.db, f.user.UserID, pre); ok {
		t.Fatal("stale preflight accepted")
	}
	work(f.key, 409)
	work("oauth_anthropic", 409)
	f.patch(t, googleID, `"enabled":false,"confirm_disable_all":true`, 204)
	work("", 409)
	work(googleID, 409)
	reauditDecide(t, f.app, session, first.ID, qid, "retry", 200)
	if resume := reauditReadCommand(t, ws, protocol.WorkerResume); resume.Job.Model != first.Model || resume.Job.Thinking != first.Thinking {
		t.Fatal("resume changed the selected Google model")
	}
	if !exists(ctx, f.db, `SELECT FROM bots WHERE id=$1 AND chat_engine='oauth_google' AND chat_model='fixed'`, f.bot) {
		t.Fatal("changed bot chat")
	}
	if !exists(ctx, f.db, `SELECT FROM workers WHERE id=$1 AND status='queued' AND model='key-model'`, j.ID) {
		t.Fatal("rewrote in-flight job")
	}
	req := httptest.NewRequest("POST", "/internal/cloud-node/workers/"+j.ID+"/admit", strings.NewReader(string(mustJSON(map[string]string{"auth_kind": j.AuthKind, "model": j.Model, "thinking": j.Thinking}))))
	req.Header.Set("Authorization", "Bearer "+tenantNodeToken(strings.Repeat("n", 32), f.user.UserID))
	w := httptest.NewRecorder()
	f.handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal("in-flight job lost binding", w.Code)
	}
	if r := f.resolveExecution(ctx, f.db, f.user, f.bot, "", "desk"); r.Status != "ready" || r.Engine != "claude" {
		t.Fatal(r)
	}
	f.patch(t, f.key, `"enabled":true`, 204)
	if j = work("", 202); j.Engine != "pi" || j.Model != "key-fixed" || j.Thinking != "" {
		t.Fatal("lost per-source model")
	}
	f.offline.Store(true)
	work("", 409)
	work(f.key, 409)
	f.patch(t, f.key, `"model":"key-fixed"`, 503)
}

func TestExecutionAgentDefaultRecovery(t *testing.T) {
	f := newExecutionFixture(t)
	ctx := t.Context()
	owner := f.user.Subject
	// Old clients must not be able to restore an explicitly disabled source.
	callPlatform(t, f.app, "PATCH", preferencesPath, "updateCloudPreferences", `{"exec":{"account_id":"`+f.key+`","model":"key-model","thinking":"high"}}`, false, 204)
	f.view(t, owner, f.key, false)
	f.patch(t, googleID, `"enabled":false`, 204)
	callPlatform(t, f.app, "PATCH", preferencesPath, "updateCloudPreferences", `{"exec":null}`, false, 204)
	if rows := f.view(t, owner, f.key, false); rows[f.key].Thinking.Value != "high" {
		t.Fatal(rows)
	}
	f.patch(t, googleID, `"enabled":true`, 204)
	f.view(t, owner, f.key, false)
	f.patch(t, googleID, `"model":"fixed"`, 204)
	// Remove both defaults. The surviving row and legacy projection agree.
	callPlatform(t, f.app, "PATCH", providerRoot+"/defaults", "", `{"exec":null}`, true, 204)
	r, _ := loadAccount(ctx, f.db, providerPool, f.key, false)
	callPlatform(t, f.app, "DELETE", providerRoot+"/"+f.key+"?confirm="+r.revision(), "", "", true, 204)
	if rows := f.view(t, owner, googleID, false); len(rows) != 1 || rows[googleID].Model != "fixed" {
		t.Fatal(rows)
	}
	var legacy struct{ Exec *chatChoice }
	must(json.Unmarshal(callPlatform(t, f.app, "GET", directoryRoot, "listUserCloudAgents", "", false, 200).Body.Bytes(), &legacy))
	if legacy.Exec == nil || legacy.Exec.ID != googleID || legacy.Exec.Model != "fixed" {
		t.Fatal("dead legacy default")
	}
	f.patch(t, googleID, `"enabled":false,"confirm_disable_all":true`, 204)
	f.patch(t, googleID, `"model":"fixture/withdrawn","thinking":"low"`, 204)
	f.view(t, owner, "", true)
	f.patch(t, googleID, `"enabled":true`, 204)
	if rows := f.view(t, owner, googleID, false); rows[googleID].Thinking.Value != "low" {
		t.Fatal(rows)
	}
}

func TestExecutionAgentReenablePlatformDefault(t *testing.T) {
	f := newExecutionFixture(t)
	callPlatform(t, f.app, "PATCH", providerRoot+"/defaults", "", `{"exec":{"account_id":"`+f.key+`","model":"key-fixed"}}`, true, 204)
	// The unconfigured Google row has unknown omitted thinking. No guess.
	f.patch(t, f.key, `"enabled":false,"next_default_id":"oauth_google"`, 409)
	f.patch(t, googleID, `"model":"fixed"`, 204)
	f.patch(t, f.key, `"enabled":false,"next_default_id":"oauth_google"`, 204)
	callPlatform(t, f.app, "PATCH", preferencesPath, "updateCloudPreferences", `{"exec":null}`, false, 204)
	f.view(t, f.user.Subject, googleID, false)
	f.patch(t, f.key, `"enabled":true`, 204)
	f.view(t, f.user.Subject, googleID, false)
}

func TestExecutionAgentReconnect(t *testing.T) {
	f := newExecutionFixture(t)
	checkCloudReconnect(t, f.app, f.user.UserID, func() {
		f.patch(t, f.key, `"enabled":false`, 204)
	}, func() {
		if f.view(t, f.user.Subject, googleID, false)[f.key].Enabled {
			t.Fatal("disabled agent still enabled after node.updated")
		}
		f.patch(t, googleID, `"enabled":false,"confirm_disable_all":true`, 204)
	})
	f.view(t, f.user.Subject, "", true)
}

func TestExecutionAgentConcurrentSwitch(t *testing.T) {
	f := newExecutionFixture(t)
	other := f.add(t)
	// Independent Core instances share PostgreSQL but no process-local mutex.
	second := &executionFixture{app: &app{db: f.db, root: f.root, issuer: f.issuer, gatewayIP: f.gatewayIP, runtimeSecret: f.runtimeSecret, runtimeURL: f.runtimeURL, avatars: f.avatars}}
	var wg sync.WaitGroup
	for _, id := range []string{f.key, other} {
		wg.Go(func() { f.patch(t, id, `"model":"key-model","thinking":"high"`, 204) })
		wg.Go(func() { second.patch(t, id, `"is_default":true`, 204) })
	}
	wg.Wait()
	p := readCLI(t.Context(), f.db, f.user.UserID)
	if p.Exec == nil || executionID(p.Exec) == googleID {
		t.Fatal("missing winner")
	}
	rows := f.view(t, f.user.Subject, executionID(p.Exec), false)
	for _, id := range []string{f.key, other} {
		if rows[id].Thinking.Value != "high" {
			t.Fatal("lost update", rows)
		}
	}
	f.patch(t, googleID, `"is_default":true`, 204)
	for _, id := range []string{f.key, other} {
		wg.Go(func() { f.patch(t, id, `"enabled":false`, 204) })
	}
	wg.Wait()
	f.patch(t, googleID, `"enabled":false,"confirm_disable_all":true`, 204)
	wg.Go(func() { f.patch(t, f.key, `"enabled":true`, 204) })
	wg.Go(func() { second.patch(t, other, `"enabled":true`, 204) })
	wg.Wait()
	p = readCLI(t.Context(), f.db, f.user.UserID)
	rows = f.view(t, f.user.Subject, executionID(p.Exec), false)
	if !rows[f.key].Enabled || !rows[other].Enabled || rows[googleID].Enabled || p.Exec == nil {
		t.Fatal(rows)
	}
}
