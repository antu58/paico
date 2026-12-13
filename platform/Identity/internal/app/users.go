package app

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defaultAdminUsersLimit = 100
	maxAdminUsersLimit     = 500
)

type userResponse struct {
	ID            string    `json:"id"`
	Subject       string    `json:"sub"`
	Name          string    `json:"name"`
	Email         string    `json:"email,omitempty"`
	EmailVerified bool      `json:"email_verified"`
	Phone         string    `json:"phone,omitempty"`
	PhoneVerified bool      `json:"phone_verified"`
	IsAdmin       bool      `json:"is_admin"`
	Disabled      bool      `json:"disabled"`
	CreatedAt     time.Time `json:"created_at"`
}

type createUserRequest struct {
	Name          string `json:"name"`
	Email         string `json:"email"`
	EmailVerified *bool  `json:"email_verified"`
	Phone         string `json:"phone"`
	PhoneVerified *bool  `json:"phone_verified"`
	IsAdmin       bool   `json:"is_admin"`
	Disabled      bool   `json:"disabled"`
}

type updateMeRequest struct {
	Name string `json:"name"`
}

type externalIdentityResponse struct {
	Issuer    string    `json:"issuer"`
	Subject   string    `json:"subject"`
	UserID    string    `json:"user_id"`
	CreatedAt time.Time `json:"created_at"`
}

func (a *App) handleGetMe(w http.ResponseWriter, r *http.Request) {
	user, _, ok := a.requireUserAccess(w, r, scopeAccountRead)
	if !ok {
		return
	}
	writeJSON(w, http.StatusOK, userToResponse(user))
}

func (a *App) handleUpdateMe(w http.ResponseWriter, r *http.Request) {
	user, _, ok := a.requireUserAccess(w, r, scopeAccountWrite)
	if !ok {
		return
	}

	var request updateMeRequest
	if err := decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	name := strings.TrimSpace(request.Name)
	if name == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "name is required"})
		return
	}

	updated, err := a.store.UpdateUser(user.ID, func(user User) (User, error) {
		user.Name = name
		return user, nil
	})
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, userToResponse(updated))
}

func (a *App) handleAdminListUsers(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}

	limit, offset, ok := parseAdminUsersPage(w, r)
	if !ok {
		return
	}
	users, total, err := a.store.Users(r.Context(), limit, offset)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list users"})
		return
	}
	response := make([]userResponse, 0, len(users))
	for _, user := range users {
		response = append(response, userToResponse(user))
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"users":  response,
		"limit":  limit,
		"offset": offset,
		"total":  total,
	})
}

func (a *App) handleAdminCreateUser(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}

	var request createUserRequest
	if err := decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	user, err := userFromCreateRequest(request, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	created, err := a.store.CreateUser(user)
	if err != nil {
		if errors.Is(err, ErrIdentifierAlreadyUsed) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "identifier_already_used", "error_description": "email or phone is already registered"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create user"})
		return
	}

	a.recordAdminAudit(r, admin, "user.create", "user", created.ID, nil, userToResponse(created))
	writeJSON(w, http.StatusCreated, userToResponse(created))
}

func (a *App) handleAdminPreflightCreateUser(w http.ResponseWriter, r *http.Request) {
	if _, _, ok := a.requireAdminUserBase(w, r); !ok {
		return
	}
	var request createUserRequest
	if err := decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	user, err := userFromCreateRequest(request, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	for _, identifier := range []string{user.Email, user.Phone} {
		if identifier == "" {
			continue
		}
		_, exists, err := a.store.UserByIdentifier(identifier)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not validate identifier"})
			return
		}
		if exists {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "identifier_already_used", "error_description": "email or phone is already registered"})
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]bool{"valid": true})
}

