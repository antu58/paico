package gateway

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/antu58/paico/platform/gateway/internal/config"
)

func TestCloudOperationNoStoreAndPrivateAccessLog(t *testing.T) {
	for _, tc := range []struct{ path, op, field string }{
		{"/api/v1/admin/cloud-providers/login/{session_id}/callback", "adminSubmitLogin", "callback"},
		{"/api/v1/admin/cloud-providers/discover", "adminDiscoverModels", "api_key"},
	} {
		t.Run(tc.op, func(t *testing.T) { checkCloudOperation(t, tc.path, tc.op, tc.field) })
	}
}

func checkCloudOperation(t *testing.T, path, op, field string) {
	const code = "callback-fixture"
	const session = "login-reference-fixture"
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil || !bytes.Contains(body, []byte(code)) || r.Header.Get("Authorization") != "" ||
			r.Header.Get("X-Gateway-Operation-ID") != op {
			t.Error("wrong callback forwarding")
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeTestJSON(w, map[string]any{"active": true, "sub": "owner", "aud": "https://api.example.com/skiff",
			"scope": "skiff.access", "exp": 4102444800})
	}))
	defer identity.Close()
	t.Setenv("TEST_MODEL_RESOURCE_SECRET", strings.Repeat("x", 24))
	cfg := testConfig(identity.URL, backend.URL, config.AuthRequired)
	cfg.Identity.ResourceServerClientID = "gateway-data-plane"
	cfg.Identity.ResourceServerClientSecretEnv = "TEST_MODEL_RESOURCE_SECRET"
	cfg.SystemRoutes[0].ResourceURI = "https://api.example.com/skiff"
	cfg.SystemRoutes[0].Operations = []config.OperationConfig{{Method: "POST", PathTemplate: path, OperationID: op,
		Security: config.OperationSecurityConfig{Alternatives: []config.SecurityAlternativeConfig{{Requirements: []config.SecurityRequirementConfig{
			{Scheme: "oauth2", Type: "oauth2", Scopes: []string{"skiff.access"}},
		}}}}}}
	var log bytes.Buffer
	handler, err := New(cfg, newTestLimiter(), slog.New(slog.NewTextHandler(&log, nil)))
	if err != nil {
		t.Fatal(err)
	}
	for _, status := range []int{401, 204} {
		req := httptest.NewRequest("POST", "http://orders.api.test"+strings.Replace(path, "{session_id}", session, 1),
			strings.NewReader(`{"`+field+`":"`+code+`"}`))
		if status == 204 {
			req.Header.Set("Authorization", "Bearer fixture-access")
		}
		rec := httptest.NewRecorder()
		handler.ServeHTTP(rec, req)
		if rec.Code != status || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("expected uncached %d, got %d", status, rec.Code)
		}
	}
	if !strings.Contains(log.String(), path) || strings.Contains(log.String(), session) ||
		strings.Contains(log.String(), code) || strings.Contains(log.String(), "fixture-access") {
		t.Fatal("access log must include the operation template only")
	}
}

