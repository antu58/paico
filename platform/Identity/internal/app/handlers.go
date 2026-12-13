package app

import (
	"context"
	"crypto/subtle"
	"errors"
	"html/template"
	"log"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

func (a *App) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{
		"name":         "identity",
		"project_name": a.config.ProjectName,
		"issuer":       a.config.Issuer,
	})
}

func (a *App) handleCapabilities(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]bool{
		"auto_registration_enabled":            a.config.AutoRegistrationEnabled,
		"identity_provider_management_enabled": a.config.AutoRegistrationEnabled,
	})
}

func (a *App) handleHealthz(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *App) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if err := a.store.Ready(ctx); err != nil {
		log.Printf("ready check failed: %v", err)
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"status": "unavailable",
			"error":  "service unavailable",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (a *App) handleDiscovery(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"issuer":                 a.config.Issuer,
		"authorization_endpoint": a.config.Issuer + "/oauth2/authorize",
		"token_endpoint":         a.config.Issuer + "/oauth2/token",
		"introspection_endpoint": a.config.Issuer + "/oauth2/introspect",
		"userinfo_endpoint":      a.config.Issuer + "/oauth2/userinfo",
		"jwks_uri":               a.config.Issuer + "/oauth2/jwks",
		"scopes_supported": append([]string{"openid", "profile", "email", "phone"},
			identityResourceScopes...),
		"response_types_supported":                      []string{"code"},
		"grant_types_supported":                         []string{"authorization_code", "refresh_token", grantClientCredentials, personalAccessTokenGrantType},
		"code_challenge_methods_supported":              []string{pkceMethodS256},
		"subject_types_supported":                       []string{"public"},
		"id_token_signing_alg_values_supported":         []string{"RS256"},
		"token_endpoint_auth_methods_supported":         []string{clientAuthMethodBasic, clientAuthMethodPost, clientAuthMethodNone},
		"response_modes_supported":                      []string{responseModeQuery, responseModeFormPost},
		"prompt_values_supported":                       supportedPromptValues,
		"claims_parameter_supported":                    true,
		"resource_parameter_supported":                  true,
		"introspection_endpoint_auth_methods_supported": []string{clientAuthMethodBasic, clientAuthMethodPost},
		"claims_supported": []string{
			"sub",
			"iss",
			"aud",
			"exp",
			"iat",
			"nbf",
			"azp",
			"auth_time",
			"nonce",
			"amr",
			"acr",
			"name",
			"email",
			"email_verified",
			"phone_number",
			"phone_number_verified",
		},
	})
}

func (a *App) handleJWKS(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, a.jwks())
}

func (a *App) handleAuthorize(w http.ResponseWriter, r *http.Request) {
	q, err := authorizeRequestValues(w, r)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	authRequest, err := a.parseAuthorizeRequest(q)
	if err != nil {
		if a.redirectAuthorizeError(w, r, q, "invalid_request", err.Error()) {
			return
		}
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	reused, err := a.authorizeFromSSOSession(w, r, authRequest)
	if err != nil {
		redirectOAuthError(w, r, authRequest, "server_error", "could not read SSO session")
		return
	}
	if reused {
		return
	}
	if slices.Contains(authRequest.Prompt, "none") {
		redirectOAuthError(w, r, authRequest, "login_required", "interactive login is required")
		return
	}

	provider, showProviderChoices, err := a.providerForAuthorizeRequest(authRequest)
	if err != nil {
		if errors.Is(err, errExternalIdentityProviderLoginDisabled) {
			redirectOAuthError(w, r, authRequest, "access_denied", err.Error())
			return
		}
		redirectOAuthError(w, r, authRequest, "invalid_request", err.Error())
		return
	}
	if showProviderChoices {
		frontendValues := make(url.Values, len(q)+8)
		for key, items := range q {
			frontendValues[key] = append([]string(nil), items...)
		}
		if selfProvider, selfErr := a.identityProviderForAuthorize(authRequest.ClientID, "self"); selfErr == nil {
			selfAuthRequest := authRequest
			selfAuthRequest.IdentityProvider = selfProvider.ID
			loginChallenge, saveErr := a.saveLoginRequest(selfAuthRequest)
			if saveErr != nil {
				writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not persist login request")
				return
			}
			frontendValues.Set("login_challenge", loginChallenge)
			frontendValues.Set("login_hint", authRequest.LoginHint)
			frontendValues.Set("restart_url", a.authorizeURL(authRequest))
		}
		if a.redirectToLoginFrontend(w, r, "providers", frontendValues) {
			return
		}
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "login frontend is not configured")
		return
	}
	authRequest.IdentityProvider = provider.ID
	if provider.Type != "self" {
		a.redirectToUpstreamProvider(w, r, provider, authRequest)
		return
	}

	loginChallenge, err := a.saveLoginRequest(authRequest)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not persist login request")
		return
	}

	if requestWantsJSON(r) {
		writeJSON(w, http.StatusOK, map[string]any{
			"login_challenge":   loginChallenge,
			"identity_provider": authRequest.IdentityProvider,
			"login_hint":        authRequest.LoginHint,
			"restart_url":       a.authorizeURL(authRequest),
			"expires_in":        int(a.config.VerificationCodeTTL.Seconds()),
		})
		return
	}

	if a.redirectToLoginFrontend(w, r, "login", url.Values{
		"login_challenge": {loginChallenge},
		"login_hint":      {authRequest.LoginHint},
		"restart_url":     {a.authorizeURL(authRequest)},
	}) {
		return
	}

	writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "login frontend is not configured")
}