func (a *App) handleAdminGetUser(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}

	user, ok := a.store.User(r.PathValue("user_id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	writeJSON(w, http.StatusOK, userToResponse(user))
}

func (a *App) handleAdminUpdateUser(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}

	var raw map[string]json.RawMessage
	if err := decodeJSONRequest(w, r, &raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := rejectUnknownJSONFields(raw, "name", "is_admin", "disabled"); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	var shouldRevokeSessions bool
	var before User
	updated, err := a.store.UpdateUser(r.PathValue("user_id"), func(user User) (User, error) {
		before = user
		next := user
		if rawName, ok := raw["name"]; ok {
			if err := json.Unmarshal(rawName, &next.Name); err != nil {
				return User{}, errors.New("invalid name")
			}
			next.Name = strings.TrimSpace(next.Name)
		}
		if rawIsAdmin, ok := raw["is_admin"]; ok {
			if err := json.Unmarshal(rawIsAdmin, &next.IsAdmin); err != nil {
				return User{}, errors.New("invalid is_admin")
			}
		}
		if rawDisabled, ok := raw["disabled"]; ok {
			if err := json.Unmarshal(rawDisabled, &next.Disabled); err != nil {
				return User{}, errors.New("invalid disabled")
			}
		}
		shouldRevokeSessions = (!user.Disabled && next.Disabled) || (user.IsAdmin && !next.IsAdmin)
		return next, nil
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if shouldRevokeSessions {
		if err := a.store.RevokeUserSessions(updated.ID, time.Now()); err != nil {
			a.recordAdminAudit(r, admin, "user.update", "user", updated.ID, userToResponse(before), map[string]any{
				"user":                 userToResponse(updated),
				"session_revoke_error": true,
			})
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke user sessions"})
			return
		}
		if err := a.store.RevokeSSOSessionsByUser(updated.ID); err != nil {
			a.recordAdminAudit(r, admin, "user.update", "user", updated.ID, userToResponse(before), map[string]any{
				"user":                     userToResponse(updated),
				"sso_session_revoke_error": true,
			})
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke user SSO sessions"})
			return
		}
		if err := a.store.RevokePersonalAccessTokensByUser(updated.ID, time.Now()); err != nil {
			a.recordAdminAudit(r, admin, "user.update", "user", updated.ID, userToResponse(before), map[string]any{
				"user":                        userToResponse(updated),
				"personal_token_revoke_error": true,
			})
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke personal access tokens"})
			return
		}
	}

	a.recordAdminAudit(r, admin, "user.update", "user", updated.ID, userToResponse(before), userToResponse(updated))
	writeJSON(w, http.StatusOK, userToResponse(updated))
}

func (a *App) handleAdminDeleteUser(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}

	userID := strings.TrimSpace(r.PathValue("user_id"))
	if userID == admin.ID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "current admin user cannot be deleted"})
		return
	}
	if _, ok := a.store.User(userID); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	if err := a.store.RevokeUserSessions(userID, time.Now()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke user sessions"})
		return
	}
	if err := a.store.RevokeSSOSessionsByUser(userID); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke user SSO sessions"})
		return
	}
	if err := a.store.RevokePersonalAccessTokensByUser(userID, time.Now()); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not revoke personal access tokens"})
		return
	}

	deleted, err := a.store.DeleteUserWithAudit(userID, AdminAuditLog{
		ID:           "audit_" + randomToken(16),
		ActorUserID:  admin.ID,
		Action:       "user.delete",
		ResourceType: "user",
		ResourceID:   userID,
		IPAddress:    sanitizeLogField(a.requestIP(r), 128),
		UserAgent:    requestUserAgent(r),
		Before:       map[string]any{},
		After:        map[string]any{"status": "deleted", "user_id": userID},
		CreatedAt:    time.Now(),
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete user"})
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted", "user_id": deleted.ID})
}

func (a *App) handleAdminListUserExternalIdentities(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}

	userID := strings.TrimSpace(r.PathValue("user_id"))
	if _, ok := a.store.User(userID); !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "user not found"})
		return
	}
	identities, err := a.store.ExternalIdentitiesByUser(userID)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list external identities"})
		return
	}
	response := make([]externalIdentityResponse, 0, len(identities))
	for _, identity := range identities {
		response = append(response, externalIdentityToResponse(identity))
	}
	writeJSON(w, http.StatusOK, map[string]any{"external_identities": response})
}

func userFromCreateRequest(request createUserRequest, now time.Time) (User, error) {
	email := strings.TrimSpace(request.Email)
	if email != "" {
		normalized, ok := normalizeEmailIdentifier(email)
		if !ok {
			return User{}, errors.New("email must be a valid email address")
		}
		email = normalized
	}

	phone := strings.TrimSpace(request.Phone)
	if phone != "" {
		normalized, ok := normalizePhoneIdentifier(phone)
		if !ok {
			return User{}, errors.New("phone must be a valid phone number")
		}
		phone = normalized
	}
	if email == "" && phone == "" {
		return User{}, errors.New("email or phone is required")
	}
	if request.EmailVerified != nil && *request.EmailVerified && email == "" {
		return User{}, errors.New("email_verified requires email")
	}
	if request.PhoneVerified != nil && *request.PhoneVerified && phone == "" {
		return User{}, errors.New("phone_verified requires phone")
	}

	emailVerified := false
	if request.EmailVerified != nil {
		emailVerified = *request.EmailVerified
	}
	phoneVerified := false
	if request.PhoneVerified != nil {
		phoneVerified = *request.PhoneVerified
	}

	user := newUser(now)
	user.Name = strings.TrimSpace(request.Name)
	if user.Name == "" {
		if email != "" {
			user.Name = email
		} else {
			user.Name = phone
		}
	}
	user.Email = email
	user.EmailVerified = emailVerified
	user.Phone = phone
	user.PhoneVerified = phoneVerified
	user.IsAdmin = request.IsAdmin
	user.Disabled = request.Disabled
	return user, nil
}

func userToResponse(user User) userResponse {
	return userResponse{
		ID:            user.ID,
		Subject:       user.Subject,
		Name:          user.Name,
		Email:         user.Email,
		EmailVerified: user.EmailVerified,
		Phone:         user.Phone,
		PhoneVerified: user.PhoneVerified,
		IsAdmin:       user.IsAdmin,
		Disabled:      user.Disabled,
		CreatedAt:     user.CreatedAt,
	}
}

func externalIdentityToResponse(identity ExternalIdentity) externalIdentityResponse {
	return externalIdentityResponse{
		Issuer:    identity.Issuer,
		Subject:   identity.Subject,
		UserID:    identity.UserID,
		CreatedAt: identity.CreatedAt,
	}
}

func parseAdminUsersPage(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	values := r.URL.Query()
	limit := defaultAdminUsersLimit
	if raw := strings.TrimSpace(values.Get("limit")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed <= 0 || parsed > maxAdminUsersLimit {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid limit"})
			return 0, 0, false
		}
		limit = parsed
	}

	offset := 0
	if raw := strings.TrimSpace(values.Get("offset")); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid offset"})
			return 0, 0, false
		}
		offset = parsed
	}
	return limit, offset, true
}
