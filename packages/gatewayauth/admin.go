package gatewayauth

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"strings"
	"time"
)

func SingleHeader(r *http.Request, name string) string {
	values := r.Header.Values(name)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

var identityClient = &http.Client{Transport: &http.Transport{}, Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func Admin(gatewayIP, issuer, identityURL string, fail func(int, string), requireWrite bool, h http.HandlerFunc) http.HandlerFunc {
	require := func(ok bool, status int, message string) {
		if !ok {
			fail(status, message)
		}
	}
	return func(w http.ResponseWriter, r *http.Request) {
		host, _, _ := net.SplitHostPort(r.RemoteAddr)
		require(net.ParseIP(host) != nil && host == gatewayIP, 401, "trusted gateway required")
		if SingleHeader(r, "X-Gateway-Authenticated") == "true" {
			require(SingleHeader(r, "X-User-Is-Admin") == "true", 403, "administrator required")
			// Gateway-authenticated service requests already carry the
			// trusted administrator assertion. If a user bearer token is
			// forwarded for a write, also verify its admin:write scope.
			if !requireWrite || len(r.Header.Values("Authorization")) == 0 {
				h(w, r)
				return
			}
		}
		token, ok := strings.CutPrefix(SingleHeader(r, "Authorization"), "Bearer ")
		require(ok && token != "" && !strings.ContainsAny(token, " \t\r\n") && len(token) <= 16384, 401, "administrator credential required")
		req, err := http.NewRequestWithContext(r.Context(), "GET", strings.TrimRight(identityURL, "/")+"/oauth2/userinfo", nil)
		require(err == nil, 503, "identity service unavailable")
		req.Header.Set("Authorization", "Bearer "+token)
		resp, err := identityClient.Do(req)
		require(err == nil, 503, "identity service unavailable")
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusForbidden {
			fail(403, "administrator scope required")
		}
		if resp.StatusCode >= 500 {
			fail(503, "identity service unavailable")
		}
		require(resp.StatusCode == 200, 401, "invalid or expired administrator credential")
		var info struct {
			Admin bool `json:"is_admin"`
		}
		b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
		require(err == nil && json.Unmarshal(b, &info) == nil, 401, "invalid identity response")
		require(info.Admin, 403, "administrator required")
		if requireWrite {
			// Identity has already authenticated this exact token. Decode the
			// verified token's claims only to enforce its write scope.
			parts := strings.Split(token, ".")
			require(len(parts) == 3, 403, "admin:write scope required")
			payload, err := base64.RawURLEncoding.DecodeString(parts[1])
			var claims struct {
				Issuer string `json:"iss"`
				Scope  string `json:"scope"`
			}
			require(err == nil && json.Unmarshal(payload, &claims) == nil && claims.Issuer == issuer, 403, "admin:write scope required")
			granted := false
			for _, s := range strings.Fields(claims.Scope) {
				if s == "admin:write" {
					granted = true
				}
			}
			require(granted, 403, "admin:write scope required")
		}
		h(w, r)
	}
}
