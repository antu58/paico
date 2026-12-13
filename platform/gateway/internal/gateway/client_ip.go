package gateway

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

type clientIPResolver struct {
	trusted []netip.Prefix
}

func newClientIPResolver(cidrs []string) (*clientIPResolver, error) {
	resolver := &clientIPResolver{trusted: make([]netip.Prefix, 0, len(cidrs))}
	for _, raw := range cidrs {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("parse trusted proxy CIDR %q: %w", raw, err)
		}
		resolver.trusted = append(resolver.trusted, prefix.Masked())
	}
	return resolver, nil
}

func (r *clientIPResolver) Resolve(request *http.Request) string {
	remote := parseRemoteIP(request.RemoteAddr)
	if r.trustedIP(remote) {
		if forwardedValue := strings.TrimSpace(request.Header.Get("X-Forwarded-For")); forwardedValue != "" {
			if forwarded := r.forwardedClientIP(forwardedValue); forwarded.IsValid() {
				return forwarded.String()
			}
		} else if realIP := parseIP(request.Header.Get("X-Real-IP")); realIP.IsValid() {
			return realIP.String()
		}
	}
	if remote.IsValid() {
		return remote.String()
	}
	return "unknown"
}

func (r *clientIPResolver) Scheme(request *http.Request) string {
	if request.TLS != nil {
		return "https"
	}
	if r.trustedIP(parseRemoteIP(request.RemoteAddr)) {
		if forwarded := strings.ToLower(strings.TrimSpace(strings.Split(request.Header.Get("X-Forwarded-Proto"), ",")[0])); forwarded == "http" || forwarded == "https" {
			return forwarded
		}
	}
	return "http"
}

func (r *clientIPResolver) trustedIP(addr netip.Addr) bool {
	if !addr.IsValid() {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range r.trusted {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func parseRemoteIP(remote string) netip.Addr {
	remote = strings.TrimSpace(remote)
	if host, _, err := net.SplitHostPort(remote); err == nil {
		return parseIP(host)
	}
	return parseIP(remote)
}

func parseIP(raw string) netip.Addr {
	addr, _ := netip.ParseAddr(strings.Trim(strings.TrimSpace(raw), "[]"))
	return addr.Unmap()
}

func (r *clientIPResolver) forwardedClientIP(value string) netip.Addr {
	value = strings.TrimSpace(value)
	if value == "" {
		return netip.Addr{}
	}
	parts := strings.Split(value, ",")
	addresses := make([]netip.Addr, len(parts))
	for index, part := range parts {
		addresses[index] = parseIP(part)
		if !addresses[index].IsValid() {
			return netip.Addr{}
		}
	}
	for index := len(addresses) - 1; index >= 0; index-- {
		if !r.trustedIP(addresses[index]) {
			return addresses[index]
		}
	}
	return addresses[0]
}
