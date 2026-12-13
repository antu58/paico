package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"
)

func TestDirectoryDeleteTokenBoundary(t *testing.T) {
	issuer := "https://identity.test"
	valid := AccessToken{PrincipalType: "workload", Audience: issuer + "/api/directory", Scope: []string{"identity.directory.delete"}}
	if !directoryDeleteAllowed(valid, issuer) {
		t.Fatal("delete workload rejected")
	}
	for _, token := range []AccessToken{
		{PrincipalType: "user", Audience: valid.Audience, Scope: valid.Scope},
		{PrincipalType: "workload", Audience: issuer + "/api", Scope: valid.Scope},
		{PrincipalType: "workload", Audience: valid.Audience, Scope: []string{"identity.directory.read"}},
		{PrincipalType: "workload", Audience: valid.Audience, Scope: []string{"identity.directory.provision"}},
		{PrincipalType: "workload", Audience: valid.Audience, Scope: []string{"admin:write"}},
	} {
		if directoryDeleteAllowed(token, issuer) {
			t.Fatal("credential boundary bypassed")
		}
	}
}

func TestDirectoryDeleteOrdinaryAccountProtectsOperationsAdmin(t *testing.T) {
	a, server, _ := newTestServer(t, Config{Issuer: "https://identity.test"})
	actor, adminToken := directInteractiveUserAccessToken(t, a, true)
	body := userJSON(t, http.MethodPost, server.URL+"/admin/workloads", adminToken, map[string]any{"name": "directory-delete"}, 201)
	var workload workloadResponse
	if err := json.Unmarshal(body, &workload); err != nil {
		t.Fatal(err)
	}
	body = userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id": "delete-" + randomDigits(8), "name": "Delete users", "client_role": "workload", "workload_id": workload.ID,
		"allowed_scopes": []string{"identity.directory.delete", "identity.directory.read", "identity.directory.provision"},
		"grant_types":    []string{grantClientCredentials}, "allowed_resources": []string{a.config.Issuer + "/api/directory"},
		"token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, 201)
	var client clientResponse
	if err := json.Unmarshal(body, &client); err != nil {
		t.Fatal(err)
	}
	token := exchangeClientCredentials(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, a.config.Issuer+"/api/directory", "identity.directory.delete", 200)
	input := map[string]any{"actor_issuer": a.config.Issuer, "actor_sub": actor.Subject, "request_id": "delete-request"}
	user, userToken := directInteractiveUserAccessToken(t, a, false)
	endpoint := server.URL + "/api/directory/users/" + user.Subject
	for _, scope := range []string{"identity.directory.read", "identity.directory.provision"} {
		other := exchangeClientCredentials(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, a.config.Issuer+"/api/directory", scope, 200)
		userJSON(t, http.MethodDelete, endpoint, other, input, 403)
	}
	userJSON(t, http.MethodDelete, endpoint, adminToken, input, 403)
	userJSON(t, http.MethodDelete, endpoint, userToken, input, 403)
	input["is_admin"] = false
	userJSON(t, http.MethodDelete, endpoint, token, input, 400)
	delete(input, "is_admin")
	input["actor_issuer"] = "https://other.test"
	userJSON(t, http.MethodDelete, endpoint, token, input, 400)
	input["actor_issuer"] = a.config.Issuer
	userJSON(t, http.MethodDelete, server.URL+"/api/directory/users/"+actor.Subject, token, input, 403)
	// A rejected target must retain its usable session, not just its row.
	userJSON(t, http.MethodGet, server.URL+"/admin/users", adminToken, nil, 200)
	userJSON(t, http.MethodDelete, endpoint, token, input, 200)
	if _, found := a.store.User(user.ID); found {
		t.Fatal("deleted user remains")
	}
	if _, _, err := a.authenticatedAccessToken(userToken, time.Now()); err == nil {
		t.Fatal("deleted user's token remains valid")
	}
	userJSON(t, http.MethodDelete, endpoint, token, input, 404)
	var count int
	if err := a.store.db.QueryRow(`SELECT count(*) FROM admin_audit_logs WHERE action='user.delete' AND resource_id=$1 AND after->>'actor_sub'=$2 AND after->>'request_id'='delete-request'`, user.ID, actor.Subject).Scan(&count); err != nil || count != 1 {
		t.Fatalf("audit=%d err=%v", count, err)
	}
	// Recheck the authoritative flag inside the locked deletion transaction.
	called := false
	_, err := a.store.deleteOrdinaryUserWithAudit(actor.Subject, AdminAuditLog{}, func(string) error { called = true; return nil })
	if !errors.Is(err, errDirectoryAdminProtected) || called {
		t.Fatal("admin guard ran after deletion side effects")
	}
}
