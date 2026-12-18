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
	base := "/api/v1/bots/" + bot + "/connectors"
	create := func(extra map[string]any) connectorView {
		t.Helper()
		extra["name"], extra["kind"], extra["enabled"], extra["inbound_enabled"] = "fixture", "webhook", true, true
		var c connectorView
		must(json.Unmarshal(manage("POST", base, "createBotConnector", p, extra, 201), &c))
		if c.InboundSecret == "" || !strings.HasPrefix(c.Config["public_id"].(string), "wh_") || !strings.HasSuffix(c.Config["inbound_url"].(string), c.Config["public_id"].(string)) {
			t.Fatal("bad credential response")
		}
		return c
	}
	patch := func(c connectorView, extra map[string]any, code int) []byte {
		return manage("PATCH", base+"/"+c.ID, "updateBotConnector", p, extra, code)
	}
	remove := func(c connectorView) {
		manage("DELETE", base+"/"+c.ID, "deleteBotConnector", p, nil, 204)
	}
	body := []byte(`{"event":"fixture","password":"never-store-this","nested":{"token":"private-token"}}`)
	inbound := func(c connectorView, raw []byte, hdr http.Header) *httptest.ResponseRecorder {
		return request("POST", "/api/v1/webhooks/inbound/"+c.Config["public_id"].(string), "", actor{}, raw, hdr, "127.0.0.1:1234")
	}
	sign := func(c connectorView, raw []byte, delivery string) http.Header {
		return webhookdriver.SampleHeaders(c.Config["adapter"].(string), c.InboundSecret, delivery, raw, time.Now())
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

	manage("POST", base, "createBotConnector", p, map[string]any{"kind": "webhook", "inbound_enabled": true, "name": "ssrf", "target_url": "https://127.0.0.1"}, 400)
	standard := create(map[string]any{"rate_limit_per_hour": 300})
	manage("POST", base+"/"+standard.ID+"/rotate-secret", "rotateBotConnectorSecret", p, map[string]any{"inbound_secret": "tiny"}, 400)
	if !strings.HasPrefix(standard.InboundSecret, "whsec_") || len(standard.InboundSecret) != 38 || standard.Config["permission"] != "analyze_only" || standard.Config["session_mode"] != "reuse" || !standard.Enabled {
		t.Fatal("bad defaults")
	}
	var cipher string
	must(db.QueryRowContext(ctx, "SELECT inbound_secret_ciphertext FROM connectors WHERE id=$1", standard.ID).Scan(&cipher))
	if cipher == standard.InboundSecret || a.decrypt(cipher) != standard.InboundSecret {
		t.Fatal("unsafe credential storage")
	}
	for _, op := range []string{"listBotConnectors", "workspaceSnapshot"} {
		path := base
		if op == "workspaceSnapshot" {
			path = "/api/v1/workspace"
		}
		raw := manage("GET", path, op, p, nil, 200)
		if bytes.Contains(raw, []byte(standard.InboundSecret)) || bytes.Contains(raw, []byte(cipher)) || !bytes.Contains(raw, []byte(standard.Config["public_id"].(string))) {
			t.Fatalf("credential exposure or missing summary in %s", op)
		}
	}
	manage("GET", base, "listBotConnectors", other, nil, 404)
	manage("PATCH", base+"/"+standard.ID, "updateBotConnector", other, map[string]any{"enabled": false}, 404)
	want(request("POST", "/api/v1/webhooks/inbound/"+standard.Config["public_id"].(string), "", actor{}, body, sign(standard, body, "bad-gateway"), "127.0.0.2:1234"), 401)
	want(inbound(connectorView{Config: map[string]any{"public_id": "wh_missing"}}, body, nil), 404)
	want(inbound(standard, make([]byte, (1<<20)+1), nil), 413)
	want(inbound(standard, body, http.Header{"X-Webhook-Token": {"bad"}}), 401)
	if !exists(ctx, db, "SELECT 1 FROM connectors WHERE id=$1 AND last_status='rejected_signature' AND NOT last_signature_valid", standard.ID) {
		t.Fatal("missing failed signature status")
	}
	patch(standard, map[string]any{"enabled": false}, 200)
	want(inbound(standard, body, sign(standard, body, "disabled")), 403)
	manage("POST", base+"/"+standard.ID+"/test?sample=true", "testBotConnector", p, nil, 403)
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
		c := create(map[string]any{"adapter": adapter})
		want(inbound(c, body, webhookdriver.SampleHeaders(adapter, "forged", "bad", body, time.Now())), 401)
		parseAccepted(inbound(c, body, sign(c, body, "valid")))
		var sample protocol.BotWebhookAccepted
		must(json.Unmarshal(manage("POST", base+"/"+c.ID+"/test?sample=true", "testBotConnector", p, nil, 202), &sample))
		if !exists(ctx, db, "SELECT 1 FROM bot_webhook_deliveries WHERE id=$1 AND is_sample AND signature_valid AND status='succeeded' AND admission_id IS NULL AND callback_status=''", sample.TaskID) {
			t.Fatalf("sample pipeline failed: %s", adapter)
		}
		if adapter == "standard" || adapter == "stripe" {
			want(inbound(c, body, webhookdriver.SampleHeaders(adapter, c.InboundSecret, "expired", body, time.Now().Add(-6*time.Minute))), 401)
		}
		var rotated connectorView
		must(json.Unmarshal(manage("POST", base+"/"+c.ID+"/rotate-secret", "rotateBotConnectorSecret", p, nil, 200), &rotated))
		if rotated.InboundSecret == c.InboundSecret || rotated.Config["public_id"].(string) != c.Config["public_id"].(string) {
			t.Fatal("rotation changed identity or reused secret")
		}
		want(inbound(c, body, sign(c, body, "old")), 401)
		parseAccepted(inbound(rotated, body, sign(rotated, body, "rotated")))
		raw := manage("POST", base+"/"+rotated.ID+"/rotate-secret", "rotateBotConnectorSecret", p, map[string]any{"inbound_secret": "fixture-patched-secret"}, 200)
		must(json.Unmarshal(raw, &rotated))
		parseAccepted(inbound(rotated, body, sign(rotated, body, "patched")))
		remove(rotated)
		want(inbound(rotated, body, sign(rotated, body, "deleted")), 404)
	}
	remove(standard)
	exec(ctx, db, "DELETE FROM bot_webhook_admissions WHERE user_id=$1", p.UserID)
	judged := create(map[string]any{"trust_mode": botJudged})
	patch(judged, map[string]any{"trust_mode": fullTrust}, 400)
	automaticRequest := parseAccepted(inbound(judged, body, sign(judged, body, "strong")))
	if !exists(ctx, db, "SELECT FROM admissions WHERE source_id=$1 AND status='active' AND decision_id IS NULL AND scope_json->>'mode'='bot_judged'", automaticRequest.TaskID) {
		t.Fatal("signed unique event did not enter bounded judgment")
	}
	want(inbound(judged, eventBody, sign(judged, eventBody, "strong")), 409)
	patch(judged, map[string]any{"trust_mode": requireApproval}, 200)
	if exists(ctx, db, "SELECT FROM live_ingress g JOIN admissions r ON r.id=g.root_id WHERE r.source_id=$1", automaticRequest.TaskID) {
		t.Fatal("stale webhook grant")
	}
	a.settleIngress(ctx)
	remove(judged)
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
	exec(ctx, db, "UPDATE bot_webhook_admissions SET called_at=now()-interval '61 minutes' WHERE webhook_id=$1", limited.ID)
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
		var c connectorView
		must(json.Unmarshal(manage("POST", "/api/v1/bots/"+b+"/connectors", "createBotConnector", p, map[string]any{"kind": "webhook", "inbound_enabled": true, "enabled": true, "name": "delete-fixture"}, 201), &c))
		exec(ctx, db, "UPDATE bots SET "+column+"=now() WHERE id=$1 AND user_id=$2", b, p.UserID)
		want(inbound(c, body, sign(c, body, "deleted-bot")), 404)
		if column == "deleted_at" && exists(ctx, db, "SELECT 1 FROM connectors WHERE id=$1", c.ID) {
			t.Fatal("member deletion left webhook row")
		}
		if column == "deleting_at" {
			exec(ctx, db, "UPDATE bots SET deleting_at=NULL WHERE id=$1 AND user_id=$2", b, p.UserID)
			parseAccepted(inbound(c, body, sign(c, body, "restored")))
			manage("DELETE", "/api/v1/bots/"+b+"/connectors/"+c.ID, "deleteBotConnector", p, nil, 204)
		}
	}

	analyze := create(map[string]any{"signing_header": "X-Skiff-Signature", "outbound_secret": "fixture-analysis-secret", "outbound_enabled": true, "reply_callback": true, "target_url": "https://8.8.8.8/webhook"})
	auto := create(map[string]any{"permission": "auto_dispatch"})
	analysis := parseAccepted(inbound(analyze, body, sign(analyze, body, "async")))
	automatic := parseAccepted(inbound(auto, body, sign(auto, body, "async")))
	for _, d := range []protocol.BotWebhookAccepted{analysis, automatic} {
		if !exists(ctx, db, `SELECT FROM admissions a JOIN decisions d ON d.id=a.decision_id JOIN bot_webhook_deliveries w ON w.admission_id=a.id WHERE a.source_id=$1 AND a.session_id<>$2 AND d.status='pending' AND w.status='waiting' AND w.completed_at IS NULL AND w.callback_status=''`, d.TaskID, d.SessionID) {
			t.Fatal("legacy mode bypassed approval")
		}
	}
	want(inbound(auto, eventBody, sign(auto, eventBody, "async")), 409)
	if a.foregroundDispatcher().claim(ctx) != nil {
		t.Fatal("premature turn")
	}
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
	var session, taskID, decision, key string
	must(db.QueryRow("SELECT session_id,task_id,decision_id,id FROM admissions WHERE source_id=$1", analysis.TaskID).Scan(&session, &taskID, &decision, &key))
	manage("POST", "/api/v1/sessions/"+session+"/approvals/"+key, "answerApproval", p, map[string]any{"task_id": taskID, "activity_id": decision, "decision": "allow"}, 200)
	j := a.collaborationDispatcher().claim(ctx)
	if j == nil || !a.collaborationDispatcher().saveOutcome(j, chatModelReply{Text: "private result"}, nil) {
		t.Fatal("missing grant")
	}
	a.settleIngress(ctx)
	if !dispatcher.workCallback(ctx) || dispatcher.workCallback(ctx) {
		t.Fatal("expected exactly one callback")
	}
	select {
	case cb := <-callbackResult:
		if cb.TaskID != analysis.TaskID || cb.WebhookID != analysis.WebhookID || cb.SessionID != analysis.SessionID || cb.Status != "succeeded" || strings.Contains(cb.Reply, "private") || cb.CompletedAt.IsZero() || cb.Summary == "" {
			t.Errorf("incomplete callback: %+v", cb)
		}
	default:
		t.Fatal("signed callback not sent")
	}
	if exists(ctx, db, "SELECT 1 FROM session_messages WHERE session_id=$1 AND content LIKE '%fixture-analysis-secret%'", analysis.SessionID) {
		t.Fatal("session leaked webhook secret")
	}
	for _, how := range []string{"done", "cancel", "rotate"} {
		delivery := parseAccepted(inbound(analyze, body, sign(analyze, body, how)))
		finishIngressFixture(t, a, ctx, p, delivery.TaskID, how)
		if dispatcher.workCallback(ctx) != (how == "done") || dispatcher.workCallback(ctx) {
			t.Fatalf("wrong callback count for %s", how)
		}
		if how == "done" {
			select {
			case cb := <-callbackResult:
				if cb.TaskID != delivery.TaskID || cb.Status != "succeeded" || !strings.Contains(cb.Reply, "T-") {
					t.Error("wrong explicit conclusion")
				}
			default:
				t.Fatal("lost callback")
			}
		}
	}
	// A credential-free management projection contains at most ten deliveries.
	if raw := manage("GET", base, "listBotConnectors", p, nil, 200); bytes.Contains(raw, []byte(analyze.InboundSecret)) {
		t.Fatal("management leaked credential")
	}
}