func TestGatewayEnforcesPublishedOperationAudienceAndScope(t *testing.T) {
	const secret = "resource-server-test-secret"
	if err := os.Setenv("TEST_GATEWAY_RESOURCE_SECRET", secret); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Unsetenv("TEST_GATEWAY_RESOURCE_SECRET") })
	var sidCalls, browserCalls, interactiveCalls, patCalls atomic.Int32
	identity := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/readyz" {
			writer.WriteHeader(http.StatusOK)
			return
		}
		clientID, clientSecret, ok := request.BasicAuth()
		if request.URL.Path != "/oauth2/introspect" || !ok || clientID != "gateway-data-plane" || clientSecret != secret {
			writer.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = request.ParseForm()
		claims := map[string]any{"active": false}
		switch request.Form.Get("token") {
		case "read-token":
			claims = map[string]any{
				"active": true, "iss": "https://identity.example", "sub": "user-42", "principal_type": "user",
				"client_id": "orders-web", "aud": "https://api.example.com/orders", "scope": "orders.read", "exp": 4102444800,
			}
		case "interactive", "pat", "sid-only", "browser-only", "incomplete":
			claims = map[string]any{"active": true, "sub": "user-42", "principal_type": "user",
				"aud": "https://api.example.com/orders", "scope": "orders.read"}
			switch request.Form.Get("token") {
			case "interactive":
				claims["credential_type"], claims["sid"], claims["browser_session_id"] = "interactive", "family-1", "browser-1"
			case "pat":
				patCalls.Add(1)
				claims["credential_type"] = "pat"
			case "sid-only":
				claims["sid"], claims["active"] = "family-2", sidCalls.Add(1) == 1
			case "browser-only":
				claims["browser_session_id"], claims["active"] = "browser-2", browserCalls.Add(1) == 1
			case "incomplete":
				claims["credential_type"], claims["active"] = "interactive", interactiveCalls.Add(1) == 1
			}
		case "legacy-user-token":
			claims = map[string]any{
				"active": true, "iss": "https://identity.example", "sub": "user-legacy",
				"client_id": "orders-cli", "aud": "https://api.example.com/orders", "scope": "orders.read", "exp": 4102444800,
			}
		case "workload-token":
			claims = map[string]any{
				"active": true, "iss": "https://identity.example", "sub": "workload:reporting", "principal_type": "workload",
				"client_id": "reporting-ci", "aud": "https://api.example.com/orders", "scope": "orders.read", "exp": 4102444800,
			}
		case "service-token":
			claims = map[string]any{
				"active": true, "iss": "https://identity.example", "sub": "service:billing", "principal_type": "service",
				"client_id": "billing-worker", "aud": "https://api.example.com/orders", "scope": "orders.read", "exp": 4102444800,
			}
		}
		_ = json.NewEncoder(writer).Encode(claims)
	}))
	defer identity.Close()
	received := make(chan http.Header, 1)
	backend := httptest.NewServer(http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		received <- request.Header.Clone()
		writer.WriteHeader(http.StatusNoContent)
	}))
	defer backend.Close()
	cfg := testConfig(identity.URL, backend.URL, config.AuthRequired)
	cfg.Identity.ResourceServerClientID = "gateway-data-plane"
	cfg.Identity.ResourceServerClientSecretEnv = "TEST_GATEWAY_RESOURCE_SECRET"
	cfg.SystemRoutes[0].ResourceURI = "https://api.example.com/orders"
	// Protocol passthrough must not leak credentials on introspected operations.
	enabled := true
	cfg.SystemRoutes[0].ForwardAccessKey = &enabled
	cfg.SystemRoutes[0].Operations = []config.OperationConfig{
		{Method: http.MethodGet, PathTemplate: "/orders/{id}", OperationID: "getOrder", Security: config.OperationSecurityConfig{Alternatives: []config.SecurityAlternativeConfig{{Requirements: []config.SecurityRequirementConfig{{Scheme: "oauth", Type: "oauth2", Scopes: []string{"orders.read"}}}}}}},
		{Method: http.MethodPost, PathTemplate: "/orders", OperationID: "createOrder", Security: config.OperationSecurityConfig{Alternatives: []config.SecurityAlternativeConfig{{Requirements: []config.SecurityRequirementConfig{{Scheme: "oauth", Type: "oauth2", Scopes: []string{"orders.write"}}}}}}},
		{Method: http.MethodGet, PathTemplate: "/healthz", OperationID: "health"},
	}
	gatewayServer := newTestGatewayServer(t, cfg)
	defer gatewayServer.Close()

	call := func(method, path, token string) *http.Response {
		t.Helper()
		request, _ := http.NewRequest(method, gatewayServer.URL+path, nil)
		request.Host = "orders.api.test"
		for _, key := range []string{"X-Identity-Session-ID", "X-Identity-Credential-Type"} {
			request.Header.Add(key, "forged")
			request.Header.Add(strings.ToLower(key), "forged-again")
		}
		if token != "" {
			request.Header.Set("X-Access-Key", token)
			request.Header.Set("Authorization", "Bearer "+token)
		}
		response, err := http.DefaultClient.Do(request)
		if err != nil {
			t.Fatal(err)
		}
		return response
	}
	for _, tc := range []struct {
		token     string
		kind, sid []string
	}{
		{"interactive", []string{"interactive"}, []string{"family-1"}},
		{"pat", []string{"pat"}, nil},
		{"pat", []string{"pat"}, nil},
		{"legacy-user-token", nil, nil},
		{"incomplete", []string{"interactive"}, nil},
		{"sid-only", nil, nil},
		{"browser-only", nil, nil},
	} {
		response := call(http.MethodGet, "/orders/42", tc.token)
		response.Body.Close()
		if response.StatusCode != http.StatusNoContent {
			t.Fatalf("%s: status = %d", tc.token, response.StatusCode)
		}
		h := <-received
		if !slices.Equal(h.Values("X-Identity-Session-ID"), tc.sid) || !slices.Equal(h.Values("X-Identity-Credential-Type"), tc.kind) {
			t.Errorf("%s: incorrect or forged session headers", tc.token)
		}
		if h.Get("Authorization") != "" || h.Get("X-Access-Key") != "" {
			t.Errorf("%s: raw credential forwarded", tc.token)
		}
	}
	if patCalls.Load() != 1 {
		t.Error("expected positive caching for sessionless PAT")
	}
	for _, key := range []string{"sid-only", "browser-only", "incomplete"} {
		response := call(http.MethodGet, "/orders/42", key)
		response.Body.Close()
		if response.StatusCode != http.StatusUnauthorized {
			t.Errorf("cached stale session: %s", key)
			if response.StatusCode == http.StatusNoContent {
				<-received
			}
		}
	}
	response := call(http.MethodGet, "/orders/42", "read-token")
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("authorized response = %d", response.StatusCode)
	}
	headers := <-received
	if headers.Get("X-Gateway-Operation-ID") != "getOrder" ||
		headers.Get("X-Gateway-Principal-Type") != "user" ||
		headers.Get("X-User-ID") != "user-42" ||
		headers.Get("X-User-Subject") != "user-42" ||
		headers.Get("X-Gateway-Client-ID") != "orders-web" ||
		headers.Get("X-Gateway-Issuer") != "https://identity.example" ||
		headers.Get("X-User-Issuer") != "https://identity.example" ||
		headers.Get("X-Gateway-Credential-Expires-At") != "2100-01-01T00:00:00Z" ||
		headers.Get("X-User-Token-Expires-At") != "2100-01-01T00:00:00Z" {
		t.Fatalf("injected headers = %#v", headers)
	}
	if headers.Get("X-Workload-Subject") != "" || headers.Get("X-User-Info") != "" || headers.Get("Authorization") != "" {
		t.Fatalf("operation leaked unexpected headers to upstream: %#v", headers)
	}

	response = call(http.MethodGet, "/orders/42", "legacy-user-token")
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("legacy user response = %d", response.StatusCode)
	}
	legacyHeaders := <-received
	if legacyHeaders.Get("X-Gateway-Principal-Type") != "user" || legacyHeaders.Get("X-User-Subject") != "user-legacy" || legacyHeaders.Get("X-Workload-Subject") != "" {
		t.Fatalf("legacy user injected headers = %#v", legacyHeaders)
	}

	for _, rejectedToken := range []string{"workload-token", "service-token"} {
		response = call(http.MethodGet, "/orders/42", rejectedToken)
		var payload map[string]any
		err := json.NewDecoder(response.Body).Decode(&payload)
		response.Body.Close()
		if err != nil {
			t.Fatalf("decode rejected %s body: %v", rejectedToken, err)
		}
		if response.StatusCode != http.StatusForbidden {
			t.Fatalf("%s status = %d, want %d", rejectedToken, response.StatusCode, http.StatusForbidden)
		}
		if payload["error"] != "workload_principal_not_supported" {
			t.Fatalf("%s error = %v, want workload_principal_not_supported", rejectedToken, payload["error"])
		}
		message, _ := payload["message"].(string)
		if !strings.Contains(message, "Projected ServiceAccount") || !strings.Contains(message, "NetworkPolicy") {
			t.Fatalf("%s message = %q, want Kubernetes guidance", rejectedToken, message)
		}
	}
	select {
	case unexpected := <-received:
		t.Fatalf("rejected non-user principal reached backend with headers: %#v", unexpected)
	default:
	}

	response = call(http.MethodPost, "/orders", "read-token")
	response.Body.Close()
	if response.StatusCode != http.StatusForbidden || !strings.Contains(response.Header.Get("WWW-Authenticate"), "insufficient_scope") {
		t.Fatalf("insufficient scope response = %d, authenticate = %q", response.StatusCode, response.Header.Get("WWW-Authenticate"))
	}
	response = call(http.MethodGet, "/healthz", "")
	response.Body.Close()
	if response.StatusCode != http.StatusNoContent {
		t.Fatalf("public operation response = %d", response.StatusCode)
	}
	if h := <-received; h.Get("X-Identity-Session-ID") != "" || h.Get("X-Identity-Credential-Type") != "" {
		t.Error("forged session headers reached a public operation")
	}
	response = call(http.MethodGet, "/unpublished", "")
	response.Body.Close()
	if response.StatusCode != http.StatusNotFound {
		t.Fatalf("unpublished operation response = %d", response.StatusCode)
	}
}

