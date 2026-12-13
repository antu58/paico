package app

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"testing"
	"time"
)

func TestSaveAccessTokenUsesExpireGTOnIndexes(t *testing.T) {
	config := testConfig(t, Config{Issuer: "http://access-token-expire-gt.test"}).withDefaults()
	store, err := NewStore(config)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	defer store.Close()

	now := time.Now()
	userID := "usr_gt_" + randomToken(8)
	familyID := "fam_gt_" + randomToken(8)
	credentialID := "cc_gt_" + randomToken(8)

	// Save a longer-lived access token first.
	longToken := AccessToken{
		Token:           "at_long_" + randomToken(16),
		JTI:             "jti_long_" + randomToken(8),
		UserID:          userID,
		ClientID:        testClientID,
		Scope:           []string{"openid"},
		Audience:        testClientID,
		SessionFamilyID: familyID,
		CredentialID:    credentialID,
		ExpiresAt:       now.Add(15 * time.Minute),
	}
	if err := store.SaveAccessToken(longToken); err != nil {
		t.Fatalf("SaveAccessToken(long): %v", err)
	}

	// Save a much shorter-lived access token into the same session & credential index sets.
	shortToken := AccessToken{
		Token:           "at_short_" + randomToken(16),
		JTI:             "jti_short_" + randomToken(8),
		UserID:          userID,
		ClientID:        testClientID,
		Scope:           []string{"openid"},
		Audience:        testClientID,
		SessionFamilyID: familyID,
		CredentialID:    credentialID,
		ExpiresAt:       now.Add(30 * time.Second),
	}
	if err := store.SaveAccessToken(shortToken); err != nil {
		t.Fatalf("SaveAccessToken(short): %v", err)
	}

	ctx := context.Background()
	sessionIdxKey := store.accessTokenSessionIndexKey(userID, familyID)
	credIdxKey := store.accessTokenCredentialIndexKey(credentialID)

	sessionTTL, err := store.redis.TTL(ctx, sessionIdxKey).Result()
	if err != nil {
		t.Fatalf("session index TTL: %v", err)
	}
	if sessionTTL < 10*time.Minute {
		t.Fatalf("session index TTL shrunk to %v, want >= 10m", sessionTTL)
	}

	credTTL, err := store.redis.TTL(ctx, credIdxKey).Result()
	if err != nil {
		t.Fatalf("credential index TTL: %v", err)
	}
	if credTTL < 10*time.Minute {
		t.Fatalf("credential index TTL shrunk to %v, want >= 10m", credTTL)
	}

	// Saving an even longer-lived token should extend the index TTL forward via ExpireGT.
	longerToken := AccessToken{
		Token:           "at_longer_" + randomToken(16),
		JTI:             "jti_longer_" + randomToken(8),
		UserID:          userID,
		ClientID:        testClientID,
		Scope:           []string{"openid"},
		Audience:        testClientID,
		SessionFamilyID: familyID,
		CredentialID:    credentialID,
		ExpiresAt:       now.Add(30 * time.Minute),
	}
	if err := store.SaveAccessToken(longerToken); err != nil {
		t.Fatalf("SaveAccessToken(longer): %v", err)
	}
	extendedSessionTTL, err := store.redis.TTL(ctx, sessionIdxKey).Result()
	if err != nil {
		t.Fatalf("extended session index TTL: %v", err)
	}
	if extendedSessionTTL < 25*time.Minute {
		t.Fatalf("session index TTL did not extend: got %v, want >= 25m", extendedSessionTTL)
	}
	extendedCredTTL, err := store.redis.TTL(ctx, credIdxKey).Result()
	if err != nil {
		t.Fatalf("extended credential index TTL: %v", err)
	}
	if extendedCredTTL < 25*time.Minute {
		t.Fatalf("credential index TTL did not extend: got %v, want >= 25m", extendedCredTTL)
	}
}

