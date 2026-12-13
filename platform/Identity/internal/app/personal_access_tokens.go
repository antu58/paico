package app

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	personalAccessTokenGrantType      = "urn:identity:params:oauth:grant-type:personal_access_token"
	personalAccessTokenCredentialType = "personal_access_token"
	defaultPersonalAccessTokenDays    = 90
	maxPersonalAccessTokenDays        = 3650
	maxPersonalAccessTokenNameLength  = 100
)

type createPersonalAccessTokenRequest struct {
	Name          string `json:"name"`
	ExpiresInDays *int   `json:"expires_in_days"`
	AdminEnabled  bool   `json:"admin_enabled"`
}

type personalAccessTokenResponse struct {
	ID                string     `json:"id"`
	UserID            string     `json:"user_id,omitempty"`
	Name              string     `json:"name"`
	Token             string     `json:"token,omitempty"`
	TokenPrefix       string     `json:"token_prefix"`
	AdminEnabled      bool       `json:"admin_enabled"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	LastUsedAt        *time.Time `json:"last_used_at,omitempty"`
	LastUsedIP        string     `json:"last_used_ip,omitempty"`
	LastUsedUserAgent string     `json:"last_used_user_agent,omitempty"`
	CreatedByUserID   string     `json:"created_by_user_id,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	Status            string     `json:"status"`
}

func (a *App) handleListMyPersonalAccessTokens(w http.ResponseWriter, r *http.Request) {
	user, token, ok := a.requireUserAccess(w, r, scopeAccountRead)
	if !ok || !requireInteractiveSession(w, token) {
		return
	}
	a.writePersonalAccessTokens(w, user.ID, false)
}

func (a *App) handleCreateMyPersonalAccessToken(w http.ResponseWriter, r *http.Request) {
	user, token, ok := a.requireUserAccess(w, r, scopeAccountWrite)
	if !ok || !requireInteractiveSession(w, token) {
		return
	}
	if !a.requireRecentAuthentication(w, user, token) {
		return
	}
	a.createPersonalAccessToken(w, r, user, user, token.ClientID == a.config.AccountFrontendClientID)
}

func (a *App) handleRevokeMyPersonalAccessToken(w http.ResponseWriter, r *http.Request) {
	user, token, ok := a.requireUserAccess(w, r, scopeAccountWrite)
	if !ok || !requireInteractiveSession(w, token) {
		return
	}
	if !a.requireRecentAuthentication(w, user, token) {
		return
	}
	a.revokePersonalAccessToken(w, r, user, user.ID)
}

func (a *App) handleAdminListUserPersonalAccessTokens(w http.ResponseWriter, r *http.Request) {
	_, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	_, token, err := a.authenticatedUser(r)
	if err != nil || !requireInteractiveSession(w, token) {
		return
	}
	userID := strings.TrimSpace(r.PathValue("user_id"))
	if _, exists := a.store.User(userID); !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	a.writePersonalAccessTokens(w, userID, true)
}

func (a *App) handleAdminCreateUserPersonalAccessToken(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	_, token, err := a.authenticatedUser(r)
	if err != nil || !requireInteractiveSession(w, token) {
		return
	}
	target, exists := a.store.User(strings.TrimSpace(r.PathValue("user_id")))
	if !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	a.createPersonalAccessToken(w, r, admin, target, true)
}

