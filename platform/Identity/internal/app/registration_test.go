package app

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"
)

type inviteFixture struct {
	*App
	base, admin string
	smtp        *testSMTPServer
}

func newInviteFixture(t *testing.T) inviteFixture {
	t.Helper()
	a, server, smtp := newPrivateTestServer(t, Config{Issuer: "http://identity.test", LoginFrontendURL: "https://login.test/"})
	t.Cleanup(func() {
		if _, err := a.store.db.Exec("TRUNCATE registration_policy, invite_codes, invite_code_uses, pending_invite_tickets"); err != nil {
			t.Error(err)
		}
	})
	return inviteFixture{a, server.URL, directAdminAccessToken(t, a), smtp}
}

func inviteJSON[T any](t *testing.T, body []byte) T {
	t.Helper()
	var data T
	if err := json.Unmarshal(body, &data); err != nil {
		t.Fatal(err)
	}
	return data
}

type inviteResult struct {
	ID        string `json:"id"`
	Code      string `json:"code"`
	Creator   string `json:"creator_user_id"`
	Used      int    `json:"used_count"`
	Remaining int    `json:"remaining_uses"`
	Effective int    `json:"effective_max_uses"`
	Active    bool   `json:"active"`
	Status    string `json:"status"`
}

type myInviteResult struct {
	Enabled bool          `json:"enabled"`
	Quota   int           `json:"user_invite_quota"`
	Used    int           `json:"used_count"`
	Left    int           `json:"remaining_uses"`
	Invite  *inviteResult `json:"invite_code"`
	Uses    []struct {
		User string    `json:"invited_user_id"`
		Time time.Time `json:"used_at"`
	} `json:"uses"`
}

func (f inviteFixture) policy(t *testing.T, mode string, quota int) {
	t.Helper()
	body := userJSON(t, "PUT", f.base+"/admin/registration-policy", f.admin, map[string]any{"registration_mode": mode, "user_invite_quota": quota}, 200)
	got := inviteJSON[map[string]any](t, body)
	if got["registration_mode"] != mode || got["user_invite_quota"] != float64(quota) || got["updated_by"] == nil || got["updated_at"] == nil {
		t.Fatalf("unexpected saved policy %v", got)
	}
}

func (f inviteFixture) adminCode(t *testing.T, uses int) inviteResult {
	t.Helper()
	data := adminJSON(t, f.base+"/admin/invite-codes", f.admin, map[string]any{"max_uses": uses, "note": "launch", "expires_at": time.Now().Add(time.Hour)})
	got := inviteJSON[inviteResult](t, data)
	if !regexp.MustCompile(`^[A-HJKM-NP-Z2-9]{8,10}$`).MatchString(got.Code) || got.ID == "" || got.Creator == "" || got.Used != 0 || got.Effective != uses {
		t.Fatal("invalid admin invitation")
	}
	return got
}

func (f inviteFixture) mine(t *testing.T, method, token string) myInviteResult {
	t.Helper()
	return inviteJSON[myInviteResult](t, userJSON(t, method, f.base+"/api/me/invite-code", token, nil, 200))
}

func (f inviteFixture) pending(t *testing.T, identifier string) string {
	t.Helper()
	challenge := beginLoginAndGetChallenge(t, f.base, testClientID, testClientRedirectURI, "openid email account:read account:write")
	otp := requestVerificationCode(t, f.base, f.smtp, identifier, challenge)
	body := userJSON(t, "POST", f.base+"/login", "", map[string]string{"identifier": identifier, "login_challenge": challenge, "verification_code": otp}, 202)
	got := inviteJSON[map[string]any](t, body)
	ticket, _ := got["pending_invite_ticket"].(string)
	if got["status"] != "invite_required" || got["expires_in"] != float64(600) || len(ticket) < 40 || got["response_parameters"] != nil {
		t.Fatal("expected a 10-minute ticket without an authorization code")
	}
	if _, err := f.store.LoginRequest(challenge, time.Now()); err == nil {
		t.Fatal("pending login challenge still reusable")
	}
	if _, found, err := f.store.UserByIdentifier(identifier); err != nil || found {
		t.Fatal("account created before activation")
	}
	return ticket
}

