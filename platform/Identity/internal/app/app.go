package app

import (
	"context"
	"errors"
	"net/http"
	"net/netip"
	"time"

	"github.com/antu58/paico/platform/Identity/internal/pageprobe"
)

type App struct {
	loginPageProbe *pageprobe.Probe
	config         Config
	signingKeys    *SigningKeyManager
	store          *Store
	httpClient     *http.Client
	jwksCache      *JWKSCache
	trustedProxies []netip.Prefix
}

func New(config Config) (*App, error) {
	config = config.withDefaults()
	if config.Issuer == "" {
		return nil, errors.New("issuer is required")
	}
	if err := config.validateForStartup(); err != nil {
		return nil, err
	}
	if config.SigningKeyEncryptionKey == "" {
		return nil, errors.New("signing key encryption key is required")
	}
	if config.ProviderSecretEncryptionKey == "" {
		return nil, errors.New("provider secret encryption key is required")
	}
	if err := validateEncryptionSecrets(config.SigningKeyEncryptionKey, config.ProviderSecretEncryptionKey); err != nil {
		return nil, err
	}
	defaultScopes, err := normalizeScopes(config.DefaultScopes)
	if err != nil {
		return nil, err
	}
	config.DefaultScopes = defaultScopes
	trustedProxies, err := parseTrustedProxyCIDRs(config.TrustedProxyCIDRs)
	if err != nil {
		return nil, err
	}

	store, err := NewStore(config)
	if err != nil {
		return nil, err
	}

	signingKeys, err := NewSigningKeyManager(store, config.KeyID, config.SigningKeyTTL, config.SigningKeyRetiringTTL, config.SigningKeyEncryptionKey)
	if err != nil {
		return nil, err
	}

	httpClient := newExternalHTTPClientWithPolicy(config.ExternalHTTPTimeout, !config.isProduction())
	return &App{
		loginPageProbe: pageprobe.New(),
		config:         config,
		signingKeys:    signingKeys,
		store:          store,
		httpClient:     httpClient,
		jwksCache:      NewJWKSCache(httpClient, config.UpstreamJWKSTTL),
		trustedProxies: trustedProxies,
	}, nil
}

func (a *App) StartBackgroundTasks(ctx context.Context) {
	a.signingKeys.StartAutoRotation(ctx, a.config.SigningKeyRotationInterval)
	a.startRefreshTokenCleanup(ctx)
	a.startUserLifecycleOutboxWorker(ctx)
}

func (a *App) Close() error {
	return a.store.Close()
}

func (a *App) Routes() http.Handler {
	mux := http.NewServeMux()
	a.mountCommonRoutes(mux)
	a.mountAuthorizationServerRoutes(mux)
	a.mountLoginRoutes(mux)
	a.mountAdminRoutes(mux)
	return a.withFrontendCORS(mux, append([]string{a.config.LoginFrontendURL, a.config.DefaultLoginFrontendURL}, a.config.accountFrontendURLs()...)...)
}

func (a *App) mountCommonRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /", a.handleIndex)
	mux.HandleFunc("GET /api/capabilities", a.handleCapabilities)
	mux.HandleFunc("GET /healthz", a.handleHealthz)
	mux.HandleFunc("GET /readyz", a.handleReadyz)
}

