package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nats-io/nats.go"
	"github.com/nats-io/nats.go/jetstream"
)

func TestUserUpdateLifecycleEventType(t *testing.T) {
	base := User{ID: "usr_1", Subject: "usr_1", Name: "Alice", Email: "a@example.test", IsAdmin: false, Disabled: false}

	tests := []struct {
		name     string
		before   User
		after    User
		wantType string
		wantEmit bool
	}{
		{
			name:     "disable user",
			before:   base,
			after:    func() User { u := base; u.Disabled = true; return u }(),
			wantType: userEventDisabled,
			wantEmit: true,
		},
		{
			name:     "disable user with name change prioritizes disabled",
			before:   base,
			after:    func() User { u := base; u.Disabled = true; u.Name = "Alice Disabled"; return u }(),
			wantType: userEventDisabled,
			wantEmit: true,
		},
		{
			name:     "enable user",
			before:   func() User { u := base; u.Disabled = true; return u }(),
			after:    base,
			wantType: userEventEnabled,
			wantEmit: true,
		},
		{
			name:     "rename user",
			before:   base,
			after:    func() User { u := base; u.Name = "Alice Zhang"; return u }(),
			wantType: userEventUpdated,
			wantEmit: true,
		},
		{
			name:     "demote admin",
			before:   func() User { u := base; u.IsAdmin = true; return u }(),
			after:    base,
			wantType: userEventUpdated,
			wantEmit: true,
		},
		{
			name:     "no-op update emits nothing",
			before:   base,
			after:    base,
			wantType: "",
			wantEmit: false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			gotType, gotEmit := userUpdateLifecycleEventType(tc.before, tc.after)
			if gotType != tc.wantType || gotEmit != tc.wantEmit {
				t.Fatalf("userUpdateLifecycleEventType() = (%q, %v), want (%q, %v)", gotType, gotEmit, tc.wantType, tc.wantEmit)
			}
		})
	}
}

func TestUserLifecycleRetryDelayAndURLRedaction(t *testing.T) {
	if got := userLifecycleRetryDelay(1); got != time.Second {
		t.Fatalf("attempt 1 delay = %v, want 1s", got)
	}
	if got := userLifecycleRetryDelay(2); got != 2*time.Second {
		t.Fatalf("attempt 2 delay = %v, want 2s", got)
	}
	if got := userLifecycleRetryDelay(3); got != 4*time.Second {
		t.Fatalf("attempt 3 delay = %v, want 4s", got)
	}
	if got := userLifecycleRetryDelay(20); got != userLifecycleMaxRetryDelay {
		t.Fatalf("attempt 20 delay = %v, want %v", got, userLifecycleMaxRetryDelay)
	}

	redacted := redactEventBusURL("nats://identity:super-secret@nats:4222")
	if redacted != "nats://identity:%2A%2A%2A@nats:4222" && redacted != "nats://identity:***@nats:4222" {
		t.Fatalf("unexpected redacted URL: %q", redacted)
	}
	if redacted == "nats://identity:super-secret@nats:4222" {
		t.Fatal("secret was not redacted from event bus URL")
	}
}

func TestUserLifecycleOutboxConfigOptional(t *testing.T) {
	t.Setenv("IDENTITY_EVENT_BUS_URL", "")
	t.Setenv("IDENTITY_USER_EVENTS_SUBJECT", "")
	cfg := ConfigFromEnv().withDefaults()
	if cfg.userEventsPublisherConfigured() {
		t.Fatal("publisher should be disabled when env vars are unset")
	}

	t.Setenv("IDENTITY_EVENT_BUS_URL", "nats://identity:pass@nats:4222")
	t.Setenv("IDENTITY_USER_EVENTS_SUBJECT", "")
	cfg = ConfigFromEnv().withDefaults()
	if cfg.userEventsPublisherConfigured() {
		t.Fatal("publisher should stay disabled when only IDENTITY_EVENT_BUS_URL is set")
	}

	t.Setenv("IDENTITY_EVENT_BUS_URL", " nats://identity:pass@nats:4222 ")
	t.Setenv("IDENTITY_USER_EVENTS_SUBJECT", " example-app.identity.user.changed.v1 ")
	t.Setenv("IDENTITY_EVENT_BUS_INBOX_PREFIX", " _INBOX.identity ")
	cfg = ConfigFromEnv().withDefaults()
	if !cfg.userEventsPublisherConfigured() {
		t.Fatal("publisher should be enabled when both env vars are set")
	}
	if cfg.EventBusInboxPrefix != "_INBOX.identity" {
		t.Fatalf("unexpected ACK inbox prefix %q", cfg.EventBusInboxPrefix)
	}
	if cfg.EventBusURL != "nats://identity:pass@nats:4222" || cfg.UserEventsSubject != "example-app.identity.user.changed.v1" {
		t.Fatalf("unexpected parsed config: url=%q subject=%q", cfg.EventBusURL, cfg.UserEventsSubject)
	}
}

