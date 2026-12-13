package app

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

var errDirectoryAdminProtected = errors.New("operations administrator cannot be deleted through the directory")

func directoryDeleteAllowed(token AccessToken, issuer string) bool {
	return principalType(token) == "workload" && token.Audience == issuer+"/api/directory" && slices.Contains(token.Scope, "identity.directory.delete")
}

type directoryDeleteRequest struct {
	ActorIssuer string `json:"actor_issuer"`
	ActorSub    string `json:"actor_sub"`
	RequestID   string `json:"request_id"`
}

func (a *App) handleDirectoryDelete(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token, _, err := a.authenticatedAccessToken(bearerToken(r.Header.Get("Authorization")), time.Now())
	if err != nil {
		writeJSON(w, 401, map[string]string{"error": "invalid_token"})
		return
	}
	if !directoryDeleteAllowed(token, a.config.Issuer) {
		writeJSON(w, 403, map[string]string{"error": "directory_delete_denied"})
		return
	}
	if !a.allowRateLimit(w, "directory-delete:"+token.ClientID, a.config.AdminRateLimit) {
		return
	}
	var request directoryDeleteRequest
	if err := decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	subject := r.PathValue("sub")
	if request.ActorIssuer != a.config.Issuer || strings.TrimSpace(request.ActorSub) == "" || len(request.ActorSub) > 128 || strings.TrimSpace(request.RequestID) == "" || len(request.RequestID) > 128 || strings.TrimSpace(subject) == "" || len(subject) > 128 {
		writeJSON(w, 400, map[string]string{"error": "valid subject, actor and request ID required"})
		return
	}
	_, err = a.store.deleteOrdinaryUserWithAudit(subject, AdminAuditLog{
		ID: "audit_" + randomToken(16), Action: "user.delete", ResourceType: "user",
		IPAddress: sanitizeLogField(a.requestIP(r), 128), UserAgent: requestUserAgent(r),
		Before: map[string]any{}, After: map[string]any{
			"status": "deleted", "subject": subject, "workload_client_id": token.ClientID,
			"actor_issuer": request.ActorIssuer, "actor_sub": request.ActorSub, "request_id": request.RequestID,
		}, CreatedAt: time.Now(),
	}, a.revokeDeletedUserAccess)
	if err != nil {
		switch {
		case errors.Is(err, errDirectoryAdminProtected):
			writeJSON(w, 403, map[string]string{"error": "operations_admin_protected"})
		case errors.Is(err, ErrNotFound):
			writeJSON(w, 404, map[string]string{"error": "user_not_found"})
		default:
			writeJSON(w, 503, map[string]string{"error": "directory_delete_unavailable"})
		}
		return
	}
	writeJSON(w, 200, map[string]string{"status": "deleted", "sub": subject})
}

func (a *App) revokeDeletedUserAccess(userID string) error {
	if err := a.store.RevokeUserSessions(userID, time.Now()); err != nil {
		return err
	}
	if err := a.store.RevokeSSOSessionsByUser(userID); err != nil {
		return err
	}
	return a.store.RevokePersonalAccessTokensByUser(userID, time.Now())
}
