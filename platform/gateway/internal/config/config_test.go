package config

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestLoadAppliesServiceDomainConvention(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	path := filepath.Join(directory, "gateway.yaml")
	contents := `
server:
  http_addr: ":8080"
identity:
  base_url: "http://identity:18081"
routing:
  base_domains: ["api.example.com"]
security:
  allowed_upstream_dns_suffixes: ["orders"]
system_routes:
  - service: orders
    upstreams: ["http://orders:8080"]
    auth_mode: required
`
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if got := cfg.RouteHosts(cfg.SystemRoutes[0]); !slices.Equal(got, []string{"orders.api.example.com"}) {
		t.Fatalf("RouteHosts() = %v", got)
	}
	if cfg.SystemRoutes[0].AuthMode != AuthRequired {
		t.Fatalf("AuthMode = %q, want %q", cfg.SystemRoutes[0].AuthMode, AuthRequired)
	}
	if cfg.SystemRoutes[0].PathPrefix != "/" {
		t.Fatalf("PathPrefix = %q, want /", cfg.SystemRoutes[0].PathPrefix)
	}
}

func TestLoadRejectsUnknownField(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "gateway.yaml")
	if err := os.WriteFile(path, []byte(`
server:
  http_addr: ":8080"
identity:
  base_url: "http://identity:18081"
routing:
  base_domains: ["api.example.com"]
system_routes:
  - service: orders
    upstreams: ["http://orders:8080"]
    auth_mode: required
    typo_field: true
`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "typo_field") {
		t.Fatalf("Load() error = %v, want unknown field error", err)
	}
}

func TestLoadRejectsImplicitSystemRouteAuthentication(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "gateway.yaml")
	if err := os.WriteFile(path, []byte(`
identity:
  base_url: "http://identity:18081"
routing:
  base_domains: ["api.example.com"]
system_routes:
  - service: orders
    upstreams: ["http://orders:8080"]
`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "auth_mode is required") {
		t.Fatalf("Load() error = %v, want explicit auth_mode error", err)
	}
}

func TestRuntimeContractDefaults(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Identity:        IdentityConfig{BaseURL: "http://identity:18081"},
		RuntimeContract: RuntimeContractConfig{File: "/etc/gateway/runtime.json", GatewayGroup: "INTEGRATION-3060"},
		Security:        SecurityConfig{AllowedUpstreamDNSSuffixes: []string{"identity"}},
		SystemRoutes: []RouteConfig{{
			Service: "identity", Hosts: []string{"api.example.test"}, Upstreams: []string{"http://identity:18081"}, AuthMode: AuthDisabled,
		}},
	}
	if err := cfg.ApplyDefaultsAndValidate(); err != nil {
		t.Fatalf("ApplyDefaultsAndValidate() error = %v", err)
	}
	if cfg.RuntimeContract.GatewayGroup != "integration-3060" || cfg.RuntimeContract.MaxBytes != 2<<20 {
		t.Fatalf("runtime contract defaults = %#v", cfg.RuntimeContract)
	}
	if cfg.RuntimeGatewayGroup() != "integration-3060" {
		t.Fatalf("RuntimeGatewayGroup() = %q", cfg.RuntimeGatewayGroup())
	}
}

func TestRuntimeContractRequiresAbsoluteFile(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Identity:        IdentityConfig{BaseURL: "http://identity:18081"},
		RuntimeContract: RuntimeContractConfig{File: "runtime.json"},
		Security:        SecurityConfig{AllowedUpstreamDNSSuffixes: []string{"identity"}},
		SystemRoutes: []RouteConfig{{
			Service: "identity", Hosts: []string{"api.example.test"}, Upstreams: []string{"http://identity:18081"}, AuthMode: AuthDisabled,
		}},
	}
	err := cfg.ApplyDefaultsAndValidate()
	if err == nil || !strings.Contains(err.Error(), "must be an absolute path") {
		t.Fatalf("relative static runtime file error = %v", err)
	}
}

