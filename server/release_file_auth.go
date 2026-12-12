package main

import (
	"crypto/subtle"
	"encoding/json"
	"net"
	"net/http"
	"os"
)

const releaseFileWorkload = "workload:wld_skiff_release_platform"

func (a *app) releaseFileAuthorization(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	require(net.ParseIP(host) != nil && host == os.Getenv("RELEASE_FILE_SERVICE_IP"), 401, "trusted release file service required")
	secret := os.Getenv("RELEASE_FILE_AUTH_TOKEN")
	require(len(secret) >= 32 && subtle.ConstantTimeCompare([]byte(secret), []byte(singleHeader(r, "X-Organization-Internal-Token"))) == 1 && singleHeader(r, "X-Internal-Service") == "release-file-service", 401, "private release file authorization required")
	var body struct {
		Principal struct {
			Issuer string `json:"issuer"`
			Sub    string `json:"sub"`
		} `json:"principal"`
		Service     string   `json:"service"`
		Permissions []string `json:"permissions"`
	}
	require(json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&body) == nil, 400, "invalid authorization request")
	allowed := false
	if body.Principal.Issuer == a.issuer && body.Service == "file" && len(body.Permissions) == 1 {
		// The separate File Platform instance validates the release-specific OAuth audience
		// before invoking this callback. It has its own storage volume; the shared
		// attachment/avatar File Platform never gets these permissions.
		allowed = body.Principal.Sub == releaseFileWorkload &&
			(body.Permissions[0] == "file.file.upload" || body.Permissions[0] == "file.file.retain" || body.Permissions[0] == "file.file.manage")
	}
	permission := ""
	if len(body.Permissions) > 0 {
		permission = body.Permissions[0]
	}
	jsonOut(w, 200, map[string]any{"allowed": allowed, "checks": []any{map[string]any{"permission": permission, "allowed": allowed}}})
}
