package app

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func startContactTest(t *testing.T, server, token, action, kind, verify string) string {
	t.Helper()
	body := userJSON(t, "POST", server+"/api/me/contact-changes", token, map[string]string{"action": action, "contact_type": kind, "verification_contact": verify}, 200)
	var result struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(body, &result); err != nil || result.ID == "" {
		t.Fatal("missing contact change ID")
	}
	return result.ID
}
func contactStep(t *testing.T, server, token, id, step string, payload map[string]string, status int) []byte {
	t.Helper()
	return userJSON(t, "POST", server+"/api/me/contact-changes/"+id+"/"+step, token, payload, status)
}
func contactLogin(t *testing.T, server string, smtp *testSMTPServer, email string) string {
	t.Helper()
	code := loginAndGetCode(t, smtp, server, testClientID, testClientRedirectURI, "openid profile email phone "+scopeAccountRead+" "+scopeAccountWrite, email)
	return exchangeAuthorizationCode(t, server, code, testClientRedirectURI, testClientID, testClientSecret).AccessToken
}
func TestContactChangeRequiresExistingProofAndAtomicallyReplacesEmail(t *testing.T) {
	a, server, smtp := newTestServer(t, Config{Issuer: "http://PaiCo.test"})
	old := "old-" + randomDigits(8) + "@example.com"
	token := contactLogin(t, server.URL, smtp, old)
	u, _, _ := a.store.UserByIdentifier(old)
	target := "new-" + randomDigits(8) + "@example.com"
	for _, route := range []string{"/api/me/email", "/api/me/phone"} {
		userJSON(t, "PUT", server.URL+route, token, map[string]string{"verification_code": "123456"}, 409)
	}
	userJSON(t, "POST", server.URL+"/api/me/verification-codes", token, map[string]string{"contact_type": "email", "identifier": target}, 409)
	id := startContactTest(t, server.URL, token, "bind", "email", "email")
	oldCode := smtp.nextCode(t)
	contactStep(t, server.URL, token, id, "target-code", map[string]string{"identifier": target}, 409)
	contactStep(t, server.URL, token, id, "confirm", map[string]string{"verification_code": oldCode}, 409)
	contactStep(t, server.URL, token, id, "verify-existing", map[string]string{"verification_code": "not-a-code"}, 400)
	contactStep(t, server.URL, token, id, "verify-existing", map[string]string{"verification_code": oldCode}, 200)
	contactStep(t, server.URL, token, id, "verify-existing", map[string]string{"verification_code": oldCode}, 409)
	contactStep(t, server.URL, token, id, "target-code", map[string]string{"identifier": target}, 200)
	newCode := smtp.nextCode(t)
	// A failed new-code verification never alters the old login identifier.
	contactStep(t, server.URL, token, id, "confirm", map[string]string{"verification_code": "bad"}, 400)
	if _, found, _ := a.store.UserByIdentifier(old); !found {
		t.Fatal("old identifier removed before confirmation")
	}
	body := contactStep(t, server.URL, token, id, "confirm", map[string]string{"verification_code": newCode}, 200)
	var updated userResponse
	_ = json.Unmarshal(body, &updated)
	if updated.ID != u.ID || updated.Email != target || !updated.EmailVerified {
		t.Fatal("identity changed or contact was not verified")
	}
	contactStep(t, server.URL, token, id, "confirm", map[string]string{"verification_code": newCode}, 409)
	if _, found, _ := a.store.UserByIdentifier(old); found {
		t.Fatal("old identifier still bound")
	}
	nextToken := contactLogin(t, server.URL, smtp, target)
	access, err := a.store.AccessToken(nextToken, time.Now())
	if err != nil || access.UserID != u.ID {
		t.Fatal("replacement created a new identity")
	}
}
func TestContactChangeOwnershipExpiryAndAttemptLimit(t *testing.T) {
	a, server, smtp := newTestServer(t, Config{Issuer: "http://PaiCo.test"})
	email := "owner-" + randomDigits(8) + "@example.com"
	token := contactLogin(t, server.URL, smtp, email)
	other := contactLogin(t, server.URL, smtp, "other-"+randomDigits(8)+"@example.com")
	secondSession := contactLogin(t, server.URL, smtp, email)
	id := startContactTest(t, server.URL, token, "bind", "phone", "email")
	code := smtp.nextCode(t)
	for _, wrong := range []string{other, secondSession} {
		contactStep(t, server.URL, wrong, id, "verify-existing", map[string]string{"verification_code": code}, 409)
	}
	for range 5 {
		contactStep(t, server.URL, token, id, "verify-existing", map[string]string{"verification_code": "wrong"}, 400)
	}
	contactStep(t, server.URL, token, id, "verify-existing", map[string]string{"verification_code": code}, 409)
	id = startContactTest(t, server.URL, token, "bind", "phone", "email")
	code = smtp.nextCode(t)
	if _, err := a.store.db.Exec(`UPDATE contact_changes SET expires_at=now()-interval '1 second' WHERE id=$1`, id); err != nil {
		t.Fatal(err)
	}
	contactStep(t, server.URL, token, id, "verify-existing", map[string]string{"verification_code": code}, 409)
	userJSON(t, "POST", server.URL+"/api/me/contact-changes", "", map[string]string{}, 401)
	readCode := loginAndGetCode(t, smtp, server.URL, testClientID, testClientRedirectURI, "openid "+scopeAccountRead, email)
	readToken := exchangeAuthorizationCode(t, server.URL, readCode, testClientRedirectURI, testClientID, testClientSecret).AccessToken
	userJSON(t, "POST", server.URL+"/api/me/contact-changes", readToken, map[string]string{}, 403)
}
func contactTestSMS(t *testing.T) (string, <-chan string) {
	t.Helper()
	phoneCodes := make(chan string, 8)
	sms := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		var payload struct {
			Code string `json:"code"`
		}
		_ = json.Unmarshal([]byte(r.Form.Get("TemplateParam")), &payload)
		phoneCodes <- payload.Code
		writeJSON(w, 200, map[string]string{"Code": "OK"})
	}))
	t.Cleanup(sms.Close)
	return sms.URL, phoneCodes
}
func TestContactChangePhoneBindingAndConcurrentUnbinding(t *testing.T) {
	smsURL, phoneCodes := contactTestSMS(t)
	a, server, smtp := newTestServer(t, Config{Issuer: "http://PaiCo.test", SMSAccessKeyID: "test", SMSAccessKeySecret: "test", SMSSignName: "Identity", SMSTemplateCode: "SMS_TEST", SMSEndpoint: smsURL})
	email := "phone-" + randomDigits(8) + "@example.com"
	token := contactLogin(t, server.URL, smtp, email)
	userJSON(t, "POST", server.URL+"/api/me/contact-changes", token, map[string]string{"action": "unbind", "contact_type": "email"}, 409)
	id := startContactTest(t, server.URL, token, "bind", "phone", "email")
	contactStep(t, server.URL, token, id, "verify-existing", map[string]string{"verification_code": smtp.nextCode(t)}, 200)
	phone := "139" + randomDigits(8)
	contactStep(t, server.URL, token, id, "target-code", map[string]string{"identifier": phone}, 200)
	contactStep(t, server.URL, token, id, "confirm", map[string]string{"verification_code": <-phoneCodes}, 200)
	u, _, _ := a.store.UserByIdentifier(email)
	v, _, _ := a.store.UserByIdentifier(phone)
	if u.ID != v.ID {
		t.Fatal("phone binding created another user")
	}
	// Exercise a phone-only account adding email through the opposite delivery order.
	removeEmail := startContactTest(t, server.URL, token, "unbind", "email", "email")
	contactStep(t, server.URL, token, removeEmail, "verify-existing", map[string]string{"verification_code": smtp.nextCode(t)}, 200)
	contactStep(t, server.URL, token, removeEmail, "confirm", map[string]string{}, 200)
	addEmail := startContactTest(t, server.URL, token, "bind", "email", "phone")
	contactStep(t, server.URL, token, addEmail, "verify-existing", map[string]string{"verification_code": <-phoneCodes}, 200)
	email = "restored-" + randomDigits(8) + "@example.com"
	contactStep(t, server.URL, token, addEmail, "target-code", map[string]string{"identifier": email}, 200)
	contactStep(t, server.URL, token, addEmail, "confirm", map[string]string{"verification_code": smtp.nextCode(t)}, 200)
	restored, _, _ := a.store.UserByIdentifier(email)
	if restored.ID != u.ID || !restored.PhoneVerified || !restored.EmailVerified {
		t.Fatal("phone-only email binding did not preserve the verified identity")
	}
	emailID := startContactTest(t, server.URL, token, "unbind", "email", "phone") // must send to email, ignoring alternative selector
	contactStep(t, server.URL, token, emailID, "verify-existing", map[string]string{"verification_code": smtp.nextCode(t)}, 200)
	phoneID := startContactTest(t, server.URL, token, "unbind", "phone", "email")
	contactStep(t, server.URL, token, phoneID, "verify-existing", map[string]string{"verification_code": <-phoneCodes}, 200)
	var wg sync.WaitGroup
	statuses := make(chan int, 2)
	for _, flow := range []string{emailID, phoneID} {
		wg.Go(func() {
			req, _ := http.NewRequest("POST", server.URL+"/api/me/contact-changes/"+flow+"/confirm", strings.NewReader(`{}`))
			req.Header.Set("Authorization", "Bearer "+token)
			req.Header.Set("Content-Type", "application/json")
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				statuses <- 0
				return
			}
			resp.Body.Close()
			statuses <- resp.StatusCode
		})
	}
	wg.Wait()
	close(statuses)
	successes := 0
	for status := range statuses {
		if status == 200 {
			successes++
		} else if status != 409 {
			t.Fatalf("unexpected concurrent result %d", status)
		}
	}
	if successes != 1 {
		t.Fatalf("expected one unbind success, got %d", successes)
	}
	fresh, err := scanUser(a.store.db.QueryRow(`SELECT id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at FROM users WHERE id=$1`, u.ID))
	if err != nil || usableContacts(fresh) != 1 {
		t.Fatal("last contact invariant violated")
	}
}
func TestContactChangeDuplicateTargetPreservesOriginal(t *testing.T) {
	a, server, smtp := newTestServer(t, Config{Issuer: "http://PaiCo.test"})
	old := "duplicate-owner-" + randomDigits(8) + "@example.com"
	target := "occupied-" + randomDigits(8) + "@example.com"
	token := contactLogin(t, server.URL, smtp, old)
	contactLogin(t, server.URL, smtp, target)
	id := startContactTest(t, server.URL, token, "bind", "email", "email")
	contactStep(t, server.URL, token, id, "verify-existing", map[string]string{"verification_code": smtp.nextCode(t)}, 200)
	contactStep(t, server.URL, token, id, "target-code", map[string]string{"identifier": target}, 200)
	contactStep(t, server.URL, token, id, "confirm", map[string]string{"verification_code": smtp.nextCode(t)}, 409)
	if _, found, _ := a.store.UserByIdentifier(old); !found {
		t.Fatal("failed replacement removed original")
	}
}
