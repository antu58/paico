package resource

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/antu58/skiff/resource/account"
)

func resourceTestDB(t *testing.T) *sql.DB {
	t.Helper()
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL for isolated PostgreSQL")
	}
	admin, err := sql.Open("postgres", dsn)
	must(err)
	schema := "resource_" + id()
	exec(context.Background(), admin, "CREATE SCHEMA "+schema)
	u, err := url.Parse(dsn)
	must(err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	must(err)
	t.Cleanup(func() { db.Close(); _, _ = admin.Exec("DROP SCHEMA " + schema + " CASCADE"); admin.Close() })
	must(installTestBaseline(db))
	return db
}
func TestSignedTokenBoundary(t *testing.T) {
	a := Service{secret: strings.Repeat("key", 16)}
	now := time.Now()
	c := claims{UserID: id(), Subject: "user", Expires: now.Add(time.Minute).Unix(), ID: id(), Purpose: "worker"}
	token := a.sign(c)
	got, ok := a.verify(token, now)
	if !ok || got != c {
		t.Fatal("signed claims lost")
	}
	for _, bad := range []string{"", token + ".", "x" + token, strings.Split(token, ".")[0] + ".bogus"} {
		if _, ok := a.verify(bad, now); ok {
			t.Fatal("invalid signature accepted")
		}
	}
	if _, ok := a.verify(token, time.Unix(c.Expires, 0)); ok {
		t.Fatal("expired token accepted")
	}
	other := Service{secret: strings.Repeat("other", 16)}
	if _, ok := other.verify(token, now); ok {
		t.Fatal("foreign token accepted")
	}
}
func TestResourcePolicyAndDispatch(t *testing.T) {
	db := resourceTestDB(t)
	ctx := context.Background()
	user := id()
	exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,'owner')", user)
	t.Setenv("SKIFF_DEFAULT_CLOUD_QUOTA_BYTES", "1000")
	t.Setenv("RESOURCE_DEFAULT_DAILY_TOKEN_LIMIT", "8")
	private := "fixture-real-provider-secret"
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+private {
			t.Error("upstream authorization")
		}
		var req struct {
			Model  string
			Stream bool
		}
		must(json.NewDecoder(r.Body).Decode(&req))
		if req.Model != "one" {
			t.Error("model mapping")
		}
		if req.Stream {
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprintf(w, "data: {\"text\":%q,\"usage\":{\"total_tokens\":4}}\n\ndata: [DONE]\n\n", private)
		} else {
			jsonOut(w, 200, map[string]any{"text": private, "usage": map[string]int{"total_tokens": 4}})
		}
	}))
	defer upstream.Close()
	cfg := Config{Secret: strings.Repeat("s", 32), EncryptionKey: strings.Repeat("k", 32), GatewayIP: "127.0.0.1", Issuer: "fixture"}
	// Pre-upgrade rows are re-encrypted once with the independent resource key.
	legacy := strings.Repeat("previous", 8)
	cfg.LegacyEncryptionKey = legacy
	ciphertext := strings.TrimPrefix((&Service{encryptionKey: legacy}).encrypt(private), ciphertextPrefix)
	provider := id()
	exec(ctx, db, "INSERT INTO platform_llm_providers(id,slug,name,base_url,api_key_ciphertext) VALUES($1,'fixture','Fixture',$2,$3)", provider, upstream.URL, ciphertext)
	exec(ctx, db, "INSERT INTO platform_llm_models(id,provider_id,upstream_id,name) VALUES($1,$2,'one','One')", id(), provider)
	a := New(ctx, db, cfg)
	cfg.LegacyEncryptionKey = ""
	a = New(ctx, db, cfg)
	var updated string
	must(db.QueryRow("SELECT api_key_ciphertext FROM platform_llm_providers").Scan(&updated))
	if updated == ciphertext || a.decrypt(updated) != private {
		t.Fatal("legacy key migration failed")
	}
	h := a.Handler()
	call := func(method, path, auth, body string, status int) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if auth != "" {
			r.Header.Set("Authorization", "Bearer "+auth)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("%s %s returned %d: %s", method, path, w.Code, w.Body.String())
		}
		if strings.Contains(w.Body.String(), private) || strings.Contains(w.Body.String(), upstream.URL) {
			t.Fatal("upstream details leaked")
		}
		return w
	}
	call("GET", "/healthz", "", "", 200)
	call("GET", "/internal/catalog", "", "", 401)
	call("GET", "/internal/catalog", cfg.Secret, "", 200)
	request := fmt.Sprintf(`{"user_id":%q,"subject":"owner","purpose":"bot_chat"}`, user)
	call("POST", "/internal/fuel-tokens", "", request, 401)
	call("POST", "/internal/fuel-tokens", cfg.Secret, strings.Replace(request, "owner", "other", 1), 403)
	var grant protocol.FuelGrant
	must(json.Unmarshal(call("POST", "/internal/fuel-tokens", cfg.Secret, request, 200).Body.Bytes(), &grant))
	c, ok := a.verify(grant.Token, time.Now())
	if !ok || c.UserID != user || c.Subject != "owner" || c.Purpose != "bot_chat" || !grant.Catalog.Available || grant.Policy.StorageQuotaBytes != 1000 || *grant.Policy.TokenQuota.DailyTokenLimit != 8 {
		t.Fatal("grant was not bound to the triggering user")
	}
	call("GET", "/v1/models", grant.Token, "", 200)
	call("POST", "/v1/chat/completions", grant.Token, `{"model":"fixture/one"}`, 200)
	call("POST", "/v1/chat/completions", grant.Token, `{"stream":true}`, 200)
	call("POST", "/v1/chat/completions", grant.Token, "{}", 429)
	call("POST", "/internal/fuel-tokens", cfg.Secret, request, 429)
	exec(ctx, db, "INSERT INTO user_llm_quotas(user_id,daily_token_limit,monthly_token_limit) VALUES($1,20,30)", user)
	call("POST", "/internal/fuel-tokens", cfg.Secret, request, 200)
	exec(ctx, db, "UPDATE user_llm_quotas SET enabled=false WHERE user_id=$1", user)
	call("POST", "/internal/fuel-tokens", cfg.Secret, request, 403)
	call("POST", "/v1/chat/completions", grant.Token, "{}", 403)
	var policy account.Policy
	must(json.Unmarshal(call("GET", "/internal/users/"+user+"/policy", cfg.Secret, "", 200).Body.Bytes(), &policy))
	if policy.Plan != "default" || policy.TokenQuota.Enabled || *policy.TokenQuota.DailyTokenLimit != 20 || policy.StorageQuotaBytes != 1000 {
		t.Fatal(policy)
	}
	exec(ctx, db, "UPDATE users SET cloud_storage_quota_bytes=200 WHERE id=$1", user)
	for dir, size := range map[string]int{"bots": 20, "router-bot": 30, "workers": 10} {
		path := filepath.Join(t.TempDir(), user, dir)
		must(os.MkdirAll(path, 0700))
		must(os.WriteFile(filepath.Join(path, "fixture"), make([]byte, size), 0600))
	}
	base := "/internal/storage/" + user
	read := func(w *httptest.ResponseRecorder) account.Storage {
		var s account.Storage
		must(json.Unmarshal(w.Body.Bytes(), &s))
		return s
	}
	if got := read(call("GET", base, cfg.Secret, "", 200)); got.UsedBytes != 0 {
		t.Fatal("resource scanned a filesystem", got)
	}
	call("PUT", base+"/reports/bot", cfg.Secret, `{"revision":1,"file_bytes":20}`, 200)
	call("PUT", base+"/reports/worker", cfg.Secret, `{"revision":1,"file_bytes":40}`, 200)
	want := account.Storage{BotUsedBytes: 20, WorkerUsedBytes: 40, UsedBytes: 60, FreeBytes: 140, QuotaBytes: 200}
	if got := read(call("GET", base, cfg.Secret, "", 200)); got != want {
		t.Fatal(got)
	}
	call("POST", base+"/check", cfg.Secret, `{"incoming_bytes":140}`, 200)
	call("POST", base+"/check", cfg.Secret, `{"incoming_bytes":141}`, 413)
	report := func(body string, status int) { call("PUT", base+"/reports/worker", cfg.Secret, body, status) }
	report(`{"revision":2,"file_bytes":300}`, 200)
	report(`{"revision":2,"file_bytes":300}`, 200)
	report(`{"revision":1,"file_bytes":0}`, 409)
	report(`{"revision":2,"file_bytes":0}`, 409)
	if got := read(call("GET", base, cfg.Secret, "", 200)); got.BotUsedBytes != 20 || got.WorkerUsedBytes != 300 || got.UsedBytes != 320 || got.FreeBytes != 0 {
		t.Fatal(got)
	}
	call("POST", base+"/check", cfg.Secret, `{"incoming_bytes":-1}`, 200)
}
func TestConcurrentAdminCRUD(t *testing.T) {
	db := resourceTestDB(t)
	ctx := context.Background()
	a := New(ctx, db, Config{Secret: strings.Repeat("s", 32), EncryptionKey: strings.Repeat("k", 32), GatewayIP: "127.0.0.1", Issuer: "fixture"})
	h := a.Handler()
	admin := func(method, path, body string, status int) map[string]any {
		r := httptest.NewRequest(method, "/api/v1/admin/llm"+path, strings.NewReader(body))
		r.RemoteAddr = "127.0.0.1:80"
		r.Header.Set("X-Gateway-Authenticated", "true")
		r.Header.Set("X-User-Is-Admin", "true")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		if w.Code != status {
			t.Errorf("admin %s %s HTTP %d", method, path, w.Code)
			return nil
		}
		var obj map[string]any
		if w.Code != 204 {
			must(json.Unmarshal(w.Body.Bytes(), &obj))
		}
		return obj
	}
	p := admin("POST", "/providers", `{"slug":"test","base_url":"https://fixture.test","api_key":"private-provider-key"}`, 201)
	if p == nil {
		t.Fatal("missing provider")
	}
	var wg sync.WaitGroup
	for n := 0; n < 8; n++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			m := admin("POST", "/models", fmt.Sprintf(`{"provider_id":%q,"upstream_id":"m%d","is_default":true}`, p["id"], n), 201)
			if m != nil {
				admin("PATCH", "/models/"+m["id"].(string), `{"enabled":true}`, 200)
			}
			admin("GET", "/config", "", 200)
		}()
	}
	wg.Wait()
	if len(a.catalog().Data) != 8 {
		t.Fatal("lost concurrent model update")
	}
	var defaults int
	must(db.QueryRow("SELECT count(*) FROM platform_llm_models WHERE is_default").Scan(&defaults))
	if defaults != 1 {
		t.Fatal(defaults)
	}
	admin("DELETE", "/providers/"+p["id"].(string), "", 204)
	if a.catalog().Available {
		t.Fatal("deleted provider still visible")
	}
}
