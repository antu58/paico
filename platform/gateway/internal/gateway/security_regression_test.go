package gateway

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/platform/gateway/internal/config"
)

func TestRequestPathIsSafe(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name    string
		path    string
		rawPath string
		want    bool
	}{
		{name: "normal", path: "/public/status", want: true},
		{name: "trailing slash", path: "/public/", want: true},
		{name: "dot segment", path: "/public/../private"},
		{name: "duplicate slash", path: "/public//status"},
		{name: "backslash", path: `/public\private`},
		{name: "encoded dot", path: "/public/../private", rawPath: "/public/%2e%2e/private"},
		{name: "encoded slash", path: "/public/private", rawPath: "/public%2fprivate"},
		{name: "decoded percent", path: "/public/%2e%2e/private"},
		{name: "semicolon path parameter", path: "/public/..;/private"},
		{name: "control character", path: "/public/\x00private"},
		{name: "invalid utf8", path: "/public/\xffprivate"},
	}
	for _, test := range tests {
		test := test
		t.Run(test.name, func(t *testing.T) {
			t.Parallel()
			if got := requestPathIsSafe(test.path, test.rawPath); got != test.want {
				t.Fatalf("requestPathIsSafe(%q, %q) = %t, want %t", test.path, test.rawPath, got, test.want)
			}
		})
	}
}

func TestTrustedProxyChainUsesRightmostUntrustedAddress(t *testing.T) {
	t.Parallel()
	resolver, err := newClientIPResolver([]string{"192.0.2.0/25"})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("GET", "http://gateway.test/", nil)
	request.RemoteAddr = "192.0.2.5:12345"
	request.Header.Set("X-Forwarded-For", "198.51.100.99, 203.0.113.8")
	if got := resolver.Resolve(request); got != "203.0.113.8" {
		t.Fatalf("Resolve() = %q, want rightmost untrusted address", got)
	}

	request.Header.Set("X-Forwarded-For", "203.0.113.8, 192.0.2.4")
	if got := resolver.Resolve(request); got != "203.0.113.8" {
		t.Fatalf("Resolve() through two proxies = %q", got)
	}

	request.Header.Set("X-Forwarded-For", "invalid")
	request.Header.Set("X-Real-IP", "198.51.100.1")
	if got := resolver.Resolve(request); got != "192.0.2.5" {
		t.Fatalf("Resolve() with malformed forwarding chain = %q, want trusted peer", got)
	}
}

func TestUpstreamPolicyBlocksDeniedLiteralAddress(t *testing.T) {
	t.Parallel()
	policy, err := newUpstreamDialPolicy([]string{"127.0.0.0/8"}, []string{"127.0.0.0/8"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	_, err = policy.DialContext(ctx, "tcp", "127.0.0.1:80")
	if err == nil || !strings.Contains(err.Error(), "blocked by policy") {
		t.Fatalf("DialContext() error = %v", err)
	}
}

func TestGatewayStripsForgedInternalHeadersAndPreservesComponentSession(t *testing.T) {
	t.Parallel()
	received := make(chan http.Header, 1)
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		received <- request.Header.Clone()
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()
	identity := httptest.NewServer(http.NotFoundHandler())
	defer identity.Close()

	gatewayServer := newTestGatewayServer(t, testConfig(identity.URL, backend.URL, config.AuthDisabled))
	defer gatewayServer.Close()

	request, err := http.NewRequest(http.MethodGet, gatewayServer.URL+"/v1/component-check", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Host = "orders.api.test"
	request.Header.Set("X-Workload-Subject", "workload:spoof")
	request.Header.Set("X-Internal-Secret", "spoof-internal")
	request.Header.Set("X-Organization-Internal-Token", "spoof-org")
	request.Header.Set("X-Example-Internal-Auth", "spoof-example-app")
	request.Header.Set("X-Service-Proof", "spoof-proof")
	request.Header.Set("X-Example-Component-Session", "dji-component-session-xyz")

	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_ = response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("status = %d, want %d", response.StatusCode, http.StatusNoContent)
	}

	got := <-received
	for _, key := range []string{
		"X-Workload-Subject",
		"X-Internal-Secret",
		"X-Organization-Internal-Token",
		"X-Example-Internal-Auth",
		"X-Service-Proof",
	} {
		if value := got.Get(key); value != "" {
			t.Fatalf("forged header %q reached upstream with value %q", key, value)
		}
	}
	if value := got.Get("X-Example-Component-Session"); value != "dji-component-session-xyz" {
		t.Fatalf("X-Example-Component-Session = %q, want dji-component-session-xyz", value)
	}
}