func inviteActivation(ticket, code string) map[string]string {
	return map[string]string{"pending_invite_ticket": ticket, "invite_code": code}
}

func (f inviteFixture) activate(t *testing.T, ticket, code string) string {
	t.Helper()
	got := inviteJSON[struct {
		Redirect   string            `json:"redirect_uri"`
		Mode       string            `json:"response_mode"`
		Parameters map[string]string `json:"response_parameters"`
	}](t, userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, code), 200))
	if got.Redirect != testClientRedirectURI || got.Mode != "query" || got.Parameters["state"] != "state-123" || got.Parameters["code"] == "" {
		t.Fatal("activation did not resume the original authorization")
	}
	return exchangeAuthorizationCode(t, f.base, got.Parameters["code"], testClientRedirectURI, testClientID, testClientSecret).AccessToken
}

func (f inviteFixture) assertCount(t *testing.T, id string, want int) {
	t.Helper()
	var used, details, audits int
	if err := f.store.db.QueryRow(`SELECT used_count, (SELECT COUNT(*) FROM invite_code_uses WHERE invite_code_id=$1),
		(SELECT COUNT(*) FROM admin_audit_logs WHERE resource_id=$1 AND action='invite_code.use') FROM invite_codes WHERE id=$1`, id).Scan(&used, &details, &audits); err != nil {
		t.Fatal(err)
	}
	if used != want || details != want || audits != want {
		t.Fatalf("used/details/audits = %d/%d/%d, want %d", used, details, audits, want)
	}
}

func TestRegistrationPolicyFallbackPersistenceAndAuthorization(t *testing.T) {
	f := newInviteFixture(t)
	options := url.Values{"client_id": {testClientID}, "redirect_uri": {testClientRedirectURI}, "scope": {"openid"}}
	check := func(app *App, mode string) {
		t.Helper()
		handler := app.Routes()
		for _, path := range []string{"/api/capabilities", "/oauth2/login-options?" + options.Encode()} {
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
			got := inviteJSON[map[string]any](t, w.Body.Bytes())
			if w.Code != 200 || w.Header().Get("Cache-Control") != "no-store" || got["registration_mode"] != mode || got["auto_registration_enabled"] != (mode == "open") {
				t.Fatalf("%s: expected uncached policy %s, got %v", path, mode, got)
			}
			if path == "/api/capabilities" && got["identity_provider_management_enabled"] != true {
				t.Fatalf("provider management unavailable under %s", mode)
			}
		}
	}
	check(f.App, "admin_only")
	f.config.AutoRegistrationEnabled = true
	check(f.App, "open")
	for _, path := range []string{"/admin/registration-policy", "/admin/invite-codes", "/admin/invite-codes/missing/uses", "/api/me/invite-code"} {
		userJSON(t, "GET", f.base+path, "", nil, 401)
	}
	for _, payload := range []map[string]any{{"registration_mode": "other", "user_invite_quota": 0}, {"registration_mode": "invite_only", "user_invite_quota": -1}, {"registration_mode": "open"}, {"registration_mode": "open", "user_invite_quota": nil}} {
		userJSON(t, "PUT", f.base+"/admin/registration-policy", f.admin, payload, 400)
	}
	for _, mode := range []string{"admin_only", "open", "invite_only"} {
		f.policy(t, mode, 3)
		check(f.App, mode)
		userJSON(t, "GET", f.base+"/admin/identity-providers", f.admin, nil, 200)
	}
	restarted, err := New(f.config)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	check(restarted, "invite_only")
	policy := inviteJSON[map[string]any](t, userJSON(t, "GET", f.base+"/admin/registration-policy", f.admin, nil, 200))
	if policy["registration_mode"] != "invite_only" || policy["user_invite_quota"] != float64(3) {
		t.Fatalf("stored policy %v", policy)
	}
	var changes int
	if err := f.store.db.QueryRow("SELECT count(*) FROM admin_audit_logs WHERE action='registration_policy.update' AND actor_user_id=$1", policy["updated_by"]).Scan(&changes); err != nil || changes != 3 {
		t.Errorf("policy audits = %d, %v", changes, err)
	}
}

