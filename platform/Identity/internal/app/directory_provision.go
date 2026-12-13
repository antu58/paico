package app

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

// A separate workload capability can provision ordinary accounts, but cannot
// modify an existing account, verify contact details, or grant admin status.
func directoryProvisionAllowed(token AccessToken, issuer string) bool {
	return principalType(token) == "workload" && token.Audience == issuer+"/api/directory" && slices.Contains(token.Scope, "identity.directory.provision")
}

type directoryProvisionRequest struct {
	Identifier     string `json:"identifier"`
	Name           string `json:"name"`
	ActorIssuer    string `json:"actor_issuer"`
	ActorSub       string `json:"actor_sub"`
	OrganizationID string `json:"organization_id,omitempty"`
	RequestID      string `json:"request_id"`
}

func (a *App) handleDirectoryProvision(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token, _, err := a.authenticatedAccessToken(bearerToken(r.Header.Get("Authorization")), time.Now())
	if err != nil {
		writeJSON(w, 401, map[string]string{"error": "invalid_token"})
		return
	}
	if !directoryProvisionAllowed(token, a.config.Issuer) {
		writeJSON(w, 403, map[string]string{"error": "directory_provision_denied"})
		return
	}
	if !a.allowRateLimit(w, "directory-provision:"+token.ClientID, a.config.AdminRateLimit) {
		return
	}
	var request directoryProvisionRequest
	if err = decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, 400, map[string]string{"error": err.Error()})
		return
	}
	if request.ActorIssuer != a.config.Issuer || strings.TrimSpace(request.ActorSub) == "" || len(request.ActorSub) > 128 || strings.TrimSpace(request.RequestID) == "" || len(request.RequestID) > 128 || len(request.OrganizationID) > 128 || strings.TrimSpace(request.Name) == "" || utf8.RuneCountInString(request.Name) > 80 {
		writeJSON(w, 400, map[string]string{"error": "valid actor, request ID and name are required"})
		return
	}
	identifier, kind, err := normalizeAndValidateIdentifier(request.Identifier)
	if err != nil {
		writeJSON(w, 400, map[string]string{"error": "valid email or phone is required"})
		return
	}
	now := time.Now()
	user := newUser(now)
	user.Name = strings.TrimSpace(request.Name)
	if kind == identifierEmail {
		user.Email = identifier
	} else {
		user.Phone = identifier
	}
	user, created, err := a.store.provisionDirectoryUser(r.Context(), user, request, token.ClientID, a.requestIP(r), requestUserAgent(r))
	if err != nil {
		if errors.Is(err, errDirectoryAccountDisabled) {
			writeJSON(w, 409, map[string]string{"error": "account_disabled"})
			return
		}
		writeJSON(w, 503, map[string]string{"error": "directory_provision_unavailable"})
		return
	}
	status := 200
	if created {
		status = 201
	}
	writeJSON(w, status, map[string]any{"user": directoryUser{Issuer: a.config.Issuer, Sub: user.Subject, Name: user.Name, Disabled: user.Disabled}, "created": created})
}

var errDirectoryAccountDisabled = errors.New("directory account disabled")

func (s *Store) provisionDirectoryUser(ctx context.Context, user User, request directoryProvisionRequest, clientID, ip, agent string) (User, bool, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return User{}, false, err
	}
	defer tx.Rollback()
	// Identity's unique identifier constraints make retries reuse the account.
	result, err := tx.ExecContext(ctx, `INSERT INTO users(id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at)
	 VALUES($1,$2,$3,NULLIF($4,''),false,NULLIF($5,''),false,false,false,$6) ON CONFLICT DO NOTHING`, user.ID, user.Subject, user.Name, user.Email, user.Phone, user.CreatedAt)
	if err != nil {
		return User{}, false, err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return User{}, false, err
	}
	user, err = scanUser(tx.QueryRowContext(ctx, `SELECT id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at FROM users
	 WHERE ($1<>'' AND email=$1) OR ($2<>'' AND phone=$2) FOR UPDATE`, user.Email, user.Phone))
	if err != nil {
		return User{}, false, err
	}
	if user.Disabled {
		return User{}, false, errDirectoryAccountDisabled
	}
	after := map[string]any{"subject": user.Subject, "created": count == 1, "workload_client_id": clientID, "actor_issuer": request.ActorIssuer, "actor_sub": request.ActorSub, "organization_id": request.OrganizationID, "request_id": request.RequestID}
	now := time.Now()
	_, err = tx.ExecContext(ctx, `INSERT INTO admin_audit_logs(id,action,resource_type,resource_id,ip_address,user_agent,before,after,created_at)
	 VALUES($1,'user.provision','user',$2,$3,$4,'{}'::jsonb,$5,$6)`, "aud_"+randomToken(20), user.ID, sanitizeLogField(ip, 128), agent, mustJSON(after), now)
	if err != nil {
		return User{}, false, err
	}
	if count == 1 {
		if err := s.insertUserLifecycleOutboxTx(ctx, tx, userEventCreated, user, now); err != nil {
			return User{}, false, err
		}
	}
	if err := tx.Commit(); err != nil {
		return User{}, false, err
	}
	if count == 1 {
		s.notifyUserLifecycleOutbox()
	}
	return user, count == 1, nil
}
