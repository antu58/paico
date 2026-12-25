package app

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"database/sql"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	"github.com/golang-migrate/migrate/v4/source/iofs"
	"github.com/lib/pq"
	"github.com/redis/go-redis/v9"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

var (
	errLastAdmin             = errors.New("at least one enabled admin is required")
	errInactiveAdmin         = errors.New("enabled admin authorization required")
	ErrNotFound              = errors.New("not found")
	ErrExpired               = errors.New("expired")
	ErrUserNotRegistered     = errors.New("user is not registered")
	ErrIdentifierAlreadyUsed = errors.New("identifier is already in use")
	ErrClientAlreadyExists   = errors.New("client already exists")
)

const (
	signingKeyRotationLockID    int64 = 204566470689822
	adminChangeLockID           int64 = 204566470689823
	defaultDatabaseMaxOpenConns       = 30
	defaultDatabaseMaxIdleConns       = 10
)

const clientSelectColumns = `id, secret, name, COALESCE(workload_id,''), redirect_uris, allowed_scopes, grant_types, allowed_resources, introspection_resources, allowed_login_ways, default_identity_provider, token_endpoint_auth_methods, disabled, created_at, updated_at, session_idle_timeout_seconds, allow_account_center_self_service`

type Store struct {
	db                          *sql.DB
	redis                       *redis.Client
	redisPrefix                 string
	issuer                      string
	providerSecretEncryptionKey string
	outboxNotify                chan struct{}
	credentialUsageMu           sync.Mutex
	credentialLastTouch         map[string]time.Time
	credentialTouchMinInterval  time.Duration
}

type StoredSigningKey struct {
	KID                  string
	PrivateKeyCiphertext string
	Status               string
	CreatedAt            time.Time
	ActivatedAt          time.Time
	RetireAt             time.Time
	ExpiresAt            time.Time
}

func NewStore(config Config) (*Store, error) {
	db, err := sql.Open("postgres", config.DatabaseURL)
	if err != nil {
		return nil, err
	}
	maxOpen := config.DatabaseMaxOpenConns
	if maxOpen <= 0 {
		maxOpen = defaultDatabaseMaxOpenConns
	}
	maxIdle := config.DatabaseMaxIdleConns
	if maxIdle <= 0 {
		maxIdle = defaultDatabaseMaxIdleConns
	}
	if maxIdle > maxOpen {
		maxIdle = maxOpen
	}
	db.SetMaxOpenConns(maxOpen)
	db.SetMaxIdleConns(maxIdle)
	db.SetConnMaxLifetime(30 * time.Minute)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := db.PingContext(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}

	redisTLS, err := redisTLSConfig(config)
	if err != nil {
		_ = db.Close()
		return nil, err
	}
	redisClient := redis.NewClient(&redis.Options{
		Addr:      config.RedisAddr,
		Password:  config.RedisPassword,
		DB:        config.RedisDB,
		TLSConfig: redisTLS,
	})
	if err := redisClient.Ping(ctx).Err(); err != nil {
		_ = db.Close()
		_ = redisClient.Close()
		return nil, err
	}

	store := &Store{
		db:                          db,
		redis:                       redisClient,
		redisPrefix:                 strings.TrimRight(config.RedisKeyPrefix, ":"),
		issuer:                      strings.TrimRight(strings.TrimSpace(config.Issuer), "/"),
		providerSecretEncryptionKey: config.ProviderSecretEncryptionKey,
		outboxNotify:                make(chan struct{}, 1),
		credentialLastTouch:         make(map[string]time.Time),
		credentialTouchMinInterval:  defaultCredentialTouchMinInterval,
	}
	if err := store.migrate(config.DatabaseURL); err != nil {
		_ = db.Close()
		_ = redisClient.Close()
		return nil, err
	}
	return store, nil
}

func redisTLSConfig(config Config) (*tls.Config, error) {
	if !config.RedisTLSEnabled {
		return nil, nil
	}
	serverName := strings.TrimSpace(config.RedisTLSServerName)
	if serverName == "" {
		serverName = config.RedisAddr
		if host, _, err := net.SplitHostPort(config.RedisAddr); err == nil {
			serverName = host
		}
		serverName = strings.Trim(serverName, "[]")
	}
	tlsConfig := &tls.Config{MinVersion: tls.VersionTLS12, ServerName: serverName}
	if caFile := strings.TrimSpace(config.RedisTLSCAFile); caFile != "" {
		pemData, err := os.ReadFile(caFile)
		if err != nil {
			return nil, fmt.Errorf("read Redis TLS CA file: %w", err)
		}
		roots, err := x509.SystemCertPool()
		if err != nil || roots == nil {
			roots = x509.NewCertPool()
		}
		if !roots.AppendCertsFromPEM(pemData) {
			return nil, errors.New("Redis TLS CA file contains no valid certificates")
		}
		tlsConfig.RootCAs = roots
	}
	return tlsConfig, nil
}

func (s *Store) migrate(databaseURL string) error {
	sourceDriver, err := iofs.New(migrationFS, "migrations")
	if err != nil {
		return err
	}
	migrator, err := migrate.NewWithSourceInstance("iofs", sourceDriver, databaseURL)
	if err != nil {
		return err
	}
	defer migrator.Close()

	if err := migrator.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
		return err
	}
	return nil
}

func (s *Store) Ready(ctx context.Context) error {
	if s == nil || s.db == nil || s.redis == nil {
		return errors.New("store is not initialized")
	}
	if err := s.db.PingContext(ctx); err != nil {
		return fmt.Errorf("postgres: %w", err)
	}
	if err := s.redis.Ping(ctx).Err(); err != nil {
		return fmt.Errorf("redis: %w", err)
	}
	return nil
}

func (s *Store) Client(id string) (Client, bool) {
	row := s.db.QueryRow(`SELECT `+clientSelectColumns+` FROM clients WHERE id=$1`, id)
	client, err := s.scanClient(row)
	return client, err == nil
}

func (s *Store) IsPublicClientRedirectOrigin(origin string) bool {
	origin = strings.TrimSpace(origin)
	if origin == "" {
		return false
	}
	rows, err := s.db.Query(`SELECT redirect_uris FROM clients
		WHERE disabled=false AND token_endpoint_auth_methods @> '["none"]'::jsonb`)
	if err != nil {
		return false
	}
	defer rows.Close()
	for rows.Next() {
		var encoded []byte
		if err := rows.Scan(&encoded); err != nil {
			return false
		}
		var redirectURIs []string
		if err := json.Unmarshal(encoded, &redirectURIs); err != nil {
			return false
		}
		for _, redirectURI := range redirectURIs {
			if originForURL(redirectURI) == origin {
				return true
			}
		}
	}
	return false
}

func (s *Store) Clients(limit, offset int) ([]Client, error) {
	if limit <= 0 {
		limit = defaultAdminClientsLimit
	}
	if offset < 0 {
		offset = 0
	}
	rows, err := s.db.Query(`SELECT `+clientSelectColumns+` FROM clients ORDER BY id LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var clients []Client
	for rows.Next() {
		client, err := s.scanClient(rows)
		if err != nil {
			return nil, err
		}
		clients = append(clients, client)
	}
	return clients, rows.Err()
}

func (s *Store) CreateClient(client Client) error {
	if err := validateInteractiveClientPolicy(client.SessionIdleTimeoutSeconds, client.AccountCenterSelfService, clientRole(client)); err != nil {
		return err
	}
	if len(client.TokenEndpointAuthMethods) == 0 {
		client.TokenEndpointAuthMethods = append([]string(nil), defaultTokenEndpointAuthMethods...)
	}
	if len(client.GrantTypes) == 0 && len(client.IntrospectionResources) == 0 {
		client.GrantTypes = append([]string(nil), defaultInteractiveGrantTypes...)
	}
	if clientRole(client) != clientRoleInteractive {
		client.Secret = ""
	} else if client.Secret == "" {
		if clientAuthRequiresSecret(client.TokenEndpointAuthMethods) {
			return errors.New("client_secret is required")
		}
	} else if !isClientSecretHashed(client.Secret) {
		hashed, err := hashClientSecret(client.Secret)
		if err != nil {
			return err
		}
		client.Secret = hashed
	}
	_, err := s.db.Exec(`INSERT INTO clients
		(id, secret, name, workload_id, redirect_uris, allowed_scopes, grant_types, allowed_resources, introspection_resources, allowed_login_ways, default_identity_provider, token_endpoint_auth_methods, disabled, created_at, updated_at, session_idle_timeout_seconds, allow_account_center_self_service)
		VALUES ($1,$2,$3,NULLIF($4,''),$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17)`,
		client.ID, client.Secret, client.Name, client.WorkloadID, mustStringArrayJSON(client.RedirectURIs), mustStringArrayJSON(client.AllowedScopes),
		mustStringArrayJSON(client.GrantTypes), mustStringArrayJSON(client.AllowedResources), mustStringArrayJSON(client.IntrospectionResources),
		mustStringArrayJSON(client.AllowedLoginWays), client.DefaultIdentityProvider, mustStringArrayJSON(client.TokenEndpointAuthMethods),
		client.Disabled, client.CreatedAt, client.UpdatedAt, client.SessionIdleTimeoutSeconds, client.AccountCenterSelfService)
	if err != nil {
		return clientInsertError(err)
	}
	return nil
}

func clientInsertError(err error) error {
	var postgresError *pq.Error
	if errors.As(err, &postgresError) && postgresError.Code == "23505" {
		return ErrClientAlreadyExists
	}
	return fmt.Errorf("create client: %w", err)
}

func (s *Store) UpdateClient(id string, update func(Client) (Client, error)) (Client, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Client{}, err
	}
	defer tx.Rollback()

	client, err := s.scanClient(tx.QueryRow(`SELECT `+clientSelectColumns+` FROM clients WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Client{}, ErrNotFound
		}
		return Client{}, err
	}
	updated, err := update(client)
	if err != nil {
		return Client{}, err
	}
	updated.ID = id
	if err := validateInteractiveClientPolicy(updated.SessionIdleTimeoutSeconds, updated.AccountCenterSelfService, clientRole(updated)); err != nil {
		return Client{}, err
	}
	if len(updated.TokenEndpointAuthMethods) == 0 {
		updated.TokenEndpointAuthMethods = append([]string(nil), defaultTokenEndpointAuthMethods...)
	}
	if clientRole(updated) != clientRoleInteractive {
		updated.Secret = ""
	} else if updated.Secret == "" {
		if clientAuthRequiresSecret(updated.TokenEndpointAuthMethods) {
			return Client{}, errors.New("client_secret is required")
		}
	} else if !isClientSecretHashed(updated.Secret) {
		hashed, err := hashClientSecret(updated.Secret)
		if err != nil {
			return Client{}, err
		}
		updated.Secret = hashed
	}
	if _, err := tx.Exec(`UPDATE clients SET secret=$2, name=$3, workload_id=NULLIF($4,''), redirect_uris=$5, allowed_scopes=$6,
		grant_types=$7, allowed_resources=$8, introspection_resources=$9, allowed_login_ways=$10,
		default_identity_provider=$11, token_endpoint_auth_methods=$12, disabled=$13, created_at=$14, updated_at=$15, session_idle_timeout_seconds=$16, allow_account_center_self_service=$17 WHERE id=$1`,
		updated.ID, updated.Secret, updated.Name, updated.WorkloadID, mustStringArrayJSON(updated.RedirectURIs), mustStringArrayJSON(updated.AllowedScopes),
		mustStringArrayJSON(updated.GrantTypes), mustStringArrayJSON(updated.AllowedResources), mustStringArrayJSON(updated.IntrospectionResources),
		mustStringArrayJSON(updated.AllowedLoginWays), updated.DefaultIdentityProvider, mustStringArrayJSON(updated.TokenEndpointAuthMethods),
		updated.Disabled, updated.CreatedAt, updated.UpdatedAt, updated.SessionIdleTimeoutSeconds, updated.AccountCenterSelfService); err != nil {
		return Client{}, err
	}
	if err := tx.Commit(); err != nil {
		return Client{}, err
	}
	return updated, nil
}

