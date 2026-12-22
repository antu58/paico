package main

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

func TestModelPickerLabels(t *testing.T) {
	a := &app{}
	key, other := "key_"+id(), "key_"+id()
	rows := []modelAccount{{ID: key, Name: "团队", Provider: "google"}, {ID: other, Name: "团队", Provider: "openai"}, {ID: googleID}, {ID: codexAccount}}
	first := a.publicSources(rows)
	if first[key].Kind != "api_key" || first[key].DisplayName == first[other].DisplayName || first[googleID].DisplayName != "Google" || first[codexAccount].DisplayName != "OpenAI" || first[codexAccount].Kind != "oauth_openai" {
		t.Fatal(first)
	}
	rows[1].Status = "unavailable"
	slices.Reverse(rows)
	if a.publicSources(rows)[key] != first[key] {
		t.Fatal("renumbered after partial failure")
	}
	for _, label := range []string{"", " ", "owner@example.invalid", "https://example.invalid", "host.invalid", "sk-abcdefghijk", "Bearer sample", "Token Private", "key_" + id(), id(), "账号 123", "内部编号", "50%", "x\nname", "abc\u202edef"} {
		s := a.publicSources([]modelAccount{{ID: key, Name: label}})[key]
		if s.Name != "自定义来源" || !strings.HasPrefix(s.DisplayName, "自定义来源 · ") {
			t.Errorf("unsafe label accepted: %q", label)
		}
	}
}

