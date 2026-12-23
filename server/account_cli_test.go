package main

import (
	"net/netip"
	"testing"
)

func TestCloudEgressBoundaries(t *testing.T) {
	for _, s := range []string{"http://127.0.0.1", "https://127.0.0.1", "https://[::ffff:127.0.0.1]", "https://user@1.1.1.1", "https://1.1.1.1:8080", "https://1.1.1.1/a/../x", "https://1.1.1.1/%2e%2e", "https://1.1.1.1/?key=test", "https://1.1.1.1/#bad"} {
		func() {
			defer func() {
				if _, ok := recover().(apiError); !ok {
					t.Error("accepted unsafe URL")
				}
			}()
			checkedPublicBase(t.Context(), s, mcpBadURL)
		}()
	}
	if checkedPublicBase(t.Context(), "https://1.1.1.1:443/v1/", mcpBadURL) != "https://1.1.1.1/v1" {
		t.Fatal("canonicalization")
	}

	for _, s := range []string{"127.0.0.1", "::1", "::ffff:10.0.0.1", "169.254.169.254", "100.100.100.200", "fc00::1", "64:ff9b::a9fe:a9fe", "168.63.129.16"} {
		if publicIP(netip.MustParseAddr(s)) {
			t.Error(s)
		}
	}
}
