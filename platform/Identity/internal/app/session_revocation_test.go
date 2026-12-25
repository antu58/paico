package app

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

const (
	revokePath    = "/internal/sessions/revoke"
	grantResource = "https://api.example.test/orders"
	revokeScope   = "identity.sessions.revoke:" + testClientID + ":" + grantResource
)

func registerMachineClient(t *testing.T, a *App, client Client) string {
	t.Helper()
	client.Name = client.ID
	client.TokenEndpointAuthMethods = []string{clientAuthMethodBasic}
	client.CreatedAt, client.UpdatedAt = time.Now(), time.Now()
	credential, plain, err := newOAuthClientCredential(client.ID, "test", "", nil, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := a.store.CreateClientWithCredential(client, credential); err != nil {
		t.Fatal(err)
	}
	return plain
}

func sessionFixture(t *testing.T) (*App, string, User, func(string, string) string) {
	t.Helper()
	isolateTestDatabase(t)
	client := testClient(testClientID, testClientSecret)
	client.AllowedResources = []string{grantResource}
	a, server, _ := newTestServer(t, Config{Issuer: "https://identity.test"}, client)
	// Deliberately distinct: passing a local user ID instead of sub must fail.
	user, err := a.store.CreateUser(User{Subject: "external-subject"})
	if err != nil {
		t.Fatal(err)
	}
	workload := WorkloadIdentity{ID: "service", Subject: "workload:service", Name: "service", CreatedAt: time.Now(), UpdatedAt: time.Now()}
	if err := a.store.CreateWorkload(workload); err != nil {
		t.Fatal(err)
	}
	service := Client{ID: "session-service", WorkloadID: workload.ID, GrantTypes: []string{grantClientCredentials},
		AllowedResources: []string{a.config.Issuer + "/internal/sessions", grantResource}, AllowedScopes: []string{revokeScope, "orders.read"}}
	plain := registerMachineClient(t, a, service)
	return a, server.URL, user, func(resource, scope string) string {
		return exchangeClientCredentials(t, server.URL, service.ID, plain, resource, scope, 200)
	}
}

func requestRevocation(a *App, token, subject, client, resource, family string) *httptest.ResponseRecorder {
	body := mustJSON(map[string]string{"subject": subject, "client_id": client, "resource": resource, "family_id": family})
	r := httptest.NewRequest(http.MethodPost, revokePath, bytes.NewReader(body))
	r.Header.Set("Content-Type", "application/json")
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	w := httptest.NewRecorder()
	a.InternalRoutes().ServeHTTP(w, r)
	return w
}

func TestTrustedSessionRevocation(t *testing.T) {
	a, baseURL, user, issue := sessionFixture(t)
	first := policyGrantForAudience(t, a, testClientID, SSOSession{UserID: user.ID}, grantResource)
	other := policyGrantForAudience(t, a, testClientID, SSOSession{UserID: user.ID}, grantResource)
	state := policyAccess(t, a, first)
	family := state.SessionFamilyID
	rs := Client{ID: "orders-rs", IntrospectionResources: []string{grantResource}}
	plain := registerMachineClient(t, a, rs)
	info := introspectTestToken(t, baseURL, rs.ID, plain, first.AccessToken)
	if info["active"] != true || info["credential_type"] != "interactive" || family == "" || info["sid"] != family || info["browser_session_id"] != state.BrowserSessionID {
		t.Error("authorization code introspection must identify interactive family and browser session")
	}
	audience := a.config.Issuer + "/internal/sessions"
	service := issue(audience, revokeScope)
	stranger, err := a.store.CreateUser(newUser(time.Now()))
	if err != nil {
		t.Fatal(err)
	}
	public := httptest.NewRecorder()
	a.Routes().ServeHTTP(public, httptest.NewRequest(http.MethodPost, revokePath, nil))
	if public.Code != 404 && public.Code != 405 {
		t.Fatal("private endpoint mounted on public issuer")
	}
	for _, tc := range []struct {
		name, token, subject, client, resource, family string
		want                                           int
	}{
		{"anonymous", "", user.Subject, testClientID, grantResource, family, 403},
		{"user", first.AccessToken, user.Subject, testClientID, grantResource, family, 403},
		{"wrong audience", issue(grantResource, revokeScope), user.Subject, testClientID, grantResource, family, 403},
		{"wrong scope", issue(audience, "orders.read"), user.Subject, testClientID, grantResource, family, 403},
		{"wrong client", service, user.Subject, "another", grantResource, family, 403},
		{"wrong resource", service, user.Subject, testClientID, grantResource + "/other", family, 403},
		{"wrong subject", service, stranger.Subject, testClientID, grantResource, family, 404},
		{"internal id", service, user.ID, testClientID, grantResource, family, 404},
		{"unknown family", service, user.Subject, testClientID, grantResource, "missing", 404},
		{"missing family", service, user.Subject, testClientID, grantResource, "", 400},
	} {
		w := requestRevocation(a, tc.token, tc.subject, tc.client, tc.resource, tc.family)
		if w.Code != tc.want {
			t.Errorf("%s: status %d, want %d", tc.name, w.Code, tc.want)
		}
	}
	// Supplying an authorized tuple cannot retarget a different original grant.
	secondClient := testClient("another", testClientSecret)
	secondClient.AllowedResources = []string{grantResource}
	registerTestClient(t, a, secondClient)
	for _, different := range []policyTokenPayload{
		policyGrant(t, a, testClientID, SSOSession{UserID: user.ID}),
		policyGrantForAudience(t, a, secondClient.ID, SSOSession{UserID: user.ID}, grantResource),
	} {
		if w := requestRevocation(a, service, user.Subject, testClientID, grantResource, policyAccess(t, a, different).SessionFamilyID); w.Code != 404 {
			t.Errorf("wrong grant accepted: %d", w.Code)
		}
		policyAccess(t, a, different)
	}
	rotated := policyRefresh(a, testClientID, first.RefreshToken)
	var next policyTokenPayload
	if rotated.Code != 200 || json.Unmarshal(rotated.Body.Bytes(), &next) != nil {
		t.Fatal("denied request affected refresh")
	}
	for range 2 {
		w := requestRevocation(a, service, user.Subject, testClientID, grantResource, family)
		var result map[string]string
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &result) != nil || result["status"] != "revoked" {
			t.Fatalf("revoke: %d", w.Code)
		}
		for _, p := range []policyTokenPayload{first, next} {
			if info := introspectTestToken(t, baseURL, rs.ID, plain, p.AccessToken); info["active"] != false {
				t.Fatal("access token still active")
			}
		}
		policyAccess(t, a, other)
	}
	if policyRefresh(a, testClientID, next.RefreshToken).Code != 400 || policyRefresh(a, testClientID, other.RefreshToken).Code != 200 {
		t.Fatal("incorrect refresh boundary")
	}
}

