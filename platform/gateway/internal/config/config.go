package config

import (
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"os"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"gopkg.in/yaml.v3"
)

const (
	AuthRequired = "required"
	AuthOptional = "optional"
	AuthDisabled = "disabled"
)

var (
	serviceNamePattern  = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)
	gatewayGroupPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9._-]{0,62}$`)
)

type Duration time.Duration

func (d *Duration) UnmarshalText(text []byte) error {
	parsed, err := time.ParseDuration(strings.TrimSpace(string(text)))
	if err != nil {
		return err
	}
	*d = Duration(parsed)
	return nil
}

func (d Duration) Value() time.Duration {
	return time.Duration(d)
}

type Config struct {
	Environment     string                `yaml:"environment"`
	Server          ServerConfig          `yaml:"server"`
	Identity        IdentityConfig        `yaml:"identity"`
	RuntimeContract RuntimeContractConfig `yaml:"runtime_contract"`
	Routing         RoutingConfig         `yaml:"routing"`
	Security        SecurityConfig        `yaml:"security"`
	SystemRoutes    []RouteConfig         `yaml:"system_routes"`
}

type ServerConfig struct {
	NotFoundPageURL               string   `yaml:"not_found_page_url"`
	HTTPAddr                      string   `yaml:"http_addr"`
	HTTPSAddr                     string   `yaml:"https_addr"`
	TLSCertFile                   string   `yaml:"tls_cert_file"`
	TLSKeyFile                    string   `yaml:"tls_key_file"`
	RedirectHTTPToHTTPS           bool     `yaml:"redirect_http_to_https"`
	ReadHeaderTimeout             Duration `yaml:"read_header_timeout"`
	UpstreamResponseHeaderTimeout Duration `yaml:"upstream_response_header_timeout"`
	IdleTimeout                   Duration `yaml:"idle_timeout"`
	ShutdownTimeout               Duration `yaml:"shutdown_timeout"`
	MaxHeaderBytes                int      `yaml:"max_header_bytes"`
	MaxBodyBytes                  int64    `yaml:"max_body_bytes"`
}

type IdentityConfig struct {
	BaseURL                       string   `yaml:"base_url"`
	UserInfoPath                  string   `yaml:"userinfo_path"`
	IntrospectionPath             string   `yaml:"introspection_path"`
	ResourceServerClientID        string   `yaml:"resource_server_client_id"`
	ResourceServerClientSecretEnv string   `yaml:"resource_server_client_secret_env"`
	ReadyPath                     string   `yaml:"ready_path"`
	Timeout                       Duration `yaml:"timeout"`
	CacheTTL                      Duration `yaml:"cache_ttl"`
	NegativeCacheTTL              Duration `yaml:"negative_cache_ttl"`
}

type RuntimeContractConfig struct {
	File         string `yaml:"file"`
	GatewayGroup string `yaml:"gateway_group"`
	MaxBytes     int64  `yaml:"max_bytes"`
}

type RoutingConfig struct {
	BaseDomains          []string `yaml:"base_domains" json:"base_domains"`
	AllowBareServiceHost bool     `yaml:"allow_bare_service_host" json:"allow_bare_service_host"`
}

type SecurityConfig struct {
	TrustedProxyCIDRs          []string        `yaml:"trusted_proxy_cidrs"`
	BlockedUpstreamCIDRs       []string        `yaml:"blocked_upstream_cidrs"`
	AllowedUpstreamCIDRs       []string        `yaml:"allowed_upstream_cidrs"`
	AllowedUpstreamDNSSuffixes []string        `yaml:"allowed_upstream_dns_suffixes"`
	PlaintextUpstreamOrigins   []string        `yaml:"plaintext_upstream_origins"`
	RequireBackendTLS          bool            `yaml:"require_backend_tls"`
	BackendCAFile              string          `yaml:"backend_ca_file"`
	RateLimit                  RateLimitConfig `yaml:"rate_limit"`
	Duplicate                  DuplicateConfig `yaml:"duplicate_request"`
}

type RateLimitConfig struct {
	RequestsPerSecond float64  `yaml:"requests_per_second"`
	Burst             int      `yaml:"burst"`
	MaxConcurrent     int      `yaml:"max_concurrent"`
	StateTTL          Duration `yaml:"state_ttl"`
}

type DuplicateConfig struct {
	Window      Duration `yaml:"window"`
	MaxRequests int      `yaml:"max_requests"`
}

type RouteConfig struct {
	Service                    string            `yaml:"service" json:"service"`
	Hosts                      []string          `yaml:"hosts" json:"hosts"`
	PathPrefix                 string            `yaml:"path_prefix" json:"path_prefix"`
	StripPrefix                bool              `yaml:"strip_prefix" json:"strip_prefix"`
	Upstreams                  []string          `yaml:"upstreams" json:"upstreams"`
	PreserveHost               bool              `yaml:"preserve_host" json:"preserve_host"`
	AuthMode                   string            `yaml:"auth_mode" json:"auth_mode"`
	PublicPathPrefixes         []string          `yaml:"public_path_prefixes" json:"public_path_prefixes"`
	ForwardAccessKey           *bool             `yaml:"forward_access_key,omitempty" json:"forward_access_key,omitempty"`
	ResourceURI                string            `yaml:"resource_uri,omitempty" json:"resource_uri,omitempty"`
	Operations                 []OperationConfig `yaml:"operations,omitempty" json:"operations,omitempty"`
	AllowedUpstreamCIDRs       []string          `yaml:"allowed_upstream_cidrs,omitempty" json:"allowed_upstream_cidrs,omitempty"`
	AllowedUpstreamDNSSuffixes []string          `yaml:"allowed_upstream_dns_suffixes,omitempty" json:"allowed_upstream_dns_suffixes,omitempty"`
}

type OperationConfig struct {
	Method       string                  `yaml:"method" json:"method"`
	PathTemplate string                  `yaml:"path_template" json:"path_template"`
	OperationID  string                  `yaml:"operation_id" json:"operation_id"`
	Security     OperationSecurityConfig `yaml:"security" json:"security"`
}

type OperationSecurityConfig struct {
	Alternatives []SecurityAlternativeConfig `yaml:"alternatives" json:"alternatives"`
}

type SecurityAlternativeConfig struct {
	Requirements []SecurityRequirementConfig `yaml:"requirements" json:"requirements"`
}

type SecurityRequirementConfig struct {
	Scheme string   `yaml:"scheme" json:"scheme"`
	Type   string   `yaml:"type" json:"type"`
	Scopes []string `yaml:"scopes" json:"scopes"`
}

// BusinessRouteConfig is the deployment-produced runtime contract model.
// Authorization is intentionally absent: active OpenAPI operations are its
// only policy source. Protocol/system routes continue to use RouteConfig.
type BusinessRouteConfig struct {
	Service                    string            `json:"service"`
	Hosts                      []string          `json:"hosts"`
	PathPrefix                 string            `json:"path_prefix"`
	StripPrefix                bool              `json:"strip_prefix"`
	Upstreams                  []string          `json:"upstreams"`
	PreserveHost               bool              `json:"preserve_host"`
	ResourceURI                string            `json:"resource_uri"`
	Operations                 []OperationConfig `json:"operations"`
	AllowedUpstreamCIDRs       []string          `json:"allowed_upstream_cidrs"`
	AllowedUpstreamDNSSuffixes []string          `json:"allowed_upstream_dns_suffixes"`
}

func (c Config) RouteForwardsAccessKey(route RouteConfig) bool {
	return route.ForwardAccessKey != nil && *route.ForwardAccessKey
}

type RuntimeConfig struct {
	Version      int64                 `json:"version"`
	GatewayGroup string                `json:"gateway_group"`
	Routes       []BusinessRouteConfig `json:"business_routes"`
}

func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("read config %q: %w", path, err)
	}
	var cfg Config
	decoder := yaml.NewDecoder(strings.NewReader(string(data)))
	decoder.KnownFields(true)
	if err := decoder.Decode(&cfg); err != nil {
		return Config{}, fmt.Errorf("decode config %q: %w", path, err)
	}
	if value, ok := os.LookupEnv("GATEWAY_NOT_FOUND_PAGE_URL"); ok {
		cfg.Server.NotFoundPageURL = strings.TrimSpace(value)
	}
	if err := cfg.ApplyDefaultsAndValidate(); err != nil {
		return Config{}, fmt.Errorf("validate config %q: %w", path, err)
	}
	return cfg, nil
}

func (c *Config) ApplyDefaultsAndValidate() error {
	c.applyDefaults()

	var issues []error
	if err := c.ValidateEnvironment(c.Environment); err != nil {
		issues = append(issues, err)
	}
	if c.Server.HTTPAddr == "" && c.Server.HTTPSAddr == "" {
		issues = append(issues, errors.New("server.http_addr or server.https_addr is required"))
	}
	if c.Server.HTTPSAddr != "" && (c.Server.TLSCertFile == "" || c.Server.TLSKeyFile == "") {
		issues = append(issues, errors.New("server.tls_cert_file and server.tls_key_file are required when https_addr is enabled"))
	}
	if c.Server.RedirectHTTPToHTTPS && (c.Server.HTTPAddr == "" || c.Server.HTTPSAddr == "") {
		issues = append(issues, errors.New("redirect_http_to_https requires both http_addr and https_addr"))
	}
	if c.Server.MaxHeaderBytes < 1 || c.Server.MaxBodyBytes < 1 {
		issues = append(issues, errors.New("server byte limits must be positive"))
	}
	if c.Server.ReadHeaderTimeout.Value() <= 0 || c.Server.UpstreamResponseHeaderTimeout.Value() <= 0 || c.Server.IdleTimeout.Value() <= 0 || c.Server.ShutdownTimeout.Value() <= 0 {
		issues = append(issues, errors.New("server timeouts must be positive"))
	}

	if c.Server.NotFoundPageURL != "" {
		page, err := validateHTTPURL("server.not_found_page_url", c.Server.NotFoundPageURL)
		if err != nil {
			issues = append(issues, err)
		} else if page.User != nil || page.RawQuery != "" || page.ForceQuery || page.Fragment != "" || !validRoutingPath(page.Path) {
			issues = append(issues, errors.New("server.not_found_page_url requires an absolute HTTP(S) URL with a normalized path and no credentials, query or fragment"))
		}
	}

	identityURL, err := validateHTTPURL("identity.base_url", c.Identity.BaseURL)
	if err != nil {
		issues = append(issues, err)
	} else if identityURL.RawQuery != "" || identityURL.Fragment != "" {
		issues = append(issues, errors.New("identity.base_url must not contain query or fragment"))
	} else if err := c.validateBackendTransport("identity.base_url", identityURL); err != nil {
		issues = append(issues, err)
	}
	if !strings.HasPrefix(c.Identity.UserInfoPath, "/") || !strings.HasPrefix(c.Identity.IntrospectionPath, "/") || !strings.HasPrefix(c.Identity.ReadyPath, "/") {
		issues = append(issues, errors.New("identity paths must start with /"))
	}
	if c.Identity.ResourceServerClientID == "" || c.Identity.ResourceServerClientSecretEnv == "" {
		issues = append(issues, errors.New("identity resource server client id and secret environment variable are required"))
	}
	if c.Identity.Timeout.Value() <= 0 || c.Identity.CacheTTL.Value() < 0 || c.Identity.NegativeCacheTTL.Value() < 0 {
		issues = append(issues, errors.New("identity timeout must be positive and cache TTLs must not be negative"))
	}
	if c.RuntimeContract.File != "" {
		if !filepath.IsAbs(c.RuntimeContract.File) {
			issues = append(issues, errors.New("runtime_contract.file must be an absolute path"))
		}
		if !gatewayGroupPattern.MatchString(c.RuntimeContract.GatewayGroup) {
			issues = append(issues, errors.New("runtime_contract.gateway_group is invalid"))
		}
		if c.RuntimeContract.MaxBytes < 1 {
			issues = append(issues, errors.New("runtime_contract.max_bytes must be positive"))
		}
	} else if c.RuntimeContract.GatewayGroup != "" || c.RuntimeContract.MaxBytes != 0 {
		issues = append(issues, errors.New("runtime_contract.file is required when runtime contract options are configured"))
	}

	for i, domain := range c.Routing.BaseDomains {
		normalized, err := normalizeHost(domain)
		if err != nil {
			issues = append(issues, fmt.Errorf("routing.base_domains[%d]: %w", i, err))
			continue
		}
		c.Routing.BaseDomains[i] = normalized
	}
	c.Routing.BaseDomains = dedupe(c.Routing.BaseDomains)

	if c.Security.RateLimit.RequestsPerSecond <= 0 || c.Security.RateLimit.Burst < 1 || c.Security.RateLimit.MaxConcurrent < 1 || c.Security.RateLimit.StateTTL.Value() <= 0 {
		issues = append(issues, errors.New("security.rate_limit values must be positive"))
	}
	if c.Security.BackendCAFile != "" && !filepath.IsAbs(c.Security.BackendCAFile) {
		issues = append(issues, errors.New("security.backend_ca_file must be an absolute path"))
	}
	if c.Security.Duplicate.Window.Value() <= 0 || c.Security.Duplicate.MaxRequests < 1 {
		issues = append(issues, errors.New("security.duplicate_request values must be positive"))
	}
	for i, cidr := range c.Security.TrustedProxyCIDRs {
		if _, err := netip.ParsePrefix(strings.TrimSpace(cidr)); err != nil {
			issues = append(issues, fmt.Errorf("security.trusted_proxy_cidrs[%d]: %w", i, err))
		}
	}
	for i, cidr := range c.Security.BlockedUpstreamCIDRs {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(cidr))
		if err != nil {
			issues = append(issues, fmt.Errorf("security.blocked_upstream_cidrs[%d]: %w", i, err))
			continue
		}
		c.Security.BlockedUpstreamCIDRs[i] = prefix.Masked().String()
	}
	var policyErr error
	c.Security.AllowedUpstreamCIDRs, c.Security.AllowedUpstreamDNSSuffixes, policyErr = NormalizeUpstreamPolicy(c.Security.AllowedUpstreamCIDRs, c.Security.AllowedUpstreamDNSSuffixes)
	if policyErr != nil {
		issues = append(issues, fmt.Errorf("security upstream allowlist: %w", policyErr))
	}
	c.Security.PlaintextUpstreamOrigins, policyErr = NormalizePlaintextOrigins(c.Security.PlaintextUpstreamOrigins, c.Security.BlockedUpstreamCIDRs, c.Security.AllowedUpstreamCIDRs, c.Security.AllowedUpstreamDNSSuffixes)
	if policyErr != nil {
		issues = append(issues, fmt.Errorf("security plaintext upstream admission: %w", policyErr))
	}

	seenRoutes := make(map[string]struct{})
	if len(c.SystemRoutes) == 0 {
		issues = append(issues, errors.New("at least one system_route is required"))
	}
	for i := range c.SystemRoutes {
		if err := c.normalizeRoute(&c.SystemRoutes[i]); err != nil {
			issues = append(issues, fmt.Errorf("system_routes[%d]: %w", i, err))
			continue
		}
		for _, host := range c.RouteHosts(c.SystemRoutes[i]) {
			key := host + "\x00" + c.SystemRoutes[i].PathPrefix
			if _, exists := seenRoutes[key]; exists {
				issues = append(issues, fmt.Errorf("system_routes[%d]: duplicate host/path route %s%s", i, host, c.SystemRoutes[i].PathPrefix))
			}
			seenRoutes[key] = struct{}{}
		}
	}
	return errors.Join(issues...)
}

// MaterializeSystemRouteHosts resolves configured base-domain conventions into
// explicit hosts. The data plane calls this once at startup so a business
// runtime revision can be merged without changing the meaning of system routes.
func (c *Config) MaterializeSystemRouteHosts() {
	for index := range c.SystemRoutes {
		c.SystemRoutes[index].Hosts = c.RouteHosts(c.SystemRoutes[index])
	}
	c.Routing.BaseDomains = nil
	c.Routing.AllowBareServiceHost = false
}

func (c *Config) applyDefaults() {
	if strings.TrimSpace(c.Environment) == "" {
		c.Environment = "development"
	}
	c.Environment = strings.ToLower(strings.TrimSpace(c.Environment))
	if c.Server.HTTPAddr == "" && c.Server.HTTPSAddr == "" {
		c.Server.HTTPAddr = ":8080"
	}
	if c.Server.ReadHeaderTimeout == 0 {
		c.Server.ReadHeaderTimeout = Duration(5 * time.Second)
	}
	if c.Server.UpstreamResponseHeaderTimeout == 0 {
		c.Server.UpstreamResponseHeaderTimeout = Duration(30 * time.Second)
	}
	if c.Server.IdleTimeout == 0 {
		c.Server.IdleTimeout = Duration(60 * time.Second)
	}
	if c.Server.ShutdownTimeout == 0 {
		c.Server.ShutdownTimeout = Duration(15 * time.Second)
	}
	if c.Server.MaxHeaderBytes == 0 {
		c.Server.MaxHeaderBytes = 1 << 20
	}
	if c.Server.MaxBodyBytes == 0 {
		c.Server.MaxBodyBytes = 10 << 20
	}
	if c.Identity.BaseURL == "" {
		c.Identity.BaseURL = "http://identity-provider:18081"
	}
	c.Identity.BaseURL = strings.TrimRight(strings.TrimSpace(c.Identity.BaseURL), "/")
	if c.Identity.UserInfoPath == "" {
		c.Identity.UserInfoPath = "/oauth2/userinfo"
	}
	if c.Identity.IntrospectionPath == "" {
		c.Identity.IntrospectionPath = "/oauth2/introspect"
	}
	if c.Identity.ResourceServerClientID == "" {
		c.Identity.ResourceServerClientID = "gateway-data-plane"
	}
	if c.Identity.ResourceServerClientSecretEnv == "" {
		c.Identity.ResourceServerClientSecretEnv = "GATEWAY_IDENTITY_CLIENT_SECRET"
	}
	if c.Identity.ReadyPath == "" {
		c.Identity.ReadyPath = "/readyz"
	}
	if c.Identity.Timeout == 0 {
		c.Identity.Timeout = Duration(3 * time.Second)
	}
	if c.Identity.CacheTTL == 0 {
		c.Identity.CacheTTL = Duration(10 * time.Second)
	}
	if c.Identity.NegativeCacheTTL == 0 {
		c.Identity.NegativeCacheTTL = Duration(2 * time.Second)
	}
	c.RuntimeContract.File = strings.TrimSpace(c.RuntimeContract.File)
	if c.RuntimeContract.File != "" {
		if c.RuntimeContract.GatewayGroup == "" {
			c.RuntimeContract.GatewayGroup = "api-default"
		}
		c.RuntimeContract.GatewayGroup = strings.ToLower(strings.TrimSpace(c.RuntimeContract.GatewayGroup))
		if c.RuntimeContract.MaxBytes == 0 {
			c.RuntimeContract.MaxBytes = 2 << 20
		}
	}
	if c.Security.RateLimit.RequestsPerSecond == 0 {
		c.Security.RateLimit.RequestsPerSecond = 50
	}
	if c.Security.RateLimit.Burst == 0 {
		c.Security.RateLimit.Burst = 100
	}
	if c.Security.RateLimit.MaxConcurrent == 0 {
		c.Security.RateLimit.MaxConcurrent = 50
	}
	if c.Security.RateLimit.StateTTL == 0 {
		c.Security.RateLimit.StateTTL = Duration(10 * time.Minute)
	}
	if c.Security.Duplicate.Window == 0 {
		c.Security.Duplicate.Window = Duration(2 * time.Second)
	}
	if c.Security.Duplicate.MaxRequests == 0 {
		c.Security.Duplicate.MaxRequests = 20
	}
	if len(c.Security.BlockedUpstreamCIDRs) == 0 {
		c.Security.BlockedUpstreamCIDRs = []string{
			"0.0.0.0/8",
			"127.0.0.0/8",
			"169.254.0.0/16",
			"100.64.0.0/10",
			"224.0.0.0/4",
			"::/128",
			"::1/128",
			"fe80::/10",
			"ff00::/8",
		}
	}
}

// ValidateEnvironment applies deployment-specific invariants that cannot be
// inferred reliably from network addresses alone. Production launchers should
// pass "production" explicitly even when the YAML also declares it.
func (c Config) ValidateEnvironment(environment string) error {
	environment = strings.ToLower(strings.TrimSpace(environment))
	switch environment {
	case "development", "test":
		return nil
	case "production":
		if c.Server.NotFoundPageURL != "" && !strings.HasPrefix(c.Server.NotFoundPageURL, "https://") {
			return errors.New("production environment requires an HTTPS not-found page URL")
		}
		if !c.Security.RequireBackendTLS {
			return errors.New("production environment requires security.require_backend_tls: true")
		}
		if len(c.Security.PlaintextUpstreamOrigins) > 0 && len(c.Security.AllowedUpstreamCIDRs) == 0 {
			return errors.New("production plaintext upstream admission requires an allowed CIDR")
		}
		return nil
	default:
		return fmt.Errorf("unsupported gateway environment %q; expected development, test, or production", environment)
	}
}

func (c Config) RuntimeGatewayGroup() string {
	return c.RuntimeContract.GatewayGroup
}

func (c *Config) normalizeRoute(route *RouteConfig) error {
	var issues []error
	if len(route.AllowedUpstreamCIDRs) == 0 {
		route.AllowedUpstreamCIDRs = append([]string(nil), c.Security.AllowedUpstreamCIDRs...)
	}
	if len(route.AllowedUpstreamDNSSuffixes) == 0 {
		route.AllowedUpstreamDNSSuffixes = append([]string(nil), c.Security.AllowedUpstreamDNSSuffixes...)
	}
	var policyErr error
	route.AllowedUpstreamCIDRs, route.AllowedUpstreamDNSSuffixes, policyErr = NormalizeUpstreamPolicy(route.AllowedUpstreamCIDRs, route.AllowedUpstreamDNSSuffixes)
	if policyErr != nil {
		issues = append(issues, fmt.Errorf("upstream allowlist: %w", policyErr))
	}
	if len(route.AllowedUpstreamCIDRs) == 0 && len(route.AllowedUpstreamDNSSuffixes) == 0 {
		issues = append(issues, errors.New("an upstream CIDR or DNS suffix allowlist is required"))
	}
	route.Service = strings.ToLower(strings.TrimSpace(route.Service))
	if !serviceNamePattern.MatchString(route.Service) {
		issues = append(issues, fmt.Errorf("service %q must be a DNS label", route.Service))
	}
	if route.PathPrefix == "" {
		route.PathPrefix = "/"
	}
	if !validRoutingPath(route.PathPrefix) {
		issues = append(issues, errors.New("path_prefix must be an absolute, normalized, unambiguous path"))
	} else if route.PathPrefix != "/" {
		route.PathPrefix = strings.TrimRight(route.PathPrefix, "/")
	}
	for i, host := range route.Hosts {
		normalized, err := normalizeHost(host)
		if err != nil {
			issues = append(issues, fmt.Errorf("hosts[%d]: %w", i, err))
			continue
		}
		route.Hosts[i] = normalized
	}
	route.Hosts = dedupe(route.Hosts)
	if len(route.Hosts) == 0 && len(c.Routing.BaseDomains) == 0 && !c.Routing.AllowBareServiceHost {
		issues = append(issues, errors.New("hosts is required when no base_domains or bare service hosts are enabled"))
	}
	if len(route.Upstreams) == 0 {
		issues = append(issues, errors.New("at least one upstream is required"))
	}
	for i, raw := range route.Upstreams {
		upstream, err := validateHTTPURL(fmt.Sprintf("upstreams[%d]", i), raw)
		if err != nil {
			issues = append(issues, err)
			continue
		}
		if upstream.User != nil || upstream.RawQuery != "" || upstream.Fragment != "" {
			issues = append(issues, fmt.Errorf("upstreams[%d] must not contain userinfo, query, or fragment", i))
			continue
		}
		if err := c.validateBackendTransport(fmt.Sprintf("upstreams[%d]", i), upstream); err != nil {
			issues = append(issues, err)
			continue
		}
		if address, err := netip.ParseAddr(upstream.Hostname()); err == nil && addressDeniedByCIDRs(address, c.Security.BlockedUpstreamCIDRs) {
			issues = append(issues, fmt.Errorf("upstreams[%d] resolves to a blocked IP address", i))
			continue
		}
		if err := ValidateUpstreamAdmission(upstream, route.AllowedUpstreamCIDRs, route.AllowedUpstreamDNSSuffixes); err != nil {
			issues = append(issues, fmt.Errorf("upstreams[%d]: %w", i, err))
			continue
		}
		route.Upstreams[i] = strings.TrimRight(upstream.String(), "/")
	}
	route.AuthMode = normalizeAuthMode(route.AuthMode)
	if route.AuthMode == "" {
		issues = append(issues, errors.New("auth_mode is required for every system route"))
	}
	if !validAuthMode(route.AuthMode) {
		issues = append(issues, fmt.Errorf("invalid auth_mode %q", route.AuthMode))
	}
	for i, prefix := range route.PublicPathPrefixes {
		prefix = strings.TrimSpace(prefix)
		if !validRoutingPath(prefix) {
			issues = append(issues, fmt.Errorf("public_path_prefixes[%d] must be an absolute, normalized, unambiguous path", i))
			continue
		}
		if prefix != "/" {
			prefix = strings.TrimRight(prefix, "/")
		}
		route.PublicPathPrefixes[i] = prefix
	}
	route.PublicPathPrefixes = dedupe(route.PublicPathPrefixes)
	if len(route.Operations) > 0 {
		if _, err := validateHTTPURL("resource_uri", route.ResourceURI); err != nil {
			issues = append(issues, errors.New("resource_uri is required and must be an absolute HTTP(S) URI for operation routes"))
		}
		seenOperations := make(map[string]string, len(route.Operations))
		for index := range route.Operations {
			operation := &route.Operations[index]
			operation.Method = strings.ToUpper(strings.TrimSpace(operation.Method))
			operation.PathTemplate = strings.TrimSpace(operation.PathTemplate)
			operation.OperationID = strings.TrimSpace(operation.OperationID)
			if !validHTTPMethod(operation.Method) || !validOperationPathTemplate(operation.PathTemplate) || operation.OperationID == "" {
				issues = append(issues, fmt.Errorf("operations[%d] requires a standard HTTP method, valid path_template, and operation_id", index))
				continue
			}
			key := operation.Method + " " + canonicalOperationPath(operation.PathTemplate)
			if previous, exists := seenOperations[key]; exists {
				issues = append(issues, fmt.Errorf("operations[%d] is ambiguous with operation_id %q", index, previous))
			} else {
				seenOperations[key] = operation.OperationID
			}
			if err := validateOperationSecurity(operation.Security); err != nil {
				issues = append(issues, fmt.Errorf("operations[%d] security: %w", index, err))
			}
		}
	}
	return errors.Join(issues...)
}

func validHTTPMethod(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodTrace:
		return true
	default:
		return false
	}
}

func validOperationPathTemplate(value string) bool {
	if !validRoutingPath(value) {
		return false
	}
	parameters := make(map[string]struct{})
	for _, segment := range strings.Split(strings.Trim(value, "/"), "/") {
		if !strings.ContainsAny(segment, "{}") {
			continue
		}
		if len(segment) < 3 || segment[0] != '{' || segment[len(segment)-1] != '}' || strings.ContainsAny(segment[1:len(segment)-1], "{}") {
			return false
		}
		name := segment[1 : len(segment)-1]
		if _, exists := parameters[name]; exists {
			return false
		}
		parameters[name] = struct{}{}
	}
	return true
}

func canonicalOperationPath(value string) string {
	segments := strings.Split(value, "/")
	for index, segment := range segments {
		if strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}") {
			segments[index] = "{}"
		}
	}
	return strings.Join(segments, "/")
}

func validateOperationSecurity(security OperationSecurityConfig) error {
	for alternativeIndex, alternative := range security.Alternatives {
		if len(alternative.Requirements) > 1 {
			return fmt.Errorf("alternatives[%d] requires multiple independent credentials, which the data plane does not support", alternativeIndex)
		}
		seen := make(map[string]struct{}, len(alternative.Requirements))
		for requirementIndex, requirement := range alternative.Requirements {
			requirement.Scheme = strings.TrimSpace(requirement.Scheme)
			if requirement.Scheme == "" {
				return fmt.Errorf("alternatives[%d].requirements[%d] scheme is required", alternativeIndex, requirementIndex)
			}
			if _, exists := seen[requirement.Scheme]; exists {
				return fmt.Errorf("alternatives[%d] repeats scheme %q", alternativeIndex, requirement.Scheme)
			}
			seen[requirement.Scheme] = struct{}{}
			switch requirement.Type {
			case "oauth2", "openIdConnect", "http_bearer":
			default:
				return fmt.Errorf("unsupported security scheme type %q", requirement.Type)
			}
			for _, scope := range requirement.Scopes {
				if strings.TrimSpace(scope) == "" || strings.ContainsAny(scope, " \t\r\n") {
					return errors.New("scope must be non-empty and contain no whitespace")
				}
			}
		}
	}
	return nil
}

func validRoutingPath(value string) bool {
	if value == "" || !strings.HasPrefix(value, "/") || !utf8.ValidString(value) || strings.ContainsAny(value, "\\%;?#") {
		return false
	}
	for _, character := range value {
		if character < 0x20 || character == 0x7f {
			return false
		}
	}
	cleaned := pathpkg.Clean(value)
	if strings.HasSuffix(value, "/") && cleaned != "/" {
		cleaned += "/"
	}
	return cleaned == value
}

func (c Config) RouteHosts(route RouteConfig) []string {
	hosts := slices.Clone(route.Hosts)
	for _, domain := range c.Routing.BaseDomains {
		hosts = append(hosts, route.Service+"."+domain)
	}
	if c.Routing.AllowBareServiceHost {
		hosts = append(hosts, route.Service)
	}
	return dedupe(hosts)
}

func normalizeHost(value string) (string, error) {
	value = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), ".")
	if value == "" || strings.ContainsAny(value, "/?#@") {
		return "", fmt.Errorf("invalid host %q", value)
	}
	if host, port, err := net.SplitHostPort(value); err == nil {
		if port == "" {
			return "", fmt.Errorf("invalid host %q", value)
		}
		value = strings.Trim(host, "[]")
	}
	if strings.Contains(value, ":") {
		if _, err := netip.ParseAddr(strings.Trim(value, "[]")); err != nil {
			return "", fmt.Errorf("invalid host %q", value)
		}
	}
	return value, nil
}

func validateHTTPURL(field, raw string) (*url.URL, error) {
	parsed, err := url.Parse(strings.TrimSpace(raw))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return nil, fmt.Errorf("%s must be an absolute http or https URL", field)
	}
	return parsed, nil
}

func normalizeAuthMode(value string) string {
	return strings.ToLower(strings.TrimSpace(value))
}

func validAuthMode(value string) bool {
	return value == AuthRequired || value == AuthOptional || value == AuthDisabled
}

func addressDeniedByCIDRs(address netip.Addr, cidrs []string) bool {
	address = address.Unmap()
	for _, raw := range cidrs {
		prefix, err := netip.ParsePrefix(raw)
		if err == nil && prefix.Contains(address) {
			return true
		}
	}
	return false
}

func NormalizeUpstreamPolicy(cidrs, dnsSuffixes []string) ([]string, []string, error) {
	normalizedCIDRs := make([]string, 0, len(cidrs))
	for index, raw := range cidrs {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return nil, nil, fmt.Errorf("allowed_upstream_cidrs[%d]: %w", index, err)
		}
		normalizedCIDRs = append(normalizedCIDRs, prefix.Masked().String())
	}
	normalizedSuffixes := make([]string, 0, len(dnsSuffixes))
	for index, raw := range dnsSuffixes {
		suffix := strings.TrimPrefix(strings.TrimSuffix(strings.ToLower(strings.TrimSpace(raw)), "."), "*.")
		if suffix == "" || strings.ContainsAny(suffix, "/:@?#[]") {
			return nil, nil, fmt.Errorf("allowed_upstream_dns_suffixes[%d] is invalid", index)
		}
		if _, err := netip.ParseAddr(suffix); err == nil {
			return nil, nil, fmt.Errorf("allowed_upstream_dns_suffixes[%d] must be a DNS name", index)
		}
		for _, label := range strings.Split(suffix, ".") {
			if !serviceNamePattern.MatchString(label) {
				return nil, nil, fmt.Errorf("allowed_upstream_dns_suffixes[%d] contains an invalid DNS label", index)
			}
		}
		normalizedSuffixes = append(normalizedSuffixes, suffix)
	}
	normalizedCIDRs = dedupe(normalizedCIDRs)
	normalizedSuffixes = dedupe(normalizedSuffixes)
	sort.Strings(normalizedCIDRs)
	sort.Strings(normalizedSuffixes)
	return normalizedCIDRs, normalizedSuffixes, nil
}

// NormalizePlaintextOrigins turns the narrow same-host exception into exact
// origins. It deliberately requires an explicit port and the existing DNS/CIDR
// admission policy; a production caller cannot convert the exception into a
// global "backend TLS off" switch.
func NormalizePlaintextOrigins(origins, blockedCIDRs, allowedCIDRs, allowedDNSSuffixes []string) ([]string, error) {
	normalized := make([]string, 0, len(origins))
	for index, raw := range origins {
		parsed, err := validateHTTPURL(fmt.Sprintf("plaintext_upstream_origins[%d]", index), raw)
		if err != nil {
			return nil, err
		}
		if parsed.Scheme != "http" || parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || (parsed.Path != "" && parsed.Path != "/") {
			return nil, fmt.Errorf("plaintext_upstream_origins[%d] must be an HTTP origin without path, userinfo, query, or fragment", index)
		}
		if parsed.Port() == "" {
			return nil, fmt.Errorf("plaintext_upstream_origins[%d] must include an explicit port", index)
		}
		if address, addressErr := netip.ParseAddr(parsed.Hostname()); addressErr == nil && addressDeniedByCIDRs(address, blockedCIDRs) {
			return nil, fmt.Errorf("plaintext_upstream_origins[%d] uses a blocked IP address", index)
		}
		if err := ValidateUpstreamAdmission(parsed, allowedCIDRs, allowedDNSSuffixes); err != nil {
			return nil, fmt.Errorf("plaintext_upstream_origins[%d]: %w", index, err)
		}
		if _, addressErr := netip.ParseAddr(parsed.Hostname()); addressErr != nil && len(allowedCIDRs) == 0 {
			return nil, fmt.Errorf("plaintext_upstream_origins[%d] requires an allowed CIDR for post-resolution admission", index)
		}
		origin, err := canonicalOrigin(parsed)
		if err != nil {
			return nil, fmt.Errorf("plaintext_upstream_origins[%d]: %w", index, err)
		}
		normalized = append(normalized, origin)
	}
	normalized = dedupe(normalized)
	sort.Strings(normalized)
	return normalized, nil
}

func (c Config) validateBackendTransport(field string, parsed *url.URL) error {
	if parsed.Scheme == "https" || !c.Security.RequireBackendTLS {
		return nil
	}
	origin, err := canonicalOrigin(parsed)
	if err == nil && slices.Contains(c.Security.PlaintextUpstreamOrigins, origin) {
		return nil
	}
	return fmt.Errorf("%s must use https or match security.plaintext_upstream_origins when security.require_backend_tls is enabled", field)
}

func canonicalOrigin(parsed *url.URL) (string, error) {
	host := strings.ToLower(strings.TrimSuffix(parsed.Hostname(), "."))
	port := parsed.Port()
	if host == "" || port == "" {
		return "", errors.New("origin host and explicit port are required")
	}
	return (&url.URL{Scheme: strings.ToLower(parsed.Scheme), Host: net.JoinHostPort(host, port)}).String(), nil
}

func ValidateUpstreamAdmission(upstream *url.URL, allowedCIDRs, allowedDNSSuffixes []string) error {
	host := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(upstream.Hostname())), ".")
	if address, err := netip.ParseAddr(host); err == nil {
		if !addressAllowedByCIDRs(address, allowedCIDRs) {
			return fmt.Errorf("literal IP %s is outside the configured CIDR allowlist", address)
		}
		return nil
	}
	for _, suffix := range allowedDNSSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return nil
		}
	}
	return fmt.Errorf("DNS name %q is outside the configured DNS namespace allowlist", host)
}

func addressAllowedByCIDRs(address netip.Addr, cidrs []string) bool {
	address = address.Unmap()
	for _, raw := range cidrs {
		prefix, err := netip.ParsePrefix(raw)
		if err == nil && prefix.Contains(address) {
			return true
		}
	}
	return false
}

func dedupe(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}
