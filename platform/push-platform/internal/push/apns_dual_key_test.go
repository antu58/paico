package push

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"math/big"
	"net/http"
	"strings"
	"testing"
)

type apnsTransport func(*http.Request) (*http.Response, error)

func (fn apnsTransport) RoundTrip(req *http.Request) (*http.Response, error) { return fn(req) }

func TestAPNsDualKeyRouting(t *testing.T) {
	primary, primaryPEM := generateTestP8Key(t)
	sandbox, sandboxPEM := generateTestP8Key(t)
	var host, token string
	p := NewAPNsProvider(&http.Client{Transport: apnsTransport(func(req *http.Request) (*http.Response, error) {
		host = req.URL.Scheme + "://" + req.URL.Host
		token = strings.TrimPrefix(req.Header.Get("Authorization"), "bearer ")
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
	})}, nil)
	for _, tt := range []struct {
		name, env        string
		device, dual     bool
		wantHost, wantID string
		wantKey          *ecdsa.PrivateKey
	}{
		{"dual production", "production", false, true, apnsProductionBaseURL, "MAIN", primary},
		{"sandbox device", "production", true, true, apnsSandboxBaseURL, "DEV", sandbox},
		{"sandbox channel", "SandBox", false, true, apnsSandboxBaseURL, "DEV", sandbox},
		{"shared device fallback", "production", true, false, apnsSandboxBaseURL, "MAIN", primary},
		{"single sandbox key", "sandbox", false, false, apnsSandboxBaseURL, "MAIN", primary},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg := map[string]any{"bundle_id": "app", "team_id": "TEAM", "key_id": "MAIN"}
			creds := map[string]string{"private_key_p8": primaryPEM}
			if tt.dual {
				cfg["sandbox_key_id"] = "DEV"
				creds["sandbox_private_key_p8"] = sandboxPEM
			}
			res := p.Send(context.Background(), ProviderSendRequest{AppChannel: AppChannel{Environment: tt.env, PublicConfig: cfg}, Credentials: creds, Delivery: Delivery{PushToken: "device", Sandbox: tt.device}})
			if !res.OK() || host != tt.wantHost {
				t.Fatalf("host=%s result=%+v", host, res)
			}
			parts := strings.Split(token, ".")
			if len(parts) != 3 {
				t.Fatal("invalid JWT")
			}
			hdr, _ := base64.RawURLEncoding.DecodeString(parts[0])
			var header struct{ Kid string }
			if json.Unmarshal(hdr, &header) != nil || header.Kid != tt.wantID {
				t.Fatalf("unexpected kid: %q", header.Kid)
			}
			sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
			digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
			if len(sig) != 64 || !ecdsa.Verify(&tt.wantKey.PublicKey, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
				t.Fatal("JWT not signed with expected key")
			}
		})
	}
}

func TestAPNsJWTCacheIdentity(t *testing.T) {
	_, a := generateTestP8Key(t)
	_, b := generateTestP8Key(t)
	p := NewAPNsProvider(nil, nil)
	sign := func(team, id, pem string) string {
		t.Helper()
		jwt, err := p.getOrSignJWT(team, id, pem)
		if err != nil {
			t.Fatal(err)
		}
		return jwt
	}
	first := sign("A", "K", a)
	if first != sign("A", "K", a) || first == sign("B", "K", a) || first == sign("A", "L", a) || first == sign("A", "K", b) {
		t.Fatal("JWT cache did not isolate exact signing tuple")
	}
}

