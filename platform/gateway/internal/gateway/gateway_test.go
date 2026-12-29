package gateway

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/paico/platform/gateway/internal/config"
)

func TestGatewayAuthenticatesAndInjectsTrustedUserHeaders(t *testing.T) {
	t.Parallel()
	var identityCalls atomic.Int32
	identity := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/readyz" {
			writer.WriteHeader(http.StatusOK)
			return
		}
		identityCalls.Add(1)
		if request.Header.Get("Authorization") != "Bearer valid-ak" {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeTestJSON(writer, map[string]any{
			"sub":            "user-123",
			"name":           "Gateway User",
			"email":          "user@example.com",
			"email_verified": true,
		})
	}))
	defer identity.Close()

	received := make(chan http.Header, 2)
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		received <- request.Header.Clone()
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()

	gatewayServer := newTestGatewayServer(t, testConfig(identity.URL, backend.URL, config.AuthRequired))
	defer gatewayServer.Close()

	for range 2 {
		request, err := http.NewRequest(http.MethodGet, gatewayServer.URL+"/v1/orders?state=open", nil)
		if err != nil {
			t.Fatal(err)
		}
		request.Host = "orders.api.test"
		request.Header.Set("Authorization", "Bearer valid-ak")
		request.Header.Set("X-User-ID", "forged-user")
		request.Header.Set("X-Gateway-Service", "forged-service")
		request.Header.Set("X-Forwarded-For", "203.0.113.1")
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusNoContent)
		}
		header := <-received
		if got := header.Get("X-User-ID"); got != "user-123" {
			t.Fatalf("X-User-ID = %q", got)
		}
		if got := header.Get("X-Gateway-Service"); got != "orders" {
			t.Fatalf("X-Gateway-Service = %q", got)
		}
		if header.Get("Authorization") != "" || header.Get("X-Access-Key") != "" {
			t.Fatal("raw access key reached backend")
		}
		if got := header.Get("X-Forwarded-For"); got == "203.0.113.1" || got == "" {
			t.Fatalf("X-Forwarded-For = %q", got)
		}
		encodedClaims := header.Get("X-User-Info")
		claimsJSON, err := base64.RawURLEncoding.DecodeString(encodedClaims)
		if err != nil {
			t.Fatalf("decode X-User-Info: %v", err)
		}
		var claims map[string]any
		if err := json.Unmarshal(claimsJSON, &claims); err != nil || claims["sub"] != "user-123" {
			t.Fatalf("X-User-Info claims = %v, error = %v", claims, err)
		}
	}
	if got := identityCalls.Load(); got != 1 {
		t.Fatalf("identity calls = %d, want cached single call", got)
	}
}

func TestProtocolResourceRouteExplicitlyForwardsBearerToken(t *testing.T) {
	t.Parallel()
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if got := request.Header.Get("Authorization"); got != "Bearer protocol-token" {
			t.Errorf("Authorization = %q, want protocol bearer token", got)
		}
		if request.Header.Get("X-User-ID") != "" ||
			request.Header.Get("X-Gateway-Instance-ID") != "" ||
			request.Header.Get("X-Workload-Subject") != "" ||
			request.Header.Get("X-Internal-Secret") != "" ||
			request.Header.Get("X-Organization-Internal-Secret") != "" ||
			request.Header.Get("X-Example-Internal-Secret") != "" ||
			request.Header.Get("X-Service-Proof") != "" {
			t.Errorf("untrusted caller headers reached protocol resource: %#v", request.Header)
		}
		if got := request.Header.Get("X-Example-Component-Session"); got != "dji-session-123" {
			t.Errorf("X-Example-Component-Session = %q, want dji-session-123", got)
		}
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()
	identity := httptest.NewServer(http.NotFoundHandler())
	defer identity.Close()

	cfg := testConfig(identity.URL, backend.URL, config.AuthDisabled)
	enabled := true
	cfg.SystemRoutes[0].ForwardAccessKey = &enabled
	gatewayServer := newTestGatewayServer(t, cfg)
	defer gatewayServer.Close()

	request, err := http.NewRequest(http.MethodGet, gatewayServer.URL+"/v1/runtime-config", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "orders.api.test"
	request.Header.Set("Authorization", "Bearer protocol-token")
	request.Header.Set("X-User-ID", "forged-user")
	request.Header.Set("X-Gateway-Instance-ID", "forged-instance")
	request.Header.Set("X-Workload-Subject", "workload:forged")
	request.Header.Set("X-Internal-Secret", "forged-internal")
	request.Header.Set("X-Organization-Internal-Secret", "forged-org-internal")
	request.Header.Set("X-Example-Internal-Secret", "forged-fg-internal")
	request.Header.Set("X-Service-Proof", "forged-proof")
	request.Header.Set("X-Example-Component-Session", "dji-session-123")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusNoContent)
	}
}