func (a *App) mountAuthorizationServerRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /.well-known/openid-configuration", a.handleDiscovery)
	mux.HandleFunc("GET /oauth2/jwks", a.handleJWKS)
	mux.HandleFunc("GET /oauth2/authorize", a.handleAuthorize)
	mux.HandleFunc("POST /oauth2/authorize", a.handleAuthorize)
	mux.HandleFunc("POST /oauth2/token", a.handleToken)
	mux.HandleFunc("POST /oauth2/introspect", a.handleIntrospection)
	mux.HandleFunc("GET /oauth2/userinfo", a.handleUserInfo)
	mux.HandleFunc("POST /oauth2/userinfo", a.handleUserInfo)
	mux.HandleFunc("POST /api/logout", a.handleLogout)
	mux.HandleFunc("GET /api/sessions", a.handleListSessions)
	mux.HandleFunc("DELETE /api/sessions/{family_id}", a.handleRevokeSession)
	mux.HandleFunc("GET /api/login-history", a.handleListLoginHistory)
	mux.HandleFunc("GET /api/me", a.handleGetMe)
	mux.HandleFunc("GET /api/me/invite-code", a.handleMyInviteCode)
	mux.HandleFunc("POST /api/me/invite-code", a.handleMyInviteCode)
	mux.HandleFunc("PATCH /api/me", a.handleUpdateMe)
	mux.HandleFunc("POST /api/reauth/verification-codes", a.handleCreateReauthenticationCode)
	mux.HandleFunc("POST /api/reauth", a.handleReauthenticate)
	mux.HandleFunc("POST /api/me/verification-codes", a.handleLegacyContactChange)
	mux.HandleFunc("PUT /api/me/email", a.handleLegacyContactChange)
	mux.HandleFunc("PUT /api/me/phone", a.handleLegacyContactChange)
	mux.HandleFunc("POST /api/me/contact-changes", a.handleStartContactChange)
	mux.HandleFunc("POST /api/me/contact-changes/{change_id}/{step}", a.handleContactChange)
	mux.HandleFunc("POST /api/me/deletion/verification-codes", a.handleCreateAccountDeletionCode)
	mux.HandleFunc("POST /api/me/deletion", a.handleDeleteMyAccount)
	mux.HandleFunc("GET /api/me/personal-access-tokens", a.handleListMyPersonalAccessTokens)
	mux.HandleFunc("POST /api/me/personal-access-tokens", a.handleCreateMyPersonalAccessToken)
	mux.HandleFunc("DELETE /api/me/personal-access-tokens/{token_id}", a.handleRevokeMyPersonalAccessToken)
}

func (a *App) mountLoginRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /oauth2/login-options", a.handleLoginOptions)
	mux.HandleFunc("GET /oauth2/login-context", a.handleLoginContext)
	mux.HandleFunc("POST /oauth2/browser-session", a.handleRenewBrowserSession)
	mux.HandleFunc("GET /oauth2/providers/{provider_id}/callback", a.handleUpstreamProviderCallback)
	mux.HandleFunc("POST /oauth2/providers/{provider_id}/callback", a.handleUpstreamProviderCallback)
	mux.HandleFunc("POST /oauth2/providers/{provider_id}/id-token/transactions", a.handleCreateUpstreamIDTokenTransaction)
	mux.HandleFunc("POST /oauth2/providers/{provider_id}/id-token", a.handleUpstreamIDTokenLogin)
	mux.HandleFunc("POST /login/codes", a.handleCreateVerificationCode)
	mux.HandleFunc("POST /login", a.handleLogin)
	mux.HandleFunc("POST /login/activate", a.handleInviteActivation)
}

