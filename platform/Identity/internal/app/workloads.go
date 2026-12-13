package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"
)

const (
	oauthClientCredentialType   = "oauth_client_credential"
	defaultClientCredentialDays = 90
	maxClientCredentialDays     = 3650
)

type workloadResponse struct {
	ID              string    `json:"id"`
	Subject         string    `json:"subject"`
	Name            string    `json:"name"`
	Description     string    `json:"description,omitempty"`
	Disabled        bool      `json:"disabled"`
	CreatedByUserID string    `json:"created_by_user_id,omitempty"`
	CreatedAt       time.Time `json:"created_at"`
	UpdatedAt       time.Time `json:"updated_at"`
}

type oauthClientCredentialResponse struct {
	ID                string     `json:"id"`
	ClientID          string     `json:"client_id"`
	Name              string     `json:"name"`
	ClientSecret      string     `json:"client_secret,omitempty"`
	SecretPrefix      string     `json:"secret_prefix"`
	ExpiresAt         *time.Time `json:"expires_at,omitempty"`
	RevokedAt         *time.Time `json:"revoked_at,omitempty"`
	LastUsedAt        *time.Time `json:"last_used_at,omitempty"`
	LastUsedIP        string     `json:"last_used_ip,omitempty"`
	LastUsedUserAgent string     `json:"last_used_user_agent,omitempty"`
	CreatedByUserID   string     `json:"created_by_user_id,omitempty"`
	CreatedAt         time.Time  `json:"created_at"`
	Status            string     `json:"status"`
}

func (a *App) handleListWorkloads(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	workloads, err := a.store.Workloads()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list workloads"})
		return
	}
	response := make([]workloadResponse, 0, len(workloads))
	for _, workload := range workloads {
		response = append(response, workloadToResponse(workload))
	}
	writeJSON(w, http.StatusOK, map[string]any{"workloads": response})
}

func (a *App) handleCreateWorkload(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	var input struct {
		Name        string `json:"name"`
		Description string `json:"description"`
		Disabled    bool   `json:"disabled"`
	}
	if err := decodeJSONRequest(w, r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	input.Name = strings.TrimSpace(input.Name)
	input.Description = strings.TrimSpace(input.Description)
	if input.Name == "" || len(input.Name) > 120 || len(input.Description) > 1000 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required (max 120); description max is 1000"})
		return
	}
	now := time.Now()
	id := "wld_" + randomToken(16)
	workload := WorkloadIdentity{
		ID: id, Subject: "workload:" + id, Name: input.Name, Description: input.Description,
		Disabled: input.Disabled, CreatedByUserID: admin.ID, CreatedAt: now, UpdatedAt: now,
	}
	if err := a.store.CreateWorkload(workload); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "could not create workload"})
		return
	}
	a.recordAdminAudit(r, admin, "workload.create", "workload", workload.ID, nil, workloadToResponse(workload))
	writeJSON(w, http.StatusCreated, workloadToResponse(workload))
}

func (a *App) handleGetWorkload(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	workload, err := a.store.Workload(r.PathValue("workload_id"))
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "workload not found"})
		return
	}
	writeJSON(w, http.StatusOK, workloadToResponse(workload))
}

func (a *App) handleUpdateWorkload(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	var raw map[string]json.RawMessage
	if err := decodeJSONRequest(w, r, &raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := rejectUnknownJSONFields(raw, "name", "description", "disabled"); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	var before WorkloadIdentity
	updated, err := a.store.UpdateWorkload(r.PathValue("workload_id"), func(current WorkloadIdentity) (WorkloadIdentity, error) {
		before = current
		next := current
		if value, exists := raw["name"]; exists {
			if err := json.Unmarshal(value, &next.Name); err != nil {
				return WorkloadIdentity{}, errors.New("invalid name")
			}
			next.Name = strings.TrimSpace(next.Name)
		}
		if value, exists := raw["description"]; exists {
			if err := json.Unmarshal(value, &next.Description); err != nil {
				return WorkloadIdentity{}, errors.New("invalid description")
			}
			next.Description = strings.TrimSpace(next.Description)
		}
		if value, exists := raw["disabled"]; exists {
			if err := json.Unmarshal(value, &next.Disabled); err != nil {
				return WorkloadIdentity{}, errors.New("invalid disabled")
			}
		}
		if next.Name == "" || len(next.Name) > 120 || len(next.Description) > 1000 {
			return WorkloadIdentity{}, errors.New("name is required (max 120); description max is 1000")
		}
		next.UpdatedAt = time.Now()
		return next, nil
	})
	if err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, ErrNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]string{"error": err.Error()})
		return
	}
	a.recordAdminAudit(r, admin, "workload.update", "workload", updated.ID, workloadToResponse(before), workloadToResponse(updated))
	writeJSON(w, http.StatusOK, workloadToResponse(updated))
}

