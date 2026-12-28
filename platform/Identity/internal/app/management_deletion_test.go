package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAdminWorkloadManagementLifecycle(t *testing.T) {
	a, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	_, adminToken := directInteractiveUserAccessToken(t, a, true)
	var workload workloadResponse
	decodeManagementResponse(t, userJSON(t, http.MethodPost, server.URL+"/admin/workloads", adminToken,
		map[string]any{"name": "Task", "description": "Original"}, http.StatusCreated), &workload)
	resource := "https://management.example.test/api"
	var verifier clientResponse
	decodeManagementResponse(t, userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_role": clientRoleResource, "name": "Verifier", "introspection_resources": []string{resource},
		"token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, http.StatusCreated), &verifier)
	var clients []clientResponse
	var tokens []string
	for range 2 {
		var client clientResponse
		decodeManagementResponse(t, userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
			"client_role": clientRoleWorkload, "workload_id": workload.ID, "name": "Task config",
			"allowed_scopes": []string{"tasks.read"}, "allowed_resources": []string{resource},
			"token_endpoint_auth_methods": []string{clientAuthMethodBasic},
		}, http.StatusCreated), &client)
		clients = append(clients, client)
		tokens = append(tokens, exchangeClientCredentials(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, resource, "tasks.read", http.StatusOK))
	}
	path := server.URL + "/admin/workloads/" + workload.ID
	var updated workloadResponse
	decodeManagementResponse(t, userJSON(t, http.MethodPatch, path, adminToken,
		map[string]any{"name": "Renamed task", "description": "Updated", "disabled": true}, http.StatusOK), &updated)
	if updated.Name != "Renamed task" || updated.Description != "Updated" || !updated.Disabled || updated.Subject != workload.Subject {
		t.Fatalf("updated workload = %#v", updated)
	}
	for i, client := range clients {
		if got := introspectTestToken(t, server.URL, verifier.ClientID, verifier.InitialCredential.ClientSecret, tokens[i]); got["active"] != false {
			t.Fatalf("disabled workload token remains active: %#v", got)
		}
		exchangeClientCredentials(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, resource, "tasks.read", http.StatusUnauthorized)
	}
	userJSON(t, http.MethodPatch, path, adminToken, map[string]any{"disabled": false}, http.StatusOK)
	userJSON(t, http.MethodDelete, path, adminToken, nil, http.StatusConflict)
	userJSON(t, http.MethodDelete, server.URL+"/admin/clients/"+clients[0].ClientID, adminToken, nil, http.StatusOK)
	credentials, err := a.store.OAuthClientCredentials(clients[0].ClientID)
	if err != nil || len(credentials) != 0 {
		t.Fatalf("deleted client's credentials remain: %#v, %v", credentials, err)
	}
	if got := introspectTestToken(t, server.URL, verifier.ClientID, verifier.InitialCredential.ClientSecret, tokens[0]); got["active"] != false {
		t.Fatalf("deleted client token remains active: %#v", got)
	}
	if got := introspectTestToken(t, server.URL, verifier.ClientID, verifier.InitialCredential.ClientSecret, tokens[1]); got["active"] != true {
		t.Fatalf("unrelated client token was invalidated: %#v", got)
	}
	userJSON(t, http.MethodDelete, path, adminToken, nil, http.StatusConflict)
	userJSON(t, http.MethodDelete, server.URL+"/admin/clients/"+clients[1].ClientID, adminToken, nil, http.StatusOK)
	var deleted map[string]string
	decodeManagementResponse(t, userJSON(t, http.MethodDelete, path, adminToken, nil, http.StatusOK), &deleted)
	if deleted["status"] != "deleted" || deleted["workload_id"] != workload.ID {
		t.Fatalf("delete response = %#v", deleted)
	}
	userJSON(t, http.MethodGet, path, adminToken, nil, http.StatusNotFound)
	userJSON(t, http.MethodDelete, path, adminToken, nil, http.StatusNotFound)
	var count int
	if err := a.store.db.QueryRow(`SELECT count(*) FROM admin_audit_logs WHERE action='workload.delete' AND resource_id=$1`, workload.ID).Scan(&count); err != nil || count != 1 {
		t.Fatalf("workload deletion audit count=%d err=%v", count, err)
	}
	userJSON(t, http.MethodDelete, server.URL+"/admin/clients/"+verifier.ClientID, adminToken, nil, http.StatusOK)
	introspectTestTokenStatus(t, server.URL, verifier.ClientID, verifier.InitialCredential.ClientSecret, tokens[1], http.StatusUnauthorized)
}

