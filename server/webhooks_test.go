package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	webhookdriver "github.com/antu58/paico/server/internal/connector/webhook"
)

func TestWebhookSignatures(t *testing.T) {
	now := time.Unix(1800000000, 0)
	secret := "fixture-inbound-secret"
	body := []byte(`{"event":"fixture","data":1}`)
	hmacBytes := func(s []byte) []byte { h := hmac.New(sha256.New, []byte(secret)); h.Write(s); return h.Sum(nil) }
	hexSig := hex.EncodeToString(hmacBytes(body))
	ts := strconv.FormatInt(now.Unix(), 10)
	cases := []struct {
		adapter     string
		h           http.Header
		timestamped bool
	}{
		{"standard", http.Header{"Webhook-Id": {"msg_1"}, "Webhook-Timestamp": {ts}, "Webhook-Signature": {"v1,Zm9v v1," + base64.StdEncoding.EncodeToString(hmacBytes(append([]byte("msg_1."+ts+"."), body...)))}}, true},
		{"standard", http.Header{"X-Skiff-Signature": {"sha256=" + hexSig}}, false},
		{"standard", http.Header{"X-Skiff-Signature-256": {"sha256=" + hexSig}}, false},
		{"github", http.Header{"X-Hub-Signature-256": {"sha256=" + hexSig}}, false},
		{"gitlab", http.Header{"X-Gitlab-Token": {secret}}, false},
		{"sentry", http.Header{"Sentry-Hook-Signature": {hexSig}}, false},
		{"linear", http.Header{"Linear-Signature": {hexSig}}, false},
		{"pagerduty", http.Header{"X-Pagerduty-Signature": {"v1=abba,v2=acdc,v1=" + hexSig}}, false},
		{"stripe", http.Header{"Stripe-Signature": {"t=" + ts + ",v1=abba,v1=" + hex.EncodeToString(hmacBytes(append([]byte(ts+"."), body...)))}}, true},
	}
	// A provider using a serialized whsec_ key signs using decoded bytes.
	encoded := "whsec_" + base64.StdEncoding.EncodeToString([]byte(secret))
	if !webhookdriver.Verify("standard", encoded, cases[0].h, body, now) {
		t.Fatal("serialized Standard Webhooks key rejected")
	}
	legacyMAC := hmac.New(sha256.New, []byte(encoded))
	legacyMAC.Write(append([]byte("msg_1."+ts+"."), body...))
	legacyHeaders := cases[0].h.Clone()
	legacyHeaders.Set("Webhook-Signature", "v1,"+base64.StdEncoding.EncodeToString(legacyMAC.Sum(nil)))
	if !webhookdriver.VerifyLegacy("standard", encoded, legacyHeaders, body, now) || webhookdriver.Verify("standard", encoded, legacyHeaders, body, now) {
		t.Fatal("legacy signing key boundary")
	}
	token := http.Header{"X-Webhook-Token": {secret}}
	if webhookdriver.Verify("standard", secret, token, body, now) || !webhookdriver.VerifyLegacy("standard", secret, token, body, now) {
		t.Fatal("token compatibility scope")
	}
	for i, c := range cases {
		t.Run(fmt.Sprintf("%s_%d", c.adapter, i), func(t *testing.T) {
			if !webhookdriver.Verify(c.adapter, secret, c.h, body, now) {
				t.Fatal("valid signature rejected")
			}
			if webhookdriver.Verify(c.adapter, "incorrect-key", c.h, body, now) {
				t.Fatal("forged signature accepted")
			}
			if webhookdriver.Verify(c.adapter, secret, http.Header{}, body, now) {
				t.Fatal("empty signature accepted")
			}
			if c.timestamped {
				for _, offset := range []time.Duration{-6 * time.Minute, 6 * time.Minute} {
					if webhookdriver.Verify(c.adapter, secret, c.h, body, now.Add(offset)) {
						t.Fatal("out-of-window timestamp accepted")
					}
				}
				if c.adapter == "standard" {
					h := c.h.Clone()
					h.Set("X-Webhook-Token", secret)
					if webhookdriver.Verify(c.adapter, secret, h, body, now.Add(6*time.Minute)) {
						t.Fatal("expired signature downgraded to token")
					}
				}
			}
		})
	}
	for _, adapter := range []string{"standard", "github", "gitlab", "sentry", "linear", "pagerduty", "stripe"} {
		if !webhookdriver.Verify(adapter, secret, webhookdriver.SampleHeaders(adapter, secret, "sample", body, now), body, now) {
			t.Fatalf("sample signature invalid for %s", adapter)
		}
		if adapter != "standard" && adapter != "gitlab" && webhookdriver.Verify(adapter, secret, webhookdriver.SampleHeaders(adapter, secret, "sample", body, now), append(body, '!'), now) {
			t.Fatalf("tampered body accepted for %s", adapter)
		}
	}
}