func (s *Store) DeleteClient(id string) (Client, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return Client{}, err
	}
	defer tx.Rollback()

	client, err := s.scanClient(tx.QueryRow(`SELECT `+clientSelectColumns+` FROM clients WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return Client{}, ErrNotFound
		}
		return Client{}, err
	}
	if _, err := tx.Exec(`DELETE FROM clients WHERE id=$1`, id); err != nil {
		return Client{}, err
	}
	return client, tx.Commit()
}

func (s *Store) IdentityProvider(id string) (IdentityProvider, bool) {
	provider, err := s.scanIdentityProvider(s.db.QueryRow(`SELECT id, type, name, issuer, authorization_endpoint, token_endpoint,
		jwks_uri, userinfo_endpoint, upstream_client_id, upstream_client_secret, scopes, config, secret_config, enabled, created_at, updated_at
		FROM identity_providers WHERE id=$1`, id))
	return provider, err == nil
}

func (s *Store) IdentityProviders() ([]IdentityProvider, error) {
	rows, err := s.db.Query(`SELECT id, type, name, issuer, authorization_endpoint, token_endpoint,
		jwks_uri, userinfo_endpoint, upstream_client_id, upstream_client_secret, scopes, config, secret_config, enabled, created_at, updated_at
		FROM identity_providers`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var providers []IdentityProvider
	for rows.Next() {
		provider, err := s.scanIdentityProvider(rows)
		if err != nil {
			return nil, err
		}
		providers = append(providers, provider)
	}
	return providers, rows.Err()
}

func (s *Store) CreateIdentityProvider(provider IdentityProvider) error {
	storedProvider, err := s.identityProviderForStorage(provider)
	if err != nil {
		return err
	}
	_, err = s.db.Exec(`INSERT INTO identity_providers
		(id, type, name, issuer, authorization_endpoint, token_endpoint, jwks_uri, userinfo_endpoint,
		 upstream_client_id, upstream_client_secret, scopes, config, secret_config, enabled, created_at, updated_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16)`,
		storedProvider.ID, storedProvider.Type, storedProvider.Name, storedProvider.Issuer, storedProvider.AuthorizationEndpoint,
		storedProvider.TokenEndpoint, storedProvider.JWKSURI, storedProvider.UserInfoEndpoint, storedProvider.UpstreamClientID,
		storedProvider.UpstreamClientSecret, mustJSON(storedProvider.Scopes), mustJSON(storedProvider.Config), mustJSON(storedProvider.SecretConfig),
		storedProvider.Enabled, storedProvider.CreatedAt, storedProvider.UpdatedAt)
	if err != nil {
		return errors.New("identity provider already exists")
	}
	return nil
}

func (s *Store) UpdateIdentityProvider(id string, update func(IdentityProvider) (IdentityProvider, error)) (IdentityProvider, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return IdentityProvider{}, err
	}
	defer tx.Rollback()

	provider, err := s.scanIdentityProvider(tx.QueryRow(`SELECT id, type, name, issuer, authorization_endpoint, token_endpoint,
		jwks_uri, userinfo_endpoint, upstream_client_id, upstream_client_secret, scopes, config, secret_config, enabled, created_at, updated_at
		FROM identity_providers WHERE id=$1 FOR UPDATE`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return IdentityProvider{}, ErrNotFound
		}
		return IdentityProvider{}, err
	}
	updated, err := update(provider)
	if err != nil {
		return IdentityProvider{}, err
	}
	updated.ID = id
	storedProvider, err := s.identityProviderForStorage(updated)
	if err != nil {
		return IdentityProvider{}, err
	}
	if _, err := tx.Exec(`UPDATE identity_providers SET type=$2, name=$3, issuer=$4, authorization_endpoint=$5,
		token_endpoint=$6, jwks_uri=$7, userinfo_endpoint=$8, upstream_client_id=$9, upstream_client_secret=$10,
		scopes=$11, config=$12, secret_config=$13, enabled=$14, created_at=$15, updated_at=$16 WHERE id=$1`,
		storedProvider.ID, storedProvider.Type, storedProvider.Name, storedProvider.Issuer, storedProvider.AuthorizationEndpoint, storedProvider.TokenEndpoint,
		storedProvider.JWKSURI, storedProvider.UserInfoEndpoint, storedProvider.UpstreamClientID, storedProvider.UpstreamClientSecret, mustJSON(storedProvider.Scopes),
		mustJSON(storedProvider.Config), mustJSON(storedProvider.SecretConfig), storedProvider.Enabled, storedProvider.CreatedAt, storedProvider.UpdatedAt); err != nil {
		return IdentityProvider{}, err
	}
	return updated, tx.Commit()
}

func (s *Store) SaveUpstreamAuthState(state UpstreamAuthState) error {
	ttl := time.Until(state.ExpiresAt)
	if ttl <= 0 {
		return ErrExpired
	}
	return s.redis.Set(context.Background(), s.redisKey("upstream_state", state.State), mustJSON(state), ttl).Err()
}

func (s *Store) ConsumeUpstreamAuthState(state string, now time.Time) (UpstreamAuthState, error) {
	data, err := s.redis.GetDel(context.Background(), s.redisKey("upstream_state", state)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return UpstreamAuthState{}, ErrNotFound
		}
		return UpstreamAuthState{}, err
	}
	var authState UpstreamAuthState
	if err := json.Unmarshal(data, &authState); err != nil {
		return UpstreamAuthState{}, err
	}
	if now.After(authState.ExpiresAt) {
		return UpstreamAuthState{}, ErrExpired
	}
	return authState, nil
}

func (s *Store) SaveVerificationCode(code VerificationCode) error {
	ttl := time.Until(code.ExpiresAt)
	if ttl <= 0 {
		return ErrExpired
	}
	purpose := normalizeVerificationCodePurpose(code.Purpose)
	challenge := strings.TrimSpace(code.LoginChallenge)
	if challenge == "" || strings.TrimSpace(code.ClientID) == "" {
		return errors.New("verification code must be bound to a login challenge and client")
	}
	hash := verificationCodeHash(code.Code, s.providerSecretEncryptionKey)
	return s.redis.Set(context.Background(), s.redisKey("verification_code", purpose, challenge, code.ClientID, normalizeIdentifier(code.Identifier)), hash, ttl).Err()
}

// SaveLoginVerificationCode keeps the pending authorization alive for the newly
// issued OTP. Compare-and-set prevents reviving a consumed/expired transaction or
// overwriting a concurrent change. Neither OAuth binding nor OTP expiry changes.
func (s *Store) SaveLoginVerificationCode(state LoginRequestState, code VerificationCode) error {
	if code.LoginChallenge == "" || code.LoginChallenge != state.Challenge || code.ClientID == "" || code.ClientID != state.AuthRequest.ClientID {
		return errors.New("verification code does not match the login transaction")
	}
	now := time.Now()
	if !state.ExpiresAt.After(now) || !code.ExpiresAt.After(now) {
		return ErrExpired
	}
	expected := mustJSON(state)
	if code.ExpiresAt.After(state.ExpiresAt) {
		state.ExpiresAt = code.ExpiresAt
	}
	result, err := s.redis.Eval(context.Background(), `
if redis.call('GET', KEYS[1]) ~= ARGV[1] then return 0 end
redis.call('SET', KEYS[1], ARGV[2], 'PX', ARGV[3])
redis.call('SET', KEYS[2], ARGV[4], 'PX', ARGV[5])
return 1`, []string{
		s.redisKey("login_request", state.Challenge),
		s.redisKey("verification_code", normalizeVerificationCodePurpose(code.Purpose), code.LoginChallenge, code.ClientID, normalizeIdentifier(code.Identifier)),
	}, expected, mustJSON(state), state.ExpiresAt.Sub(now).Milliseconds(), verificationCodeHash(code.Code, s.providerSecretEncryptionKey), code.ExpiresAt.Sub(now).Milliseconds()).Int()
	if err != nil {
		return err
	}
	if result != 1 {
		return ErrExpired
	}
	return nil
}

func (s *Store) DeleteVerificationCode(code VerificationCode) error {
	purpose := normalizeVerificationCodePurpose(code.Purpose)
	key := s.redisKey("verification_code", purpose, strings.TrimSpace(code.LoginChallenge), strings.TrimSpace(code.ClientID), normalizeIdentifier(code.Identifier))
	return s.redis.Del(context.Background(), key, key+":attempts").Err()
}

func (s *Store) VerifyCode(identifier, purpose, loginChallenge, clientID, code string, now time.Time) bool {
	_ = now
	key := s.redisKey("verification_code", normalizeVerificationCodePurpose(purpose), strings.TrimSpace(loginChallenge), strings.TrimSpace(clientID), normalizeIdentifier(identifier))
	expectedHash := verificationCodeHash(code, s.providerSecretEncryptionKey)
	return s.verifyAndConsumeCode(key, expectedHash)
}

func (s *Store) SaveAccountContactVerificationCode(userID string, kind identifierKind, identifier, code string, expiresAt time.Time) error {
	ttl := time.Until(expiresAt)
	if ttl <= 0 {
		return ErrExpired
	}
	hash := verificationCodeHash(code, s.providerSecretEncryptionKey)
	return s.redis.Set(context.Background(), s.redisKey("account_contact_verification_code", userID, string(kind), normalizeIdentifier(identifier)), hash, ttl).Err()
}

func (s *Store) VerifyAccountContactCode(userID string, kind identifierKind, identifier, code string) bool {
	key := s.redisKey("account_contact_verification_code", userID, string(kind), normalizeIdentifier(identifier))
	expectedHash := verificationCodeHash(code, s.providerSecretEncryptionKey)
	return s.verifyAndConsumeCode(key, expectedHash)
}

func (s *Store) SaveAccountDeletionCode(userID, familyID, identifier, code string, expiresAt time.Time) error {
	ttl := time.Until(expiresAt)
	if ttl <= 0 {
		return ErrExpired
	}
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(familyID) == "" {
		return errors.New("account deletion code requires a user and session")
	}
	hash := verificationCodeHash(code, s.providerSecretEncryptionKey)
	key := s.redisKey("account_deletion_code", userID, familyID, normalizeIdentifier(identifier))
	return s.redis.Set(context.Background(), key, hash, ttl).Err()
}

func (s *Store) VerifyAccountDeletionCode(userID, familyID, identifier, code string) bool {
	key := s.redisKey("account_deletion_code", userID, familyID, normalizeIdentifier(identifier))
	expectedHash := verificationCodeHash(code, s.providerSecretEncryptionKey)
	return s.verifyAndConsumeCode(key, expectedHash)
}

func (s *Store) SaveReauthenticationCode(userID, familyID, identifier, code string, expiresAt time.Time) error {
	ttl := time.Until(expiresAt)
	if ttl <= 0 {
		return ErrExpired
	}
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(familyID) == "" {
		return errors.New("reauthentication code requires a user and session")
	}
	hash := verificationCodeHash(code, s.providerSecretEncryptionKey)
	key := s.redisKey("reauthentication_code", userID, familyID, normalizeIdentifier(identifier))
	return s.redis.Set(context.Background(), key, hash, ttl).Err()
}

func (s *Store) VerifyReauthenticationCode(userID, familyID, identifier, code string) bool {
	key := s.redisKey("reauthentication_code", userID, familyID, normalizeIdentifier(identifier))
	expectedHash := verificationCodeHash(code, s.providerSecretEncryptionKey)
	return s.verifyAndConsumeCode(key, expectedHash)
}

func (s *Store) MarkRecentAuthentication(userID, familyID string, ttl time.Duration) error {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(familyID) == "" || ttl <= 0 {
		return errors.New("recent authentication requires a user, session, and positive ttl")
	}
	return s.redis.Set(context.Background(), s.redisKey("recent_authentication", userID, familyID), "1", ttl).Err()
}

func (s *Store) HasRecentAuthentication(userID, familyID string) bool {
	if strings.TrimSpace(userID) == "" || strings.TrimSpace(familyID) == "" {
		return false
	}
	result, err := s.redis.Exists(context.Background(), s.redisKey("recent_authentication", userID, familyID)).Result()
	return err == nil && result == 1
}

func normalizeVerificationCodePurpose(purpose string) string {
	purpose = strings.ToLower(strings.TrimSpace(purpose))
	if purpose == "" {
		return "login"
	}
	return purpose
}

const verifyAndConsumeCodeScript = `
local current = redis.call('GET', KEYS[1])
if not current then return 0 end
if current == ARGV[1] then
  redis.call('DEL', KEYS[1], KEYS[2])
  return 1
end
local attempts = redis.call('INCR', KEYS[2])
local ttl = redis.call('PTTL', KEYS[1])
if ttl > 0 then redis.call('PEXPIRE', KEYS[2], ttl) end
if attempts >= tonumber(ARGV[2]) then redis.call('DEL', KEYS[1], KEYS[2]) end
return 0
`

func (s *Store) verifyAndConsumeCode(key, expectedHash string) bool {
	result, err := s.redis.Eval(context.Background(), verifyAndConsumeCodeScript,
		[]string{key, key + ":attempts"}, expectedHash, 5).Int()
	return err == nil && result == 1
}

func (s *Store) StartVerificationCodeCooldown(identifier string, ttl time.Duration) (bool, time.Duration, error) {
	if ttl <= 0 {
		return true, 0, nil
	}
	ctx := context.Background()
	key := s.redisKey("verification_code_cooldown", normalizeIdentifier(identifier))
	started, err := s.redis.SetNX(ctx, key, "1", ttl).Result()
	if err != nil {
		return false, 0, err
	}
	if started {
		return true, 0, nil
	}
	remaining, err := s.redis.TTL(ctx, key).Result()
	if err != nil {
		return false, 0, err
	}
	if remaining <= 0 {
		remaining = ttl
	}
	return false, remaining, nil
}

func (s *Store) ClearVerificationCodeCooldown(identifier string) error {
	return s.redis.Del(context.Background(), s.redisKey("verification_code_cooldown", normalizeIdentifier(identifier))).Err()
}

func (s *Store) StartAccountDeletionCodeCooldown(userID, identifier string, ttl time.Duration) (bool, time.Duration, error) {
	if ttl <= 0 {
		return true, 0, nil
	}
	ctx := context.Background()
	key := s.redisKey("account_deletion_code_cooldown", userID, normalizeIdentifier(identifier))
	started, err := s.redis.SetNX(ctx, key, "1", ttl).Result()
	if err != nil {
		return false, 0, err
	}
	if started {
		return true, 0, nil
	}
	remaining, err := s.redis.TTL(ctx, key).Result()
	if err != nil {
		return false, 0, err
	}
	if remaining <= 0 {
		remaining = ttl
	}
	return false, remaining, nil
}

func (s *Store) ClearAccountDeletionCodeCooldown(userID, identifier string) error {
	return s.redis.Del(context.Background(), s.redisKey("account_deletion_code_cooldown", userID, normalizeIdentifier(identifier))).Err()
}

func (s *Store) UpsertUserByIdentifier(identifier string, now time.Time) (User, error) {
	return s.FindOrCreateUserByIdentifier(identifier, now, true)
}

func (s *Store) FindOrCreateUserByIdentifier(identifier string, now time.Time, allowCreate bool) (User, error) {
	identifier, kind, err := normalizeAndValidateIdentifier(identifier)
	if err != nil {
		return User{}, err
	}
	if !allowCreate {
		var row *sql.Row
		if kind == identifierEmail {
			row = s.db.QueryRow(`UPDATE users SET email_verified=true WHERE email=$1
				RETURNING id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at`, identifier)
		} else {
			row = s.db.QueryRow(`UPDATE users SET phone_verified=true WHERE phone=$1
				RETURNING id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at`, identifier)
		}
		user, err := scanUser(row)
		if err == nil {
			return user, nil
		}
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrUserNotRegistered
		}
		return User{}, err
	}

	tx, err := s.db.Begin()
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()

	user := newUser(now)
	user.Name = identifier
	var row *sql.Row
	if kind == identifierEmail {
		user.Email = identifier
		user.EmailVerified = true
		row = tx.QueryRow(`INSERT INTO users (id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at)
			VALUES ($1,$2,$3,$4,true,NULL,false,false,false,$5)
			ON CONFLICT (email) DO UPDATE SET email=EXCLUDED.email, email_verified=true
			RETURNING id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at, (xmax = 0)`,
			user.ID, user.Subject, user.Name, user.Email, now)
	} else {
		user.Phone = identifier
		user.PhoneVerified = true
		row = tx.QueryRow(`INSERT INTO users (id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at)
			VALUES ($1,$2,$3,NULL,false,$4,true,false,false,$5)
			ON CONFLICT (phone) DO UPDATE SET phone=EXCLUDED.phone, phone_verified=true
			RETURNING id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at, (xmax = 0)`,
			user.ID, user.Subject, user.Name, user.Phone, now)
	}
	saved, inserted, err := scanUserWithInserted(row)
	if err != nil {
		return User{}, err
	}
	if inserted {
		if err := s.insertUserLifecycleOutboxTx(context.Background(), tx, userEventCreated, saved, now); err != nil {
			return User{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	if inserted {
		s.notifyUserLifecycleOutbox()
	}
	return saved, nil
}

func (s *Store) UpsertUserByExternalIdentity(provider IdentityProvider, claims map[string]any, now time.Time) (User, error) {
	return s.FindOrCreateUserByExternalIdentity(provider, claims, now, true)
}

func (s *Store) FindOrCreateUserByExternalIdentity(provider IdentityProvider, claims map[string]any, now time.Time, allowCreate bool) (User, error) {
	sub, ok := stringClaim(claims, "sub")
	if !ok {
		return User{}, errors.New("external id_token missing sub")
	}
	issuer := strings.TrimRight(provider.Issuer, "/")

	tx, err := s.db.Begin()
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()

	var existingUserID string
	err = tx.QueryRow(`SELECT user_id FROM external_identities WHERE issuer=$1 AND subject=$2`, issuer, sub).Scan(&existingUserID)
	if err == nil {
		// Upstream contact claims are never copied into local contact fields.
		// The issuer+sub binding authenticates the external identity; email and
		// phone ownership must be verified independently by this instance.
		user, err := scanUser(tx.QueryRow(`SELECT id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at FROM users WHERE id=$1`, existingUserID))
		if err != nil {
			return User{}, err
		}
		return user, tx.Commit()
	}
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return User{}, err
	}

	if !allowCreate {
		return User{}, ErrUserNotRegistered
	}

	user := newUser(now)
	if name, ok := stringClaim(claims, "name"); ok {
		user.Name = name
	}
	if user.Name == "" {
		user.Name = provider.Name + " user"
	}
	inserted, err := scanUser(tx.QueryRow(`INSERT INTO users
		(id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at)
		VALUES ($1,$2,$3,NULLIF($4,''),$5,NULLIF($6,''),$7,false,false,$8)
		RETURNING id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at`,
		user.ID, user.Subject, user.Name, user.Email, user.EmailVerified, user.Phone, user.PhoneVerified, now))
	if err != nil {
		return User{}, err
	}
	if _, err := tx.Exec(`INSERT INTO external_identities (issuer, subject, user_id, created_at) VALUES ($1,$2,$3,$4)`, issuer, sub, inserted.ID, now); err != nil {
		return User{}, err
	}
	if err := s.insertUserLifecycleOutboxTx(context.Background(), tx, userEventCreated, inserted, now); err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	s.notifyUserLifecycleOutbox()
	return inserted, nil
}

func (s *Store) CreateUser(user User) (User, error) {
	if user.ID == "" || user.Subject == "" {
		now := user.CreatedAt
		if now.IsZero() {
			now = time.Now()
		}
		generated := newUser(now)
		if user.ID == "" {
			user.ID = generated.ID
		}
		if user.Subject == "" {
			user.Subject = generated.Subject
		}
		if user.CreatedAt.IsZero() {
			user.CreatedAt = now
		}
	}
	if user.CreatedAt.IsZero() {
		user.CreatedAt = time.Now()
	}
	tx, err := s.db.Begin()
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()

	created, err := scanUser(tx.QueryRow(`INSERT INTO users
		(id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at)
		VALUES ($1,$2,$3,NULLIF($4,''),$5,NULLIF($6,''),$7,$8,$9,$10)
		RETURNING id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at`,
		user.ID, user.Subject, user.Name, user.Email, user.EmailVerified, user.Phone, user.PhoneVerified,
		user.IsAdmin, user.Disabled, user.CreatedAt))
	if err != nil {
		var databaseError *pq.Error
		if errors.As(err, &databaseError) && databaseError.Code == "23505" {
			return User{}, ErrIdentifierAlreadyUsed
		}
		return User{}, err
	}
	if err := s.insertUserLifecycleOutboxTx(context.Background(), tx, userEventCreated, created, created.CreatedAt); err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	s.notifyUserLifecycleOutbox()
	return created, nil
}

func (s *Store) User(id string) (User, bool) {
	user, err := s.lookupUser(id)
	return user, err == nil
}

// lookupUser preserves database errors for callers that must distinguish an outage from a missing user.
func (s *Store) lookupUser(id string) (User, error) {
	return scanUser(s.db.QueryRow(`SELECT id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at FROM users WHERE id=$1`, id))
}

func (s *Store) UserByIdentifier(identifier string) (User, bool, error) {
	identifier, kind, err := normalizeAndValidateIdentifier(identifier)
	if err != nil {
		return User{}, false, err
	}
	var row *sql.Row
	if kind == identifierEmail {
		row = s.db.QueryRow(`SELECT id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at FROM users WHERE email=$1`, identifier)
	} else {
		row = s.db.QueryRow(`SELECT id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at FROM users WHERE phone=$1`, identifier)
	}
	user, err := scanUser(row)
	if err == nil {
		return user, true, nil
	}
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, false, nil
	}
	return User{}, false, err
}

func (s *Store) BindVerifiedIdentifier(userID string, kind identifierKind, identifier string) (User, error) {
	identifier, normalizedKind, err := normalizeAndValidateIdentifier(identifier)
	if err != nil {
		return User{}, err
	}
	if normalizedKind != kind {
		return User{}, errors.New("identifier type does not match contact type")
	}

	tx, err := s.db.Begin()
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()

	var existingUserID string
	var existingErr error
	if kind == identifierEmail {
		existingErr = tx.QueryRow(`SELECT id FROM users WHERE email=$1`, identifier).Scan(&existingUserID)
	} else {
		existingErr = tx.QueryRow(`SELECT id FROM users WHERE phone=$1`, identifier).Scan(&existingUserID)
	}
	if existingErr == nil && existingUserID != userID {
		return User{}, ErrIdentifierAlreadyUsed
	}
	if existingErr != nil && !errors.Is(existingErr, sql.ErrNoRows) {
		return User{}, existingErr
	}

	var row *sql.Row
	if kind == identifierEmail {
		row = tx.QueryRow(`UPDATE users SET email=$2, email_verified=true WHERE id=$1
			RETURNING id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at`, userID, identifier)
	} else {
		row = tx.QueryRow(`UPDATE users SET phone=$2, phone_verified=true WHERE id=$1
			RETURNING id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at`, userID, identifier)
	}
	updated, err := scanUser(row)
	if errors.Is(err, sql.ErrNoRows) {
		return User{}, ErrNotFound
	}
	var pqErr *pq.Error
	if errors.As(err, &pqErr) && pqErr.Code == "23505" {
		return User{}, ErrIdentifierAlreadyUsed
	}
	if err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	return updated, nil
}

// userPageSnapshot keeps the total and page rows consistent, including empty
// pages beyond the end of the directory after accounts have been deleted.
func (s *Store) userPageSnapshot(ctx context.Context) (*sql.Tx, int, error) {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return nil, 0, err
	}
	var total int
	if err := tx.QueryRowContext(ctx, `SELECT count(*) FROM users`).Scan(&total); err != nil {
		tx.Rollback()
		return nil, 0, err
	}
	return tx, total, nil
}

func (s *Store) Users(ctx context.Context, limit, offset int) ([]User, int, error) {
	if limit <= 0 || limit > maxAdminUsersLimit {
		limit = defaultAdminUsersLimit
	}
	if offset < 0 {
		offset = 0
	}
	tx, total, err := s.userPageSnapshot(ctx)
	if err != nil {
		return nil, 0, err
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(ctx, `SELECT id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at
		FROM users ORDER BY created_at DESC, id DESC LIMIT $1 OFFSET $2`, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()

	var users []User
	for rows.Next() {
		user, err := scanUser(rows)
		if err != nil {
			return nil, 0, err
		}
		users = append(users, user)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	if err := tx.Commit(); err != nil {
		return nil, 0, err
	}
	return users, total, nil
}

func (s *Store) ExternalIdentitiesByUser(userID string) ([]ExternalIdentity, error) {
	rows, err := s.db.Query(`SELECT issuer, subject, user_id, created_at
		FROM external_identities WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var identities []ExternalIdentity
	for rows.Next() {
		identity, err := scanExternalIdentity(rows)
		if err != nil {
			return nil, err
		}
		identities = append(identities, identity)
	}
	return identities, rows.Err()
}

// The target is already locked. Serialize changes across different targets too,
// then take a fresh READ COMMITTED snapshot after any preceding writer commits.
func guardAdminChange(tx *sql.Tx, actorID string, target User, remove bool) error {
	removesAdmin := remove && target.IsAdmin && !target.Disabled
	if actorID == "" && !removesAdmin {
		return nil
	}
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock($1)`, adminChangeLockID); err != nil {
		return err
	}
	var actorActive, otherActive bool
	if err := tx.QueryRow(`SELECT
		EXISTS (SELECT 1 FROM users WHERE id=$1 AND is_admin AND NOT disabled),
		EXISTS (SELECT 1 FROM users WHERE id<>$2 AND is_admin AND NOT disabled)`,
		actorID, target.ID).Scan(&actorActive, &otherActive); err != nil {
		return err
	}
	if actorID != "" && !actorActive {
		return errInactiveAdmin
	}
	if removesAdmin && !otherActive {
		return errLastAdmin
	}
	return nil
}

func (s *Store) UpdateUser(id string, update func(User) (User, error)) (User, error) {
	return s.updateUserAs(id, "", update)
}

func (s *Store) updateUserAs(id, actorID string, update func(User) (User, error)) (User, error) {
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()

	user, err := scanUser(tx.QueryRow(`SELECT id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at FROM users WHERE id=$1 FOR NO KEY UPDATE`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	updated, err := update(user)
	if err != nil {
		return User{}, err
	}
	if err := guardAdminChange(tx, actorID, user, !updated.IsAdmin || updated.Disabled); err != nil {
		return User{}, err
	}
	updated.ID = id
	updated.Subject = user.Subject
	if _, err := tx.Exec(`UPDATE users SET name=$2, email=NULLIF($3,''), email_verified=$4, phone=NULLIF($5,''),
		phone_verified=$6, is_admin=$7, disabled=$8, created_at=$9 WHERE id=$1`,
		updated.ID, updated.Name, updated.Email, updated.EmailVerified, updated.Phone, updated.PhoneVerified,
		updated.IsAdmin, updated.Disabled, updated.CreatedAt); err != nil {
		return User{}, err
	}
	eventType, emit := userUpdateLifecycleEventType(user, updated)
	if emit {
		if err := s.insertUserLifecycleOutboxTx(context.Background(), tx, eventType, updated, time.Now()); err != nil {
			return User{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	if emit {
		s.notifyUserLifecycleOutbox()
	}
	return updated, nil
}

func (s *Store) DeleteUserWithAudit(id string, audit AdminAuditLog) (User, error) {
	return s.deleteUserWithAudit("id", id, audit, func(tx *sql.Tx, user User) error {
		if err := guardAdminChange(tx, audit.ActorUserID, user, true); err != nil {
			return err
		}
		now := time.Now()
		if err := s.revokeUserSessions(tx, user.ID, now); err != nil {
			return err
		}
		if err := s.RevokeSSOSessionsByUser(user.ID); err != nil {
			return err
		}
		return s.revokePersonalAccessTokensByUser(tx, user.ID, now)
	})
}

// The target check and deletion share the same row lock as account updates.
// Delegation adds a guard; deletion and auditing retain the existing mechanism.
func (s *Store) deleteOrdinaryUserWithAudit(subject string, audit AdminAuditLog, revoke func(string) error) (User, error) {
	return s.deleteUserWithAudit("subject", subject, audit, func(_ *sql.Tx, user User) error {
		if user.IsAdmin {
			return errDirectoryAdminProtected
		}
		return revoke(user.ID)
	})
}

func (s *Store) deleteUserWithAudit(key, id string, audit AdminAuditLog, beforeDelete func(*sql.Tx, User) error) (User, error) {
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{Isolation: sql.LevelReadCommitted})
	if err != nil {
		return User{}, err
	}
	defer tx.Rollback()

	// Allow a concurrent winner's audit FK to take KEY SHARE on its actor
	// while the losing operation waits for the admin change lock.
	user, err := scanUser(tx.QueryRow(`SELECT id, subject, name, email, email_verified, phone, phone_verified, is_admin, disabled, created_at FROM users WHERE `+key+`=$1 FOR NO KEY UPDATE`, id))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, ErrNotFound
		}
		return User{}, err
	}
	if err := beforeDelete(tx, user); err != nil {
		return User{}, err
	}
	id = user.ID
	audit.ResourceID = user.ID
	if _, err := tx.Exec(`UPDATE login_events
		SET user_id=NULL, identifier='', ip_address='', user_agent=''
		WHERE user_id=$1`, id); err != nil {
		return User{}, err
	}
	if _, err := tx.Exec(`UPDATE admin_audit_logs SET before='{}'::jsonb, after='{}'::jsonb
		WHERE resource_type='user' AND resource_id=$1`, id); err != nil {
		return User{}, err
	}
	if _, err := tx.Exec(`UPDATE admin_audit_logs SET before='{}'::jsonb, after='{}'::jsonb
		WHERE resource_type='personal_access_token'
		  AND resource_id IN (SELECT id FROM personal_access_tokens WHERE user_id=$1)`, id); err != nil {
		return User{}, err
	}
	if _, err := tx.Exec(`UPDATE admin_audit_logs
		SET actor_user_id=NULL, ip_address='', user_agent=''
		WHERE actor_user_id=$1`, id); err != nil {
		return User{}, err
	}
	if _, err := tx.Exec(`DELETE FROM users WHERE id=$1`, id); err != nil {
		return User{}, err
	}
	if _, err := tx.Exec(`INSERT INTO admin_audit_logs
		(id, actor_user_id, action, resource_type, resource_id, ip_address, user_agent, before, after, created_at)
		VALUES ($1,NULLIF($2,''),$3,$4,$5,$6,$7,$8,$9,$10)`,
		audit.ID, audit.ActorUserID, audit.Action, audit.ResourceType, audit.ResourceID, audit.IPAddress, audit.UserAgent,
		mustJSON(audit.Before), mustJSON(audit.After), audit.CreatedAt); err != nil {
		return User{}, err
	}
	occurredAt := audit.CreatedAt
	if occurredAt.IsZero() {
		occurredAt = time.Now()
	}
	if err := s.insertUserLifecycleOutboxTx(context.Background(), tx, userEventDeleted, user, occurredAt); err != nil {
		return User{}, err
	}
	if err := tx.Commit(); err != nil {
		return User{}, err
	}
	s.notifyUserLifecycleOutbox()
	return user, nil
}

func (s *Store) SaveLoginRequest(state LoginRequestState) error {
	ttl := time.Until(state.ExpiresAt)
	if ttl <= 0 {
		return ErrExpired
	}
	return s.redis.Set(context.Background(), s.redisKey("login_request", state.Challenge), mustJSON(state), ttl).Err()
}

func (s *Store) LoginRequest(challenge string, now time.Time) (LoginRequestState, error) {
	data, err := s.redis.Get(context.Background(), s.redisKey("login_request", challenge)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return LoginRequestState{}, ErrNotFound
		}
		return LoginRequestState{}, err
	}
	return decodeLoginRequestState(data, now)
}

func (s *Store) ConsumeLoginRequest(challenge string, now time.Time) (LoginRequestState, error) {
	data, err := s.redis.GetDel(context.Background(), s.redisKey("login_request", challenge)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return LoginRequestState{}, ErrNotFound
		}
		return LoginRequestState{}, err
	}
	return decodeLoginRequestState(data, now)
}

func (s *Store) SaveSSOSession(token string, session SSOSession) error {
	token = strings.TrimSpace(token)
	if token == "" || session.UserID == "" {
		return errors.New("SSO session token and user are required")
	}
	ttl := time.Until(session.ExpiresAt)
	if ttl <= 0 {
		return ErrExpired
	}
	ctx := context.Background()
	sessionKey := s.redisKey("sso_session", tokenHash(token))
	userIndexKey := s.redisKey("sso_session_user", session.UserID)
	pipe := s.redis.Pipeline()
	pipe.Set(ctx, sessionKey, mustJSON(session), ttl)
	pipe.SAdd(ctx, userIndexKey, sessionKey)
	pipe.ExpireNX(ctx, userIndexKey, ttl)
	pipe.ExpireGT(ctx, userIndexKey, ttl)
	_, err := pipe.Exec(ctx)
	return err
}

func (s *Store) SSOSession(token string, now time.Time) (SSOSession, error) {
	token = strings.TrimSpace(token)
	if token == "" {
		return SSOSession{}, ErrNotFound
	}
	data, err := s.redis.Get(context.Background(), s.redisKey("sso_session", tokenHash(token))).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return SSOSession{}, ErrNotFound
		}
		return SSOSession{}, err
	}
	var session SSOSession
	if err := json.Unmarshal(data, &session); err != nil {
		return SSOSession{}, err
	}
	if !now.Before(session.ExpiresAt) {
		return SSOSession{}, ErrExpired
	}
	return session, nil
}

func (s *Store) TouchSSOSession(token string, session SSOSession, now time.Time) error {
	if !now.Before(session.ExpiresAt) {
		return ErrExpired
	}
	session.LastUsedAt = now
	// XX cannot resurrect a session removed concurrently by logout.
	ok, err := s.redis.SetXX(context.Background(), s.redisKey("sso_session", tokenHash(token)), mustJSON(session), time.Until(session.ExpiresAt)).Result()
	if err != nil {
		return err
	}
	if !ok {
		return ErrNotFound
	}
	return nil
}

// Renew the shared browser deadline and its SSO credential atomically. Neither
// an expired credential nor a concurrent logout may be resurrected by renewal.
func (s *Store) RenewSSOSession(token string, session SSOSession, now time.Time, ttl time.Duration) error {
	if !now.Before(session.ExpiresAt) || session.BrowserSessionID == "" || ttl <= 0 {
		return ErrExpired
	}
	session.LastUsedAt = now
	session.ExpiresAt = now.Add(ttl)
	script := redis.NewScript(`
		if redis.call('GET', KEYS[1]) ~= ARGV[1] or redis.call('EXISTS', KEYS[2]) == 0 then return 0 end
		redis.call('PEXPIREAT', KEYS[1], ARGV[3])
		redis.call('SADD', KEYS[4], KEYS[1])
		redis.call('PEXPIREAT', KEYS[4], ARGV[3], 'NX')
		redis.call('PEXPIREAT', KEYS[4], ARGV[3], 'GT')
		redis.call('SET', KEYS[2], ARGV[2], 'XX', 'PXAT', ARGV[3])
		redis.call('SADD', KEYS[3], KEYS[2])
		redis.call('PEXPIREAT', KEYS[3], ARGV[3], 'NX')
		redis.call('PEXPIREAT', KEYS[3], ARGV[3], 'GT')
		return 1`)
	updated, err := script.Run(context.Background(), s.redis, []string{
		s.redisKey(browserSessionKeyKind, session.BrowserSessionID),
		s.redisKey("sso_session", tokenHash(token)),
		s.redisKey("sso_session_user", session.UserID),
		s.redisKey(browserSessionUserIndexKind, session.UserID),
	}, session.UserID, mustJSON(session), session.ExpiresAt.UnixMilli()).Int()
	if err != nil {
		return err
	}
	if updated == 0 {
		return ErrExpired
	}
	return nil
}

func (s *Store) DeleteSSOSession(token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	ctx := context.Background()
	sessionKey := s.redisKey("sso_session", tokenHash(token))
	data, err := s.redis.Get(ctx, sessionKey).Bytes()
	if err != nil && !errors.Is(err, redis.Nil) {
		return err
	}
	pipe := s.redis.Pipeline()
	pipe.Del(ctx, sessionKey)
	if err == nil {
		var session SSOSession
		if json.Unmarshal(data, &session) == nil && session.UserID != "" {
			pipe.SRem(ctx, s.redisKey("sso_session_user", session.UserID), sessionKey)
		}
	}
	_, err = pipe.Exec(ctx)
	return err
}

func (s *Store) RevokeSSOSessionsByUser(userID string) error {
	userID = strings.TrimSpace(userID)
	if userID == "" {
		return nil
	}
	ctx := context.Background()
	indexKey := s.redisKey("sso_session_user", userID)
	keys, err := s.redis.SMembers(ctx, indexKey).Result()
	if err != nil {
		return err
	}
	var browserSessionIDs []string
	if len(keys) > 0 {
		values, err := s.redis.MGet(ctx, keys...).Result()
		if err != nil {
			return err
		}
		for _, value := range values {
			raw, ok := value.(string)
			if !ok || raw == "" {
				continue
			}
			var session SSOSession
			if json.Unmarshal([]byte(raw), &session) == nil && session.UserID == userID && session.BrowserSessionID != "" {
				browserSessionIDs = append(browserSessionIDs, session.BrowserSessionID)
			}
		}
	}
	pipe := s.redis.Pipeline()
	if len(keys) > 0 {
		pipe.Del(ctx, keys...)
	}
	pipe.Del(ctx, indexKey)
	if _, err = pipe.Exec(ctx); err != nil {
		return err
	}
	return s.revokeBrowserSessionsByUser(userID, browserSessionIDs...)
}

func decodeLoginRequestState(data []byte, now time.Time) (LoginRequestState, error) {
	var state LoginRequestState
	if err := json.Unmarshal(data, &state); err != nil {
		return LoginRequestState{}, err
	}
	if now.After(state.ExpiresAt) {
		return LoginRequestState{}, ErrExpired
	}
	return state, nil
}

func (s *Store) SaveAuthCode(code AuthCode) error {
	ttl := time.Until(code.ExpiresAt)
	if ttl <= 0 {
		return ErrExpired
	}
	return s.redis.Set(context.Background(), s.redisKey("auth_code", code.Code), mustJSON(code), ttl).Err()
}

func (s *Store) ConsumeAuthCode(code string, now time.Time) (AuthCode, error) {
	data, err := s.redis.GetDel(context.Background(), s.redisKey("auth_code", code)).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return AuthCode{}, ErrNotFound
		}
		return AuthCode{}, err
	}
	var authCode AuthCode
	if err := json.Unmarshal(data, &authCode); err != nil {
		return AuthCode{}, err
	}
	if now.After(authCode.ExpiresAt) {
		return AuthCode{}, ErrExpired
	}
	return authCode, nil
}

func (s *Store) SaveAccessToken(token AccessToken) error {
	ttl := time.Until(token.ExpiresAt)
	if ttl <= 0 {
		return ErrExpired
	}
	tokenText := token.Token
	token.Token = ""
	ctx := context.Background()
	tokenKey := s.redisKey("access_token", tokenHash(tokenText))
	pipe := s.redis.Pipeline()
	pipe.Set(ctx, tokenKey, mustJSON(token), ttl)
	if token.SessionFamilyID != "" {
		indexKey := s.accessTokenSessionIndexKey(token.UserID, token.SessionFamilyID)
		pipe.SAdd(ctx, indexKey, tokenKey)
		pipe.ExpireNX(ctx, indexKey, ttl)
		pipe.ExpireGT(ctx, indexKey, ttl)
	}
	if token.CredentialID != "" {
		indexKey := s.accessTokenCredentialIndexKey(token.CredentialID)
		pipe.SAdd(ctx, indexKey, tokenKey)
		pipe.ExpireNX(ctx, indexKey, ttl)
		pipe.ExpireGT(ctx, indexKey, ttl)
	}
	_, err := pipe.Exec(ctx)
	return err
}

func (s *Store) AccessToken(token string, now time.Time) (AccessToken, error) {
	data, err := s.redis.Get(context.Background(), s.redisKey("access_token", tokenHash(token))).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return AccessToken{}, ErrNotFound
		}
		return AccessToken{}, err
	}
	var accessToken AccessToken
	if err := json.Unmarshal(data, &accessToken); err != nil {
		return AccessToken{}, err
	}
	if now.After(accessToken.ExpiresAt) {
		return AccessToken{}, ErrExpired
	}
	if accessToken.SessionFamilyID != "" && accessToken.BrowserSessionID == "" {
		return AccessToken{}, ErrExpired
	}
	if accessToken.BrowserSessionID != "" {
		if err := s.CheckBrowserSession(accessToken.BrowserSessionID, accessToken.UserID); err != nil {
			return AccessToken{}, err
		}
	}
	accessToken.Token = token
	return accessToken, nil
}

func (s *Store) DeleteAccessToken(token string) error {
	token = strings.TrimSpace(token)
	if token == "" {
		return nil
	}
	ctx := context.Background()
	tokenKey := s.redisKey("access_token", tokenHash(token))
	data, err := s.redis.Get(ctx, tokenKey).Bytes()
	if err != nil {
		if errors.Is(err, redis.Nil) {
			return nil
		}
		return err
	}

	var accessToken AccessToken
	if err := json.Unmarshal(data, &accessToken); err != nil {
		return s.redis.Del(ctx, tokenKey).Err()
	}
	pipe := s.redis.Pipeline()
	pipe.Del(ctx, tokenKey)
	if accessToken.UserID != "" && accessToken.SessionFamilyID != "" {
		pipe.SRem(ctx, s.accessTokenSessionIndexKey(accessToken.UserID, accessToken.SessionFamilyID), tokenKey)
	}
	if accessToken.CredentialID != "" {
		pipe.SRem(ctx, s.accessTokenCredentialIndexKey(accessToken.CredentialID), tokenKey)
	}
	_, err = pipe.Exec(ctx)
	return err
}

func (s *Store) SaveLoginEvent(event LoginEvent) error {
	_, err := s.db.Exec(`INSERT INTO login_events
		(id, user_id, client_id, identity_provider, identifier, ip_address, user_agent, success, failure_reason, created_at)
		VALUES ($1,NULLIF($2,''),$3,$4,$5,$6,$7,$8,$9,$10)`,
		event.ID, event.UserID, event.ClientID, event.IdentityProvider, event.Identifier, event.IPAddress, event.UserAgent,
		event.Success, event.FailureReason, event.CreatedAt)
	return err
}

func (s *Store) LoginEventsByUser(userID string, limit int) ([]LoginEvent, error) {
	if limit <= 0 || limit > 200 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT id, COALESCE(user_id, ''), client_id, identity_provider, identifier, ip_address, user_agent, success, failure_reason, created_at
		FROM login_events WHERE user_id=$1 ORDER BY created_at DESC LIMIT $2`, userID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var events []LoginEvent
	for rows.Next() {
		event, err := scanLoginEvent(rows)
		if err != nil {
			return nil, err
		}
		events = append(events, event)
	}
	return events, rows.Err()
}

func (s *Store) SaveAdminAuditLog(log AdminAuditLog) error {
	_, err := s.db.Exec(`INSERT INTO admin_audit_logs
		(id, actor_user_id, action, resource_type, resource_id, ip_address, user_agent, before, after, created_at)
		VALUES ($1,NULLIF($2,''),$3,$4,$5,$6,$7,$8,$9,$10)`,
		log.ID, log.ActorUserID, log.Action, log.ResourceType, log.ResourceID, log.IPAddress, log.UserAgent,
		mustJSON(log.Before), mustJSON(log.After), log.CreatedAt)
	return err
}

func (s *Store) AdminAuditLogs(limit int) ([]AdminAuditLog, error) {
	if limit <= 0 || limit > 500 {
		limit = 100
	}
	rows, err := s.db.Query(`SELECT id, COALESCE(actor_user_id, ''), action, resource_type, resource_id,
		ip_address, user_agent, before, after, created_at
		FROM admin_audit_logs ORDER BY created_at DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var logs []AdminAuditLog
	for rows.Next() {
		log, err := scanAdminAuditLog(rows)
		if err != nil {
			return nil, err
		}
		logs = append(logs, log)
	}
	return logs, rows.Err()
}

func (s *Store) SaveRefreshToken(token RefreshToken) error {
	_, err := s.db.Exec(`INSERT INTO refresh_tokens
		(id, family_id, token_hash, user_id, client_id, scope, audience, expires_at, family_expires_at, used_at, revoked_at, replaced_by, created_at, last_used_at, last_used_ip, user_agent, browser_session_id, session_idle_timeout_seconds)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
		token.ID, token.FamilyID, token.TokenHash, token.UserID, token.ClientID, mustJSON(token.Scope), token.Audience, token.ExpiresAt, token.FamilyExpiresAt,
		token.UsedAt, token.RevokedAt, token.ReplacedBy, token.CreatedAt, token.LastUsedAt, token.LastUsedIP, token.UserAgent, token.BrowserSessionID, token.SessionIdleTimeoutSeconds)
	return err
}

func (s *Store) RotateRefreshToken(tokenHashValue string, now time.Time, create func(old RefreshToken) (RefreshToken, error)) (RefreshToken, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return RefreshToken{}, err
	}
	defer tx.Rollback()

	// Serialize with RevokeUserSession before taking a row lock. A rotation
	// inserts a new row that a concurrent UPDATE's snapshot cannot see.
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtextextended(family_id, 0))
		FROM refresh_tokens WHERE token_hash=$1`, tokenHashValue); err != nil {
		return RefreshToken{}, err
	}
	old, err := scanRefreshToken(tx.QueryRow(`SELECT id, family_id, token_hash, user_id, client_id, scope, audience, expires_at, family_expires_at, used_at, revoked_at, replaced_by, created_at, last_used_at, last_used_ip, user_agent, browser_session_id, session_idle_timeout_seconds
		FROM refresh_tokens WHERE token_hash=$1 FOR UPDATE`, tokenHashValue))
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return RefreshToken{}, ErrNotFound
		}
		return RefreshToken{}, err
	}
	if !now.Before(old.ExpiresAt) || !now.Before(old.FamilyExpiresAt) {
		return RefreshToken{}, ErrExpired
	}
	if old.RevokedAt != nil || old.UsedAt != nil {
		if _, err := tx.Exec(`UPDATE refresh_tokens SET revoked_at=$2 WHERE family_id=$1 AND revoked_at IS NULL`, old.FamilyID, now); err != nil {
			return RefreshToken{}, err
		}
		if err := tx.Commit(); err != nil {
			return RefreshToken{}, err
		}
		if err := s.revokeAccessTokensForSession(old.UserID, old.FamilyID); err != nil {
			return RefreshToken{}, err
		}
		return RefreshToken{}, errors.New("refresh token has already been used or revoked")
	}

	next, err := create(old)
	if err != nil {
		return RefreshToken{}, err
	}
	if _, err := tx.Exec(`UPDATE refresh_tokens SET used_at=$2, replaced_by=$3 WHERE token_hash=$1`, old.TokenHash, now, next.ID); err != nil {
		return RefreshToken{}, err
	}
	if _, err := tx.Exec(`INSERT INTO refresh_tokens
		(id, family_id, token_hash, user_id, client_id, scope, audience, expires_at, family_expires_at, used_at, revoked_at, replaced_by, created_at, last_used_at, last_used_ip, user_agent, browser_session_id, session_idle_timeout_seconds)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15,$16,$17,$18)`,
		next.ID, next.FamilyID, next.TokenHash, next.UserID, next.ClientID, mustJSON(next.Scope), next.Audience, next.ExpiresAt, next.FamilyExpiresAt,
		next.UsedAt, next.RevokedAt, next.ReplacedBy, next.CreatedAt, next.LastUsedAt, next.LastUsedIP, next.UserAgent, next.BrowserSessionID, next.SessionIdleTimeoutSeconds); err != nil {
		return RefreshToken{}, err
	}
	return next, tx.Commit()
}

func (s *Store) DeleteExpiredRefreshTokens(ctx context.Context, before time.Time, batchSize int) (int64, error) {
	if batchSize <= 0 {
		batchSize = refreshTokenCleanupBatchSize
	}
	result, err := s.db.ExecContext(ctx, `DELETE FROM refresh_tokens
		WHERE id IN (
			SELECT id FROM refresh_tokens
			WHERE expires_at < $1
			ORDER BY expires_at ASC
			LIMIT $2
			FOR UPDATE SKIP LOCKED
		)`, before.UTC(), batchSize)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *Store) UserSessions(userID string, now time.Time) ([]UserSession, error) {
	rows, err := s.db.Query(`SELECT id, family_id, token_hash, user_id, client_id, scope, audience, expires_at, family_expires_at, used_at, revoked_at, replaced_by, created_at, last_used_at, last_used_ip, user_agent, browser_session_id, session_idle_timeout_seconds
		FROM refresh_tokens WHERE user_id=$1 ORDER BY created_at DESC`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	families := make(map[string][]RefreshToken)
	for rows.Next() {
		token, err := scanRefreshToken(rows)
		if err != nil {
			return nil, err
		}
		families[token.FamilyID] = append(families[token.FamilyID], token)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	sessions := make([]UserSession, 0, len(families))
	for familyID, tokens := range families {
		if len(tokens) == 0 {
			continue
		}
		session := sessionFromRefreshTokens(familyID, tokens, now)
		sessions = append(sessions, session)
	}
	sort.Slice(sessions, func(i, j int) bool {
		return sessions[i].LastUsedAt.After(sessions[j].LastUsedAt)
	})
	return sessions, nil
}

func (s *Store) RevokeUserSession(userID, familyID string, now time.Time) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	// Use a separate statement so UPDATE sees any just-committed successor.
	var ignored any
	err = tx.QueryRow(`SELECT pg_advisory_xact_lock(hashtextextended(family_id, 0))
		FROM refresh_tokens WHERE user_id=$1 AND family_id=$2 LIMIT 1`, userID, familyID).Scan(&ignored)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE refresh_tokens SET revoked_at=$3 WHERE user_id=$1 AND family_id=$2 AND revoked_at IS NULL`, userID, familyID, now); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	return s.revokeAccessTokensForSession(userID, familyID)
}