func (a *App) saveLoginRequest(authRequest authorizeRequest) (string, error) {
	loginChallenge := randomToken(32)
	err := a.store.SaveLoginRequest(LoginRequestState{
		Challenge:   loginChallenge,
		AuthRequest: authRequest,
		ExpiresAt:   time.Now().Add(a.config.VerificationCodeTTL),
	})
	if err != nil {
		return "", err
	}
	return loginChallenge, nil
}

func authorizeRequestValues(w http.ResponseWriter, r *http.Request) (url.Values, error) {
	if r.Method == http.MethodGet {
		values := r.URL.Query()
		if err := rejectDuplicateParameters(values); err != nil {
			return nil, err
		}
		return values, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if err := r.ParseForm(); err != nil {
		return nil, errors.New("invalid authorization request form")
	}
	if err := rejectDuplicateParameters(r.PostForm); err != nil {
		return nil, err
	}
	return r.PostForm, nil
}

func (a *App) handleCreateVerificationCode(w http.ResponseWriter, r *http.Request) {
	codeRequest, err := parseVerificationCodeRequest(w, r)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	identifier := codeRequest.Identifier
	loginState, err := a.store.LoginRequest(codeRequest.LoginChallenge, time.Now())
	if err != nil || loginState.AuthRequest.IdentityProvider != "self" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid login challenge"})
		return
	}
	if !a.allowRateLimit(w, "verification_code:ip:"+rateLimitPart(a.requestIP(r)), a.config.VerificationCodeRateLimit*4) {
		return
	}
	cooldownStarted, retryAfter, err := a.store.StartVerificationCodeCooldown(identifier, a.config.VerificationCodeCooldown)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "verification code cooldown unavailable"})
		return
	}
	if !cooldownStarted {
		retrySeconds := int((retryAfter + time.Second - 1) / time.Second)
		if retrySeconds < 1 {
			retrySeconds = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(retrySeconds))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "verification code requested too soon"})
		return
	}
	clearCooldown := true
	defer func() {
		if clearCooldown {
			if err := a.store.ClearVerificationCodeCooldown(identifier); err != nil {
				log.Printf("clear verification code cooldown failed: %v", err)
			}
		}
	}()
	if !a.allowRateLimit(w, "verification_code:identifier:"+rateLimitPart(identifier), a.config.VerificationCodeRateLimit) {
		return
	}
	canIssueCode := true
	var existingUser User
	if !a.config.AutoRegistrationEnabled || a.config.AppReviewClientID == loginState.AuthRequest.ClientID {
		existingUser, canIssueCode, err = a.store.UserByIdentifier(identifier)
		if err != nil {
			writeOAuthError(w, http.StatusServiceUnavailable, "server_error", "login is temporarily unavailable")
			return
		}
	}
	reviewLogin := a.config.isAppReviewLogin(loginState.AuthRequest.ClientID, existingUser)
	canIssueCode = canIssueCode || a.config.AutoRegistrationEnabled
	if reviewLogin {
		canIssueCode = !existingUser.Disabled && !existingUser.IsAdmin
	}

	code := randomDigits(6)
	now := time.Now()
	purpose := codeRequest.Purpose
	if reviewLogin {
		code = a.config.AppReviewCode
		purpose = appReviewLoginPurpose
	}
	if !canIssueCode {
		purpose = "unregistered-login-decoy"
	}
	verificationCode := VerificationCode{
		Identifier:     identifier,
		Purpose:        purpose,
		LoginChallenge: codeRequest.LoginChallenge,
		ClientID:       loginState.AuthRequest.ClientID,
		Code:           code,
		ExpiresAt:      now.Add(a.config.VerificationCodeTTL),
	}
	if err := a.store.SaveLoginVerificationCode(loginState, verificationCode); err != nil {
		if errors.Is(err, ErrExpired) {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid login challenge"})
			return
		}
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "could not persist verification code"})
		return
	}
	clearCooldown = false
	if canIssueCode && !reviewLogin {
		if err := a.sendVerificationCode(identifier, code); err != nil {
			log.Printf("verification code delivery failed: %v", err)
			if deleteErr := a.store.DeleteVerificationCode(verificationCode); deleteErr != nil {
				log.Printf("delete undelivered verification code failed: %v", deleteErr)
			}
			if cooldownErr := a.store.ClearVerificationCodeCooldown(identifier); cooldownErr != nil {
				log.Printf("clear verification code cooldown after delivery failure failed: %v", cooldownErr)
			}
		}
	}
	waitForVerificationCodeResponse(now)

	writeJSON(w, http.StatusOK, map[string]string{"status": "accepted"})
}