func TestSigningKeyManagerCacheHitUnknownKIDAndConcurrentReads(t *testing.T) {
	config := testConfig(t, Config{Issuer: "http://signing-cache.test"}).withDefaults()
	store, err := NewStore(config)
	if err != nil {
		t.Fatalf("NewStore() error = %v", err)
	}
	defer store.Close()

	var mu sync.Mutex
	fakeNow := time.Now().UTC()
	nowFunc := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return fakeNow
	}

	readerKeys, err := NewSigningKeyManager(store, "sk_cache_"+randomToken(6), config.SigningKeyTTL, config.SigningKeyRetiringTTL, config.SigningKeyEncryptionKey)
	if err != nil {
		t.Fatalf("reader NewSigningKeyManager() error = %v", err)
	}
	readerKeys.nowFunc = nowFunc
	readerKeys.mu.Lock()
	readerKeys.loadedAt = fakeNow
	readerKeys.mu.Unlock()

	peerKeys, err := NewSigningKeyManager(store, "sk_peer_"+randomToken(6), config.SigningKeyTTL, config.SigningKeyRetiringTTL, config.SigningKeyEncryptionKey)
	if err != nil {
		t.Fatalf("peer NewSigningKeyManager() error = %v", err)
	}

	active, err := readerKeys.ActiveKey(nowFunc())
	if err != nil {
		t.Fatalf("ActiveKey() error = %v", err)
	}
	initialReloads, initialDecrypts := readerKeys.cacheStats()

	// Concurrent reads within cache TTL must be pure in-memory RLock hits with zero DB reloads or decrypts.
	var wg sync.WaitGroup
	errCh := make(chan error, 64)
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			now := nowFunc()
			if _, err := readerKeys.VerificationKey(active.KID, now); err != nil {
				errCh <- err
				return
			}
			if _, err := readerKeys.ActiveKey(now); err != nil {
				errCh <- err
				return
			}
			if len(readerKeys.PublicKeys(now)) == 0 {
				errCh <- ErrNotFound
			}
		}()
	}
	wg.Wait()
	close(errCh)
	for err := range errCh {
		t.Fatalf("concurrent cache read failed: %v", err)
	}

	afterHitReloads, afterHitDecrypts := readerKeys.cacheStats()
	if afterHitReloads != initialReloads {
		t.Fatalf("cache reloads during TTL = %d, want %d (no DB reload on cache hit)", afterHitReloads, initialReloads)
	}
	if afterHitDecrypts != initialDecrypts {
		t.Fatalf("decryptions during TTL = %d, want %d", afterHitDecrypts, initialDecrypts)
	}

	// Peer rotates a brand-new key; unknown kid triggers immediate reload even before TTL expires.
	rotated, err := peerKeys.Rotate("", nowFunc())
	if err != nil {
		t.Fatalf("peer Rotate() error = %v", err)
	}
	pub, err := readerKeys.VerificationKey(rotated.KID, nowFunc())
	if err != nil || pub == nil {
		t.Fatalf("VerificationKey(peer rotated kid) = %v, err = %v", pub, err)
	}
	afterUnknownReloads, afterUnknownDecrypts := readerKeys.cacheStats()
	if afterUnknownReloads != initialReloads+1 {
		t.Fatalf("reloads after unknown kid = %d, want %d", afterUnknownReloads, initialReloads+1)
	}
	if afterUnknownDecrypts != initialDecrypts+1 {
		t.Fatalf("decrypts after unknown kid = %d, want %d (only newly added key should be decrypted)", afterUnknownDecrypts, initialDecrypts+1)
	}

	// Advance clock past cache TTL: reload occurs, but unchanged keys are NOT re-decrypted.
	mu.Lock()
	fakeNow = fakeNow.Add(defaultSigningKeyCacheTTL + time.Second)
	mu.Unlock()
	if _, err := readerKeys.VerificationKey(rotated.KID, nowFunc()); err != nil {
		t.Fatalf("VerificationKey after TTL expiry: %v", err)
	}
	afterTTLReloads, afterTTLDecrypts := readerKeys.cacheStats()
	if afterTTLReloads != afterUnknownReloads+1 {
		t.Fatalf("reloads after TTL expiry = %d, want %d", afterTTLReloads, afterUnknownReloads+1)
	}
	if afterTTLDecrypts != afterUnknownDecrypts {
		t.Fatalf("unchanged keys were re-decrypted on TTL reload: got %d, want %d", afterTTLDecrypts, afterUnknownDecrypts)
	}
}

