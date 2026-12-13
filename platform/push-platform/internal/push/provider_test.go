package push

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/md5"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func generateTestP8Key(t *testing.T) (*ecdsa.PrivateKey, string) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatalf("generate P-256 key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal PKCS8: %v", err)
	}
	block := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	return key, string(block)
}

func generateTestRSAKey(t *testing.T) (*rsa.PrivateKey, string) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatalf("generate RSA key: %v", err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatalf("marshal RSA PKCS8: %v", err)
	}
	block := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	return key, string(block)
}

func TestAPNsProvider_HTTP2_JWT_Cache_And_Errors(t *testing.T) {
	ecKey, pemKey := generateTestP8Key(t)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	var seenJWTs []string
	var mode atomic.Int32 // 0=ok, 1=410 unregistered, 2=429 retry
	srv := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.ProtoMajor != 2 {
			t.Errorf("expected HTTP/2 request, got HTTP/%d", r.ProtoMajor)
		}
		if r.Header.Get("apns-topic") != "com.paico.app" {
			t.Errorf("unexpected apns-topic: %q", r.Header.Get("apns-topic"))
		}
		if r.Header.Get("apns-collapse-id") != "room-1" {
			t.Errorf("unexpected apns-collapse-id: %q", r.Header.Get("apns-collapse-id"))
		}
		if r.Header.Get("apns-push-type") != "alert" || r.Header.Get("apns-priority") != "10" {
			t.Errorf("unexpected push-type/priority: %s/%s", r.Header.Get("apns-push-type"), r.Header.Get("apns-priority"))
		}

		auth := strings.TrimPrefix(r.Header.Get("Authorization"), "bearer ")
		seenJWTs = append(seenJWTs, auth)
		// Verify ES256 signature.
		parts := strings.Split(auth, ".")
		if len(parts) != 3 {
			t.Fatalf("invalid JWT parts: %d", len(parts))
		}
		sigBytes, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil || len(sigBytes) != 64 {
			t.Fatalf("invalid ES256 signature length: %d", len(sigBytes))
		}
		digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		rInt := new(big.Int).SetBytes(sigBytes[:32])
		sInt := new(big.Int).SetBytes(sigBytes[32:])
		if !ecdsa.Verify(&ecKey.PublicKey, digest[:], rInt, sInt) {
			t.Fatalf("APNs JWT signature verification failed")
		}

		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["deep_link"] != "skiff://chat/room-1" {
			t.Errorf("missing deep_link in APNs payload: %+v", body)
		}

		switch mode.Load() {
		case 0:
			w.Header().Set("apns-id", "apns-uuid-123")
			w.WriteHeader(http.StatusOK)
		case 1:
			w.WriteHeader(http.StatusGone)
			_, _ = w.Write([]byte(`{"reason":"Unregistered"}`))
		case 2:
			w.Header().Set("Retry-After", "12")
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"reason":"TooManyRequests"}`))
		}
	}))
	srv.EnableHTTP2 = true
	srv.StartTLS()
	defer srv.Close()

	provider := NewAPNsProvider(srv.Client(), clock)
	badge := 3
	req := ProviderSendRequest{
		AppChannel: AppChannel{
			Channel:     ChannelAPNs,
			Environment: "production",
			PublicConfig: map[string]any{
				"team_id":           "TEAM123456",
				"key_id":            "KEY1234567",
				"bundle_id":         "com.paico.app",
				"endpoint_override": srv.URL,
			},
		},
		Credentials: map[string]string{"private_key_p8": pemKey},
		Message: Message{
			Title:       "新消息",
			Subtitle:    "PaiCo工作台",
			Body:        "Alice 发来一条私信",
			DeepLink:    "skiff://chat/room-1",
			CollapseKey: "room-1",
			Badge:       &badge,
			Priority:    PriorityHigh,
			ExpiresAt:   now.Add(time.Hour),
		},
		Delivery: Delivery{PushToken: "deadbeef00112233"},
	}

	res := provider.Send(context.Background(), req)
	if !res.OK() || res.ProviderMessageID != "apns-uuid-123" {
		t.Fatalf("expected APNs success, got %+v", res)
	}
	// Second call within 45 min must reuse cached JWT.
	now = now.Add(10 * time.Minute)
	res2 := provider.Send(context.Background(), req)
	if !res2.OK() {
		t.Fatalf("second APNs send failed: %+v", res2)
	}
	if seenJWTs[0] != seenJWTs[1] {
		t.Fatal("expected APNs JWT to be cached and reused within 45m window")
	}
	// Advance past 45 min -> must rotate JWT.
	now = now.Add(40 * time.Minute)
	_ = provider.Send(context.Background(), req)
	if seenJWTs[2] == seenJWTs[1] {
		t.Fatal("expected APNs JWT to refresh after 45m window")
	}

	// 410 Unregistered -> InvalidToken.
	mode.Store(1)
	resInv := provider.Send(context.Background(), req)
	if !resInv.InvalidToken || resInv.Retryable {
		t.Fatalf("expected InvalidToken=true, got %+v", resInv)
	}

	// 429 TooManyRequests -> Retryable with RetryAfter.
	mode.Store(2)
	resRetry := provider.Send(context.Background(), req)
	if !resRetry.Retryable || resRetry.RetryAfter != 12*time.Second {
		t.Fatalf("expected Retryable=true RetryAfter=12s, got %+v", resRetry)
	}
}

func TestFCMProvider_OAuth_Cache_And_Errors(t *testing.T) {
	rsaKey, pemKey := generateTestRSAKey(t)
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	clock := func() time.Time { return now }

	var oauthCalls atomic.Int32
	var sendMode atomic.Int32 // 0=ok, 1=UNREGISTERED, 2=503 UNAVAILABLE

	mux := http.NewServeMux()
	mux.HandleFunc("POST /oauth/token", func(w http.ResponseWriter, r *http.Request) {
		oauthCalls.Add(1)
		_ = r.ParseForm()
		assertion := r.Form.Get("assertion")
		parts := strings.Split(assertion, ".")
		if len(parts) != 3 {
			t.Fatalf("bad RS256 assertion")
		}
		sig, err := base64.RawURLEncoding.DecodeString(parts[2])
		if err != nil {
			t.Fatalf("decode RS256 sig: %v", err)
		}
		digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
		if err := rsa.VerifyPKCS1v15(&rsaKey.PublicKey, crypto.SHA256, digest[:], sig); err != nil {
			t.Fatalf("verify RS256 assertion: %v", err)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"ya29.test-fcm-token","expires_in":3600}`))
	})
	mux.HandleFunc("POST /v1/projects/paico-example/messages:send", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ya29.test-fcm-token" {
			t.Errorf("unexpected FCM auth header: %q", r.Header.Get("Authorization"))
		}
		switch sendMode.Load() {
		case 0:
			w.WriteHeader(http.StatusOK)
			_, _ = w.Write([]byte(`{"name":"projects/paico-example/messages/0:17000001"}`))
		case 1:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"error":{"code":404,"message":"Requested entity was not found.","status":"NOT_FOUND","details":[{"errorCode":"UNREGISTERED"}]}}`))
		case 2:
			w.WriteHeader(http.StatusServiceUnavailable)
			_, _ = w.Write([]byte(`{"error":{"code":503,"message":"Backend unavailable","status":"UNAVAILABLE"}}`))
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	saJSON, _ := json.Marshal(map[string]string{
		"project_id":   "paico-example",
		"client_email": "push@paico-example.iam.gserviceaccount.com",
		"private_key":  pemKey,
		"token_uri":    srv.URL + "/oauth/token",
	})

	provider := NewFCMProvider(srv.Client(), clock)
	req := ProviderSendRequest{
		AppChannel: AppChannel{
			Channel: ChannelFCM,
			PublicConfig: map[string]any{
				"project_id":         "paico-example",
				"default_channel_id": "skiff_im",
				"endpoint_override":  srv.URL,
			},
		},
		Credentials: map[string]string{"service_account_json": string(saJSON)},
		Message: Message{
			Title:       "Alert",
			Body:        "FCM delivery test",
			DeepLink:    "skiff://inbox/42",
			CollapseKey: "inbox",
			Priority:    PriorityHigh,
			ExpiresAt:   now.Add(time.Hour),
		},
		Delivery: Delivery{PushToken: "fcm-reg-token-abc"},
	}

	res := provider.Send(context.Background(), req)
	if !res.OK() || res.ProviderMessageID != "projects/paico-example/messages/0:17000001" {
		t.Fatalf("expected FCM ok, got %+v", res)
	}
	// Cached OAuth token reused on 2nd call.
	_ = provider.Send(context.Background(), req)
	if oauthCalls.Load() != 1 {
		t.Fatalf("expected 1 OAuth call due to caching, got %d", oauthCalls.Load())
	}

	sendMode.Store(1)
	resInv := provider.Send(context.Background(), req)
	if !resInv.InvalidToken {
		t.Fatalf("expected UNREGISTERED -> InvalidToken, got %+v", resInv)
	}

	sendMode.Store(2)
	resRetry := provider.Send(context.Background(), req)
	if !resRetry.Retryable {
		t.Fatalf("expected 503 UNAVAILABLE -> Retryable, got %+v", resRetry)
	}
}

func TestXiaomiProvider_PrivateChannelTemplateValidation_And_Delivery(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var mode atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "key=mi-secret-xyz" {
			t.Errorf("bad Xiaomi auth header: %q", r.Header.Get("Authorization"))
		}
		_ = r.ParseForm()
		if r.Form.Get("extra.channel_id") != "mi_private_im" || r.Form.Get("extra.template_id") != "tpl_2026_im" {
			t.Errorf("missing Xiaomi 2026 private template fields: %+v", r.Form)
		}
		switch mode.Load() {
		case 0:
			_, _ = w.Write([]byte(`{"result":"ok","code":0,"data":{"id":"scm_1001"}}`))
		case 1:
			_, _ = w.Write([]byte(`{"result":"error","code":20301,"reason":"No valid targets"}`))
		}
	}))
	defer srv.Close()

	provider := NewXiaomiProvider(srv.Client(), func() time.Time { return now })
	baseReq := ProviderSendRequest{
		AppChannel: AppChannel{
			Channel: ChannelXiaomi,
			PublicConfig: map[string]any{
				"package_name":      "com.paico.app",
				"endpoint_override": srv.URL,
			},
		},
		Credentials: map[string]string{"app_secret": "mi-secret-xyz"},
		Template: &Template{
			TemplateCode:       "im.direct",
			Channel:            ChannelXiaomi,
			ExternalTemplateID: "tpl_2026_im",
			ChannelID:          "mi_private_im",
		},
		Message: Message{
			Title:        "收到来自 Alice 的私信",
			Body:         "请查看PaiCo项目进度",
			TemplateCode: "im.direct",
			TemplateVars: map[string]string{"sender": "Alice", "room": "研发群"},
			DeepLink:     "skiff://chat/99",
			ExpiresAt:    now.Add(time.Hour),
		},
		Delivery: Delivery{PushToken: "mi-regid-1"},
	}

	res := provider.Send(context.Background(), baseReq)
	if !res.OK() || res.ProviderMessageID != "scm_1001" {
		t.Fatalf("expected Xiaomi ok, got %+v", res)
	}

	// Enforce 2026 rule: pure variable title rejected.
	badTitleReq := baseReq
	badTitleReq.Message.Title = "${sender}"
	resBad := provider.Send(context.Background(), badTitleReq)
	if resBad.ErrorCode != "xiaomi_template_validation_failed" {
		t.Fatalf("expected pure placeholder title rejection, got %+v", resBad)
	}

	// Enforce 2026 rule: >9 template variables rejected.
	tooManyVars := baseReq
	tooManyVars.Message.TemplateVars = map[string]string{"v1": "1", "v2": "2", "v3": "3", "v4": "4", "v5": "5", "v6": "6", "v7": "7", "v8": "8", "v9": "9", "v10": "10"}
	resVars := provider.Send(context.Background(), tooManyVars)
	if resVars.ErrorCode != "xiaomi_template_validation_failed" {
		t.Fatalf("expected >9 vars rejection, got %+v", resVars)
	}

	// Code 20301 -> InvalidToken.
	mode.Store(1)
	resInv := provider.Send(context.Background(), baseReq)
	if !resInv.InvalidToken {
		t.Fatalf("expected 20301 -> InvalidToken, got %+v", resInv)
	}
}

func TestOPPOProvider_AuthRefresh_And_Errors(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var authCount atomic.Int32
	var unicastCount atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("POST /server/v1/auth", func(w http.ResponseWriter, r *http.Request) {
		n := authCount.Add(1)
		_ = r.ParseForm()
		expected := sha256.Sum256([]byte("oppo-key" + r.Form.Get("timestamp") + "oppo-master"))
		if r.Form.Get("sign") != hex.EncodeToString(expected[:]) {
			t.Fatalf("OPPO SHA-256 signature mismatch")
		}
		_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"auth_token":"oppo-tok-` + string(rune('0'+n)) + `"}}`))
	})
	mux.HandleFunc("POST /server/v1/message/notification/unicast", func(w http.ResponseWriter, r *http.Request) {
		c := unicastCount.Add(1)
		if c == 1 {
			// Simulate expired auth token -> provider must auto-refresh and retry once.
			_, _ = w.Write([]byte(`{"code":11,"message":"Invalid AuthToken"}`))
			return
		}
		if c == 2 {
			_, _ = w.Write([]byte(`{"code":0,"message":"ok","data":{"messageId":"oppo-msg-77"}}`))
			return
		}
		_, _ = w.Write([]byte(`{"code":10001,"message":"unregistered registration_id"}`))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := NewOPPOProvider(srv.Client(), func() time.Time { return now })
	req := ProviderSendRequest{
		AppChannel: AppChannel{
			Channel: ChannelOPPO,
			PublicConfig: map[string]any{
				"app_key":            "oppo-key",
				"default_channel_id": "oppo_im",
				"endpoint_override":  srv.URL,
			},
		},
		Credentials: map[string]string{"master_secret": "oppo-master"},
		Message:     Message{Title: "OPPO", Body: "Hello", DeepLink: "skiff://open", ExpiresAt: now.Add(time.Hour)},
		Delivery:    Delivery{PushToken: "CN_oppo_reg_1"},
	}

	res := provider.Send(context.Background(), req)
	if !res.OK() || res.ProviderMessageID != "oppo-msg-77" {
		t.Fatalf("expected OPPO success after token refresh, got %+v", res)
	}
	if authCount.Load() != 2 {
		t.Fatalf("expected 2 OPPO auth calls (initial + refresh), got %d", authCount.Load())
	}

	resInv := provider.Send(context.Background(), req)
	if !resInv.InvalidToken {
		t.Fatalf("expected OPPO 10001 -> InvalidToken, got %+v", resInv)
	}
}

func TestVivoProvider_AuthRefresh_And_Errors(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var authCount atomic.Int32
	var sendMode atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("POST /message/auth", func(w http.ResponseWriter, r *http.Request) {
		authCount.Add(1)
		var body struct {
			AppID     string `json:"appId"`
			AppKey    string `json:"appKey"`
			Timestamp int64  `json:"timestamp"`
			Sign      string `json:"sign"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		expected := md5.Sum([]byte(body.AppID + body.AppKey + strconv.FormatInt(body.Timestamp, 10) + "vivo-secret"))
		if body.Sign != strings.ToLower(hex.EncodeToString(expected[:])) {
			t.Fatalf("vivo MD5 sign mismatch: got %s", body.Sign)
		}
		_, _ = w.Write([]byte(`{"result":0,"desc":"ok","authToken":"vivo-auth-token"}`))
	})
	mux.HandleFunc("POST /message/send", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("authToken") != "vivo-auth-token" {
			t.Errorf("missing vivo authToken")
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		if body["classification"] != float64(1) {
			t.Errorf("expected vivo classification=1, got %v", body["classification"])
		}
		if sendMode.Load() == 0 {
			_, _ = w.Write([]byte(`{"result":0,"desc":"ok","taskId":"vivo-task-88"}`))
		} else {
			_, _ = w.Write([]byte(`{"result":10303,"desc":"invalid regId"}`))
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := NewVivoProvider(srv.Client(), func() time.Time { return now })
	req := ProviderSendRequest{
		AppChannel: AppChannel{
			Channel: ChannelVivo,
			PublicConfig: map[string]any{
				"app_id":            "10555",
				"app_key":           "vivo-key",
				"endpoint_override": srv.URL,
			},
		},
		Credentials: map[string]string{"app_secret": "vivo-secret"},
		Template:    &Template{ExternalTemplateID: "vivo_tpl_1", ChannelID: "IM"},
		Message:     Message{Title: "vivo", Body: "私信通知", DeepLink: "skiff://msg/1", ExpiresAt: now.Add(time.Hour)},
		Delivery:    Delivery{DeliveryID: "dlv_1", PushToken: "vivo-reg-1"},
	}

	res := provider.Send(context.Background(), req)
	if !res.OK() || res.ProviderMessageID != "vivo-task-88" {
		t.Fatalf("expected vivo ok, got %+v", res)
	}
	sendMode.Store(1)
	resInv := provider.Send(context.Background(), req)
	if !resInv.InvalidToken {
		t.Fatalf("expected vivo 10303 -> InvalidToken, got %+v", resInv)
	}
	if authCount.Load() != 1 {
		t.Fatalf("expected cached vivo authToken (1 call), got %d", authCount.Load())
	}
}

func TestHonorProvider_OAuth_And_Errors(t *testing.T) {
	now := time.Date(2026, 12, 9, 10, 0, 0, 0, time.UTC)
	var oauthCalls atomic.Int32
	var sendMode atomic.Int32

	mux := http.NewServeMux()
	mux.HandleFunc("POST /auth/token", func(w http.ResponseWriter, r *http.Request) {
		oauthCalls.Add(1)
		_ = r.ParseForm()
		if r.Form.Get("grant_type") != "client_credentials" || r.Form.Get("client_id") != "honor-cid" {
			t.Fatalf("unexpected honor oauth form: %+v", r.Form)
		}
		_, _ = w.Write([]byte(`{"access_token":"honor-at-1","expires_in":3600}`))
	})
	mux.HandleFunc("POST /api/v1/honor-app-9/sendMessage", func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer honor-at-1" {
			t.Errorf("unexpected honor Authorization header")
		}
		if sendMode.Load() == 0 {
			_, _ = w.Write([]byte(`{"code":200,"message":"Success","data":{"sendResult":true,"requestId":"honor-req-55"}}`))
		} else {
			_, _ = w.Write([]byte(`{"code":80300007,"message":"All tokens invalid","data":{"sendResult":false,"illegalTokens":["bad-tok"]}}`))
		}
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	provider := NewHonorProvider(srv.Client(), func() time.Time { return now })
	req := ProviderSendRequest{
		AppChannel: AppChannel{
			Channel: ChannelHonor,
			PublicConfig: map[string]any{
				"app_id":            "honor-app-9",
				"client_id":         "honor-cid",
				"auth_url_override": srv.URL + "/auth/token",
				"endpoint_override": srv.URL,
			},
		},
		Credentials: map[string]string{"client_secret": "honor-secret"},
		Message:     Message{Title: "Honor", Body: "收到提醒", DeepLink: "skiff://chat/7", Priority: PriorityHigh, ExpiresAt: now.Add(time.Hour)},
		Delivery:    Delivery{PushToken: "honor-tok-1"},
	}

	res := provider.Send(context.Background(), req)
	if !res.OK() || res.ProviderMessageID != "honor-req-55" {
		t.Fatalf("expected Honor ok, got %+v", res)
	}
	sendMode.Store(1)
	resInv := provider.Send(context.Background(), req)
	if !resInv.InvalidToken {
		t.Fatalf("expected Honor 80300007 -> InvalidToken, got %+v", resInv)
	}
	if oauthCalls.Load() != 1 {
		t.Fatalf("expected Honor OAuth token cached (1 call), got %d", oauthCalls.Load())
	}
}
