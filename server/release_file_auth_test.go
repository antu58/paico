package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestReleaseFileAuthorizationIsolation(t *testing.T) {
	t.Setenv("FILE_AUTH_TOKEN", strings.Repeat("s", 32))
	t.Setenv("RELEASE_FILE_AUTH_TOKEN", strings.Repeat("r", 32))
	t.Setenv("RELEASE_FILE_SERVICE_IP", "172.31.57.15")
	a := &app{issuer: "https://identity.test"}
	for _, tc := range []struct {
		name, principal, permission, issuer, remote, service, token string
		shared, allowed                                             bool
		status                                                      int
	}{
		{"upload", releaseFileWorkload, "file.file.upload", a.issuer, "172.31.57.15", "release-file-service", "r", false, true, 200},
		{"retain", releaseFileWorkload, "file.file.retain", a.issuer, "172.31.57.15", "release-file-service", "r", false, true, 200},
		{"manage", releaseFileWorkload, "file.file.manage", a.issuer, "172.31.57.15", "release-file-service", "r", false, true, 200},
		{"unknown permission", releaseFileWorkload, "other.permission", a.issuer, "172.31.57.15", "release-file-service", "r", false, false, 200},
		{"shared attachment principal", attachmentWorkload, "file.file.manage", a.issuer, "172.31.57.15", "release-file-service", "r", false, false, 200},
		{"shared avatar principal", "workload:wld_skiff_avatar_seed", "file.file.upload", a.issuer, "172.31.57.15", "release-file-service", "r", false, false, 200},
		{"wrong issuer", releaseFileWorkload, "file.file.upload", "https://other.test", "172.31.57.15", "release-file-service", "r", false, false, 200},
		{"wrong service", releaseFileWorkload, "file.file.upload", a.issuer, "172.31.57.15", "file-service", "r", false, false, 401},
		{"wrong secret", releaseFileWorkload, "file.file.upload", a.issuer, "172.31.57.15", "release-file-service", "s", false, false, 401},
		{"wrong source", releaseFileWorkload, "file.file.upload", a.issuer, "172.31.57.16", "release-file-service", "r", false, false, 401},
		{"release denied shared", releaseFileWorkload, "file.file.upload", a.issuer, "172.31.57.16", "file-service", "s", true, false, 200},
		{"release manage denied shared", releaseFileWorkload, "file.file.manage", a.issuer, "172.31.57.16", "file-service", "s", true, false, 200},
		{"shared unchanged", attachmentWorkload, "file.file.manage", a.issuer, "172.31.57.16", "file-service", "s", true, true, 200},
	} {
		t.Run(tc.name, func(t *testing.T) {
			body, _ := json.Marshal(map[string]any{"principal": map[string]string{"issuer": tc.issuer, "sub": tc.principal}, "service": "file", "permissions": []string{tc.permission}})
			r := httptest.NewRequest("POST", "/internal/v1/authorization/check", bytes.NewReader(body))
			r.RemoteAddr = tc.remote + ":12345"
			r.Header.Set("X-Internal-Service", tc.service)
			r.Header.Set("X-Organization-Internal-Token", strings.Repeat(tc.token, 32))
			w := httptest.NewRecorder()
			handler := a.releaseFileAuthorization
			if tc.shared {
				handler = a.fileAuthorization
			}
			recoverHTTP(http.HandlerFunc(handler)).ServeHTTP(w, r)
			if w.Code != tc.status {
				t.Fatalf("status %d want %d", w.Code, tc.status)
			}
			if tc.status == 200 {
				var result struct{ Allowed bool }
				if json.Unmarshal(w.Body.Bytes(), &result) != nil || result.Allowed != tc.allowed {
					t.Fatalf("unexpected response %s", w.Body.String())
				}
			}
		})
	}
}
