package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
	"time"
)

func TestCloudModelAccounts(t *testing.T) {
	ctx := t.Context()
	a := platformTestApp(t)
	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	var bot, session string
	must(a.db.QueryRow("SELECT bot_id,id FROM bot_sessions WHERE user_id=$1", user).Scan(&bot, &session))
	const synthetic = "fixture-canary-592"
	tickets := make(chan string, 2)
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/chat" {
			var body map[string]any
			must(json.NewDecoder(r.Body).Decode(&body))
			ticket := r.Header.Get("X-Model-Lease")
			if len(ticket) != 64 || body["engine"] != "pi" || body["auth_kind"] != "cli_login" || body["model"] != "example" || bytes.Contains(mustJSON(body), []byte(ticket)) || bytes.Contains(mustJSON(body), []byte(synthetic)) {
				t.Error("invalid model dispatch")
			}
			req := httptest.NewRequest("POST", "/internal/v1/cloud-model/material", nil)
			req.Header.Set("Authorization", r.Header.Get("Authorization"))
			req.Header.Set("X-Model-Lease", ticket)
			rec := httptest.NewRecorder()
			a.handler().ServeHTTP(rec, req)
			var material struct{ Sealed []byte }
			must(json.Unmarshal(rec.Body.Bytes(), &material))
			b, err := a.modelPacket(ticket, "material").Open(nil, nil, material.Sealed, nil)
			if err != nil || string(b) != synthetic {
				t.Error("wrong single-turn credential")
			}
			clear(b)
			tickets <- ticket
			reply := map[string]any{"text": "fixture answer", "external_session_id": "pi-native"}
			if sync, ok := body["memory_sync"].(map[string]any); ok {
				reply["memory_ack"] = sync["current"]
			}
			jsonOut(w, 200, reply)
			return
		}
		var v map[string]string
		must(json.NewDecoder(r.Body).Decode(&v))
		if v["user_id"] != user || bytes.Contains(mustJSON(v), []byte(synthetic)) {
			t.Error("credential or owner mismatch")
		}
		jsonOut(w, 200, map[string]any{"models": []modelOption{{ID: "example", Thinking: []string{"high"}}}})
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	call := func(method, path, op, body string, status int) map[string]any {
		t.Helper()
		w := callPlatform(t, a, method, "/api/v1"+path, op, body, false, status)
		if strings.Contains(w.Body.String(), synthetic) || strings.Contains(w.Body.String(), "ciphertext") {
			t.Fatal("credential exposed")
		}
		if status == 204 {
			return nil
		}
		return platformObject(t, w)
	}
	const root = "/cloud/agents"
	list := func() []any { return call("GET", root, "listUserCloudAgents", "", 200)["accounts"].([]any) }
	if len(list()) != 7 {
		t.Fatal("wrong slot count")
	}
	create := func(status int) string {
		d := call("POST", root, "createCloudAccount", `{"provider":"openai","model":"example","name":"A","api_key":"`+synthetic+`"}`, status)
		if status != 201 {
			return ""
		}
		return d["id"].(string)
	}
	t.Setenv("PAICO_SECRET_MASTER_KEY", "")
	create(503)
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("a", 64))
	one, two := create(201), create(201)
	if one == two || len(list()) != 9 || exists(ctx, a.db, "SELECT FROM user_secrets") {
		t.Fatal("model/vault isolation")
	}
	call("GET", root+"?account_id="+one, "listUserCloudAgents", "", 200)
	for _, bad := range []string{`{"api_key":""}`, `{"provider":"google"}`, `{"provider":"anthropic","api_key":"` + synthetic + `"}`, `{"name":"` + synthetic + `"}`, `{"enabled":null}`, `{"provider":"openai-completions","api_key":"fixture-new"}`, `{"provider":"anthropic-messages","base_url":"","api_key":"fixture-new"}`} {
		call("PATCH", root+"/"+one, "updateCloudAccount", bad, 400)
	}
	call("PATCH", root+"/"+one, "updateCloudAccount", `{"name":"B"}`, 204)
	call("POST", root+"/"+one+"/test", "testCloudAccount", "", 204)
	call("POST", root+"/"+one+"/test", "testCloudAccount", "", 429)
	choice := func(k string) string { return `{"chat":{"account_id":"` + k + `","model":"example"}}` }
	call("PATCH", "/cloud/preferences", "updateCloudPreferences", choice(one), 204)
	if p, ok := a.cloudPreference(ctx, a.db, user); ok || p.Exec != nil || !p.configured() {
		t.Fatal("key became an execution target")
	}
	resolve := func(want string) cloudChatTarget {
		t.Helper()
		var target cloudChatTarget
		tx(ctx, a.db, func(tx *sql.Tx) {
			var err error
			target, err = a.resolveCloudChatTarget(ctx, tx, user, session)
			if err != nil || target.Engine != want {
				t.Fatal("wrong account", err)
			}
		})
		return target
	}
	resolve(one)
	f := foregroundTestAPI{t: t, a: a, p: actor{UserID: user, Subject: "platform-owner", Expires: time.Now().Add(time.Hour)}, bot: bot, session: session}
	f.send("Key without Worker", "queue", nil, 200)
	job := a.foregroundDispatcher().claim(ctx)
	if job == nil {
		t.Fatal("not admitted")
	}
	a.runForegroundJob(ctx, nil, job)
	if len(tickets) != 1 {
		t.Fatal("unexpected number of paid requests")
	}
	ticket := <-tickets
	if _, alive := a.modelLeases.Load(ticket); alive || !exists(ctx, a.db, `SELECT FROM bot_sessions WHERE id=$1 AND external_session_id='pi-native'`, session) {
		t.Fatal("credential lease or native reference lifecycle")
	}
	for _, marker := range []string{synthetic, ticket} {
		if exists(ctx, a.db, `SELECT FROM session_messages m WHERE strpos(to_jsonb(m)::text,$1)>0 UNION ALL SELECT FROM event_outbox e WHERE strpos(to_jsonb(e)::text,$1)>0 UNION ALL SELECT FROM workers w WHERE strpos(to_jsonb(w)::text,$1)>0 UNION ALL SELECT FROM users WHERE strpos(cloud_preferences::text,$1)>0`, marker) {
			t.Fatal("model material in persistent business data")
		}
	}
	call("PATCH", "/bots/"+bot, "update_bots", choice(two), 200)
	resolve(two)
	path := "/sessions/" + session + "/state"
	call("PATCH", path, "updateChatSession", choice(one), 200)
	before := resolve(one)
	call("PATCH", root+"/"+one, "updateCloudAccount", `{"api_key":"fixture-rotation"}`, 204)
	if resolve(one).Generation <= before.Generation {
		t.Fatal("key rotation reused history")
	}
	call("PATCH", path, "updateChatSession", `{"chat":null}`, 200)
	resolve(two)
	call("PATCH", "/bots/"+bot, "update_bots", `{"chat":null}`, 200)
	resolve(one)
	call("DELETE", root+"/"+one, "deleteUserCloudAgent", "", 409)
	revision := func() string {
		for _, item := range list() {
			m := item.(map[string]any)
			if m["id"] == one {
				return m["revision"].(string)
			}
		}
		t.Fatal("missing account")
		return ""
	}
	oldRevision := revision()
	call("PATCH", root+"/"+one, "updateCloudAccount", `{"api_key":"fixture-replacement"}`, 204)
	for _, stale := range []string{"true", oldRevision} {
		call("DELETE", root+"/"+one+"?confirm="+stale, "deleteUserCloudAgent", "", 409)
	}
	call("DELETE", root+"/"+one+"?confirm="+revision(), "deleteUserCloudAgent", "", 204)
	if _, err := a.resolveBackgroundChatTarget(ctx, a.db, user, bot, session); err == nil {
		t.Fatal("implicit fallback")
	}
}
func TestCloudLegacyGoogleBinding(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	var session string
	must(a.db.QueryRow("SELECT id FROM bot_sessions WHERE user_id=$1", user).Scan(&session))
	exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"onboarding_completed":true,"chat_selection":{"engine":"agy","model":"old"},"exec_selection":{"engine":"codex","model":"worker"}}' WHERE id=$1`, user)
	exec(ctx, a.db, `UPDATE bot_sessions SET chat_engine='agy',chat_model='old',engine_generation=4,external_session_id='prior',memory_seen_seq=5 WHERE id=$1`, session)
	resolve := func() (target cloudChatTarget) {
		tx(ctx, a.db, func(t *sql.Tx) {
			var err error
			target, err = a.resolveCloudChatTarget(ctx, t, user, session)
			must(err)
		})
		return
	}
	old := resolve()
	if old.Engine != googleID || old.Generation != 4 || old.ExternalSessionID != "prior" || old.HandoffPending {
		t.Fatal("legacy Google session lost")
	}
	lease := a.issueModelLease(&modelLease{User: user, Account: googleID, Login: true})
	req := httptest.NewRequest("POST", "/internal/v1/cloud-model/stage", nil)
	req.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
	req.Header.Set("X-Model-Lease", lease)
	req.Header.Set("X-Google-Binding", id())
	w := httptest.NewRecorder()
	a.handler().ServeHTTP(w, req)
	if w.Code != 200 {
		t.Fatal("stage failed", w.Code)
	}
	req.URL.Path = "/internal/v1/cloud-model/login"
	w = httptest.NewRecorder()
	a.handler().ServeHTTP(w, req)
	next := resolve()
	if w.Code != 200 || next.Generation != 5 || next.ExternalSessionID != "" || !next.HandoffPending || next.Binding == old.Binding {
		t.Fatalf("re-login failed %d", w.Code)
	}
	if !exists(ctx, a.db, `SELECT FROM users WHERE id=$1 AND cloud_preferences#>>'{exec_selection,engine}'='codex' AND cloud_preferences#>>'{chat_selection,engine}'='agy'`, user) {
		t.Fatal("destructive preference migration")
	}
}