func TestConcurrentTrustedSessionRevocation(t *testing.T) {
	a, _, user, issue := sessionFixture(t)
	service := issue(a.config.Issuer+"/internal/sessions", revokeScope)
	first := policyGrantForAudience(t, a, testClientID, SSOSession{UserID: user.ID}, grantResource)
	family := policyAccess(t, a, first).SessionFamilyID
	// Queue rotation first, then revoke behind it, so a single UPDATE using
	// a pre-rotation snapshot would miss the newly inserted successor.
	gate, err := a.store.db.Begin()
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Rollback()
	var pid int
	if err := gate.QueryRow(`SELECT pg_backend_pid() FROM refresh_tokens WHERE family_id=$1 FOR UPDATE`, family).Scan(&pid); err != nil {
		t.Fatal(err)
	}
	waitBlocked := func(blocker int) int {
		t.Helper()
		for deadline := time.Now().Add(5 * time.Second); time.Now().Before(deadline); {
			var waiting int
			if err := a.store.db.QueryRow(`SELECT COALESCE(max(pid),0) FROM pg_stat_activity WHERE $1=ANY(pg_blocking_pids(pid))`, blocker).Scan(&waiting); err != nil {
				t.Fatal(err)
			}
			if waiting != 0 {
				return waiting
			}
			time.Sleep(5 * time.Millisecond)
		}
		t.Fatal("operation did not queue behind transaction")
		return 0
	}
	refresh, revoke := make(chan *httptest.ResponseRecorder, 1), make(chan *httptest.ResponseRecorder, 1)
	go func() { refresh <- policyRefresh(a, testClientID, first.RefreshToken) }()
	rotating := waitBlocked(pid)
	go func() { revoke <- requestRevocation(a, service, user.Subject, testClientID, grantResource, family) }()
	waitBlocked(rotating)
	if err := gate.Rollback(); err != nil {
		t.Fatal(err)
	}
	r, w := <-refresh, <-revoke
	var next policyTokenPayload
	if r.Code != 200 || w.Code != 200 || json.Unmarshal(r.Body.Bytes(), &next) != nil || next.RefreshToken == "" || next.AccessToken == "" {
		t.Fatalf("refresh=%d revoke=%d", r.Code, w.Code)
	}
	for _, p := range []policyTokenPayload{first, next} {
		if _, err := a.store.AccessToken(p.AccessToken, time.Now()); err == nil {
			t.Fatal("access token survived concurrent revocation")
		}
	}
	// Try the successor before replaying the old token (which itself revokes the family).
	if policyRefresh(a, testClientID, next.RefreshToken).Code != 400 || policyRefresh(a, testClientID, first.RefreshToken).Code != 400 {
		t.Fatal("refresh family revived")
	}
}
