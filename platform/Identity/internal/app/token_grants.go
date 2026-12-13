package app

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

var (
	errAccountCenterTarget       = errors.New("account self-service is not allowed for this grant")
	errAccountCenterScope        = errors.New("request registered account:read or account:write scopes")
	errRefreshAccessTokenIssue   = errors.New("refresh access_token issue failed")
	errRefreshAccessTokenPersist = errors.New("refresh access_token persist failed")
)

func (a *App) handleAuthorizationCodeGrant(w http.ResponseWriter, r *http.Request) {
	client, ok := a.authenticatedClient(w, r)
	if !ok {
		return
	}
	if !slices.Contains(client.GrantTypes, grantAuthorizationCode) {
		writeOAuthError(w, http.StatusBadRequest, "unauthorized_client", "client is not allowed to use authorization_code")
		return
	}

	now := time.Now()
	authCode, err := a.store.ConsumeAuthCode(r.PostForm.Get("code"), now)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "invalid authorization code")
		return
	}
	if authCode.ClientID != client.ID || authCode.RedirectURI != r.PostForm.Get("redirect_uri") {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "authorization code does not match client or redirect_uri")
		return
	}
	if resources := r.PostForm["resource"]; len(resources) > 1 || (len(resources) == 1 && strings.TrimSpace(resources[0]) != authCode.Audience) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "resource does not match the authorization grant")
		return
	}
	if !verifyPKCE(r.PostForm.Get("code_verifier"), authCode.CodeChallenge, authCode.CodeChallengeMethod) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "invalid code_verifier")
		return
	}

	if authCode.BrowserSessionID != "" {
		if err := a.store.CheckBrowserSession(authCode.BrowserSessionID, authCode.UserID); err != nil {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "browser session ended")
			return
		}
	}
	if authCode.BrowserSessionID == "" || client.SessionIdleTimeoutSeconds > 0 {
		ttl := a.config.RefreshTokenAbsoluteTTL
		if client.SessionIdleTimeoutSeconds > 0 {
			ttl = time.Duration(client.SessionIdleTimeoutSeconds) * time.Second
		}
		var err error
		authCode.BrowserSessionID, err = a.store.newBrowserSession(authCode.UserID, ttl)
		if err != nil {
			writeOAuthError(w, 503, "temporarily_unavailable", "session service unavailable")
			return
		}
	}
	if err := a.store.CheckBrowserSession(authCode.BrowserSessionID, authCode.UserID); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "browser session ended")
		return
	}
	user, ok := a.store.User(authCode.UserID)
	if !ok || user.Disabled {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "user not found or disabled")
		return
	}
	issuedScopes := scopesAllowedForUser(user, authCode.Scope)
	authCode.Scope = issuedScopes

	idToken, err := a.issueIDToken(client.ID, user, authCode, now)
	if err != nil {
		if errors.Is(err, errOIDCClaimsNotSatisfied) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
			return
		}
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not issue id_token")
		return
	}

	refreshToken, refreshRecord := a.newRefreshToken(client.ID, user.ID, issuedScopes, authCode.Audience, "", now, a.requestIP(r), requestUserAgent(r))

	refreshRecord.BrowserSessionID = authCode.BrowserSessionID
	refreshRecord.SessionIdleTimeoutSeconds = client.SessionIdleTimeoutSeconds
	if refreshRecord.SessionIdleTimeoutSeconds > 0 {
		refreshRecord.ExpiresAt = now.Add(time.Duration(refreshRecord.SessionIdleTimeoutSeconds) * time.Second)
	}
	accessTTL, err := a.limitBrowserGrant(&refreshRecord, now)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "browser session ended")
		return
	}

	accessToken, jti, err := a.issueAccessTokenForAudience(client.ID, user, issuedScopes, authCode.Audience, accessTTL, now, refreshRecord.FamilyID)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not issue access_token")
		return
	}
	if err := a.store.SaveAccessToken(AccessToken{
		Token:            accessToken,
		JTI:              jti,
		ClientID:         client.ID,
		UserID:           user.ID,
		SessionFamilyID:  refreshRecord.FamilyID,
		BrowserSessionID: authCode.BrowserSessionID,
		Scope:            append([]string(nil), issuedScopes...),
		Audience:         refreshRecord.Audience,
		Claims:           authCode.Claims,
		ExpiresAt:        now.Add(accessTTL),
	}); err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not persist access_token")
		return
	}

	if err := a.store.SaveRefreshToken(refreshRecord); err != nil {
		if cleanupErr := a.store.DeleteAccessToken(accessToken); cleanupErr != nil {
			log.Printf("cleanup access_token after refresh_token persist failed: %v", cleanupErr)
		}
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not persist refresh_token")
		return
	}
	recentTTL := a.config.RecentAuthenticationTTL - now.Sub(authCode.AuthTime)
	if recentTTL > 0 {
		if err := a.store.MarkRecentAuthentication(user.ID, refreshRecord.FamilyID, recentTTL); err != nil {
			if revokeErr := a.store.RevokeUserSession(user.ID, refreshRecord.FamilyID, now); revokeErr != nil {
				log.Printf("revoke session after recent authentication persist failed: %v", revokeErr)
			}
			writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "could not persist authenticated session")
			return
		}
	}

	response := map[string]any{
		"access_token":       accessToken,
		"token_type":         "Bearer",
		"expires_in":         int(accessTTL.Seconds()),
		"id_token":           idToken,
		"refresh_expires_in": max(0, int(time.Until(refreshRecord.ExpiresAt).Seconds())),
		"session_renewal":    sessionRenewalMode(refreshRecord),
		"scope":              strings.Join(issuedScopes, " "),
	}
	if a.isAccountBrowserTokenRequest(r, client) {
		a.setBrowserRefreshCookie(w, refreshToken, time.Until(refreshRecord.ExpiresAt))
		response["browser_session"] = true
	} else {
		response["refresh_token"] = refreshToken
	}
	writeJSON(w, http.StatusOK, response)
}

