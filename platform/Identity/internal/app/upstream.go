package app

import (
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

var errExternalIdentityProviderLoginDisabled = errors.New("external identity provider login is disabled")

const (
	upstreamAuthFlowCode    = "authorization_code"
	upstreamAuthFlowIDToken = "id_token"
)

func (a *App) identityProviderForAuthorize(clientID, providerID string) (IdentityProvider, error) {
	client, ok := a.store.Client(clientID)
	if !ok {
		return IdentityProvider{}, errors.New("unknown client_id")
	}
	if client.Disabled {
		return IdentityProvider{}, errors.New("client is disabled")
	}
	if providerID == "self" {
		provider := a.selfIdentityProvider()
		if !clientAllowsProvider(client, provider) {
			return IdentityProvider{}, errors.New("identity_provider is not allowed for this client")
		}
		externalProviders, err := a.availableExternalIdentityProviders(client)
		if err != nil {
			return IdentityProvider{}, errors.New("identity providers unavailable")
		}
		if !a.selfLoginAvailable(client, externalProviders) {
			return IdentityProvider{}, errors.New("self login is disabled")
		}
		return provider, nil
	}
	if !a.config.AutoRegistrationEnabled {
		return IdentityProvider{}, errExternalIdentityProviderLoginDisabled
	}
	provider, ok := a.store.IdentityProvider(providerID)
	if !ok {
		return IdentityProvider{}, errors.New("unknown identity_provider")
	}
	if !provider.Enabled {
		return IdentityProvider{}, errors.New("identity_provider is disabled")
	}
	if !clientAllowsProvider(client, provider) {
		return IdentityProvider{}, errors.New("identity_provider is not allowed for this client")
	}
	return provider, nil
}

func (a *App) providerForAuthorizeRequest(authRequest authorizeRequest) (IdentityProvider, bool, error) {
	client, ok := a.store.Client(authRequest.ClientID)
	if !ok {
		return IdentityProvider{}, false, errors.New("unknown client_id")
	}
	if authRequest.IdentityProviderRequested {
		provider, err := a.identityProviderForAuthorize(client.ID, authRequest.IdentityProvider)
		return provider, false, err
	}

	providers, err := a.availableIdentityProviders(client)
	if err != nil {
		return IdentityProvider{}, false, errors.New("identity providers unavailable")
	}
	if client.DefaultIdentityProvider != "" && (a.config.AutoRegistrationEnabled || client.DefaultIdentityProvider == "self") {
		provider, err := a.identityProviderForAuthorize(client.ID, client.DefaultIdentityProvider)
		if err != nil {
			return IdentityProvider{}, false, errors.New("default identity provider is unavailable: " + err.Error())
		}
		return provider, false, nil
	}
	if len(providers) == 0 {
		return IdentityProvider{}, false, errors.New("no identity provider is available")
	}
	if len(providers) == 1 && providers[0].Type == "self" {
		return providers[0], false, nil
	}
	return IdentityProvider{}, true, nil
}

func (a *App) redirectToUpstreamProvider(w http.ResponseWriter, r *http.Request, provider IdentityProvider, authRequest authorizeRequest) {
	state := randomToken(32)
	upstreamNonce := randomToken(24)
	upstreamCodeVerifier := randomToken(48)
	if err := a.store.SaveUpstreamAuthState(UpstreamAuthState{
		State:                state,
		ProviderID:           provider.ID,
		Flow:                 upstreamAuthFlowCode,
		AuthRequest:          authRequest,
		UpstreamNonce:        upstreamNonce,
		UpstreamCodeVerifier: upstreamCodeVerifier,
		ExpiresAt:            time.Now().Add(a.config.VerificationCodeTTL),
	}); err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not persist upstream state")
		return
	}

	authorizationURL, err := url.Parse(provider.AuthorizationEndpoint)
	if err != nil {
		redirectOAuthError(w, r, authRequest, "invalid_request", "invalid provider authorization endpoint")
		return
	}
	values := authorizationURL.Query()
	values.Set("response_type", "code")
	values.Set("client_id", provider.UpstreamClientID)
	values.Set("redirect_uri", a.upstreamCallbackURL(provider.ID))
	values.Set("scope", strings.Join(provider.Scopes, " "))
	values.Set("state", state)
	values.Set("nonce", upstreamNonce)
	values.Set("code_challenge", pkceS256Challenge(upstreamCodeVerifier))
	values.Set("code_challenge_method", pkceMethodS256)
	addAuthorizeParam(values, "prompt", requestedPromptText(authRequest.Prompt))
	addAuthorizeParam(values, "login_hint", authRequest.LoginHint)
	if provider.Type == "google" {
		if values.Get("prompt") == "" {
			addAuthorizeParam(values, "prompt", provider.Config["prompt"])
		}
		addAuthorizeParam(values, "hd", provider.Config["hosted_domain"])
	}
	if provider.Type == "apple" && values.Get("response_mode") == "" {
		values.Set("response_mode", "form_post")
	}
	if authRequest.MaxAge != nil {
		values.Set("max_age", strconv.Itoa(*authRequest.MaxAge))
	}
	authorizationURL.RawQuery = values.Encode()

	http.Redirect(w, r, authorizationURL.String(), http.StatusFound)
}

