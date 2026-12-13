package gateway

import (
	"context"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"strings"
	"time"
)

type upstreamDialPolicy struct {
	blocked            []netip.Prefix
	allowed            []netip.Prefix
	allowedDNSSuffixes []string
	strictOrigins      map[string]struct{}
	lookupNetIP        func(context.Context, string, string) ([]netip.Addr, error)
	dialer             *net.Dialer
}

func newUpstreamDialPolicy(blockedCIDRs, allowedCIDRs, allowedDNSSuffixes []string) (*upstreamDialPolicy, error) {
	policy := &upstreamDialPolicy{
		blocked:            make([]netip.Prefix, 0, len(blockedCIDRs)),
		allowed:            make([]netip.Prefix, 0, len(allowedCIDRs)),
		allowedDNSSuffixes: append([]string(nil), allowedDNSSuffixes...),
		strictOrigins:      make(map[string]struct{}),
		lookupNetIP:        net.DefaultResolver.LookupNetIP,
		dialer:             &net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second},
	}
	for _, raw := range blockedCIDRs {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("parse blocked upstream CIDR %q: %w", raw, err)
		}
		policy.blocked = append(policy.blocked, prefix.Masked())
	}
	for _, raw := range allowedCIDRs {
		prefix, err := netip.ParsePrefix(strings.TrimSpace(raw))
		if err != nil {
			return nil, fmt.Errorf("parse allowed upstream CIDR %q: %w", raw, err)
		}
		policy.allowed = append(policy.allowed, prefix.Masked())
	}
	return policy, nil
}

func (p *upstreamDialPolicy) requireAllowedAddressesForOrigins(origins []string) error {
	for _, raw := range origins {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Hostname() == "" || parsed.Port() == "" {
			return fmt.Errorf("parse strict plaintext origin %q", raw)
		}
		p.strictOrigins[net.JoinHostPort(strings.ToLower(strings.TrimSuffix(parsed.Hostname(), ".")), parsed.Port())] = struct{}{}
	}
	return nil
}

func (p *upstreamDialPolicy) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	host, port, err := net.SplitHostPort(address)
	if err != nil {
		return nil, fmt.Errorf("split upstream address %q: %w", address, err)
	}
	normalizedAddress := net.JoinHostPort(strings.ToLower(strings.TrimSuffix(strings.Trim(host, "[]"), ".")), port)
	_, requireAllowedAddress := p.strictOrigins[normalizedAddress]
	if literal, err := netip.ParseAddr(strings.Trim(host, "[]")); err == nil {
		if p.denied(literal) || !p.allowedAddress(literal) {
			return nil, fmt.Errorf("upstream address %s is blocked by policy", literal)
		}
		return p.dialer.DialContext(ctx, network, net.JoinHostPort(literal.String(), port))
	}
	host = strings.TrimSuffix(strings.ToLower(host), ".")
	if !p.allowedDNSName(host) {
		return nil, fmt.Errorf("upstream DNS name %q is outside the deployment target namespace allowlist", host)
	}

	addresses, err := p.lookupNetIP(ctx, "ip", host)
	if err != nil {
		return nil, fmt.Errorf("resolve upstream %q: %w", host, err)
	}
	var lastErr error
	for _, candidate := range addresses {
		if p.denied(candidate) || ((candidate.IsPrivate() || requireAllowedAddress) && !p.allowedAddress(candidate)) {
			continue
		}
		connection, dialErr := p.dialer.DialContext(ctx, network, net.JoinHostPort(candidate.String(), port))
		if dialErr == nil {
			return connection, nil
		}
		lastErr = dialErr
	}
	if lastErr != nil {
		return nil, fmt.Errorf("dial permitted addresses for upstream %q: %w", host, lastErr)
	}
	return nil, fmt.Errorf("all resolved addresses for upstream %q are blocked by policy", host)
}

func (p *upstreamDialPolicy) allowedAddress(address netip.Addr) bool {
	address = address.Unmap()
	for _, prefix := range p.allowed {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}

func (p *upstreamDialPolicy) allowedDNSName(host string) bool {
	for _, suffix := range p.allowedDNSSuffixes {
		if host == suffix || strings.HasSuffix(host, "."+suffix) {
			return true
		}
	}
	return false
}

func (p *upstreamDialPolicy) denied(address netip.Addr) bool {
	address = address.Unmap()
	for _, prefix := range p.blocked {
		if prefix.Contains(address) {
			return true
		}
	}
	return false
}
