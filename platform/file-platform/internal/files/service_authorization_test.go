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

func TestWorkloadOwnerAfterIssuerRename(t *testing.T) {
	const current = "https://new.test"
	const original = "https://old.test"
	issuer, allowed := current, true
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/introspect" {
			fmt.Fprintf(w, `{"active":true,"sub":"workload:seed","iss":%q,"aud":"files","exp":%d}`, issuer, time.Now().Add(time.Minute).Unix())
			return
		}
		var body struct{ Principal Principal }
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Principal.Issuer != current {
			t.Error("permission check did not use the current issuer")
		}
		fmt.Fprintf(w, `{"allowed":%t,"checks":[{"permission":"file.file.upload","allowed":%t}]}`, allowed, allowed)
	}))
	defer server.Close()
	a := NewAuthenticator(AuthConfig{
		OrganizationURL: server.URL, OrganizationToken: strings.Repeat("a", 32),
		IntrospectionURL: server.URL + "/introspect", IntrospectionClientID: "files", IntrospectionClientSecret: "proof",
		IdentityIssuer: current, WorkloadResource: "files",
	})
	api := &HTTPServer{Auth: a, WorkloadOwnerIssuer: original, WorkloadOwnerSubjects: []string{"workload:seed"}}
	handler := api.control("fileManagementCreateBatch", func(w http.ResponseWriter, r *http.Request, p Principal) error {
		if p != (Principal{Type: "SERVICE", ID: "workload:seed", Issuer: original}) {
			t.Fatal("owner mismatch")
		}
		w.WriteHeader(204)
		return nil
	})
	r := httptest.NewRequest("POST", "/v1/batches", nil)
	r.Header.Set("Authorization", "Bearer fixture")
	for _, tc := range []struct {
		iss   string
		grant bool
		want  int
	}{{current, true, 204}, {original, true, 401}, {current, false, 403}} {
		issuer, allowed = tc.iss, tc.grant
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Code != tc.want {
			t.Fatalf("unexpected status %d", w.Code)
		}
	}
	unconfigured := &HTTPServer{Auth: a}
	listed := Principal{Type: "SERVICE", ID: "workload:seed", Issuer: current}
	if unconfigured.storagePrincipal(listed) != listed {
		t.Fatal("unconfigured server changed ownership")
	}
	for _, p := range []Principal{{Type: "USER", ID: "workload:seed", Issuer: current}, {Type: "SERVICE", ID: "workload:other", Issuer: current}, {Type: "SERVICE", ID: "workload:seed", Issuer: "https://other.test"}} {
		if api.storagePrincipal(p) != p {
			t.Error("unexpected ownership change")
		}
	}
}
