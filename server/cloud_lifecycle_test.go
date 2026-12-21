package main

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/secrets"
)

func TestGoogleWorkerPublicationFence(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	first, second := id(), id()
	var current atomic.Value
	current.Store(first)
	var removed atomic.Int32
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "DELETE" {
			var in map[string]string
			must(json.NewDecoder(r.Body).Decode(&in))
			if in["binding"] != current.Load() {
				t.Error("wrong generation")
			}
			// A login callback holding the Runtime home lock must be able
			// to acquire userLock while the delete RPC is outstanding.
			if !exists(ctx, a.db, "SELECT WHERE pg_try_advisory_xact_lock(hashtextextended($1,1))", user) {
				t.Error("delete held user lock across RPC")
			}
			if removed.Add(1) == 1 {
				w.WriteHeader(503)
				return
			}
		}
		jsonOut(w, 200, cliCatalog{Binding: current.Load().(string), Google: &cliEngine{protocol.AgentProbeStatus{Engine: "agy", Found: true, Available: true, Runnable: true}, true}})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	var bot, session string
	must(a.db.QueryRow("SELECT bot_id,id FROM bot_sessions WHERE user_id=$1", user).Scan(&bot, &session))
	d := &platformChatDefaults{Engine: "agy", Model: "same-model"}
	p := cliPreferences{ExecBinding: digest(first), Chat: d, Exec: d}
	exec(ctx, a.db, "UPDATE users SET cloud_preferences=jsonb_build_object('shared',$2::jsonb) WHERE id=$1", user, string(mustJSON(p)))
	exec(ctx, a.db, `UPDATE users SET cloud_preferences=jsonb_build_object('google_binding',$2::text) WHERE id=$1`, providerPool, first)
	login := func() string {
		return a.issueModelLease(&modelLease{User: providerPool, Account: googleID, Binding: readCLI(ctx, a.db, user).GoogleBinding, Login: true})
	}
	publish := func(ticket, op, binding string, code int) bool {
		t.Helper()
		r := httptest.NewRequest("POST", "/internal/v1/cloud-model/"+op, nil)
		r.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
		r.Header.Set("X-Model-Lease", ticket)
		r.Header.Set("X-Google-Binding", binding)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("%s: %d", op, w.Code)
		}
		if op != "status" || code != 200 {
			return false
		}
		var state struct{ Committed *bool }
		must(json.Unmarshal(w.Body.Bytes(), &state))
		if state.Committed == nil {
			t.Fatal("no publication verdict")
		}
		return *state.Committed
	}
	remove := func(expected string, code int) {
		t.Helper()
		path := providerRoot + "/" + googleID
		if expected != "" {
			path += "?confirm=" + cloudRevision(providerPool, googleID, expected, 0)
		}
		callPlatform(t, a, "DELETE", path, "deleteUserCloudAgent", "", true, code)
	}
	remove("", 409)
	worker := id()
	exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,session_id,status,auth_kind,model) VALUES($1,$2,$3,'cloud','agy','fixture',$4,'queued','cli_login','same-model')`, user, worker, bot, session)
	{
		failed := login()
		publish(failed, "stage", second, 200)
		for range 2 {
			if publish(failed, "status", second, 200) {
				t.Fatal("rejected login reported committed")
			}
		}
		publish(failed, "login", second, 409)
		publish(failed, "rollback", second, 200)
		if p, ok := a.cloudPreference(ctx, a.db, user); !ok || p.GooglePending != "" || p.GoogleBinding != first {
			t.Fatal("rollback left a fence or lost previous login")
		}
	}
	stale := login()
	oldPending := id()
	publish(stale, "stage", oldPending, 200)
	publish(login(), "stage", second, 409)
	publish(stale, "rollback", oldPending, 200)
	lease := login()
	publish(lease, "stage", second, 200)
	publish(stale, "rollback", oldPending, 409)
	publish(stale, "rollback", second, 409)
	if _, ok := a.cloudPreference(ctx, a.db, user); ok {
		t.Fatal("dispatch during rename")
	}
	publish(lease, "login", second, 200)
	for range 2 {
		if !publish(lease, "status", second, 200) {
			t.Fatal("lost committed publication")
		}
	}
	publish(lease, "rollback", second, 409)
	if !exists(ctx, a.db, "SELECT FROM workers WHERE id=$1 AND status='canceled'", worker) {
		t.Fatal("provider rebind left a job running")
	}
	current.Store(second)
	remove(first, 409)
	if removed.Load() != 0 {
		t.Fatal("stale confirmation deleted new generation")
	}
	remove(second, 503)
	if readCLI(ctx, a.db, user).googleAvailable() {
		t.Fatal("cleanup failure released fence")
	}
	remove(second, 204)
	if exists(ctx, a.db, "SELECT FROM users WHERE id=$1 AND cloud_preferences->'shared' ? 'exec_selection'", user) {
		t.Fatal("selection hidden, not cleared")
	}
	lease = login()
	publish(lease, "stage", first, 200)
	publish(lease, "login", first, 200)
	current.Store(first)
	if _, ok := a.cloudPreference(ctx, a.db, user); ok {
		t.Fatal("old exec revived")
	}
	exec(ctx, a.db, `UPDATE users SET cloud_preferences=cloud_preferences||'{"shared":{"exec_selection":{"engine":"codex","model":"independent"}}}'::jsonb WHERE id=$1`, user)
	remove(first, 204)
	if d := readCLI(ctx, a.db, user).Exec; d == nil || d.Engine != "codex" || d.Model != "independent" {
		t.Fatal("unrelated execution changed")
	}
}

func TestWorkspaceCLIAccountAvailability(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"google_binding":"verified"}' WHERE id=$1`, providerPool)
	user := a.initUser(ctx, "platform-owner")
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("a", 64))
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", user).Scan(&bot))
	key := "key_" + id()
	for _, idKey := range []string{key, "oauth_anthropic"} {
		r := accountRecord{CloudModel: secrets.CloudModel{Owner: providerPool, ID: idKey, Provider: "anthropic", Binding: id()}, Enabled: false, Model: "current"}
		if idKey == key {
			r.Provider = "openai-completions"
			r.Enabled = true
			r.URL = "https://1.1.1.1"
		}
		tx(ctx, a.db, func(t *sql.Tx) { r.save(ctx, t, []byte("synthetic")) })
	}
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { jsonOut(w, 200, cliCatalog{}) }))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	read := func() (out cloudSetup) {
		tx(ctx, a.db, func(t *sql.Tx) { out = a.workspaceCloudSetup(ctx, t, user) })
		queueEventually(t, func() bool { c := &a.workspaceCLI; c.mu.Lock(); defer c.mu.Unlock(); return !c.users[user].inFlight })
		return
	}
	for _, tc := range []struct {
		account, model string
		required       bool
	}{{key, "current", false}, {key, "removed", true}, {"oauth_anthropic", "model", true}, {googleID, "model", true}} {
		p := cliPreferences{Chat: &platformChatDefaults{Engine: tc.account, Model: tc.model}}
		exec(ctx, a.db, "UPDATE users SET cloud_preferences=jsonb_build_object('shared',$2::jsonb) WHERE id=$1", user, string(mustJSON(p)))
		a.workspaceCLI.invalidate(user)
		if setup := read(); tc.account == googleID && setup.Required {
			t.Error("unknown login treated as lost")
		}
		setup := read()
		target, err := a.resolveBackgroundChatTarget(ctx, a.db, user, bot, "")
		if setup.Required != tc.required || (err != nil) != tc.required || target.Engine != tc.account {
			t.Fatal("workspace and admission disagree", tc.account, tc.model)
		}
	}
}
