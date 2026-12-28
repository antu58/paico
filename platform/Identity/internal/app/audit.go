package app

import (
	"encoding/json"
	"log"
	"net/http"
	"strconv"
	"time"
)

type adminAuditLogResponse struct {
	ID           string         `json:"id"`
	ActorUserID  string         `json:"actor_user_id,omitempty"`
	Action       string         `json:"action"`
	ResourceType string         `json:"resource_type"`
	ResourceID   string         `json:"resource_id,omitempty"`
	IPAddress    string         `json:"ip_address,omitempty"`
	UserAgent    string         `json:"user_agent,omitempty"`
	Before       map[string]any `json:"before"`
	After        map[string]any `json:"after"`
	CreatedAt    time.Time      `json:"created_at"`
}

func (a *App) handleAdminAuditLogs(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}

	limit := 100
	if rawLimit := r.URL.Query().Get("limit"); rawLimit != "" {
		parsed, err := strconv.Atoi(rawLimit)
		if err != nil || parsed <= 0 || parsed > 500 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid limit"})
			return
		}
		limit = parsed
	}

	logs, err := a.store.AdminAuditLogs(limit)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list audit logs"})
		return
	}
	response := make([]adminAuditLogResponse, 0, len(logs))
	for _, entry := range logs {
		response = append(response, adminAuditLogToResponse(entry))
	}
	writeJSON(w, http.StatusOK, map[string]any{"audit_logs": response})
}

func (a *App) recordAdminAudit(r *http.Request, actor User, action, resourceType, resourceID string, before, after any) {
	if a == nil || a.store == nil {
		return
	}
	entry := a.adminAuditEntry(r, actor, action, resourceType, resourceID, before, after)
	if err := a.store.SaveAdminAuditLog(entry); err != nil {
		log.Printf("admin audit log write failed: %v", err)
	}
}

func (a *App) adminAuditEntry(r *http.Request, actor User, action, resourceType, resourceID string, before, after any) AdminAuditLog {
	return AdminAuditLog{
		ID:           "aud_" + randomToken(20),
		ActorUserID:  actor.ID,
		Action:       sanitizeLogField(action, 128),
		ResourceType: sanitizeLogField(resourceType, 128),
		ResourceID:   sanitizeLogField(resourceID, 256),
		IPAddress:    sanitizeLogField(a.requestIP(r), 128),
		UserAgent:    requestUserAgent(r),
		Before:       auditPayload(before),
		After:        auditPayload(after),
		CreatedAt:    time.Now(),
	}
}

func adminAuditLogToResponse(entry AdminAuditLog) adminAuditLogResponse {
	return adminAuditLogResponse{
		ID:           entry.ID,
		ActorUserID:  entry.ActorUserID,
		Action:       entry.Action,
		ResourceType: entry.ResourceType,
		ResourceID:   entry.ResourceID,
		IPAddress:    entry.IPAddress,
		UserAgent:    entry.UserAgent,
		Before:       entry.Before,
		After:        entry.After,
		CreatedAt:    entry.CreatedAt,
	}
}

func auditPayload(value any) map[string]any {
	if value == nil {
		return nil
	}
	if payload, ok := value.(map[string]any); ok {
		return payload
	}
	data, err := json.Marshal(value)
	if err != nil {
		return map[string]any{"summary": "unserializable"}
	}
	var payload map[string]any
	if err := json.Unmarshal(data, &payload); err != nil {
		return map[string]any{"summary": string(data)}
	}
	return payload
}
