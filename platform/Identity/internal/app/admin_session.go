package app

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"time"
)

// InternalRoutes is served only on the optional private listener, never on
// the issuer port used by Gateway (including deployments with a catch-all).
func (a *App) InternalRoutes() http.Handler {
	mux := http.NewServeMux()
	// Go's GET pattern also accepts HEAD.
	mux.HandleFunc("GET /internal/admin-session", a.handleAdminSession)
	mux.HandleFunc("GET /internal/app-session/paico/{purpose}", a.handleAdminSession)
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
	allowed := user.IsAdmin
	if purpose := r.PathValue("purpose"); purpose != "" {
		if purpose != "operations" && purpose != "releases" {
			w.WriteHeader(404)
			return
		}
		if err == nil && !allowed && !user.Disabled {
			var roles []string
			roles, err = appRoles(a.store.db, user.ID)
			allowed = purpose == "operations" && len(roles) > 0 || slices.Contains(roles, "release")
		}
	}
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, ErrExpired), errors.Is(err, sql.ErrNoRows):
		w.WriteHeader(http.StatusUnauthorized)
	case err != nil:
		w.WriteHeader(http.StatusServiceUnavailable)
	case !allowed || user.Disabled:
		w.WriteHeader(http.StatusForbidden)
	default:
		w.WriteHeader(http.StatusNoContent)
	}
}