func (a *App) handleAdminRevokeUserPersonalAccessToken(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	_, token, err := a.authenticatedUser(r)
	if err != nil || !requireInteractiveSession(w, token) {
		return
	}
	userID := strings.TrimSpace(r.PathValue("user_id"))
	if _, exists := a.store.User(userID); !exists {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	a.revokePersonalAccessToken(w, r, admin, userID)
}

func requireInteractiveSession(w http.ResponseWriter, token AccessToken) bool {
	if strings.TrimSpace(token.SessionFamilyID) != "" && token.CredentialType == "" {
		return true
	}
	writeJSON(w, http.StatusBadRequest, map[string]string{"error": "personal access token management requires an interactive session"})
	return false
}

func (a *App) writePersonalAccessTokens(w http.ResponseWriter, userID string, includeUserID bool) {
	tokens, err := a.store.PersonalAccessTokensByUser(userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list personal access tokens"})
		return
	}
	now := time.Now()
	response := make([]personalAccessTokenResponse, 0, len(tokens))
	for _, token := range tokens {
		response = append(response, personalAccessTokenToResponse(token, "", includeUserID, now))
	}
	writeJSON(w, http.StatusOK, map[string]any{"personal_access_tokens": response})
}

func (a *App) createPersonalAccessToken(w http.ResponseWriter, r *http.Request, actor, target User, allowAdminAutomation bool) {
	if target.Disabled {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "user not found or disabled"})
		return
	}
	var request createPersonalAccessTokenRequest
	if err := decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	name := strings.TrimSpace(request.Name)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}
	if len(name) > maxPersonalAccessTokenNameLength {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is too long"})
		return
	}
	if request.AdminEnabled && !allowAdminAutomation {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin automation requires the account frontend"})
		return
	}
	if request.AdminEnabled && !target.IsAdmin {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "admin access requires an admin user"})
		return
	}

	expiresInDays := defaultPersonalAccessTokenDays
	if request.ExpiresInDays != nil {
		expiresInDays = *request.ExpiresInDays
	}
	if expiresInDays < 0 || expiresInDays > maxPersonalAccessTokenDays {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expires_in_days must be between 0 and 3650"})
		return
	}

	now := time.Now()
	var expiresAt *time.Time
	if expiresInDays > 0 {
		expires := now.Add(time.Duration(expiresInDays) * 24 * time.Hour)
		expiresAt = &expires
	}
	plain := "id_pat_" + randomToken(32)
	token := PersonalAccessToken{
		ID:              "pat_" + randomToken(16),
		UserID:          target.ID,
		Name:            name,
		TokenHash:       tokenHash(plain),
		TokenPrefix:     personalAccessTokenPrefix(plain),
		AdminEnabled:    request.AdminEnabled,
		ExpiresAt:       expiresAt,
		CreatedByUserID: actor.ID,
		CreatedAt:       now,
	}
	if err := a.store.CreatePersonalAccessToken(token); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create personal access token"})
		return
	}
	a.recordAdminAudit(r, actor, "personal_access_token.create", "personal_access_token", token.ID, nil, personalAccessTokenAuditPayload(token))
	writeJSON(w, http.StatusCreated, personalAccessTokenToResponse(token, plain, actor.ID != target.ID, now))
}

func (a *App) revokePersonalAccessToken(w http.ResponseWriter, r *http.Request, actor User, userID string) {
	token, err := a.store.RevokePersonalAccessToken(userID, strings.TrimSpace(r.PathValue("token_id")), time.Now())
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "personal access token not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke personal access token"})
		return
	}
	a.recordAdminAudit(r, actor, "personal_access_token.revoke", "personal_access_token", token.ID,
		personalAccessTokenAuditPayload(token), map[string]any{"status": "revoked", "user_id": userID})
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked", "id": token.ID})
}

