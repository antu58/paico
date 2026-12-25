package app

import (
	"context"
	"database/sql"
	"errors"
	"time"
)

const personalAccessTokenSelectColumns = `id, user_id, name, token_hash, token_prefix, admin_enabled,
	expires_at, revoked_at, last_used_at, last_used_ip, last_used_user_agent,
	COALESCE(created_by_user_id, ''), created_at`

func (s *Store) CreatePersonalAccessToken(token PersonalAccessToken) error {
	_, err := s.db.Exec(`INSERT INTO personal_access_tokens
		(id, user_id, name, token_hash, token_prefix, admin_enabled, expires_at, revoked_at,
		 last_used_at, last_used_ip, last_used_user_agent, created_by_user_id, created_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,NULLIF($12,''),$13)`,
		token.ID, token.UserID, token.Name, token.TokenHash, token.TokenPrefix, token.AdminEnabled,
		token.ExpiresAt, token.RevokedAt, token.LastUsedAt, token.LastUsedIP,
		token.LastUsedUserAgent, token.CreatedByUserID, token.CreatedAt)
	return err
}

func (s *Store) PersonalAccessTokensByUser(userID string) ([]PersonalAccessToken, error) {
	rows, err := s.db.Query(`SELECT `+personalAccessTokenSelectColumns+`
		FROM personal_access_tokens
		WHERE user_id=$1 AND revoked_at IS NULL
		ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	tokens := make([]PersonalAccessToken, 0)
	for rows.Next() {
		token, err := scanPersonalAccessToken(rows)
		if err != nil {
			return nil, err
		}
		tokens = append(tokens, token)
	}
	return tokens, rows.Err()
}

func (s *Store) PersonalAccessToken(id string) (PersonalAccessToken, error) {
	token, err := scanPersonalAccessToken(s.db.QueryRow(`SELECT `+personalAccessTokenSelectColumns+`
		FROM personal_access_tokens WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return PersonalAccessToken{}, ErrNotFound
	}
	return token, err
}

func (s *Store) UsePersonalAccessToken(plain string, now time.Time, ipAddress, userAgent string) (PersonalAccessToken, error) {
	token, err := scanPersonalAccessToken(s.db.QueryRow(`SELECT `+personalAccessTokenSelectColumns+`
		FROM personal_access_tokens WHERE token_hash=$1`, tokenHash(plain)))
	if errors.Is(err, sql.ErrNoRows) {
		return PersonalAccessToken{}, ErrNotFound
	}
	if err != nil {
		return PersonalAccessToken{}, err
	}
	if token.RevokedAt != nil {
		return PersonalAccessToken{}, ErrNotFound
	}
	if token.ExpiresAt != nil && !now.Before(*token.ExpiresAt) {
		return PersonalAccessToken{}, ErrExpired
	}

	result, err := s.db.Exec(`UPDATE personal_access_tokens
		SET last_used_at=$2, last_used_ip=$3, last_used_user_agent=$4
		WHERE id=$1 AND revoked_at IS NULL`, token.ID, now,
		sanitizeLogField(ipAddress, 128), sanitizeLogField(userAgent, 512))
	if err != nil {
		return PersonalAccessToken{}, err
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return PersonalAccessToken{}, err
	}
	if updated != 1 {
		return PersonalAccessToken{}, ErrNotFound
	}
	token.LastUsedAt = &now
	token.LastUsedIP = sanitizeLogField(ipAddress, 128)
	token.LastUsedUserAgent = sanitizeLogField(userAgent, 512)
	return token, nil
}

func (s *Store) RevokePersonalAccessToken(userID, tokenID string, now time.Time) (PersonalAccessToken, error) {
	token, err := scanPersonalAccessToken(s.db.QueryRow(`UPDATE personal_access_tokens
		SET revoked_at=$3
		WHERE id=$1 AND user_id=$2 AND revoked_at IS NULL
		RETURNING `+personalAccessTokenSelectColumns, tokenID, userID, now))
	if errors.Is(err, sql.ErrNoRows) {
		return PersonalAccessToken{}, ErrNotFound
	}
	if err != nil {
		return PersonalAccessToken{}, err
	}
	if err := s.RevokeAccessTokensForCredential(token.ID); err != nil {
		return PersonalAccessToken{}, err
	}
	return token, nil
}

func (s *Store) RevokePersonalAccessTokensByUser(userID string, now time.Time) error {
	return s.revokePersonalAccessTokensByUser(s.db, userID, now)
}

func (s *Store) revokePersonalAccessTokensByUser(db revocationDB, userID string, now time.Time) error {
	rows, err := db.Query(`UPDATE personal_access_tokens SET revoked_at=$2
		WHERE user_id=$1 AND revoked_at IS NULL RETURNING id`, userID, now)
	if err != nil {
		return err
	}
	var credentialIDs []string
	for rows.Next() {
		var credentialID string
		if err := rows.Scan(&credentialID); err != nil {
			_ = rows.Close()
			return err
		}
		credentialIDs = append(credentialIDs, credentialID)
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for _, credentialID := range credentialIDs {
		if err := s.RevokeAccessTokensForCredential(credentialID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) RevokeAccessTokensForCredential(credentialID string) error {
	ctx := context.Background()
	indexKey := s.accessTokenCredentialIndexKey(credentialID)
	tokenKeys, err := s.redis.SMembers(ctx, indexKey).Result()
	if err != nil {
		return err
	}
	keys := append(tokenKeys, indexKey)
	return s.redis.Del(ctx, keys...).Err()
}

func (s *Store) accessTokenCredentialIndexKey(credentialID string) string {
	return s.redisKey("access_token_credential", credentialID)
}

func scanPersonalAccessToken(row scanner) (PersonalAccessToken, error) {
	var token PersonalAccessToken
	err := row.Scan(&token.ID, &token.UserID, &token.Name, &token.TokenHash, &token.TokenPrefix,
		&token.AdminEnabled, &token.ExpiresAt, &token.RevokedAt, &token.LastUsedAt,
		&token.LastUsedIP, &token.LastUsedUserAgent, &token.CreatedByUserID, &token.CreatedAt)
	return token, err
}
