package app

import (
	"errors"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const accountDeletionConfirmation = "我确认注销账号"

type accountDeletionRequest struct {
	Identifier       string `json:"identifier"`
	Confirmation     string `json:"confirmation"`
	VerificationCode string `json:"verification_code"`
}

func (a *App) handleCreateAccountDeletionCode(w http.ResponseWriter, r *http.Request) {
	user, token, ok := a.requireUserAccess(w, r, scopeAccountWrite)
	if !ok {
		return
	}
	if strings.TrimSpace(token.SessionFamilyID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "account deletion requires an interactive session"})
		return
	}

	var request accountDeletionRequest
	if err := decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	identifier, err := validateAccountDeletionRequest(user, request)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if !a.allowRateLimit(w, "account_deletion_code:ip:"+rateLimitPart(a.requestIP(r)), a.config.VerificationCodeRateLimit*4) ||
		!a.allowRateLimit(w, "account_deletion_code:user:"+rateLimitPart(user.ID), a.config.VerificationCodeRateLimit) {
		return
	}
	cooldownStarted, retryAfter, err := a.store.StartAccountDeletionCodeCooldown(user.ID, identifier, a.config.VerificationCodeCooldown)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "verification code cooldown unavailable"})
		return
	}
	if !cooldownStarted {
		retrySeconds := int((retryAfter + time.Second - 1) / time.Second)
		if retrySeconds < 1 {
			retrySeconds = 1
		}
		w.Header().Set("Retry-After", strconv.Itoa(retrySeconds))
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"error": "verification code requested too soon"})
		return
	}
	clearCooldown := true
	defer func() {
		if clearCooldown {
			if err := a.store.ClearAccountDeletionCodeCooldown(user.ID, identifier); err != nil {
				log.Printf("clear account deletion code cooldown failed: %v", err)
			}
		}
	}()

	code := randomDigits(6)
	if err := a.sendVerificationCode(identifier, code); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "verification code delivery failed"})
		return
	}
	if err := a.store.SaveAccountDeletionCode(user.ID, token.SessionFamilyID, identifier, code, time.Now().Add(a.config.VerificationCodeTTL)); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "could not persist verification code"})
		return
	}
	clearCooldown = false
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent", "identifier": maskIdentifier(identifier)})
}

func (a *App) handleDeleteMyAccount(w http.ResponseWriter, r *http.Request) {
	user, token, ok := a.requireUserAccess(w, r, scopeAccountWrite)
	if !ok {
		return
	}
	if strings.TrimSpace(token.SessionFamilyID) == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "account deletion requires an interactive session"})
		return
	}

	var request accountDeletionRequest
	if err := decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	identifier, err := validateAccountDeletionRequest(user, request)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	code := strings.TrimSpace(request.VerificationCode)
	if code == "" || !a.store.VerifyAccountDeletionCode(user.ID, token.SessionFamilyID, identifier, code) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid verification code"})
		return
	}

	now := time.Now()
	if err := a.store.RevokeUserSessions(user.ID, now); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke user sessions"})
		return
	}
	if err := a.store.RevokeSSOSessionsByUser(user.ID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke SSO sessions"})
		return
	}
	if err := a.store.RevokePersonalAccessTokensByUser(user.ID, now); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke personal access tokens"})
		return
	}
	_, err = a.store.DeleteUserWithAudit(user.ID, AdminAuditLog{
		ID:           "audit_" + randomToken(16),
		Action:       "user.self_delete",
		ResourceType: "user",
		ResourceID:   user.ID,
		Before:       map[string]any{},
		After:        map[string]any{"status": "deleted"},
		CreatedAt:    now,
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete user"})
		return
	}
	if err := a.store.DeleteUserEphemeralState(user.ID); err != nil {
		log.Printf("delete account ephemeral state failed for user %s: %v", user.ID, err)
	}
	a.setBrowserRefreshCookie(w, "", -time.Second)
	a.setSSOSessionCookie(w, "", -time.Second)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted"})
}

func validateAccountDeletionRequest(user User, request accountDeletionRequest) (string, error) {
	if strings.TrimSpace(request.Confirmation) != accountDeletionConfirmation {
		return "", errors.New("account deletion confirmation is invalid")
	}
	identifier, kind, err := normalizeAndValidateIdentifier(request.Identifier)
	if err != nil {
		return "", errors.New("identifier must match a verified contact on this account")
	}
	if kind == identifierEmail && user.EmailVerified && normalizeIdentifier(user.Email) == identifier {
		return identifier, nil
	}
	if kind == identifierPhone && user.PhoneVerified && normalizeIdentifier(user.Phone) == identifier {
		return identifier, nil
	}
	return "", errors.New("identifier must match a verified contact on this account")
}
