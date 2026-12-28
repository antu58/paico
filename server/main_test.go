package main

import (
	"net/http"
	"net/http/httptest"
	"net/netip"
	"strings"
	"testing"
)

func TestRejectUntrustedGateway(t *testing.T) {
	a := &app{gatewayIP: "172.31.57.10", issuer: "http://example.test"}
	h := recoverHTTP(a.auth("me", func(http.ResponseWriter, *http.Request) { t.Fatal("untrusted request reached handler") }))
	r := httptest.NewRequest("GET", "/api/me", nil)
	r.RemoteAddr = "172.31.57.99:12345"
	r.Header.Set("X-Gateway-Service", "skiff")
	r.Header.Set("X-Gateway-Operation-ID", "me")
	r.Header.Set("X-Gateway-Authenticated", "true")
	r.Header.Set("X-Gateway-Context-Version", "1")
	r.Header.Set("X-Gateway-Principal-Type", "user")
	r.Header.Set("X-User-Subject", "test")
	r.Header.Set("X-Gateway-Issuer", "http://example.test")
	r.Header.Set("X-User-Token-Expires-At", "2100-01-01T00:00:00Z")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}
func TestPrivateSkillDestinationsRejected(t *testing.T) {
	for _, value := range []string{"127.0.0.1", "10.0.0.1", "169.254.169.254", "192.168.2.1", "172.31.57.10", "100.64.0.1", "::1", "fd00::1", "::ffff:127.0.0.1", "64:ff9b::7f00:1"} {
		if publicIP(netip.MustParseAddr(value)) {
			t.Errorf("accepted nonpublic IP %s", value)
		}
	}
	if !publicIP(netip.MustParseAddr("8.8.8.8")) {
		t.Fatal("unexpected public IP rejection")
	}
}
func TestConnectorEncryption(t *testing.T) {
	t.Setenv("CONNECTOR_ENCRYPTION_KEY", strings.Repeat("a", 64))
	a := &app{}
	s := "test-credential"
	cipher := a.encrypt(s)
	if cipher == s || cipher == a.encrypt(s) || a.decrypt(cipher) != s {
		t.Fatal("bad encryption round trip")
	}
}
func TestContractMatchesHandlers(t *testing.T) {
	a := &app{}
	seen := map[string]bool{}
	for _, r := range a.routes() {
		if seen[r.Op] {
			t.Fatalf("duplicated operation %s", r.Op)
		}
		seen[r.Op] = true
	}
	_ = a.handler()
}
func TestCallbackRejectsUnknownCapability(t *testing.T) {
	a := &app{}
	h := recoverHTTP(http.HandlerFunc(a.internalTool))
	r := httptest.NewRequest("POST", "/internal/tools/list_projects", strings.NewReader("{}"))
	r.Header.Set("Authorization", "Bearer "+strings.Repeat("1", 64))
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	if w.Code != 401 {
		t.Fatalf("expected 401, got %d", w.Code)
	}
}

func TestIdentityRegistrationBoundary(t *testing.T) {
	h := (&app{}).handler()
	for _, operation := range []string{
		"GET /api/capabilities", "GET /oauth2/login-options", "POST /login/activate",
		"GET /admin/registration-policy", "PUT /admin/registration-policy",
		"GET /admin/invite-codes", "POST /admin/invite-codes", "GET /admin/invite-codes/id/uses",
		"POST /admin/invite-codes/id/revoke", "GET /api/me/invite-code", "POST /api/me/invite-code",
		"GET /operations", "GET /operations/", "GET /operations/assets/private.js",
	} {
		method, path, _ := strings.Cut(operation, " ")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != http.StatusNotFound || w.Header().Get("Location") != "" {
			t.Errorf("Core must not serve %s: %d", operation, w.Code)
		}
	}
}