func listOutboxRecordsForUser(t *testing.T, store *Store, userID string) []UserLifecycleOutboxRecord {
	t.Helper()
	rows, err := store.db.Query(`SELECT
		id, event_type, user_id, subject, issuer, name, disabled, occurred_at, created_at, published_at, attempts, next_attempt_at, last_error
		FROM user_lifecycle_outbox
		WHERE user_id=$1
		ORDER BY created_at ASC, id ASC`, userID)
	if err != nil {
		t.Fatalf("query user_lifecycle_outbox: %v", err)
	}
	defer rows.Close()

	var records []UserLifecycleOutboxRecord
	for rows.Next() {
		rec, err := scanUserLifecycleOutboxRecord(rows)
		if err != nil {
			t.Fatalf("scan outbox record: %v", err)
		}
		records = append(records, rec)
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate outbox records: %v", err)
	}
	return records
}

func TestUserLifecycleOutboxTransactionalWritesAndPayload(t *testing.T) {
	issuer := "https://identity.outbox.test"
	identity, server, _ := newTestServer(t, Config{Issuer: issuer})

	// 1. CreateUser -> UpdateUser(rename, no-op, disable, enable) -> DeleteUserWithAudit
	now := time.Now().UTC().Truncate(time.Second)
	u := newUser(now)
	u.Name = "初始姓名"
	u.Email = "outbox-lifecycle-" + randomDigits(8) + "@example.test"
	created, err := identity.store.CreateUser(u)
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	if _, err := identity.store.UpdateUser(created.ID, func(cur User) (User, error) {
		cur.Name = "修改姓名"
		return cur, nil
	}); err != nil {
		t.Fatalf("UpdateUser rename: %v", err)
	}
	if _, err := identity.store.UpdateUser(created.ID, func(cur User) (User, error) {
		return cur, nil
	}); err != nil {
		t.Fatalf("UpdateUser no-op: %v", err)
	}
	if _, err := identity.store.UpdateUser(created.ID, func(cur User) (User, error) {
		cur.Disabled = true
		return cur, nil
	}); err != nil {
		t.Fatalf("UpdateUser disable: %v", err)
	}
	if _, err := identity.store.UpdateUser(created.ID, func(cur User) (User, error) {
		cur.Disabled = false
		return cur, nil
	}); err != nil {
		t.Fatalf("UpdateUser enable: %v", err)
	}
	if _, err := identity.store.DeleteUserWithAudit(created.ID, AdminAuditLog{
		ID:           "audit_" + randomToken(16),
		Action:       "user.delete",
		ResourceType: "user",
		ResourceID:   created.ID,
		Before:       map[string]any{},
		After:        map[string]any{"status": "deleted"},
		CreatedAt:    time.Now().UTC(),
	}); err != nil {
		t.Fatalf("DeleteUserWithAudit: %v", err)
	}

	records := listOutboxRecordsForUser(t, identity.store, created.ID)
	wantTypes := []string{userEventCreated, userEventUpdated, userEventDisabled, userEventEnabled, userEventDeleted}
	if len(records) != len(wantTypes) {
		t.Fatalf("outbox record count = %d, want %d: %+v", len(records), len(wantTypes), records)
	}
	for i, wantType := range wantTypes {
		rec := records[i]
		if rec.EventType != wantType {
			t.Fatalf("record[%d].EventType = %q, want %q", i, rec.EventType, wantType)
		}
		if rec.Issuer != issuer || rec.UserID != created.ID || rec.Subject != created.Subject {
			t.Fatalf("record[%d] identity mismatch: %+v", i, rec)
		}
		if rec.PublishedAt != nil || rec.Attempts != 0 {
			t.Fatalf("record[%d] should be pending with 0 attempts: %+v", i, rec)
		}

		// Verify JSON payload contract.
		rawPayload, err := json.Marshal(rec.Payload())
		if err != nil {
			t.Fatalf("marshal payload: %v", err)
		}
		var parsed map[string]any
		if err := json.Unmarshal(rawPayload, &parsed); err != nil {
			t.Fatalf("unmarshal payload: %v", err)
		}
		if parsed["schema_version"] != float64(1) ||
			parsed["event_id"] != rec.ID ||
			parsed["event_type"] != wantType ||
			parsed["issuer"] != issuer ||
			parsed["sub"] != created.Subject ||
			parsed["user_id"] != created.ID {
			t.Fatalf("record[%d] payload mismatch: %s", i, rawPayload)
		}
		occurredStr, _ := parsed["occurred_at"].(string)
		if _, err := time.Parse(time.RFC3339, occurredStr); err != nil {
			t.Fatalf("record[%d] occurred_at=%q is not RFC3339: %v", i, occurredStr, err)
		}
	}
	if records[0].Name != "初始姓名" || records[0].Disabled {
		t.Fatalf("created event snapshot mismatch: %+v", records[0])
	}
	if records[1].Name != "修改姓名" || records[1].Disabled {
		t.Fatalf("updated event snapshot mismatch: %+v", records[1])
	}
	if !records[2].Disabled {
		t.Fatalf("disabled event should have disabled=true: %+v", records[2])
	}
	if records[3].Disabled {
		t.Fatalf("enabled event should have disabled=false: %+v", records[3])
	}

	// 2. Delegated directory provision (create emits once, retry emits none) and directory delete (emits user.deleted).
	actor, adminToken := directInteractiveUserAccessToken(t, identity, true)
	body := userJSON(t, http.MethodPost, server.URL+"/admin/workloads", adminToken, map[string]any{"name": "outbox-dir-wl"}, 201)
	var workload workloadResponse
	if err := json.Unmarshal(body, &workload); err != nil {
		t.Fatal(err)
	}
	body = userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id":                   "outbox-dir-" + randomDigits(8),
		"name":                        "Outbox Dir Client",
		"client_role":                 "workload",
		"workload_id":                 workload.ID,
		"allowed_scopes":              []string{"identity.directory.provision", "identity.directory.delete"},
		"grant_types":                 []string{grantClientCredentials},
		"allowed_resources":           []string{issuer + "/api/directory"},
		"token_endpoint_auth_methods": []string{clientAuthMethodBasic},
	}, 201)
	var client clientResponse
	if err := json.Unmarshal(body, &client); err != nil {
		t.Fatal(err)
	}
	provisionToken := exchangeClientCredentials(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, issuer+"/api/directory", "identity.directory.provision", 200)
	deleteToken := exchangeClientCredentials(t, server.URL, client.ClientID, client.InitialCredential.ClientSecret, issuer+"/api/directory", "identity.directory.delete", 200)

	provisionInput := map[string]any{
		"name":         "目录成员",
		"identifier":   "dir-outbox-" + randomDigits(8) + "@example.test",
		"actor_issuer": issuer,
		"actor_sub":    actor.Subject,
		"request_id":   "req-dir-1",
	}
	body = userJSON(t, http.MethodPost, server.URL+"/api/directory/users", provisionToken, provisionInput, 201)
	var provisioned struct {
		User    directoryUser `json:"user"`
		Created bool          `json:"created"`
	}
	if err := json.Unmarshal(body, &provisioned); err != nil {
		t.Fatal(err)
	}
	// Retry reuses existing account -> must NOT emit another user.created.
	userJSON(t, http.MethodPost, server.URL+"/api/directory/users", provisionToken, provisionInput, 200)

	dirRecords := listOutboxRecordsForUser(t, identity.store, provisioned.User.Sub)
	if len(dirRecords) != 1 || dirRecords[0].EventType != userEventCreated || dirRecords[0].Name != "目录成员" {
		t.Fatalf("directory provision outbox records = %+v, want 1 user.created", dirRecords)
	}

	userJSON(t, http.MethodDelete, server.URL+"/api/directory/users/"+provisioned.User.Sub, deleteToken, map[string]any{
		"actor_issuer": issuer,
		"actor_sub":    actor.Subject,
		"request_id":   "req-dir-del-1",
	}, 200)
	dirRecords = listOutboxRecordsForUser(t, identity.store, provisioned.User.Sub)
	if len(dirRecords) != 2 || dirRecords[1].EventType != userEventDeleted {
		t.Fatalf("directory delete outbox records = %+v, want [user.created, user.deleted]", dirRecords)
	}

	// 3. Auto-registration FindOrCreateUserByIdentifier emits user.created once, not on repeat login.
	autoEmail := "auto-outbox-" + randomDigits(8) + "@example.test"
	autoUser, err := identity.store.FindOrCreateUserByIdentifier(autoEmail, time.Now().UTC(), true)
	if err != nil {
		t.Fatalf("FindOrCreateUserByIdentifier create: %v", err)
	}
	if _, err := identity.store.FindOrCreateUserByIdentifier(autoEmail, time.Now().UTC(), true); err != nil {
		t.Fatalf("FindOrCreateUserByIdentifier reuse: %v", err)
	}
	autoRecords := listOutboxRecordsForUser(t, identity.store, autoUser.ID)
	if len(autoRecords) != 1 || autoRecords[0].EventType != userEventCreated {
		t.Fatalf("auto-registration outbox records = %+v, want 1 user.created", autoRecords)
	}
}