func waitForVerificationCodeResponse(startedAt time.Time) {
	const responseFloor = 350 * time.Millisecond
	if remaining := responseFloor - time.Since(startedAt); remaining > 0 {
		time.Sleep(remaining)
	}
}

func (a *App) handleLogin(w http.ResponseWriter, r *http.Request) {
	loginPayload, jsonResponse, err := parseLoginRequest(w, r)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	loginChallenge := strings.TrimSpace(loginPayload.LoginChallenge)
	loginState, err := a.store.LoginRequest(loginChallenge, time.Now())
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid login challenge")
		return
	}
	authRequest := loginState.AuthRequest
	if authRequest.IdentityProvider != "self" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "login form only supports self identity provider")
		return
	}

	ipAddress := a.requestIP(r)
	rawIdentifier := loginPayload.Identifier
	identifier, _, err := normalizeAndValidateIdentifier(rawIdentifier)
	if err != nil {
		a.recordLoginEvent(LoginEvent{
			ClientID:         authRequest.ClientID,
			IdentityProvider: "self",
			Identifier:       strings.TrimSpace(rawIdentifier),
			IPAddress:        ipAddress,
			UserAgent:        requestUserAgent(r),
			Success:          false,
			FailureReason:    "invalid_identifier",
			CreatedAt:        time.Now(),
		})
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !a.allowRateLimit(w, "login:identifier:"+rateLimitPart(identifier), a.config.LoginRateLimit) {
		return
	}
	if !a.allowRateLimit(w, "login:ip:"+rateLimitPart(ipAddress), a.config.LoginRateLimit*4) {
		return
	}
	code := strings.TrimSpace(loginPayload.VerificationCode)
	now := time.Now()
	var user User
	if a.config.AppReviewClientID == authRequest.ClientID {
		user, _, err = a.store.UserByIdentifier(identifier)
		if err != nil {
			writeOAuthError(w, http.StatusServiceUnavailable, "server_error", "login is temporarily unavailable")
			return
		}
	}
	reviewLogin := a.config.isAppReviewLogin(authRequest.ClientID, user)
	purpose := "login"
	if reviewLogin {
		purpose = appReviewLoginPurpose
	}
	verified := a.store.VerifyCode(identifier, purpose, loginChallenge, authRequest.ClientID, code, now)
	if reviewLogin && (subtle.ConstantTimeCompare([]byte(code), []byte(a.config.AppReviewCode)) != 1 || user.Disabled || user.IsAdmin) {
		verified = false
	}
	if !verified {
		a.recordLoginEvent(LoginEvent{
			ClientID:         authRequest.ClientID,
			IdentityProvider: "self",
			Identifier:       identifier,
			IPAddress:        ipAddress,
			UserAgent:        requestUserAgent(r),
			Success:          false,
			FailureReason:    "invalid_verification_code",
			CreatedAt:        now,
		})
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "invalid verification code")
		return
	}

	if !reviewLogin {
		user, err = a.store.FindOrCreateUserByIdentifier(identifier, now, a.config.AutoRegistrationEnabled)
	}
	if err != nil {
		failureReason := "user_upsert_failed"
		description := err.Error()
		if errors.Is(err, ErrUserNotRegistered) {
			failureReason = "user_not_registered"
			description = "invalid verification code"
		}
		a.recordLoginEvent(LoginEvent{
			ClientID:         authRequest.ClientID,
			IdentityProvider: "self",
			Identifier:       identifier,
			IPAddress:        ipAddress,
			UserAgent:        requestUserAgent(r),
			Success:          false,
			FailureReason:    failureReason,
			CreatedAt:        now,
		})
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", description)
		return
	}
	if user.Disabled {
		a.recordLoginEvent(LoginEvent{
			UserID:           user.ID,
			ClientID:         authRequest.ClientID,
			IdentityProvider: "self",
			Identifier:       identifier,
			IPAddress:        ipAddress,
			UserAgent:        requestUserAgent(r),
			Success:          false,
			FailureReason:    "user_disabled",
			CreatedAt:        now,
		})
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "user not found or disabled")
		return
	}
	if err := validateOIDCClaimsForUser(user, authRequest.Claims); err != nil {
		a.recordLoginEvent(LoginEvent{
			UserID:           user.ID,
			ClientID:         authRequest.ClientID,
			IdentityProvider: "self",
			Identifier:       identifier,
			IPAddress:        ipAddress,
			UserAgent:        requestUserAgent(r),
			Success:          false,
			FailureReason:    "claims_not_satisfied",
			CreatedAt:        now,
		})
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	loginState, err = a.store.ConsumeLoginRequest(loginChallenge, time.Now())
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid login challenge")
		return
	}
	authRequest = loginState.AuthRequest

	authCode := AuthCode{
		Code:                randomToken(32),
		ClientID:            authRequest.ClientID,
		RedirectURI:         authRequest.RedirectURI,
		Scope:               authRequest.Scope,
		Audience:            authRequest.Audience,
		Nonce:               authRequest.Nonce,
		CodeChallenge:       authRequest.CodeChallenge,
		CodeChallengeMethod: authRequest.CodeChallengeMethod,
		IdentityProvider:    authRequest.IdentityProvider,
		AMR:                 []string{"otp"},
		ACR:                 "urn:identity:acr:otp",
		Claims:              authRequest.Claims,
		UserID:              user.ID,
		AuthTime:            now,
		ExpiresAt:           now.Add(a.config.AuthCodeTTL),
	}
	if reviewLogin {
		authCode.AMR = []string{"pwd"}
		authCode.ACR = appReviewLoginACR
	} else {
		authCode.BrowserSessionID, err = a.beginSSOSession(w, r, user, "self", authCode.AMR, authCode.ACR, authCode.AuthTime)
		if err != nil {
			writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "could not establish browser session")
			return
		}
	}
	if err := a.store.SaveAuthCode(authCode); err != nil {
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "could not establish browser session")
		return
	}
	a.recordLoginEvent(LoginEvent{
		UserID:           user.ID,
		ClientID:         authRequest.ClientID,
		IdentityProvider: "self",
		Identifier:       identifier,
		IPAddress:        ipAddress,
		UserAgent:        requestUserAgent(r),
		Success:          true,
		CreatedAt:        now,
	})
	if err := a.store.ResetRateLimit("login:identifier:" + rateLimitPart(identifier)); err != nil {
		log.Printf("reset login rate limit failed: %v", err)
	}

	values := url.Values{}
	values.Set("code", authCode.Code)
	if authRequest.State != "" {
		values.Set("state", authRequest.State)
	}
	if jsonResponse {
		responseParameters := map[string]string{"code": authCode.Code}
		if authRequest.State != "" {
			responseParameters["state"] = authRequest.State
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"redirect_uri":        authRequest.RedirectURI,
			"response_mode":       authRequest.ResponseMode,
			"response_parameters": responseParameters,
			"expires_in":          int(a.config.AuthCodeTTL.Seconds()),
		})
		return
	}
	sendAuthorizeResponse(w, r, authRequest, values)
}

