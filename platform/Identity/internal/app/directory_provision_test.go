package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestDirectoryProvisionTokenBoundary(t *testing.T) {
	issuer := "https://identity.test"
	valid := AccessToken{PrincipalType: "workload", Audience: issuer + "/api/directory", Scope: []string{"identity.directory.provision"}}
	if !directoryProvisionAllowed(valid, issuer) {
		t.Fatal("provisioning workload rejected")
	}
	for _, token := range []AccessToken{
		{PrincipalType: "user", Audience: valid.Audience, Scope: valid.Scope},
		{PrincipalType: "workload", Audience: issuer + "/api", Scope: valid.Scope},
		{PrincipalType: "workload", Audience: valid.Audience, Scope: []string{"identity.directory.read"}},
		{PrincipalType: "workload", Audience: valid.Audience, Scope: []string{"admin:write"}},
	} {
		if directoryProvisionAllowed(token, issuer) {
			t.Fatal("credential boundary bypassed")
		}
	}
}

func TestDirectoryProvisionOrdinaryAccountAndIdempotency(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "https://identity.test"})
	actor, adminToken := directInteractiveUserAccessToken(t, identity, true)
	body := userJSON(t, http.MethodPost, server.URL+"/admin/workloads", adminToken, map[string]any{"name": "personnel-test"}, 201)
	var workload workloadResponse
	if err := json.Unmarshal(body, &workload); err != nil {
		t.Fatal(err)
	}
	body = userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{"client_id": "personnel-" + randomDigits(8), "name": "Personnel", "client_role": "workload", "workload_id": workload.ID, "allowed_scopes": []string{"identity.directory.provision", "identity.directory.read"}, "grant_types": []string{grantClientCredentials}, "allowed_resources": []string{identity.config.Issuer + "/api/directory"}, "token_endpoint_auth_methods": []string{clientAuthMethodBasic}}, 201)
	var client clientResponse
	if err := json.Unmarshal(body, &client); err != nil {
		t.Fatal(err)
	}
	token := exchangeClientCredentials(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, identity.config.Issuer+"/api/directory", "identity.directory.provision", 200)
	readToken := exchangeClientCredentials(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, identity.config.Issuer+"/api/directory", "identity.directory.read", 200)
	input := map[string]any{"name": "业务成员", "identifier": "personnel-" + randomDigits(10) + "@example.test", "actor_issuer": identity.config.Issuer, "actor_sub": actor.Subject, "request_id": "request-1", "organization_id": "org-a"}
	userJSON(t, http.MethodPost, server.URL+"/api/directory/users", readToken, input, 403)
	userJSON(t, http.MethodPost, server.URL+"/api/directory/users", adminToken, input, 403)
	for _, field := range []string{"is_admin", "email_verified", "disabled"} {
		input[field] = true
		userJSON(t, http.MethodPost, server.URL+"/api/directory/users", token, input, 400)
		delete(input, field)
	}
	body = userJSON(t, http.MethodPost, server.URL+"/api/directory/users", token, input, 201)
	var first struct {
		User    directoryUser `json:"user"`
		Created bool          `json:"created"`
	}
	if err := json.Unmarshal(body, &first); err != nil {
		t.Fatal(err)
	}
	user, found := identity.store.User(first.User.Sub)
	if !found || !first.Created || user.IsAdmin || user.EmailVerified || user.PhoneVerified || user.Disabled {
		t.Fatalf("unsafe provisioned account: %+v", user)
	}
	input["name"] = "不应修改原账号"
	body = userJSON(t, http.MethodPost, server.URL+"/api/directory/users", token, input, 200)
	var again struct {
		User    directoryUser `json:"user"`
		Created bool          `json:"created"`
	}
	if err := json.Unmarshal(body, &again); err != nil {
		t.Fatal(err)
	}
	if again.Created || again.User.Sub != first.User.Sub || again.User.Name != "业务成员" {
		t.Fatalf("retry changed identity: %s", body)
	}
	var audits int
	if err := identity.store.db.QueryRow(`SELECT count(*) FROM admin_audit_logs WHERE action='user.provision' AND resource_id=$1 AND after->>'actor_sub'=$2 AND after->>'organization_id'='org-a'`, user.ID, actor.Subject).Scan(&audits); err != nil || audits != 2 {
		t.Fatalf("audit count=%d err=%v", audits, err)
	}
	_, err := identity.store.UpdateUser(user.ID, func(u User) (User, error) { u.Disabled = true; return u, nil })
	if err != nil {
		t.Fatal(err)
	}
	userJSON(t, http.MethodPost, server.URL+"/api/directory/users", token, input, 409)
	// Audit failure rolls back a newly created account, including its identifier.
	marker := "audit-failure-" + randomDigits(8)
	_, err = identity.store.db.Exec(`ALTER TABLE admin_audit_logs ADD CONSTRAINT provision_audit_test CHECK (after->>'request_id' <> '` + marker + `')`)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		identity.store.db.Exec(`ALTER TABLE admin_audit_logs DROP CONSTRAINT IF EXISTS provision_audit_test`)
	})
	candidate := newUser(time.Now())
	candidate.Name = "事务回滚"
	candidate.Email = "rollback-" + randomDigits(10) + "@example.test"
	_, _, err = identity.store.provisionDirectoryUser(context.Background(), candidate, directoryProvisionRequest{ActorIssuer: identity.config.Issuer, ActorSub: actor.Subject, RequestID: marker}, client.ClientID, "", "")
	if err == nil {
		t.Fatal("audit failure accepted")
	}
	if _, found, _ := identity.store.UserByIdentifier(candidate.Email); found {
		t.Fatal("account survived failed audit")
	}
	if strings.Contains(string(body), "email_verified") {
		t.Fatal("provision result exceeded directory contract")
	}
}