func TestModelPickerContract(t *testing.T) {
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("b", 64))
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	owner := a.initUser(ctx, "platform-owner")
	second := a.initUser(ctx, "other")
	var bot string
	must(a.db.QueryRow("SELECT id FROM bots WHERE user_id=$1", owner).Scan(&bot))
	var offline, changedModels atomic.Bool
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if offline.Load() {
			w.WriteHeader(503)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/models") {
			levels := []string{"off", "medium", "high"}
			if changedModels.Load() {
				levels = []string{"medium"}
			}
			jsonOut(w, 200, map[string]any{"models": []any{map[string]any{"id": "m", "thinking": levels, "auto_thinking": "medium"}, map[string]string{"id": "plain", "auto_thinking": "off"}}})
			return
		}
		jsonOut(w, 200, cliCatalog{})
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	admin := func(method, path, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		return callPlatform(t, a, method, providerRoot+path, "", body, true, status)
	}
	add := func(name string) string {
		return platformObject(t, admin("POST", "", `{"provider":"google","name":"`+name+`","model":"m","api_key":"fixture-only"}`, 201))["id"].(string)
	}
	one, two := add("Pool"), add("Pool")
	query := "?bot_id=" + bot
	for _, route := range [][2]string{{directoryRoot, "listUserCloudAgents"}, {"/api/v1/chat-resources", "listChatResources"}} {
		callPlatformAs(t, a, "other", "GET", route[0]+query, route[1], "", false, 404)
		callPlatform(t, a, "GET", route[0]+"?bot_id=", route[1], "", false, 404)
		callPlatform(t, a, "GET", route[0]+"?bot_id="+id(), route[1], "", false, 404)
		callPlatform(t, a, "GET", route[0]+query+"&account_id="+one, route[1], "", false, 400)
		callPlatform(t, a, "GET", route[0]+query, route[1], "", false, 200)
	}
	type view struct {
		Accounts []publicAccount
		Exec     *chatChoice
		Default  *chatChoice    `json:"default_exec"`
		Chat     effectiveModel `json:"effective_chat"`
		Bot      effectiveModel `json:"effective_bot_chat"`
		Current  effectiveModel `json:"effective_exec"`
		Platform effectiveModel `json:"effective_default_exec"`
		Revision string         `json:"catalog_revision"`
	}
	read := func() view {
		t.Helper()
		w := callPlatform(t, a, "GET", directoryRoot+query, "listUserCloudAgents", "", false, 200)
		var v view
		must(json.Unmarshal(w.Body.Bytes(), &v))
		if v.Revision == "" || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("unversioned or cacheable catalog")
		}
		raw := w.Body.String()
		for _, private := range []string{"fixture-only", "example.invalid", `"email":`, `"quota":`, `"used_percent":`, `"api_key":`} {
			if strings.Contains(raw, private) {
				t.Fatal("private data in user catalog", private)
			}
		}
		return v
	}
	if v := read(); v.Chat.Status != "unconfigured" || v.Current.Status != "unconfigured" || v.Default != nil || v.Accounts[0].DisplayName == v.Accounts[1].DisplayName {
		t.Fatal(v)
	}
	detail := platformObject(t, callPlatform(t, a, "GET", directoryRoot+"?account_id="+one, "listUserCloudAgents", "", false, 200))
	options := detail["models"].([]any)
	// The fixture deliberately puts off before medium. Chat reads Runtime's
	// explicit resolution; Key execution shares the actual Worker resolver.
	if m := options[0].(map[string]any); m["chat_thinking"].(map[string]any)["value"] != "medium" || m["exec_thinking"].(map[string]any)["value"] != "off" || options[1].(map[string]any)["chat_thinking"].(map[string]any)["state"] != "unsupported" {
		t.Fatal(options)
	}
	choice := func(key, effort string) chatChoice { return chatChoice{key, "m", effort} }
	defaults := func(key string) {
		admin("PATCH", "/defaults", string(mustJSON(map[string]any{"chat": choice(key, "medium"), "exec": choice(key, "off")})), 204)
	}
	set := func(key string) {
		callPlatform(t, a, "PATCH", "/api/v1/bots/"+bot, "update_bots", string(mustJSON(map[string]any{"chat": choice(key, "medium")})), false, 200)
		callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", string(mustJSON(map[string]any{"exec": choice(key, "off")})), false, 204)
	}
	events := func(user, kind, key string) int {
		var count int
		must(a.db.QueryRow("SELECT count(*) FROM event_outbox WHERE user_id=$1 AND type=$2 AND resource_id=$3", user, kind, key).Scan(&count))
		return count
	}
	change := func(label string, clears bool, action func()) view {
		t.Helper()
		before := read()
		cloud, bots := events(second, "node.updated", "cloud"), events(owner, "bot.updated", bot)
		action()
		after := read()
		if after.Revision == before.Revision || events(second, "node.updated", "cloud") <= cloud || clears != (events(owner, "bot.updated", bot) > bots) {
			t.Fatalf("%s: missing revision or wrong outbox events", label)
		}
		return after
	}
	v := change("defaults", false, func() { defaults(one) })
	if v.Chat.Thinking != (thinkingResolution{"explicit", "medium"}) || v.Bot != v.Chat || v.Current != v.Platform || v.Current.Thinking != (thinkingResolution{"explicit", "off"}) {
		t.Fatal(v)
	}
	set(one)
	if same := read(); same.Bot.Inherited || same.Current.Inherited || same.Revision != v.Revision {
		t.Fatal("explicit same-value override collapsed", same)
	}
	v = change("new defaults", false, func() { defaults(two) })
	if v.Default.ID != two || v.Platform.Account != two || v.Current.Account != one || v.Bot.Account != one || v.Chat.Account != two || v.Bot.Name == v.Chat.Name {
		t.Fatal(v)
	}
	if p := readCLI(ctx, a.db, second); !p.execInherited || p.Exec.Engine != two {
		t.Fatal("cross-user override")
	}
	v = change("rename", false, func() { admin("PATCH", "/"+one, `{"name":"person@example.invalid"}`, 204) })
	if !strings.HasPrefix(v.Bot.Name, "自定义来源 · ") {
		t.Fatal(v)
	}
	offline.Store(true)
	if bad := read(); bad.Revision != v.Revision || bad.Bot.Status != "unverified" || bad.Current.Thinking.State != "unknown" || bad.Current.Inherited || bad.Current.Account != one || bad.Default.ID != two {
		t.Fatal(bad)
	}
	offline.Store(false)
	if recovered := read(); recovered.Bot != v.Bot || recovered.Current != v.Current || recovered.Revision != v.Revision {
		t.Fatal("outage discarded choices")
	}
	exec(ctx, a.db, `UPDATE users SET cloud_preferences=jsonb_set(cloud_preferences,'{shared,exec_binding}','"wrong"') WHERE id=$1`, owner)
	exec(ctx, a.db, `UPDATE bots SET chat_engine=$2 WHERE id=$1`, bot, "key_"+id())
	if bad := read(); bad.Current.Status != "invalid" || bad.Bot.Status != "invalid" || bad.Bot.Inherited || bad.Platform.Status != "ready" {
		t.Fatal(bad)
	}
	callPlatform(t, a, "PATCH", "/api/v1/bots/"+bot, "update_bots", `{"chat":null}`, false, 200)
	callPlatform(t, a, "PATCH", "/api/v1/cloud/preferences", "updateCloudPreferences", `{"exec":null}`, false, 204)
	if cleared := read(); cleared.Bot != v.Chat || cleared.Current != v.Platform || cleared.Revision != v.Revision {
		t.Fatal("cleared overrides did not resolve current platform defaults", cleared)
	}
	set(one)
	v = change("disable", true, func() { admin("PATCH", "/"+one, `{"enabled":false}`, 204) })
	if v.Bot != v.Chat || v.Current != v.Platform || v.Bot.Account != two || !v.Current.Inherited {
		t.Fatal(v)
	}
	change("enable", false, func() { admin("PATCH", "/"+one, `{"enabled":true}`, 204) })
	set(one)
	change("rebind", true, func() { admin("PATCH", "/"+one, `{"api_key":"replacement-fixture"}`, 204) })
	set(two)
	refresh := func() { admin("GET", "?account_id="+two+"&refresh=1", "", 200) }
	v = change("directory", false, func() { changedModels.Store(true); refresh() })
	if v.Current.Status != "invalid" || v.Chat.Status != "ready" || v.Exec.Thinking != "off" {
		t.Fatal(v)
	}
	before := events(owner, "node.updated", "cloud")
	refresh()
	if read().Revision != v.Revision || events(owner, "node.updated", "cloud") != before {
		t.Fatal("unchanged refresh notified")
	}
	v = change("delete", true, func() {
		rec, _ := loadAccount(ctx, a.db, providerPool, two, false)
		admin("DELETE", "/"+two+"?confirm="+rec.revision(), "", 204)
	})
	if v.Bot.Status != "unconfigured" || v.Current.Status != "unconfigured" || v.Exec != nil || v.Default != nil {
		t.Fatal(v)
	}
}

