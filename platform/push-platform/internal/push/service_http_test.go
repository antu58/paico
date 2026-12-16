package push

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	pcrypto "github.com/antu58/paico/platform/push-platform/internal/crypto"
)

type stubProvider struct {
	ch      Channel
	mu      sync.Mutex
	calls   []ProviderSendRequest
	handler func(req ProviderSendRequest) ProviderResult
}

func (s *stubProvider) Channel() Channel { return s.ch }

func (s *stubProvider) Send(_ context.Context, req ProviderSendRequest) ProviderResult {
	s.mu.Lock()
	s.calls = append(s.calls, req)
	fn := s.handler
	s.mu.Unlock()
	if fn != nil {
		return fn(req)
	}
	return ProviderResult{ProviderMessageID: "stub-" + req.Delivery.DeliveryID}
}

func (s *stubProvider) callCount() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.calls)
}

type testHarness struct {
	store    Store
	service  *Service
	server   *httptest.Server
	k8sMock  *httptest.Server
	clockMu  sync.Mutex
	now      time.Time
	apnsStub *stubProvider
	fcmStub  *stubProvider
}

func newTestHarness(t *testing.T, store Store) *testHarness {
	t.Helper()
	h := &testHarness{
		store: store,
		now:   time.Date(2026, 12, 9, 12, 0, 0, 0, time.UTC),
	}
	clock := func() time.Time {
		h.clockMu.Lock()
		defer h.clockMu.Unlock()
		return h.now
	}

	h.k8sMock = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body struct {
			Spec struct {
				Token string `json:"token"`
			} `json:"spec"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body.Spec.Token == "valid-skiff-sa-token" {
			_, _ = w.Write([]byte(`{"status":{"authenticated":true,"user":{"username":"system:serviceaccount:skiff:skiff-api"}}}`))
			return
		}
		_, _ = w.Write([]byte(`{"status":{"authenticated":false}}`))
	}))
	t.Cleanup(h.k8sMock.Close)

	cipher, err := pcrypto.NewMasterCipher("test-master-key-for-push-platform-suite")
	if err != nil {
		t.Fatalf("NewMasterCipher: %v", err)
	}
	h.apnsStub = &stubProvider{ch: ChannelAPNs}
	h.fcmStub = &stubProvider{ch: ChannelFCM}
	reg := NewProviderRegistry(h.apnsStub, h.fcmStub)

	h.service = NewService(store, cipher, reg, Config{
		DefaultTTL:            time.Hour,
		DefaultSuppressWindow: 30 * time.Second,
		MaxRetryAttempts:      3,
		InitialRetryBackoff:   10 * time.Second,
		MaxRetryBackoff:       time.Minute,
		Clock:                 clock,
	})

	cidrs, _ := ParseCIDRs("127.0.0.1/32,::1/128")
	auth := NewAuthenticator(AuthConfig{
		TrustedGatewayCIDRs: cidrs,
		IdentityIssuer:      "https://identity.test",
		ServiceTokens:       ParseAppBindings("static-skiff-token=skiff;static-wildcard=*"),
		K8sTokenReviewURL:   h.k8sMock.URL,
		ServiceAppBindings:  ParseAppBindings("system:serviceaccount:skiff:skiff-api=skiff"),
		Clock:               clock,
	}, store)

	httpServer := &HTTPServer{Service: h.service, Auth: auth}
	h.server = httptest.NewServer(httpServer.Handler())
	t.Cleanup(h.server.Close)
	return h
}

func (h *testHarness) advance(d time.Duration) {
	h.clockMu.Lock()
	defer h.clockMu.Unlock()
	h.now = h.now.Add(d)
}

func (h *testHarness) doJSON(t *testing.T, method, path string, body any, headers map[string]string) (*http.Response, []byte) {
	t.Helper()
	var reader io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		reader = bytes.NewReader(b)
	}
	req, err := http.NewRequest(method, h.server.URL+path, reader)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	req.Header.Set("Content-Type", "application/json")
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("do request %s %s: %v", method, path, err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	return resp, raw
}

func adminHeaders() map[string]string {
	return map[string]string{
		"X-Gateway-Authenticated": "true",
		"X-Gateway-Issuer":        "https://identity.test",
		"X-Gateway-User-Id":       "admin-1",
		"X-User-Is-Admin":         "true",
	}
}

func userHeaders(userID string) map[string]string {
	return map[string]string{
		"X-Gateway-Authenticated": "true",
		"X-Gateway-Issuer":        "https://identity.test",
		"X-Gateway-User-Id":       userID,
	}
}

func runCoreFlowSuite(t *testing.T, store Store) {
	h := newTestHarness(t, store)

	// 1. Auth boundaries: non-admin denied 403, readonly admin denied write 403, missing user 401.
	resp, _ := h.doJSON(t, http.MethodGet, "/v1/admin/apps", nil, userHeaders("user-plain"))
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for non-admin on /v1/admin/apps, got %d", resp.StatusCode)
	}
	resp, _ = h.doJSON(t, http.MethodPost, "/v1/admin/apps", map[string]any{"app_id": "skiff", "name": "Skiff"}, map[string]string{
		"X-Gateway-Authenticated": "true",
		"X-Gateway-Issuer":        "https://identity.test",
		"X-Gateway-User-Id":       "viewer-1",
		"X-Gateway-Scopes":        "admin:read",
	})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for readonly admin creating app, got %d", resp.StatusCode)
	}
	resp, _ = h.doJSON(t, http.MethodPost, "/v1/devices/register", map[string]any{"app_id": "skiff"}, map[string]string{})
	if resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 for unauthenticated device register, got %d", resp.StatusCode)
	}

	// 2. Create two apps: skiff and example-app.
	resp, raw := h.doJSON(t, http.MethodPost, "/v1/admin/apps", map[string]any{"app_id": "skiff", "name": "PaiCo"}, adminHeaders())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create skiff app failed (%d): %s", resp.StatusCode, raw)
	}
	var skiffCreated AppWithSecret
	_ = json.Unmarshal(raw, &skiffCreated)
	if !strings.HasPrefix(skiffCreated.ServiceKey, "nbp_") {
		t.Fatalf("expected plaintext service key on create, got %+v", skiffCreated)
	}

	resp, raw = h.doJSON(t, http.MethodPost, "/v1/admin/apps", map[string]any{"app_id": "example-app", "name": "example-app"}, adminHeaders())
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("create example-app app failed (%d): %s", resp.StatusCode, raw)
	}

	// 3. Configure APNs & FCM encrypted credentials and verify secrets are never leaked in responses.
	resp, raw = h.doJSON(t, http.MethodPut, "/v1/admin/apps/skiff/channels/apns", map[string]any{
		"enabled":     true,
		"environment": "production",
		"public_config": map[string]any{
			"bundle_id": "com.paico.app",
			"team_id":   "TEAM123",
			"key_id":    "KEY123",
		},
		"credentials": map[string]string{
			"private_key_p8": "SUPER-SECRET-P8-CONTENT",
		},
	}, adminHeaders())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upsert apns channel failed (%d): %s", resp.StatusCode, raw)
	}
	if strings.Contains(string(raw), "SUPER-SECRET-P8-CONTENT") {
		t.Fatal("PUT channel response leaked plaintext secret!")
	}
	resp, raw = h.doJSON(t, http.MethodGet, "/v1/admin/apps/skiff/channels", nil, adminHeaders())
	if resp.StatusCode != http.StatusOK || strings.Contains(string(raw), "SUPER-SECRET-P8-CONTENT") {
		t.Fatalf("GET channels leaked secret or failed (%d): %s", resp.StatusCode, raw)
	}

	resp, _ = h.doJSON(t, http.MethodPut, "/v1/admin/apps/skiff/channels/fcm", map[string]any{
		"enabled":       true,
		"environment":   "production",
		"public_config": map[string]any{"project_id": "paico-example"},
		"credentials":   map[string]string{"service_account_json": `{"private_key":"secret-fcm"}`},
	}, adminHeaders())
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upsert fcm channel failed: %d", resp.StatusCode)
	}

	// 4. Register device for user-A, then rebind same (app_id, device_id, channel) to user-B (account switch).
	resp, _ = h.doJSON(t, http.MethodPost, "/v1/devices/register", map[string]any{
		"app_id":     "skiff",
		"device_id":  "iphone-shared",
		"platform":   "ios",
		"vendor":     "apple",
		"channel":    "apns",
		"push_token": "tok_shared_iphone",
	}, userHeaders("user-A"))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register user-A device failed: %d", resp.StatusCode)
	}
	resp, _ = h.doJSON(t, http.MethodPost, "/v1/devices/register", map[string]any{
		"app_id":     "skiff",
		"device_id":  "iphone-shared",
		"platform":   "ios",
		"vendor":     "apple",
		"channel":    "apns",
		"push_token": "tok_shared_iphone",
		"locale":     "en_US",
	}, userHeaders("user-B"))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("rebind user-B device failed: %d", resp.StatusCode)
	}

	// Sending to user-A should have 0 deliveries because device was rebound to user-B!
	resp, raw = h.doJSON(t, http.MethodPost, "/v1/messages", map[string]any{
		"app_id":   "skiff",
		"user_ids": []string{"user-A"},
		"title":    "Only for A",
		"body":     "Should not reach B",
	}, map[string]string{"X-Push-App-Key": skiffCreated.ServiceKey})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("send to user-A failed (%d): %s", resp.StatusCode, raw)
	}
	var msgA MessageResponse
	_ = json.Unmarshal(raw, &msgA)
	if msgA.Summary.Total != 0 {
		t.Fatalf("expected 0 deliveries for old user-A after account switch, got %d", msgA.Summary.Total)
	}

	// 5. Cross-app isolation: skiff app key CANNOT send to example-app or read other app's messages.
	resp, _ = h.doJSON(t, http.MethodPost, "/v1/messages", map[string]any{
		"app_id":   "example-app",
		"user_ids": []string{"user-B"},
		"title":    "Cross-app attempt",
		"body":     "Denied",
	}, map[string]string{"X-Push-App-Key": skiffCreated.ServiceKey})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for cross-app push with skiff app key, got %d", resp.StatusCode)
	}

	// 6. K8s TokenReview auth succeeds for skiff and fails 403 for example-app.
	resp, _ = h.doJSON(t, http.MethodPost, "/v1/messages", map[string]any{
		"app_id":   "example-app",
		"user_ids": []string{"user-B"},
		"title":    "K8s cross-app",
		"body":     "Denied",
	}, map[string]string{"Authorization": "Kubernetes valid-skiff-sa-token"})
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("expected 403 for k8s SA bound only to skiff pushing to example-app, got %d", resp.StatusCode)
	}

	// 7. Idempotency: identical key+payload replays 200; identical key+different payload returns 409.
	msgPayload := map[string]any{
		"app_id":          "skiff",
		"idempotency_key": "idem-msg-001",
		"user_ids":        []string{"user-B"},
		"title":           "新消息",
		"body":            "你好 B",
		"template_vars":   map[string]string{"locale.en.title": "Notification", "locale.en.body": "Hello", "locale.zh.title": "新消息", "locale.zh.body": "你好"},
		"deep_link":       "skiff://dm/1",
	}
	resp, raw = h.doJSON(t, http.MethodPost, "/v1/messages", msgPayload, map[string]string{"Authorization": "Kubernetes valid-skiff-sa-token"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("expected 201 for first idempotent send, got %d: %s", resp.StatusCode, raw)
	}
	var firstResp MessageResponse
	_ = json.Unmarshal(raw, &firstResp)

	resp, raw = h.doJSON(t, http.MethodPost, "/v1/messages", msgPayload, map[string]string{"Authorization": "Kubernetes valid-skiff-sa-token"})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 replay for duplicate idempotent send, got %d: %s", resp.StatusCode, raw)
	}
	var replayResp MessageResponse
	_ = json.Unmarshal(raw, &replayResp)
	if replayResp.Message.MessageID != firstResp.Message.MessageID {
		t.Fatalf("idempotent replay returned different message_id: %s vs %s", replayResp.Message.MessageID, firstResp.Message.MessageID)
	}

	msgConflict := map[string]any{
		"app_id":          "skiff",
		"idempotency_key": "idem-msg-001",
		"user_ids":        []string{"user-B"},
		"title":           "篡改的标题",
		"body":            "不同内容",
	}
	resp, _ = h.doJSON(t, http.MethodPost, "/v1/messages", msgConflict, map[string]string{"Authorization": "Kubernetes valid-skiff-sa-token"})
	if resp.StatusCode != http.StatusConflict {
		t.Fatalf("expected 409 conflict for reused idempotency key with different body, got %d", resp.StatusCode)
	}

	// Process queued delivery -> verify sent and decrypted credential passed to provider.
	n, err := h.service.ProcessBatch(context.Background(), 10)
	if err != nil || n != 1 {
		t.Fatalf("expected 1 processed delivery, got %d (err=%v)", n, err)
	}
	delivered := h.apnsStub.calls[0].Message
	if delivered.Title != "Notification" || delivered.Body != "Hello" || delivered.TemplateVars != nil {
		t.Fatal("provider received unlocalized content")
	}
	resp, raw = h.doJSON(t, http.MethodGet, "/v1/messages/"+firstResp.Message.MessageID, nil, map[string]string{"X-Push-App-Key": skiffCreated.ServiceKey})
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("GET message failed: %d", resp.StatusCode)
	}
	var gotMsg MessageResponse
	_ = json.Unmarshal(raw, &gotMsg)
	if gotMsg.Summary.Sent != 1 {
		t.Fatalf("expected 1 sent delivery, got %+v", gotMsg.Summary)
	}

	// 8. Active desktop heartbeat suppression: register desktop web_local device for user-B.
	resp, _ = h.doJSON(t, http.MethodPost, "/v1/devices/register", map[string]any{
		"app_id":    "skiff",
		"device_id": "macbook-web-1",
		"platform":  "desktop",
		"vendor":    "other",
		"channel":   "web_local",
	}, userHeaders("user-B"))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("register desktop web_local failed: %d", resp.StatusCode)
	}
	resp, _ = h.doJSON(t, http.MethodPost, "/v1/devices/macbook-web-1/heartbeat?app_id=skiff", nil, userHeaders("user-B"))
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("heartbeat failed: %d", resp.StatusCode)
	}

	// Send with suppress_if_active_platforms=["desktop","web"] -> mobile iPhone delivery MUST be suppressed!
	resp, raw = h.doJSON(t, http.MethodPost, "/v1/messages", map[string]any{
		"app_id":                       "skiff",
		"user_ids":                     []string{"user-B"},
		"title":                        "防打扰测试",
		"body":                         "桌面在线时手机不响",
		"suppress_if_active_platforms": []string{"desktop", "web"},
		"suppress_window_seconds":      30,
	}, map[string]string{"Authorization": "Bearer static-skiff-token"})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("suppressed send failed: %d: %s", resp.StatusCode, raw)
	}
	var supResp MessageResponse
	_ = json.Unmarshal(raw, &supResp)
	if supResp.Summary.Suppressed != 1 || supResp.Summary.Queued != 0 {
		t.Fatalf("expected 1 suppressed mobile delivery, got %+v", supResp.Summary)
	}

	// Advance clock past 30s window -> mobile delivery should queue normally!
	h.advance(45 * time.Second)
	resp, raw = h.doJSON(t, http.MethodPost, "/v1/messages", map[string]any{
		"app_id":                       "skiff",
		"user_ids":                     []string{"user-B"},
		"title":                        "离线恢复推送",
		"body":                         "桌面已不活跃",
		"suppress_if_active_platforms": []string{"desktop", "web"},
		"suppress_window_seconds":      30,
	}, map[string]string{"Authorization": "Bearer static-skiff-token"})
	var unsupResp MessageResponse
	_ = json.Unmarshal(raw, &unsupResp)
	if unsupResp.Summary.Queued != 1 || unsupResp.Summary.Suppressed != 0 {
		t.Fatalf("expected 1 queued delivery after suppression window expired, got %+v", unsupResp.Summary)
	}

	// 9. Backoff retry: first attempt returns Retryable -> queued with future next_retry_at -> second attempt succeeds.
	attempt := 0
	h.apnsStub.handler = func(req ProviderSendRequest) ProviderResult {
		attempt++
		if attempt == 1 {
			return ProviderResult{Retryable: true, ErrorCode: "apns_503", ErrorSummary: "transient"}
		}
		return ProviderResult{ProviderMessageID: "apns-after-retry"}
	}
	_, _ = h.service.ProcessBatch(context.Background(), 10)
	afterFirst, _ := h.service.GetMessage(context.Background(), Principal{IsAdmin: true}, unsupResp.Message.MessageID)
	if afterFirst.Summary.Queued != 1 || afterFirst.Deliveries[0].Attempt != 1 {
		t.Fatalf("expected delivery re-queued after transient failure, got %+v", afterFirst.Deliveries[0])
	}
	// Immediate process before backoff elapses should claim 0.
	n, _ = h.service.ProcessBatch(context.Background(), 10)
	if n != 0 {
		t.Fatalf("expected 0 claimed before backoff elapses, got %d", n)
	}
	h.advance(15 * time.Second)
	n, _ = h.service.ProcessBatch(context.Background(), 10)
	if n != 1 {
		t.Fatalf("expected 1 claimed after backoff elapsed, got %d", n)
	}
	afterRetry, _ := h.service.GetMessage(context.Background(), Principal{IsAdmin: true}, unsupResp.Message.MessageID)
	if afterRetry.Summary.Sent != 1 || afterRetry.Deliveries[0].ProviderMessageID != "apns-after-retry" {
		t.Fatalf("expected sent after retry, got %+v", afterRetry.Deliveries[0])
	}

	// 10. Invalid token (410 / UNREGISTERED) automatically marks device inactive so future sends skip it.
	h.apnsStub.handler = func(req ProviderSendRequest) ProviderResult {
		return ProviderResult{InvalidToken: true, ErrorCode: "apns_unregistered", ErrorSummary: "410 Unregistered"}
	}
	resp, raw = h.doJSON(t, http.MethodPost, "/v1/messages", map[string]any{
		"app_id":   "skiff",
		"user_ids": []string{"user-B"},
		"title":    "Trigger invalid",
		"body":     "410",
	}, map[string]string{"X-Push-App-Key": skiffCreated.ServiceKey})
	var invMsg MessageResponse
	_ = json.Unmarshal(raw, &invMsg)
	_, _ = h.service.ProcessBatch(context.Background(), 10)

	// Next send to user-B must have 0 targets because iphone-shared was auto-deactivated!
	resp, raw = h.doJSON(t, http.MethodPost, "/v1/messages", map[string]any{
		"app_id":   "skiff",
		"user_ids": []string{"user-B"},
		"title":    "After auto-cleanup",
		"body":     "No active mobile devices",
	}, map[string]string{"X-Push-App-Key": skiffCreated.ServiceKey})
	var postInvMsg MessageResponse
	_ = json.Unmarshal(raw, &postInvMsg)
	if postInvMsg.Summary.Total != 0 {
		t.Fatalf("expected 0 deliveries after invalid token auto-deactivation, got %d", postInvMsg.Summary.Total)
	}

	// 11. Explicit logout unregister only affects caller's own device.
	_, _ = h.doJSON(t, http.MethodPost, "/v1/devices/register", map[string]any{
		"app_id":     "skiff",
		"device_id":  "android-c-1",
		"platform":   "android",
		"vendor":     "google",
		"channel":    "fcm",
		"push_token": "fcm-c-tok",
	}, userHeaders("user-C"))
	// user-B cannot unregister user-C's device.
	resp, raw = h.doJSON(t, http.MethodDelete, "/v1/devices/android-c-1?app_id=skiff", nil, userHeaders("user-B"))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"unregistered":0`) {
		t.Fatalf("expected 0 unregistered when wrong user calls DELETE: %s", raw)
	}
	// user-C can unregister own device.
	resp, raw = h.doJSON(t, http.MethodDelete, "/v1/devices/android-c-1?app_id=skiff", nil, userHeaders("user-C"))
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(raw), `"unregistered":1`) {
		t.Fatalf("expected 1 unregistered when owner calls DELETE: %s", raw)
	}
}

