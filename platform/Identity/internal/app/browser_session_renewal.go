package app

import (
	"errors"
	"net/http"
	"time"
)

// First-party pages renew the HttpOnly SSO cookie as well as the server-side
// idle deadline. Back-channel token refresh alone cannot refresh browser cookies.
func (a *App) handleRenewBrowserSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.logoutBrowserOriginAllowed(r) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "session origin required"})
		return
	}
	cookie, err := r.Cookie(a.ssoSessionCookieName())
	if err != nil || cookie.Value == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "login_required"})
		return
	}
	now := time.Now()
	session, err := a.store.SSOSession(cookie.Value, now)
	if err == nil {
		user, ok := a.store.User(session.UserID)
		if !ok || user.Disabled {
			err = ErrNotFound
		} else {
			err = a.store.RenewSSOSession(cookie.Value, session, now, a.config.SSOSessionTTL)
		}
	}
	if err != nil {
		if errors.Is(err, ErrExpired) || errors.Is(err, ErrNotFound) {
			a.setSSOSessionCookie(w, "", -time.Second)
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "login_required"})
		} else {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "session service unavailable"})
		}
		return
	}
	a.setSSOSessionCookie(w, cookie.Value, a.config.SSOSessionTTL)
	writeJSON(w, http.StatusOK, map[string]any{"protocol_version": 1, "active": true})
}
