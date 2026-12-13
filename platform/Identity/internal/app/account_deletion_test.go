package app

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestUserCanDeleteOwnAccountAfterBoundContactVerification(t *testing.T) {
	identity, server, smtpServer := newTestServer(t, Config{Issuer: "http://PaiCo.test"})
	identifier := "self-delete-" + randomDigits(8) + "@example.com"
	authCode := loginAndGetCode(t, smtpServer, server.URL, testClientID, testClientRedirectURI,
		"openid profile email "+scopeAccountRead+" "+scopeAccountWrite, identifier)
	tokens := exchangeAuthorizationCode(t, server.URL, authCode, testClientRedirectURI, testClientID, testClientSecret)
	accessToken, err := identity.store.AccessToken(tokens.AccessToken, time.Now())
	if err != nil {
		t.Fatalf("load access token: %v", err)
	}
	userID := accessToken.UserID

	if _, err := identity.store.db.Exec(`INSERT INTO external_identities (issuer, subject, user_id, created_at) VALUES ($1,$2,$3,$4)`,
		"https://self-delete-upstream.example", "self-delete-subject-"+randomDigits(8), userID, time.Now()); err != nil {
		t.Fatalf("create external identity: %v", err)
	}
	var loginEventID string
	if err := identity.store.db.QueryRow(`SELECT id FROM login_events WHERE user_id=$1 ORDER BY created_at DESC LIMIT 1`, userID).Scan(&loginEventID); err != nil {
		t.Fatalf("load login event: %v", err)
	}
	ephemeralKey := identity.store.redisKey("account_contact_verification_code", userID, "email", identifier)
	if err := identity.store.redis.Set(context.Background(), ephemeralKey, "test", time.Minute).Err(); err != nil {
		t.Fatalf("save ephemeral account state: %v", err)
	}

	userJSON(t, http.MethodPost, server.URL+"/api/me/deletion/verification-codes", tokens.AccessToken, map[string]string{
		"identifier": identifier, "confirmation": "注销账号",
	}, http.StatusBadRequest)
	userJSON(t, http.MethodPost, server.URL+"/api/me/deletion/verification-codes", tokens.AccessToken, map[string]string{
		"identifier": "not-bound@example.com", "confirmation": accountDeletionConfirmation,
	}, http.StatusBadRequest)
	userJSON(t, http.MethodPost, server.URL+"/api/me/deletion/verification-codes", tokens.AccessToken, map[string]string{
		"identifier": identifier, "confirmation": accountDeletionConfirmation,
	}, http.StatusOK)
	verificationCode := smtpServer.nextCode(t)

	userJSON(t, http.MethodPost, server.URL+"/api/me/deletion", tokens.AccessToken, map[string]string{
		"identifier": identifier, "confirmation": accountDeletionConfirmation, "verification_code": "000000",
	}, http.StatusBadRequest)
	if _, ok := identity.store.User(userID); !ok {
		t.Fatal("wrong verification code deleted the user")
	}

	payload, err := json.Marshal(map[string]string{
		"identifier": identifier, "confirmation": accountDeletionConfirmation, "verification_code": verificationCode,
	})
	if err != nil {
		t.Fatalf("marshal deletion request: %v", err)
	}
	request, err := http.NewRequest(http.MethodPost, server.URL+"/api/me/deletion", bytes.NewReader(payload))
	if err != nil {
		t.Fatalf("create deletion request: %v", err)
	}
	request.Header.Set("Authorization", "Bearer "+tokens.AccessToken)
	request.Header.Set("Content-Type", "application/json")
	response, err := http.DefaultClient.Do(request)
	if err != nil {
		t.Fatalf("delete account request: %v", err)
	}
	defer response.Body.Close()
	responseBody, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatalf("read deletion response: %v", err)
	}
	if response.StatusCode != http.StatusOK {
		t.Fatalf("delete account status = %d, want %d: %s", response.StatusCode, http.StatusOK, responseBody)
	}
	if !strings.Contains(strings.Join(response.Header.Values("Set-Cookie"), ";"), "Max-Age=0") {
		t.Fatalf("delete account did not clear browser refresh cookie: %v", response.Header.Values("Set-Cookie"))
	}

	if _, ok := identity.store.User(userID); ok {
		t.Fatal("expected user row to be deleted")
	}
	if _, err := identity.store.AccessToken(tokens.AccessToken, time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("access token after account deletion error = %v, want ErrNotFound", err)
	}
	for table, query := range map[string]string{
		"external identities": `SELECT count(*) FROM external_identities WHERE user_id=$1`,
		"refresh tokens":      `SELECT count(*) FROM refresh_tokens WHERE user_id=$1`,
	} {
		var count int
		if err := identity.store.db.QueryRow(query, userID).Scan(&count); err != nil {
			t.Fatalf("count %s: %v", table, err)
		}
		if count != 0 {
			t.Fatalf("%s count after account deletion = %d, want 0", table, count)
		}
	}
	var anonymizedEvents int
	if err := identity.store.db.QueryRow(`SELECT count(*) FROM login_events
		WHERE id=$1 AND user_id IS NULL AND identifier='' AND ip_address='' AND user_agent=''`, loginEventID).Scan(&anonymizedEvents); err != nil {
		t.Fatalf("check anonymized login event: %v", err)
	}
	if anonymizedEvents != 1 {
		t.Fatal("expected retained login event to be anonymized")
	}
	var deletionAudits int
	if err := identity.store.db.QueryRow(`SELECT count(*) FROM admin_audit_logs
		WHERE action='user.self_delete' AND resource_type='user' AND resource_id=$1 AND actor_user_id IS NULL`, userID).Scan(&deletionAudits); err != nil {
		t.Fatalf("check account deletion audit: %v", err)
	}
	if deletionAudits != 1 {
		t.Fatalf("account deletion audit count = %d, want 1", deletionAudits)
	}
	if exists, err := identity.store.redis.Exists(context.Background(), ephemeralKey).Result(); err != nil || exists != 0 {
		t.Fatalf("ephemeral account state after deletion = %d, err %v", exists, err)
	}
}
