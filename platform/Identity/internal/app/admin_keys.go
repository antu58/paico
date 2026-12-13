package app

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"
)

func (a *App) handleSigningKeyStatus(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	writeJSON(w, http.StatusOK, a.signingKeys.Status(time.Now()))
}

func (a *App) handleRotateSigningKey(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}

	var request struct {
		KID string `json:"kid"`
	}
	if err := decodeOptionalJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	rotatedAt := time.Now()
	key, err := a.signingKeys.Rotate(strings.TrimSpace(request.KID), rotatedAt)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not rotate signing key"})
		return
	}
	a.recordAdminAudit(r, admin, "signing_key.rotate", "signing_key", key.KID, nil, map[string]any{
		"kid":    key.KID,
		"status": key.Status,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"kid":    key.KID,
		"status": key.Status,
	})
}

func (a *App) handleDisableSigningKey(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}

	var request struct {
		Force bool `json:"force"`
	}
	if err := decodeOptionalJSON(r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	kid := r.PathValue("kid")
	if err := a.signingKeys.Disable(kid, request.Force, time.Now()); err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "signing key not found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.recordAdminAudit(r, admin, "signing_key.disable", "signing_key", kid, nil, map[string]any{
		"kid":    kid,
		"force":  request.Force,
		"status": signingKeyDisabled,
	})
	writeJSON(w, http.StatusOK, map[string]any{
		"kid":    kid,
		"status": signingKeyDisabled,
	})
}

func (a *App) handleCleanupSigningKeys(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}

	deleted, err := a.signingKeys.CleanupExpired(time.Now())
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not clean up signing keys"})
		return
	}
	a.recordAdminAudit(r, admin, "signing_key.cleanup", "signing_key", "", nil, map[string]any{"deleted": deleted})
	writeJSON(w, http.StatusOK, map[string]any{"deleted": deleted})
}

func decodeOptionalJSON(r *http.Request, target any) error {
	if r.Body == nil {
		return nil
	}
	defer r.Body.Close()
	body, err := io.ReadAll(io.LimitReader(r.Body, maxRequestBodyBytes+1))
	if err != nil {
		return errors.New("invalid json")
	}
	if int64(len(body)) > maxRequestBodyBytes {
		return errors.New("request body too large")
	}
	if strings.TrimSpace(string(body)) == "" {
		return nil
	}
	if err := rejectDuplicateJSONKeys(body); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(body))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(target); err != nil {
		return errors.New("invalid json")
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return errors.New("invalid json")
	}
	return nil
}