func TestUseOAuthClientCredentialThrottlesLastUsedAtWrites(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://credential-throttle.test"})
	_, adminToken := directInteractiveUserAccessToken(t, identity, true)
	resource := "https://throttle.example.test/api"

	body := userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id":               "throttle-rs-" + randomDigits(8),
		"client_role":             clientRoleResource,
		"name":                    "Throttle Resource Server",
		"introspection_resources": []string{resource},
		"token_endpoint_auth_methods": []string{
			clientAuthMethodBasic,
		},
	}, http.StatusCreated)
	var rs clientResponse
	if err := json.Unmarshal(body, &rs); err != nil {
		t.Fatalf("decode resource server: %v", err)
	}

	secret := rs.InitialCredential.ClientSecret
	credID := rs.InitialCredential.ID
	t0 := time.Now().UTC().Truncate(time.Second)

	// First use writes last_used_at and last_used_ip.
	if _, err := identity.store.UseOAuthClientCredential(rs.ClientID, secret, "192.0.2.1", "agent-1", t0); err != nil {
		t.Fatalf("first UseOAuthClientCredential: %v", err)
	}
	stored, err := identity.store.OAuthClientCredential(credID)
	if err != nil || stored.LastUsedAt == nil || stored.LastUsedIP != "192.0.2.1" {
		t.Fatalf("after first use: cred=%#v err=%v", stored, err)
	}
	firstTouch := *stored.LastUsedAt

	// Second use within 60s succeeds without executing a DB UPDATE.
	t1 := t0.Add(30 * time.Second)
	if _, err := identity.store.UseOAuthClientCredential(rs.ClientID, secret, "192.0.2.2", "agent-2", t1); err != nil {
		t.Fatalf("second UseOAuthClientCredential within throttle window: %v", err)
	}
	storedAfterThrottled, err := identity.store.OAuthClientCredential(credID)
	if err != nil {
		t.Fatalf("OAuthClientCredential after throttled call: %v", err)
	}
	if storedAfterThrottled.LastUsedIP != "192.0.2.1" || !storedAfterThrottled.LastUsedAt.Equal(firstTouch) {
		t.Fatalf("expected DB write to be throttled within 60s: got ip=%q last_used_at=%v, want ip=192.0.2.1 last_used_at=%v",
			storedAfterThrottled.LastUsedIP, storedAfterThrottled.LastUsedAt, firstTouch)
	}

	// Third use after 60s writes the refreshed last_used_at and last_used_ip.
	t2 := t0.Add(61 * time.Second)
	if _, err := identity.store.UseOAuthClientCredential(rs.ClientID, secret, "192.0.2.3", "agent-3", t2); err != nil {
		t.Fatalf("third UseOAuthClientCredential after throttle window: %v", err)
	}
	storedAfterWindow, err := identity.store.OAuthClientCredential(credID)
	if err != nil {
		t.Fatalf("OAuthClientCredential after throttle window: %v", err)
	}
	if storedAfterWindow.LastUsedIP != "192.0.2.3" || !storedAfterWindow.LastUsedAt.After(firstTouch) {
		t.Fatalf("expected DB write after 60s window: got ip=%q last_used_at=%v", storedAfterWindow.LastUsedIP, storedAfterWindow.LastUsedAt)
	}

	// Revocation takes effect immediately even within the 60s throttle window.
	if _, err := identity.store.RevokeOAuthClientCredential(rs.ClientID, credID, t2.Add(5*time.Second)); err != nil {
		t.Fatalf("RevokeOAuthClientCredential: %v", err)
	}
	if _, err := identity.store.UseOAuthClientCredential(rs.ClientID, secret, "192.0.2.4", "agent-4", t2.Add(10*time.Second)); err == nil {
		t.Fatal("revoked credential must be rejected immediately even inside throttle window")
	}
}