func TestCloudLeaseRotation(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	second := a.initUser(ctx, "owner-two")
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("f", 64))
	const key = "oauth_anthropic"
	seal := func(ticket, op string) []byte {
		return mustJSON(a.modelPacket(ticket, op).Seal(nil, nil, []byte(`{"type":"oauth","access":"synthetic-canary"}`), nil))
	}
	sendPacket := func(ticket, op string, payload []byte) *httptest.ResponseRecorder {
		req := httptest.NewRequest("POST", "/internal/v1/cloud-model/"+op, bytes.NewReader(payload))
		req.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
		req.Header.Set("X-Model-Lease", ticket)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		return w
	}
	send := func(ticket, op string) *httptest.ResponseRecorder {
		var payload []byte
		if op == "refresh" || op == "login" {
			payload = seal(ticket, op)
		}
		return sendPacket(ticket, op, payload)
	}
	exchange := func(ticket, op string, code int) []byte {
		t.Helper()
		w := send(ticket, op)
		if w.Code != code || strings.Contains(w.Body.String(), "synthetic-canary") {
			t.Fatalf("%s %d", op, w.Code)
		}
		return w.Body.Bytes()
	}
	login := a.issueModelLease(&modelLease{User: user, Account: key, Login: true})
	exchange(login, "login", 200)
	exchange(login, "login", 403)
	rec, ok := loadAccount(ctx, a.db, user, key, false)
	if !ok {
		t.Fatal("not committed")
	}
	lease := func(owner string) string {
		return a.issueModelLease(&modelLease{User: owner, Account: key, Binding: rec.Binding})
	}
	exchange(lease(second), "material", 409)
	first, secondTurn := lease(user), lease(user)
	var packet struct {
		Sealed    []byte
		Writeback string
	}
	must(json.Unmarshal(exchange(first, "material", 200), &packet))
	plain, err := a.modelPacket(first, "material").Open(nil, nil, packet.Sealed, nil)
	if err != nil || !bytes.Contains(plain, []byte("synthetic-canary")) {
		t.Fatal("bad material")
	}
	clear(plain)
	exchange(first, "material", 409)
	save := func(ticket string) string {
		var v struct{ Writeback string }
		must(json.Unmarshal(exchange(ticket, "material", 200), &v))
		if len(v.Writeback) != 64 {
			t.Fatal("no writeback")
		}
		return v.Writeback
	}
	conflict := save(secondTurn)
	a.modelLeases.Delete(first) // request lifetime ended
	exchange(first, "material", 403)
	exchange(packet.Writeback, "material", 403)
	codes := make(chan int, 2)
	for _, ticket := range []string{packet.Writeback, conflict} {
		go func() { codes <- send(ticket, "refresh").Code }()
	}
	if x, y := <-codes, <-codes; !(x == 200 && y == 409 || y == 200 && x == 409) {
		t.Fatalf("CAS admitted %d and %d", x, y)
	}
	exchange(packet.Writeback, "refresh", 403)
	rotated, _ := loadAccount(ctx, a.db, user, key, false)
	if rotated.Binding != rec.Binding || rotated.Version != rec.Version+1 {
		t.Fatal("wrong refresh generation")
	}
	retry := save(lease(user))
	sealed := seal(retry, "refresh")
	resend := func() int { return sendPacket(retry, "refresh", sealed).Code }
	// Fail after sealing and UPDATE but before commit in this isolated schema.
	exec(ctx, a.db, `CREATE FUNCTION reject_writeback() RETURNS trigger LANGUAGE plpgsql AS $$
	BEGIN RAISE EXCEPTION 'synthetic rollback'; END $$;
	CREATE TRIGGER reject_writeback BEFORE INSERT ON event_outbox FOR EACH ROW EXECUTE FUNCTION reject_writeback()`)
	if resend() != 500 {
		t.Fatal("transaction did not fail")
	}
	exec(ctx, a.db, "DROP TRIGGER reject_writeback ON event_outbox")
	if r, _ := loadAccount(ctx, a.db, user, key, false); r.Version != rotated.Version {
		t.Fatal("rollback advanced version")
	}
	exchange(retry, "refresh", 403) // same plaintext resealed with a different nonce
	exchange(retry, "reauth", 403)
	exchange(retry, "material", 403)
	if resend() != 200 {
		t.Fatal("retry failed after rollback")
	}
	// Race two redeliveries of the lost acknowledgement with a different packet.
	changedPacket := mustJSON(a.modelPacket(retry, "refresh").Seal(nil, nil, []byte(`{"type":"oauth","access":"changed"}`), nil))
	for range 2 {
		go func() { codes <- resend() }()
	}
	if sendPacket(retry, "refresh", changedPacket).Code != 403 {
		t.Fatal("changed credential accepted on retry")
	}
	if x, y := <-codes, <-codes; x != 200 || y != 200 {
		t.Fatal("missing idempotent confirmation", x, y)
	}
	if r, _ := loadAccount(ctx, a.db, user, key, false); r.Version != rotated.Version+1 {
		t.Fatal("replay changed version")
	}
	exchange(retry, "refresh", 403)
	prior := save(lease(user))
	relogin := a.issueModelLease(&modelLease{User: user, Account: key, Login: true, Binding: rec.Binding})
	priorPacket := seal(prior, "refresh")
	go func() { codes <- sendPacket(prior, "refresh", priorPacket).Code }()
	exchange(relogin, "login", 200)
	if code := <-codes; code != 200 && code != 409 {
		t.Fatal("unexpected racing refresh", code)
	}
	if resend() != 409 || sendPacket(prior, "refresh", priorPacket).Code != 409 {
		t.Fatal("acknowledged superseded login")
	}
	rec, _ = loadAccount(ctx, a.db, user, key, false)
	if rec.Binding == rotated.Binding {
		t.Fatal("re-login was overwritten")
	}
	exchange(save(lease(user)), "reauth", 200)
	if r, _ := loadAccount(ctx, a.db, user, key, false); r.Enabled {
		t.Fatal("irreversible grant remained ready")
	}
	exchange(lease(user), "material", 409)
	exchange(a.issueModelLease(&modelLease{User: user, Account: key, Login: true, Binding: rec.Binding}), "login", 200)
	rec, _ = loadAccount(ctx, a.db, user, key, false)
	stale := save(lease(user))
	exec(ctx, a.db, "DELETE FROM cloud_model_accounts WHERE user_id=$1", user)
	exchange(stale, "refresh", 409)
	if exists(ctx, a.db, "SELECT FROM cloud_model_accounts") {
		t.Fatal("refresh resurrected logout")
	}
}

func TestCloudEgressBoundaries(t *testing.T) {
	for _, s := range []string{"http://127.0.0.1", "https://127.0.0.1", "https://[::ffff:127.0.0.1]", "https://user@1.1.1.1", "https://1.1.1.1:8080", "https://1.1.1.1/a/../x", "https://1.1.1.1/%2e%2e", "https://1.1.1.1/?key=test", "https://1.1.1.1/#bad"} {
		func() {
			defer func() {
				if _, ok := recover().(apiError); !ok {
					t.Error("accepted unsafe URL")
				}
			}()
			publicBase(t.Context(), s)
		}()
	}
	if publicBase(t.Context(), "https://1.1.1.1:443/v1/") != "https://1.1.1.1/v1" {
		t.Fatal("canonicalization")
	}

	for _, s := range []string{"127.0.0.1", "::1", "::ffff:10.0.0.1", "169.254.169.254", "100.100.100.200", "fc00::1", "64:ff9b::a9fe:a9fe", "168.63.129.16"} {
		if publicIP(netip.MustParseAddr(s)) {
			t.Error(s)
		}
	}
}
