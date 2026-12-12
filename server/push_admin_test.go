package main

import (
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
)

func TestPushAdminProxy(t *testing.T) {
	var got atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Add(1)
		if r.URL.Path != "/v1/admin/apps" || r.URL.Query().Get("limit") != "5" {
			t.Error("admin path not preserved")
		}
		for name, want := range map[string]string{
			"X-User-Subject": "identity-subject", "X-User-Is-Admin": "true", "X-Gateway-Authenticated": "true", "X-Gateway-Issuer": "https://local.test",
			"Authorization": "", "Cookie": "", "X-Push-App-Key": "", "X-Gateway-Scopes": "",
		} {
			if r.Header.Get(name) != want || (want != "" && len(r.Header.Values(name)) != 1) {
				t.Errorf("incorrect upstream header %s", name)
			}
		}
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	a := &app{issuer: "https://local.test", gatewayIP: "127.0.0.1"}
	proxy := recoverHTTP(a.pushAdminProxy(upstream.URL))
	for _, tc := range []struct {
		name, remote, admin, authenticated, subject string
		status                                      int
	}{
		{"admin", "127.0.0.1:12345", "true", "true", "identity-subject", 200},
		{"ordinary", "127.0.0.1:12345", "false", "true", "identity-subject", 403},
		{"anonymous", "127.0.0.1:12345", "", "", "", 401},
		{"untrusted source", "127.0.0.2:12345", "true", "true", "identity-subject", 401},
		{"missing subject", "127.0.0.1:12345", "true", "true", "", 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := httptest.NewRequest("GET", "/push/v1/admin/apps?limit=5", nil)
			req.RemoteAddr = tc.remote
			req.Header.Set("X-User-Is-Admin", tc.admin)
			req.Header.Set("X-Gateway-Authenticated", tc.authenticated)
			req.Header.Set("X-User-Subject", tc.subject)
			req.Header.Set("Cookie", "private-cookie")
			req.Header.Set("X-Push-App-Key", "private-key")
			if tc.name == "admin" {
				req.Header.Set("Authorization", "Bearer private-token")
			}
			req.Header.Set("X-Gateway-Scopes", "account:read")
			w := httptest.NewRecorder()
			proxy.ServeHTTP(w, req)
			if w.Code != tc.status {
				t.Fatalf("expected %d got %d", tc.status, w.Code)
			}
		})
	}
	if got.Load() != 1 {
		t.Errorf("unexpected number of upstream requests: %d", got.Load())
	}
}