func TestConfigRejectsDuplicateHostAndPath(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Identity: IdentityConfig{BaseURL: "http://identity:18081"},
		Routing:  RoutingConfig{BaseDomains: []string{"api.example.com"}},
		Security: SecurityConfig{AllowedUpstreamDNSSuffixes: []string{"orders", "orders-v2"}},
		SystemRoutes: []RouteConfig{
			{Service: "orders", Upstreams: []string{"http://orders:8080"}, AuthMode: AuthRequired},
			{Service: "orders", Upstreams: []string{"http://orders-v2:8080"}, AuthMode: AuthRequired},
		},
	}
	err := cfg.ApplyDefaultsAndValidate()
	if err == nil || !strings.Contains(err.Error(), "duplicate host/path") {
		t.Fatalf("ApplyDefaultsAndValidate() error = %v", err)
	}
}

func TestConfigRejectsBlockedLiteralUpstream(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Identity: IdentityConfig{BaseURL: "http://identity:18081"},
		Routing:  RoutingConfig{BaseDomains: []string{"api.example.com"}},
		SystemRoutes: []RouteConfig{{
			Service:   "metadata",
			Upstreams: []string{"http://169.254.169.254/latest/meta-data"},
			AuthMode:  AuthRequired,
		}},
	}
	err := cfg.ApplyDefaultsAndValidate()
	if err == nil || !strings.Contains(err.Error(), "blocked IP address") {
		t.Fatalf("ApplyDefaultsAndValidate() error = %v", err)
	}
}

func TestConfigRejectsUpstreamOutsideExplicitAllowlist(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Identity: IdentityConfig{BaseURL: "http://identity:18081"},
		Routing:  RoutingConfig{BaseDomains: []string{"api.example.com"}},
		Security: SecurityConfig{AllowedUpstreamDNSSuffixes: []string{"orders.internal"}},
		SystemRoutes: []RouteConfig{{
			Service: "orders", Upstreams: []string{"http://attacker.example:8080"}, AuthMode: AuthRequired,
		}},
	}
	err := cfg.ApplyDefaultsAndValidate()
	if err == nil || !strings.Contains(err.Error(), "outside the configured DNS namespace allowlist") {
		t.Fatalf("ApplyDefaultsAndValidate() error = %v", err)
	}
}

func TestConfigRejectsAmbiguousRoutePaths(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Identity: IdentityConfig{BaseURL: "http://identity:18081"},
		Routing:  RoutingConfig{BaseDomains: []string{"api.example.com"}},
		SystemRoutes: []RouteConfig{{
			Service:            "orders",
			PathPrefix:         "/api/../private",
			PublicPathPrefixes: []string{"/public/..;"},
			Upstreams:          []string{"http://orders:8080"},
			AuthMode:           AuthRequired,
		}},
	}
	err := cfg.ApplyDefaultsAndValidate()
	if err == nil || !strings.Contains(err.Error(), "unambiguous path") {
		t.Fatalf("ApplyDefaultsAndValidate() error = %v", err)
	}
}

func TestBackendCAFileMustBeAbsolute(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Identity: IdentityConfig{BaseURL: "http://identity:18081"},
		Routing:  RoutingConfig{BaseDomains: []string{"api.example.com"}},
		Security: SecurityConfig{BackendCAFile: "certs/backend-ca.crt"},
		SystemRoutes: []RouteConfig{{
			Service: "orders", Upstreams: []string{"http://orders:8080"}, AuthMode: AuthRequired,
		}},
	}
	err := cfg.ApplyDefaultsAndValidate()
	if err == nil || !strings.Contains(err.Error(), "backend_ca_file must be an absolute path") {
		t.Fatalf("ApplyDefaultsAndValidate() error = %v", err)
	}
}

func TestProductionEnvironmentRequiresBackendTLS(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Environment: "production",
		Identity:    IdentityConfig{BaseURL: "http://identity:18081"},
		Routing:     RoutingConfig{BaseDomains: []string{"api.example.com"}},
		SystemRoutes: []RouteConfig{{
			Service:   "orders",
			Upstreams: []string{"http://orders:8080"},
			AuthMode:  AuthRequired,
		}},
	}
	err := cfg.ApplyDefaultsAndValidate()
	if err == nil || !strings.Contains(err.Error(), "production environment requires security.require_backend_tls: true") {
		t.Fatalf("ApplyDefaultsAndValidate() error = %v", err)
	}
}

func TestRuntimeProductionEnvironmentCannotDowngradeDevelopmentConfig(t *testing.T) {
	t.Parallel()
	cfg := Config{Environment: "development"}
	err := cfg.ValidateEnvironment("production")
	if err == nil || !strings.Contains(err.Error(), "requires security.require_backend_tls: true") {
		t.Fatalf("ValidateEnvironment() error = %v", err)
	}
}