func TestAPNsAdminCredentialLifecycle(t *testing.T) {
	h := newTestHarness(t, NewMemoryStore())
	ctx := context.Background()
	if _, err := h.service.CreateApp(ctx, CreateAppInput{AppID: "demo", Name: "Demo"}); err != nil {
		t.Fatal(err)
	}
	path := "/v1/admin/apps/demo/channels"
	put := func(cfg map[string]any, creds map[string]string, clear bool, status int) AppChannel {
		t.Helper()
		resp, b := h.doJSON(t, "PUT", path+"/apns", UpsertChannelInput{PublicConfig: cfg, Credentials: creds, ClearSandboxCredentials: clear}, adminHeaders())
		if resp.StatusCode != status {
			t.Fatalf("PUT: got %d want %d", resp.StatusCode, status)
		}
		if strings.Contains(string(b), "TEST-SECRET") || strings.Contains(string(b), "encrypted_credentials") {
			t.Fatal("leaked credentials in response")
		}
		if status == 400 {
			if !strings.Contains(string(b), "incomplete_sandbox_credentials") {
				t.Fatal("missing pairing error")
			}
			return AppChannel{}
		}
		var result struct{ Channel AppChannel }
		if err := json.Unmarshal(b, &result); err != nil {
			t.Fatal(err)
		}
		return result.Channel
	}
	check := func(main, dev string) {
		t.Helper()
		ch, err := h.store.GetAppChannel(ctx, "demo", ChannelAPNs)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(ch.EncryptedCredentials, "TEST-SECRET") {
			t.Fatal("stored in plaintext")
		}
		creds, err := h.service.channelCredentials(ch)
		if err != nil || creds["private_key_p8"] != main || creds["sandbox_private_key_p8"] != dev {
			t.Fatal("incorrect retained secrets")
		}
		if _, ok := creds["sandbox_private_key_p8"]; ok != (dev != "") {
			t.Fatal("orphaned sandbox credential")
		}
		resp, b := h.doJSON(t, "GET", path, nil, adminHeaders())
		if resp.StatusCode != 200 || strings.Contains(string(b), "TEST-SECRET") || strings.Contains(string(b), "private_key_p8") {
			t.Fatal("invalid channel list")
		}
		var list struct{ Channels []AppChannel }
		if err := json.Unmarshal(b, &list); err != nil {
			t.Fatal(err)
		}
		for _, c := range list.Channels {
			if c.Channel == ChannelAPNs {
				if c.PrimaryCredentialsConfigured != (main != "") || c.SandboxCredentialsConfigured != (dev != "") {
					t.Fatal("incorrect status in list")
				}
				return
			}
		}
		t.Fatal("missing APNs")
	}
	pub := map[string]any{"key_id": "MAIN", "team_id": "TEAM", "bundle_id": "demo"}
	put(pub, map[string]string{"private_key_p8": "TEST-SECRET-M1"}, false, 200)
	put(pub, map[string]string{"sandbox_private_key_p8": "TEST-SECRET-S1"}, false, 400)
	pub["sandbox_key_id"] = "DEV"
	put(pub, nil, false, 400)
	c := put(map[string]any{"sandbox_key_id": "DEV"}, map[string]string{"private_key_p8": "  ", "sandbox_private_key_p8": "TEST-SECRET-S1"}, false, 200)
	if c.PublicConfig["key_id"] != "MAIN" || !c.PrimaryCredentialsConfigured || !c.SandboxCredentialsConfigured {
		t.Fatal("incorrect PUT status")
	}
	check("TEST-SECRET-M1", "TEST-SECRET-S1")
	delete(pub, "sandbox_key_id")
	put(pub, map[string]string{"private_key_p8": "TEST-SECRET-M2", "sandbox_private_key_p8": ""}, false, 200)
	check("TEST-SECRET-M2", "TEST-SECRET-S1")
	put(nil, map[string]string{"sandbox_private_key_p8": "TEST-SECRET-S2"}, false, 200)
	check("TEST-SECRET-M2", "TEST-SECRET-S2")
	c = put(pub, nil, true, 200)
	if _, ok := c.PublicConfig["sandbox_key_id"]; ok || c.SandboxCredentialsConfigured {
		t.Fatal("clear retained sandbox fields")
	}
	check("TEST-SECRET-M2", "")
}
