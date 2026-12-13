package app

import (
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

type loginEventResponse struct {
	ID               string    `json:"id"`
	UserID           string    `json:"user_id,omitempty"`
	ClientID         string    `json:"client_id"`
	IdentityProvider string    `json:"identity_provider"`
	Identifier       string    `json:"identifier,omitempty"`
	IPAddress        string    `json:"ip_address,omitempty"`
	UserAgent        string    `json:"user_agent,omitempty"`
	Success          bool      `json:"success"`
	FailureReason    string    `json:"failure_reason,omitempty"`
	CreatedAt        time.Time `json:"created_at"`
}

func (a *App) handleListLoginHistory(w http.ResponseWriter, r *http.Request) {
	user, _, ok := a.requireUserAccess(w, r, scopeAccountRead)
	if !ok {
		return
	}
	a.writeLoginHistory(w, user.ID, requestLimit(r, 100))
}

func (a *App) handleAdminListUserLoginHistory(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	userID := strings.TrimSpace(r.PathValue("user_id"))
	if _, ok := a.store.User(userID); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	a.writeLoginHistory(w, userID, requestLimit(r, 100))
}

func (a *App) writeLoginHistory(w http.ResponseWriter, userID string, limit int) {
	events, err := a.store.LoginEventsByUser(userID, limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list login history"})
		return
	}
	response := make([]loginEventResponse, 0, len(events))
	for _, event := range events {
		response = append(response, loginEventToResponse(event))
	}
	writeJSON(w, http.StatusOK, map[string]any{"login_events": response})
}

func (a *App) recordLoginEvent(event LoginEvent) {
	if event.ID == "" {
		event.ID = "lev_" + randomToken(16)
	}
	if event.CreatedAt.IsZero() {
		event.CreatedAt = time.Now()
	}
	event.IPAddress = sanitizeLogField(event.IPAddress, 128)
	event.UserAgent = sanitizeLogField(event.UserAgent, 512)
	event.Identifier = sanitizeLogField(event.Identifier, 254)
	event.FailureReason = sanitizeLogField(event.FailureReason, 256)
	if err := a.store.SaveLoginEvent(event); err != nil {
		log.Printf("save login event failed: %v", err)
	}
}

func loginEventToResponse(event LoginEvent) loginEventResponse {
	return loginEventResponse{
		ID:               event.ID,
		UserID:           event.UserID,
		ClientID:         event.ClientID,
		IdentityProvider: event.IdentityProvider,
		Identifier:       event.Identifier,
		IPAddress:        event.IPAddress,
		UserAgent:        event.UserAgent,
		Success:          event.Success,
		FailureReason:    event.FailureReason,
		CreatedAt:        event.CreatedAt,
	}
}

func requestLimit(r *http.Request, defaultLimit int) int {
	limit := defaultLimit
	if raw := strings.TrimSpace(r.URL.Query().Get("limit")); raw != "" {
		if parsed, err := strconv.Atoi(raw); err == nil {
			limit = parsed
		}
	}
	if limit <= 0 {
		return defaultLimit
	}
	if limit > 200 {
		return 200
	}
	return limit
}