func TestProductionAllowsOnlyExplicitSameNetworkPlaintextOrigin(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Environment: "production",
		Identity:    IdentityConfig{BaseURL: "https://identity.example.test"},
		Routing:     RoutingConfig{BaseDomains: []string{"api.example.test"}},
		Security: SecurityConfig{
			RequireBackendTLS:          true,
			AllowedUpstreamCIDRs:       []string{"192.0.2.0/24"},
			AllowedUpstreamDNSSuffixes: []string{"example-backend"},
			PlaintextUpstreamOrigins:   []string{"http://example-backend:19090"},
		},
		SystemRoutes: []RouteConfig{{
			Service: "example", Hosts: []string{"api.example.test"}, Upstreams: []string{"http://example-backend:19090"}, AuthMode: AuthRequired,
		}},
	}
	if err := cfg.ApplyDefaultsAndValidate(); err != nil {
		t.Fatalf("ApplyDefaultsAndValidate() error = %v", err)
	}
	if got := cfg.Security.PlaintextUpstreamOrigins; len(got) != 1 || got[0] != "http://example-backend:19090" {
		t.Fatalf("normalized plaintext origins = %v", got)
	}
}

func TestProductionRejectsUnregisteredPlaintextOrigin(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Environment: "production",
		Identity:    IdentityConfig{BaseURL: "https://identity.example.test"},
		Routing:     RoutingConfig{BaseDomains: []string{"api.example.test"}},
		Security: SecurityConfig{
			RequireBackendTLS:          true,
			AllowedUpstreamCIDRs:       []string{"192.0.2.0/24"},
			AllowedUpstreamDNSSuffixes: []string{"example-backend"},
		},
		SystemRoutes: []RouteConfig{{
			Service: "example", Hosts: []string{"api.example.test"}, Upstreams: []string{"http://example-backend:19090"}, AuthMode: AuthRequired,
		}},
	}
	err := cfg.ApplyDefaultsAndValidate()
	if err == nil || !strings.Contains(err.Error(), "plaintext_upstream_origins") {
		t.Fatalf("ApplyDefaultsAndValidate() error = %v", err)
	}
}

func TestPlaintextOriginRequiresExplicitPortAndPostResolutionCIDR(t *testing.T) {
	t.Parallel()
	_, err := NormalizePlaintextOrigins([]string{"http://example-backend"}, nil, []string{"192.0.2.0/24"}, []string{"example-backend"})
	if err == nil || !strings.Contains(err.Error(), "explicit port") {
		t.Fatalf("missing port error = %v", err)
	}
	_, err = NormalizePlaintextOrigins([]string{"http://example-backend:19090"}, nil, nil, []string{"example-backend"})
	if err == nil || !strings.Contains(err.Error(), "allowed CIDR") {
		t.Fatalf("missing CIDR error = %v", err)
	}
}

func TestRouteForwardAccessKeyRequiresExplicitEnablement(t *testing.T) {
	t.Parallel()
	enabled := true
	disabled := false
	cfg := Config{}
	if cfg.RouteForwardsAccessKey(RouteConfig{}) {
		t.Fatal("route without an explicit setting must not forward access keys")
	}
	if !cfg.RouteForwardsAccessKey(RouteConfig{ForwardAccessKey: &enabled}) {
		t.Fatal("route override should enable access key forwarding")
	}
	if cfg.RouteForwardsAccessKey(RouteConfig{ForwardAccessKey: &disabled}) {
		t.Fatal("explicitly disabled route must not forward access keys")
	}
}

func TestRequireBackendTLSRejectsPlaintextUpstream(t *testing.T) {
	t.Parallel()
	cfg := Config{
		Identity: IdentityConfig{BaseURL: "https://identity.example.com"},
		Routing:  RoutingConfig{BaseDomains: []string{"api.example.com"}},
		Security: SecurityConfig{RequireBackendTLS: true},
		SystemRoutes: []RouteConfig{{
			Service:   "orders",
			Upstreams: []string{"http://orders:8080"},
			AuthMode:  AuthRequired,
		}},
	}
	err := cfg.ApplyDefaultsAndValidate()
	if err == nil || !strings.Contains(err.Error(), "must use https") {
		t.Fatalf("ApplyDefaultsAndValidate() error = %v", err)
	}
}
