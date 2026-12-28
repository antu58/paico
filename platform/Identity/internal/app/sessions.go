package app

import (
	"context"
	"database/sql"
	"errors"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	refreshTokenCleanupInterval   = time.Hour
	refreshTokenCleanupRetention  = 7 * 24 * time.Hour
	refreshTokenCleanupBatchSize  = 1000
	refreshTokenCleanupMaxBatches = 50
)

type sessionResponse struct {
	FamilyID   string     `json:"family_id"`
	UserID     string     `json:"user_id,omitempty"`
	ClientID   string     `json:"client_id"`
	Scope      []string   `json:"scope"`
	CreatedAt  time.Time  `json:"created_at"`
	LastUsedAt time.Time  `json:"last_used_at"`
	ExpiresAt  time.Time  `json:"expires_at"`
	RevokedAt  *time.Time `json:"revoked_at,omitempty"`
	LastUsedIP string     `json:"last_used_ip,omitempty"`
	UserAgent  string     `json:"user_agent,omitempty"`
	Active     bool       `json:"active"`
}

func (a *App) handleListSessions(w http.ResponseWriter, r *http.Request) {
	user, _, ok := a.requireUserAccess(w, r, scopeAccountRead)
	if !ok {
		return
	}
	a.writeSessions(w, user.ID)
}

func (a *App) handleRevokeSession(w http.ResponseWriter, r *http.Request) {
	user, _, ok := a.requireUserAccess(w, r, scopeAccountWrite)
	if !ok {
		return
	}
	a.revokeSession(w, user.ID, r.PathValue("family_id"))
}

func (a *App) handleTrustedSessionRevocation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	p, err := a.authenticateAccessTokenPrincipal(bearerToken(r.Header.Get("Authorization")), time.Now())
	audience := a.config.Issuer + "/internal/sessions"
	if err != nil || !p.HasWorkload || p.Token.Audience != audience || !slices.Contains(p.Client.AllowedResources, audience) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "session_revocation_denied"})
		return
	}
	var request struct {
		Subject  string `json:"subject"`
		ClientID string `json:"client_id"`
		Resource string `json:"resource"`
		FamilyID string `json:"family_id"`
	}
	if decodeJSONRequest(w, r, &request) != nil || strings.TrimSpace(request.Subject) == "" ||
		validateClientID(request.ClientID) != nil || strings.TrimSpace(request.Resource) == "" || strings.TrimSpace(request.FamilyID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_request"})
		return
	}
	// A single scope binds the exact pair, not a cross product of two lists.
	scope := "identity.sessions.revoke:" + request.ClientID + ":" + request.Resource
	if !slices.Contains(p.Token.Scope, scope) || !slices.Contains(p.Client.AllowedScopes, scope) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "session_revocation_denied"})
		return
	}
	if !a.allowRateLimit(w, "session-revoke:"+p.Client.ID, a.config.AdminRateLimit) {
		return
	}
	// The original grant (not a refreshed access token's audience) is
	// immutable across rotations. Resolve the public subject inside Identity.
	var userID string
	err = a.store.db.QueryRowContext(r.Context(), `SELECT u.id FROM users u
		JOIN refresh_tokens t ON t.user_id=u.id
		WHERE u.subject=$1 AND t.client_id=$2 AND t.audience=$3 AND t.family_id=$4 LIMIT 1`,
		request.Subject, request.ClientID, request.Resource, request.FamilyID).Scan(&userID)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
		return
	}
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "session service unavailable"})
		return
	}
	a.revokeSession(w, userID, request.FamilyID)
}

func (a *App) handleLogout(w http.ResponseWriter, r *http.Request) {
	var userID, browserID, familyID string
	if bearerToken(r.Header.Get("Authorization")) != "" {
		user, token, err := a.authenticatedUser(r)
		if err != nil {
			writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "invalid session"})
			return
		}
		userID, browserID, familyID = user.ID, token.BrowserSessionID, token.SessionFamilyID
		if familyID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "interactive session required"})
			return
		}
	} else {
		if !a.logoutBrowserOriginAllowed(r) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "logout origin required"})
			return
		}
		if cookie, err := r.Cookie(a.ssoSessionCookieName()); err == nil {
			session, err := a.store.SSOSession(cookie.Value, time.Now())
			if err != nil && !errors.Is(err, ErrNotFound) && !errors.Is(err, ErrExpired) {
				writeJSON(w, 503, map[string]string{"error": "session service unavailable"})
				return
			}
			if err == nil {
				userID, browserID = session.UserID, session.BrowserSessionID
			}
		}
	}
	if err := a.store.revokeBrowserSession(browserID, userID); err != nil {
		writeJSON(w, 503, map[string]string{"error": "could not end browser session"})
		return
	}
	// SSO cookies may have expired or been removed while an account refresh
	// cookie is still present (including pre-upgrade sessions). End that shared
	// session as well, and require the same browser Origin protection.
	if a.logoutBrowserOriginAllowed(r) {
		if cookie, err := r.Cookie(a.accountRefreshCookieName()); err == nil && cookie.Value != "" {
			if err := a.store.revokeAccountBrowserSession(cookie.Value, a.config.AccountFrontendClientID, time.Now()); err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "could not end browser session"})
				return
			}
		}
	}
	if familyID != "" {
		if err := a.store.RevokeUserSession(userID, familyID, time.Now()); err != nil && !errors.Is(err, ErrNotFound) {
			writeJSON(w, 503, map[string]string{"error": "could not revoke session"})
			return
		}
	}
	// Only the browser that initiated logout should have its Cookie cleared.
	// A back-channel bearer request need not carry the browser Cookie.
	a.setBrowserRefreshCookie(w, "", -time.Second)
	a.clearSSOSession(w, r)
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}

