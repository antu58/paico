package app

import (
	"database/sql"
	"errors"
	"net/http"
	"time"
)

// InternalRoutes is served only on the optional private listener, never on
// the issuer port used by Gateway (including deployments with a catch-all).
func (a *App) InternalRoutes() http.Handler {
	mux := http.NewServeMux()
	// Go's GET pattern also accepts HEAD.
	mux.HandleFunc("GET /internal/admin-session", a.handleAdminSession)
	mux.HandleFunc("POST /internal/sessions/revoke", a.handleTrustedSessionRevocation)
	return mux
}

func (a *App) handleAdminSession(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	cookie, err := r.Cookie(a.ssoSessionCookieName())
	if err != nil {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}

	// Never renew, revoke or set cookies on a static resource request.
	session, err := a.store.SSOSession(cookie.Value, time.Now())
	if err == nil {
		if session.BrowserSessionID == "" {
			err = ErrNotFound
		} else {
			err = a.store.CheckBrowserSession(session.BrowserSessionID, session.UserID)
		}
	}
	var user User
	if err == nil {
		user, err = a.store.lookupUser(session.UserID)
	}
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrExpired), errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusUnauthorized)
	case err != nil:
		w.WriteHeader(http.StatusServiceUnavailable)
	case !user.IsAdmin || user.Disabled:
		w.WriteHeader(http.StatusForbidden)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