func checkCloudReconnect(t *testing.T, a *app, user string, online, offline func()) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	bus, hub := &eventbus.Memory{}, &notification.Hub{}
	// Fixture events must not satisfy the live update assertion.
	for {
		n, err := eventbus.DispatchBatch(ctx, a.db, bus)
		must(err)
		if n == 0 {
			break
		}
	}
	go hub.Run(ctx, bus)
	queueEventually(t, hub.Ready)
	service := notification.Service{Hub: hub, Authenticate: func(*http.Request) (string, time.Time, bool) { return user, time.Now().Add(time.Minute), true }}
	srv := httptest.NewServer(service.Handler())
	defer srv.Close()
	open := func() (io.ReadCloser, *bufio.Scanner) {
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/notifications/stream", nil)
		must(err)
		res, err := http.DefaultClient.Do(req)
		must(err)
		scan := bufio.NewScanner(res.Body)
		if !scan.Scan() || scan.Text() != "event: ready" {
			t.Fatal("missing ready")
		}
		return res.Body, scan
	}
	conn, scan := open()
	go eventbus.RunOutbox(ctx, a.db, bus)
	online()
	seen := false
	for scan.Scan() {
		if !strings.HasPrefix(scan.Text(), "data: ") {
			continue
		}
		var e eventbus.Event
		must(json.Unmarshal([]byte(strings.TrimPrefix(scan.Text(), "data: ")), &e))
		if e.Type == "node.updated" && e.ResourceID == "cloud" && e.UserID == user {
			seen = true
			break
		}
	}
	if !seen {
		t.Fatal("missing node.updated")
	}
	conn.Close()
	offline()
	queueEventually(t, func() bool {
		return !exists(ctx, a.db, "SELECT FROM event_outbox WHERE user_id=$1 AND payload IS NOT NULL", user)
	})
	conn, _ = open()
	conn.Close()
}

func TestModelPickerReconnect(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	exec(ctx, a.db, `UPDATE users SET cloud_preferences='{"google_binding":"verified"}' WHERE id=$1`, providerPool)
	var incomplete atomic.Bool
	rt := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if incomplete.Load() && strings.Contains(r.URL.Path, "probe") {
			var in map[string]string
			must(json.NewDecoder(r.Body).Decode(&in))
			if in["engine"] == "agy" {
				io.WriteString(w, `{"incomplete":true}`)
				return
			}
		}
		io.WriteString(w, `{"binding":"verified","google":{"engine":"agy","found":true,"available":true,"logged_in":true,"models":[{"id":"plain","supported_thinking_levels":["high"],"default_thinking":"high"},{"id":"family","supported_thinking_levels":["low","high"]},{"id":"gemini-pro-orchestrator"}]},"omitted_thinking":{"plain":{"chat":"","exec":""},"family":{"chat":"high","exec":"low"}}}`)
	}))
	defer rt.Close()
	a.runtimeURL = rt.URL
	read := func() map[string]any {
		return platformObject(t, callPlatform(t, a, "GET", directoryRoot, "listUserCloudAgents", "", false, 200))
	}
	set := func(model, level string) {
		d := chatChoice{googleID, model, level}
		callPlatform(t, a, "PATCH", providerRoot+"/defaults", "", string(mustJSON(map[string]any{"chat": d, "exec": d})), true, 204)
		// Recreate pre-mandatory defaults to exercise legacy omitted-level resolution.
		exec(ctx, a.db, `UPDATE users SET cloud_preferences=cloud_preferences#-'{chat_selection,thinking}'#-'{exec_selection,thinking}' WHERE id=$1`, providerPool)
	}
	var v map[string]any
	checkCloudReconnect(t, a, user, func() {
		set("plain", "high")
	}, func() {
		v = read()
		if !strings.Contains(string(mustJSON(v["effective_chat"])), `"state":"provider_default"`) {
			t.Fatal(v)
		}
		set("family", "high")
	})
	next := read()
	if v["catalog_revision"] == next["catalog_revision"] || !strings.Contains(string(mustJSON(next["effective_chat"])), `"value":"high"`) || !strings.Contains(string(mustJSON(next["effective_exec"])), `"value":"low"`) {
		t.Fatal(next)
	}
	incomplete.Store(true)
	if bad := read(); bad["exec"] == nil || bad["effective_exec"].(map[string]any)["status"] != "unverified" {
		t.Fatal(bad)
	}
	incomplete.Store(false)
	set("gemini-pro-orchestrator", "")
	if !strings.Contains(string(mustJSON(read()["effective_exec"])), `"state":"unsupported"`) {
		t.Fatal("orchestrator should be unsupported")
	}
}
