package main

import (
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestReleaseAdminProxy(t *testing.T) {
	t.Setenv("RELEASE_GATEWAY_IP", "127.0.0.1")
	var got atomic.Int32
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.Add(1)
		if r.URL.Path != "/v1/admin/apps" || r.URL.Query().Get("limit") != "5" {
			t.Error("admin path not preserved")
		}
		for name, want := range map[string]string{
			"X-User-Subject": "identity-subject", "X-User-Is-Admin": "true", "X-Gateway-Authenticated": "true", "X-Gateway-Issuer": "https://local.test",
			"Authorization": "", "Cookie": "", "X-Release-App-Key": "", "X-Gateway-Scopes": "",
		} {
			if r.Header.Get(name) != want || (want != "" && len(r.Header.Values(name)) != 1) {
				t.Errorf("incorrect upstream header %s", name)
			}
		}
		w.WriteHeader(200)
	}))
	defer upstream.Close()
	a := &app{issuer: "https://local.test", gatewayIP: "127.0.0.1"}
	proxy := recoverHTTP(a.releaseAdminProxy(upstream.URL))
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
			req := httptest.NewRequest("GET", "/release/v1/admin/apps?limit=5", nil)
			req.RemoteAddr = tc.remote
			req.Header.Set("X-User-Is-Admin", tc.admin)
			req.Header.Set("X-Gateway-Authenticated", tc.authenticated)
			req.Header.Set("X-User-Subject", tc.subject)
			req.Header.Set("Cookie", "private-cookie")
			req.Header.Set("X-Release-App-Key", "private-key")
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

func TestReleaseAdminUploadStreaming(t *testing.T) {
	t.Setenv("RELEASE_GATEWAY_IP", "127.0.0.1")
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]bool{"is_admin": true})
	}))
	defer identity.Close()
	t.Setenv("IDENTITY_INTERNAL_URL", identity.URL)
	a := &app{issuer: "https://local.test", gatewayIP: "127.0.0.2"}
	token := "header." + base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"https://local.test","scope":"admin:write"}`)) + ".signature"
	const size = int64(32 << 20)
	for _, contentType := range []string{"application/octet-stream", "multipart/form-data; boundary=test"} {
		t.Run(contentType, func(t *testing.T) {
			first := make(chan struct{})
			upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/v1/admin/apps/skiff/releases/r1/artifacts" || r.URL.RawQuery != "filename=package.zip&kind=zip" || r.ContentLength != size ||
					r.Header.Get("Content-Type") != contentType || r.Header.Get("Content-Disposition") != "attachment; filename=package.zip" {
					t.Errorf("upload metadata changed: %s %s %d %s", r.URL.Path, r.URL.RawQuery, r.ContentLength, r.Header.Get("Content-Type"))
				}
				b := make([]byte, 1024)
				if _, err := io.ReadFull(r.Body, b); err != nil {
					t.Error(err)
				}
				close(first)
				n, err := io.Copy(io.Discard, r.Body)
				if err != nil || n+int64(len(b)) != size {
					t.Errorf("upload read = %d, %v", n, err)
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(422)
				io.WriteString(w, `{"error":"verification failed"}`)
			}))
			defer upstream.Close()
			reader, writer := io.Pipe()
			defer reader.Close()
			done := make(chan error, 1)
			go func() {
				defer writer.Close()
				chunk := strings.Repeat("a", 1<<20)
				if _, err := io.WriteString(writer, chunk); err != nil {
					done <- err
					return
				}
				select {
				case <-first:
				case <-time.After(5 * time.Second):
					done <- writer.CloseWithError(io.ErrUnexpectedEOF)
					return
				}
				for i := int64(1); i < size/(1<<20); i++ {
					if _, err := io.WriteString(writer, chunk); err != nil {
						done <- err
						return
					}
				}
				done <- nil
			}()
			r := httptest.NewRequest("POST", "/release/v1/admin/apps/skiff/releases/r1/artifacts?filename=package.zip&kind=zip", reader)
			r.RemoteAddr = "127.0.0.1:12345"
			r.ContentLength = size
			r.Header.Set("Content-Type", contentType)
			r.Header.Set("Content-Disposition", "attachment; filename=package.zip")
			r.Header.Set("Authorization", "Bearer "+token)
			r.Header.Set("X-Gateway-Authenticated", "true")
			r.Header.Set("X-User-Subject", "admin")
			r.Header.Set("X-User-Is-Admin", "true")
			w := httptest.NewRecorder()
			recoverHTTP(a.releaseAdminProxy(upstream.URL)).ServeHTTP(w, r)
			if err := <-done; err != nil {
				t.Fatal(err)
			}
			if w.Code != 422 || w.Body.String() != `{"error":"verification failed"}` || w.Header().Get("Content-Type") != "application/json" {
				t.Fatalf("response changed: %d %s", w.Code, w.Body.String())
			}
		})
	}
}

func TestReleaseAdminUnavailable(t *testing.T) {
	a := &app{}
	for _, target := range []string{"", "invalid", "ftp://release-service:18321", "http://release-service:18321/path"} {
		w := httptest.NewRecorder()
		a.releaseAdminProxy(target).ServeHTTP(w, httptest.NewRequest("GET", "/release/v1/admin/apps", nil))
		if w.Code != 503 {
			t.Fatalf("%q: %d", target, w.Code)
		}
	}
}

func TestReleaseAdminWriteGuard(t *testing.T) {
	t.Setenv("RELEASE_GATEWAY_IP", "127.0.0.1")
	a := &app{issuer: "https://local.test", gatewayIP: "127.0.0.2"}
	var verified atomic.Int32
	identity := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		json.NewEncoder(w).Encode(map[string]bool{"is_admin": true})
	}))
	defer identity.Close()
	t.Setenv("IDENTITY_INTERNAL_URL", identity.URL)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		verified.Add(1)
		w.WriteHeader(204)
	}))
	defer upstream.Close()
	proxy := recoverHTTP(a.releaseAdminProxy(upstream.URL))
	for _, tc := range []struct {
		name, remote, admin, scope string
		status                     int
	}{
		{"administrator write", "127.0.0.1", "true", "admin:write", 204},
		{"read only", "127.0.0.1", "true", "admin:read", 403},
		{"missing credential", "127.0.0.1", "true", "", 401},
		{"ordinary account", "127.0.0.1", "false", "admin:write", 403},
		{"shared gateway excluded", "127.0.0.2", "true", "admin:write", 401},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := httptest.NewRequest("PATCH", "/release/v1/admin/apps/skiff", strings.NewReader("{}"))
			r.RemoteAddr = tc.remote + ":12345"
			r.Header.Set("X-Gateway-Authenticated", "true")
			r.Header.Set("X-User-Subject", "admin")
			r.Header.Set("X-User-Is-Admin", tc.admin)
			if tc.scope != "" {
				claims, _ := json.Marshal(map[string]string{"iss": a.issuer, "scope": tc.scope})
				r.Header.Set("Authorization", "Bearer header."+base64.RawURLEncoding.EncodeToString(claims)+".signature")
			}
			w := httptest.NewRecorder()
			proxy.ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status %d want %d", w.Code, tc.status)
			}
		})
	}
	if verified.Load() != 1 {
		t.Fatalf("unexpected upstream request count %d", verified.Load())
	}
}
