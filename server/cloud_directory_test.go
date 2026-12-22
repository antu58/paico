package main

import (
	"database/sql"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/antu58/paico/server/secrets"
)

const directoryRoot = "/api/v1/cloud/agents"
const directoryDraft = `{"provider":"openai-completions","base_url":"https://PLAN.invalid:443/team/v1/","api_key":"fixture-only"}`

func TestCloudDirectorySafety(t *testing.T) {
	a := platformTestApp(t)
	a.loadCloudPolicy(t.Context())
	var calls, upstream int
	var response string
	a.modelTransport = webhookRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://plan.invalid/team/v1/models" || r.Header.Get("Authorization") != "Bearer fixture-only" || r.Header.Get("Cache-Control") != "no-store" || r.Method != "GET" || r.Body != nil {
			t.Fatal("directory changed the confirmed destination or request")
		}
		return &http.Response{StatusCode: upstream, Header: http.Header{"Location": {"https://other.invalid/"}}, Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	discover := func(body string, status int) map[string]any {
		t.Helper()
		w := callPlatform(t, a, "POST", providerRoot+"/discover", "discoverCloudModels", body, true, status)
		if w.Header().Get("Cache-Control") != "no-store" || strings.Contains(w.Body.String(), "fixture-only") {
			t.Fatal("directory disclosed private data")
		}
		return platformObject(t, w)
	}
	t.Setenv("PAICO_SECRET_MASTER_KEY", "")
	if discover(directoryDraft, 503)["code"] != "CLOUD_STORE_UNAVAILABLE" {
		t.Fatal("store failure hidden")
	}
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("a", 64))
	for _, url := range []string{"http://invalid", "https://user@invalid", "https://invalid/v1?key=x", "https://invalid:8443", "https://invalid/../v1", "https://invalid/%2f", "https://invalid/fixture-only"} {
		discover(strings.Replace(directoryDraft, "https://PLAN.invalid:443/team/v1/", url, 1), 400)
	}
	discover(directoryDraft+strings.Repeat(" ", 16384), 400)
	callPlatform(t, a, "POST", providerRoot+"/discover?extra=x", "discoverCloudModels", directoryDraft, true, 400)
	if calls != 0 {
		t.Fatal("invalid directory request reached a provider")
	}
	for _, tc := range []struct {
		status, want int
		code         string
	}{
		{401, 422, "CLOUD_DIRECTORY_DENIED"}, {403, 422, "CLOUD_DIRECTORY_DENIED"}, {404, 422, "CLOUD_DIRECTORY_UNSUPPORTED"}, {405, 422, "CLOUD_DIRECTORY_UNSUPPORTED"}, {307, 503, "CLOUD_DIRECTORY_FAILED"}, {500, 503, "CLOUD_DIRECTORY_FAILED"},
	} {
		upstream, response = tc.status, "fixture-only"
		before := calls
		if discover(directoryDraft, tc.want)["code"] != tc.code || calls != before+1 {
			t.Fatal("unsafe retry or error mapping", tc.status)
		}
	}
	upstream, response = 200, strings.Repeat("x", 1<<20+1)
	discover(directoryDraft, 503)
	response = `{"unexpected":"fixture-only"}`
	discover(directoryDraft, 422)
	response = `{"data":[{"id":"fixture-"},{"id":"only"}]}`
	discover(directoryDraft, 503)
	response = `{"data":[]}`
	if len(discover(directoryDraft, 200)["models"].([]any)) != 0 {
		t.Fatal("invented models")
	}
	response = `{"data":[{"id":"first","owner":"fixture-only"},{"id":"first"},{"id":"bad/fixture-only"},{"id":"sk-secretcanary"},{"id":"../no"},{"id":"second"}]}`
	if string(mustJSON(discover(directoryDraft, 200))) != `{"models":[{"id":"first"},{"id":"second"}]}` {
		t.Fatal("untrusted model metadata")
	}
	if exists(t.Context(), a.db, "SELECT FROM cloud_model_accounts") {
		t.Fatal("draft persisted")
	}
}

