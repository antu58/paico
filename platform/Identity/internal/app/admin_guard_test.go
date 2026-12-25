package app

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func createBackupAdmin(t *testing.T, store *Store) {
	t.Helper()
	if _, err := store.CreateUser(User{Email: "backup-" + randomDigits(8) + "@example.test", IsAdmin: true}); err != nil {
		t.Fatal(err)
	}
}

func TestAdminSelfProtection(t *testing.T) {
	for _, group := range []string{"last", "with-peer"} {
		for _, action := range []string{"demote", "disable", "delete"} {
			t.Run(group+"/"+action, func(t *testing.T) {
				isolateTestDatabase(t)
				a, server, _ := newTestServer(t, Config{Issuer: "https://identity.test"})
				admin, token := directInteractiveUserAccessToken(t, a, true)
				if group == "with-peer" {
					createBackupAdmin(t, a.store)
				}
				endpoint := server.URL + "/admin/users/" + admin.ID
				if action == "delete" {
					userJSON(t, http.MethodDelete, endpoint, token, nil, 400)
				} else {
					patch := map[string]any{"is_admin": false}
					if action == "disable" {
						patch = map[string]any{"disabled": true, "name": "must not persist"}
					}
					body := userJSON(t, http.MethodPatch, endpoint, token, patch, 400)
					var response map[string]string
					if err := json.Unmarshal(body, &response); err != nil || response["error"] != "current admin cannot be demoted or disabled" {
						t.Fatalf("unexpected self-protection response: %s", body)
					}
				}
				assertActiveAdmin(t, a, server.URL, admin, token)
			})
		}
	}
}

func assertActiveAdmin(t *testing.T, a *App, baseURL string, admin User, token string) {
	t.Helper()
	current, ok := a.store.User(admin.ID)
	if !ok || !current.IsAdmin || current.Disabled || current.Name != admin.Name {
		t.Fatal("enabled administrator was changed or removed")
	}
	userJSON(t, http.MethodGet, baseURL+"/admin/users?limit=1", token, nil, 200)
}

func TestLastAdminDeletion(t *testing.T) {
	isolateTestDatabase(t)
	a, server, smtp := newTestServer(t, Config{Issuer: "https://identity.test"})
	admin, token := directInteractiveUserAccessToken(t, a, true)
	peer, _ := directInteractiveUserAccessToken(t, a, true)
	peerURL := server.URL + "/admin/users/" + peer.ID
	userJSON(t, http.MethodPatch, peerURL, token, map[string]bool{"disabled": true}, 200)
	endpoint := server.URL + "/api/me/deletion"
	deleteAccount := func(status int) []byte {
		payload := map[string]string{"identifier": admin.Email, "confirmation": accountDeletionConfirmation}
		userJSON(t, http.MethodPost, endpoint+"/verification-codes", token, payload, 200)
		payload["verification_code"] = smtp.nextCode(t)
		return userJSON(t, http.MethodPost, endpoint, token, payload, status)
	}
	body := deleteAccount(409)
	var response map[string]string
	if err := json.Unmarshal(body, &response); err != nil || response["error"] != "at least one enabled admin is required" {
		t.Fatalf("unexpected last-admin response: %s", body)
	}
	assertActiveAdmin(t, a, server.URL, admin, token)
	userJSON(t, http.MethodPatch, peerURL, token, map[string]bool{"disabled": false}, 200)
	deleteAccount(200)
	if _, ok := a.store.User(admin.ID); ok {
		t.Fatal("administrator with enabled peer could not delete own account")
	}
}

func TestLastAdminStoreGuard(t *testing.T) {
	for _, action := range []string{"demote", "disable", "delete"} {
		t.Run(action, func(t *testing.T) {
			isolateTestDatabase(t)
			a, server, _ := newTestServer(t, Config{Issuer: "https://identity.test"})
			admin, token := directInteractiveUserAccessToken(t, a, true)
			var err error
			if action == "delete" {
				_, err = a.store.DeleteUserWithAudit(admin.ID, AdminAuditLog{ID: randomToken(16), Action: "user.delete", ResourceType: "user", CreatedAt: time.Now()})
			} else {
				_, err = a.store.UpdateUser(admin.ID, func(u User) (User, error) {
					u.IsAdmin = action != "demote"
					u.Disabled = action == "disable"
					return u, nil
				})
			}
			if err == nil || err.Error() != "at least one enabled admin is required" {
				t.Fatalf("last admin %s: %v", action, err)
			}
			assertActiveAdmin(t, a, server.URL, admin, token)
		})
	}
}

