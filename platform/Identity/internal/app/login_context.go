package app

import (
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Login UI protocol v1: observe the saved transaction without issuing a code.
// Only the authorization endpoint completes authorization. No caller supplied
// return URL or authorization parameters are used here.
func (a *App) handleLoginContext(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	values := r.URL.Query()
	challenge := strings.TrimSpace(values.Get("login_challenge"))
	if len(values["login_challenge"]) != 1 || challenge == "" || len(challenge) > 256 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "login_challenge is required")
		return
	}
	transaction, err := a.store.LoginRequest(challenge, time.Now())
	if errors.Is(err, ErrNotFound) || errors.Is(err, ErrExpired) {
		writeOAuthError(w, http.StatusConflict, "login_context_expired", "login transaction expired; restart from the application")
		return
	}
	if err != nil {
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "could not read login transaction")
		return
	}
	resume, _ := url.Parse(a.authorizeURL(transaction.AuthRequest))
	request, err := a.parseAuthorizeRequest(resume.Query())
	if err != nil {
		writeOAuthError(w, http.StatusConflict, "login_context_expired", "application authorization settings changed")
		return
	}
	_, _, reusable, err := a.reusableSSOSession(w, r, request)
	if err != nil {
		writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "could not read SSO session")
		return
	}
	if reusable {
		writeJSON(w, http.StatusOK, map[string]any{"protocol_version": 1, "status": "continue", "continue_url": a.authorizeURL(request)})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"protocol_version": 1, "status": "login_required"})
}
