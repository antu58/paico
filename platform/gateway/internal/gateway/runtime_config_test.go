package gateway

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/paico/platform/gateway/internal/config"
)

func TestApplyRuntimeConfigAtomicallyMergesBusinessRoutes(t *testing.T) {
	t.Parallel()
	cfg := testConfig("http://identity.test", "http://old.test", config.AuthDisabled)
	cfg.SystemRoutes[0].AllowedUpstreamDNSSuffixes = []string{"old.test"}
	cfg.RuntimeContract = config.RuntimeContractConfig{File: "/etc/gateway/runtime.json", GatewayGroup: "api-default"}
	if err := cfg.ApplyDefaultsAndValidate(); err != nil {
		t.Fatal(err)
	}
	initial, err := newRouter(cfg)
	if err != nil {
		t.Fatal(err)
	}
	gateway := &Gateway{
		config: cfg, logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		identity: &identityClient{clientID: "gateway-test", clientSecret: "runtime-config-test-secret"},
	}
	gateway.router.Store(initial)

	runtime := config.RuntimeConfig{
		Version:      7,
		GatewayGroup: "api-default",
		Routes: []config.BusinessRouteConfig{{
			Service:                    "inventory",
			Hosts:                      []string{"inventory.api.test"},
			Upstreams:                  []string{"http://inventory.test:8080"},
			ResourceURI:                "https://api.test/inventory",
			Operations:                 []config.OperationConfig{{Method: "GET", PathTemplate: "/items", OperationID: "listItems"}},
			AllowedUpstreamDNSSuffixes: []string{"inventory.test"},
		}},
	}
	if err := gateway.applyRuntimeConfig(runtime); err != nil {
		t.Fatalf("applyRuntimeConfig() error = %v", err)
	}
	if got := gateway.runtimeVersion.Load(); got != 7 {
		t.Fatalf("runtime version = %d", got)
	}
	current := gateway.router.Load()
	if current.match("orders.api.test", "/") == nil {
		t.Fatal("system route disappeared after business runtime activation")
	}
	matched := current.match("inventory.api.test", "/items")
	if matched == nil || matched.config.Service != "inventory" {
		t.Fatalf("runtime route = %#v", matched)
	}
}

func TestNewLoadsRequiredRuntimeContract(t *testing.T) {
	identity := httptest.NewServer(http.NotFoundHandler())
	defer identity.Close()
	backend := httptest.NewServer(http.NotFoundHandler())
	defer backend.Close()
	runtimePath := filepath.Join(t.TempDir(), "runtime.json")
	runtime := config.RuntimeConfig{
		Version:      12,
		GatewayGroup: "integration-3060",
		Routes: []config.BusinessRouteConfig{{
			Service:              "uav",
			Hosts:                []string{"integration-3060.example.test"},
			PathPrefix:           "/api/uav",
			Upstreams:            []string{backend.URL},
			ResourceURI:          "https://integration-3060.example.test/api/uav",
			Operations:           []config.OperationConfig{{Method: "GET", PathTemplate: "/api/uav/me", OperationID: "getMe"}},
			AllowedUpstreamCIDRs: []string{"127.0.0.0/8"},
		}},
	}
	payload, err := json.Marshal(runtime)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(runtimePath, payload, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := testConfig(identity.URL, backend.URL, config.AuthDisabled)
	cfg.Identity.ResourceServerClientSecretEnv = "TEST_RUNTIME_CONTRACT_IDENTITY_SECRET"
	cfg.RuntimeContract = config.RuntimeContractConfig{File: runtimePath, GatewayGroup: "integration-3060"}
	t.Setenv(cfg.Identity.ResourceServerClientSecretEnv, "runtime-contract-identity-secret")
	gateway, err := New(cfg, newTestLimiter(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err != nil {
		t.Fatalf("New() error = %v", err)
	}
	if gateway.runtimeVersion.Load() != 12 {
		t.Fatalf("runtime version = %d", gateway.runtimeVersion.Load())
	}
	matched := gateway.router.Load().match("integration-3060.example.test", "/api/uav/me")
	if matched == nil || matched.config.Service != "uav" {
		t.Fatalf("runtime contract route = %#v", matched)
	}
}

func TestNewFailsClosedWhenRuntimeContractIsMissing(t *testing.T) {
	t.Parallel()
	identity := httptest.NewServer(http.NotFoundHandler())
	defer identity.Close()
	backend := httptest.NewServer(http.NotFoundHandler())
	defer backend.Close()
	cfg := testConfig(identity.URL, backend.URL, config.AuthDisabled)
	cfg.RuntimeContract = config.RuntimeContractConfig{File: filepath.Join(t.TempDir(), "missing.json"), GatewayGroup: "integration-3060"}
	_, err := New(cfg, newTestLimiter(), slog.New(slog.NewTextHandler(io.Discard, nil)))
	if err == nil || !strings.Contains(err.Error(), "load runtime contract") {
		t.Fatalf("New() missing runtime contract error = %v", err)
	}
}

func TestApplyRuntimeConfigRejectsWrongGatewayGroup(t *testing.T) {
	t.Parallel()
	gateway := &Gateway{
		config: config.Config{RuntimeContract: config.RuntimeContractConfig{GatewayGroup: "api-default"}},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	err := gateway.applyRuntimeConfig(config.RuntimeConfig{Version: 1, GatewayGroup: "media"})
	if err == nil {
		t.Fatal("expected gateway group mismatch")
	}
}

func TestApplyRuntimeConfigRejectsBusinessRouteWithoutTargetPolicy(t *testing.T) {
	t.Parallel()
	gateway := &Gateway{
		config: config.Config{RuntimeContract: config.RuntimeContractConfig{GatewayGroup: "api-default"}},
		logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
	}
	err := gateway.applyRuntimeConfig(config.RuntimeConfig{Version: 1, GatewayGroup: "api-default", Routes: []config.BusinessRouteConfig{{Service: "orders"}}})
	if err == nil || !strings.Contains(err.Error(), "missing its deployment target upstream policy") {
		t.Fatalf("missing policy error = %v", err)
	}
}