func (a *App) handleUpstreamProviderCallback(w http.ResponseWriter, r *http.Request) {
	providerID := r.PathValue("provider_id")
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if err := r.ParseForm(); err != nil {
		if a.redirectUpstreamCallbackError(w, r, providerID, "invalid_request", "invalid callback form") {
			return
		}
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid callback form")
		return
	}
	if err := rejectDuplicateParameters(r.Form); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

	authState, err := a.store.ConsumeUpstreamAuthState(r.Form.Get("state"), time.Now())
	if err != nil {
		if a.redirectUpstreamCallbackError(w, r, providerID, "invalid_request", "invalid upstream state") {
			return
		}
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid upstream state")
		return
	}
	if authState.ProviderID != providerID || authState.Flow != upstreamAuthFlowCode {
		redirectOAuthError(w, r, authState.AuthRequest, "invalid_request", "upstream provider mismatch")
		return
	}
	if !a.config.AutoRegistrationEnabled {
		redirectOAuthError(w, r, authState.AuthRequest, "access_denied", errExternalIdentityProviderLoginDisabled.Error())
		return
	}
	if errorCode := r.Form.Get("error"); errorCode != "" {
		redirectOAuthError(w, r, authState.AuthRequest, errorCode, r.Form.Get("error_description"))
		return
	}

	provider, ok := a.store.IdentityProvider(providerID)
	if !ok || !provider.Enabled {
		redirectOAuthError(w, r, authState.AuthRequest, "invalid_request", "identity provider not available")
		return
	}

	tokenResponse, err := a.exchangeUpstreamCode(provider, r.Form.Get("code"), authState.UpstreamCodeVerifier)
	if err != nil {
		redirectOAuthError(w, r, authState.AuthRequest, "server_error", err.Error())
		return
	}

	claims, err := a.validateUpstreamIDToken(provider, tokenResponse.IDToken, authState.UpstreamNonce, time.Now())
	if err != nil {
		redirectOAuthError(w, r, authState.AuthRequest, "server_error", err.Error())
		return
	}

	now := time.Now()
	user, err := a.store.FindOrCreateUserByExternalIdentity(provider, claims, now, a.config.AutoRegistrationEnabled)
	if err != nil {
		if errors.Is(err, ErrUserNotRegistered) {
			redirectOAuthError(w, r, authState.AuthRequest, "access_denied", err.Error())
			return
		}
		redirectOAuthError(w, r, authState.AuthRequest, "server_error", err.Error())
		return
	}
	if user.Disabled {
		a.recordLoginEvent(LoginEvent{
			UserID:           user.ID,
			ClientID:         authState.AuthRequest.ClientID,
			IdentityProvider: provider.ID,
			Identifier:       upstreamLoginIdentifier(claims),
			IPAddress:        a.requestIP(r),
			UserAgent:        requestUserAgent(r),
			Success:          false,
			FailureReason:    "user_disabled",
			CreatedAt:        now,
		})
		redirectOAuthError(w, r, authState.AuthRequest, "access_denied", "user not found or disabled")
		return
	}
	if err := validateOIDCClaimsForUser(user, authState.AuthRequest.Claims); err != nil {
		a.recordLoginEvent(LoginEvent{
			UserID:           user.ID,
			ClientID:         authState.AuthRequest.ClientID,
			IdentityProvider: provider.ID,
			Identifier:       upstreamLoginIdentifier(claims),
			IPAddress:        a.requestIP(r),
			UserAgent:        requestUserAgent(r),
			Success:          false,
			FailureReason:    "claims_not_satisfied",
			CreatedAt:        now,
		})
		redirectOAuthError(w, r, authState.AuthRequest, "invalid_request", err.Error())
		return
	}

	authCode := AuthCode{
		Code:                randomToken(32),
		ClientID:            authState.AuthRequest.ClientID,
		RedirectURI:         authState.AuthRequest.RedirectURI,
		Scope:               authState.AuthRequest.Scope,
		Audience:            authState.AuthRequest.Audience,
		Nonce:               authState.AuthRequest.Nonce,
		CodeChallenge:       authState.AuthRequest.CodeChallenge,
		CodeChallengeMethod: authState.AuthRequest.CodeChallengeMethod,
		IdentityProvider:    authState.AuthRequest.IdentityProvider,
		AMR:                 []string{"federated"},
		ACR:                 "urn:identity:acr:federated",
		Claims:              authState.AuthRequest.Claims,
		UserID:              user.ID,
		AuthTime:            now,
		ExpiresAt:           now.Add(a.config.AuthCodeTTL),
	}
	authCode.BrowserSessionID, err = a.beginSSOSession(w, r, user, provider.ID, authCode.AMR, authCode.ACR, authCode.AuthTime)
	if err != nil {
		redirectOAuthError(w, r, authState.AuthRequest, "temporarily_unavailable", "could not establish browser session")
		return
	}
	if err := a.store.SaveAuthCode(authCode); err != nil {
		redirectOAuthError(w, r, authState.AuthRequest, "temporarily_unavailable", "could not establish browser session")
		return
	}
	a.recordLoginEvent(LoginEvent{
		UserID:           user.ID,
		ClientID:         authState.AuthRequest.ClientID,
		IdentityProvider: provider.ID,
		Identifier:       upstreamLoginIdentifier(claims),
		IPAddress:        a.requestIP(r),
		UserAgent:        requestUserAgent(r),
		Success:          true,
		CreatedAt:        now,
	})

	values := url.Values{}
	values.Set("code", authCode.Code)
	if authState.AuthRequest.State != "" {
		values.Set("state", authState.AuthRequest.State)
	}
	sendAuthorizeResponse(w, r, authState.AuthRequest, values)
}