func (a *App) handleToken(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Pragma", "no-cache")
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid form")
		return
	}
	if err := rejectDuplicateParameters(r.PostForm); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if !a.allowRateLimit(w, "token:ip:"+rateLimitPart(a.requestIP(r)), a.config.TokenRateLimit) {
		return
	}

	switch r.PostForm.Get("grant_type") {
	case "authorization_code":
		a.handleAuthorizationCodeGrant(w, r)
	case "refresh_token":
		a.handleRefreshTokenGrant(w, r)
	case personalAccessTokenGrantType:
		a.handlePersonalAccessTokenGrant(w, r)
	case grantClientCredentials:
		a.handleClientCredentialsGrant(w, r)
	default:
		writeOAuthError(w, http.StatusBadRequest, "unsupported_grant_type", "unsupported grant_type")
	}
}

func (a *App) handleClientCredentialsGrant(w http.ResponseWriter, r *http.Request) {
	client, credentialID, ok := a.authenticatedClientWithCredential(w, r)
	if !ok {
		return
	}
	if client.WorkloadID == "" || !slices.Contains(client.GrantTypes, grantClientCredentials) || credentialID == "" {
		writeOAuthError(w, http.StatusUnauthorized, "unauthorized_client", "client is not allowed to use client_credentials")
		return
	}
	workload, err := a.store.Workload(client.WorkloadID)
	if err != nil || workload.Disabled {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "workload is disabled or unavailable")
		return
	}
	resources := r.PostForm["resource"]
	if len(resources) != 1 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "exactly one resource is required")
		return
	}
	resource := strings.TrimSpace(resources[0])
	if !slices.Contains(client.AllowedResources, resource) {
		writeOAuthError(w, http.StatusBadRequest, "invalid_target", "resource is not allowed for this client")
		return
	}
	scopes := splitScopes(r.PostForm.Get("scope"))
	for _, scope := range scopes {
		if !slices.Contains(client.AllowedScopes, scope) {
			writeOAuthError(w, http.StatusBadRequest, "invalid_scope", "scope is not allowed: "+scope)
			return
		}
	}
	now := time.Now()
	accessToken, jti, err := a.issueWorkloadAccessToken(client.ID, workload.Subject, scopes, resource, credentialID, now)
	if err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not issue access_token")
		return
	}
	if err := a.store.SaveAccessToken(AccessToken{
		Token: accessToken, JTI: jti, ClientID: client.ID, PrincipalType: "workload", Subject: workload.Subject,
		CredentialType: oauthClientCredentialType, CredentialID: credentialID, Scope: append([]string(nil), scopes...),
		Audience: resource, IssuedAt: now, NotBefore: now, ExpiresAt: now.Add(a.config.AccessTokenTTL),
	}); err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not persist access_token")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"access_token": accessToken, "token_type": "Bearer", "expires_in": int(a.config.AccessTokenTTL.Seconds()),
		"scope": strings.Join(scopes, " "),
	})
}

