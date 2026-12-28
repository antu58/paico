package app

import (
	"errors"
	"log"
	"net/http"
	"net/url"
	"time"
)

func (a *App) completeUpstreamLogin(w http.ResponseWriter, r *http.Request, provider IdentityProvider, claims map[string]any, state UpstreamAuthState) {
	id, err := verifiedExternalIdentity(provider, claims)
	native := state.Flow == upstreamAuthFlowIDToken
	if err != nil {
		if native {
			writeOAuthError(w, http.StatusBadRequest, "invalid_grant", err.Error())
		} else {
			redirectOAuthError(w, r, state.AuthRequest, "access_denied", err.Error())
		}
		return
	}
	a.completeVerifiedLogin(w, r, verifiedLogin{verifiedIdentity: id, Request: state.AuthRequest, AuthTime: time.Now(), Native: native}, native, nil)
}

func (a *App) loginEvent(r *http.Request, login verifiedLogin, user User, reason string) {
	a.recordLoginEvent(LoginEvent{
		UserID: user.ID, ClientID: login.Request.ClientID, IdentityProvider: login.Request.IdentityProvider,
		Identifier: login.Identifier, IPAddress: a.requestIP(r), UserAgent: requestUserAgent(r),
		Success: reason == "", FailureReason: reason, CreatedAt: time.Now(),
	})
}

func (a *App) loginFailure(w http.ResponseWriter, r *http.Request, login verifiedLogin, user User, jsonResponse bool, err error) {
	code, description, reason := "invalid_grant", "user not found or disabled", "user_disabled"
	redirect := !jsonResponse && login.Request.IdentityProvider != "self"
	if redirect {
		code = "access_denied"
	}
	switch {
	case errors.Is(err, ErrUserNotRegistered):
		reason = "user_not_registered"
		if login.Request.IdentityProvider == "self" {
			description = "invalid verification code"
		}
	case errors.Is(err, errLoginUserDisabled):
	case errors.Is(err, errOIDCClaimsNotSatisfied):
		code, description, reason = "invalid_request", err.Error(), "claims_not_satisfied"
	default:
		code, description, reason = "temporarily_unavailable", "login service unavailable", "user_upsert_failed"
	}
	a.loginEvent(r, login, user, reason)
	if redirect {
		redirectOAuthError(w, r, login.Request, code, description)
		return
	}
	status := http.StatusBadRequest
	if code == "temporarily_unavailable" {
		status = http.StatusServiceUnavailable
	}
	writeOAuthError(w, status, code, description)
}

func (a *App) issueLogin(w http.ResponseWriter, r *http.Request, login verifiedLogin, user User, jsonResponse, review bool) {
	req := login.Request
	authCode := AuthCode{
		Code: randomToken(32), ClientID: req.ClientID, RedirectURI: req.RedirectURI, Scope: req.Scope, Audience: req.Audience, Nonce: req.Nonce,
		CodeChallenge: req.CodeChallenge, CodeChallengeMethod: req.CodeChallengeMethod, IdentityProvider: req.IdentityProvider,
		AMR: []string{"otp"}, ACR: "urn:identity:acr:otp", Claims: req.Claims, UserID: user.ID, AuthTime: login.AuthTime,
		ExpiresAt: time.Now().Add(a.config.AuthCodeTTL),
	}
	if review {
		authCode.AMR = []string{"pwd"}
		authCode.ACR = appReviewLoginACR
	} else if req.IdentityProvider != "self" {
		authCode.AMR = []string{"federated"}
		authCode.ACR = "urn:identity:acr:federated"
	}
	var err error
	if !review && !login.Native {
		authCode.BrowserSessionID, err = a.beginSSOSession(w, r, user, req.IdentityProvider, authCode.AMR, authCode.ACR, login.AuthTime)
	}
	if err != nil || a.store.SaveAuthCode(authCode) != nil {
		if !jsonResponse && req.IdentityProvider != "self" {
			redirectOAuthError(w, r, req, "temporarily_unavailable", "could not complete login")
		} else {
			writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "could not complete login")
		}
		return
	}
	a.loginEvent(r, login, user, "")
	if req.IdentityProvider == "self" {
		if err := a.store.ResetRateLimit("login:identifier:" + rateLimitPart(login.Identifier)); err != nil {
			log.Printf("reset login rate limit failed: %v", err)
		}
	}
	expires := int(a.config.AuthCodeTTL.Seconds())
	if login.Native {
		writeJSON(w, http.StatusOK, map[string]any{"code": authCode.Code, "state": req.State, "redirect_uri": req.RedirectURI, "expires_in": expires})
		return
	}
	params := map[string]string{"code": authCode.Code}
	if req.State != "" {
		params["state"] = req.State
	}
	if jsonResponse {
		writeJSON(w, http.StatusOK, map[string]any{"redirect_uri": req.RedirectURI, "response_mode": req.ResponseMode, "response_parameters": params, "expires_in": expires})
		return
	}
	values := url.Values{}
	for k, v := range params {
		values.Set(k, v)
	}
	sendAuthorizeResponse(w, r, req, values)
}