func TestAdminDeleteIdentityProviderReferenceChecks(t *testing.T) {
	a, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	_, adminToken := directInteractiveUserAccessToken(t, a, true)
	provider := managementTestProvider(t, a, true)
	path := server.URL + "/admin/identity-providers/" + provider.ID
	assertManagementError(t, userJSON(t, http.MethodDelete, path, adminToken, nil, http.StatusConflict), ErrProviderEnabled)
	userJSON(t, http.MethodPatch, path, adminToken, map[string]any{"enabled": false}, http.StatusOK)
	client := testClient("provider-ref-"+randomDigits(8), "management-test-secret")
	client.AllowedLoginWays = []string{"self", provider.ID}
	if err := a.store.CreateClient(client); err != nil {
		t.Fatal(err)
	}
	assertManagementError(t, userJSON(t, http.MethodDelete, path, adminToken, nil, http.StatusConflict), ErrProviderClients)
	userJSON(t, http.MethodPatch, server.URL+"/admin/clients/"+client.ID, adminToken,
		map[string]any{"allowed_login_ways": []string{"self"}, "default_identity_provider": provider.ID}, http.StatusOK)
	assertManagementError(t, userJSON(t, http.MethodDelete, path, adminToken, nil, http.StatusConflict), ErrProviderClients)
	userJSON(t, http.MethodPatch, server.URL+"/admin/clients/"+client.ID, adminToken,
		map[string]any{"default_identity_provider": ""}, http.StatusOK)
	var deleted map[string]string
	decodeManagementResponse(t, userJSON(t, http.MethodDelete, path, adminToken, nil, http.StatusOK), &deleted)
	if deleted["provider_id"] != provider.ID || deleted["status"] != "deleted" {
		t.Fatalf("delete response = %#v", deleted)
	}
	userJSON(t, http.MethodGet, path, adminToken, nil, http.StatusNotFound)
	userJSON(t, http.MethodDelete, path, adminToken, nil, http.StatusNotFound)
	var audit string
	if err := a.store.db.QueryRow(`SELECT before::text FROM admin_audit_logs WHERE action='identity_provider.delete' AND resource_id=$1`, provider.ID).Scan(&audit); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(audit, provider.UpstreamClientSecret) {
		t.Fatal("provider deletion audit exposed its secret")
	}
	linked := managementTestProvider(t, a, false)
	user, err := a.store.UpsertUserByExternalIdentity(linked, map[string]any{"sub": "external-user"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	assertManagementError(t, userJSON(t, http.MethodDelete, server.URL+"/admin/identity-providers/"+linked.ID, adminToken, nil, http.StatusConflict), ErrProviderUsers)
	if _, exists := a.store.User(user.ID); !exists {
		t.Fatal("referenced user was deleted")
	}
	identities, err := a.store.ExternalIdentitiesByUser(user.ID)
	if err != nil || len(identities) != 1 {
		t.Fatalf("external binding was changed: %#v, %v", identities, err)
	}
}

func TestManagementDeletionRequiresAdminWriteAndRecentAuthentication(t *testing.T) {
	a, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	admin, adminToken := directInteractiveUserAccessToken(t, a, true)
	_, userToken := directInteractiveUserAccessToken(t, a, false)
	workload := WorkloadIdentity{ID: "wld_" + randomDigits(8), Subject: "workload:" + randomDigits(8), Name: "Preserve", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := a.store.CreateWorkload(workload); err != nil {
		t.Fatal(err)
	}
	provider := managementTestProvider(t, a, false)
	paths := []string{"/admin/workloads/" + workload.ID, "/admin/identity-providers/" + provider.ID}
	stored, err := a.store.AccessToken(adminToken, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	readScopes := []string{"openid", scopeAdminRead}
	readToken, readJTI, err := a.issueAccessTokenForAudience(testClientID, admin, readScopes, testClientID, a.config.AccessTokenTTL, time.Now(), stored.SessionFamilyID)
	if err != nil {
		t.Fatal(err)
	}
	readState := stored
	readState.Token, readState.JTI, readState.Scope = readToken, readJTI, readScopes
	if err := a.store.SaveAccessToken(readState); err != nil {
		t.Fatal(err)
	}
	if err := a.store.redis.Del(context.Background(), a.store.redisKey("recent_authentication", admin.ID, stored.SessionFamilyID)).Err(); err != nil {
		t.Fatal(err)
	}
	for _, path := range paths {
		userJSON(t, http.MethodDelete, server.URL+path, "", nil, http.StatusUnauthorized)
		userJSON(t, http.MethodDelete, server.URL+path, userToken, nil, http.StatusUnauthorized)
		userJSON(t, http.MethodDelete, server.URL+path, readToken, nil, http.StatusForbidden)
		userJSON(t, http.MethodDelete, server.URL+path, adminToken, nil, http.StatusPreconditionRequired)
	}
	if _, err := a.store.Workload(workload.ID); err != nil {
		t.Fatal("unauthorized request deleted workload", err)
	}
	if _, exists := a.store.IdentityProvider(provider.ID); !exists {
		t.Fatal("unauthorized request deleted provider")
	}
}

func TestExternalProvidersDisabledRejectsIdentityProviderDeletion(t *testing.T) {
	a, server, _ := newPrivateTestServer(t, Config{Issuer: "http://identity.test", ExternalProvidersDisabled: true})
	_, token := directInteractiveUserAccessToken(t, a, true)
	provider := managementTestProvider(t, a, false)
	userJSON(t, http.MethodDelete, server.URL+"/admin/identity-providers/"+provider.ID, token, nil, http.StatusForbidden)
	if _, exists := a.store.IdentityProvider(provider.ID); !exists {
		t.Fatal("private-mode request deleted provider")
	}
}

func managementTestProvider(t *testing.T, a *App, enabled bool) IdentityProvider {
	t.Helper()
	issuer := "https://idp-" + randomDigits(8) + ".example.test"
	provider := IdentityProvider{
		ID: "provider-" + randomDigits(8), Type: "oidc", Name: "Test provider", Issuer: issuer,
		AuthorizationEndpoint: issuer + "/authorize", TokenEndpoint: issuer + "/token", JWKSURI: issuer + "/jwks",
		UpstreamClientID: "upstream-test", UpstreamClientSecret: "private-upstream-secret",
		Scopes: []string{"openid"}, Config: map[string]string{}, SecretConfig: map[string]string{},
		Enabled: enabled, CreatedAt: time.Now(), UpdatedAt: time.Now(),
	}
	if err := a.store.CreateIdentityProvider(provider); err != nil {
		t.Fatal(err)
	}
	return provider
}

func decodeManagementResponse(t *testing.T, body []byte, target any) {
	t.Helper()
	if err := json.Unmarshal(body, target); err != nil {
		t.Fatal(err)
	}
}

func assertManagementError(t *testing.T, body []byte, expected error) {
	t.Helper()
	var payload map[string]string
	decodeManagementResponse(t, body, &payload)
	if payload["error"] != expected.Error() {
		t.Fatalf("error = %q, want %q", payload["error"], expected)
	}
}