type upstreamIDTokenLoginPayload struct {
	ClientID            string `json:"client_id"`
	RedirectURI         string `json:"redirect_uri"`
	Scope               string `json:"scope"`
	State               string `json:"state"`
	Nonce               string `json:"nonce"`
	IDToken             string `json:"id_token"`
	CodeChallenge       string `json:"code_challenge"`
	CodeChallengeMethod string `json:"code_challenge_method"`
	Prompt              string `json:"prompt"`
	LoginHint           string `json:"login_hint"`
	MaxAge              string `json:"max_age"`
	ResponseMode        string `json:"response_mode"`
	Claims              string `json:"claims"`
}

type upstreamIDTokenCompletionPayload struct {
	TransactionID string `json:"transaction_id"`
	IDToken       string `json:"id_token"`
}

func (a *App) handleCreateUpstreamIDTokenTransaction(w http.ResponseWriter, r *http.Request) {
	providerID := r.PathValue("provider_id")
	if !a.config.AutoRegistrationEnabled {
		writeOAuthError(w, http.StatusForbidden, "access_denied", errExternalIdentityProviderLoginDisabled.Error())
		return
	}
	if !a.allowRateLimit(w, "upstream_id_token_transaction:ip:"+rateLimitPart(a.requestIP(r)), a.config.LoginRateLimit*4) {
		return
	}

	values, err := parseUpstreamIDTokenLoginRequest(w, r)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	values.Del("id_token")
	values.Del("nonce")
	values.Set("response_type", "code")
	values.Set("identity_provider", providerID)
	authRequest, err := a.parseAuthorizeRequest(values)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	provider, err := a.identityProviderForAuthorize(authRequest.ClientID, providerID)
	if err != nil {
		if errors.Is(err, errExternalIdentityProviderLoginDisabled) {
			writeOAuthError(w, http.StatusForbidden, "access_denied", err.Error())
			return
		}
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if provider.Type == "self" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "id_token login requires an external identity provider")
		return
	}

	now := time.Now()
	transactionID := randomToken(32)
	upstreamNonce := randomToken(32)
	if err := a.store.SaveUpstreamAuthState(UpstreamAuthState{
		State:         transactionID,
		ProviderID:    providerID,
		Flow:          upstreamAuthFlowIDToken,
		AuthRequest:   authRequest,
		UpstreamNonce: upstreamNonce,
		ExpiresAt:     now.Add(a.config.AuthCodeTTL),
	}); err != nil {
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "could not persist id_token login transaction")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]any{
		"transaction_id": transactionID,
		"nonce":          upstreamNonce,
		"expires_in":     int(a.config.AuthCodeTTL.Seconds()),
	})
}