// Hold the PATCH bodies until both requests have passed HTTP authorization.
type adminPatchBody struct {
	io.Reader
	ready func()
}

func (b adminPatchBody) Read(p []byte) (int, error) {
	b.ready()
	return b.Reader.Read(p)
}

func TestConcurrentAdminChanges(t *testing.T) {
	const demote, disable = `{"is_admin":false}`, `{"disabled":true}`
	for _, tc := range []struct {
		name       string
		patches    [2]string
		extraAdmin bool
	}{
		{"demote", [2]string{demote, demote}, false},
		{"disable", [2]string{disable, disable}, false},
		{"mixed", [2]string{demote, disable}, false},
		{"stale-actor", [2]string{demote, disable}, true},
		{"delete", [2]string{}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isolateTestDatabase(t)
			a, server, _ := newTestServer(t, Config{Issuer: "https://identity.test"})
			var admins [2]User
			var tokens [2]string
			for i := range admins {
				admins[i], tokens[i] = directInteractiveUserAccessToken(t, a, true)
			}
			if tc.extraAdmin {
				createBackupAdmin(t, a.store)
			}
			var ready, done sync.WaitGroup
			ready.Add(2)
			var status [2]int
			for i, patch := range tc.patches {
				done.Go(func() {
					arrive := sync.OnceFunc(ready.Done)
					defer arrive()
					wait := func() { arrive(); ready.Wait() }
					method := http.MethodPatch
					var body io.Reader = adminPatchBody{strings.NewReader(patch), wait}
					if patch == "" {
						method, body = http.MethodDelete, nil
						wait()
					}
					req := httptest.NewRequest(method, "/admin/users/"+admins[1-i].ID, body)
					req.Header.Set("Authorization", "Bearer "+tokens[i])
					req.Header.Set("Content-Type", "application/json")
					rr := httptest.NewRecorder()
					server.Config.Handler.ServeHTTP(rr, req)
					status[i] = rr.Code
				})
			}
			done.Wait()
			winner := 0
			if status[1] == 200 {
				winner = 1
			}
			rejected := status[1-winner] == 403 || (tc.name == "delete" && status[1-winner] == 401)
			if status[winner] != 200 || !rejected {
				t.Fatalf("mutual %s statuses = %v, want one success and one authorization rejection", tc.name, status)
			}
			assertActiveAdmin(t, a, server.URL, admins[winner], tokens[winner])
			if loser, ok := a.store.User(admins[1-winner].ID); ok && loser.IsAdmin && !loser.Disabled {
				t.Fatal("losing administrator still enabled")
			}
		})
	}
}

func TestAdminPromotion(t *testing.T) {
	isolateTestDatabase(t)
	a, server, _ := newTestServer(t, Config{Issuer: "https://identity.test"})
	actor, token := directInteractiveUserAccessToken(t, a, true)
	target, _ := directInteractiveUserAccessToken(t, a, false)
	userJSON(t, http.MethodPatch, server.URL+"/admin/users/"+target.ID, token, map[string]bool{"is_admin": true}, 200)
	if u, ok := a.store.User(target.ID); !ok || !u.IsAdmin || u.Disabled {
		t.Fatal("promotion was not persisted")
	}
	assertAdminUpdateAudit(t, a, actor.ID, target.ID, true, false)
}

func assertAdminUpdateAudit(t *testing.T, a *App, actorID, targetID string, admin, disabled bool) {
	t.Helper()
	var count int
	err := a.store.db.QueryRow(`SELECT count(*) FROM admin_audit_logs WHERE action='user.update' AND actor_user_id=$1 AND resource_id=$2
		AND (after->>'is_admin')::boolean=$3 AND (after->>'disabled')::boolean=$4`, actorID, targetID, admin, disabled).Scan(&count)
	if err != nil || count != 1 {
		t.Fatalf("matching admin update audit count = %d, err=%v", count, err)
	}
}