func (a *App) handleRefreshTokenGrant(w http.ResponseWriter, r *http.Request) {
	client, ok := a.authenticatedClient(w, r)
	if !ok {
		return
	}
	if !slices.Contains(client.GrantTypes, grantRefreshToken) {
		writeOAuthError(w, http.StatusBadRequest, "unauthorized_client", "client is not allowed to use refresh_token")
		return
	}

	refreshToken := strings.TrimSpace(r.PostForm.Get("refresh_token"))
	browserSession := a.isAccountBrowserTokenRequest(r, client)
	if refreshToken == "" && browserSession {
		if cookie, err := r.Cookie(a.accountRefreshCookieName()); err == nil {
			refreshToken = strings.TrimSpace(cookie.Value)
		}
	}
	if refreshToken == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "refresh_token is required")
		return
	}

	now := time.Now()
	var nextPlain, accessToken string
	var accessTTL time.Duration
	var accessScopes []string
	next, err := a.store.RotateRefreshToken(tokenHash(refreshToken), now, func(old RefreshToken) (RefreshToken, error) {
		if old.ClientID != client.ID {
			return RefreshToken{}, errors.New("refresh token does not belong to this client")
		}
		user, ok := a.store.User(old.UserID)
		if !ok || user.Disabled {
			return RefreshToken{}, errors.New("user not found or disabled")
		}
		if old.BrowserSessionID == "" {
			return RefreshToken{}, ErrExpired
		}
		if err := a.store.CheckBrowserSession(old.BrowserSessionID, old.UserID); err != nil {
			return RefreshToken{}, err
		}
		issuedScopes := scopesAllowedForUser(user, old.Scope)

		accessAudience, scopes, err := a.refreshAccessTarget(client, old, issuedScopes, r.PostForm)
		if err != nil {
			return RefreshToken{}, err
		}
		accessScopes = scopes
		var nextRecord RefreshToken
		nextPlain, nextRecord = a.newRefreshToken(old.ClientID, old.UserID, issuedScopes, old.Audience, old.FamilyID, now, a.requestIP(r), requestUserAgent(r))
		nextRecord.BrowserSessionID = old.BrowserSessionID
		// Snapshot the policy at login. Changing client metadata never adopts an
		// existing shared SSO group or silently extends pre-upgrade grants.
		nextRecord.SessionIdleTimeoutSeconds = old.SessionIdleTimeoutSeconds
		if old.SessionIdleTimeoutSeconds > 0 {
			nextRecord.ExpiresAt = now.Add(time.Duration(old.SessionIdleTimeoutSeconds) * time.Second)
			if err := a.store.renewBrowserSession(old.BrowserSessionID, old.UserID, nextRecord.ExpiresAt); err != nil {
				return RefreshToken{}, err
			}
		}
		accessTTL, err = a.limitBrowserGrant(&nextRecord, now)
		if err != nil {
			return RefreshToken{}, err
		}
		issuedAccessToken, jti, err := a.issueAccessTokenForAudience(client.ID, user, accessScopes, accessAudience, accessTTL, now, nextRecord.FamilyID)
		if err != nil {
			return RefreshToken{}, errRefreshAccessTokenIssue
		}
		accessToken = issuedAccessToken
		if err := a.store.SaveAccessToken(AccessToken{
			Token:            accessToken,
			JTI:              jti,
			ClientID:         client.ID,
			UserID:           user.ID,
			SessionFamilyID:  nextRecord.FamilyID,
			BrowserSessionID: nextRecord.BrowserSessionID,
			Scope:            append([]string(nil), accessScopes...),
			Audience:         accessAudience,
			ExpiresAt:        now.Add(accessTTL),
		}); err != nil {
			return RefreshToken{}, errRefreshAccessTokenPersist
		}
		return nextRecord, nil
	})
	if err != nil {
		if cleanupErr := a.store.DeleteAccessToken(accessToken); cleanupErr != nil {
			log.Printf("cleanup access_token after refresh_token rotation failed: %v", cleanupErr)
		}
		if errors.Is(err, errAccountCenterTarget) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_target", err.Error())
			return
		}
		if errors.Is(err, errAccountCenterScope) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_scope", err.Error())
			return
		}
		if errors.Is(err, errRefreshAccessTokenIssue) {
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not issue access_token")
			return
		}
		if errors.Is(err, errRefreshAccessTokenPersist) {
			writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not persist access_token")
			return
		}
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", err.Error())
		return
	}

	response := map[string]any{
		"access_token":       accessToken,
		"token_type":         "Bearer",
		"expires_in":         int(accessTTL.Seconds()),
		"refresh_expires_in": max(0, int(time.Until(next.ExpiresAt).Seconds())),
		"session_renewal":    sessionRenewalMode(next),
		"scope":              strings.Join(accessScopes, " "),
	}
	if browserSession {
		a.setBrowserRefreshCookie(w, nextPlain, time.Until(next.ExpiresAt))
		response["browser_session"] = true
	} else {
		response["refresh_token"] = nextPlain
	}
	writeJSON(w, http.StatusOK, response)
}