type fakeUserLifecyclePublisher struct {
	mu        sync.Mutex
	published []UserLifecycleOutboxRecord
	failIDs   map[string]int
	closed    bool
	onPublish func(UserLifecycleOutboxRecord)
}

func (f *fakeUserLifecyclePublisher) EnsureReady(ctx context.Context) error {
	return nil
}

func (f *fakeUserLifecyclePublisher) Publish(ctx context.Context, record UserLifecycleOutboxRecord) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failIDs != nil && f.failIDs[record.ID] > 0 {
		f.failIDs[record.ID]--
		return errors.New("simulated jetstream unavailable")
	}
	f.published = append(f.published, record)
	if f.onPublish != nil {
		f.onPublish(record)
	}
	return nil
}

func (f *fakeUserLifecyclePublisher) Close() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = true
}

func TestUserLifecycleOutboxWorkerPublishRetryBackoffAndCleanup(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{Issuer: "https://identity.worker.test"})
	// Clear any pre-existing outbox rows from earlier tests in the shared test schema.
	if _, err := identity.store.db.Exec(`DELETE FROM user_lifecycle_outbox`); err != nil {
		t.Fatalf("clean outbox table: %v", err)
	}

	u1, err := identity.store.CreateUser(User{Name: "用户一", Email: "worker-1-" + randomDigits(8) + "@example.test"})
	if err != nil {
		t.Fatalf("create u1: %v", err)
	}
	u2, err := identity.store.CreateUser(User{Name: "用户二", Email: "worker-2-" + randomDigits(8) + "@example.test"})
	if err != nil {
		t.Fatalf("create u2: %v", err)
	}

	r1List := listOutboxRecordsForUser(t, identity.store, u1.ID)
	r2List := listOutboxRecordsForUser(t, identity.store, u2.ID)
	if len(r1List) != 1 || len(r2List) != 1 {
		t.Fatalf("expected 1 outbox record each, got %d and %d", len(r1List), len(r2List))
	}
	r1ID := r1List[0].ID
	r2ID := r2List[0].ID

	pub := &fakeUserLifecyclePublisher{
		failIDs: map[string]int{r1ID: 1},
	}

	baseNow := time.Now().UTC().Add(time.Second)

	// Step 1: r1 fails -> attempts=1, next_attempt_at=baseNow+1s, does not block r2.
	processed, err := identity.store.ProcessNextUserLifecycleOutbox(context.Background(), baseNow, pub.Publish)
	if !processed || err == nil {
		t.Fatalf("first process = (%v, %v), want (true, error)", processed, err)
	}
	r1AfterFail := listOutboxRecordsForUser(t, identity.store, u1.ID)[0]
	if r1AfterFail.PublishedAt != nil || r1AfterFail.Attempts != 1 || r1AfterFail.LastError == "" {
		t.Fatalf("r1 after failure = %+v", r1AfterFail)
	}
	if !r1AfterFail.NextAttemptAt.After(baseNow) {
		t.Fatalf("r1 next_attempt_at=%v should be after %v", r1AfterFail.NextAttemptAt, baseNow)
	}

	// Step 2: immediately process at same timestamp -> r2 succeeds despite r1 backoff.
	processed, err = identity.store.ProcessNextUserLifecycleOutbox(context.Background(), baseNow, pub.Publish)
	if !processed || err != nil {
		t.Fatalf("second process = (%v, %v), want (true, nil)", processed, err)
	}
	r2AfterSuccess := listOutboxRecordsForUser(t, identity.store, u2.ID)[0]
	if r2AfterSuccess.PublishedAt == nil || r2AfterSuccess.ID != r2ID {
		t.Fatalf("r2 should be published: %+v", r2AfterSuccess)
	}

	// Step 3: nothing else due at baseNow.
	processed, err = identity.store.ProcessNextUserLifecycleOutbox(context.Background(), baseNow, pub.Publish)
	if processed || err != nil {
		t.Fatalf("third process = (%v, %v), want (false, nil)", processed, err)
	}

	// Step 4: after retry delay expires, r1 succeeds and clears last_error.
	retryNow := r1AfterFail.NextAttemptAt.Add(time.Millisecond)
	processed, err = identity.store.ProcessNextUserLifecycleOutbox(context.Background(), retryNow, pub.Publish)
	if !processed || err != nil {
		t.Fatalf("retry process = (%v, %v), want (true, nil)", processed, err)
	}
	r1AfterRetry := listOutboxRecordsForUser(t, identity.store, u1.ID)[0]
	if r1AfterRetry.PublishedAt == nil || r1AfterRetry.LastError != "" {
		t.Fatalf("r1 after retry = %+v", r1AfterRetry)
	}

	// Step 5: cleanup deletes records published > 8 days ago, keeps recent records.
	if _, err := identity.store.db.Exec(`UPDATE user_lifecycle_outbox SET published_at=$2 WHERE id=$1`,
		r1ID, time.Now().UTC().Add(-9*24*time.Hour)); err != nil {
		t.Fatalf("backdate r1 published_at: %v", err)
	}
	deleted, err := identity.store.CleanupPublishedUserLifecycleOutbox(context.Background(), time.Now().UTC().Add(-userLifecyclePublishedRetain))
	if err != nil || deleted != 1 {
		t.Fatalf("cleanup = (%d, %v), want (1, nil)", deleted, err)
	}
	if got := listOutboxRecordsForUser(t, identity.store, u1.ID); len(got) != 0 {
		t.Fatalf("old published record should be deleted, got %+v", got)
	}
	if got := listOutboxRecordsForUser(t, identity.store, u2.ID); len(got) != 1 {
		t.Fatalf("recent published record should be retained, got %+v", got)
	}

	// Step 6: background worker wakes up on store notification and exits cleanly on ctx cancel.
	receivedCh := make(chan UserLifecycleOutboxRecord, 4)
	workerPub := &fakeUserLifecyclePublisher{
		onPublish: func(rec UserLifecycleOutboxRecord) {
			receivedCh <- rec
		},
	}
	workerCtx, cancel := context.WithCancel(context.Background())
	doneCh := make(chan struct{})
	go func() {
		defer close(doneCh)
		runUserLifecycleOutboxWorker(workerCtx, identity.store, workerPub, 50*time.Millisecond, time.Hour)
	}()

	u3, err := identity.store.CreateUser(User{Name: "实时推送", Email: "worker-3-" + randomDigits(8) + "@example.test"})
	if err != nil {
		t.Fatalf("create u3: %v", err)
	}
	select {
	case rec := <-receivedCh:
		if rec.UserID != u3.ID || rec.EventType != userEventCreated {
			t.Fatalf("unexpected worker published record: %+v", rec)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker to publish outbox event")
	}

	cancel()
	select {
	case <-doneCh:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for worker graceful shutdown")
	}
	workerPub.mu.Lock()
	closed := workerPub.closed
	workerPub.mu.Unlock()
	if !closed {
		t.Fatal("worker did not close publisher on shutdown")
	}
}

