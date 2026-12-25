package app

import (
	"database/sql"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestFirstPartyClientSpecs(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	clients, err := firstPartyClientSpecs(Config{
		AccountFrontendURL:      "https://account.example.com",
		AccountFrontendClientID: "account-client",
		ProjectName:             "PaiCo",
	}, now)
	if err != nil {
		t.Fatalf("firstPartyClientSpecs() error = %v", err)
	}
	if len(clients) != 1 {
		t.Fatalf("client count = %d, want 1", len(clients))
	}

	account := clients[0]
	if account.ID != "account-client" {
		t.Fatalf("account ID = %q", account.ID)
	}
	if account.Name != "PaiCo Account Frontend" {
		t.Fatalf("account name = %q, want PaiCo Account Frontend", account.Name)
	}
	if got, want := account.RedirectURIs, []string{"https://account.example.com/"}; !slices.Equal(got, want) {
		t.Fatalf("account redirect URIs = %v, want %v", got, want)
	}
	for _, scope := range []string{"openid", "account:read", "account:write", "admin:read", "admin:write"} {
		if !slices.Contains(account.AllowedScopes, scope) {
			t.Fatalf("account scopes missing %q: %v", scope, account.AllowedScopes)
		}
	}
	if got, want := account.TokenEndpointAuthMethods, []string{"none"}; !slices.Equal(got, want) {
		t.Fatalf("account auth methods = %v, want %v", got, want)
	}
	if account.Secret != "" {
		t.Fatal("account client should be public and must not have a secret")
	}
}

func TestFirstPartyClientSpecsAllowsLocalhostSubdomains(t *testing.T) {
	now := time.Date(2026, 6, 1, 12, 0, 0, 0, time.UTC)
	clients, err := firstPartyClientSpecs(Config{
		AccountFrontendURL: "http://account.localhost",
	}, now)
	if err != nil {
		t.Fatalf("firstPartyClientSpecs() error = %v", err)
	}
	if got, want := clients[0].RedirectURIs, []string{"http://account.localhost/"}; !slices.Equal(got, want) {
		t.Fatalf("account redirect URIs = %v, want %v", got, want)
	}
}

func TestBootstrapPublicClientSpecs(t *testing.T) {
	now := time.Date(2026, 8, 11, 12, 0, 0, 0, time.UTC)
	path := filepath.Join(t.TempDir(), "clients.json")
	payload := `{"clients":[{"client_id":"sample-public-client","name":"示例 Public Client","redirect_uris":["https://app.example.com/callback"],"allowed_scopes":["openid","profile","email","phone"],"allowed_login_ways":["self"]}]}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	clients, err := bootstrapPublicClientSpecs(Config{
		BootstrapPublicClientsFile: path,
		AccountFrontendClientID:    "identity-account-frontend",
		AutoRegistrationEnabled:    true,
		DefaultScopes:              []string{"openid"},
	}, now)
	if err != nil {
		t.Fatalf("bootstrapPublicClientSpecs() error = %v", err)
	}
	if len(clients) != 1 {
		t.Fatalf("client count = %d, want 1", len(clients))
	}
	client := clients[0]
	if client.ID != "sample-public-client" || client.Secret != "" {
		t.Fatalf("client = %#v", client)
	}
	if got, want := client.TokenEndpointAuthMethods, []string{"none"}; !slices.Equal(got, want) {
		t.Fatalf("token endpoint auth methods = %v, want %v", got, want)
	}
}

func TestBootstrapPublicClientSpecsRejectsUnknownFields(t *testing.T) {
	path := filepath.Join(t.TempDir(), "clients.json")
	if err := os.WriteFile(path, []byte(`{"clients":[],"client_secret":"must-not-be-supported"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := bootstrapPublicClientSpecs(Config{BootstrapPublicClientsFile: path}, time.Now())
	if err == nil {
		t.Fatal("expected unknown field to be rejected")
	}
}

func TestBootstrapConfidentialClientSpecs(t *testing.T) {
	t.Setenv("TEST_GATEWAY_CONTROL_SECRET", "test-gateway-control-secret-123456789")
	path := filepath.Join(t.TempDir(), "confidential-clients.json")
	payload := `{"clients":[{"client_id":"gateway-control","name":"Gateway Control Plane","redirect_uris":["https://api.example.com/gateway-control/auth/callback"],"allowed_scopes":["openid","profile","email"],"allowed_login_ways":["self","paico"],"token_endpoint_auth_methods":["client_secret_post"],"client_secret_env":"TEST_GATEWAY_CONTROL_SECRET"}]}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	_, clients, err := bootstrapConfidentialClientSpecs(Config{
		BootstrapConfidentialClientsFile: path,
		AccountFrontendClientID:          "identity-account-frontend",
		AutoRegistrationEnabled:          true,
		DefaultScopes:                    []string{"openid"},
	}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 1 || clients[0].ID != "gateway-control" || clients[0].Secret == "" {
		t.Fatalf("clients = %#v", clients)
	}
	if got, want := clients[0].TokenEndpointAuthMethods, []string{"client_secret_post"}; !slices.Equal(got, want) {
		t.Fatalf("auth methods = %v, want %v", got, want)
	}
}

func TestBootstrapConfidentialClientSpecsRequiresStrongEnvironmentSecret(t *testing.T) {
	t.Setenv("TEST_GATEWAY_CONTROL_WEAK_SECRET", "short")
	path := filepath.Join(t.TempDir(), "confidential-clients.json")
	payload := `{"clients":[{"client_id":"gateway-control","redirect_uris":["https://api.example.com/gateway-control/auth/callback"],"client_secret_env":"TEST_GATEWAY_CONTROL_WEAK_SECRET"}]}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := bootstrapConfidentialClientSpecs(Config{BootstrapConfidentialClientsFile: path}, time.Now())
	if err == nil {
		t.Fatal("expected weak secret to be rejected")
	}
}

func TestBootstrapResourceServerCreatesDedicatedProvisioningCredential(t *testing.T) {
	t.Setenv("TEST_RESOURCE_SERVER_SECRET", "test-resource-server-secret-123456789")
	path := filepath.Join(t.TempDir(), "resource-server.json")
	payload := `{"clients":[{"client_id":"gateway-data-plane","client_role":"resource_server","introspection_resources":["https://api.example.com/orders"],"token_endpoint_auth_methods":["client_secret_basic"],"client_secret_env":"TEST_RESOURCE_SERVER_SECRET"}]}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	_, clients, err := bootstrapConfidentialClientSpecs(Config{BootstrapConfidentialClientsFile: path}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(clients) != 1 || clients[0].Secret != "" || clients[0].ProvisioningSecret == "" || clientRole(clients[0]) != clientRoleResource {
		t.Fatalf("resource server = %#v", clients)
	}
}

func TestBootstrapRejectsIntrospectionResourcesOnInteractiveClient(t *testing.T) {
	t.Setenv("TEST_INTERACTIVE_SECRET", "test-interactive-secret-123456789")
	path := filepath.Join(t.TempDir(), "invalid-interactive.json")
	payload := `{"clients":[{"client_id":"mixed-client","redirect_uris":["https://app.example.com/callback"],"allowed_scopes":["openid"],"introspection_resources":["https://api.example.com/orders"],"client_secret_env":"TEST_INTERACTIVE_SECRET"}]}`
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	_, _, err := bootstrapConfidentialClientSpecs(Config{BootstrapConfidentialClientsFile: path, AutoRegistrationEnabled: true}, time.Now())
	if err == nil || !strings.Contains(err.Error(), "only valid for resource_server") {
		t.Fatalf("bootstrap error = %v", err)
	}
}

func TestBootstrapResourceServerPreservesAdminExtensionsAndRetiresOldBaseline(t *testing.T) {
	config := testConfig(t, Config{Issuer: "http://bootstrap-resource.test"})
	store, err := NewStore(config)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	now := time.Now()
	clientID := "bootstrap-resource-" + randomDigits(8)
	baselineOne := "https://api.example.test/api/baseline-one"
	baselineTwo := "https://api.example.test/api/baseline-two"
	adminExtension := "https://api.example.test/api/admin-extension"
	desired := Client{
		ID:                       clientID,
		Name:                     "Bootstrap Resource Server",
		IntrospectionResources:   []string{baselineOne},
		TokenEndpointAuthMethods: []string{clientAuthMethodBasic},
		CreatedAt:                now,
		UpdatedAt:                now,
	}
	if action, err := store.EnsureBootstrapClient(desired, now); err != nil || action != "created" {
		t.Fatalf("initial ensure action=%q err=%v", action, err)
	}
	if _, err := store.UpdateClient(clientID, func(client Client) (Client, error) {
		client.IntrospectionResources = append(client.IntrospectionResources, adminExtension)
		client.UpdatedAt = now.Add(time.Minute)
		return client, nil
	}); err != nil {
		t.Fatal(err)
	}

	desired.IntrospectionResources = []string{baselineTwo}
	desired.UpdatedAt = now.Add(2 * time.Minute)
	if action, err := store.EnsureBootstrapClient(desired, now.Add(2*time.Minute)); err != nil || action != "updated" {
		t.Fatalf("second ensure action=%q err=%v", action, err)
	}
	updated, ok := store.Client(clientID)
	if !ok {
		t.Fatal("resource server not found after bootstrap reconciliation")
	}
	if got, want := updated.IntrospectionResources, []string{baselineTwo, adminExtension}; !slices.Equal(got, want) {
		t.Fatalf("introspection resources = %v, want %v", got, want)
	}

	if action, err := store.EnsureBootstrapClient(desired, now.Add(3*time.Minute)); err != nil || action != "unchanged" {
		t.Fatalf("third ensure action=%q err=%v", action, err)
	}
}

func TestBootstrapCreatesConfiguredAdmin(t *testing.T) {
	identifier := "bootstrap-" + randomDigits(8) + "@example.com"
	config := testConfig(t, Config{
		Issuer:                   "http://bootstrap.test",
		AccountFrontendURL:       "https://account.bootstrap.test",
		AccountFrontendClientID:  "bootstrap-client-" + randomDigits(8),
		ProjectName:              "Bootstrap QA",
		BootstrapAdminIdentifier: identifier,
		BootstrapAdminName:       "Bootstrap Admin",
	})

	results, err := Bootstrap(config)
	if err != nil {
		t.Fatalf("Bootstrap() error = %v", err)
	}
	if len(results) != 2 {
		t.Fatalf("bootstrap result count = %d, want 2", len(results))
	}

	store, err := NewStore(config)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	defer store.Close()
	admin, found, err := store.UserByIdentifier(identifier)
	if err != nil || !found {
		t.Fatalf("bootstrap admin lookup = found %t err %v", found, err)
	}
	if !admin.IsAdmin || admin.Disabled || admin.EmailVerified {
		t.Fatalf("bootstrap admin = %#v, want enabled admin with unverified pre-registered contact", admin)
	}
	var bootstrapMode string
	var contactVerified bool
	if err := store.db.QueryRow(`SELECT metadata->>'mode', (metadata->>'contact_verified_at_bootstrap')::boolean
		FROM bootstrap_markers WHERE name='initial_admin'`).Scan(&bootstrapMode, &contactVerified); err != nil {
		t.Fatal(err)
	}
	if bootstrapMode != "created" || contactVerified {
		t.Fatalf("initial admin bootstrap provenance = mode %q verified %t", bootstrapMode, contactVerified)
	}
	var auditedVerified bool
	if err := store.db.QueryRow(`SELECT (after->>'contact_verified_at_bootstrap')::boolean FROM admin_audit_logs
		WHERE action='system.bootstrap.initial_admin' AND resource_id=$1`, admin.ID).Scan(&auditedVerified); err != nil {
		t.Fatal(err)
	}
	if auditedVerified {
		t.Fatal("initial admin audit must prove the pre-registered contact was unverified")
	}
	if _, err := Bootstrap(config); err != nil {
		t.Fatalf("second Bootstrap() error = %v", err)
	}
	createBackupAdmin(t, store)
	disabled, err := store.UpdateUser(admin.ID, func(user User) (User, error) {
		user.Disabled = true
		return user, nil
	})
	if err != nil || !disabled.Disabled {
		t.Fatalf("disable bootstrap admin = %#v err=%v", disabled, err)
	}
	if _, err := Bootstrap(config); err != nil {
		t.Fatalf("Bootstrap() after disable error = %v", err)
	}
	after, found, err := store.UserByIdentifier(identifier)
	if err != nil || !found || !after.Disabled {
		t.Fatalf("bootstrap resurrected disabled administrator: %#v found=%t err=%v", after, found, err)
	}
}

func TestBootstrapRefusesImplicitPromotionOfExistingUser(t *testing.T) {
	identifier := "bootstrap-user-" + randomDigits(8) + "@example.com"
	config := testConfig(t, Config{Issuer: "http://bootstrap.test", AccountFrontendURL: "https://account.bootstrap.test", AccountFrontendClientID: "bootstrap-client-" + randomDigits(8), BootstrapAdminIdentifier: identifier})
	db, err := sql.Open("postgres", config.DatabaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	schema := "bootstrap_promotion_" + randomDigits(12)
	if _, err := db.Exec(`CREATE SCHEMA "` + schema + `"`); err != nil {
		t.Fatal(err)
	}
	defer db.Exec(`DROP SCHEMA "` + schema + `" CASCADE`)
	config.DatabaseURL, err = databaseURLWithSearchPath(config.DatabaseURL, schema)
	if err != nil {
		t.Fatal(err)
	}
	store, err := NewStore(config)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateUser(User{Name: "Existing User", Email: identifier, CreatedAt: time.Now()}); err != nil {
		store.Close()
		t.Fatal(err)
	}
	store.Close()
	if _, err := Bootstrap(config); err == nil || !strings.Contains(err.Error(), "refusing implicit privilege escalation") {
		t.Fatalf("Bootstrap() error = %v", err)
	}
}