func (a *App) handlePersonalAccessTokenGrant(w http.ResponseWriter, r *http.Request) {
	client, ok := a.authenticatedClient(w, r)
	if !ok {
		return
	}
	if !slices.Contains(client.GrantTypes, personalAccessTokenGrantType) {
		writeOAuthError(w, http.StatusBadRequest, "unauthorized_client", "client is not allowed to use personal access token grant")
		return
	}
	plain := strings.TrimSpace(r.PostForm.Get("personal_access_token"))
	if plain == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "personal_access_token is required")
		return
	}

	now := time.Now()
	credential, err := a.store.UsePersonalAccessToken(plain, now, a.requestIP(r), requestUserAgent(r))
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "invalid personal access token")
		return
	}
	if !a.allowRateLimit(w, "personal_access_token:"+rateLimitPart(credential.ID), a.config.TokenRateLimit) {
		return
	}
	user, exists := a.store.User(credential.UserID)
	if !exists || user.Disabled {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "invalid personal access token")
		return
	}

	requestedScopes, err := personalAccessTokenScopesForClient(client, r.PostForm.Get("scope"))
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_scope", err.Error())
		return
	}
	issuedScopes := make([]string, 0, len(requestedScopes))
	for _, scope := range requestedScopes {
		if scope == scopeAdminRead || scope == scopeAdminWrite {
			if credential.AdminEnabled && user.IsAdmin {
				issuedScopes = append(issuedScopes, scope)
			}
			continue
		}
		issuedScopes = append(issuedScopes, scope)
	}
	adminAutomation := credential.AdminEnabled && user.IsAdmin &&
		(slices.Contains(issuedScopes, scopeAdminRead) || slices.Contains(issuedScopes, scopeAdminWrite))
	resource := client.ID
	resources := r.PostForm["resource"]
	if len(resources) > 1 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "only one resource is supported")
		return
	}
	if len(resources) == 1 && strings.TrimSpace(resources[0]) != "" {
		resource = strings.TrimSpace(resources[0])
		if !slices.Contains(client.AllowedResources, resource) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_target", "resource is not allowed for this client")
			return
		}
	}
	accessToken, jti, err := a.issueAccessTokenForCredential(client.ID, user, issuedScopes, resource,
		a.config.AccessTokenTTL, now, personalAccessTokenCredentialType, credential.ID, adminAutomation)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not issue access_token")
		return
	}
	if err := a.store.SaveAccessToken(AccessToken{
		Token:           accessToken,
		JTI:             jti,
		ClientID:        client.ID,
		UserID:          user.ID,
		CredentialType:  personalAccessTokenCredentialType,
		CredentialID:    credential.ID,
		AdminAutomation: adminAutomation,
		Scope:           append([]string(nil), issuedScopes...),
		Audience:        resource,
		ExpiresAt:       now.Add(a.config.AccessTokenTTL),
	}); err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not persist access_token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": accessToken,
		"token_type":   "Bearer",
		"expires_in":   int(a.config.AccessTokenTTL.Seconds()),
		"scope":        strings.Join(issuedScopes, " "),
	})
}

func personalAccessTokenScopesForClient(client Client, scopeText string) ([]string, error) {
	scopes := splitScopes(scopeText)
	if len(scopes) == 0 {
		scopes = append([]string(nil), client.AllowedScopes...)
	}
	for _, scope := range scopes {
		if !slices.Contains(client.AllowedScopes, scope) {
			return nil, errors.New("scope is not allowed: " + scope)
		}
	}
	return scopes, nil
}

func personalAccessTokenPrefix(plain string) string {
	const visibleLength = 18
	if len(plain) <= visibleLength {
		return plain
	}
	return plain[:visibleLength]
}

func personalAccessTokenToResponse(token PersonalAccessToken, plain string, includeUserID bool, now time.Time) personalAccessTokenResponse {
	status := "active"
	if token.ExpiresAt != nil && !now.Before(*token.ExpiresAt) {
		status = "expired"
	}
	response := personalAccessTokenResponse{
		ID:                token.ID,
		Name:              token.Name,
		Token:             plain,
		TokenPrefix:       token.TokenPrefix,
		AdminEnabled:      token.AdminEnabled,
		ExpiresAt:         token.ExpiresAt,
		LastUsedAt:        token.LastUsedAt,
		LastUsedIP:        token.LastUsedIP,
		LastUsedUserAgent: token.LastUsedUserAgent,
		CreatedByUserID:   token.CreatedByUserID,
		CreatedAt:         token.CreatedAt,
		Status:            status,
	}
	if includeUserID {
		response.UserID = token.UserID
	}
	return response
}

func personalAccessTokenAuditPayload(token PersonalAccessToken) map[string]any {
	return map[string]any{
		"user_id":       token.UserID,
		"name":          token.Name,
		"token_prefix":  token.TokenPrefix,
		"admin_enabled": token.AdminEnabled,
		"expires_at":    token.ExpiresAt,
	}
}