func TestEnsureBootstrapOAuthClientCredential365DaysAndAutoRenewal(t *testing.T) {
	identity, server, _ := newTestServer(t, Config{Issuer: "http://bootstrap-renew.test"})
	_, adminToken := directInteractiveUserAccessToken(t, identity, true)
	resource := "https://renew.example.test/api"

	body := userJSON(t, http.MethodPost, server.URL+"/admin/clients", adminToken, map[string]any{
		"client_id":               "bootstrap-renew-rs-" + randomDigits(8),
		"client_role":             clientRoleResource,
		"name":                    "Bootstrap Renew Resource Server",
		"introspection_resources": []string{resource},
		"token_endpoint_auth_methods": []string{
			clientAuthMethodBasic,
		},
	}, http.StatusCreated)
	var rs clientResponse
	if err := json.Unmarshal(body, &rs); err != nil {
		t.Fatalf("decode resource server: %v", err)
	}

	bootstrapSecret := "bootstrap-renew-secret-1234567890"
	now := time.Now().UTC().Truncate(time.Second)

	// 1. Creation sets 365-day expiry.
	action, err := identity.store.EnsureBootstrapOAuthClientCredential(rs.ClientID, bootstrapSecret, now)
	if err != nil || action != "created" {
		t.Fatalf("initial EnsureBootstrapOAuthClientCredential = %q, err=%v", action, err)
	}
	credID := bootstrapOAuthClientCredentialID(rs.ClientID, bootstrapSecret)
	cred, err := identity.store.OAuthClientCredential(credID)
	if err != nil || cred.ExpiresAt == nil {
		t.Fatalf("lookup bootstrap credential: cred=%#v err=%v", cred, err)
	}
	if !cred.ExpiresAt.After(now.Add(364*24*time.Hour)) || cred.ExpiresAt.After(now.Add(366*24*time.Hour)) {
		t.Fatalf("initial bootstrap expires_at = %v, want ~365 days from %v", cred.ExpiresAt, now)
	}

	// 2. Re-running while > 30 days remain is unchanged.
	action, err = identity.store.EnsureBootstrapOAuthClientCredential(rs.ClientID, bootstrapSecret, now.Add(10*24*time.Hour))
	if err != nil || action != "unchanged" {
		t.Fatalf("re-run with >30d remaining = %q, err=%v", action, err)
	}

	// 3. Re-running when expiring within 30 days renews to now + 365 days.
	expiringSoon := now.Add(15 * 24 * time.Hour)
	if _, err := identity.store.db.Exec(`UPDATE oauth_client_credentials SET expires_at=$2 WHERE id=$1`, credID, expiringSoon); err != nil {
		t.Fatalf("set expiring soon: %v", err)
	}
	action, err = identity.store.EnsureBootstrapOAuthClientCredential(rs.ClientID, bootstrapSecret, now)
	if err != nil || action != "renewed" {
		t.Fatalf("re-run within 30d window = %q, err=%v", action, err)
	}
	cred, err = identity.store.OAuthClientCredential(credID)
	if err != nil || cred.ExpiresAt == nil || !cred.ExpiresAt.After(now.Add(364*24*time.Hour)) {
		t.Fatalf("renewed expires_at = %v, want ~365d from %v", cred.ExpiresAt, now)
	}

	// 4. Re-running when already expired (simulating legacy 90-day expiry) self-heals to now + 365 days.
	expiredAt := now.Add(-24 * time.Hour)
	if _, err := identity.store.db.Exec(`UPDATE oauth_client_credentials SET expires_at=$2 WHERE id=$1`, credID, expiredAt); err != nil {
		t.Fatalf("set expired: %v", err)
	}
	if _, err := identity.store.UseOAuthClientCredential(rs.ClientID, bootstrapSecret, "192.0.2.1", "test", now); err == nil {
		t.Fatal("expired bootstrap credential should fail auth before renewal")
	}
	action, err = identity.store.EnsureBootstrapOAuthClientCredential(rs.ClientID, bootstrapSecret, now)
	if err != nil || action != "renewed" {
		t.Fatalf("re-run after expiry = %q, err=%v", action, err)
	}
	if _, err := identity.store.UseOAuthClientCredential(rs.ClientID, bootstrapSecret, "192.0.2.1", "test", now); err != nil {
		t.Fatalf("bootstrap credential should work immediately after self-healing renewal: %v", err)
	}

	// 5. Manually revoked bootstrap credential is NEVER resurrected or renewed.
	if _, err := identity.store.RevokeOAuthClientCredential(rs.ClientID, credID, now); err != nil {
		t.Fatalf("revoke bootstrap credential: %v", err)
	}
	if _, err := identity.store.db.Exec(`UPDATE oauth_client_credentials SET expires_at=$2 WHERE id=$1`, credID, expiredAt); err != nil {
		t.Fatalf("expire revoked credential: %v", err)
	}
	action, err = identity.store.EnsureBootstrapOAuthClientCredential(rs.ClientID, bootstrapSecret, now)
	if err != nil || action != "unchanged" {
		t.Fatalf("re-run after manual revoke = %q, err=%v", action, err)
	}
	if _, err := identity.store.UseOAuthClientCredential(rs.ClientID, bootstrapSecret, "192.0.2.1", "test", now); err == nil {
		t.Fatal("revoked bootstrap credential must remain unauthorized after bootstrap re-run")
	}
}