func TestRevokeUserSessionsAndSSOSessionsCleanBrowserSessions(t *testing.T) {
	identity, _, _ := newTestServer(t, Config{Issuer: "https://identity.revoke.test"})
	now := time.Now()

	target, err := identity.store.CreateUser(User{Name: "Target", Email: "revoke-target-" + randomDigits(8) + "@example.test"})
	if err != nil {
		t.Fatalf("create target: %v", err)
	}
	other, err := identity.store.CreateUser(User{Name: "Other", Email: "revoke-other-" + randomDigits(8) + "@example.test"})
	if err != nil {
		t.Fatalf("create other: %v", err)
	}

	// Other user's browser session must never be affected.
	otherBrowserID, err := identity.store.newBrowserSession(other.ID, time.Hour)
	if err != nil {
		t.Fatalf("other browser session: %v", err)
	}

	// Part A: RevokeSSOSessionsByUser cleans both indexed and legacy (unindexed) browser_session_v2 keys.
	indexedBrowserID, err := identity.store.newBrowserSession(target.ID, time.Hour)
	if err != nil {
		t.Fatalf("indexed browser session: %v", err)
	}
	legacySSOBrowserID := randomToken(32)
	if err := identity.store.redis.Set(context.Background(), identity.store.redisKey(browserSessionKeyKind, legacySSOBrowserID), target.ID, time.Hour).Err(); err != nil {
		t.Fatalf("seed legacy SSO browser session: %v", err)
	}
	ssoToken := randomToken(32)
	if err := identity.store.SaveSSOSession(ssoToken, SSOSession{
		BrowserSessionID: legacySSOBrowserID,
		UserID:           target.ID,
		IdentityProvider: "self",
		AuthTime:         now,
		CreatedAt:        now,
		LastUsedAt:       now,
		ExpiresAt:        now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("save SSO session: %v", err)
	}

	if err := identity.store.RevokeSSOSessionsByUser(target.ID); err != nil {
		t.Fatalf("RevokeSSOSessionsByUser: %v", err)
	}
	if err := identity.store.CheckBrowserSession(indexedBrowserID, target.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("indexed browser session survived RevokeSSOSessionsByUser: err=%v", err)
	}
	if err := identity.store.CheckBrowserSession(legacySSOBrowserID, target.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy SSO browser session survived RevokeSSOSessionsByUser: err=%v", err)
	}
	if err := identity.store.CheckBrowserSession(otherBrowserID, other.ID); err != nil {
		t.Fatalf("other user browser session affected by RevokeSSOSessionsByUser: %v", err)
	}

	// Part B: RevokeUserSessions cleans indexed and legacy refresh-token browser_session_v2 keys.
	indexedBrowserID2, err := identity.store.newBrowserSession(target.ID, time.Hour)
	if err != nil {
		t.Fatalf("indexed browser session 2: %v", err)
	}
	legacyRTBrowserID := randomToken(32)
	if err := identity.store.redis.Set(context.Background(), identity.store.redisKey(browserSessionKeyKind, legacyRTBrowserID), target.ID, time.Hour).Err(); err != nil {
		t.Fatalf("seed legacy RT browser session: %v", err)
	}
	_, refreshRecord := identity.newRefreshToken(testClientID, target.ID, []string{"openid"}, testClientID, "", now, "127.0.0.1", "test-agent")
	refreshRecord.BrowserSessionID = legacyRTBrowserID
	if err := identity.store.SaveRefreshToken(refreshRecord); err != nil {
		t.Fatalf("save refresh token: %v", err)
	}

	if err := identity.store.RevokeUserSessions(target.ID, time.Now()); err != nil {
		t.Fatalf("RevokeUserSessions: %v", err)
	}
	if err := identity.store.CheckBrowserSession(indexedBrowserID2, target.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("indexed browser session survived RevokeUserSessions: err=%v", err)
	}
	if err := identity.store.CheckBrowserSession(legacyRTBrowserID, target.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("legacy refresh-token browser session survived RevokeUserSessions: err=%v", err)
	}
	if err := identity.store.CheckBrowserSession(otherBrowserID, other.ID); err != nil {
		t.Fatalf("other user browser session affected by RevokeUserSessions: %v", err)
	}
}

func TestAdminDemotionRevokesSessionsBrowserSessionsAndPATs(t *testing.T) {
	testAdminAccessRemoval(t, map[string]bool{"is_admin": false}, userEventUpdated)
}

func TestAdminDisableRevokesSessionsBrowserSessionsAndPATs(t *testing.T) {
	testAdminAccessRemoval(t, map[string]bool{"disabled": true}, userEventDisabled)
}

func testAdminAccessRemoval(t *testing.T, patch map[string]bool, wantEvent string) {
	isolateTestDatabase(t)
	identity, server, _ := newTestServer(t, Config{Issuer: "https://identity.demote.test"},
		testClient(testClientID, testClientSecret, testClientRedirectURI),
	)

	operator, operatorToken := directInteractiveUserAccessToken(t, identity, true)
	target, targetAccessToken := directInteractiveUserAccessToken(t, identity, true)

	// Confirm the target currently holds working admin access.
	userJSON(t, http.MethodGet, server.URL+"/admin/users?limit=1", targetAccessToken, nil, http.StatusOK)

	// Attach a browser_session_v2, SSO session, refresh token, and PAT to target.
	now := time.Now()
	targetStoredToken, err := identity.store.AccessToken(targetAccessToken, now)
	if err != nil {
		t.Fatalf("read target access token: %v", err)
	}
	browserID := targetStoredToken.BrowserSessionID
	ssoToken := randomToken(32)
	if err := identity.store.SaveSSOSession(ssoToken, SSOSession{
		BrowserSessionID: browserID,
		UserID:           target.ID,
		IdentityProvider: "self",
		AuthTime:         now,
		CreatedAt:        now,
		LastUsedAt:       now,
		ExpiresAt:        now.Add(time.Hour),
	}); err != nil {
		t.Fatalf("save target SSO session: %v", err)
	}
	refreshPlain, refreshRecord := identity.newRefreshToken(testClientID, target.ID, []string{"openid", scopeAdminRead, scopeAdminWrite}, testClientID, targetStoredToken.SessionFamilyID, now, "127.0.0.1", "test-agent")
	refreshRecord.BrowserSessionID = browserID
	if err := identity.store.SaveRefreshToken(refreshRecord); err != nil {
		t.Fatalf("save target refresh token: %v", err)
	}

	patBody := userJSON(t, http.MethodPost, server.URL+"/admin/users/"+target.ID+"/personal-access-tokens", operatorToken, map[string]any{
		"name":            "admin-cli",
		"expires_in_days": 30,
		"admin_enabled":   true,
	}, http.StatusCreated)
	var createdPAT struct {
		ID    string `json:"id"`
		Token string `json:"token"`
	}
	if err := json.Unmarshal(patBody, &createdPAT); err != nil {
		t.Fatalf("decode created PAT: %v", err)
	}
	patExchanged := exchangePersonalAccessToken(t, server.URL, createdPAT.Token, "openid admin:read", http.StatusOK)
	userJSON(t, http.MethodGet, server.URL+"/admin/users?limit=1", patExchanged.AccessToken, nil, http.StatusOK)

	updatedBody := userJSON(t, http.MethodPatch, server.URL+"/admin/users/"+target.ID, operatorToken, patch, http.StatusOK)
	var updatedResp userResponse
	if err := json.Unmarshal(updatedBody, &updatedResp); err != nil {
		t.Fatalf("decode updated user: %v", err)
	}
	_, demoted := patch["is_admin"]
	if updatedResp.IsAdmin == demoted || updatedResp.Disabled != patch["disabled"] {
		t.Fatal("unexpected administrator flags after update")
	}
	assertAdminUpdateAudit(t, identity, operator.ID, target.ID, updatedResp.IsAdmin, updatedResp.Disabled)
	assertActiveAdmin(t, identity, server.URL, operator, operatorToken)

	// Old admin interactive access token must immediately fail.
	userJSON(t, http.MethodGet, server.URL+"/admin/users?limit=1", targetAccessToken, nil, http.StatusUnauthorized)
	if _, _, err := identity.authenticatedAccessToken(targetAccessToken, time.Now()); err == nil {
		t.Fatal("target admin access token remained active")
	}
	// Browser session and SSO session must be gone.
	if err := identity.store.CheckBrowserSession(browserID, target.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("target admin browser_session_v2 survived: err=%v", err)
	}
	if _, err := identity.store.SSOSession(ssoToken, time.Now()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("target admin SSO session survived: err=%v", err)
	}
	// Refresh token must no longer rotate.
	refreshResp, err := http.PostForm(server.URL+"/oauth2/token", url.Values{
		"grant_type":    {"refresh_token"},
		"client_id":     {testClientID},
		"client_secret": {testClientSecret},
		"refresh_token": {refreshPlain},
	})
	if err != nil {
		t.Fatalf("refresh request: %v", err)
	}
	defer refreshResp.Body.Close()
	if refreshResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("target admin refresh status = %d, want 400", refreshResp.StatusCode)
	}
	// PAT and PAT-exchanged access token must be revoked.
	userJSON(t, http.MethodGet, server.URL+"/admin/users?limit=1", patExchanged.AccessToken, nil, http.StatusUnauthorized)
	exchangePersonalAccessToken(t, server.URL, createdPAT.Token, "openid admin:read", http.StatusBadRequest)

	outboxRecords := listOutboxRecordsForUser(t, identity.store, target.ID)
	if len(outboxRecords) < 2 || outboxRecords[len(outboxRecords)-1].EventType != wantEvent {
		t.Fatalf("expected %s outbox record on admin update", wantEvent)
	}
}

