package gateway

import (
	"crypto/x509"
	"encoding/pem"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestNewReverseProxyUsesConfiguredResponseHeaderTimeout(t *testing.T) {
	t.Parallel()
	configured := 150 * time.Second
	proxy := newReverseProxy(&runtimeRoute{}, false, nil, configured, slog.New(slog.NewTextHandler(io.Discard, nil)))
	transport, ok := proxy.Transport.(*http.Transport)
	if !ok {
		t.Fatalf("Transport type = %T, want *http.Transport", proxy.Transport)
	}
	if transport.ResponseHeaderTimeout != configured {
		t.Fatalf("ResponseHeaderTimeout = %v, want %v", transport.ResponseHeaderTimeout, configured)
	}
}

func TestLoadBackendRootCAsTrustsConfiguredCertificate(t *testing.T) {
	t.Parallel()
	server := httptest.NewTLSServer(http.NotFoundHandler())
	defer server.Close()

	certificate := server.Certificate()
	path := filepath.Join(t.TempDir(), "backend-ca.crt")
	contents := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: certificate.Raw})
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	pool, err := loadBackendRootCAs(path)
	if err != nil {
		t.Fatalf("loadBackendRootCAs() error = %v", err)
	}
	if _, err := certificate.Verify(x509.VerifyOptions{Roots: pool, DNSName: "127.0.0.1"}); err != nil {
		t.Fatalf("configured backend certificate is not trusted: %v", err)
	}
}

func TestLoadBackendRootCAsRejectsInvalidPEM(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "backend-ca.crt")
	if err := os.WriteFile(path, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := loadBackendRootCAs(path)
	if err == nil || !strings.Contains(err.Error(), "contains no valid certificates") {
		t.Fatalf("loadBackendRootCAs() error = %v", err)
	}
}

func TestRemoveUntrustedHeadersStripsInternalAndWorkloadHeaders(t *testing.T) {
	t.Parallel()
	headers := make(http.Header)
	headers.Set("X-User-ID", "forged-user")
	headers.Set("X-Gateway-Principal-Type", "workload")
	headers.Set("X-Workload-Subject", "workload:forged")
	headers.Set("X-Workload-Token", "forged-workload-token")
	headers.Set("X-Internal-Token", "forged-internal")
	headers.Set("X-Internal-Caller", "forged-caller")
	headers.Set("X-Organization-Internal-Secret", "forged-org-secret")
	headers.Set("X-Example-Internal-Token", "forged-example-app-internal")
	headers.Set("X-Service-Proof", "forged-service-proof")
	// Also test non-canonical map entries directly.
	headers["X-Example-internal-caller"] = []string{"forged-lowercase"}
	headers["x-service-proof"] = []string{"forged-lowercase-proof"}

	// Normal business headers must pass through untouched.
	headers.Set("X-Example-Component-Session", "component-session-token")
	headers.Set("X-Example-Trace", "trace-abc")
	headers.Set("X-Custom-Header", "keep-me")

	removeUntrustedHeaders(headers, false)

	stripped := []string{
		"X-User-ID",
		"X-Gateway-Principal-Type",
		"X-Workload-Subject",
		"X-Workload-Token",
		"X-Internal-Token",
		"X-Internal-Caller",
		"X-Organization-Internal-Secret",
		"X-Example-Internal-Token",
		"X-Example-Internal-Caller",
		"X-Service-Proof",
	}
	for _, key := range stripped {
		if got := headers.Get(key); got != "" {
			t.Fatalf("header %q was not stripped: %q", key, got)
		}
	}
	if _, exists := headers["X-Example-internal-caller"]; exists {
		t.Fatal("non-canonical X-Example-internal-caller was not stripped")
	}
	if _, exists := headers["x-service-proof"]; exists {
		t.Fatal("non-canonical x-service-proof was not stripped")
	}

	preserved := map[string]string{
		"X-Example-Component-Session": "component-session-token",
		"X-Example-Trace":             "trace-abc",
		"X-Custom-Header":               "keep-me",
	}
	for key, want := range preserved {
		if got := headers.Get(key); got != want {
			t.Fatalf("header %q = %q, want %q", key, got, want)
		}
	}
}
