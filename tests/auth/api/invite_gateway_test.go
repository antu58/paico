// Black-box checks for the disposable local edge, gateway and Identity stack.
package auth_test

import (
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestInviteGateway(t *testing.T) {
	if os.Getenv("PAICO_E2E_ISOLATED") != "1" {
		t.Skip("requires an isolated local Identity stack")
	}
	base := strings.TrimSuffix(os.Getenv("SKIFF_QA_URL"), "/")
	u, err := url.Parse(base)
	if err != nil || u.Hostname() != "127.0.0.1" || u.Port() == "" || (base != "http://"+u.Host && base != "https://"+u.Host) {
		t.Fatal("use the isolated loopback gateway")
	}
	client := http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	if u.Scheme == "https" {
		pem, err := os.ReadFile(os.Getenv("NODE_EXTRA_CA_CERTS"))
		roots := x509.NewCertPool()
		if err != nil || !roots.AppendCertsFromPEM(pem) {
			t.Fatal("provide the local test certificate")
		}
		client.Transport = &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}
	}
	check := func(method, path, origin, body string, want int) *http.Response {
		t.Helper()
		req, err := http.NewRequest(method, base+path, strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		req.Header.Set("Accept", "application/json")
		req.Header.Set("Origin", origin)
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		if method == "OPTIONS" {
			req.Header.Set("Access-Control-Request-Method", "POST")
			req.Header.Set("Access-Control-Request-Headers", "Authorization, Content-Type")
		}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { resp.Body.Close() })
		if resp.StatusCode != want || resp.Header.Get("Location") != "" {
			t.Fatalf("%s %s returned %d, want %d and no redirect", method, path, resp.StatusCode, want)
		}
		return resp
	}
	for _, path := range []string{"/operations", "/operations/", "/operations/assets/private.js", "/skiff/operations/"} {
		r := check("GET", path, base, "", 404)
		if !strings.Contains(r.Header.Get("Cache-Control"), "no-store") {
			t.Fatal("anonymous operations response must not be cached")
		}
	}
	for _, path := range []string{"/api/capabilities", "/oauth2/login-options?client_id=skiff-client&redirect_uri=" + url.QueryEscape(base+"/callback")} {
		var data struct {
			Mode string `json:"registration_mode"`
		}
		r := check("GET", path, base, "", 200)
		if json.NewDecoder(r.Body).Decode(&data) != nil || data.Mode == "" {
			t.Fatal("missing registration mode")
		}
	}
	for _, route := range []string{
		"GET /admin/registration-policy", "PUT /admin/registration-policy",
		"GET /admin/invite-codes", "POST /admin/invite-codes",
		"GET /admin/invite-codes/example/uses", "POST /admin/invite-codes/example/revoke",
		"GET /api/me/invite-code", "POST /api/me/invite-code",
		"GET /identity-api/api/me/invite-code", "POST /identity-api/api/me/invite-code",
	} {
		method, path, _ := strings.Cut(route, " ")
		check(method, path, base, "", 401)
	}
	for _, path := range []string{"/login/activate", "/api/me/invite-code", "/admin/invite-codes"} {
		h := check("OPTIONS", path, base, "", 204).Header
		if h.Get("Access-Control-Allow-Origin") != base || h.Get("Access-Control-Allow-Credentials") != "true" || !strings.Contains(h.Get("Access-Control-Allow-Headers"), "Authorization") {
			t.Errorf("credentialed preflight missing for %s", path)
		}
	}
	const activate = "/login/activate"
	if check("POST", activate, "https://untrusted.invalid", "{}", 400).Header.Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unexpected CORS grant")
	}
	body := `{"pending_invite_ticket":"` + rand.Text() + `","invite_code":"INVALID"}`
	for range 5 {
		r := check("POST", activate, base, body, 400)
		var data struct {
			Error string `json:"error"`
		}
		if json.NewDecoder(r.Body).Decode(&data) != nil || data.Error != "invalid_invite_ticket" {
			t.Fatal("activation did not reach Identity")
		}
	}
	h := check("POST", activate, base, body, 429).Header
	seconds, err := strconv.Atoi(h.Get("Retry-After"))
	if err != nil || seconds < 1 || seconds > 60 || !strings.Contains(h.Get("Access-Control-Expose-Headers"), "Retry-After") {
		t.Fatal("missing or invalid Retry-After")
	}
}
