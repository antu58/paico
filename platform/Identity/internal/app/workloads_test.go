package app

import (
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestWorkloadClientCredentialsAndIntrospectionLifecycle(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	admin, adminToken := directInteractiveUserAccessToken(t, identity, true)
	resource := "https://gateway-control.example.test/api"

	body := userJSON(t, http.MethodPost, server.URL+"/admin/workloads", adminToken, map[string]any{
		"name": "business-ci", "description": "Uploads reviewed OpenAPI contracts",
	}, http.StatusCreated)
	var workload workloadResponse
	if err := json.Unmarshal(body, &workload); err != nil || workload.ID == "" || !strings.HasPrefix(workload.Subject, "workload:") {
		t.Fatalf("workload = %#v, err = %v", workload, err)
	}

	body = userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id":                   "business-ci-client",
		"name":                        "Business CI",
		"workload_id":                 workload.ID,
		"allowed_scopes":              []string{"gateway.release.read", "gateway.release.write"},
		"grant_types":                 []string{grantClientCredentials},
		"allowed_resources":           []string{resource},
		"token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, http.StatusCreated)
	var client clientResponse
	if err := json.Unmarshal(body, &client); err != nil {
		t.Fatalf("decode workload client: %v", err)
	}
	if client.WorkloadID != workload.ID || client.InitialCredential == nil ||
		!strings.HasPrefix(client.InitialCredential.ClientSecret, "id_cc_cc_") {
		t.Fatalf("workload client = %#v", client)
	}
	plainSecret := client.InitialCredential.ClientSecret
	credentialID := client.InitialCredential.ID

	accessToken := exchangeClientCredentials(t, server.URL, client.ClientID, plainSecret, resource,
		"gateway.release.write", http.StatusOK)
	state, err := identity.store.AccessToken(accessToken, time.Now())
	if err != nil || state.PrincipalType != "workload" || state.Subject != workload.Subject ||
		state.CredentialID != credentialID || state.Audience != resource {
		t.Fatalf("workload access token state = %#v, err = %v", state, err)
	}
	userJSON(t, http.MethodGet, server.URL+"/oauth2/userinfo", accessToken, nil, http.StatusUnauthorized)

	resourceServerBody := userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id": "gateway-data-plane", "client_role": clientRoleResource, "name": "Gateway Data Plane",
		"introspection_resources": []string{resource}, "token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, http.StatusCreated)
	var resourceServer clientResponse
	if err := json.Unmarshal(resourceServerBody, &resourceServer); err != nil || resourceServer.ClientRole != clientRoleResource || resourceServer.InitialCredential == nil || resourceServer.InitialCredential.ClientSecret == "" || len(resourceServer.GrantTypes) != 0 {
		t.Fatalf("resource server = %#v, err = %v", resourceServer, err)
	}
	resourceServerSecret := resourceServer.InitialCredential.ClientSecret
	introspection := introspectTestToken(t, server.URL, resourceServer.ClientID, resourceServerSecret, accessToken)
	if introspection["credential_type"] != "client_credentials" || introspection["sid"] != nil || introspection["browser_session_id"] != nil {
		t.Error("workload introspection must identify client credentials without a session")
	}
	if introspection["active"] != true || introspection["sub"] != workload.Subject ||
		introspection["principal_type"] != "workload" || introspection["aud"] != resource ||
		introspection["scope"] != "gateway.release.write" {
		t.Fatalf("introspection = %#v", introspection)
	}
	storedAdminToken, err := identity.store.AccessToken(adminToken, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	profileToken, profileJTI, err := identity.issueAccessTokenForAudience(testClientID, admin, storedAdminToken.Scope,
		resource, identity.config.AccessTokenTTL, time.Now(), storedAdminToken.SessionFamilyID)
	if err != nil {
		t.Fatal(err)
	}
	profileState := storedAdminToken
	profileState.Token = profileToken
	profileState.JTI = profileJTI
	profileState.Audience = resource
	if err := identity.store.SaveAccessToken(profileState); err != nil {
		t.Fatal(err)
	}
	bootstrapSecret := "bootstrap-resource-secret-123456789"
	profileIntrospection := introspectTestToken(t, server.URL, resourceServer.ClientID, resourceServerSecret, profileToken)
	if profileIntrospection["principal_type"] != "user" || profileIntrospection["name"] != admin.Name {
		t.Fatalf("profile introspection = %#v", profileIntrospection)
	}
	if action, err := identity.store.EnsureBootstrapOAuthClientCredential(resourceServer.ClientID, bootstrapSecret, time.Now()); err != nil || action != "created" {
		t.Fatalf("ensure bootstrap credential action=%q err=%v", action, err)
	}
	introspection = introspectTestToken(t, server.URL, resourceServer.ClientID, bootstrapSecret, accessToken)
	if introspection["active"] != true {
		t.Fatalf("bootstrap credential introspection = %#v", introspection)
	}
	credentials, err := identity.store.OAuthClientCredentials(resourceServer.ClientID)
	if err != nil {
		t.Fatal(err)
	}
	var bootstrapCredential OAuthClientCredential
	for _, credential := range credentials {
		if credential.Name == "bootstrap" {
			bootstrapCredential = credential
			break
		}
	}
	if bootstrapCredential.ID == "" || bootstrapCredential.ExpiresAt == nil || !bootstrapCredential.ExpiresAt.After(time.Now().Add(89*24*time.Hour)) {
		t.Fatal("bootstrap credential was not listed")
	}
	if _, err := identity.store.RevokeOAuthClientCredential(resourceServer.ClientID, bootstrapCredential.ID, time.Now()); err != nil {
		t.Fatal(err)
	}
	if action, err := identity.store.EnsureBootstrapOAuthClientCredential(resourceServer.ClientID, bootstrapSecret, time.Now()); err != nil || action != "unchanged" {
		t.Fatalf("re-ensure revoked bootstrap credential action=%q err=%v", action, err)
	}
	introspectTestTokenStatus(t, server.URL, resourceServer.ClientID, bootstrapSecret, accessToken, http.StatusUnauthorized)

	listBody := userJSON(t, http.MethodGet, server.URL+"/admin/clients/"+client.ClientID+"/credentials", adminToken, nil, http.StatusOK)
	if strings.Contains(string(listBody), plainSecret) {
		t.Fatal("credential list exposed plaintext client secret")
	}
	userJSON(t, http.MethodDelete, server.URL+"/admin/clients/"+client.ClientID+"/credentials/"+credentialID,
		adminToken, nil, http.StatusOK)
	introspection = introspectTestToken(t, server.URL, resourceServer.ClientID, resourceServerSecret, accessToken)
	if introspection["active"] != false || len(introspection) != 1 {
		t.Fatalf("revoked token introspection = %#v", introspection)
	}
	exchangeClientCredentials(t, server.URL, client.ClientID, plainSecret, resource, "gateway.release.write", http.StatusUnauthorized)
}

func TestClientCredentialsRejectsScopeAndResourceEscalation(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	_, adminToken := directInteractiveUserAccessToken(t, identity, true)
	workloadBody := userJSON(t, http.MethodPost, server.URL+"/admin/workloads", adminToken,
		map[string]any{"name": "restricted-ci"}, http.StatusCreated)
	var workload workloadResponse
	_ = json.Unmarshal(workloadBody, &workload)
	clientBody := userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id": "restricted-ci-client", "name": "Restricted CI", "workload_id": workload.ID,
		"allowed_scopes": []string{"gateway.contract.read"}, "allowed_resources": []string{"https://control.example.test/api"},
		"grant_types": []string{grantClientCredentials}, "token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, http.StatusCreated)
	var client clientResponse
	_ = json.Unmarshal(clientBody, &client)
	secret := client.InitialCredential.ClientSecret

	exchangeClientCredentials(t, server.URL, client.ClientID, secret, "https://other.example.test/api", "gateway.contract.read", http.StatusBadRequest)
	exchangeClientCredentials(t, server.URL, client.ClientID, secret, "https://control.example.test/api", "gateway.release.write", http.StatusBadRequest)
	exchangeClientCredentials(t, server.URL, client.ClientID, secret, "", "gateway.contract.read", http.StatusBadRequest)
}

func TestOnlyDedicatedResourceServerCanIntrospect(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	_, adminToken := directInteractiveUserAccessToken(t, identity, true)
	resource := "https://orders.example.test/api"
	workloadBody := userJSON(t, http.MethodPost, server.URL+"/admin/workloads", adminToken,
		map[string]any{"name": "orders-runtime"}, http.StatusCreated)
	var workload workloadResponse
	_ = json.Unmarshal(workloadBody, &workload)

	// Role validation rejects trying to combine token acquisition and token
	// introspection on one OAuth client.
	userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id": "mixed-machine-client", "name": "Mixed", "workload_id": workload.ID,
		"allowed_scopes": []string{"orders.read"}, "allowed_resources": []string{resource},
		"introspection_resources": []string{resource}, "grant_types": []string{grantClientCredentials},
		"token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, http.StatusBadRequest)

	clientBody := userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id": "orders-runtime-client", "name": "Orders Runtime", "workload_id": workload.ID,
		"allowed_scopes": []string{"orders.read"}, "allowed_resources": []string{resource},
		"grant_types": []string{grantClientCredentials}, "token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, http.StatusCreated)
	var client clientResponse
	_ = json.Unmarshal(clientBody, &client)
	token := exchangeClientCredentials(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, resource, "orders.read", http.StatusOK)
	introspectTestTokenStatus(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, token, http.StatusUnauthorized)
}

func TestMachineClientUpdateKeepsSingleCredentialChannel(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	_, adminToken := directInteractiveUserAccessToken(t, identity, true)
	resource := "https://orders.example.test/api"
	workloadBody := userJSON(t, http.MethodPost, server.URL+"/admin/workloads", adminToken,
		map[string]any{"name": "orders-updater"}, http.StatusCreated)
	var workload workloadResponse
	_ = json.Unmarshal(workloadBody, &workload)
	clientBody := userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id": "orders-updater-client", "name": "Orders Updater", "workload_id": workload.ID,
		"allowed_scopes": []string{"orders.write"}, "allowed_resources": []string{resource},
		"grant_types": []string{grantClientCredentials}, "token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, http.StatusCreated)
	var client clientResponse
	_ = json.Unmarshal(clientBody, &client)
	userJSON(t, http.MethodPatch, server.URL+"/admin/clients/"+client.ClientID, adminToken,
		map[string]any{"name": "Orders Updater v2"}, http.StatusOK)
	stored, ok := identity.store.Client(client.ClientID)
	if !ok || stored.Secret != "" {
		t.Fatalf("updated machine client interactive secret = %q, exists=%t", stored.Secret, ok)
	}
}

func TestResourceServerUpdateExpandsIntrospectionWithoutRotatingCredential(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	_, adminToken := directInteractiveUserAccessToken(t, identity, true)
	suffix := randomDigits(8)
	resourceOne := "https://api.example.test/api/orders"
	resourceTwo := "https://api.example.test/api/patrol"
	workloadBody := userJSON(t, http.MethodPost, server.URL+"/admin/workloads", adminToken,
		map[string]any{"name": "patrol-runtime"}, http.StatusCreated)
	var workload workloadResponse
	_ = json.Unmarshal(workloadBody, &workload)
	workloadClientBody := userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id": "patrol-runtime-" + suffix, "name": "Patrol Runtime", "workload_id": workload.ID,
		"allowed_scopes": []string{"patrol.read"}, "allowed_resources": []string{resourceTwo},
		"grant_types": []string{grantClientCredentials}, "token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, http.StatusCreated)
	var workloadClient clientResponse
	_ = json.Unmarshal(workloadClientBody, &workloadClient)
	accessToken := exchangeClientCredentials(t, server.URL, workloadClient.ClientID,
		workloadClient.InitialCredential.ClientSecret, resourceTwo, "patrol.read", http.StatusOK)

	resourceServerBody := userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id": "gateway-data-plane-" + suffix, "client_role": clientRoleResource, "name": "Gateway Data Plane",
		"introspection_resources": []string{resourceOne}, "token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, http.StatusCreated)
	var resourceServer clientResponse
	_ = json.Unmarshal(resourceServerBody, &resourceServer)
	credentialSecret := resourceServer.InitialCredential.ClientSecret
	before := introspectTestToken(t, server.URL, resourceServer.ClientID, credentialSecret, accessToken)
	if before["active"] != false || len(before) != 1 {
		t.Fatalf("introspection before registration = %#v", before)
	}

	updatedBody := userJSON(t, http.MethodPatch, server.URL+"/admin/clients/"+resourceServer.ClientID, adminToken,
		map[string]any{"introspection_resources": []string{resourceOne, resourceTwo}}, http.StatusOK)
	var updated clientResponse
	_ = json.Unmarshal(updatedBody, &updated)
	if !slices.Equal(updated.IntrospectionResources, []string{resourceOne, resourceTwo}) {
		t.Fatalf("introspection resources = %#v", updated.IntrospectionResources)
	}
	after := introspectTestToken(t, server.URL, resourceServer.ClientID, credentialSecret, accessToken)
	if after["active"] != true || after["aud"] != resourceTwo {
		t.Fatalf("introspection after registration = %#v", after)
	}
}

func TestInteractiveClientUpdateKeepsBusinessResourcesAndScopes(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	_, adminToken := directInteractiveUserAccessToken(t, identity, true)
	resource := "https://api.example.test/api/patrol"
	clientBody := userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id": "patrol-web-" + randomDigits(8), "client_role": clientRoleInteractive, "name": "Patrol Web",
		"redirect_uris":     []string{"https://api.example.test/patrol/"},
		"allowed_scopes":    []string{"openid", "profile", "patrol.read"},
		"allowed_resources": []string{resource}, "allowed_login_ways": []string{"self"},
		"token_endpoint_auth_methods": []string{clientAuthMethodNone},
	}, http.StatusCreated)
	var created clientResponse
	_ = json.Unmarshal(clientBody, &created)
	if !slices.Equal(created.AllowedResources, []string{resource}) ||
		!slices.Equal(created.AllowedScopes, []string{"openid", "profile", "patrol.read"}) {
		t.Fatalf("created business client = %#v", created)
	}

	updatedBody := userJSON(t, http.MethodPatch, server.URL+"/admin/clients/"+created.ClientID, adminToken,
		map[string]any{"allowed_scopes": []string{"openid", "profile", "patrol.read", "patrol.write"}}, http.StatusOK)
	var updated clientResponse
	_ = json.Unmarshal(updatedBody, &updated)
	if !slices.Equal(updated.AllowedResources, []string{resource}) ||
		!slices.Equal(updated.AllowedScopes, []string{"openid", "profile", "patrol.read", "patrol.write"}) {
		t.Fatalf("updated business client = %#v", updated)
	}
}