func TestWebhookEventKeysAndPreview(t *testing.T) {
	for _, test := range []struct{ adapter, body, event string }{
		{"github", `{"repository":{"id":7},"issue":{"number":12}}`, "7:12"},
		{"gitlab", `{"project":{"id":8},"object_attributes":{"iid":13}}`, "8:13"},
		{"sentry", `{"data":{"issue":{"id":"issue-9"}}}`, "issue-9"},
		{"linear", `{"data":{"id":"comment-1","issueId":"issue-10"}}`, "issue-10"},
		{"pagerduty", `{"event":{"data":{"id":"incident-11"}}}`, "incident-11"},
		{"stripe", `{"id":"evt_12","data":{"object":{"id":"object-12"}}}`, "object-12"},
	} {
		body := []byte(test.body)
		_, event := webhookdriver.IDs(test.adapter, nil, webhookdriver.DecodeObject(body))
		if event != test.event {
			t.Errorf("%s: got %q want %q", test.adapter, event, test.event)
		}
	}
	body := []byte(`{"message":"error password=abc123 Bearer xyz123","api_key":"secret-key","other":"fixture-shared-secret"}`)
	preview := webhookPreview(webhookdriver.DecodeObject(body), body, "fixture-shared-secret")
	for _, s := range []string{"abc123", "xyz123", "secret-key", "fixture-shared-secret"} {
		if strings.Contains(preview, s) {
			t.Errorf("preview leaked credential %q", s)
		}
	}
}

func TestWebhookCallbackValidation(t *testing.T) {
	ctx := context.Background()
	for _, raw := range []string{"http://8.8.8.8", "https://localhost", "https://0.0.0.1", "https://127.0.0.1", "https://10.0.0.1", "https://169.254.1.2", "https://100.64.0.1", "https://[::1]", "https://[::ffff:127.0.0.1]", "https://[64:ff9b::7f00:1]", "https://[fd00::1]", "https://8.8.8.8:0", "https://8.8.8.8:65536", "https://user@8.8.8.8", "https://8.8.8.8/#x"} {
		if validateWebhookCallback(ctx, raw) == nil {
			t.Errorf("accepted unsafe callback %q", raw)
		}
	}
	for _, raw := range []string{"", "https://8.8.8.8/hooks", "https://8.8.8.8:8443/hooks", "https://[2606:4700:4700::1111]/hooks"} {
		if err := validateWebhookCallback(ctx, raw); err != nil {
			t.Errorf("public callback %q: %v", raw, err)
		}
	}
	client, closeClient := webhookdriver.Client()
	defer closeClient()
	// Delivery revalidates the address independently of save-time validation.
	r := protocol.BotWebhookCallback{TaskID: "task_fixture", CompletedAt: time.Now()}
	if _, err := webhookdriver.Deliver(ctx, client, "POST", "https://127.0.0.1", "X-Skiff-Signature", "fixture-secret", mustJSON(r)); err == nil {
		t.Fatal("private callback allowed at send time")
	}
	req := httptest.NewRequest("GET", "https://8.8.8.8", nil)
	if client.CheckRedirect(req, []*http.Request{req}) != http.ErrUseLastResponse {
		t.Fatal("redirect permitted")
	}
}

type webhookRoundTrip func(*http.Request) (*http.Response, error)