func (a *App) handleDeleteWorkload(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	deleted, err := a.store.DeleteWorkload(r.PathValue("workload_id"))
	if err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "workload not found"})
		case errors.Is(err, ErrWorkloadInUse):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete workload"})
		}
		return
	}
	a.recordAdminAudit(r, admin, "workload.delete", "workload", deleted.ID, workloadToResponse(deleted), nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted", "workload_id": deleted.ID})
}

func (a *App) handleListOAuthClientCredentials(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	clientID := r.PathValue("client_id")
	if _, ok := a.store.Client(clientID); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "client not found"})
		return
	}
	credentials, err := a.store.OAuthClientCredentials(clientID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list client credentials"})
		return
	}
	response := make([]oauthClientCredentialResponse, 0, len(credentials))
	for _, credential := range credentials {
		response = append(response, oauthClientCredentialToResponse(credential, "", time.Now()))
	}
	writeJSON(w, http.StatusOK, map[string]any{"credentials": response})
}

func (a *App) handleCreateOAuthClientCredential(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	clientID := r.PathValue("client_id")
	client, exists := a.store.Client(clientID)
	if !exists || clientRole(client) == clientRoleInteractive {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "credentials can only be created for workload or resource_server clients"})
		return
	}
	var input struct {
		Name          string `json:"name"`
		ExpiresInDays *int   `json:"expires_in_days"`
	}
	if err := decodeJSONRequest(w, r, &input); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	days := defaultClientCredentialDays
	if input.ExpiresInDays != nil {
		days = *input.ExpiresInDays
	}
	if days < 0 || days > maxClientCredentialDays || (a.config.isProduction() && days == 0) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "expires_in_days must be 1..3650 in production; 0 is only allowed outside production"})
		return
	}
	var expiresAt *time.Time
	if days > 0 {
		value := time.Now().Add(time.Duration(days) * 24 * time.Hour)
		expiresAt = &value
	}
	credential, plain, err := newOAuthClientCredential(clientID, input.Name, admin.ID, expiresAt, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := a.store.CreateOAuthClientCredential(credential); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "could not create client credential"})
		return
	}
	a.recordAdminAudit(r, admin, "client_credential.create", "client_credential", credential.ID, nil,
		oauthClientCredentialToResponse(credential, "", time.Now()))
	writeJSON(w, http.StatusCreated, oauthClientCredentialToResponse(credential, plain, time.Now()))
}

func (a *App) handleRevokeOAuthClientCredential(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	credential, err := a.store.RevokeOAuthClientCredential(r.PathValue("client_id"), r.PathValue("credential_id"), time.Now())
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, ErrNotFound) {
			status = http.StatusNotFound
		}
		writeJSON(w, status, map[string]string{"error": "client credential not found"})
		return
	}
	a.recordAdminAudit(r, admin, "client_credential.revoke", "client_credential", credential.ID, nil,
		oauthClientCredentialToResponse(credential, "", time.Now()))
	writeJSON(w, http.StatusOK, oauthClientCredentialToResponse(credential, "", time.Now()))
}

func newOAuthClientCredential(clientID, name, actorID string, expiresAt *time.Time, now time.Time) (OAuthClientCredential, string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "credential"
	}
	if len(name) > 100 {
		return OAuthClientCredential{}, "", errors.New("credential name max is 100")
	}
	id := "cc_" + randomToken(12)
	plain := "id_cc_" + id + "." + randomToken(32)
	hash, err := hashClientSecret(plain)
	if err != nil {
		return OAuthClientCredential{}, "", err
	}
	prefix := plain
	if len(prefix) > 28 {
		prefix = prefix[:28]
	}
	return OAuthClientCredential{
		ID: id, ClientID: clientID, Name: name, SecretHash: hash, SecretPrefix: prefix,
		ExpiresAt: expiresAt, CreatedByUserID: actorID, CreatedAt: now,
	}, plain, nil
}

func workloadToResponse(workload WorkloadIdentity) workloadResponse {
	return workloadResponse{ID: workload.ID, Subject: workload.Subject, Name: workload.Name, Description: workload.Description,
		Disabled: workload.Disabled, CreatedByUserID: workload.CreatedByUserID, CreatedAt: workload.CreatedAt, UpdatedAt: workload.UpdatedAt}
}

func oauthClientCredentialToResponse(credential OAuthClientCredential, plain string, now time.Time) oauthClientCredentialResponse {
	status := "active"
	if credential.RevokedAt != nil {
		status = "revoked"
	} else if credential.ExpiresAt != nil && !now.Before(*credential.ExpiresAt) {
		status = "expired"
	}
	return oauthClientCredentialResponse{
		ID: credential.ID, ClientID: credential.ClientID, Name: credential.Name, ClientSecret: plain,
		SecretPrefix: credential.SecretPrefix, ExpiresAt: credential.ExpiresAt, RevokedAt: credential.RevokedAt,
		LastUsedAt: credential.LastUsedAt, LastUsedIP: credential.LastUsedIP, LastUsedUserAgent: credential.LastUsedUserAgent,
		CreatedByUserID: credential.CreatedByUserID, CreatedAt: credential.CreatedAt, Status: status,
	}
}