func (a *App) handleUpstreamIDTokenLogin(w http.ResponseWriter, r *http.Request) {
	providerID := r.PathValue("provider_id")
	if !a.config.AutoRegistrationEnabled {
		writeOAuthError(w, http.StatusForbidden, "access_denied", errExternalIdentityProviderLoginDisabled.Error())
		return
	}
	if !a.allowRateLimit(w, "upstream_id_token_login:ip:"+rateLimitPart(a.requestIP(r)), a.config.LoginRateLimit*4) {
		return
	}

	payload, err := parseUpstreamIDTokenCompletionRequest(w, r)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	transactionID := strings.TrimSpace(payload.TransactionID)
	if transactionID == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "transaction_id is required")
		return
	}
	now := time.Now()
	authState, err := a.store.ConsumeUpstreamAuthState(transactionID, now)
	if err != nil || authState.ProviderID != providerID || authState.Flow != upstreamAuthFlowIDToken || authState.UpstreamNonce == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", "invalid or expired id_token login transaction")
		return
	}
	authRequest := authState.AuthRequest
	provider, err := a.identityProviderForAuthorize(authRequest.ClientID, providerID)
	if err != nil {
		if errors.Is(err, errExternalIdentityProviderLoginDisabled) {
			writeOAuthError(w, http.StatusForbidden, "access_denied", err.Error())
			return
		}
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	if provider.Type == "self" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "id_token login requires an external identity provider")
		return
	}

	idToken := strings.TrimSpace(payload.IDToken)
	if idToken == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "id_token is required")
		return
	}

	claims, err := a.validateUpstreamIDToken(provider, idToken, authState.UpstreamNonce, now)
	if err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", err.Error())
		return
	}
	user, err := a.store.FindOrCreateUserByExternalIdentity(provider, claims, now, a.config.AutoRegistrationEnabled)
	if err != nil {
		a.recordLoginEvent(LoginEvent{
			ClientID:         authRequest.ClientID,
			IdentityProvider: provider.ID,
			Identifier:       upstreamLoginIdentifier(claims),
			IPAddress:        a.requestIP(r),
			UserAgent:        requestUserAgent(r),
			Success:          false,
			FailureReason:    externalLoginFailureReason(err),
			CreatedAt:        now,
		})
		writeOAuthError(w, http.StatusBadRequest, "invalid_grant", err.Error())
		return
	}
	if user.Disabled {
		a.recordLoginEvent(LoginEvent{
			UserID:           user.ID,
			ClientID:         authRequest.ClientID,
			IdentityProvider: provider.ID,
			Identifier:       upstreamLoginIdentifier(claims),
			IPAddress:        a.requestIP(r),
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
			IdentityProvider: provider.ID,
			Identifier:       upstreamLoginIdentifier(claims),
			IPAddress:        a.requestIP(r),
			UserAgent:        requestUserAgent(r),
			Success:          false,
			FailureReason:    "claims_not_satisfied",
			CreatedAt:        now,
		})
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}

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
		AMR:                 []string{"federated"},
		ACR:                 "urn:identity:acr:federated",
		Claims:              authRequest.Claims,
		UserID:              user.ID,
		AuthTime:            now,
		ExpiresAt:           now.Add(a.config.AuthCodeTTL),
	}
	if err := a.store.SaveAuthCode(authCode); err != nil {
		writeOAuthError(w, http.StatusInternalServerError, "server_error", "could not persist authorization code")
		return
	}
	a.recordLoginEvent(LoginEvent{
		UserID:           user.ID,
		ClientID:         authRequest.ClientID,
		IdentityProvider: provider.ID,
		Identifier:       upstreamLoginIdentifier(claims),
		IPAddress:        a.requestIP(r),
		UserAgent:        requestUserAgent(r),
		Success:          true,
		CreatedAt:        now,
	})

	writeJSON(w, http.StatusOK, map[string]any{
		"code":         authCode.Code,
		"state":        authRequest.State,
		"redirect_uri": authRequest.RedirectURI,
		"expires_in":   int(a.config.AuthCodeTTL.Seconds()),
	})
}