// Only the access token changes audience. The rotating refresh token retains
// its original business grant, lifetime and family. An operator can explicitly
// grant existing interactive logins access to the separate account resource.
func (a *App) refreshAccessTarget(client Client, grant RefreshToken, grantScopes []string, form url.Values) (string, []string, error) {
	resources := form["resource"]
	if len(resources) == 0 {
		return grant.Audience, grantScopes, nil
	}
	resource := strings.TrimSpace(resources[0])
	if len(resources) != 1 {
		return "", nil, errAccountCenterTarget
	}
	if resource != a.accountCenterResource() || client.ID == a.config.AccountFrontendClientID {
		if resource != grant.Audience {
			return "", nil, errors.New("resource does not match the refresh grant")
		}
		return grant.Audience, grantScopes, nil
	}
	if !client.AccountCenterSelfService || clientRole(client) != clientRoleInteractive ||
		(grant.Audience != client.ID && !slices.Contains(client.AllowedResources, grant.Audience)) {
		return "", nil, errAccountCenterTarget
	}
	requested := splitScopes(form.Get("scope"))
	if len(requested) == 0 || !slices.Contains(grantScopes, "openid") {
		return "", nil, errAccountCenterScope
	}
	// Preserve any narrower account scope selected during the original login.
	limited := slices.ContainsFunc(grantScopes, isAccountScope)
	for _, scope := range requested {
		if !isAccountScope(scope) || !slices.Contains(client.AllowedScopes, scope) || (limited && !slices.Contains(grantScopes, scope)) {
			return "", nil, errAccountCenterScope
		}
	}
	return resource, requested, nil
}

func (a *App) limitBrowserGrant(record *RefreshToken, now time.Time) (time.Duration, error) {
	ttl, err := a.store.browserSessionTTL(record.BrowserSessionID, record.UserID)
	if err != nil {
		return 0, err
	}
	// Browser grants follow the shared idle deadline, with no cumulative
	// family lifetime. Only authenticated browser activity renews that deadline.
	// Explicit client policies use a separate authority renewed by token rotation.
	// The grant's start time is conservative if issuing it was delayed.
	deadline := now.Add(ttl)
	record.FamilyExpiresAt = deadline
	if record.ExpiresAt.After(record.FamilyExpiresAt) {
		record.ExpiresAt = record.FamilyExpiresAt
	}
	accessTTL := min(a.config.AccessTokenTTL, record.ExpiresAt.Sub(now))
	if accessTTL < time.Second {
		return 0, ErrExpired
	}
	return accessTTL, nil
}

