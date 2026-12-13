package gateway

import (
	"context"
	"net"
	"net/netip"
	"strconv"
	"strings"
	"testing"
)

func TestUpstreamDialPolicyRejectsDNSOutsideNamespaceBeforeResolution(t *testing.T) {
	policy, err := newUpstreamDialPolicy(nil, []string{"192.0.2.0/25"}, []string{"svc.cluster.local"})
	if err != nil {
		t.Fatal(err)
	}
	resolved := false
	policy.lookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) {
		resolved = true
		return []netip.Addr{netip.MustParseAddr("192.0.2.10")}, nil
	}
	if _, err := policy.DialContext(context.Background(), "tcp", "attacker.example:8080"); err == nil || !strings.Contains(err.Error(), "outside the deployment target namespace allowlist") {
		t.Fatalf("unexpected denial error: %v", err)
	}
	if resolved {
		t.Fatal("out-of-namespace hostname must be rejected before DNS resolution")
	}
}

func TestUpstreamDialPolicyRejectsBlockedDNSRebindingAddress(t *testing.T) {
	policy, err := newUpstreamDialPolicy([]string{"169.254.0.0/16"}, []string{"0.0.0.0/0"}, []string{"service.internal"})
	if err != nil {
		t.Fatal(err)
	}
	policy.lookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("169.254.169.254")}, nil
	}
	if _, err := policy.DialContext(context.Background(), "tcp", "service.internal:80"); err == nil || !strings.Contains(err.Error(), "all resolved addresses") {
		t.Fatalf("blocked rebinding address error: %v", err)
	}
}

func TestUpstreamDialPolicyConnectsOnlyToAllowedResolvedAddress(t *testing.T) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	port := listener.Addr().(*net.TCPAddr).Port
	policy, err := newUpstreamDialPolicy(nil, []string{"127.0.0.1/32"}, []string{"orders.internal"})
	if err != nil {
		t.Fatal(err)
	}
	policy.lookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("127.0.0.1")}, nil
	}
	connection, err := policy.DialContext(context.Background(), "tcp", net.JoinHostPort("orders.internal", strconv.Itoa(port)))
	if err != nil {
		t.Fatal(err)
	}
	_ = connection.Close()
}

func TestUpstreamDialPolicyRejectsLiteralIPOutsideCIDR(t *testing.T) {
	policy, err := newUpstreamDialPolicy(nil, []string{"192.0.2.0/25"}, []string{"orders.internal"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := policy.DialContext(context.Background(), "tcp", "198.51.100.10:8080"); err == nil || !strings.Contains(err.Error(), "blocked by policy") {
		t.Fatalf("literal IP denial error: %v", err)
	}
}

func TestPlaintextOriginRejectsResolvedAddressOutsideCIDR(t *testing.T) {
	policy, err := newUpstreamDialPolicy(nil, []string{"192.0.2.0/24"}, []string{"example-backend"})
	if err != nil {
		t.Fatal(err)
	}
	if err := policy.requireAllowedAddressesForOrigins([]string{"http://example-backend:19090"}); err != nil {
		t.Fatal(err)
	}
	policy.lookupNetIP = func(context.Context, string, string) ([]netip.Addr, error) {
		return []netip.Addr{netip.MustParseAddr("198.51.100.10")}, nil
	}
	if _, err := policy.DialContext(context.Background(), "tcp", "example-backend:19090"); err == nil || !strings.Contains(err.Error(), "all resolved addresses") {
		t.Fatalf("strict plaintext rebinding error = %v", err)
	}
}