func TestInviteActivationAtomicityPrivacyAndExistingUsers(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 0)
	invite := f.adminCode(t, 2)
	email := "activate-" + randomDigits(10) + "@example.com"
	ticket := f.pending(t, email)
	var outboxBefore int
	if err := f.store.db.QueryRow("SELECT count(*) FROM user_lifecycle_outbox").Scan(&outboxBefore); err != nil {
		t.Fatal(err)
	}
	wrong := invite.Code + "Z"
	body := userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, wrong), 400)
	if !bytes.Contains(body, []byte("invalid_invite_code")) || bytes.Contains(body, []byte(invite.Code)) || bytes.Contains(body, []byte(ticket)) {
		t.Fatal("wrong-code error missing or leaked secrets")
	}
	f.assertCount(t, invite.ID, 0)
	if _, exists, err := f.store.UserByIdentifier(email); err != nil || exists {
		t.Fatal("wrong code created account")
	}
	altered := inviteActivation(ticket, invite.Code)
	altered["redirect_uri"] = "https://untrusted.test/"
	userJSON(t, "POST", f.base+"/login/activate", "", altered, 400)
	token := f.activate(t, ticket, " \n"+strings.ToLower(invite.Code[:3])+" \t"+strings.ToLower(invite.Code[3:])+" ")
	got := inviteJSON[userResponse](t, userJSON(t, "GET", f.base+"/api/me", token, nil, 200))
	if got.Email != email || !got.EmailVerified || got.IsAdmin {
		t.Fatal("activation must create a verified ordinary user")
	}
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, invite.Code), 400)
	f.assertCount(t, invite.ID, 1)
	var outboxAfter int
	if err := f.store.db.QueryRow("SELECT count(*) FROM user_lifecycle_outbox").Scan(&outboxAfter); err != nil || outboxAfter != outboxBefore+1 {
		t.Fatal("registration must emit exactly one lifecycle event")
	}
	for _, mode := range []string{"invite_only", "admin_only", "open"} {
		f.policy(t, mode, 0)
		challenge := beginLoginAndGetChallenge(t, f.base, testClientID, testClientRedirectURI, "openid email")
		otp := requestVerificationCode(t, f.base, f.smtp, email, challenge)
		body := userJSON(t, "POST", f.base+"/login", "", map[string]string{"identifier": email, "login_challenge": challenge, "verification_code": otp, "invite_code": invite.Code}, 200)
		if !bytes.Contains(body, []byte("response_parameters")) {
			t.Fatal("existing account did not log in")
		}
		f.assertCount(t, invite.ID, 1)
	}
	userJSON(t, "GET", f.base+"/admin/invite-codes", token, nil, 401)
	userJSON(t, "POST", f.base+"/admin/invite-codes/"+invite.ID+"/revoke", token, nil, 401)
	logs := userJSON(t, "GET", f.base+"/admin/audit-logs", f.admin, nil, 200)
	if bytes.Contains(logs, []byte(invite.Code)) || bytes.Contains(logs, []byte(ticket)) || !bytes.Contains(logs, []byte("invite_code.create")) {
		t.Fatal("invite audit missing or leaked secrets")
	}
}

