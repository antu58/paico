package app

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"testing"
	"time"
)

func TestAdminUserPreflightRejectsDuplicateBeforeRecentAuthentication(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	admin, adminToken := directInteractiveUserAccessToken(t, identity, true)
	accessToken, err := identity.store.AccessToken(adminToken, time.Now())
	if err != nil {
		t.Fatalf("load admin access token: %v", err)
	}
	if err := identity.store.redis.Del(context.Background(), identity.store.redisKey("recent_authentication", admin.ID, accessToken.SessionFamilyID)).Err(); err != nil {
		t.Fatalf("expire recent authentication: %v", err)
	}
	payload := map[string]any{"name": "Duplicate", "email": admin.Email, "email_verified": false}
	userJSON(t, http.MethodPost, server.URL+"/admin/users/preflight", adminToken, payload, http.StatusConflict)
	userJSON(t, http.MethodPost, server.URL+"/admin/users", adminToken, payload, http.StatusPreconditionRequired)
	if err := identity.store.MarkRecentAuthentication(admin.ID, accessToken.SessionFamilyID, time.Minute); err != nil {
		t.Fatalf("restore recent authentication: %v", err)
	}
	body := userJSON(t, http.MethodPost, server.URL+"/admin/users", adminToken, payload, http.StatusConflict)
	var failure map[string]string
	if err := json.Unmarshal(body, &failure); err != nil {
		t.Fatalf("decode duplicate response: %v", err)
	}
	if failure["error"] != "identifier_already_used" || strings.Contains(strings.ToLower(string(body)), "pq:") || strings.Contains(string(body), "users_email_key") {
		t.Fatalf("duplicate response exposed database details: %s", body)
	}
}

func TestAdminUserPreflightRejectsExpiredAccessBeforeAnyReauthentication(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	_, adminToken := directInteractiveUserAccessToken(t, identity, true)
	if err := identity.store.DeleteAccessToken(adminToken); err != nil {
		t.Fatalf("expire admin access token: %v", err)
	}
	payload := map[string]any{"name": "New User", "email": "new-user@example.com", "email_verified": false}
	userJSON(t, http.MethodPost, server.URL+"/admin/users/preflight", adminToken, payload, http.StatusUnauthorized)
	if _, exists, err := identity.store.UserByIdentifier("new-user@example.com"); err != nil || exists {
		t.Fatalf("expired preflight changed user state: exists=%v err=%v", exists, err)
	}
}
