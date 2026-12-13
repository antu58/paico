package gateway

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/antu58/paico/platform/gateway/internal/config"
)

func TestGatewayNegotiatesUnmatchedRouteNotFound(t *testing.T) {
	t.Parallel()
	identity := httptest.NewServer(http.NotFoundHandler())
	defer identity.Close()
	backend := httptest.NewServer(http.NotFoundHandler())
	defer backend.Close()
	gateway := newTestGateway(t, testConfig(identity.URL, backend.URL, config.AuthDisabled))

	t.Run("document navigation receives JSON without an external frontend", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "http://missing.api.test/no-such-page", nil)
		request.Header.Set("Accept", "text/html,application/xhtml+xml")
		request.Header.Set("Sec-Fetch-Dest", "document")
		request.Header.Set("Sec-Fetch-Mode", "navigate")
		response := httptest.NewRecorder()

		gateway.ServeHTTP(response, request)

		if response.Code != http.StatusNotFound || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("response = %d %q", response.Code, response.Header().Get("Content-Type"))
		}
		var body map[string]string
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if body["error"] != "route_not_found" || body["message"] == "" {
			t.Fatalf("unexpected JSON body: %#v", body)
		}
		if requestID := response.Header().Get("X-Request-ID"); requestID == "" || body["request_id"] != requestID {
			t.Fatalf("request ID mismatch: %q %#v", requestID, body)
		}
		if response.Header().Get("Cache-Control") != "no-store" || response.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Fatalf("missing API security headers: %#v", response.Header())
		}
	})

	t.Run("API request preserves JSON error", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "http://missing.api.test/no-such-api", nil)
		request.Header.Set("Accept", "application/json")
		response := httptest.NewRecorder()

		gateway.ServeHTTP(response, request)

		var body map[string]any
		if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatal(err)
		}
		if response.Code != http.StatusNotFound || body["error"] != "route_not_found" {
			t.Fatalf("response = %d %#v", response.Code, body)
		}
	})

	t.Run("fetch does not become a page navigation", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodGet, "http://missing.api.test/no-such-api", nil)
		request.Header.Set("Accept", "text/html")
		request.Header.Set("Sec-Fetch-Dest", "empty")
		request.Header.Set("Sec-Fetch-Mode", "cors")
		response := httptest.NewRecorder()

		gateway.ServeHTTP(response, request)

		if response.Code != http.StatusNotFound || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
			t.Fatalf("response = %d %q", response.Code, response.Header().Get("Content-Type"))
		}
	})

	t.Run("HEAD returns metadata without a body", func(t *testing.T) {
		request := httptest.NewRequest(http.MethodHead, "http://missing.api.test/no-such-page", nil)
		request.Header.Set("Accept", "text/html")
		response := httptest.NewRecorder()

		gateway.ServeHTTP(response, request)

		if response.Code != http.StatusNotFound || response.Body.Len() != 0 || response.Header().Get("Content-Length") == "" {
			t.Fatalf("response = %d length=%q body=%q", response.Code, response.Header().Get("Content-Length"), response.Body.String())
		}
	})
}

func TestGatewayReturnsJSONForUnmatchedPublishedOperation(t *testing.T) {
	const secret = "not-found-resource-secret"
	t.Setenv("TEST_NOT_FOUND_RESOURCE_SECRET", secret)
	identity := httptest.NewServer(http.NotFoundHandler())
	defer identity.Close()
	backend := httptest.NewServer(http.NotFoundHandler())
	defer backend.Close()
	cfg := testConfig(identity.URL, backend.URL, config.AuthDisabled)
	cfg.Identity.ResourceServerClientID = "gateway-data-plane"
	cfg.Identity.ResourceServerClientSecretEnv = "TEST_NOT_FOUND_RESOURCE_SECRET"
	cfg.SystemRoutes[0].ResourceURI = "https://orders.api.test"
	cfg.SystemRoutes[0].Operations = []config.OperationConfig{{Method: http.MethodGet, PathTemplate: "/published", OperationID: "published"}}
	gateway := newTestGateway(t, cfg)
	request := httptest.NewRequest(http.MethodGet, "http://orders.api.test/unpublished-page", nil)
	request.Header.Set("Accept", "text/html")
	request.Header.Set("Sec-Fetch-Dest", "document")
	request.Header.Set("Sec-Fetch-Mode", "navigate")
	response := httptest.NewRecorder()

	gateway.ServeHTTP(response, request)

	if response.Code != http.StatusNotFound || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
		t.Fatalf("response = %d %q", response.Code, response.Header().Get("Content-Type"))
	}
}

func newTestGateway(t *testing.T, cfg config.Config) *Gateway {
	t.Helper()
	gateway, err := New(cfg, newTestLimiter(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatal(err)
	}
	return gateway
}