func exchangeClientCredentials(t *testing.T, baseURL, clientID, secret, resource, scope string, wantStatus int) string {
	t.Helper()
	form := url.Values{"grant_type": {grantClientCredentials}, "scope": {scope}}
	if resource != "" {
		form.Set("resource", resource)
	}
	request, err := http.NewRequest(http.MethodPost, baseURL+"/oauth2/token", strings.NewReader(form.Encode()))
	if err != nil {
		t.Fatalf("create client credentials request: %v", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.SetBasicAuth(clientID, secret)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("client credentials request: %v", err)
	}
	defer response.Body.Close()
	var payload map[string]any
	_ = json.NewDecoder(response.Body).Decode(&payload)
	if response.StatusCode != wantStatus {
		t.Fatalf("client credentials status = %d, want %d, payload = %#v", response.StatusCode, wantStatus, payload)
	}
	accessToken, _ := payload["access_token"].(string)
	return accessToken
}

func introspectTestToken(t *testing.T, baseURL, clientID, secret, token string) map[string]any {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, baseURL+"/oauth2/introspect",
		strings.NewReader(url.Values{"token": {token}, "token_type_hint": {"access_token"}}.Encode()))
	if err != nil {
		t.Fatalf("create introspection request: %v", err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.SetBasicAuth(clientID, secret)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("introspection request: %v", err)
	}
	defer response.Body.Close()
	var payload map[string]any
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil || response.StatusCode != http.StatusOK {
		t.Fatalf("introspection status = %d payload = %#v err = %v", response.StatusCode, payload, err)
	}
	return payload
}

func introspectTestTokenStatus(t *testing.T, baseURL, clientID, secret, token string, wantStatus int) {
	t.Helper()
	request, err := http.NewRequest(http.MethodPost, baseURL+"/oauth2/introspect",
		strings.NewReader(url.Values{"token": {token}}.Encode()))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	request.SetBasicAuth(clientID, secret)
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	if response.StatusCode != wantStatus {
		t.Fatalf("introspection status = %d, want %d", response.StatusCode, wantStatus)
	}
}
