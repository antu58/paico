package gateway

import (
	"fmt"
	"net"
	"net/http"
	"net/url"
	pathpkg "path"
	"slices"
	"strings"
	"sync/atomic"
	"unicode/utf8"

	"github.com/antu58/paico/platform/gateway/internal/config"
)

type router struct {
	routes []*runtimeRoute
}

type runtimeRoute struct {
	config     config.RouteConfig
	hosts      map[string]struct{}
	upstreams  []*url.URL
	nextIndex  atomic.Uint64
	proxy      http.Handler
	policy     *upstreamDialPolicy
	operations []runtimeOperation
}

type runtimeOperation struct {
	config   config.OperationConfig
	segments []operationSegment
	static   int
}

type operationSegment struct {
	literal   string
	parameter bool
}

func newRouter(cfg config.Config) (*router, error) {
	routes := make([]*runtimeRoute, 0, len(cfg.SystemRoutes))
	for _, routeConfig := range cfg.SystemRoutes {
		policy, err := newUpstreamDialPolicy(cfg.Security.BlockedUpstreamCIDRs, routeConfig.AllowedUpstreamCIDRs, routeConfig.AllowedUpstreamDNSSuffixes)
		if err != nil {
			return nil, fmt.Errorf("compile upstream policy for service %q: %w", routeConfig.Service, err)
		}
		if err := policy.requireAllowedAddressesForOrigins(cfg.Security.PlaintextUpstreamOrigins); err != nil {
			return nil, fmt.Errorf("compile plaintext upstream policy for service %q: %w", routeConfig.Service, err)
		}
		route := &runtimeRoute{
			config:    routeConfig,
			hosts:     make(map[string]struct{}),
			upstreams: make([]*url.URL, 0, len(routeConfig.Upstreams)),
			policy:    policy,
		}
		for _, host := range cfg.RouteHosts(routeConfig) {
			route.hosts[host] = struct{}{}
		}
		for _, raw := range routeConfig.Upstreams {
			parsed, err := url.Parse(raw)
			if err != nil {
				return nil, fmt.Errorf("parse upstream %q: %w", raw, err)
			}
			route.upstreams = append(route.upstreams, parsed)
		}
		for _, operationConfig := range routeConfig.Operations {
			compiled := runtimeOperation{config: operationConfig}
			for _, segment := range splitOperationPath(operationConfig.PathTemplate) {
				parameter := strings.HasPrefix(segment, "{") && strings.HasSuffix(segment, "}")
				compiled.segments = append(compiled.segments, operationSegment{literal: segment, parameter: parameter})
				if !parameter {
					compiled.static++
				}
			}
			route.operations = append(route.operations, compiled)
		}
		slices.SortStableFunc(route.operations, func(a, b runtimeOperation) int {
			if a.static != b.static {
				return b.static - a.static
			}
			return len(b.segments) - len(a.segments)
		})
		routes = append(routes, route)
	}
	slices.SortStableFunc(routes, func(a, b *runtimeRoute) int {
		return len(b.config.PathPrefix) - len(a.config.PathPrefix)
	})
	return &router{routes: routes}, nil
}

func (r *runtimeRoute) matchOperation(method, requestPath string) (*config.OperationConfig, bool) {
	if len(r.operations) == 0 {
		return nil, false
	}
	segments := splitOperationPath(requestPath)
	for index := range r.operations {
		candidate := &r.operations[index]
		if candidate.config.Method != method || len(candidate.segments) != len(segments) {
			continue
		}
		matched := true
		for segmentIndex, expected := range candidate.segments {
			if !expected.parameter && expected.literal != segments[segmentIndex] {
				matched = false
				break
			}
		}
		if matched {
			return &candidate.config, true
		}
	}
	return nil, true
}

func splitOperationPath(value string) []string {
	if value == "/" {
		return nil
	}
	return strings.Split(strings.Trim(value, "/"), "/")
}

func (r *router) match(host, path string) *runtimeRoute {
	host = normalizeRequestHost(host)
	for _, route := range r.routes {
		if _, ok := route.hosts[host]; ok && pathMatchesPrefix(path, route.config.PathPrefix) {
			return route
		}
	}
	return nil
}

func (r *runtimeRoute) nextUpstream() *url.URL {
	index := r.nextIndex.Add(1) - 1
	return r.upstreams[index%uint64(len(r.upstreams))]
}

func (r *runtimeRoute) isPublicPath(path string) bool {
	for _, prefix := range r.config.PublicPathPrefixes {
		if pathMatchesPrefix(path, prefix) {
			return true
		}
	}
	return false
}

func pathMatchesPrefix(path, prefix string) bool {
	if prefix == "/" {
		return strings.HasPrefix(path, "/")
	}
	return path == prefix || strings.HasPrefix(path, prefix+"/")
}

func requestPathIsSafe(pathValue, rawPath string) bool {
	if pathValue == "" || !strings.HasPrefix(pathValue, "/") || !utf8.ValidString(pathValue) || strings.ContainsAny(pathValue, "\\%;") {
		return false
	}
	for _, character := range pathValue {
		if character < 0x20 || character == 0x7f {
			return false
		}
	}
	cleaned := pathpkg.Clean(pathValue)
	if strings.HasSuffix(pathValue, "/") && cleaned != "/" {
		cleaned += "/"
	}
	if cleaned != pathValue {
		return false
	}
	if rawPath != "" {
		lower := strings.ToLower(rawPath)
		for _, ambiguous := range []string{"%2e", "%2f", "%5c", "%25"} {
			if strings.Contains(lower, ambiguous) {
				return false
			}
		}
	}
	return true
}

func normalizeRequestHost(value string) string {
	value = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(value)), ".")
	if host, _, err := net.SplitHostPort(value); err == nil {
		return strings.Trim(strings.TrimSuffix(strings.ToLower(host), "."), "[]")
	}
	return strings.Trim(value, "[]")
}