func (a *App) isAccountBrowserTokenRequest(r *http.Request, client Client) bool {
	if client.ID != a.config.AccountFrontendClientID {
		return false
	}
	for _, value := range a.config.accountFrontendURLs() {
		if origin := originForURL(value); origin != "" && r.Header.Get("Origin") == origin {
			return true
		}
	}
	return false
}

func (a *App) accountRefreshCookieName() string {
	if a.config.isProduction() {
		return "__Host-identity_account_refresh"
	}
	return "identity_account_refresh"
}

func (a *App) setBrowserRefreshCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	maxAge := int(ttl.Seconds())
	if token == "" || ttl <= 0 {
		maxAge = -1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     a.accountRefreshCookieName(),
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		Expires:  time.Now().Add(ttl),
		HttpOnly: true,
		Secure:   a.config.isProduction(),
		SameSite: http.SameSiteStrictMode,
	})
}

func (a *App) authenticatedClient(w http.ResponseWriter, r *http.Request) (Client, bool) {
	client, _, ok := a.authenticatedClientWithCredential(w, r)
	return client, ok
}

func (a *App) authenticatedClientWithCredential(w http.ResponseWriter, r *http.Request) (Client, string, bool) {
	clientID, clientSecret, authMethod, err := clientCredentials(r)
	if err != nil {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", err.Error())
		return Client{}, "", false
	}
	client, ok := a.store.Client(clientID)
	if !ok {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "invalid client credentials")
		return Client{}, "", false
	}
	if client.Disabled {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "client is disabled")
		return Client{}, "", false
	}
	if !slices.Contains(client.TokenEndpointAuthMethods, authMethod) {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "client authentication method is not allowed")
		return Client{}, "", false
	}
	if authMethod == clientAuthMethodNone {
		return client, "", true
	}
	if credential, err := a.store.UseOAuthClientCredential(client.ID, clientSecret, a.requestIP(r), requestUserAgent(r), time.Now()); err == nil {
		return client, credential.ID, true
	}
	if clientRole(client) != clientRoleInteractive || !verifyClientSecret(client.Secret, clientSecret) {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "invalid client credentials")
		return Client{}, "", false
	}
	return client, "", true
}

func (a *App) tokenScopesForClient(client Client, scopeText string) ([]string, error) {
	var scope []string
	if strings.TrimSpace(scopeText) == "" {
		scope = append([]string(nil), a.config.DefaultScopes...)
	} else {
		scope = splitScopes(scopeText)
	}
	if !slices.Contains(scope, "openid") {
		return nil, errors.New("scope must include openid")
	}
	for _, item := range scope {
		if !slices.Contains(client.AllowedScopes, item) {
			return nil, errors.New("scope is not allowed: " + item)
		}
	}
	return scope, nil
}

func (a *App) newRefreshToken(clientID, userID string, scope []string, audience, familyID string, now time.Time, ipAddress, userAgent string) (string, RefreshToken) {
	if familyID == "" {
		familyID = "rtf_" + randomToken(16)
	}
	if audience == "" {
		audience = clientID
	}
	plain := "identity_rt_" + randomToken(32)
	lastUsedAt := now
	record := RefreshToken{
		ID:              "rt_" + randomToken(16),
		FamilyID:        familyID,
		TokenHash:       tokenHash(plain),
		UserID:          userID,
		ClientID:        clientID,
		Scope:           append([]string(nil), scope...),
		Audience:        audience,
		ExpiresAt:       now.Add(a.config.RefreshTokenTTL),
		FamilyExpiresAt: now.Add(a.config.RefreshTokenAbsoluteTTL),
		CreatedAt:       now,
		LastUsedAt:      &lastUsedAt,
		LastUsedIP:      sanitizeLogField(ipAddress, 128),
		UserAgent:       sanitizeLogField(userAgent, 512),
	}
	return plain, record
}

func requestUserAgent(r *http.Request) string {
	return sanitizeLogField(r.UserAgent(), 512)
}

func sanitizeLogField(value string, maxLength int) string {
	value = strings.TrimSpace(value)
	if maxLength <= 0 || len(value) <= maxLength {
		return value
	}
	return value[:maxLength]
}

func sessionRenewalMode(record RefreshToken) string {
	if record.SessionIdleTimeoutSeconds > 0 {
		return "refresh_token"
	}
	return "browser_session"
}