func TestDBPoolConfigAppliedToStore(t *testing.T) {
	defaultCfg := testConfig(t, Config{Issuer: "http://pool-default.test"}).withDefaults()
	defaultStore, err := NewStore(defaultCfg)
	if err != nil {
		t.Fatalf("NewStore(default): %v", err)
	}
	defer defaultStore.Close()
	if got := defaultStore.db.Stats().MaxOpenConnections; got != 30 {
		t.Fatalf("default MaxOpenConnections = %d, want 30", got)
	}

	customCfg := testConfig(t, Config{
		Issuer:               "http://pool-custom.test",
		DatabaseMaxOpenConns: 45,
		DatabaseMaxIdleConns: 12,
	}).withDefaults()
	customStore, err := NewStore(customCfg)
	if err != nil {
		t.Fatalf("NewStore(custom): %v", err)
	}
	defer customStore.Close()
	if got := customStore.db.Stats().MaxOpenConnections; got != 45 {
		t.Fatalf("custom MaxOpenConnections = %d, want 45", got)
	}
}

func TestDeleteExpiredRefreshTokensAndBackgroundWorker(t *testing.T) {
	config := testConfig(t, Config{Issuer: "http://rt-cleanup.test"}).withDefaults()
	store, err := NewStore(config)
	if err != nil {
		t.Fatalf("NewStore(): %v", err)
	}
	defer store.Close()

	now := time.Now().UTC()
	user, err := store.CreateUser(User{
		Name:      "Cleanup User",
		Email:     "rt-cleanup-" + randomDigits(8) + "@example.com",
		CreatedAt: now,
	})
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}

	insertToken := func(id string, expiresAt time.Time) {
		t.Helper()
		err := store.SaveRefreshToken(RefreshToken{
			ID:              id,
			FamilyID:        "fam_" + id,
			TokenHash:       tokenHash("plain_" + id + "_" + randomToken(8)),
			UserID:          user.ID,
			ClientID:        testClientID,
			Scope:           []string{"openid"},
			Audience:        testClientID,
			ExpiresAt:       expiresAt,
			FamilyExpiresAt: expiresAt,
			CreatedAt:       expiresAt.Add(-time.Hour),
		})
		if err != nil {
			t.Fatalf("SaveRefreshToken(%s): %v", id, err)
		}
	}

	// 3 tokens expired > 7 days ago, 1 expired 2 days ago (within retention), 1 active.
	old1 := "rt_old1_" + randomToken(6)
	old2 := "rt_old2_" + randomToken(6)
	old3 := "rt_old3_" + randomToken(6)
	recentExpired := "rt_recent_" + randomToken(6)
	activeID := "rt_active_" + randomToken(6)

	insertToken(old1, now.Add(-10*24*time.Hour))
	insertToken(old2, now.Add(-9*24*time.Hour))
	insertToken(old3, now.Add(-8*24*time.Hour))
	insertToken(recentExpired, now.Add(-2*24*time.Hour))
	insertToken(activeID, now.Add(24*time.Hour))

	ctx := context.Background()
	cutoff := now.Add(-refreshTokenCleanupRetention)

	// Batch size 2 deletes at most 2 rows in one call.
	deletedBatch1, err := store.DeleteExpiredRefreshTokens(ctx, cutoff, 2)
	if err != nil {
		t.Fatalf("DeleteExpiredRefreshTokens batch 1: %v", err)
	}
	if deletedBatch1 != 2 {
		t.Fatalf("batch 1 deleted = %d, want 2", deletedBatch1)
	}

	// Background worker drains the remaining expired row on startup and exits cleanly on cancel.
	workerCtx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	go func() {
		defer close(done)
		runRefreshTokenCleanupWorker(workerCtx, store, 20*time.Millisecond, refreshTokenCleanupRetention, 2)
	}()

	deadline := time.Now().Add(3 * time.Second)
	for {
		var remainingOld int
		if err := store.db.QueryRow(`SELECT count(*) FROM refresh_tokens WHERE id IN ($1,$2,$3)`, old1, old2, old3).Scan(&remainingOld); err != nil {
			t.Fatalf("count remaining old tokens: %v", err)
		}
		if remainingOld == 0 {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			<-done
			t.Fatalf("timed out waiting for worker to clean expired refresh tokens; remaining=%d", remainingOld)
		}
		time.Sleep(15 * time.Millisecond)
	}

	cancel()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("refresh token cleanup worker did not exit cleanly after context cancellation")
	}

	// Recently expired and active tokens must remain intact.
	var preserved int
	if err := store.db.QueryRow(`SELECT count(*) FROM refresh_tokens WHERE id IN ($1,$2)`, recentExpired, activeID).Scan(&preserved); err != nil {
		t.Fatalf("count preserved tokens: %v", err)
	}
	if preserved != 2 {
		t.Fatalf("preserved tokens = %d, want 2", preserved)
	}
}

func TestMigration000011PerformanceIndexesExist(t *testing.T) {
	config := testConfig(t, Config{Issuer: "http://indexes.test"}).withDefaults()
	store, err := NewStore(config)
	if err != nil {
		t.Fatalf("NewStore(): %v", err)
	}
	defer store.Close()

	wantIndexes := []string{
		"idx_external_identities_user_id",
		"idx_contact_changes_user_id",
		"idx_users_created_at_id",
		"idx_refresh_tokens_expires_at",
	}
	for _, indexName := range wantIndexes {
		var exists bool
		err := store.db.QueryRow(`SELECT EXISTS (
			SELECT 1 FROM pg_indexes
			WHERE schemaname = current_schema() AND indexname = $1
		)`, indexName).Scan(&exists)
		if err != nil {
			t.Fatalf("query pg_indexes for %s: %v", indexName, err)
		}
		if !exists {
			t.Fatalf("expected index %q to exist after migration 000011", indexName)
		}
	}
}