func TestGatewayRequiresAccessKeyAndAllowsConfiguredPublicPath(t *testing.T) {
	t.Parallel()
	identity := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusUnauthorized)
	}))
	defer identity.Close()
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()

	cfg := testConfig(identity.URL, backend.URL, config.AuthRequired)
	cfg.SystemRoutes[0].PublicPathPrefixes = []string{"/public"}
	gatewayServer := newTestGatewayServer(t, cfg)
	defer gatewayServer.Close()

	privateRequest, _ := http.NewRequest(http.MethodGet, gatewayServer.URL+"/private", nil)
	privateRequest.Host = "orders.api.test"
	privateResponse, err := http.DefaultClient.Do(privateRequest)
	if err != nil {
		t.Fatal(err)
	}
	_ = privateResponse.Body.Close()
	if privateResponse.StatusCode != http.StatusUnauthorized {
		t.Fatalf("private status = %d", privateResponse.StatusCode)
	}

	publicRequest, _ := http.NewRequest(http.MethodGet, gatewayServer.URL+"/public/status", nil)
	publicRequest.Host = "orders.api.test"
	publicResponse, err := http.DefaultClient.Do(publicRequest)
	if err != nil {
		t.Fatal(err)
	}
	_ = publicResponse.Body.Close()
	if publicResponse.StatusCode != http.StatusNoContent {
		t.Fatalf("public status = %d", publicResponse.StatusCode)
	}
}

func TestGatewayRejectsAmbiguousPublicPathBeforeAuthentication(t *testing.T) {
	t.Parallel()
	identity := httptest.NewServer(http.NotFoundHandler())
	defer identity.Close()
	var backendCalls atomic.Int32
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		backendCalls.Add(1)
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()

	cfg := testConfig(identity.URL, backend.URL, config.AuthRequired)
	cfg.SystemRoutes[0].PublicPathPrefixes = []string{"/public"}
	gatewayServer := newTestGatewayServer(t, cfg)
	defer gatewayServer.Close()

	for _, requestPath := range []string{"/public/%2e%2e/private", "/public/%252e%252e/private", "/public/..;/private"} {
		request, _ := http.NewRequest(http.MethodGet, gatewayServer.URL+requestPath, nil)
		request.Host = "orders.api.test"
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusBadRequest {
			t.Fatalf("path %q status = %d, want %d", requestPath, response.StatusCode, http.StatusBadRequest)
		}
	}
	if got := backendCalls.Load(); got != 0 {
		t.Fatalf("backend calls = %d, want 0", got)
	}
}

func TestGatewayDuplicateRequestProtection(t *testing.T) {
	t.Parallel()
	identity := httptest.NewServer(http.NotFoundHandler())
	defer identity.Close()
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()

	cfg := testConfig(identity.URL, backend.URL, config.AuthDisabled)
	cfg.Security.Duplicate.MaxRequests = 2
	cfg.Security.Duplicate.Window = config.Duration(time.Minute)
	gatewayServer := newTestGatewayServer(t, cfg)
	defer gatewayServer.Close()

	for index, expected := range []int{http.StatusNoContent, http.StatusNoContent, http.StatusTooManyRequests} {
		request, _ := http.NewRequest(http.MethodGet, gatewayServer.URL+"/same", nil)
		request.Host = "orders.api.test"
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		_ = response.Body.Close()
		if response.StatusCode != expected {
			t.Fatalf("request %d status = %d, want %d", index+1, response.StatusCode, expected)
		}
	}
}

func TestGatewayUsesLongestPathRouteAndStripsPrefix(t *testing.T) {
	t.Parallel()
	identity := httptest.NewServer(http.NotFoundHandler())
	defer identity.Close()
	v1 := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		http.Error(writer, "wrong route", http.StatusTeapot)
	}))
	defer v1.Close()
	forwardedPath := make(chan string, 1)
	v2 := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		forwardedPath <- request.URL.Path
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer v2.Close()

	cfg := testConfig(identity.URL, v1.URL, config.AuthDisabled)
	cfg.SystemRoutes = append(cfg.SystemRoutes, config.RouteConfig{
		Service:     "orders-v2",
		Hosts:       []string{"orders.api.test"},
		PathPrefix:  "/v2",
		StripPrefix: true,
		Upstreams:   []string{v2.URL + "/internal"},
		AuthMode:    config.AuthDisabled,
	})
	gatewayServer := newTestGatewayServer(t, cfg)
	defer gatewayServer.Close()

	request, _ := http.NewRequest(http.MethodGet, gatewayServer.URL+"/v2/items", nil)
	request.Host = "orders.api.test"
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d", response.StatusCode)
	}
	if got := <-forwardedPath; got != "/internal/items" {
		t.Fatalf("forwarded path = %q", got)
	}
}

