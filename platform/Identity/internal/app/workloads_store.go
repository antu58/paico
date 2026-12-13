package app

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"errors"
	"strings"
	"time"
)

const (
	workloadSelectColumns                = `id,subject,name,description,disabled,COALESCE(created_by_user_id,''),created_at,updated_at`
	oauthClientCredentialSelectColumns   = `id,client_id,name,secret_hash,secret_prefix,expires_at,revoked_at,last_used_at,last_used_ip,last_used_user_agent,COALESCE(created_by_user_id,''),created_at`
	bootstrapClientCredentialDays        = 365
	bootstrapClientCredentialRenewWindow = 30 * 24 * time.Hour
	defaultCredentialTouchMinInterval    = 60 * time.Second
)

var ErrWorkloadInUse = errors.New("workload has client registrations; delete them first")

func (s *Store) CreateClientWithCredential(client Client, credential OAuthClientCredential) error {
	if clientRole(client) == clientRoleInteractive || credential.ClientID != client.ID || credential.SecretHash == "" {
		return errors.New("machine client and initial credential are required")
	}
	tx, err := s.db.BeginTx(context.Background(), nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	_, err = tx.Exec(`INSERT INTO clients
		(id, secret, name, workload_id, redirect_uris, allowed_scopes, grant_types, allowed_resources, introspection_resources, allowed_login_ways, default_identity_provider, token_endpoint_auth_methods, disabled, created_at, updated_at)
		VALUES ($1,'',$2,NULLIF($3,''),$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14)`,
		client.ID, client.Name, client.WorkloadID, mustStringArrayJSON(client.RedirectURIs), mustStringArrayJSON(client.AllowedScopes),
		mustStringArrayJSON(client.GrantTypes), mustStringArrayJSON(client.AllowedResources), mustStringArrayJSON(client.IntrospectionResources),
		mustStringArrayJSON(client.AllowedLoginWays), client.DefaultIdentityProvider, mustStringArrayJSON(client.TokenEndpointAuthMethods),
		client.Disabled, client.CreatedAt, client.UpdatedAt)
	if err != nil {
		return clientInsertError(err)
	}
	_, err = tx.Exec(`INSERT INTO oauth_client_credentials
		(id,client_id,name,secret_hash,secret_prefix,expires_at,created_by_user_id,created_at)
		VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8)`, credential.ID, credential.ClientID, credential.Name,
		credential.SecretHash, credential.SecretPrefix, credential.ExpiresAt, credential.CreatedByUserID, credential.CreatedAt)
	if err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Workloads() ([]WorkloadIdentity, error) {
	rows, err := s.db.Query(`SELECT ` + workloadSelectColumns + ` FROM workload_identities ORDER BY name,id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]WorkloadIdentity, 0)
	for rows.Next() {
		workload, err := scanWorkload(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, workload)
	}
	return result, rows.Err()
}

func (s *Store) Workload(id string) (WorkloadIdentity, error) {
	workload, err := scanWorkload(s.db.QueryRow(`SELECT `+workloadSelectColumns+` FROM workload_identities WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkloadIdentity{}, ErrNotFound
	}
	return workload, err
}

func (s *Store) CreateWorkload(workload WorkloadIdentity) error {
	_, err := s.db.Exec(`INSERT INTO workload_identities
		(id,subject,name,description,disabled,created_by_user_id,created_at,updated_at)
		VALUES($1,$2,$3,$4,$5,NULLIF($6,''),$7,$8)`, workload.ID, workload.Subject, workload.Name,
		workload.Description, workload.Disabled, workload.CreatedByUserID, workload.CreatedAt, workload.UpdatedAt)
	return err
}

func (s *Store) EnsureWorkload(desired WorkloadIdentity, now time.Time) (string, error) {
	existing, err := s.Workload(desired.ID)
	if errors.Is(err, ErrNotFound) {
		if desired.CreatedAt.IsZero() {
			desired.CreatedAt = now
		}
		if desired.UpdatedAt.IsZero() {
			desired.UpdatedAt = now
		}
		if err := s.CreateWorkload(desired); err != nil {
			return "", err
		}
		return "created", nil
	}
	if err != nil {
		return "", err
	}
	if existing.Subject != desired.Subject {
		return "", errors.New("bootstrap workload subject is immutable")
	}
	if existing.Name == desired.Name && existing.Description == desired.Description && !existing.Disabled {
		return "unchanged", nil
	}
	_, err = s.UpdateWorkload(desired.ID, func(current WorkloadIdentity) (WorkloadIdentity, error) {
		current.Name, current.Description, current.Disabled, current.UpdatedAt = desired.Name, desired.Description, false, now
		return current, nil
	})
	if err != nil {
		return "", err
	}
	return "updated", nil
}

func (s *Store) UpdateWorkload(id string, update func(WorkloadIdentity) (WorkloadIdentity, error)) (WorkloadIdentity, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return WorkloadIdentity{}, err
	}
	defer tx.Rollback()
	current, err := scanWorkload(tx.QueryRow(`SELECT `+workloadSelectColumns+` FROM workload_identities WHERE id=$1 FOR UPDATE`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkloadIdentity{}, ErrNotFound
	}
	if err != nil {
		return WorkloadIdentity{}, err
	}
	next, err := update(current)
	if err != nil {
		return WorkloadIdentity{}, err
	}
	next.ID = current.ID
	next.Subject = current.Subject
	next.CreatedByUserID = current.CreatedByUserID
	next.CreatedAt = current.CreatedAt
	_, err = tx.Exec(`UPDATE workload_identities SET name=$2,description=$3,disabled=$4,updated_at=$5 WHERE id=$1`,
		next.ID, next.Name, next.Description, next.Disabled, next.UpdatedAt)
	if err != nil {
		return WorkloadIdentity{}, err
	}
	if err := tx.Commit(); err != nil {
		return WorkloadIdentity{}, err
	}
	return next, nil
}

func (s *Store) DeleteWorkload(id string) (WorkloadIdentity, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return WorkloadIdentity{}, err
	}
	defer tx.Rollback()
	// The parent row lock also serializes concurrent client inserts through
	// their workload foreign key. Never cascade-delete access configurations.
	workload, err := scanWorkload(tx.QueryRow(`SELECT `+workloadSelectColumns+` FROM workload_identities WHERE id=$1 FOR UPDATE`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return WorkloadIdentity{}, ErrNotFound
	}
	if err != nil {
		return WorkloadIdentity{}, err
	}
	var inUse bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM clients WHERE workload_id=$1)`, id).Scan(&inUse); err != nil {
		return WorkloadIdentity{}, err
	}
	if inUse {
		return WorkloadIdentity{}, ErrWorkloadInUse
	}
	if _, err := tx.Exec(`DELETE FROM workload_identities WHERE id=$1`, id); err != nil {
		return WorkloadIdentity{}, err
	}
	return workload, tx.Commit()
}

func (s *Store) OAuthClientCredentials(clientID string) ([]OAuthClientCredential, error) {
	rows, err := s.db.Query(`SELECT `+oauthClientCredentialSelectColumns+`
		FROM oauth_client_credentials WHERE client_id=$1 ORDER BY created_at DESC`, clientID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := make([]OAuthClientCredential, 0)
	for rows.Next() {
		credential, err := scanOAuthClientCredential(rows)
		if err != nil {
			return nil, err
		}
		result = append(result, credential)
	}
	return result, rows.Err()
}

func (s *Store) OAuthClientCredential(id string) (OAuthClientCredential, error) {
	credential, err := scanOAuthClientCredential(s.db.QueryRow(`SELECT `+oauthClientCredentialSelectColumns+`
		FROM oauth_client_credentials WHERE id=$1`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthClientCredential{}, ErrNotFound
	}
	return credential, err
}

func (s *Store) CreateOAuthClientCredential(credential OAuthClientCredential) error {
	_, err := s.db.Exec(`INSERT INTO oauth_client_credentials
		(id,client_id,name,secret_hash,secret_prefix,expires_at,created_by_user_id,created_at)
		VALUES($1,$2,$3,$4,$5,$6,NULLIF($7,''),$8)`, credential.ID, credential.ClientID, credential.Name,
		credential.SecretHash, credential.SecretPrefix, credential.ExpiresAt, credential.CreatedByUserID, credential.CreatedAt)
	return err
}

func bootstrapOAuthClientCredentialID(clientID, plain string) string {
	digest := sha256.Sum256([]byte(clientID + "\x00" + strings.TrimSpace(plain)))
	return "cc_bootstrap_" + hex.EncodeToString(digest[:12])
}

func (s *Store) EnsureBootstrapOAuthClientCredential(clientID, plain string, now time.Time) (string, error) {
	plain = strings.TrimSpace(plain)
	if clientID == "" || len(plain) < 16 {
		return "", errors.New("bootstrap client credential is invalid")
	}
	id := bootstrapOAuthClientCredentialID(clientID, plain)
	if existing, err := s.OAuthClientCredential(id); err == nil {
		if existing.ClientID != clientID || !verifyClientSecret(existing.SecretHash, plain) {
			return "", errors.New("bootstrap client credential identity collision")
		}
		if existing.RevokedAt != nil {
			return "unchanged", nil
		}
		if existing.ExpiresAt != nil && !existing.ExpiresAt.After(now.Add(bootstrapClientCredentialRenewWindow)) {
			renewedExpiresAt := now.Add(bootstrapClientCredentialDays * 24 * time.Hour)
			result, err := s.db.Exec(`UPDATE oauth_client_credentials
				SET expires_at=$3
				WHERE id=$1 AND client_id=$2 AND revoked_at IS NULL`,
				id, clientID, renewedExpiresAt)
			if err != nil {
				return "", err
			}
			if count, err := result.RowsAffected(); err != nil {
				return "", err
			} else if count == 1 {
				return "renewed", nil
			}
		}
		return "unchanged", nil
	} else if !errors.Is(err, ErrNotFound) {
		return "", err
	}
	hash, err := hashClientSecret(plain)
	if err != nil {
		return "", err
	}
	prefix := plain
	if len(prefix) > 12 {
		prefix = prefix[:12]
	}
	expiresAt := now.Add(bootstrapClientCredentialDays * 24 * time.Hour)
	err = s.CreateOAuthClientCredential(OAuthClientCredential{
		ID: id, ClientID: clientID, Name: "bootstrap", SecretHash: hash, SecretPrefix: prefix, ExpiresAt: &expiresAt, CreatedAt: now,
	})
	if err != nil {
		return "", err
	}
	return "created", nil
}

func (s *Store) lookupActiveOAuthClientCredential(clientID, plain string, now time.Time) (OAuthClientCredential, error) {
	valid := func(credential OAuthClientCredential) bool {
		return credential.ClientID == clientID && credential.RevokedAt == nil &&
			(credential.ExpiresAt == nil || now.Before(*credential.ExpiresAt)) &&
			verifyClientSecret(credential.SecretHash, plain)
	}
	if id := oauthClientCredentialID(plain); id != "" {
		credential, err := s.OAuthClientCredential(id)
		if err != nil || !valid(credential) {
			return OAuthClientCredential{}, ErrNotFound
		}
		return credential, nil
	}
	if credential, err := s.OAuthClientCredential(bootstrapOAuthClientCredentialID(clientID, plain)); err == nil {
		if valid(credential) {
			return credential, nil
		}
		return OAuthClientCredential{}, ErrNotFound
	} else if !errors.Is(err, ErrNotFound) {
		return OAuthClientCredential{}, err
	}
	credentials, err := s.OAuthClientCredentials(clientID)
	if err != nil {
		return OAuthClientCredential{}, err
	}
	for _, candidate := range credentials {
		if candidate.Name == "bootstrap" && valid(candidate) {
			return candidate, nil
		}
	}
	return OAuthClientCredential{}, ErrNotFound
}

func (s *Store) claimOAuthClientCredentialUsageTouch(credentialID string, now time.Time) (shouldTouch bool, previous time.Time, hadPrevious bool) {
	interval := s.credentialTouchMinInterval
	if interval <= 0 {
		interval = defaultCredentialTouchMinInterval
	}
	s.credentialUsageMu.Lock()
	defer s.credentialUsageMu.Unlock()
	if s.credentialLastTouch == nil {
		s.credentialLastTouch = make(map[string]time.Time)
	}
	previous, hadPrevious = s.credentialLastTouch[credentialID]
	if hadPrevious && !now.Before(previous) && now.Sub(previous) < interval {
		return false, previous, true
	}
	s.credentialLastTouch[credentialID] = now
	return true, previous, hadPrevious
}

func (s *Store) rollbackOAuthClientCredentialUsageTouch(credentialID string, claimedAt, previous time.Time, hadPrevious bool) {
	s.credentialUsageMu.Lock()
	defer s.credentialUsageMu.Unlock()
	if current, exists := s.credentialLastTouch[credentialID]; exists && current.Equal(claimedAt) {
		if hadPrevious {
			s.credentialLastTouch[credentialID] = previous
		} else {
			delete(s.credentialLastTouch, credentialID)
		}
	}
}

func (s *Store) clearOAuthClientCredentialUsageTouch(credentialID string) {
	s.credentialUsageMu.Lock()
	defer s.credentialUsageMu.Unlock()
	delete(s.credentialLastTouch, credentialID)
}

func (s *Store) UseOAuthClientCredential(clientID, plain, ipAddress, userAgent string, now time.Time) (OAuthClientCredential, error) {
	credential, err := s.lookupActiveOAuthClientCredential(clientID, plain, now)
	if err != nil {
		return OAuthClientCredential{}, err
	}
	shouldTouch, previous, hadPrevious := s.claimOAuthClientCredentialUsageTouch(credential.ID, now)
	if !shouldTouch {
		return credential, nil
	}
	sanitizedIP := sanitizeLogField(ipAddress, 128)
	sanitizedAgent := sanitizeLogField(userAgent, 512)
	result, err := s.db.Exec(`UPDATE oauth_client_credentials
		SET last_used_at=$2,last_used_ip=$3,last_used_user_agent=$4
		WHERE id=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>$2)`,
		credential.ID, now, sanitizedIP, sanitizedAgent)
	if err != nil {
		s.rollbackOAuthClientCredentialUsageTouch(credential.ID, now, previous, hadPrevious)
		return OAuthClientCredential{}, err
	}
	if count, err := result.RowsAffected(); err != nil || count != 1 {
		s.rollbackOAuthClientCredentialUsageTouch(credential.ID, now, previous, hadPrevious)
		return OAuthClientCredential{}, ErrNotFound
	}
	credential.LastUsedAt = &now
	credential.LastUsedIP = sanitizedIP
	credential.LastUsedUserAgent = sanitizedAgent
	return credential, nil
}

func (s *Store) RevokeOAuthClientCredential(clientID, credentialID string, now time.Time) (OAuthClientCredential, error) {
	credential, err := scanOAuthClientCredential(s.db.QueryRow(`UPDATE oauth_client_credentials SET revoked_at=$3
		WHERE id=$1 AND client_id=$2 AND revoked_at IS NULL RETURNING `+oauthClientCredentialSelectColumns,
		credentialID, clientID, now))
	if errors.Is(err, sql.ErrNoRows) {
		return OAuthClientCredential{}, ErrNotFound
	}
	if err != nil {
		return OAuthClientCredential{}, err
	}
	s.clearOAuthClientCredentialUsageTouch(credential.ID)
	if err := s.RevokeAccessTokensForCredential(credential.ID); err != nil {
		return OAuthClientCredential{}, err
	}
	return credential, nil
}

func scanWorkload(row scanner) (WorkloadIdentity, error) {
	var workload WorkloadIdentity
	err := row.Scan(&workload.ID, &workload.Subject, &workload.Name, &workload.Description, &workload.Disabled,
		&workload.CreatedByUserID, &workload.CreatedAt, &workload.UpdatedAt)
	return workload, err
}

func scanOAuthClientCredential(row scanner) (OAuthClientCredential, error) {
	var credential OAuthClientCredential
	err := row.Scan(&credential.ID, &credential.ClientID, &credential.Name, &credential.SecretHash, &credential.SecretPrefix,
		&credential.ExpiresAt, &credential.RevokedAt, &credential.LastUsedAt, &credential.LastUsedIP,
		&credential.LastUsedUserAgent, &credential.CreatedByUserID, &credential.CreatedAt)
	return credential, err
}

func oauthClientCredentialID(plain string) string {
	const prefix = "id_cc_"
	plain = strings.TrimSpace(plain)
	if !strings.HasPrefix(plain, prefix) {
		return ""
	}
	id, _, ok := strings.Cut(strings.TrimPrefix(plain, prefix), ".")
	if !ok || !strings.HasPrefix(id, "cc_") {
		return ""
	}
	return id
}
