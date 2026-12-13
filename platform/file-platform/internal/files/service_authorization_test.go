package files

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func TestWorkloadBusinessPermissionComesFromOrganization(t *testing.T) {
	allowed, scope, observed := false, "file.read file.write", ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/introspect":
			fmt.Fprintf(w, `{"active":true,"sub":"workload:fire","iss":"https://identity.test","aud":"files","scope":%q,"exp":%d}`, scope, time.Now().Add(time.Minute).Unix())
		case "/internal/v1/authorization/check":
			var body struct {
				Principal   struct{ Issuer, Sub string }
				Permissions []string
			}
			if json.NewDecoder(r.Body).Decode(&body) != nil || body.Principal.Sub != "workload:fire" || body.Principal.Issuer != "https://identity.test" || len(body.Permissions) != 1 {
				t.Error("invalid principal check")
				w.WriteHeader(400)
				return
			}
			observed = body.Permissions[0]
			fmt.Fprintf(w, `{"allowed":%t,"checks":[{"permission":%q,"allowed":%t}]}`, allowed, observed, allowed)
		default:
			w.WriteHeader(404)
		}
	}))
	defer server.Close()
	a := NewAuthenticator(AuthConfig{
		OrganizationURL:           server.URL,
		OrganizationToken:         strings.Repeat("a", 32),
		IntrospectionURL:          server.URL + "/introspect",
		IntrospectionClientID:     "files",
		IntrospectionClientSecret: "proof",
		IdentityIssuer:            "https://identity.test",
		WorkloadResource:          "files",
	})
	r := httptest.NewRequest("POST", "/v1/batches", nil)
	r.Header.Set("Authorization", "Bearer valid-workload-token")
	if _, err := a.Authenticate(r, "fileManagementCreateBatch"); err == nil {
		t.Fatal("OAuth scope bypassed Organization denial")
	}
	if observed != "file.file.upload" {
		t.Fatal(observed)
	}
	allowed, scope = true, ""
	if _, err := a.Authenticate(r, "fileManagementCreateBatch"); err != nil {
		t.Fatal("authorized scope-free identity rejected", err)
	}
	allowed = false
	if _, err := a.Authenticate(r, "fileManagementCreateBatch"); err == nil {
		t.Fatal("revoked grant accepted")
	}
	// Ordinary reads do not acquire a new permission gate when scopes disappear.
	observed = ""
	api := &HTTPServer{Service: testService(t, Config{}), Auth: a}
	workload, gateway := api.SplitControlHandlers()
	lookup := httptest.NewRequest("GET", "/v1/files", nil)
	lookup.Header.Set("Authorization", "Bearer valid-workload-token")
	for _, tc := range []struct {
		handler http.Handler
		want    int
	}{{workload, 200}, {gateway, 401}} {
		w := httptest.NewRecorder()
		tc.handler.ServeHTTP(w, lookup)
		if w.Code != tc.want {
			t.Fatalf("workload credential listener: got %d want %d", w.Code, tc.want)
		}
	}
	if _, err := a.Authenticate(r, "fileManagementGetFile"); err != nil || observed != "" {
		t.Fatal("ordinary authenticated service read acquired an extra permission", err, observed)
	}
}
