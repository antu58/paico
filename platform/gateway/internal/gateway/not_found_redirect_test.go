package gateway

import (
	"encoding/json"
	"github.com/antu58/paico/platform/gateway/internal/config"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestCustomNotFoundRedirect(t *testing.T) {
	pages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(200)
	}))
	defer pages.Close()
	target := pages.URL + "/login/404.html"
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Encoding", "identity")
		http.Error(w, "upstream missing", 404)
	}))
	defer backend.Close()
	for _, tc := range []struct {
		name, method, address, accept, dest string
		status                              int
		redirect                            bool
	}{
		{"unmatched route", "GET", "http://missing.api.test/gone?code=secret", "text/html", "document", 302, true},
		{"upstream page", "GET", "http://orders.api.test/gone", "text/html", "document", 302, true},
		{"HEAD", "HEAD", "http://missing.api.test/gone", "text/html", "document", 302, true},
		{"API", "GET", "http://missing.api.test/gone", "application/json", "", 404, false},
		{"fetch", "GET", "http://orders.api.test/gone", "text/html", "empty", 404, false},
		{"POST", "POST", "http://orders.api.test/gone", "text/html", "document", 404, false},
		{"missing custom page", "GET", "http://orders.api.test/login/404.html", "text/html", "document", 404, false},
		{"missing custom route", "GET", "http://missing.api.test/login/404.html?x=1", "text/html", "document", 404, false},
		{"missing custom trailing slash", "GET", "http://missing.api.test/login/404.html/", "text/html", "document", 404, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			cfg := testConfig(backend.URL, backend.URL, config.AuthDisabled)
			cfg.Server.NotFoundPageURL = target
			gateway := newTestGateway(t, cfg)
			r := httptest.NewRequest(tc.method, tc.address, nil)
			r.Header.Set("Accept", tc.accept)
			r.Header.Set("Sec-Fetch-Dest", tc.dest)
			w := httptest.NewRecorder()
			gateway.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status=%d body=%q", w.Code, w.Body.String())
			}
			location := w.Header().Get("Location")
			if tc.redirect && (location != target || w.Header().Get("Cache-Control") != "no-store" || w.Header().Get("Referrer-Policy") != "no-referrer") {
				t.Fatalf("redirect headers=%v", w.Header())
			}
			if !tc.redirect && location != "" {
				t.Fatalf("unexpected redirect %q", location)
			}
			if strings.Contains(location, "secret") {
				t.Fatal("request query leaked into redirect")
			}
			if tc.method == "HEAD" && w.Body.Len() != 0 {
				t.Fatal("HEAD returned a body")
			}
		})
	}
}

func TestCustomNotFoundForUnpublishedOperation(t *testing.T) {
	t.Setenv("TEST_NOT_FOUND_RESOURCE_SECRET", "not-found-resource-secret")
	backend := httptest.NewServer(http.NotFoundHandler())
	defer backend.Close()
	cfg := testConfig(backend.URL, backend.URL, config.AuthDisabled)
	pages := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(200)
	}))
	defer pages.Close()
	cfg.Server.NotFoundPageURL = pages.URL + "/login/404.html"
	cfg.Identity.ResourceServerClientSecretEnv = "TEST_NOT_FOUND_RESOURCE_SECRET"
	cfg.SystemRoutes[0].ResourceURI = "https://orders.api.test"
	cfg.SystemRoutes[0].Operations = []config.OperationConfig{{Method: "GET", PathTemplate: "/published", OperationID: "published"}}
	r := httptest.NewRequest("GET", "http://orders.api.test/unpublished", nil)
	r.Header.Set("Accept", "text/html")
	w := httptest.NewRecorder()
	newTestGateway(t, cfg).ServeHTTP(w, r)
	if w.Code != 302 || w.Header().Get("Location") != cfg.Server.NotFoundPageURL {
		t.Fatalf("response=%d %v", w.Code, w.Header())
	}
}

func TestMissingCustomPageFallsBackToBackendErrors(t *testing.T) {
	missing := httptest.NewServer(http.NotFoundHandler())
	defer missing.Close()
	const upstreamError = `{"error":"upstream_not_found","message":"resource missing"}`
	backend := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Upstream-Error", "preserved")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(upstreamError))
	}))
	defer backend.Close()
	cfg := testConfig(missing.URL, backend.URL, config.AuthDisabled)
	cfg.Server.NotFoundPageURL = missing.URL + "/404.html"
	gateway := newTestGateway(t, cfg)
	for _, host := range []string{"orders.api.test", "missing.api.test"} {
		t.Run(host, func(t *testing.T) {
			request := httptest.NewRequest("GET", "http://"+host+"/anything", nil)
			request.Header.Set("Accept", "text/html")
			response := httptest.NewRecorder()
			gateway.ServeHTTP(response, request)
			if response.Code != http.StatusNotFound || response.Header().Get("Location") != "" || !strings.HasPrefix(response.Header().Get("Content-Type"), "application/json") {
				t.Fatalf("fallback response=%d %v %s", response.Code, response.Header(), response.Body.String())
			}
			if host == "orders.api.test" {
				if response.Body.String() != upstreamError || response.Header().Get("X-Upstream-Error") != "preserved" {
					t.Fatalf("upstream error was replaced: %v %q", response.Header(), response.Body.String())
				}
			} else {
				var body map[string]string
				if err := json.Unmarshal(response.Body.Bytes(), &body); err != nil || body["error"] != "route_not_found" {
					t.Fatalf("gateway error=%v body=%q", err, response.Body.String())
				}
			}
		})
	}
}