func parseUpstreamIDTokenCompletionRequest(w http.ResponseWriter, r *http.Request) (upstreamIDTokenCompletionPayload, error) {
	if isJSONContentType(r.Header.Get("Content-Type")) {
		var payload upstreamIDTokenCompletionPayload
		if err := decodeJSONRequest(w, r, &payload); err != nil {
			return upstreamIDTokenCompletionPayload{}, err
		}
		return payload, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if err := r.ParseForm(); err != nil {
		return upstreamIDTokenCompletionPayload{}, errors.New("invalid form")
	}
	if err := rejectDuplicateParameters(r.PostForm); err != nil {
		return upstreamIDTokenCompletionPayload{}, err
	}
	return upstreamIDTokenCompletionPayload{
		TransactionID: r.PostForm.Get("transaction_id"),
		IDToken:       r.PostForm.Get("id_token"),
	}, nil
}

func parseUpstreamIDTokenLoginRequest(w http.ResponseWriter, r *http.Request) (url.Values, error) {
	if isJSONContentType(r.Header.Get("Content-Type")) {
		var payload upstreamIDTokenLoginPayload
		if err := decodeJSONRequest(w, r, &payload); err != nil {
			return nil, err
		}
		values := url.Values{}
		addAuthorizeParam(values, "client_id", payload.ClientID)
		addAuthorizeParam(values, "redirect_uri", payload.RedirectURI)
		addAuthorizeParam(values, "scope", payload.Scope)
		addAuthorizeParam(values, "state", payload.State)
		addAuthorizeParam(values, "nonce", payload.Nonce)
		addAuthorizeParam(values, "id_token", payload.IDToken)
		addAuthorizeParam(values, "code_challenge", payload.CodeChallenge)
		addAuthorizeParam(values, "code_challenge_method", payload.CodeChallengeMethod)
		addAuthorizeParam(values, "prompt", payload.Prompt)
		addAuthorizeParam(values, "login_hint", payload.LoginHint)
		addAuthorizeParam(values, "max_age", payload.MaxAge)
		addAuthorizeParam(values, "response_mode", payload.ResponseMode)
		addAuthorizeParam(values, "claims", payload.Claims)
		return values, nil
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if err := r.ParseForm(); err != nil {
		return nil, errors.New("invalid form")
	}
	if err := rejectDuplicateParameters(r.PostForm); err != nil {
		return nil, err
	}
	return r.PostForm, nil
}

func (a *App) redirectUpstreamCallbackError(w http.ResponseWriter, r *http.Request, providerID, code, description string) bool {
	state := strings.TrimSpace(r.URL.Query().Get("state"))
	if state == "" && r.Form != nil {
		state = strings.TrimSpace(r.Form.Get("state"))
	}
	if state == "" {
		return false
	}
	authState, err := a.store.ConsumeUpstreamAuthState(state, time.Now())
	if err != nil {
		return false
	}
	if authState.ProviderID != providerID || authState.Flow != upstreamAuthFlowCode {
		redirectOAuthError(w, r, authState.AuthRequest, "invalid_request", "upstream provider mismatch")
		return true
	}
	redirectOAuthError(w, r, authState.AuthRequest, code, description)
	return true
}

type upstreamTokenResponse struct {
	AccessToken string `json:"access_token"`
	IDToken     string `json:"id_token"`
	TokenType   string `json:"token_type"`
}

func (a *App) exchangeUpstreamCode(provider IdentityProvider, code, codeVerifier string) (upstreamTokenResponse, error) {
	if strings.TrimSpace(code) == "" {
		return upstreamTokenResponse{}, errors.New("upstream code is required")
	}
	if !validPKCEValue(strings.TrimSpace(codeVerifier)) {
		return upstreamTokenResponse{}, errors.New("upstream code verifier is invalid")
	}

	values := url.Values{}
	values.Set("grant_type", "authorization_code")
	values.Set("code", code)
	values.Set("redirect_uri", a.upstreamCallbackURL(provider.ID))
	values.Set("client_id", provider.UpstreamClientID)
	values.Set("code_verifier", codeVerifier)
	clientSecret, err := providerClientSecret(provider, time.Now())
	if err != nil {
		return upstreamTokenResponse{}, err
	}
	if clientSecret != "" {
		values.Set("client_secret", clientSecret)
	}

	request, err := http.NewRequest(http.MethodPost, provider.TokenEndpoint, strings.NewReader(values.Encode()))
	if err != nil {
		return upstreamTokenResponse{}, err
	}
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	var payload upstreamTokenResponse
	if err := doExternalJSON(a.httpClient, request, &payload, externalRequestOptions{
		EndpointName: "upstream token endpoint",
	}); err != nil {
		return upstreamTokenResponse{}, err
	}
	if payload.IDToken == "" {
		return upstreamTokenResponse{}, errors.New("upstream token response missing id_token")
	}
	return payload, nil
}

func providerClientSecret(provider IdentityProvider, now time.Time) (string, error) {
	if provider.UpstreamClientSecret != "" {
		return provider.UpstreamClientSecret, nil
	}
	if provider.Type == "apple" {
		return signAppleClientSecret(provider, now)
	}
	return "", nil
}

func (a *App) upstreamCallbackURL(providerID string) string {
	return a.config.Issuer + "/oauth2/providers/" + url.PathEscape(providerID) + "/callback"
}

func upstreamLoginIdentifier(claims map[string]any) string {
	if sub, ok := stringClaim(claims, "sub"); ok {
		return sub
	}
	return ""
}

func externalLoginFailureReason(err error) string {
	if errors.Is(err, ErrUserNotRegistered) {
		return "user_not_registered"
	}
	return "user_upsert_failed"
}