func TestInviteQuotaDynamicLimitsAndPermanentRevocation(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 0)
	admin := f.adminCode(t, 4)
	parent := f.activate(t, f.pending(t, "parent-"+randomDigits(9)+"@example.com"), admin.Code)
	if f.mine(t, "GET", parent).Enabled {
		t.Fatal("zero quota enabled")
	}
	userJSON(t, "POST", f.base+"/api/me/invite-code", parent, nil, 403)
	f.policy(t, "invite_only", 3)
	if got := f.mine(t, "GET", parent); !got.Enabled || got.Invite != nil || got.Quota != 3 || got.Left != 3 || got.Used != 0 {
		t.Fatal("unexpected unissued state")
	}
	code := f.mine(t, "POST", parent).Invite
	if code == nil || code.Code == "" || code.Remaining != 3 || !code.Active || f.mine(t, "POST", parent).Invite.ID != code.ID {
		t.Fatal("not exactly one personal code")
	}
	child := f.activate(t, f.pending(t, "child-"+randomDigits(9)+"@example.com"), code.Code)
	childInvite := f.mine(t, "POST", child).Invite
	if childInvite == nil || childInvite.ID == code.ID || childInvite.Remaining != 3 {
		t.Fatal("invited account cannot invite independently")
	}
	own := f.mine(t, "GET", parent)
	if len(own.Uses) != 1 || own.Uses[0].User != childInvite.Creator || own.Uses[0].Time.IsZero() || own.Used != 1 || own.Left != 2 || own.Invite.Used != 1 || own.Invite.Remaining != 2 {
		t.Fatal("missing personal progress")
	}
	f.policy(t, "invite_only", 1)
	if got := f.mine(t, "GET", parent).Invite; got.Active || got.Effective != 1 || got.Remaining != 0 || got.Status != "exhausted" {
		t.Fatal("quota reduction not effective")
	}
	ticket := f.pending(t, "quota-"+randomDigits(9)+"@example.com")
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, code.Code), 400)
	f.policy(t, "invite_only", 0)
	if f.mine(t, "GET", child).Enabled {
		t.Fatal("zero quota must disable all personal invitations")
	}
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, childInvite.Code), 400)
	f.activate(t, ticket, admin.Code)
	f.assertCount(t, admin.ID, 2)
	f.policy(t, "invite_only", 4)
	if got := f.mine(t, "GET", parent).Invite; !got.Active || got.Remaining != 3 || got.Code != code.Code {
		t.Fatal("quota increase did not preserve usage")
	}
	userJSON(t, "POST", f.base+"/admin/invite-codes/"+code.ID+"/revoke", f.admin, nil, 200)
	f.policy(t, "invite_only", 10)
	if got := f.mine(t, "GET", parent).Invite; got.Active || got.Status != "revoked" || got.Remaining != 0 {
		t.Fatal("revived a revoked personal code")
	}
	userJSON(t, "POST", f.base+"/api/me/invite-code", parent, nil, 403)
	ticket = f.pending(t, "revoked-"+randomDigits(9)+"@example.com")
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, code.Code), 400)
	f.assertCount(t, code.ID, 1)
	for _, mode := range []string{"open", "admin_only"} {
		f.policy(t, mode, 10)
		if f.mine(t, "GET", child).Enabled {
			t.Fatal("invitations enabled outside invite_only")
		}
		userJSON(t, "POST", f.base+"/api/me/invite-code", child, nil, 403)
		userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, childInvite.Code), 409)
	}
	f.assertCount(t, childInvite.ID, 0)
}

func TestInviteAdminValidationFiltersDetailsAndExpiry(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 1)
	for _, input := range []map[string]any{{"max_uses": 0}, {"max_uses": -1}, {"max_uses": 1, "expires_at": time.Now().Add(-time.Minute)}, {"max_uses": 2, "creator_type": "user"}} {
		userJSON(t, "POST", f.base+"/admin/invite-codes", f.admin, input, 400)
	}
	admin := f.adminCode(t, 1)
	expired := f.adminCode(t, 2)
	if _, err := f.store.db.Exec("UPDATE invite_codes SET expires_at=now() - interval '1 second' WHERE id=$1", expired.ID); err != nil {
		t.Fatal(err)
	}
	ticket := f.pending(t, "list-"+randomDigits(9)+"@example.com")
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, expired.Code), 400)
	child := f.activate(t, ticket, admin.Code)
	my := f.mine(t, "POST", child).Invite
	type page struct {
		Total int            `json:"total"`
		Codes []inviteResult `json:"invite_codes"`
	}
	for filter, id := range map[string]string{"creator_type=user&status=active": my.ID, "creator_type=admin&status=expired": expired.ID, "status=exhausted": admin.ID} {
		got := inviteJSON[page](t, userJSON(t, "GET", f.base+"/admin/invite-codes?"+filter, f.admin, nil, 200))
		if got.Total != 1 || len(got.Codes) != 1 || got.Codes[0].ID != id {
			t.Fatalf("filter %s returned incorrect page", filter)
		}
		if id == my.ID && got.Codes[0].Code != "" {
			t.Fatal("another user's full code is visible to the administrator")
		}
	}
	got := inviteJSON[page](t, userJSON(t, "GET", f.base+"/admin/invite-codes?limit=1&offset=9", f.admin, nil, 200))
	if got.Total != 3 || len(got.Codes) != 0 {
		t.Fatal("out of range page lost total")
	}
	for _, filter := range []string{"status=wrong", "creator_type=wrong", "limit=-1", "offset=-1"} {
		userJSON(t, "GET", f.base+"/admin/invite-codes?"+filter, f.admin, nil, 400)
	}
	detail := userJSON(t, "GET", f.base+"/admin/invite-codes/"+admin.ID+"/uses", f.admin, nil, 200)
	for _, s := range []string{my.Creator, admin.ID, admin.Creator, "used_at"} {
		if !bytes.Contains(detail, []byte(s)) {
			t.Fatal("incomplete invite details")
		}
	}
	userJSON(t, "GET", f.base+"/admin/invite-codes/unknown/uses", f.admin, nil, 404)
	userJSON(t, "POST", f.base+"/admin/invite-codes/"+expired.ID+"/revoke", f.admin, nil, 200)
	logs := userJSON(t, "GET", f.base+"/admin/audit-logs", f.admin, nil, 200)
	if !bytes.Contains(logs, []byte("invite_code.revoke")) || bytes.Contains(logs, []byte(my.Code)) {
		t.Fatal("missing revoke audit or exposed code")
	}
}

