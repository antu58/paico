package app

import (
	"net/http"
	"testing"
)

func TestRequestIPIgnoresForwardedHeadersWithoutTrustedProxy(t *testing.T) {
	app := &App{}
	request := &http.Request{
		RemoteAddr: "203.0.113.10:4321",
		Header:     http.Header{},
	}
	request.Header.Set("X-Forwarded-For", "198.51.100.20")
	request.Header.Set("X-Real-IP", "198.51.100.21")

	if got := app.requestIP(request); got != "203.0.113.10" {
		t.Fatalf("requestIP = %q, want remote address", got)
	}
}

func TestRequestIPUsesForwardedHeadersFromTrustedProxy(t *testing.T) {
	prefixes, err := parseTrustedProxyCIDRs([]string{"192.0.2.0/25"})
	if err != nil {
		t.Fatalf("parse trusted proxies: %v", err)
	}
	app := &App{trustedProxies: prefixes}
	request := &http.Request{
		RemoteAddr: "192.0.2.3:4321",
		Header:     http.Header{},
	}
	request.Header.Set("X-Forwarded-For", "198.51.100.20, 192.0.2.3")
	request.Header.Set("X-Real-IP", "198.51.100.21")

	if got := app.requestIP(request); got != "198.51.100.20" {
		t.Fatalf("requestIP = %q, want first forwarded address", got)
	}
}

func TestRequestIPFallsBackToRealIPFromTrustedProxy(t *testing.T) {
	prefixes, err := parseTrustedProxyCIDRs([]string{"192.0.2.0/25"})
	if err != nil {
		t.Fatalf("parse trusted proxies: %v", err)
	}
	app := &App{trustedProxies: prefixes}
	request := &http.Request{
		RemoteAddr: "192.0.2.3:4321",
		Header:     http.Header{},
	}
	request.Header.Set("X-Real-IP", "198.51.100.21")

	if got := app.requestIP(request); got != "198.51.100.21" {
		t.Fatalf("requestIP = %q, want real IP header", got)
	}
}

func TestRequestIPUsesRightmostUntrustedForwardedIP(t *testing.T) {
	prefixes, err := parseTrustedProxyCIDRs([]string{"192.0.2.0/25", "192.0.2.128/25"})
	if err != nil {
		t.Fatalf("parse trusted proxies: %v", err)
	}
	app := &App{trustedProxies: prefixes}

	cases := []struct {
		name       string
		remoteAddr string
		xff        []string
		realIP     string
		want       string
	}{
		{
			name:       "spoofed left IP ignored behind single proxy",
			remoteAddr: "192.0.2.5:12345",
			xff:        []string{"198.51.100.99, 203.0.113.8"},
			want:       "203.0.113.8",
		},
		{
			name:       "spoofed left IP ignored behind multi-hop trusted proxies",
			remoteAddr: "192.0.2.5:12345",
			xff:        []string{"198.51.100.99, 203.0.113.8, 192.0.2.129, 192.0.2.4"},
			want:       "203.0.113.8",
		},
		{
			name:       "multiple X-Forwarded-For header lines evaluated right-to-left",
			remoteAddr: "192.0.2.5:12345",
			xff:        []string{"198.51.100.99", "203.0.113.8, 192.0.2.4"},
			want:       "203.0.113.8",
		},
		{
			name:       "all hops trusted returns leftmost hop",
			remoteAddr: "192.0.2.5:12345",
			xff:        []string{"192.0.2.1, 192.0.2.130"},
			want:       "192.0.2.1",
		},
		{
			name:       "malformed forwarded chain falls back to remote addr and ignores X-Real-IP",
			remoteAddr: "192.0.2.5:12345",
			xff:        []string{"invalid"},
			realIP:     "198.51.100.1",
			want:       "192.0.2.5",
		},
		{
			name:       "spoofed malformed left entry does not break rightmost untrusted extraction",
			remoteAddr: "192.0.2.5:12345",
			xff:        []string{"garbage, 203.0.113.8, 192.0.2.4"},
			want:       "203.0.113.8",
		},
		{
			name:       "ipv4-mapped ipv6 trusted remote address matches ipv4 cidr",
			remoteAddr: "[::ffff:192.0.2.3]:4321",
			xff:        []string{"198.51.100.99, 203.0.113.8, ::ffff:192.0.2.4"},
			want:       "203.0.113.8",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			request := &http.Request{
				RemoteAddr: tc.remoteAddr,
				Header:     http.Header{},
			}
			for _, value := range tc.xff {
				request.Header.Add("X-Forwarded-For", value)
			}
			if tc.realIP != "" {
				request.Header.Set("X-Real-IP", tc.realIP)
			}
			if got := app.requestIP(request); got != tc.want {
				t.Fatalf("requestIP = %q, want %q", got, tc.want)
			}
		})
	}
}