func (a *App) handleUserInfo(w http.ResponseWriter, r *http.Request) {
	user, accessToken, err := a.authenticatedUser(r)
	if err != nil {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_token", err.Error())
		return
	}
	if err := accessTokenAllowsUserInfo(accessToken); err != nil {
		writeOAuthError(w, http.StatusForbidden, "insufficient_scope", err.Error())
		return
	}

	claims := userInfoClaims(user, accessToken.Scope, accessToken.Claims.UserInfo)
	if err := validateOIDCClaimSetAgainstValues("userinfo", accessToken.Claims.UserInfo, claims); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	writeJSON(w, http.StatusOK, claims)
}

type authorizeRequest struct {
	ResponseType              string
	ClientID                  string
	RedirectURI               string
	ScopeText                 string
	Scope                     []string
	State                     string
	Nonce                     string
	Audience                  string
	IdentityProvider          string
	IdentityProviderRequested bool
	CodeChallenge             string
	CodeChallengeMethod       string
	Prompt                    []string
	LoginHint                 string
	MaxAge                    *int
	ResponseMode              string
	Claims                    OIDCClaimsRequest
}

type loginRequestPayload struct {
	LoginChallenge   string `json:"login_challenge"`
	Identifier       string `json:"identifier"`
	VerificationCode string `json:"verification_code"`
}

type verificationCodeRequestPayload struct {
	Identifier     string `json:"identifier"`
	LoginChallenge string `json:"login_challenge"`
	Purpose        string `json:"purpose"`
}

func (a *App) redirectAuthorizeError(w http.ResponseWriter, r *http.Request, values url.Values, code, description string) bool {
	clientID := strings.TrimSpace(values.Get("client_id"))
	redirectURI := strings.TrimSpace(values.Get("redirect_uri"))
	client, ok := a.store.Client(clientID)
	if !ok || client.Disabled || !slices.Contains(client.RedirectURIs, redirectURI) {
		return false
	}
	redirectOAuthError(w, r, authorizeRequest{
		RedirectURI:  redirectURI,
		State:        values.Get("state"),
		ResponseMode: bestEffortResponseMode(values.Get("response_mode")),
	}, code, description)
	return true
}

func redirectOAuthError(w http.ResponseWriter, r *http.Request, authRequest authorizeRequest, code, description string) {
	values := url.Values{}
	values.Set("error", code)
	if description != "" {
		values.Set("error_description", description)
	}
	if authRequest.State != "" {
		values.Set("state", authRequest.State)
	}
	sendAuthorizeResponse(w, r, authRequest, values)
}

func sendAuthorizeResponse(w http.ResponseWriter, r *http.Request, authRequest authorizeRequest, values url.Values) {
	redirect, err := url.Parse(authRequest.RedirectURI)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid redirect_uri")
		return
	}
	if authRequest.ResponseMode == responseModeFormPost {
		writeAuthorizeFormPost(w, redirect.String(), values)
		return
	}
	query := redirect.Query()
	for key, items := range values {
		query.Del(key)
		for _, item := range items {
			query.Add(key, item)
		}
	}
	redirect.RawQuery = query.Encode()
	http.Redirect(w, r, redirect.String(), http.StatusFound)
}

func writeAuthorizeFormPost(w http.ResponseWriter, action string, values url.Values) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	data := struct {
		Action string
		Values url.Values
	}{Action: action, Values: values}
	_ = formPostTemplate.Execute(w, data)
}

func (a *App) authorizeURL(authRequest authorizeRequest) string {
	values := url.Values{}
	values.Set("response_type", "code")
	values.Set("client_id", authRequest.ClientID)
	values.Set("redirect_uri", authRequest.RedirectURI)
	values.Set("scope", authRequest.ScopeText)
	values.Set("identity_provider", authRequest.IdentityProvider)
	if authRequest.State != "" {
		values.Set("state", authRequest.State)
	}
	if authRequest.Nonce != "" {
		values.Set("nonce", authRequest.Nonce)
	}
	if authRequest.Audience != "" && authRequest.Audience != authRequest.ClientID {
		values.Set("resource", authRequest.Audience)
	}
	if authRequest.CodeChallenge != "" {
		values.Set("code_challenge", authRequest.CodeChallenge)
	}
	if authRequest.CodeChallengeMethod != "" {
		values.Set("code_challenge_method", authRequest.CodeChallengeMethod)
	}
	if len(authRequest.Prompt) > 0 {
		values.Set("prompt", strings.Join(authRequest.Prompt, " "))
	}
	if authRequest.LoginHint != "" {
		values.Set("login_hint", authRequest.LoginHint)
	}
	if authRequest.MaxAge != nil {
		values.Set("max_age", strconv.Itoa(*authRequest.MaxAge))
	}
	if authRequest.ResponseMode != "" && authRequest.ResponseMode != responseModeQuery {
		values.Set("response_mode", authRequest.ResponseMode)
	}
	if claims := encodeOIDCClaims(authRequest.Claims); claims != "" {
		values.Set("claims", claims)
	}
	return a.config.Issuer + "/oauth2/authorize?" + values.Encode()
}

