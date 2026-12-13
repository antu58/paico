package app

import (
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"strings"
)

func parseTrustedProxyCIDRs(values []string) ([]netip.Prefix, error) {
	values = dedupeTrimmed(values)
	prefixes := make([]netip.Prefix, 0, len(values))
	for _, value := range values {
		if prefix, err := netip.ParsePrefix(value); err == nil {
			prefixes = append(prefixes, prefix.Masked())
			continue
		}
		addr, err := netip.ParseAddr(value)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted proxy CIDR %q", value)
		}
		addr = addr.Unmap()
		bits := 128
		if addr.Is4() {
			bits = 32
		}
		prefixes = append(prefixes, netip.PrefixFrom(addr, bits))
	}
	return prefixes, nil
}

func (a *App) requestIP(r *http.Request) string {
	remoteAddr, remoteText := remoteAddrIP(r.RemoteAddr)
	if a.trustsRemoteAddr(remoteAddr) {
		forwardedValues := nonEmptyTrimmed(r.Header.Values("X-Forwarded-For"))
		if len(forwardedValues) > 0 {
			if forwardedIP, ok := a.forwardedClientIP(forwardedValues); ok {
				return forwardedIP.String()
			}
		} else if realIP, ok := headerIP(r.Header.Get("X-Real-IP")); ok {
			return realIP.String()
		}
	}
	if remoteAddr.IsValid() {
		return remoteAddr.String()
	}
	return remoteText
}

func (a *App) trustsRemoteAddr(addr netip.Addr) bool {
	if !addr.IsValid() || len(a.trustedProxies) == 0 {
		return false
	}
	addr = addr.Unmap()
	for _, prefix := range a.trustedProxies {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

func remoteAddrIP(remote string) (netip.Addr, string) {
	remote = strings.TrimSpace(remote)
	if remote == "" {
		return netip.Addr{}, ""
	}
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	host = strings.Trim(host, "[]")
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return netip.Addr{}, remote
	}
	addr = addr.Unmap()
	return addr, addr.String()
}

func (a *App) forwardedClientIP(values []string) (netip.Addr, bool) {
	var parts []string
	for _, value := range values {
		parts = append(parts, strings.Split(value, ",")...)
	}
	if len(parts) == 0 {
		return netip.Addr{}, false
	}
	var earliestValid netip.Addr
	for i := len(parts) - 1; i >= 0; i-- {
		addr, ok := headerIP(parts[i])
		if !ok {
			return netip.Addr{}, false
		}
		earliestValid = addr
		if !a.trustsRemoteAddr(addr) {
			return addr, true
		}
	}
	if earliestValid.IsValid() {
		return earliestValid, true
	}
	return netip.Addr{}, false
}

func nonEmptyTrimmed(values []string) []string {
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value != "" {
			result = append(result, value)
		}
	}
	return result
}

func headerIP(value string) (netip.Addr, bool) {
	value = strings.Trim(strings.TrimSpace(value), "[]")
	if value == "" {
		return netip.Addr{}, false
	}
	addr, err := netip.ParseAddr(value)
	if err != nil {
		return netip.Addr{}, false
	}
	return addr.Unmap(), true
}
