package app

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// A new authority namespace forces pre-sliding sessions to authenticate once.
// Old per-client grants must not silently retain their independent deadlines.
const (
	browserSessionKeyKind       = "browser_session_v2"
	browserSessionUserIndexKind = "browser_session_v2_user"
)

var (
	renewBrowserSessionScript = redis.NewScript(`
if redis.call('GET', KEYS[1]) == ARGV[1] then
	redis.call('PEXPIREAT', KEYS[1], ARGV[2])
	redis.call('SADD', KEYS[2], KEYS[1])
	redis.call('PEXPIREAT', KEYS[2], ARGV[2], 'NX')
	redis.call('PEXPIREAT', KEYS[2], ARGV[2], 'GT')
	return 1
end
return 0`)

	revokeBrowserSessionScript = redis.NewScript(`
local deleted = 0
if redis.call('GET', KEYS[1]) == ARGV[1] then
	deleted = redis.call('DEL', KEYS[1])
end
if KEYS[2] and KEYS[2] ~= '' then
	redis.call('SREM', KEYS[2], KEYS[1])
end
return deleted`)

	deleteOwnedKeyLua = `
if redis.call('GET', KEYS[1]) == ARGV[1] then
	return redis.call('DEL', KEYS[1])
end
return 0`
)

// Browser sessions own the revocation boundary shared by independent OAuth grants.
// The identifier is metadata, never a browser credential or authorization proof.
func (s *Store) CheckBrowserSession(id, userID string) error {
	if id == "" {
		return nil
	} // Older non-SSO grants retain their individual-session contract.
	owner, err := s.redis.Get(context.Background(), s.redisKey(browserSessionKeyKind, id)).Result()
	if errors.Is(err, redis.Nil) || (err == nil && owner != userID) {
		return ErrNotFound
	}
	return err
}

func (s *Store) newBrowserSession(userID string, ttl time.Duration) (string, error) {
	id := randomToken(32)
	ctx := context.Background()
	sessionKey := s.redisKey(browserSessionKeyKind, id)
	userIndexKey := s.redisKey(browserSessionUserIndexKind, userID)
	pipe := s.redis.Pipeline()
	pipe.Set(ctx, sessionKey, userID, ttl)
	if userID != "" {
		pipe.SAdd(ctx, userIndexKey, sessionKey)
		pipe.ExpireNX(ctx, userIndexKey, ttl)
		pipe.ExpireGT(ctx, userIndexKey, ttl)
	}
	_, err := pipe.Exec(ctx)
	return id, err
}

// Browser sessions own the idle deadline shared by all grants.
// Back-channel token refresh alone must not extend it.
func (s *Store) browserSessionTTL(id, userID string) (time.Duration, error) {
	if id == "" {
		return 0, ErrNotFound
	}
	script := redis.NewScript(`if redis.call('GET', KEYS[1]) == ARGV[1] then return redis.call('PTTL', KEYS[1]) end return -2`)
	millis, err := script.Run(context.Background(), s.redis, []string{s.redisKey(browserSessionKeyKind, id)}, userID).Int64()
	if err != nil {
		return 0, err
	}
	if millis <= 0 {
		return 0, ErrExpired
	}
	return time.Duration(millis) * time.Millisecond, nil
}

// A newly verified login can reset this deadline. Conditional expiry
// cannot recreate a session that a concurrent logout has already removed.
func (s *Store) renewBrowserSession(id, userID string, expiresAt time.Time) error {
	updated, err := renewBrowserSessionScript.Run(context.Background(), s.redis, []string{
		s.redisKey(browserSessionKeyKind, id),
		s.redisKey(browserSessionUserIndexKind, userID),
	}, userID, expiresAt.UnixMilli()).Int()
	if err != nil {
		return err
	}
	if updated == 0 {
		return ErrExpired
	}
	return nil
}

func (s *Store) revokeBrowserSession(id, userID string) error {
	if id == "" {
		return nil
	}
	// Delete the authority first: all access tokens and in-flight refresh results fail closed.
	keys := []string{s.redisKey(browserSessionKeyKind, id)}
	if userID != "" {
		keys = append(keys, s.redisKey(browserSessionUserIndexKind, userID))
	}
	if err := revokeBrowserSessionScript.Run(context.Background(), s.redis, keys, userID).Err(); err != nil {
		return err
	}
	_, err := s.db.Exec(`UPDATE refresh_tokens SET revoked_at=NOW() WHERE browser_session_id=$1 AND user_id=$2 AND revoked_at IS NULL`, id, userID)
	return err
}

func (s *Store) revokeBrowserSessionsByUser(userID string, extraBrowserSessionIDs ...string) error {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil
	}
	ctx := context.Background()
	userIndexKey := s.redisKey(browserSessionUserIndexKind, userID)
	indexedKeys, err := s.redis.SMembers(ctx, userIndexKey).Result()
	if err != nil {
		return err
	}
	seen := make(map[string]struct{}, len(indexedKeys)+len(extraBrowserSessionIDs))
	sessionKeys := make([]string, 0, len(indexedKeys)+len(extraBrowserSessionIDs))
	for _, key := range indexedKeys {
		key = strings.TrimSpace(key)
		if key == "" {
			continue
		}
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		sessionKeys = append(sessionKeys, key)
	}
	for _, id := range extraBrowserSessionIDs {
		id = strings.TrimSpace(id)
		if id == "" {
			continue
		}
		key := s.redisKey(browserSessionKeyKind, id)
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		sessionKeys = append(sessionKeys, key)
	}
	pipe := s.redis.Pipeline()
	for _, key := range sessionKeys {
		pipe.Eval(ctx, deleteOwnedKeyLua, []string{key}, userID)
	}
	pipe.Del(ctx, userIndexKey)
	_, err = pipe.Exec(ctx)
	return err
}

// A rotated cookie still identifies the browser to be ended. It is accepted
// only for revocation, never for restoring SSO or issuing new tokens.
func (s *Store) revokeAccountBrowserSession(token, clientID string, now time.Time) error {
	var id, userID string
	err := s.db.QueryRow(`SELECT browser_session_id, user_id FROM refresh_tokens
		WHERE token_hash=$1 AND client_id=$2 AND expires_at>$3 AND family_expires_at>$3`,
		tokenHash(token), clientID, now).Scan(&id, &userID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	return s.revokeBrowserSession(id, userID)
}

func (a *App) logoutBrowserOriginAllowed(r *http.Request) bool {
	origin := strings.TrimSpace(r.Header.Get("Origin"))
	return origin != "" && (origin == originForURL(a.config.Issuer) || origin == originForURL(a.config.AccountFrontendURL) || a.store.IsPublicClientRedirectOrigin(origin))
}
