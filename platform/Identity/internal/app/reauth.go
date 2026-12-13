package app

import (
	"net/http"
	"strings"
	"time"
)

const recentAuthenticationTTL = 5 * time.Minute

type reauthenticationRequest struct {
	VerificationCode string `json:"verification_code"`
}

func (a *App) requireRecentAuthentication(w http.ResponseWriter, user User, token AccessToken) bool {
	if a.store.HasRecentAuthentication(user.ID, token.SessionFamilyID) {
		return true
	}
	writeJSON(w, http.StatusPreconditionRequired, map[string]string{
		"error":             "reauthentication_required",
		"error_description": "recent authentication is required for this action",
	})
	return false
}

func (a *App) handleCreateReauthenticationCode(w http.ResponseWriter, r *http.Request) {
	user, token, ok := a.requireUserAccess(w, r, scopeAccountWrite)
	if !ok {
		return
	}
	identifier := preferredReauthenticationIdentifier(user)
	if identifier == "" {
		writeJSON(w, http.StatusConflict, map[string]string{
			"error":             "reauthentication_unavailable",
			"error_description": "the account has no verified contact; sign in again",
		})
		return
	}
	if !a.allowRateLimit(w, "reauthentication_code:ip:"+rateLimitPart(a.requestIP(r)), a.config.VerificationCodeRateLimit*4) ||
		!a.allowRateLimit(w, "reauthentication_code:user:"+rateLimitPart(user.ID), a.config.VerificationCodeRateLimit) {
		return
	}
	code := randomDigits(6)
	if err := a.sendVerificationCode(identifier, code); err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]string{"error": "verification code delivery failed"})
		return
	}
	if err := a.store.SaveReauthenticationCode(user.ID, token.SessionFamilyID, identifier, code, time.Now().Add(a.config.VerificationCodeTTL)); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "could not persist verification code"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "sent", "identifier": maskIdentifier(identifier)})
}

func (a *App) handleReauthenticate(w http.ResponseWriter, r *http.Request) {
	user, token, ok := a.requireUserAccess(w, r, scopeAccountWrite)
	if !ok {
		return
	}
	userRateLimitKey := "reauthentication:user:" + rateLimitPart(user.ID)
	if !a.allowRateLimit(w, userRateLimitKey, a.config.LoginRateLimit) ||
		!a.allowRateLimit(w, "reauthentication:ip:"+rateLimitPart(a.requestIP(r)), a.config.LoginRateLimit*4) {
		return
	}
	var request reauthenticationRequest
	if err := decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	code := strings.TrimSpace(request.VerificationCode)
	if code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "verification_code is required"})
		return
	}

	verified := false
	if identifier := preferredReauthenticationIdentifier(user); identifier != "" {
		verified = a.store.VerifyReauthenticationCode(user.ID, token.SessionFamilyID, identifier, code)
	}
	if !verified {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "reauthentication_failed"})
		return
	}
	if err := a.store.MarkRecentAuthentication(user.ID, token.SessionFamilyID, a.config.RecentAuthenticationTTL); err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "could not persist recent authentication"})
		return
	}
	_ = a.store.ResetRateLimit(userRateLimitKey)
	writeJSON(w, http.StatusOK, map[string]any{"status": "verified", "expires_in": int(a.config.RecentAuthenticationTTL.Seconds())})
}

func preferredReauthenticationIdentifier(user User) string {
	if user.EmailVerified && user.Email != "" {
		return user.Email
	}
	if user.PhoneVerified && user.Phone != "" {
		return user.Phone
	}
	return ""
}

func maskIdentifier(identifier string) string {
	identifier = strings.TrimSpace(identifier)
	if at := strings.IndexByte(identifier, '@'); at > 1 {
		return identifier[:1] + strings.Repeat("*", at-1) + identifier[at:]
	}
	if len(identifier) > 7 {
		return identifier[:3] + strings.Repeat("*", len(identifier)-7) + identifier[len(identifier)-4:]
	}
	if identifier == "" {
		return ""
	}
	return strings.Repeat("*", len(identifier))
}