func (a *App) mountAdminRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/directory/users", a.handleDirectoryUsers)
	mux.HandleFunc("POST /api/directory/users", a.handleDirectoryProvision)
	mux.HandleFunc("DELETE /api/directory/users/{sub}", a.handleDirectoryDelete)
	mux.HandleFunc("GET /admin/workloads", a.handleListWorkloads)
	mux.HandleFunc("POST /admin/workloads", a.handleCreateWorkload)
	mux.HandleFunc("GET /admin/workloads/{workload_id}", a.handleGetWorkload)
	mux.HandleFunc("PATCH /admin/workloads/{workload_id}", a.handleUpdateWorkload)
	mux.HandleFunc("DELETE /admin/workloads/{workload_id}", a.handleDeleteWorkload)
	mux.HandleFunc("GET /admin/clients", a.handleListClients)
	mux.HandleFunc("POST /admin/clients", a.handleCreateClient)
	mux.HandleFunc("GET /admin/clients/{client_id}", a.handleGetClient)
	mux.HandleFunc("PATCH /admin/clients/{client_id}", a.handleUpdateClient)
	mux.HandleFunc("DELETE /admin/clients/{client_id}", a.handleDeleteClient)
	mux.HandleFunc("POST /admin/clients/{client_id}/secrets/rotate", a.handleRotateClientSecret)
	mux.HandleFunc("GET /admin/clients/{client_id}/credentials", a.handleListOAuthClientCredentials)
	mux.HandleFunc("POST /admin/clients/{client_id}/credentials", a.handleCreateOAuthClientCredential)
	mux.HandleFunc("DELETE /admin/clients/{client_id}/credentials/{credential_id}", a.handleRevokeOAuthClientCredential)
	mux.HandleFunc("GET /admin/users", a.handleAdminListUsers)
	mux.HandleFunc("GET /admin/users/{user_id}/roles", a.handleAppRoles)
	mux.HandleFunc("PUT /admin/users/{user_id}/roles", a.handleAppRoles)
	mux.HandleFunc("GET /admin/subscribers", a.handleSubscribers)
	mux.HandleFunc("POST /admin/users", a.handleAdminCreateUser)
	mux.HandleFunc("POST /admin/users/preflight", a.handleAdminPreflightCreateUser)
	mux.HandleFunc("GET /admin/users/{user_id}", a.handleAdminGetUser)
	mux.HandleFunc("PATCH /admin/users/{user_id}", a.handleAdminUpdateUser)
	mux.HandleFunc("DELETE /admin/users/{user_id}", a.handleAdminDeleteUser)
	mux.HandleFunc("GET /admin/users/{user_id}/external-identities", a.handleAdminListUserExternalIdentities)
	mux.HandleFunc("GET /admin/users/{user_id}/sessions", a.handleAdminListUserSessions)
	mux.HandleFunc("DELETE /admin/users/{user_id}/sessions/{family_id}", a.handleAdminRevokeUserSession)
	mux.HandleFunc("GET /admin/users/{user_id}/login-history", a.handleAdminListUserLoginHistory)
	mux.HandleFunc("GET /admin/users/{user_id}/personal-access-tokens", a.handleAdminListUserPersonalAccessTokens)
	mux.HandleFunc("POST /admin/users/{user_id}/personal-access-tokens", a.handleAdminCreateUserPersonalAccessToken)
	mux.HandleFunc("DELETE /admin/users/{user_id}/personal-access-tokens/{token_id}", a.handleAdminRevokeUserPersonalAccessToken)
	mux.HandleFunc("GET /admin/registration-policy", a.handleRegistrationPolicy)
	mux.HandleFunc("PUT /admin/registration-policy", a.handleUpdateRegistrationPolicy)
	mux.HandleFunc("GET /admin/invite-codes", a.handleListInviteCodes)
	mux.HandleFunc("POST /admin/invite-codes", a.handleCreateInviteCode)
	mux.HandleFunc("GET /admin/invite-codes/{code_id}/uses", a.handleInviteCodeUses)
	mux.HandleFunc("POST /admin/invite-codes/{code_id}/revoke", a.handleRevokeInviteCode)
	mux.HandleFunc("GET /admin/audit-logs", a.handleAdminAuditLogs)
	mux.HandleFunc("GET /admin/identity-providers", a.handleListIdentityProviders)
	mux.HandleFunc("POST /admin/identity-providers", a.handleCreateIdentityProvider)
	mux.HandleFunc("GET /admin/identity-providers/{provider_id}", a.handleGetIdentityProvider)
	mux.HandleFunc("PATCH /admin/identity-providers/{provider_id}", a.handleUpdateIdentityProvider)
	mux.HandleFunc("DELETE /admin/identity-providers/{provider_id}", a.handleDeleteIdentityProvider)
	mux.HandleFunc("POST /admin/identity-providers/{provider_id}/test", a.handleTestIdentityProvider)
	mux.HandleFunc("GET /admin/signing-keys", a.handleSigningKeyStatus)
	mux.HandleFunc("POST /admin/signing-keys/rotate", a.handleRotateSigningKey)
	mux.HandleFunc("POST /admin/signing-keys/cleanup", a.handleCleanupSigningKeys)
	mux.HandleFunc("POST /admin/signing-keys/{kid}/disable", a.handleDisableSigningKey)
}

var configNow = func() time.Time {
	return time.Now()
}