func (a *App) redirectToLoginFrontend(w http.ResponseWriter, r *http.Request, mode string, values url.Values) bool {
	address := a.config.LoginFrontendURL
	if fallback := a.config.DefaultLoginFrontendURL; fallback != "" && address != fallback {
		if address == "" || !a.loginPageProbe.Available(r.Context(), address) {
			address = fallback
		}
	}
	if address == "" {
		return false
	}
	frontendURL, err := url.Parse(address)
	if err != nil || frontendURL.Scheme == "" || frontendURL.Host == "" {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "invalid login frontend url")
		return true
	}
	query := frontendURL.Query()
	for key, items := range values {
		query.Del(key)
		for _, item := range items {
			if strings.TrimSpace(item) != "" {
				query.Add(key, item)
			}
		}
	}
	query.Set("mode", mode)
	query.Set("project_name", a.config.ProjectName)
	frontendURL.RawQuery = query.Encode()
	http.Redirect(w, r, frontendURL.String(), http.StatusFound)
	return true
}

func parseLoginRequest(w http.ResponseWriter, r *http.Request) (loginRequestPayload, bool, error) {
	if isJSONContentType(r.Header.Get("Content-Type")) {
		var payload loginRequestPayload
		if err := decodeJSONRequest(w, r, &payload); err != nil {
			return loginRequestPayload{}, true, err
		}
		return payload, true, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if err := r.ParseForm(); err != nil {
		return loginRequestPayload{}, requestWantsJSON(r), errors.New("invalid form")
	}
	if err := rejectDuplicateParameters(r.PostForm); err != nil {
		return loginRequestPayload{}, requestWantsJSON(r), err
	}
	return loginRequestPayload{
		LoginChallenge:   r.PostForm.Get("login_challenge"),
		Identifier:       r.PostForm.Get("identifier"),
		VerificationCode: r.PostForm.Get("verification_code"),
	}, requestWantsJSON(r), nil
}

func requestWantsJSON(r *http.Request) bool {
	return strings.Contains(strings.ToLower(r.Header.Get("Accept")), "application/json") || isJSONContentType(r.Header.Get("Content-Type"))
}

func isJSONContentType(value string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(value)), "application/json")
}

func bestEffortResponseMode(value string) string {
	responseMode, err := normalizeResponseMode(value)
	if err != nil {
		return responseModeQuery
	}
	return responseMode
}

func (a *App) parseAuthorizeRequest(values url.Values) (authorizeRequest, error) {
	prompt, err := parsePrompt(values.Get("prompt"))
	if err != nil {
		return authorizeRequest{}, err
	}
	maxAge, err := parseMaxAge(values.Get("max_age"))
	if err != nil {
		return authorizeRequest{}, err
	}
	responseMode, err := normalizeResponseMode(values.Get("response_mode"))
	if err != nil {
		return authorizeRequest{}, err
	}
	claims, err := parseOIDCClaims(values.Get("claims"))
	if err != nil {
		return authorizeRequest{}, err
	}

	req := authorizeRequest{
		ResponseType:              strings.TrimSpace(values.Get("response_type")),
		ClientID:                  strings.TrimSpace(values.Get("client_id")),
		RedirectURI:               strings.TrimSpace(values.Get("redirect_uri")),
		ScopeText:                 strings.TrimSpace(values.Get("scope")),
		State:                     values.Get("state"),
		Nonce:                     values.Get("nonce"),
		IdentityProvider:          strings.TrimSpace(values.Get("identity_provider")),
		IdentityProviderRequested: strings.TrimSpace(values.Get("identity_provider")) != "",
		CodeChallenge:             strings.TrimSpace(values.Get("code_challenge")),
		CodeChallengeMethod:       strings.TrimSpace(values.Get("code_challenge_method")),
		Prompt:                    prompt,
		LoginHint:                 strings.TrimSpace(values.Get("login_hint")),
		MaxAge:                    maxAge,
		ResponseMode:              responseMode,
		Claims:                    claims,
	}

	if req.ResponseType != "code" {
		return authorizeRequest{}, errors.New("response_type must be code")
	}
	client, ok := a.store.Client(req.ClientID)
	if !ok {
		return authorizeRequest{}, errors.New("unknown client_id")
	}
	if client.Disabled {
		return authorizeRequest{}, errors.New("client is disabled")
	}
	if !slices.Contains(client.RedirectURIs, req.RedirectURI) {
		return authorizeRequest{}, errors.New("redirect_uri is not allowed")
	}
	if req.ScopeText == "" {
		req.Scope = a.config.DefaultScopes
		req.ScopeText = strings.Join(req.Scope, " ")
	} else {
		req.Scope = splitScopes(req.ScopeText)
	}
	if !slices.Contains(req.Scope, "openid") {
		return authorizeRequest{}, errors.New("scope must include openid")
	}
	for _, scope := range req.Scope {
		if !slices.Contains(client.AllowedScopes, scope) {
			return authorizeRequest{}, errors.New("scope is not allowed: " + scope)
		}
	}
	if strings.TrimSpace(values.Get("audience")) != "" {
		return authorizeRequest{}, errors.New("audience is not supported; use RFC 8707 resource")
	}
	req.Audience = client.ID
	resources := values["resource"]
	if len(resources) > 1 {
		return authorizeRequest{}, errors.New("only one resource is supported")
	}
	if len(resources) == 1 && strings.TrimSpace(resources[0]) != "" {
		resource := strings.TrimSpace(resources[0])
		if !slices.Contains(client.AllowedResources, resource) {
			return authorizeRequest{}, errors.New("resource is not allowed for this client")
		}
		req.Audience = resource
	}
	if err := validatePKCEChallenge(req.CodeChallenge, req.CodeChallengeMethod); err != nil {
		return authorizeRequest{}, err
	}
	return req, nil
}

