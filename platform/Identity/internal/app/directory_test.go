package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDirectoryTokenBoundary(t *testing.T) {
	issuer := "https://identity.example.com"
	valid := AccessToken{PrincipalType: "workload", Audience: issuer + "/api/directory", Scope: []string{"identity.directory.read"}}
	if !directoryTokenAllowed(valid, issuer) {
		t.Fatal("directory workload rejected")
	}
	for _, token := range []AccessToken{
		{PrincipalType: "user", Audience: valid.Audience, Scope: valid.Scope},
		{PrincipalType: "workload", Audience: issuer + "/api", Scope: valid.Scope},
		{PrincipalType: "workload", Audience: valid.Audience, Scope: []string{"admin:read"}},
		{},
	} {
		if directoryTokenAllowed(token, issuer) {
			t.Fatal("wrong principal, resource, or scope accepted")
		}
	}
}

func isolateTestDatabase(t *testing.T) {
	t.Helper()
	databaseURL := testDatabaseURL(t)
	db, err := sql.Open("postgres", databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	schema := "fixture_" + randomDigits(12)
	if _, err := db.Exec(`CREATE SCHEMA "` + schema + `"`); err != nil {
		db.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Exec(`DROP SCHEMA "` + schema + `" CASCADE`); db.Close() })
	scoped, err := databaseURLWithSearchPath(databaseURL, schema)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("IDENTITY_TEST_DATABASE_URL", scoped)
}

func TestDirectoryPaginationTotalAndMinimalFields(t *testing.T) {
	isolateTestDatabase(t)
	identity, server, _ := newTestServer(t, Config{Issuer: "https://identity.test"})
	if users, total, err := identity.store.Users(context.Background(), 10, 0); err != nil || len(users) != 0 || total != 0 {
		t.Fatalf("empty directory: users=%d total=%d err=%v", len(users), total, err)
	}
	adminToken := directAdminAccessToken(t, identity)
	for range 3 {
		user := newUser(time.Now())
		user.Email = "directory-page-" + randomDigits(10) + "@example.test"
		if _, err := identity.store.CreateUser(user); err != nil {
			t.Fatal(err)
		}
	}
	body := userJSON(t, http.MethodPost, server.URL+"/admin/workloads", adminToken, map[string]any{"name": "directory-pages"}, 201)
	var workload workloadResponse
	if err := json.Unmarshal(body, &workload); err != nil {
		t.Fatal(err)
	}
	body = userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id": "directory-pages-" + randomDigits(8), "name": "Directory pages", "client_role": "workload", "workload_id": workload.ID,
		"allowed_scopes": []string{"identity.directory.read"}, "grant_types": []string{grantClientCredentials},
		"allowed_resources": []string{identity.config.Issuer + "/api/directory"}, "token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, 201)
	var client clientResponse
	if err := json.Unmarshal(body, &client); err != nil {
		t.Fatal(err)
	}
	token := exchangeClientCredentials(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, identity.config.Issuer+"/api/directory", "identity.directory.read", 200)
	seen := map[string]bool{}
	for _, tc := range []struct{ offset, length int }{{0, 3}, {3, 1}, {4, 0}, {100, 0}} {
		body = userJSON(t, http.MethodGet, fmt.Sprintf("%s/api/directory/users?limit=3&offset=%d", server.URL, tc.offset), token, nil, 200)
		var page struct {
			Items  []directoryUser `json:"items"`
			Total  int             `json:"total"`
			Limit  int             `json:"limit"`
			Offset int             `json:"offset"`
		}
		if err := json.Unmarshal(body, &page); err != nil || page.Items == nil || len(page.Items) != tc.length || page.Total != 4 || page.Limit != 3 || page.Offset != tc.offset {
			t.Fatalf("directory offset=%d: %s err=%v", tc.offset, body, err)
		}
		for _, user := range page.Items {
			if seen[user.Sub] {
				t.Fatal("duplicate subject across pages")
			}
			seen[user.Sub] = true
		}
		if strings.Contains(string(body), `"email"`) || strings.Contains(string(body), `"is_admin"`) {
			t.Fatal("directory exposed account administration fields")
		}
	}
	userJSON(t, http.MethodGet, server.URL+"/api/directory/users?limit=3", adminToken, nil, 403)
	userJSON(t, http.MethodGet, server.URL+"/api/directory/users?limit=0", token, nil, 400)
}