func TestDeliveryLocale(t *testing.T) {
	m := Message{Title: "Default", TemplateVars: map[string]string{"locale.en.title": "Alert", "locale.en.body": "Check", "locale.zh.title": "通知", "locale.zh.body": "请查看"}}
	for _, tc := range []struct{ locale, title string }{{"zh-Hans", "通知"}, {"en_US", "Alert"}, {"", "Default"}, {"fr-FR", "Alert"}} {
		if got := deliveryMessage(m, tc.locale); got.Title != tc.title || got.TemplateVars != nil {
			t.Error(tc)
		}
	}
	m.TemplateCode = "other"
	if deliveryMessage(m, "en").Title != "Default" {
		t.Fatal("vendor template changed")
	}
}

func TestCoreFlow_MemoryStore(t *testing.T) {
	runCoreFlowSuite(t, NewMemoryStore())
}

func TestTTLExpirationAndUntrustedGateway(t *testing.T) {
	store := NewMemoryStore()
	h := newTestHarness(t, store)

	// Create app + channel + device.
	_, raw := h.doJSON(t, http.MethodPost, "/v1/admin/apps", map[string]any{"app_id": "ttl-app", "name": "TTL App"}, adminHeaders())
	var created AppWithSecret
	_ = json.Unmarshal(raw, &created)
	_, _ = h.doJSON(t, http.MethodPut, "/v1/admin/apps/ttl-app/channels/apns", map[string]any{
		"enabled":       true,
		"environment":   "production",
		"public_config": map[string]any{"bundle_id": "com.test.ttl"},
		"credentials":   map[string]string{"private_key_p8": "k"},
	}, adminHeaders())
	_, _ = h.doJSON(t, http.MethodPost, "/v1/devices/register", map[string]any{
		"app_id":     "ttl-app",
		"device_id":  "dev-ttl",
		"platform":   "ios",
		"vendor":     "apple",
		"channel":    "apns",
		"push_token": "tok-ttl",
	}, userHeaders("u-ttl"))

	// Send with 30s TTL, then advance 60s before worker processes -> must mark expired without calling provider.
	resp, raw := h.doJSON(t, http.MethodPost, "/v1/messages", map[string]any{
		"app_id":      "ttl-app",
		"user_ids":    []string{"u-ttl"},
		"title":       "Short lived",
		"body":        "Should expire",
		"ttl_seconds": 30,
	}, map[string]string{"X-Push-App-Key": created.ServiceKey})
	if resp.StatusCode != http.StatusCreated {
		t.Fatalf("send ttl message failed: %d %s", resp.StatusCode, raw)
	}
	var msgResp MessageResponse
	_ = json.Unmarshal(raw, &msgResp)

	h.advance(60 * time.Second)
	_, _ = h.service.ProcessBatch(context.Background(), 10)
	got, err := h.service.GetMessage(context.Background(), Principal{IsAdmin: true}, msgResp.Message.MessageID)
	if err != nil {
		t.Fatalf("GetMessage: %v", err)
	}
	if got.Summary.Expired != 1 || h.apnsStub.callCount() != 0 {
		t.Fatalf("expected 1 expired delivery and 0 provider calls, got summary=%+v calls=%d", got.Summary, h.apnsStub.callCount())
	}

	// Untrusted Gateway CIDR test (only 192.0.2.0/24 trusted, caller is 127.0.0.1).
	strictCIDRs, _ := ParseCIDRs("192.0.2.0/24")
	strictAuth := NewAuthenticator(AuthConfig{
		TrustedGatewayCIDRs: strictCIDRs,
		IdentityIssuer:      "https://identity.test",
	}, store)
	req := httptest.NewRequest(http.MethodGet, "/v1/admin/apps", nil)
	req.RemoteAddr = "127.0.0.1:44444"
	for k, v := range adminHeaders() {
		req.Header.Set(k, v)
	}
	if _, err := strictAuth.AuthenticateAdmin(req, false); err == nil {
		t.Fatal("expected untrusted gateway IP to be rejected")
	}
}