func (a *App) issueIDToken(clientID string, user User, authCode AuthCode, now time.Time) (string, error) {
	acr := authCode.ACR
	if acr == "" {
		acr = "urn:identity:acr:otp"
	}
	claims := map[string]any{
		"iss":       a.config.Issuer,
		"sub":       user.Subject,
		"aud":       clientID,
		"azp":       clientID,
		"exp":       unix(now.Add(a.config.IDTokenTTL)),
		"iat":       unix(now),
		"nbf":       unix(now),
		"auth_time": unix(authCode.AuthTime),
		"amr":       authCode.AMR,
		"acr":       acr,
	}
	if authCode.Nonce != "" {
		claims["nonce"] = authCode.Nonce
	}
	addScopedUserClaims(claims, user, authCode.Scope)
	addRequestedUserClaims(claims, user, authCode.Claims.IDToken)
	if err := validateOIDCClaimSetAgainstValues("id_token", authCode.Claims.IDToken, claims); err != nil {
		return "", err
	}
	return a.signJWT(claims)
}

func (a *App) issueAccessToken(clientID string, user User, scope []string, now time.Time) (string, string, error) {
	return a.issueAccessTokenForAudience(clientID, user, scope, clientID, a.config.AccessTokenTTL, now, "")
}

func (a *App) issueAccessTokenForAudience(clientID string, user User, scope []string, audience string, ttl time.Duration, now time.Time, sessionID string) (string, string, error) {
	return a.issueAccessTokenForCredential(clientID, user, scope, audience, ttl, now, "", "", false, sessionID)
}

func (a *App) issueAccessTokenForCredential(clientID string, user User, scope []string, audience string, ttl time.Duration, now time.Time, credentialType, credentialID string, adminAutomation bool, sessionIDs ...string) (string, string, error) {
	if audience == "" {
		audience = clientID
	}
	sessionID := ""
	if len(sessionIDs) > 0 {
		sessionID = sessionIDs[0]
	}
	jti := "at_" + randomToken(16)
	claims := map[string]any{
		"iss":       a.config.Issuer,
		"sub":       user.Subject,
		"aud":       audience,
		"azp":       clientID,
		"client_id": clientID,
		"jti":       jti,
		"exp":       unix(now.Add(ttl)),
		"iat":       unix(now),
		"nbf":       unix(now),
		"scope":     strings.Join(scope, " "),
		"token_use": "access_token",
	}
	if strings.TrimSpace(sessionID) != "" {
		claims["sid"] = sessionID
	}
	if credentialType != "" {
		claims["credential_type"] = credentialType
		claims["credential_id"] = credentialID
		claims["admin_automation"] = adminAutomation
		claims["amr"] = []string{"pat"}
	}
	token, err := a.signJWT(claims)
	return token, jti, err
}

func (a *App) issueWorkloadAccessToken(clientID, subject string, scope []string, audience, credentialID string, now time.Time) (string, string, error) {
	jti := "at_" + randomToken(16)
	claims := map[string]any{
		"iss": a.config.Issuer, "sub": subject, "aud": audience, "azp": clientID, "client_id": clientID,
		"jti": jti, "exp": unix(now.Add(a.config.AccessTokenTTL)), "iat": unix(now), "nbf": unix(now),
		"scope": strings.Join(scope, " "), "token_use": "access_token", "principal_type": "workload",
		"credential_type": oauthClientCredentialType, "credential_id": credentialID, "admin_automation": false,
		"amr": []string{"client_secret"},
	}
	token, err := a.signJWT(claims)
	return token, jti, err
}

func userInfoClaims(user User, scope []string, requestedClaims map[string]OIDCClaimRequest) map[string]any {
	claims := map[string]any{"sub": user.Subject}
	addScopedUserClaims(claims, user, scope)
	addRequestedUserClaims(claims, user, requestedClaims)
	return claims
}