func TestInviteTicketExpiryAndGuessLimit(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 1)
	admin := f.adminCode(t, 1)
	email := "expired-" + randomDigits(9) + "@example.com"
	ticket := f.pending(t, email)
	if _, err := f.store.db.Exec("UPDATE pending_invite_tickets SET expires_at=now()-interval '1 second' WHERE ticket_hash=$1", tokenHash(ticket)); err != nil {
		t.Fatal(err)
	}
	body := userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, admin.Code), 400)
	if !bytes.Contains(body, []byte("invalid_invite_ticket")) {
		t.Fatal("expired ticket accepted")
	}
	if _, exists, err := f.store.UserByIdentifier(email); err != nil || exists {
		t.Fatal("expired ticket created account")
	}
	ticket = f.pending(t, email)
	for range 5 {
		userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, "WRONG"), 400)
	}
	w := httptest.NewRecorder()
	req := httptest.NewRequest("POST", "/login/activate", bytes.NewReader(mustJSON(inviteActivation(ticket, admin.Code))))
	req.Header.Set("Content-Type", "application/json")
	f.Routes().ServeHTTP(w, req)
	if w.Code != 429 || w.Header().Get("Retry-After") == "" {
		t.Fatal("no ticket guess limit")
	}
	f.assertCount(t, admin.ID, 0)
	if err := f.store.ResetRateLimit("invite:ticket:" + tokenHash(ticket)); err != nil {
		t.Fatal(err)
	}
	f.activate(t, ticket, admin.Code)
	f.assertCount(t, admin.ID, 1)
}

func TestInviteGuessLimitAcrossTickets(t *testing.T) {
	f := newInviteFixture(t)
	handler := f.Routes()
	attempt := func(ip string, want int) {
		t.Helper()
		w := httptest.NewRecorder()
		req := httptest.NewRequest("POST", "/login/activate", bytes.NewReader(mustJSON(inviteActivation(randomToken(32), "WRONG"))))
		req.RemoteAddr = ip + ":4321"
		req.Header.Set("Content-Type", "application/json")
		handler.ServeHTTP(w, req)
		if w.Code != want || (want == 429 && w.Header().Get("Retry-After") == "") {
			t.Fatalf("activation status %d, want %d with retry delay on throttling", w.Code, want)
		}
	}
	for range 30 {
		attempt("192.0.2.71", 400)
	}
	attempt("192.0.2.71", 429)
	attempt("192.0.2.72", 400)
}