func TestUserLifecycleOutboxNATSJetStreamIntegration(t *testing.T) {
	natsURL := strings.TrimSpace(os.Getenv("IDENTITY_TEST_NATS_URL"))
	if natsURL == "" {
		t.Skip("IDENTITY_TEST_NATS_URL is not set")
	}
	suffix := randomDigits(8)
	subject := "example-app.identity.user.changed.v1.test_" + suffix
	streamName := "IDENTITY_USER_TEST_" + suffix

	nc, err := nats.Connect(natsURL)
	if err != nil {
		t.Fatalf("connect test NATS: %v", err)
	}
	t.Cleanup(nc.Close)

	js, err := jetstream.New(nc)
	if err != nil {
		t.Fatalf("create JetStream context: %v", err)
	}
	ctx := context.Background()
	stream, err := js.CreateStream(ctx, jetstream.StreamConfig{
		Name:       streamName,
		Subjects:   []string{subject},
		Storage:    jetstream.MemoryStorage,
		Duplicates: 2 * time.Minute,
	})
	if err != nil {
		t.Fatalf("create test stream: %v", err)
	}
	t.Cleanup(func() {
		_ = js.DeleteStream(context.Background(), streamName)
	})

	identity, _, _ := newTestServer(t, Config{
		Issuer:            "https://identity.nats.test",
		EventBusURL:       natsURL,
		UserEventsSubject: subject,
	})
	if _, err := identity.store.db.Exec(`DELETE FROM user_lifecycle_outbox`); err != nil {
		t.Fatalf("clean outbox: %v", err)
	}

	workerCtx, cancel := context.WithCancel(ctx)
	identity.StartBackgroundTasks(workerCtx)
	t.Cleanup(cancel)

	created, err := identity.store.CreateUser(User{
		Name:  "JetStream 用户",
		Email: "js-user-" + randomDigits(8) + "@example.test",
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	consumer, err := stream.CreateOrUpdateConsumer(ctx, jetstream.ConsumerConfig{
		AckPolicy: jetstream.AckExplicitPolicy,
	})
	if err != nil {
		t.Fatalf("create consumer: %v", err)
	}
	batch, err := consumer.Fetch(1, jetstream.FetchMaxWait(5*time.Second))
	if err != nil {
		t.Fatalf("fetch message: %v", err)
	}
	var gotMsg jetstream.Msg
	for msg := range batch.Messages() {
		gotMsg = msg
		_ = msg.Ack()
	}
	if err := batch.Error(); err != nil {
		t.Fatalf("batch error: %v", err)
	}
	if gotMsg == nil {
		t.Fatal("expected user lifecycle message on JetStream")
	}

	var payload UserLifecycleEventPayload
	if err := json.Unmarshal(gotMsg.Data(), &payload); err != nil {
		t.Fatalf("unmarshal JetStream payload: %v", err)
	}
	if payload.SchemaVersion != 1 || payload.EventType != userEventCreated || payload.Issuer != "https://identity.nats.test" ||
		payload.Subject != created.Subject || payload.UserID != created.ID || payload.Name != "JetStream 用户" || payload.Disabled {
		t.Fatalf("unexpected JetStream payload: %+v", payload)
	}
	if gotMsg.Headers().Get(nats.MsgIdHdr) != payload.EventID {
		t.Fatalf("Nats-Msg-Id = %q, want %q", gotMsg.Headers().Get(nats.MsgIdHdr), payload.EventID)
	}

	// Republishing the same record must be deduplicated by JetStream via Nats-Msg-Id.
	pub := newNATSJetStreamUserLifecyclePublisher(natsURL, subject, "_INBOX.identity")
	defer pub.Close()
	rec := listOutboxRecordsForUser(t, identity.store, created.ID)[0]
	if err := pub.Publish(ctx, rec); err != nil {
		t.Fatalf("duplicate publish failed: %v", err)
	}
	info, err := stream.Info(ctx)
	if err != nil {
		t.Fatalf("stream info: %v", err)
	}
	if info.State.Msgs != 1 {
		t.Fatalf("stream message count after duplicate publish = %d, want 1", info.State.Msgs)
	}
}