func TestCloudDirectoryAccountAndLease(t *testing.T) {
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("b", 64))
	a := platformTestApp(t)
	ctx := t.Context()
	a.loadCloudPolicy(ctx)
	user := a.initUser(ctx, "platform-owner")
	other := a.initUser(ctx, "other")
	var calls int
	var during func()
	response := `{"data":[]}`
	a.modelTransport = webhookRoundTrip(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.String() != "https://plan.invalid/team/v1/models" || r.Header.Get("Authorization") != "Bearer fixture-only" {
			t.Fatal("wrong connection")
		}
		if during != nil {
			during()
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(response))}, nil
	})
	create := func(model string, status int) string {
		t.Helper()
		w := callPlatform(t, a, "POST", providerRoot, "createCloudAccount", strings.TrimSuffix(directoryDraft, "}")+`,"name":"Plan","model":"`+model+`"}`, true, status)
		if status != 201 {
			return ""
		}
		return platformObject(t, w)["id"].(string)
	}
	create("invented", 400)
	create("", 422)
	response = `{"data":[{"id":"first"},{"id":"second"}]}`
	key := create("", 201)
	rec, _ := loadAccount(ctx, a.db, providerPool, key, false)
	if !rec.discovered() || rec.URL != "https://plan.invalid/team/v1" {
		t.Fatal("connection pinned or misdirected")
	}
	patch := func(body string, status int) {
		t.Helper()
		callPlatform(t, a, "PATCH", providerRoot+"/"+key, "updateCloudAccount", body, true, status)
	}
	read := func(status int) *httptest.ResponseRecorder {
		t.Helper()
		return callPlatform(t, a, "GET", directoryRoot+"?account_id="+key, "listUserCloudAgents", "", false, status)
	}
	options := platformObject(t, read(200))["models"].([]any)
	if len(options) != 2 {
		t.Fatal("missing models")
	}
	for _, role := range []string{"chat_thinking", "exec_thinking"} {
		v := options[0].(map[string]any)[role].(map[string]any)
		if v["state"] != "auto" || v["value"] != "off" {
			t.Fatal("custom protocol must resolve off", v)
		}
	}
	edit := `{"provider":"openai-completions","account_id":"` + key + `","revision":"` + rec.revision() + `","base_url":"https://plan.invalid/team/v1"}`
	events := func() int {
		var n int
		must(a.db.QueryRow("SELECT count(*) FROM event_outbox WHERE user_id=$1 AND resource_id='cloud' AND type='node.updated'", other).Scan(&n))
		return n
	}
	count := events()
	response = `{"data":[{"id":"second"},{"id":"first"}]}`
	callPlatform(t, a, "POST", providerRoot+"/discover", "discoverCloudModels", edit, true, 200)
	if events() != count {
		t.Fatal("directory order changed revision")
	}
	response = `{"data":[{"id":"first"},{"id":"second"},{"id":"third"}]}`
	callPlatform(t, a, "POST", providerRoot+"/discover", "discoverCloudModels", edit, true, 200)
	if events() != count+1 {
		t.Fatal("stored discovery did not notify")
	}
	before := calls
	callPlatform(t, a, "POST", providerRoot+"/discover", "discoverCloudModels", strings.TrimSuffix(edit, "}")+`,"api_key":null}`, true, 400)
	for _, url := range []string{"other.invalid", "plan.invalid/other"} {
		changed := strings.Replace(edit, "plan.invalid", url, 1)
		callPlatform(t, a, "POST", providerRoot+"/discover", "discoverCloudModels", changed, true, 400)
		callPlatform(t, a, "POST", providerRoot+"/discover", "discoverCloudModels", strings.TrimSuffix(changed, "}")+`,"api_key":"fixture-only"}`, true, 400)
	}
	patch(`{"model":"first"}`, 400)
	patch(`{"model":"","api_key":"fixture-only","base_url":"https://other.invalid","revision":"`+rec.revision()+`"}`, 400)
	patch(`{"model":"","revision":"wrong"}`, 409)
	if calls != before {
		t.Fatal("unexpected request to changed connection")
	}
	choose := func(role, model string, status int) {
		t.Helper()
		callPlatform(t, a, "PATCH", providerRoot+"/defaults", "", `{"`+role+`":{"account_id":"`+key+`","model":"`+model+`"}}`, true, status)
	}
	choose("chat", "first", 204)
	choose("chat", "second", 204)
	before = calls
	choose("chat", "other", 400)
	choose("exec", "second", 204)
	choose("exec", "other", 400)
	if calls != before+3 {
		t.Fatal("unexpected directory retry")
	}
	prefs := readCLI(ctx, a.db, user)
	if _, err := a.personalChat(ctx, a.db, user, prefs, *prefs.Chat); err != nil || prefs.Chat.Model != "second" {
		t.Fatal("selected model is not routable")
	}
	material := func(owner, model string, want int) string {
		t.Helper()
		l := &modelLease{User: owner, Account: key, Binding: rec.Binding, Model: model}
		ticket := a.issueModelLease(l)
		req := httptest.NewRequest("POST", "/internal/v1/cloud-model/material", nil)
		req.Header.Set("X-Model-Lease", ticket)
		req.Header.Set("Authorization", "Bearer "+a.runtimeSecret)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != want || (l.version.Load() != 0) != (want == 200) || strings.Contains(w.Body.String(), "fixture-only") || strings.Contains(w.Body.String(), "sealed") {
			t.Fatal("lease membership or isolation", w.Code)
		}
		return ticket
	}
	material(other, "second", 409)
	material(providerPool, "unknown", 409)
	ticket := material(providerPool, "second", 200)
	forward := func(model string, status int) {
		t.Helper()
		req := httptest.NewRequest("POST", "/internal/v1/cloud-proxy/chat/completions", strings.NewReader(`{"stream":true,"model":"`+model+`"}`))
		req.Header.Set("Authorization", "Bearer "+ticket)
		w := httptest.NewRecorder()
		a.handler().ServeHTTP(w, req)
		if w.Code != status || status == 200 && !strings.Contains(w.Body.String(), "[DONE]") || strings.Contains(w.Body.String(), "fixture-only") {
			t.Fatal("wrong model, stale lease or unsafe stream", w.Code)
		}
	}
	forward("first", 400)
	directory := a.modelTransport
	a.modelTransport = webhookRoundTrip(func(r *http.Request) (*http.Response, error) {
		b, err := io.ReadAll(r.Body)
		if err != nil || r.Method != "POST" || r.URL.String() != rec.URL+"/chat/completions" || r.Header.Get("Authorization") != "Bearer fixture-only" || string(b) != `{"model":"second","stream":true}` {
			t.Fatal("wrong model, credentials or destination")
		}
		const stream = `data: {"choices":[{"delta":{"content":"safe"}}]}

data: {"choices":[{"delta":{},"finish_reason":"stop"}]}

data: [DONE]

`
		return &http.Response{StatusCode: 200, Header: http.Header{"Content-Type": {"text/event-stream"}}, Body: io.NopCloser(strings.NewReader(stream))}, nil
	})
	forward("second", 200)
	a.modelTransport = directory
	response = `{"data":[{"id":"first"}]}`
	material(providerPool, "second", 409)
	during = func() { patch(`{"name":"new"}`, 204) }
	read(409)
	during = nil
	forward("second", 409)
	callPlatform(t, a, "POST", providerRoot+"/discover", "discoverCloudModels", edit, true, 409)
	patch(`{"enabled":false}`, 204)
	read(409)
	material(providerPool, "first", 409)
	legacy := accountRecord{CloudModel: secrets.CloudModel{Owner: providerPool, ID: "key_" + id(), Provider: "openai-completions", URL: rec.URL, Binding: id()}, Enabled: true, Model: "legacy"}
	tx(ctx, a.db, func(tx *sql.Tx) { legacy.save(ctx, tx, []byte("fixture-only")) })
	before = calls
	if models := a.accountModels(ctx, providerPool, legacy.ID, true); len(models) != 1 || models[0].ID != "legacy" || calls != before {
		t.Fatal("legacy account changed")
	}
	// A replacement target must receive only the explicitly submitted new key.
	a.modelTransport = webhookRoundTrip(func(r *http.Request) (*http.Response, error) {
		if r.URL.String() != "https://next.invalid/sub/models" || r.Header.Get("Authorization") != "Bearer new-fixture" {
			t.Fatal("old credential or different target on connection migration")
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"data":[{"id":"next-only"}]}`))}, nil
	})
	callPlatform(t, a, "PATCH", providerRoot+"/"+legacy.ID, "updateCloudAccount", `{"model":"","revision":"`+legacy.revision()+`","base_url":"https://next.invalid/sub","api_key":"new-fixture"}`, true, 204)
	next, _ := loadAccount(ctx, a.db, providerPool, legacy.ID, false)
	if next.Binding == legacy.Binding || next.revision() == legacy.revision() || !next.discovered() {
		t.Fatal("old binding reused")
	}
	if models := a.accountModels(ctx, providerPool, legacy.ID, false); len(models) != 1 || models[0].ID != "next-only" {
		t.Fatal("stale directory after rotation")
	}
	callPlatform(t, a, "POST", providerRoot+"/discover", "discoverCloudModels", strings.ReplaceAll(strings.Replace(edit, key, legacy.ID, 1), rec.revision(), legacy.revision()), true, 409)
}