func TestInviteAdminWriteAuthorizationAndCodePrivacy(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 2)
	code := f.adminCode(t, 2)
	admin, token := directInteractiveUserAccessToken(t, f.App, true)
	access, err := f.store.AccessToken(token, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if err := f.store.redis.Del(context.Background(), f.store.redisKey("recent_authentication", admin.ID, access.SessionFamilyID)).Err(); err != nil {
		t.Fatal(err)
	}
	other := userJSON(t, "GET", f.base+"/admin/invite-codes", token, nil, 200)
	owner := userJSON(t, "GET", f.base+"/admin/invite-codes", f.admin, nil, 200)
	if bytes.Contains(other, []byte(code.Code)) || !bytes.Contains(other, []byte("code_hint")) || !bytes.Contains(owner, []byte(code.Code)) {
		t.Fatal("only the creator should be able to copy the full code")
	}
	userJSON(t, "PUT", f.base+"/admin/registration-policy", token, nil, 428)
	userJSON(t, "POST", f.base+"/admin/invite-codes", token, nil, 428)
	revoke := f.base + "/admin/invite-codes/" + code.ID + "/revoke"
	userJSON(t, "POST", revoke, token, nil, 428)
	for range 2 {
		userJSON(t, "POST", revoke, f.admin, nil, 200)
	}
	var revoked int
	if err := f.store.db.QueryRow("SELECT count(*) FROM admin_audit_logs WHERE action='invite_code.revoke' AND resource_id=$1", code.ID).Scan(&revoked); err != nil || revoked != 1 {
		t.Fatal("revoke must be idempotent")
	}
	ticket := f.pending(t, "revoked-admin-"+randomDigits(9)+"@example.com")
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, code.Code), 400)
	f.assertCount(t, code.ID, 0)
}

func TestInvitePersonalCodeConcurrentIssue(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 3)
	_, token := directInteractiveUserAccessToken(t, f.App, false)
	start := make(chan struct{})
	var wg sync.WaitGroup
	var replies [10]*httptest.ResponseRecorder
	handler := f.Routes()
	for i := range replies {
		wg.Go(func() {
			req := httptest.NewRequest("POST", "/api/me/invite-code", nil)
			req.Header.Set("Authorization", "Bearer "+token)
			replies[i] = httptest.NewRecorder()
			<-start
			handler.ServeHTTP(replies[i], req)
		})
	}
	close(start)
	wg.Wait()
	mine := f.mine(t, "GET", token)
	for _, reply := range replies {
		got := inviteJSON[myInviteResult](t, reply.Body.Bytes())
		if reply.Code != 200 || got.Invite == nil || mine.Invite == nil || got.Invite.Code != mine.Invite.Code || got.Invite.ID != mine.Invite.ID {
			t.Fatalf("concurrent requests received inconsistent codes, status %d", reply.Code)
		}
	}
	var count int
	if err := f.store.db.QueryRow("SELECT count(*) FROM admin_audit_logs WHERE resource_id=$1 AND action='invite_code.create'", mine.Invite.ID).Scan(&count); err != nil || count != 1 {
		t.Fatal("concurrent issuance must create a single audit entry")
	}
}

func TestInviteAtomicRollbackAfterDebit(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 0)
	code := f.adminCode(t, 1)
	email := "rollback-" + randomDigits(9) + "@example.com"
	ticket := f.pending(t, email)
	// Force the write immediately after the conditional debit to fail.
	if _, err := f.store.db.Exec("ALTER TABLE invite_code_uses ADD CONSTRAINT reject_use CHECK (false) NOT VALID"); err != nil {
		t.Fatal(err)
	}
	drop := "ALTER TABLE invite_code_uses DROP CONSTRAINT IF EXISTS reject_use"
	t.Cleanup(func() { f.store.db.Exec(drop) })
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, code.Code), 503)
	if _, found, err := f.store.UserByIdentifier(email); err != nil || found {
		t.Fatal("detail write failure left a new account")
	}
	f.assertCount(t, code.ID, 0)
	if _, err := f.store.db.Exec(drop); err != nil {
		t.Fatal(err)
	}
	f.activate(t, ticket, code.Code)
	f.assertCount(t, code.ID, 1)
}

