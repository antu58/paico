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

func (a *App) ssoSessionCookieName() string {
	if a.config.isProduction() {
		return "__Host-identity_sso"
	}
	return "identity_sso"
}

func (a *App) setSSOSessionCookie(w http.ResponseWriter, token string, ttl time.Duration) {
	maxAge := int(ttl.Seconds())
	if token == "" || ttl <= 0 {
		maxAge = -1
	}
	http.SetCookie(w, &http.Cookie{
		Name:     a.ssoSessionCookieName(),
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		Expires:  time.Now().Add(ttl),
		HttpOnly: true,
		Secure:   a.config.isProduction(),
		SameSite: http.SameSiteLaxMode,
	})
}

func (a *App) beginSSOSession(w http.ResponseWriter, r *http.Request, user User, identityProvider string, amr []string, acr string, authTime time.Time) (string, error) {
	plain := randomToken(32)
	now := time.Now()
	browserID := ""
	if previous, err := r.Cookie(a.ssoSessionCookieName()); err == nil {
		old, lookupErr := a.store.SSOSession(previous.Value, now)
		if lookupErr != nil && !errors.Is(lookupErr, ErrNotFound) && !errors.Is(lookupErr, ErrExpired) {
			return "", lookupErr
		}
		if lookupErr == nil && old.UserID == user.ID && old.BrowserSessionID != "" {
			if err := a.store.CheckBrowserSession(old.BrowserSessionID, user.ID); err == nil {
				browserID = old.BrowserSessionID
			} else if !errors.Is(err, ErrNotFound) {
				return "", err
			}
		}
		if lookupErr == nil && old.UserID != user.ID {
			if err := a.store.revokeBrowserSession(old.BrowserSessionID, old.UserID); err != nil {
				return "", err
			}
		}
	}
	if browserID == "" {
		var err error
		browserID, err = a.store.newBrowserSession(user.ID, a.config.SSOSessionTTL)
		if err != nil {
			return "", err
		}
	}
	// Fresh authentication starts the shared idle deadline. Authenticated
	// browser activity can renew it without changing the authentication time.
	expiresAt := now.Add(a.config.SSOSessionTTL)
	if err := a.store.renewBrowserSession(browserID, user.ID, expiresAt); err != nil {
		return "", err
	}
	session := SSOSession{
		BrowserSessionID: browserID,
		UserID:           user.ID,
		IdentityProvider: identityProvider,
		AMR:              append([]string(nil), amr...),
		ACR:              acr,
		AuthTime:         authTime,
		CreatedAt:        now,
		LastUsedAt:       now,
		ExpiresAt:        expiresAt,
		IPAddress:        a.requestIP(r),
		UserAgent:        requestUserAgent(r),
	}
	if err := a.store.SaveSSOSession(plain, session); err != nil {
		return "", err
	}
	if previous, err := r.Cookie(a.ssoSessionCookieName()); err == nil && previous.Value != plain {
		if err := a.store.DeleteSSOSession(previous.Value); err != nil {
			log.Printf("delete replaced SSO session failed: %v", err)
		}
	}
	a.setSSOSessionCookie(w, plain, time.Until(expiresAt))
	return browserID, nil
}

func (a *App) clearSSOSession(w http.ResponseWriter, r *http.Request) {
	cookie, err := r.Cookie(a.ssoSessionCookieName())
	if err == nil {
		if err := a.store.DeleteSSOSession(cookie.Value); err != nil {
			log.Printf("delete SSO session failed: %v", err)
		}
	}
	a.setSSOSessionCookie(w, "", -time.Second)
}

func (a *App) reusableSSOSession(w http.ResponseWriter, r *http.Request, authRequest authorizeRequest) (SSOSession, string, bool, error) {
	if slices.Contains(authRequest.Prompt, "login") {
		return SSOSession{}, "", false, nil
	}
	cookie, err := r.Cookie(a.ssoSessionCookieName())
	if err != nil || strings.TrimSpace(cookie.Value) == "" {
		return SSOSession{}, "", false, nil
	}
	now := time.Now()
	session, err := a.store.SSOSession(cookie.Value, now)
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrExpired) {
			a.setSSOSessionCookie(w, "", -time.Second)
			return SSOSession{}, "", false, nil
		}
		return SSOSession{}, "", false, err
	}
	if session.BrowserSessionID == "" { // A pre-upgrade cookie cannot establish new unbound grants.
		a.setSSOSessionCookie(w, "", -time.Second)
		return SSOSession{}, "", false, nil
	}
	if err := a.store.CheckBrowserSession(session.BrowserSessionID, session.UserID); err != nil {
		if errors.Is(err, ErrNotFound) {
			a.setSSOSessionCookie(w, "", -time.Second)
			return SSOSession{}, "", false, nil
		}
		return SSOSession{}, "", false, err
	}
	user, ok := a.store.User(session.UserID)
	if !ok || user.Disabled {
		_ = a.store.DeleteSSOSession(cookie.Value)
		a.setSSOSessionCookie(w, "", -time.Second)
		return SSOSession{}, "", false, nil
	}
	if authRequest.MaxAge != nil {
		maxAgeSeconds := int64(*authRequest.MaxAge)
		if maxAgeSeconds == 0 || now.Unix()-session.AuthTime.Unix() > maxAgeSeconds {
			return SSOSession{}, "", false, nil
		}
	}
	if authRequest.IdentityProviderRequested && authRequest.IdentityProvider != session.IdentityProvider {
		return SSOSession{}, "", false, nil
	}
	if _, err := a.identityProviderForAuthorize(authRequest.ClientID, session.IdentityProvider); err != nil {
		return SSOSession{}, "", false, nil
	}
	if err := validateOIDCClaimsForUser(user, authRequest.Claims); err != nil {
		return SSOSession{}, "", false, nil
	}

	return session, cookie.Value, true, nil
}

func (a *App) authorizeFromSSOSession(w http.ResponseWriter, r *http.Request, authRequest authorizeRequest) (bool, error) {
	session, cookieValue, reusable, err := a.reusableSSOSession(w, r, authRequest)
	if err != nil || !reusable {
		return false, err
	}
	now := time.Now()
	authRequest.IdentityProvider = session.IdentityProvider
	authCode := AuthCode{
		BrowserSessionID:    session.BrowserSessionID,
		Code:                randomToken(32),
		ClientID:            authRequest.ClientID,
		RedirectURI:         authRequest.RedirectURI,
		Scope:               authRequest.Scope,
		Audience:            authRequest.Audience,
		Nonce:               authRequest.Nonce,
		CodeChallenge:       authRequest.CodeChallenge,
		CodeChallengeMethod: authRequest.CodeChallengeMethod,
		IdentityProvider:    session.IdentityProvider,
		AMR:                 append([]string(nil), session.AMR...),
		ACR:                 session.ACR,
		Claims:              authRequest.Claims,
		UserID:              session.UserID,
		AuthTime:            session.AuthTime,
		ExpiresAt:           now.Add(a.config.AuthCodeTTL),
	}
	if err := a.store.SaveAuthCode(authCode); err != nil {
		return false, err
	}
	if err := a.store.RenewSSOSession(cookieValue, session, now, a.config.SSOSessionTTL); err != nil {
		return false, err
	}
	a.setSSOSessionCookie(w, cookieValue, a.config.SSOSessionTTL)
	values := url.Values{}
	values.Set("code", authCode.Code)
	if authRequest.State != "" {
		values.Set("state", authRequest.State)
	}
	sendAuthorizeResponse(w, r, authRequest, values)
	return true, nil
}