func addScopedUserClaims(claims map[string]any, user User, scope []string) {
	if slices.Contains(scope, "admin:read") {
		claims["is_admin"] = user.IsAdmin
	}
	if slices.Contains(scope, "profile") {
		claims["name"] = user.Name
	}
	if slices.Contains(scope, "email") && user.Email != "" {
		claims["email"] = user.Email
		claims["email_verified"] = user.EmailVerified
	}
	if slices.Contains(scope, "phone") && user.Phone != "" {
		claims["phone_number"] = user.Phone
		claims["phone_number_verified"] = user.PhoneVerified
	}
}

func addRequestedUserClaims(claims map[string]any, user User, requestedClaims map[string]OIDCClaimRequest) {
	for claim := range requestedClaims {
		switch claim {
		case "sub":
			claims["sub"] = user.Subject
		case "name":
			claims["name"] = user.Name
		case "email":
			if user.Email != "" {
				claims["email"] = user.Email
				claims["email_verified"] = user.EmailVerified
			}
		case "email_verified":
			if user.Email != "" {
				claims["email_verified"] = user.EmailVerified
			}
		case "phone_number":
			if user.Phone != "" {
				claims["phone_number"] = user.Phone
				claims["phone_number_verified"] = user.PhoneVerified
			}
		case "phone_number_verified":
			if user.Phone != "" {
				claims["phone_number_verified"] = user.PhoneVerified
			}
		}
	}
}

func splitScopes(scope string) []string {
	fields := strings.Fields(scope)
	seen := make(map[string]bool, len(fields))
	scopes := make([]string, 0, len(fields))
	for _, field := range fields {
		if !seen[field] {
			scopes = append(scopes, field)
			seen[field] = true
		}
	}
	return scopes
}

func parseVerificationCodeRequest(w http.ResponseWriter, r *http.Request) (verificationCodeRequestPayload, error) {
	if isJSONContentType(r.Header.Get("Content-Type")) {
		var payload verificationCodeRequestPayload
		if err := decodeJSONRequest(w, r, &payload); err != nil {
			return verificationCodeRequestPayload{}, err
		}
		identifier, _, err := normalizeAndValidateIdentifier(payload.Identifier)
		if err != nil {
			return verificationCodeRequestPayload{}, err
		}
		payload.Identifier = identifier
		payload.LoginChallenge = strings.TrimSpace(payload.LoginChallenge)
		payload.Purpose = strings.ToLower(strings.TrimSpace(payload.Purpose))
		if payload.Purpose != "" && payload.Purpose != "login" {
			return verificationCodeRequestPayload{}, errors.New("invalid verification code purpose")
		}
		return payload, nil
	}

	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if err := r.ParseForm(); err != nil {
		return verificationCodeRequestPayload{}, errors.New("invalid form")
	}
	if err := rejectDuplicateParameters(r.Form); err != nil {
		return verificationCodeRequestPayload{}, err
	}
	identifier, _, err := normalizeAndValidateIdentifier(r.Form.Get("identifier"))
	if err != nil {
		return verificationCodeRequestPayload{}, err
	}
	purpose := strings.ToLower(strings.TrimSpace(r.Form.Get("purpose")))
	if purpose != "" && purpose != "login" {
		return verificationCodeRequestPayload{}, errors.New("invalid verification code purpose")
	}
	return verificationCodeRequestPayload{
		Identifier:     identifier,
		LoginChallenge: strings.TrimSpace(r.Form.Get("login_challenge")),
		Purpose:        purpose,
	}, nil
}

func clientCredentials(r *http.Request) (string, string, string, error) {
	basicClientID, basicClientSecret, basicOK := r.BasicAuth()
	postClientID := strings.TrimSpace(r.PostForm.Get("client_id"))
	postClientSecret := r.PostForm.Get("client_secret")
	postOK := postClientID != "" || postClientSecret != ""

	if basicOK && postOK {
		return "", "", "", errors.New("client must use exactly one authentication method")
	}
	if basicOK {
		if strings.TrimSpace(basicClientID) == "" || basicClientSecret == "" {
			return "", "", "", errors.New("invalid client_secret_basic credentials")
		}
		return strings.TrimSpace(basicClientID), basicClientSecret, clientAuthMethodBasic, nil
	}
	if postOK {
		if postClientID == "" {
			return "", "", "", errors.New("invalid client_secret_post credentials")
		}
		if postClientSecret == "" {
			return postClientID, "", clientAuthMethodNone, nil
		}
		return postClientID, postClientSecret, clientAuthMethodPost, nil
	}
	return "", "", "", errors.New("client authentication is required")
}

func bearerToken(header string) string {
	if !strings.HasPrefix(header, "Bearer ") {
		return ""
	}
	return strings.TrimSpace(strings.TrimPrefix(header, "Bearer "))
}

var formPostTemplate = template.Must(template.New("form_post").Parse(`<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8">
  <title>Continue</title>
</head>
<body>
  <form method="post" action="{{.Action}}">
    {{range $key, $values := .Values}}{{range $values}}
      <input type="hidden" name="{{$key}}" value="{{.}}">
    {{end}}{{end}}
    <noscript><button type="submit">Continue</button></noscript>
  </form>
  <script>document.forms[0].submit();</script>
</body>
</html>`))