func TestInviteRaceLastSlotAndTicketReplay(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 1)
	for _, tc := range []struct {
		name                           string
		requests, maxUses, wantSuccess int
	}{
		{"last_slot", 10, 1, 1},
		{"same_ticket", 10, 10, 1},
		{"same_account", 2, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			invite := f.adminCode(t, tc.maxUses)
			tickets := make([]string, tc.requests)
			prefix := "race-" + randomDigits(10)
			for i := range tickets {
				if tc.name == "same_ticket" && i > 0 {
					tickets[i] = tickets[0]
					continue
				}
				index := i
				if tc.name == "same_account" {
					index = 0
				}
				tickets[i] = f.pending(t, fmt.Sprintf("%s-%d@example.com", prefix, index))
			}
			start := make(chan struct{})
			var wg sync.WaitGroup
			results := make(chan int, len(tickets))
			handler := f.Routes()
			for _, ticket := range tickets {
				wg.Go(func() {
					w := httptest.NewRecorder()
					req := httptest.NewRequest("POST", "/login/activate", bytes.NewReader(mustJSON(inviteActivation(ticket, invite.Code))))
					req.Header.Set("Content-Type", "application/json")
					<-start
					handler.ServeHTTP(w, req)
					results <- w.Code
				})
			}
			close(start)
			wg.Wait()
			close(results)
			success := 0
			for status := range results {
				if status == 200 {
					success++
				} else if status != 400 && !(tc.name == "same_ticket" && status == 429) {
					t.Fatalf("unexpected activation status %d", status)
				}
			}
			if success != tc.wantSuccess {
				t.Fatalf("successes %d, want %d of %d", success, tc.wantSuccess, tc.requests)
			}
			f.assertCount(t, invite.ID, 1)
			var count int
			if err := f.store.db.QueryRow("SELECT count(*) FROM users WHERE email LIKE $1", prefix+"-%").Scan(&count); err != nil || count != 1 {
				t.Fatalf("actual accounts %d, err=%v", count, err)
			}
		})
	}
}

func TestInviteAuthorizeHintAndProviderChoice(t *testing.T) {
	f := newInviteFixture(t)
	params := url.Values{"client_id": {testClientID}, "response_type": {"code"}, "redirect_uri": {testClientRedirectURI}, "scope": {"openid"}, "code_challenge": {pkceS256Challenge(testCodeVerifier)}, "code_challenge_method": {"S256"}, "invite": {"aB23 45xy"}}
	w := httptest.NewRecorder()
	f.Routes().ServeHTTP(w, httptest.NewRequest("GET", "/oauth2/authorize?"+params.Encode(), nil))
	u, err := url.Parse(w.Header().Get("Location"))
	if err != nil || u.Host != "login.test" || u.Query().Get("login_challenge") == "" {
		t.Fatal("invalid login redirect")
	}
	fragment, err := url.ParseQuery(u.Fragment)
	if err != nil || fragment.Get("invite") != "AB2345XY" || strings.Contains(u.RawQuery, "AB2345XY") {
		t.Fatal("invite not passed privately to login page")
	}
}

func TestInviteAccountDeletionRetainsUsageWithoutPersonalLinks(t *testing.T) {
	f := newInviteFixture(t)
	f.policy(t, "invite_only", 3)
	parent, token := directInteractiveUserAccessToken(t, f.App, false)
	code := f.mine(t, "POST", token).Invite
	child := f.activate(t, f.pending(t, "deleted-"+randomDigits(9)+"@example.com"), code.Code)
	childID := f.mine(t, "POST", child).Invite.Creator
	userJSON(t, "DELETE", f.base+"/admin/users/"+childID, f.admin, nil, 200)
	if result := f.mine(t, "GET", token); result.Left != 2 || len(result.Uses) != 1 || result.Uses[0].User != "" {
		t.Fatal("deleted invitee should be anonymized without refunding the slot")
	}
	userJSON(t, "DELETE", f.base+"/admin/users/"+parent.ID, f.admin, nil, 200)
	ticket := f.pending(t, "orphaned-"+randomDigits(9)+"@example.com")
	userJSON(t, "POST", f.base+"/login/activate", "", inviteActivation(ticket, code.Code), 400)
	f.assertCount(t, code.ID, 1)
	var linked int
	if err := f.store.db.QueryRow(`SELECT count(*) FROM admin_audit_logs WHERE resource_type='invite_code'
		AND (actor_user_id=$1 OR actor_user_id=$2 OR after->>'creator_user_id'=$1)`, parent.ID, childID).Scan(&linked); err != nil || linked != 0 {
		t.Fatal("invite audit still refers to deleted account")
	}
}
