package app

import (
	"database/sql"
	"errors"
	"net/http"
	"time"
)

// handleAdminSession only inspects the current SSO session. In particular,
// an edge subrequest must neither extend the idle deadline nor set cookies.
func (a *App) handleAdminSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cookie, err := r.Cookie(a.ssoSessionCookieName())
	if err != nil || cookie.Value == "" {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	session, err := a.store.SSOSession(cookie.Value, time.Now())
	if err != nil {
		if errors.Is(err, ErrNotFound) || errors.Is(err, ErrExpired) {
			w.WriteHeader(http.StatusUnauthorized)
		} else {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
		return
	}
	user, err := a.store.userByID(session.UserID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusUnauthorized)
	case err != nil:
		w.WriteHeader(http.StatusServiceUnavailable)
	case user.Disabled || !user.IsAdmin:
		w.WriteHeader(http.StatusForbidden)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