func (a *App) handleAdminListUserSessions(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	userID := strings.TrimSpace(r.PathValue("user_id"))
	if _, ok := a.store.User(userID); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	a.writeSessions(w, userID)
}

func (a *App) handleAdminRevokeUserSession(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	userID := strings.TrimSpace(r.PathValue("user_id"))
	if _, ok := a.store.User(userID); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	familyID := strings.TrimSpace(r.PathValue("family_id"))
	if familyID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "family_id is required"})
		return
	}
	if err := a.store.RevokeUserSession(userID, familyID, time.Now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke session"})
		return
	}
	a.recordAdminAudit(r, admin, "user.session.revoke", "user_session", familyID, nil, map[string]any{
		"user_id":   userID,
		"family_id": familyID,
		"status":    "revoked",
	})
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}

func (a *App) writeSessions(w http.ResponseWriter, userID string) {
	sessions, err := a.store.UserSessions(userID, time.Now())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list sessions"})
		return
	}
	response := make([]sessionResponse, 0, len(sessions))
	for _, session := range sessions {
		response = append(response, sessionToResponse(session, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"sessions": response})
}

func (a *App) revokeSession(w http.ResponseWriter, userID, familyID string) {
	familyID = strings.TrimSpace(familyID)
	if familyID == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "family_id is required"})
		return
	}
	if err := a.store.RevokeUserSession(userID, familyID, time.Now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "session not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke session"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked"})
}

func sessionToResponse(session UserSession, includeUserID bool) sessionResponse {
	response := sessionResponse{
		FamilyID:   session.FamilyID,
		ClientID:   session.ClientID,
		Scope:      append([]string(nil), session.Scope...),
		CreatedAt:  session.CreatedAt,
		LastUsedAt: session.LastUsedAt,
		ExpiresAt:  session.ExpiresAt,
		RevokedAt:  session.RevokedAt,
		LastUsedIP: session.LastUsedIP,
		UserAgent:  session.UserAgent,
		Active:     session.Active,
	}
	if includeUserID {
		response.UserID = session.UserID
	}
	return response
}

func (a *App) startRefreshTokenCleanup(ctx context.Context) {
	go runRefreshTokenCleanupWorker(ctx, a.store, refreshTokenCleanupInterval, refreshTokenCleanupRetention, refreshTokenCleanupBatchSize)
}

func runRefreshTokenCleanupWorker(ctx context.Context, store *Store, interval, retention time.Duration, batchSize int) {
	if interval <= 0 {
		interval = refreshTokenCleanupInterval
	}
	if retention < 0 {
		retention = refreshTokenCleanupRetention
	}
	if batchSize <= 0 {
		batchSize = refreshTokenCleanupBatchSize
	}

	cleanup := func() {
		if _, err := store.db.ExecContext(ctx, "DELETE FROM pending_invite_tickets WHERE expires_at<=now()"); err != nil && ctx.Err() == nil {
			log.Printf("expired invitation ticket cleanup failed: %v", err)
		}
		deleted, err := cleanupExpiredRefreshTokens(ctx, store, time.Now().UTC().Add(-retention), batchSize, refreshTokenCleanupMaxBatches)
		if err != nil {
			if ctx.Err() == nil {
				log.Printf("expired refresh token cleanup failed: %v", err)
			}
			return
		}
		if deleted > 0 {
			log.Printf("cleaned up %d expired refresh tokens", deleted)
		}
	}

	cleanup()

	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			cleanup()
		}
	}
}

func cleanupExpiredRefreshTokens(ctx context.Context, store *Store, cutoff time.Time, batchSize, maxBatches int) (int64, error) {
	if batchSize <= 0 {
		batchSize = refreshTokenCleanupBatchSize
	}
	if maxBatches <= 0 {
		maxBatches = refreshTokenCleanupMaxBatches
	}
	var total int64
	for i := 0; i < maxBatches; i++ {
		if ctx.Err() != nil {
			return total, ctx.Err()
		}
		deleted, err := store.DeleteExpiredRefreshTokens(ctx, cutoff, batchSize)
		total += deleted
		if err != nil {
			return total, err
		}
		if deleted < int64(batchSize) {
			break
		}
	}
	return total, nil
}