func TestGatewayWebSocketUpgradeAndBidirectionalStream(t *testing.T) {
	t.Parallel()
	identity := httptest.NewServer(http.NotFoundHandler())
	defer identity.Close()
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if !strings.EqualFold(request.Header.Get("Upgrade"), "websocket") {
			http.Error(writer, "upgrade required", http.StatusBadRequest)
			return
		}
		connection, readWriter, err := http.NewResponseController(writer).Hijack()
		if err != nil {
			t.Errorf("backend hijack: %v", err)
			return
		}
		defer connection.Close()
		_, _ = fmt.Fprint(readWriter, "HTTP/1.1 101 Switching Protocols\r\nUpgrade: websocket\r\nConnection: Upgrade\r\n\r\n")
		_ = readWriter.Flush()
		payload := make([]byte, 4)
		if _, err := io.ReadFull(readWriter, payload); err != nil {
			return
		}
		_, _ = connection.Write(payload)
	}))
	defer backend.Close()

	gatewayServer := newTestGatewayServer(t, testConfig(identity.URL, backend.URL, config.AuthDisabled))
	defer gatewayServer.Close()
	address := strings.TrimPrefix(gatewayServer.URL, "http://")
	connection, err := net.DialTimeout("tcp", address, 2*time.Second)
	if err != nil {
		t.Fatal(err)
	}
	defer connection.Close()
	_ = connection.SetDeadline(time.Now().Add(5 * time.Second))
	_, _ = fmt.Fprintf(connection, "GET /socket HTTP/1.1\r\nHost: orders.api.test\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: %s\r\n\r\n", base64.StdEncoding.EncodeToString([]byte("websocket-sample")))
	reader := bufio.NewReader(connection)
	statusLine, err := reader.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(statusLine, "101") {
		t.Fatalf("upgrade status = %q", statusLine)
	}
	for {
		line, err := reader.ReadString('\n')
		if err != nil {
			t.Fatal(err)
		}
		if line == "\r\n" {
			break
		}
	}
	if _, err := connection.Write([]byte("ping")); err != nil {
		t.Fatal(err)
	}
	echo := make([]byte, 4)
	if _, err := io.ReadFull(reader, echo); err != nil {
		t.Fatal(err)
	}
	if string(echo) != "ping" {
		t.Fatalf("websocket echo = %q", echo)
	}
}

func TestExtractAccessKey(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		header  http.Header
		want    string
		wantErr error
	}{
		{name: "bearer", header: http.Header{"Authorization": {"Bearer token-a"}}, want: "token-a"},
		{name: "x access key", header: http.Header{"X-Access-Key": {"token-b"}}, want: "token-b"},
		{name: "same values", header: http.Header{"Authorization": {"Bearer token-c"}, "X-Access-Key": {"Bearer token-c"}}, want: "token-c"},
		{name: "ambiguous", header: http.Header{"Authorization": {"Bearer token-a"}, "X-Access-Key": {"token-b"}}, wantErr: errAmbiguousAccessKey},
		{name: "missing", header: make(http.Header), wantErr: errMissingAccessKey},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			got, err := extractAccessKey(test.header)
			if !errors.Is(err, test.wantErr) || got != test.want {
				t.Fatalf("extractAccessKey() = %q, %v; want %q, %v", got, err, test.want, test.wantErr)
			}
		})
	}
}

func testConfig(identityURL, backendURL, authMode string) config.Config {
	return config.Config{
		Identity: config.IdentityConfig{
			BaseURL:          identityURL,
			CacheTTL:         config.Duration(time.Minute),
			NegativeCacheTTL: config.Duration(time.Second),
		},
		Routing: config.RoutingConfig{BaseDomains: []string{"api.test"}},
		Security: config.SecurityConfig{
			BlockedUpstreamCIDRs: []string{"192.0.2.0/24"},
			AllowedUpstreamCIDRs: []string{"127.0.0.0/8"},
			RateLimit: config.RateLimitConfig{
				RequestsPerSecond: 1000,
				Burst:             1000,
				MaxConcurrent:     100,
				StateTTL:          config.Duration(time.Minute),
			},
			Duplicate: config.DuplicateConfig{Window: config.Duration(time.Second), MaxRequests: 100},
		},
		SystemRoutes: []config.RouteConfig{{
			Service:   "orders",
			Upstreams: []string{backendURL},
			AuthMode:  authMode,
		}},
	}
}

func newTestGatewayServer(t *testing.T, cfg config.Config) *httptest.Server {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler, err := New(cfg, newTestLimiter(), logger)
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	return httptest.NewServer(handler)
}

func writeTestJSON(writer http.ResponseWriter, value any) {
	writer.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(writer).Encode(value)
}
