package main

import (
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/antu58/paico/packages/gatewayauth"
)

// The operations frontend uses an Identity account token (not the Skiff
// resource token). The required gateway system route authenticates it via
// userinfo. Core applies the existing admin guard, including admin:write
// for mutations, then forwards only the verified context to release-service.
func (a *app) releaseAdminProxy(upstream string) http.Handler {
	target, err := url.Parse(upstream)
	if err != nil || target.Host == "" || target.User != nil || (target.Scheme != "http" && target.Scheme != "https") ||
		target.Path != "" || target.RawQuery != "" || target.Fragment != "" {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.Error(w, "release service unavailable", 503) })
	}
	proxy := &httputil.ReverseProxy{
		// ReverseProxy streams the original Body and preserves ContentLength; no JSON decoder or buffering.
		Transport:     &http.Transport{ResponseHeaderTimeout: 30 * time.Minute},
		FlushInterval: -1,
		Rewrite: func(p *httputil.ProxyRequest) {
			p.SetURL(target)
			p.Out.URL.Path = strings.TrimPrefix(p.In.URL.Path, "/release")
			p.Out.URL.RawPath = ""
			p.Out.Header = make(http.Header)
			for _, key := range []string{"Content-Type", "Content-Disposition", "Accept"} {
				if value := p.In.Header.Get(key); value != "" {
					p.Out.Header.Set(key, value)
				}
			}
			p.Out.Header.Set("X-User-Subject", singleHeader(p.In, "X-User-Subject"))
			p.Out.Header.Set("X-User-Is-Admin", "true")
			p.Out.Header.Set("X-Gateway-Authenticated", "true")
			p.Out.Header.Set("X-Gateway-Issuer", a.issuer)
			if expiry := singleHeader(p.In, "X-User-Token-Expires-At"); expiry != "" {
				p.Out.Header.Set("X-User-Token-Expires-At", expiry)
			}
		},
		ErrorHandler: func(w http.ResponseWriter, r *http.Request, err error) {
			http.Error(w, "release service unavailable", 502)
		},
	}
	guarded := func(w http.ResponseWriter, r *http.Request) {
		require(singleHeader(r, "X-Gateway-Authenticated") == "true" && singleHeader(r, "X-User-Subject") != "", 401, "authenticated gateway subject required")
		// Never forward a cleaned/escaped path outside the admin subtree.
		require(strings.HasPrefix(r.URL.Path, "/release/v1/admin/") && !strings.Contains(r.URL.Path, ".."), 400, "invalid release admin path")
		proxy.ServeHTTP(w, r)
	}
	gatewayIP := env("RELEASE_GATEWAY_IP", a.gatewayIP)
	identityURL := env("IDENTITY_INTERNAL_URL", env("FILE_IDENTITY_URL", "http://identity-provider:18081"))
	reads := gatewayauth.Admin(gatewayIP, a.issuer, identityURL, fail, false, guarded)
	writes := gatewayauth.Admin(gatewayIP, a.issuer, identityURL, fail, true, guarded)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method {
		case http.MethodGet:
			reads(w, r)
		case http.MethodPost, http.MethodPatch, http.MethodPut, http.MethodDelete:
			// Require the forwarded credential so Admin enforces write scope.
			require(singleHeader(r, "Authorization") != "", 401, "administrator credential required")
			writes(w, r)
		default:
			http.Error(w, "method not allowed", 405)
		}
	})
}