// Deletion must use its existing transaction, not borrow another pool connection.
type revocationDB interface {
	Query(string, ...any) (*sql.Rows, error)
	Exec(string, ...any) (sql.Result, error)
}

func (s *Store) RevokeUserSessions(userID string, now time.Time) error {
	return s.revokeUserSessions(s.db, userID, now)
}

func (s *Store) revokeUserSessions(db revocationDB, userID string, now time.Time) error {
	rows, err := db.Query(`SELECT DISTINCT family_id, browser_session_id FROM refresh_tokens WHERE user_id=$1`, userID)
	if err != nil {
		return err
	}
	defer rows.Close()

	familySeen := make(map[string]struct{})
	var familyIDs []string
	var browserSessionIDs []string
	for rows.Next() {
		var familyID, browserSessionID string
		if err := rows.Scan(&familyID, &browserSessionID); err != nil {
			return err
		}
		if _, ok := familySeen[familyID]; !ok {
			familySeen[familyID] = struct{}{}
			familyIDs = append(familyIDs, familyID)
		}
		if browserSessionID != "" {
			browserSessionIDs = append(browserSessionIDs, browserSessionID)
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	if _, err := db.Exec(`UPDATE refresh_tokens SET revoked_at=$2 WHERE user_id=$1 AND revoked_at IS NULL`, userID, now); err != nil {
		return err
	}
	for _, familyID := range familyIDs {
		if err := s.revokeAccessTokensForSession(userID, familyID); err != nil {
			return err
		}
	}
	return s.revokeBrowserSessionsByUser(userID, browserSessionIDs...)
}

func (s *Store) DeleteUserEphemeralState(userID string) error {
	ctx := context.Background()
	patterns := []string{
		s.redisKey("account_contact_verification_code", userID, "*"),
		s.redisKey("account_deletion_code", userID, "*"),
		s.redisKey("account_deletion_code_cooldown", userID, "*"),
		s.redisKey("reauthentication_code", userID, "*"),
		s.redisKey("recent_authentication", userID, "*"),
		s.redisKey("access_token_session", userID, "*"),
		s.redisKey("sso_session_user", userID),
		s.redisKey(browserSessionUserIndexKind, userID),
	}
	for _, pattern := range patterns {
		iterator := s.redis.Scan(ctx, 0, pattern, 0).Iterator()
		keys := make([]string, 0)
		for iterator.Next(ctx) {
			keys = append(keys, iterator.Val())
		}
		if err := iterator.Err(); err != nil {
			return err
		}
		if len(keys) > 0 {
			if err := s.redis.Del(ctx, keys...).Err(); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) RevokeOtherUserSessions(userID, keepFamilyID string, now time.Time) error {
	rows, err := s.db.Query(`UPDATE refresh_tokens SET revoked_at=$3
		WHERE user_id=$1 AND family_id<>$2 AND revoked_at IS NULL
		RETURNING family_id`, userID, keepFamilyID, now)
	if err != nil {
		return err
	}
	familyIDs := map[string]struct{}{}
	for rows.Next() {
		var familyID string
		if err := rows.Scan(&familyID); err != nil {
			_ = rows.Close()
			return err
		}
		familyIDs[familyID] = struct{}{}
	}
	if err := rows.Close(); err != nil {
		return err
	}
	if err := rows.Err(); err != nil {
		return err
	}
	for familyID := range familyIDs {
		if err := s.revokeAccessTokensForSession(userID, familyID); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) revokeAccessTokensForSession(userID, familyID string) error {
	ctx := context.Background()
	indexKey := s.accessTokenSessionIndexKey(userID, familyID)
	tokenKeys, err := s.redis.SMembers(ctx, indexKey).Result()
	if err != nil {
		return err
	}
	if len(tokenKeys) == 0 {
		return s.redis.Del(ctx, indexKey).Err()
	}
	keys := append(tokenKeys, indexKey)
	return s.redis.Del(ctx, keys...).Err()
}

func (s *Store) accessTokenSessionIndexKey(userID, familyID string) string {
	return s.redisKey("access_token_session", userID, familyID)
}

func (s *Store) SigningKeys() ([]StoredSigningKey, error) {
	rows, err := s.db.Query(`SELECT kid, private_key_ciphertext, status, created_at, activated_at, retire_at, expires_at FROM signing_keys`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var keys []StoredSigningKey
	for rows.Next() {
		var key StoredSigningKey
		if err := rows.Scan(&key.KID, &key.PrivateKeyCiphertext, &key.Status, &key.CreatedAt, &key.ActivatedAt, &key.RetireAt, &key.ExpiresAt); err != nil {
			return nil, err
		}
		keys = append(keys, key)
	}
	return keys, rows.Err()
}

func (s *Store) SaveSigningKey(key StoredSigningKey) error {
	_, err := s.db.Exec(`INSERT INTO signing_keys
		(kid, private_key_ciphertext, status, created_at, activated_at, retire_at, expires_at)
		VALUES ($1,$2,$3,$4,$5,$6,$7)
		ON CONFLICT (kid) DO UPDATE SET private_key_ciphertext=$2, status=$3, created_at=$4, activated_at=$5, retire_at=$6, expires_at=$7`,
		key.KID, key.PrivateKeyCiphertext, key.Status, key.CreatedAt, key.ActivatedAt, key.RetireAt, key.ExpiresAt)
	return err
}

func (s *Store) UpdateSigningKeyLifecycle(kid, status string, retireAt, expiresAt time.Time) error {
	_, err := s.db.Exec(`UPDATE signing_keys SET status=$2, retire_at=$3, expires_at=$4 WHERE kid=$1`, kid, status, retireAt, expiresAt)
	return err
}

func (s *Store) DeleteExpiredSigningKeys(now time.Time) (int64, error) {
	result, err := s.db.Exec(`DELETE FROM signing_keys WHERE status <> $1 AND expires_at < $2`, signingKeyActive, now)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (s *Store) WithSigningKeyRotationLock(ctx context.Context, fn func() error) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock($1)`, signingKeyRotationLockID); err != nil {
		return err
	}
	if err := fn(); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) IncrementRateLimit(key string, limit int, window time.Duration) (bool, time.Duration, error) {
	if limit <= 0 || window <= 0 {
		return true, 0, nil
	}
	ctx := context.Background()
	redisKey := s.redisKey("rate_limit", key)
	pipe := s.redis.TxPipeline()
	count := pipe.Incr(ctx, redisKey)
	pipe.ExpireNX(ctx, redisKey, window)
	ttl := pipe.PTTL(ctx, redisKey)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, 0, err
	}
	return count.Val() <= int64(limit), ttl.Val(), nil
}

func (s *Store) ResetRateLimit(key string) error {
	return s.redis.Del(context.Background(), s.redisKey("rate_limit", key)).Err()
}

func (s *Store) Close() error {
	if s == nil {
		return nil
	}
	if err := s.redis.Close(); err != nil {
		_ = s.db.Close()
		return err
	}
	return s.db.Close()
}

type scanner interface {
	Scan(dest ...any) error
}

func (s *Store) scanClient(row scanner) (Client, error) {
	var client Client
	var redirectURIsJSON, scopesJSON, grantTypesJSON, resourcesJSON, introspectionResourcesJSON, loginWaysJSON, authMethodsJSON []byte
	err := row.Scan(&client.ID, &client.Secret, &client.Name, &client.WorkloadID, &redirectURIsJSON, &scopesJSON, &grantTypesJSON,
		&resourcesJSON, &introspectionResourcesJSON, &loginWaysJSON, &client.DefaultIdentityProvider, &authMethodsJSON,
		&client.Disabled, &client.CreatedAt, &client.UpdatedAt, &client.SessionIdleTimeoutSeconds, &client.AccountCenterSelfService)
	if err != nil {
		return Client{}, err
	}
	if err := json.Unmarshal(redirectURIsJSON, &client.RedirectURIs); err != nil {
		return Client{}, err
	}
	if err := json.Unmarshal(scopesJSON, &client.AllowedScopes); err != nil {
		return Client{}, err
	}
	if err := json.Unmarshal(grantTypesJSON, &client.GrantTypes); err != nil {
		return Client{}, err
	}
	if err := json.Unmarshal(resourcesJSON, &client.AllowedResources); err != nil {
		return Client{}, err
	}
	if err := json.Unmarshal(introspectionResourcesJSON, &client.IntrospectionResources); err != nil {
		return Client{}, err
	}
	if err := json.Unmarshal(loginWaysJSON, &client.AllowedLoginWays); err != nil {
		return Client{}, err
	}
	if len(authMethodsJSON) == 0 {
		client.TokenEndpointAuthMethods = append([]string(nil), defaultTokenEndpointAuthMethods...)
	} else if err := json.Unmarshal(authMethodsJSON, &client.TokenEndpointAuthMethods); err != nil {
		return Client{}, err
	}
	if len(client.TokenEndpointAuthMethods) == 0 {
		client.TokenEndpointAuthMethods = append([]string(nil), defaultTokenEndpointAuthMethods...)
	}
	return client, nil
}

func (s *Store) identityProviderForStorage(provider IdentityProvider) (IdentityProvider, error) {
	stored := provider
	encryptedClientSecret, err := encryptSecret(stored.UpstreamClientSecret, s.providerSecretEncryptionKey)
	if err != nil {
		return IdentityProvider{}, err
	}
	encryptedSecretConfig, err := encryptSecretMap(stored.SecretConfig, s.providerSecretEncryptionKey)
	if err != nil {
		return IdentityProvider{}, err
	}
	stored.UpstreamClientSecret = encryptedClientSecret
	stored.SecretConfig = encryptedSecretConfig
	return stored, nil
}

func (s *Store) scanIdentityProvider(row scanner) (IdentityProvider, error) {
	provider, err := scanIdentityProvider(row)
	if err != nil {
		return IdentityProvider{}, err
	}
	decryptedClientSecret, err := decryptSecret(provider.UpstreamClientSecret, s.providerSecretEncryptionKey)
	if err != nil {
		return IdentityProvider{}, err
	}
	decryptedSecretConfig, err := decryptSecretMap(provider.SecretConfig, s.providerSecretEncryptionKey)
	if err != nil {
		return IdentityProvider{}, err
	}
	provider.UpstreamClientSecret = decryptedClientSecret
	provider.SecretConfig = decryptedSecretConfig
	return provider, nil
}

func scanIdentityProvider(row scanner) (IdentityProvider, error) {
	var provider IdentityProvider
	var scopesJSON, configJSON, secretConfigJSON []byte
	err := row.Scan(&provider.ID, &provider.Type, &provider.Name, &provider.Issuer, &provider.AuthorizationEndpoint,
		&provider.TokenEndpoint, &provider.JWKSURI, &provider.UserInfoEndpoint, &provider.UpstreamClientID, &provider.UpstreamClientSecret,
		&scopesJSON, &configJSON, &secretConfigJSON, &provider.Enabled, &provider.CreatedAt, &provider.UpdatedAt)
	if err != nil {
		return IdentityProvider{}, err
	}
	if err := json.Unmarshal(scopesJSON, &provider.Scopes); err != nil {
		return IdentityProvider{}, err
	}
	if err := json.Unmarshal(configJSON, &provider.Config); err != nil {
		return IdentityProvider{}, err
	}
	if err := json.Unmarshal(secretConfigJSON, &provider.SecretConfig); err != nil {
		return IdentityProvider{}, err
	}
	return provider, nil
}

func scanUser(row scanner) (User, error) {
	var user User
	var email, phone sql.NullString
	err := row.Scan(&user.ID, &user.Subject, &user.Name, &email, &user.EmailVerified, &phone, &user.PhoneVerified, &user.IsAdmin, &user.Disabled, &user.CreatedAt)
	if err != nil {
		return User{}, err
	}
	if email.Valid {
		user.Email = email.String
	}
	if phone.Valid {
		user.Phone = phone.String
	}
	return user, nil
}

func scanUserWithInserted(row scanner) (User, bool, error) {
	var user User
	var email, phone sql.NullString
	var inserted bool
	err := row.Scan(&user.ID, &user.Subject, &user.Name, &email, &user.EmailVerified, &phone, &user.PhoneVerified, &user.IsAdmin, &user.Disabled, &user.CreatedAt, &inserted)
	if err != nil {
		return User{}, false, err
	}
	if email.Valid {
		user.Email = email.String
	}
	if phone.Valid {
		user.Phone = phone.String
	}
	return user, inserted, nil
}

func scanExternalIdentity(row scanner) (ExternalIdentity, error) {
	var identity ExternalIdentity
	err := row.Scan(&identity.Issuer, &identity.Subject, &identity.UserID, &identity.CreatedAt)
	return identity, err
}

func scanRefreshToken(row scanner) (RefreshToken, error) {
	var token RefreshToken
	var scopeJSON []byte
	var usedAt, revokedAt, lastUsedAt sql.NullTime
	err := row.Scan(&token.ID, &token.FamilyID, &token.TokenHash, &token.UserID, &token.ClientID, &scopeJSON, &token.Audience,
		&token.ExpiresAt, &token.FamilyExpiresAt, &usedAt, &revokedAt, &token.ReplacedBy, &token.CreatedAt, &lastUsedAt, &token.LastUsedIP, &token.UserAgent, &token.BrowserSessionID, &token.SessionIdleTimeoutSeconds)
	if err != nil {
		return RefreshToken{}, err
	}
	if err := json.Unmarshal(scopeJSON, &token.Scope); err != nil {
		return RefreshToken{}, err
	}
	if token.Audience == "" {
		token.Audience = token.ClientID
	}
	if usedAt.Valid {
		token.UsedAt = &usedAt.Time
	}
	if revokedAt.Valid {
		token.RevokedAt = &revokedAt.Time
	}
	if lastUsedAt.Valid {
		token.LastUsedAt = &lastUsedAt.Time
	}
	return token, nil
}

func scanLoginEvent(row scanner) (LoginEvent, error) {
	var event LoginEvent
	err := row.Scan(&event.ID, &event.UserID, &event.ClientID, &event.IdentityProvider, &event.Identifier,
		&event.IPAddress, &event.UserAgent, &event.Success, &event.FailureReason, &event.CreatedAt)
	return event, err
}

func scanAdminAuditLog(row scanner) (AdminAuditLog, error) {
	var log AdminAuditLog
	var beforeJSON, afterJSON []byte
	err := row.Scan(&log.ID, &log.ActorUserID, &log.Action, &log.ResourceType, &log.ResourceID,
		&log.IPAddress, &log.UserAgent, &beforeJSON, &afterJSON, &log.CreatedAt)
	if err != nil {
		return AdminAuditLog{}, err
	}
	if err := json.Unmarshal(beforeJSON, &log.Before); err != nil {
		return AdminAuditLog{}, err
	}
	if err := json.Unmarshal(afterJSON, &log.After); err != nil {
		return AdminAuditLog{}, err
	}
	return log, nil
}

func sessionFromRefreshTokens(familyID string, tokens []RefreshToken, now time.Time) UserSession {
	latest := tokens[0]
	createdAt := latest.CreatedAt
	lastUsedAt := refreshTokenActivityTime(latest)
	expiresAt := latest.ExpiresAt
	active := false
	var revokedAt *time.Time

	for _, token := range tokens {
		if token.CreatedAt.Before(createdAt) {
			createdAt = token.CreatedAt
		}
		if token.ExpiresAt.After(expiresAt) {
			expiresAt = token.ExpiresAt
		}
		activityTime := refreshTokenActivityTime(token)
		if activityTime.After(lastUsedAt) {
			lastUsedAt = activityTime
			latest = token
		}
		if token.UsedAt == nil && token.RevokedAt == nil && now.Before(token.ExpiresAt) {
			active = true
		}
		if token.RevokedAt != nil && (revokedAt == nil || token.RevokedAt.After(*revokedAt)) {
			revokedAt = token.RevokedAt
		}
	}

	return UserSession{
		FamilyID:   familyID,
		UserID:     latest.UserID,
		ClientID:   latest.ClientID,
		Scope:      append([]string(nil), latest.Scope...),
		CreatedAt:  createdAt,
		LastUsedAt: lastUsedAt,
		ExpiresAt:  expiresAt,
		RevokedAt:  revokedAt,
		LastUsedIP: latest.LastUsedIP,
		UserAgent:  latest.UserAgent,
		Active:     active,
	}
}

func refreshTokenActivityTime(token RefreshToken) time.Time {
	if token.LastUsedAt != nil {
		return *token.LastUsedAt
	}
	if token.UsedAt != nil {
		return *token.UsedAt
	}
	return token.CreatedAt
}

func mustJSON(value any) []byte {
	if value == nil {
		value = map[string]string{}
	}
	data, err := json.Marshal(value)
	if err != nil {
		panic(fmt.Sprintf("marshal json: %v", err))
	}
	return data
}

func mustStringArrayJSON(value []string) []byte {
	if value == nil {
		value = []string{}
	}
	return mustJSON(value)
}

func (s *Store) redisKey(parts ...string) string {
	clean := make([]string, 0, len(parts)+1)
	if s.redisPrefix != "" {
		clean = append(clean, s.redisPrefix)
	}
	for _, part := range parts {
		part = strings.Trim(part, ":")
		if part != "" {
			clean = append(clean, part)
		}
	}
	return strings.Join(clean, ":")
}

func newUser(now time.Time) User {
	id := "usr_" + randomToken(16)
	return User{
		ID:        id,
		Subject:   id,
		CreatedAt: now,
	}
}

func externalIdentityKey(issuer, sub string) string {
	return strings.TrimRight(issuer, "/") + "|" + sub
}