func (f webhookRoundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestBotWebhooksPostgres(t *testing.T) {
	dsn := os.Getenv("SKIFF_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("set SKIFF_TEST_DATABASE_URL to run isolated PostgreSQL webhook integration")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	admin, err := sql.Open("postgres", dsn)
	must(err)
	defer admin.Close()
	schema := "webhook_test_" + id()
	exec(ctx, admin, "CREATE SCHEMA "+schema)
	defer admin.Exec("DROP SCHEMA " + schema + " CASCADE")
	u, err := url.Parse(dsn)
	must(err)
	q := u.Query()
	q.Set("search_path", schema)
	u.RawQuery = q.Encode()
	db, err := sql.Open("postgres", u.String())
	must(err)
	defer db.Close()
	must(migrate(db))
	must(migrate(db))
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("a", 64))
	a := &app{db: db, root: t.TempDir(), issuer: "https://skiff.example.test", gatewayIP: "127.0.0.1", calls: map[string]callContext{}, nodes: map[string]*nodeConn{}}
	configureTestCLI(a)

	p := actor{UserID: id(), Subject: "fixture-owner", Expires: time.Now().Add(time.Hour)}
	other := actor{UserID: id(), Subject: "fixture-other", Expires: p.Expires}
	for _, owner := range []actor{p, other} {
		exec(ctx, db, "INSERT INTO users(id,subject) VALUES($1,$2)", owner.UserID, owner.Subject)
		exec(ctx, db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type,online,supports_agents,default_worker_engine) VALUES($1,'cloud',$2,'Cloud','cloud',true,true,'claude')", owner.UserID, owner.Subject)
		exec(ctx, db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,ready) VALUES($1,'cloud','default-claude','claude','Claude',true)", owner.UserID)
	}
	seedBot := func() string {
		bot := id()
		exec(ctx, db, "INSERT INTO bots(user_id,id,kind,name,avatar_file_id,avatar_filename) VALUES($1,$2,'project','Fixture','file','avatar.webp')", p.UserID, bot)
		a.ensureBotFiles(p.UserID, bot, "Fixture", "", "")
		return bot
	}
	bot := seedBot()
	h := a.handler()
	request := func(method, path, op string, owner actor, body []byte, headers http.Header, remote string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, bytes.NewReader(body))
		r.RemoteAddr = remote
		r.Header.Set("Content-Type", "application/json")
		for k, values := range headers {
			for _, v := range values {
				r.Header.Add(k, v)
			}
		}
		if op != "" {
			for k, v := range map[string]string{"X-Gateway-Service": "skiff", "X-Gateway-Operation-ID": op, "X-Gateway-Authenticated": "true", "X-Gateway-Context-Version": "1", "X-Gateway-Principal-Type": "user", "X-User-Subject": owner.Subject, "X-Gateway-Issuer": a.issuer, "X-User-Token-Expires-At": owner.Expires.Format(time.RFC3339Nano)} {
				r.Header.Set(k, v)
			}
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	want := func(w *httptest.ResponseRecorder, code int) []byte {
		t.Helper()
		if w.Code != code {
			t.Fatalf("want HTTP %d got %d: %s", code, w.Code, w.Body.String())
		}
		return w.Body.Bytes()
	}
	manage := func(method, path, op string, owner actor, body any, code int) []byte {
		t.Helper()
		var raw []byte
		if body != nil {
			raw = mustJSON(body)
		}
		return want(request(method, path, op, owner, raw, nil, "127.0.0.1:1234"), code)
	}
	base := "/api/v1/bots/" + bot + "/webhooks"
	create := func(extra map[string]any) protocol.BotWebhookCredential {
		t.Helper()
		extra["name"] = "fixture"
		var c protocol.BotWebhookCredential
		must(json.Unmarshal(manage("POST", base, "createBotWebhook", p, extra, 201), &c))
		if c.Secret == "" || c.SampleCurl == "" || !strings.HasPrefix(c.Webhook.PublicID, "wh_") || len(c.Webhook.PublicID) != 27 || !strings.HasSuffix(c.Webhook.URL, c.Webhook.PublicID) {
			t.Fatalf("bad credential response: %+v", c.Webhook)
		}
		return c
	}
	patch := func(c protocol.BotWebhookCredential, extra map[string]any, code int) []byte {
		return manage("PATCH", base+"/"+c.Webhook.ID, "updateBotWebhook", p, extra, code)
	}
	remove := func(c protocol.BotWebhookCredential) {
		manage("DELETE", base+"/"+c.Webhook.ID, "deleteBotWebhook", p, nil, 204)
	}
	body := []byte(`{"event":"fixture","password":"never-store-this","nested":{"token":"private-token"}}`)
	inbound := func(c protocol.BotWebhookCredential, raw []byte, hdr http.Header) *httptest.ResponseRecorder {
		return request("POST", "/api/v1/webhooks/inbound/"+c.Webhook.PublicID, "", actor{}, raw, hdr, "127.0.0.1:1234")
	}
	sign := func(c protocol.BotWebhookCredential, raw []byte, delivery string) http.Header {
		return webhookdriver.SampleHeaders(c.Webhook.Adapter, c.Secret, delivery, raw, time.Now())
	}
	parseAccepted := func(w *httptest.ResponseRecorder) protocol.BotWebhookAccepted {
		t.Helper()
		var a protocol.BotWebhookAccepted
		must(json.Unmarshal(want(w, 202), &a))
		if len(a.TaskID) != 29 || !strings.HasPrefix(a.TaskID, "task_") || a.SessionID == "" || a.Status != "accepted" {
			t.Fatalf("invalid admission: %+v", a)
		}
		return a
	}

	manage("POST", base, "createBotWebhook", p, map[string]any{"name": "ssrf", "callback_url": "https://127.0.0.1"}, 400)
	manage("POST", base, "createBotWebhook", p, map[string]any{"name": "bad", "secret": "tiny"}, 400)
	standard := create(map[string]any{"rate_limit_per_hour": 300})
	if !strings.HasPrefix(standard.Secret, "whsec_") || len(standard.Secret) != 38 || standard.Webhook.Permission != "analyze_only" || standard.Webhook.SessionMode != "reuse" || !standard.Webhook.Enabled {
		t.Fatal("bad defaults")
	}
	var cipher string
	must(db.QueryRowContext(ctx, "SELECT secret_ciphertext FROM bot_webhooks WHERE id=$1", standard.Webhook.ID).Scan(&cipher))
	if cipher == standard.Secret || a.decrypt(cipher) != standard.Secret {
		t.Fatal("unsafe credential storage")
	}
	for _, op := range []string{"listBotWebhooks", "workspaceSnapshot"} {
		path := base
		if op == "workspaceSnapshot" {
			path = "/api/v1/workspace"
		}
		raw := manage("GET", path, op, p, nil, 200)
		if bytes.Contains(raw, []byte(standard.Secret)) || bytes.Contains(raw, []byte(cipher)) || !bytes.Contains(raw, []byte(standard.Webhook.PublicID)) {
			t.Fatalf("credential exposure or missing summary in %s", op)
		}
	}
	manage("GET", base, "listBotWebhooks", other, nil, 404)
	manage("PATCH", base+"/"+standard.Webhook.ID, "updateBotWebhook", other, map[string]any{"enabled": false}, 404)
	want(request("POST", "/api/v1/webhooks/inbound/"+standard.Webhook.PublicID, "", actor{}, body, sign(standard, body, "bad-gateway"), "127.0.0.2:1234"), 401)
	want(inbound(protocol.BotWebhookCredential{Webhook: protocol.BotWebhook{PublicID: "wh_missing"}}, body, nil), 404)
	want(inbound(standard, make([]byte, (1<<20)+1), nil), 413)
	want(inbound(standard, body, http.Header{"X-Webhook-Token": {"bad"}}), 401)
	if !exists(ctx, db, "SELECT 1 FROM bot_webhooks WHERE id=$1 AND last_status='rejected_signature' AND NOT last_signature_valid", standard.Webhook.ID) {
		t.Fatal("missing failed signature status")
	}
	patch(standard, map[string]any{"enabled": false}, 200)
	want(inbound(standard, body, sign(standard, body, "disabled")), 403)
	manage("POST", base+"/"+standard.Webhook.ID+"/test", "testBotWebhook", p, nil, 403)
	patch(standard, map[string]any{"enabled": true}, 200)
	first := parseAccepted(inbound(standard, body, sign(standard, body, "one")))
	repeat := parseAccepted(inbound(standard, body, sign(standard, body, "one")))
	if !repeat.Deduplicated || repeat.TaskID != first.TaskID || repeat.SessionID != first.SessionID {
		t.Fatal("delivery dedup failed")
	}
	second := parseAccepted(inbound(standard, body, sign(standard, body, "two")))
	if second.SessionID != first.SessionID {
		t.Fatal("default reuse failed")
	}
	if !exists(ctx, db, "SELECT 1 FROM bot_webhook_deliveries WHERE id=$1 AND payload_preview NOT LIKE '%never-store-this%' AND payload_preview NOT LIKE '%private-token%'", first.TaskID) {
		t.Fatal("payload was not redacted")
	}
	patch(standard, map[string]any{"session_mode": "new_each"}, 200)
	third := parseAccepted(inbound(standard, body, sign(standard, body, "three")))
	fourth := parseAccepted(inbound(standard, body, sign(standard, body, "four")))
	if third.SessionID == fourth.SessionID || third.SessionID == first.SessionID {
		t.Fatal("new_each failed")
	}
	eventBody := []byte(`{"event_key":"incident-42","event":"update"}`)
	e1 := parseAccepted(inbound(standard, eventBody, sign(standard, eventBody, "event-1")))
	e2 := parseAccepted(inbound(standard, eventBody, sign(standard, eventBody, "event-2")))
	if e1.SessionID != e2.SessionID || e1.SessionID == third.SessionID {
		t.Fatal("explicit event key did not override new_each")
	}
	var wg sync.WaitGroup
	results := make(chan *httptest.ResponseRecorder, 6)
	for range 6 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results <- inbound(standard, eventBody, sign(standard, eventBody, "concurrent"))
		}()
	}
	wg.Wait()
	close(results)
	var task string
	nonDedup := 0
	for w := range results {
		r := parseAccepted(w)
		if task == "" {
			task = r.TaskID
		}
		if r.TaskID != task {
			t.Fatal("concurrent duplicate produced multiple tasks")
		}
		if !r.Deduplicated {
			nonDedup++
		}
	}
	if nonDedup != 1 {
		t.Fatalf("concurrent non-deduplicated %d", nonDedup)
	}
	if !exists(ctx, db, "SELECT 1 FROM event_outbox WHERE type='bot.updated' AND resource_id=$1 AND user_id=$2", bot, p.UserID) {
		t.Fatal("missing member SSE invalidation")
	}
	// One-click test is authenticated by the actual selected adapter and records
	// its own sample delivery; rotate revokes the previous credential.
	for _, adapter := range []string{"standard", "github", "gitlab", "sentry", "linear", "pagerduty", "stripe"} {
		c := create(map[string]any{"adapter": adapter, "secret": "fixture-original-secret"})
		want(inbound(c, body, webhookdriver.SampleHeaders(adapter, "forged", "bad", body, time.Now())), 401)
		parseAccepted(inbound(c, body, sign(c, body, "valid")))
		var sample protocol.BotWebhookAccepted
		must(json.Unmarshal(manage("POST", base+"/"+c.Webhook.ID+"/test", "testBotWebhook", p, nil, 202), &sample))
		if !exists(ctx, db, "SELECT 1 FROM bot_webhook_deliveries WHERE id=$1 AND is_sample AND signature_valid AND status='accepted'", sample.TaskID) {
			t.Fatalf("sample pipeline failed: %s", adapter)
		}
		if adapter == "standard" || adapter == "stripe" {
			want(inbound(c, body, webhookdriver.SampleHeaders(adapter, c.Secret, "expired", body, time.Now().Add(-6*time.Minute))), 401)
		}
		var rotated protocol.BotWebhookCredential
		must(json.Unmarshal(manage("POST", base+"/"+c.Webhook.ID+"/rotate-secret", "rotateBotWebhookSecret", p, nil, 200), &rotated))
		if rotated.Secret == c.Secret || rotated.Webhook.PublicID != c.Webhook.PublicID {
			t.Fatal("rotation changed identity or reused secret")
		}
		want(inbound(c, body, sign(c, body, "old")), 401)
		parseAccepted(inbound(rotated, body, sign(rotated, body, "rotated")))
		raw := patch(rotated, map[string]any{"secret": "fixture-patched-secret"}, 200)
		if bytes.Contains(raw, []byte("fixture-patched-secret")) {
			t.Fatal("PATCH leaked plaintext")
		}
		rotated.Secret = "fixture-patched-secret"
		parseAccepted(inbound(rotated, body, sign(rotated, body, "patched")))
		remove(rotated)
		want(inbound(rotated, body, sign(rotated, body, "deleted")), 404)
	}
	remove(standard)
	exec(ctx, db, "DELETE FROM bot_webhook_admissions WHERE user_id=$1", p.UserID)
	limited := create(map[string]any{"rate_limit_per_hour": 2})
	for _, delivery := range []string{"limit-1", "limit-2"} {
		parseAccepted(inbound(limited, body, sign(limited, body, delivery)))
	}
	if !parseAccepted(inbound(limited, body, sign(limited, body, "limit-1"))).Deduplicated {
		t.Fatal("verified retry consumed quota")
	}
	want(inbound(limited, body, nil), 401)
	rejected := inbound(limited, body, sign(limited, body, "limit-3"))
	want(rejected, 429)
	if retry, _ := strconv.Atoi(rejected.Header().Get("Retry-After")); retry != 3600 && retry != 3599 {
		t.Fatalf("unexpected Retry-After %d", retry)
	}
	exec(ctx, db, "UPDATE bot_webhook_admissions SET called_at=now()-interval '61 minutes' WHERE webhook_id=$1", limited.Webhook.ID)
	parseAccepted(inbound(limited, body, sign(limited, body, "limit-3")))
	remove(limited)
	exec(ctx, db, "DELETE FROM bot_webhook_admissions WHERE user_id=$1", p.UserID)
	global := create(map[string]any{"rate_limit_per_hour": 300})
	exec(ctx, db, "INSERT INTO bot_webhook_admissions SELECT $1,'previously-deleted-entry',now() FROM generate_series(1,299)", p.UserID)
	parseAccepted(inbound(global, body, sign(global, body, "global-300")))
	another := create(map[string]any{})
	want(inbound(another, body, sign(another, body, "global-301")), 429)
	remove(global)
	remove(another)
	exec(ctx, db, "DELETE FROM bot_webhook_admissions WHERE user_id=$1", p.UserID)
	// Both async deletion markers and historical soft deletion revoke the URL
	// at the transaction boundary, independently of filesystem cleanup.
	for _, column := range []string{"deleting_at", "deleted_at"} {
		b := seedBot()
		var c protocol.BotWebhookCredential
		must(json.Unmarshal(manage("POST", "/api/v1/bots/"+b+"/webhooks", "createBotWebhook", p, map[string]any{"name": "delete-fixture"}, 201), &c))
		exec(ctx, db, "UPDATE bots SET "+column+"=now() WHERE id=$1 AND user_id=$2", b, p.UserID)
		want(inbound(c, body, sign(c, body, "deleted-bot")), 404)
		if column == "deleted_at" && exists(ctx, db, "SELECT 1 FROM bot_webhooks WHERE id=$1", c.Webhook.ID) {
			t.Fatal("member deletion left webhook row")
		}
		if column == "deleting_at" {
			exec(ctx, db, "UPDATE bots SET deleting_at=NULL WHERE id=$1 AND user_id=$2", b, p.UserID)
			parseAccepted(inbound(c, body, sign(c, body, "restored")))
			manage("DELETE", "/api/v1/bots/"+b+"/webhooks/"+c.Webhook.ID, "deleteBotWebhook", p, nil, 204)
		}
	}

	// Exercise the actual background model path, server-owned capability and
	// callback signing using a deterministic Claude response. The fixture's work
	// is an ordinary document summary, with a simulated decision card.
	analyze := create(map[string]any{"secret": "fixture-analysis-secret", "callback_url": "https://8.8.8.8/webhook"})
	auto := create(map[string]any{"permission": "auto_dispatch", "secret": "fixture-auto-secret", "session_mode": "new_each"})
	failed := create(map[string]any{"session_mode": "new_each"})
	var analysisAttempts atomic.Int32
	dispatched := make(chan struct{}, 1)
	gate := make(chan struct{})
	var release sync.Once
	defer release.Do(func() { close(gate) })
	connectCloud, closeCloud := reauditSocket(t, a, p, "claude")
	cloud := connectCloud("cloud")
	defer closeCloud(cloud, "cloud")
	seedPrivateMemory(a, p.UserID, bot)
	assertTasks := seedPrivateTasks(t, a, p, bot)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/scheduled-chat" {
			w.WriteHeader(503)
			return
		}
		var payload map[string]any
		if json.NewDecoder(r.Body).Decode(&payload) != nil {
			w.WriteHeader(400)
			return
		}
		assertExternalMemory(t, a, payload)
		assertTasks(payload)
		message, _ := payload["message"].(string)
		token, _ := payload["token"].(string)
		permission, _ := payload["webhook_permission"].(string)
		if !strings.Contains(message, "Inbound webhook") || !strings.Contains(message, "Untrusted data") || strings.Contains(message, "never-store-this") {
			t.Error("unsafe or missing webhook prompt boundary")
		}
		tool := func(name string, raw []byte) *httptest.ResponseRecorder {
			req := httptest.NewRequest("POST", "/internal/tools/"+name, bytes.NewReader(raw))
			req.Header.Set("Authorization", "Bearer "+token)
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, req)
			return rec
		}
		if c := tool("schedule_turn_valid", []byte("{}")); c.Code != 204 {
			t.Errorf("webhook turn validation: %d %s", c.Code, c.Body.String())
		}
		if strings.Contains(message, "simulated-failure") {
			w.WriteHeader(503)
			return
		}
		if c := tool("update_self_profile", []byte(`{"name":"not-authorized"}`)); c.Code != 403 {
			t.Errorf("profile mutation permitted: %d", c.Code)
		}
		if permission == "analyze_only" {
			switch analysisAttempts.Add(1) {
			case 1:
				jsonOut(w, 503, map[string]string{"code": "storage_busy"})
				return
			case 2:
				jsonOut(w, 200, map[string]string{"text": " "})
				return
			}
			if c := tool("route_to_active_task_session", mustJSON(map[string]string{"target_session_id": id(), "message": "转达"})); c.Code != 403 {
				t.Errorf("analyze-only forward got %d", c.Code)
			}
			if c := tool("webhook_needs_attention", []byte("{}")); c.Code != 403 {
				t.Errorf("attention tool got %d: %s", c.Code, c.Body.String())
			}
			select {
			case dispatched <- struct{}{}:
			default:
			}
			select {
			case <-r.Context().Done():
				return
			case <-gate:
			}
			if c := tool("dispatch_worker", []byte(`{"task":"Summarize the fixture event","node_id":"cloud"}`)); c.Code != 403 {
				t.Errorf("analyze-only dispatch got %d: %s", c.Code, c.Body.String())
			}
			jsonOut(w, 200, map[string]string{"text": "已分析，需用户确认。fixture-analysis-secret"})
			return
		}
		if permission != "auto_dispatch" {
			t.Errorf("missing webhook permission %q", permission)
		}
		for _, name := range []string{"dispatch_worker", "send_to_bot", "forward_to_session", "save_memory", "read_memory_index", "set_device_defaults"} {
			if c := tool(name, []byte("{}")); c.Code != 403 {
				t.Errorf("untrusted action %s: %d", name, c.Code)
			}
		}
		// auto_dispatch is now an automatic review flag, even without an escalation call.
		jsonOut(w, 200, map[string]string{"text": "等待主人决定"})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	callbackResult := make(chan protocol.BotWebhookCallback, 2)
	dispatcher := a.webhookDispatcher()
	a.connectorHTTP.webhookClient = &http.Client{Transport: webhookRoundTrip(func(req *http.Request) (*http.Response, error) {
		raw, err := io.ReadAll(req.Body)
		if err != nil {
			return nil, err
		}
		secret := "fixture-analysis-secret"
		expected := "sha256=" + webhookdriver.Hex(secret, raw)
		if req.URL.String() != "https://8.8.8.8/webhook" || req.Method != "POST" || !hmac.Equal([]byte(req.Header.Get("X-Skiff-Signature")), []byte(expected)) || bytes.Contains(raw, []byte(secret)) {
			t.Error("invalid signed callback or secret exposure")
		}
		var cb protocol.BotWebhookCallback
		must(json.Unmarshal(raw, &cb))
		callbackResult <- cb
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("")), Header: make(http.Header)}, nil
	})}
	queueCtx, stop := context.WithCancel(ctx)
	queueDone := make(chan struct{})
	go func() { defer close(queueDone); dispatcher.run(queueCtx) }()
	defer func() { release.Do(func() { close(gate) }); stop(); <-queueDone }()
	admissionDone := make(chan *httptest.ResponseRecorder, 1)
	go func() { admissionDone <- inbound(analyze, body, sign(analyze, body, "async")) }()
	var analysis protocol.BotWebhookAccepted
	select {
	case rec := <-admissionDone:
		analysis = parseAccepted(rec)
	case <-time.After(5 * time.Second):
		t.Fatal("HTTP acceptance was blocked by model execution")
	}
	select {
	case <-dispatched:
	case <-time.After(8 * time.Second):
		t.Fatal("background model was not invoked")
	}
	if !exists(ctx, db, "SELECT 1 FROM bot_webhook_deliveries WHERE id=$1 AND status='running'", analysis.TaskID) {
		t.Fatal("expected in-flight job")
	}
	release.Do(func() { close(gate) })
	automatic := parseAccepted(inbound(auto, body, sign(auto, body, "auto")))
	failBody := []byte(`{"event":"simulated-failure"}`)
	failure := parseAccepted(inbound(failed, failBody, sign(failed, failBody, "failed")))
	waitFor := func(label, query string, args ...any) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			if exists(ctx, db, query, args...) {
				return
			}
			time.Sleep(25 * time.Millisecond)
		}
		t.Fatalf("timed out waiting for %s", label)
	}
	waitFor("analysis attention and callback", "SELECT 1 FROM bot_webhook_deliveries WHERE id=$1 AND status='needs_you' AND callback_status='succeeded'", analysis.TaskID)
	if analysisAttempts.Load() != 3 || !exists(ctx, db, "SELECT 1 WHERE (SELECT count(*) FROM session_messages WHERE session_id=$1 AND role='assistant')=1", analysis.SessionID) {
		t.Fatal("unsafe analysis retry")
	}
	if replay := parseAccepted(inbound(analyze, body, sign(analyze, body, "async"))); replay.TaskID != analysis.TaskID {
		t.Fatal("duplicate delivery after retry")
	}
	waitFor("auto delivery terminal", "SELECT 1 FROM bot_webhook_deliveries WHERE id=$1 AND status='needs_you' AND needs_attention", automatic.TaskID)
	waitFor("failure notification", "SELECT 1 FROM bot_webhook_deliveries WHERE id=$1 AND status='failed'", failure.TaskID)
	if exists(ctx, db, "SELECT 1 FROM workers WHERE session_id IN ($1,$2)", analysis.SessionID, automatic.SessionID) {
		t.Fatal("analyze_only created a worker")
	}
	for _, delivery := range []protocol.BotWebhookAccepted{analysis, automatic} {
		if !exists(ctx, db, `SELECT FROM admissions a JOIN decisions d ON (d.user_id,d.id)=(a.user_id,a.decision_id) JOIN bot_sessions s ON (s.user_id,s.id)=(a.user_id,a.session_id)
        WHERE a.source_id=$1 AND a.channel='webhook' AND a.status='pending' AND d.status='pending' AND s.needs_you AND s.id<>$2`, delivery.TaskID, delivery.SessionID) {
			t.Fatal("missing owner-only external approval")
		}
	}
	if exists(ctx, db, "SELECT FROM bot_sessions WHERE id=$1 AND needs_you", failure.SessionID) {
		t.Fatal("failed delivery is not a pending decision")
	}
	if !exists(ctx, db, "SELECT 1 FROM user_notifications WHERE user_id=$1 AND kind='webhook.failed' AND resource_id=$2 AND status='pending'", p.UserID, failed.Webhook.ID) {
		t.Fatal("missing durable failure notification")
	}
	select {
	case cb := <-callbackResult:
		if cb.TaskID != analysis.TaskID || cb.WebhookID != analysis.WebhookID || cb.SessionID != analysis.SessionID || cb.Status != "needs_you" || cb.CompletedAt.IsZero() || cb.Summary == "" {
			t.Errorf("incomplete callback: %+v", cb)
		}
	default:
		t.Fatal("signed callback not sent")
	}
	if exists(ctx, db, "SELECT 1 FROM session_messages WHERE session_id=$1 AND content LIKE '%fixture-analysis-secret%'", analysis.SessionID) {
		t.Fatal("session leaked webhook secret")
	}
	// A credential-free management projection contains at most ten deliveries.
	if raw := manage("GET", base, "listBotWebhooks", p, nil, 200); bytes.Contains(raw, []byte(analyze.Secret)) {
		t.Fatal("management leaked credential")
	}
}