func TestPrincipalHeadersPropagateIdentityAdministratorRole(t *testing.T) {
	headers := principalHeaders(map[string]any{
		"iss":            "https://identity.example",
		"sub":            "user-admin",
		"client_id":      "fire-web",
		"principal_type": "user",
		"is_admin":       true,
		"exp":            float64(4102444800),
	})
	if headers.Get("X-Gateway-Principal-Type") != "user" ||
		headers.Get("X-User-ID") != "user-admin" ||
		headers.Get("X-User-Subject") != "user-admin" ||
		headers.Get("X-User-Is-Admin") != "true" ||
		headers.Get("X-Gateway-Issuer") != "https://identity.example" ||
		headers.Get("X-User-Issuer") != "https://identity.example" ||
		headers.Get("X-Gateway-Credential-Expires-At") != "2100-01-01T00:00:00Z" ||
		headers.Get("X-User-Token-Expires-At") != "2100-01-01T00:00:00Z" ||
		headers.Get("X-Gateway-Client-ID") != "fire-web" {
		t.Fatalf("administrator headers = %#v", headers)
	}
	if headers.Get("X-Workload-Subject") != "" {
		t.Fatalf("user received workload header: %#v", headers)
	}
}

func TestPrincipalHeadersNeverInjectWorkloadContext(t *testing.T) {
	headers := principalHeaders(map[string]any{
		"sub":            "workload:reporting",
		"client_id":      "reporting-ci",
		"principal_type": "workload",
	})
	if headers.Get("X-Gateway-Principal-Type") != "user" {
		t.Fatalf("X-Gateway-Principal-Type = %q, want user", headers.Get("X-Gateway-Principal-Type"))
	}
	if headers.Get("X-Workload-Subject") != "" {
		t.Fatalf("principalHeaders injected workload header: %#v", headers)
	}
}
