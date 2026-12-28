package app

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"
)

const inviteTicketTTL = 10 * time.Minute

var (
	errInvalidInviteCode   = errors.New("invalid invite code")
	errInvalidInviteTicket = errors.New("invalid invitation ticket")
	errRegistrationChanged = errors.New("registration policy changed")
	errLoginUserDisabled   = errors.New("user not found or disabled")
)

// Only server-verified facts and the original authorization are carried over.
// No OTP, raw upstream token, client secret, or caller-supplied callback.
type verifiedLogin struct {
	verifiedIdentity
	Request  authorizeRequest
	AuthTime time.Time
	Native   bool
}

type inviteActivationRequest struct {
	Ticket string `json:"pending_invite_ticket"`
	Code   string `json:"invite_code"`
}

func (a *App) handleInviteActivation(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.allowRateLimitFor(w, "invite:ip:"+rateLimitPart(a.requestIP(r)), 30, time.Minute) {
		return
	}
	var input inviteActivationRequest
	if !isJSONContentType(r.Header.Get("Content-Type")) || decodeJSONRequest(w, r, &input) != nil || input.Ticket == "" || len(input.Ticket) > 128 {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "pending_invite_ticket and invite_code are required")
		return
	}
	if !a.allowRateLimitFor(w, "invite:ticket:"+tokenHash(input.Ticket), 5, time.Minute) {
		return
	}
	a.completeVerifiedLogin(w, r, verifiedLogin{}, true, &input)
}

func (a *App) completeVerifiedLogin(w http.ResponseWriter, r *http.Request, login verifiedLogin, jsonResponse bool, activation *inviteActivationRequest) {
	w.Header().Set("Cache-Control", "no-store")
	user, ticket, err := a.resolveLogin(r, &login, activation)
	if err != nil {
		switch {
		case errors.Is(err, errInvalidInviteTicket):
			writeOAuthError(w, http.StatusBadRequest, "invalid_invite_ticket", "invitation ticket expired or invalid; restart login")
		case errors.Is(err, errInvalidInviteCode):
			writeOAuthError(w, http.StatusBadRequest, "invalid_invite_code", "invitation code invalid or unavailable")
		case errors.Is(err, errRegistrationChanged):
			writeOAuthError(w, http.StatusConflict, "registration_mode_changed", "registration policy changed; restart login")
		default:
			a.loginFailure(w, r, login, user, jsonResponse, err)
		}
		return
	}
	if ticket != "" {
		if jsonResponse {
			writeJSON(w, http.StatusAccepted, map[string]any{"status": "invite_required", "pending_invite_ticket": ticket, "expires_in": int(inviteTicketTTL.Seconds())})
		} else if !a.redirectToLoginFrontend(w, r, "invite", url.Values{
			"pending_invite_ticket": {ticket}, "invite": {login.Request.Invite},
			"restart_url": {a.authorizeURL(login.Request)},
		}) {
			redirectOAuthError(w, r, login.Request, "temporarily_unavailable", "login frontend is not configured")
		}
		return
	}
	a.issueLogin(w, r, login, user, jsonResponse, false)
}

func (a *App) resolveLogin(r *http.Request, login *verifiedLogin, activation *inviteActivationRequest) (User, string, error) {
	tx, err := a.store.db.BeginTx(r.Context(), nil)
	if err != nil {
		return User{}, "", err
	}
	defer tx.Rollback()
	policy, err := a.lockedRegistrationPolicy(tx)
	if err != nil {
		return User{}, "", err
	}
	if activation != nil {
		// DELETE locks the ticket. Any later error rolls back the delete as well
		// as the account, mapping, quota, history, audit and outbox writes.
		var data []byte
		err := tx.QueryRow(`DELETE FROM pending_invite_tickets WHERE ticket_hash=$1 AND expires_at>clock_timestamp()
			RETURNING login_context`, tokenHash(activation.Ticket)).Scan(&data)
		if errors.Is(err, sql.ErrNoRows) {
			return User{}, "", errInvalidInviteTicket
		}
		if err != nil {
			return User{}, "", err
		}
		if err := json.Unmarshal(data, login); err != nil {
			return User{}, "", err
		}
		if policy.Mode != registrationInviteOnly {
			return User{}, "", errRegistrationChanged
		}
		if err := a.checkInviteAuthorization(tx, *login); err != nil {
			return User{}, "", err
		}
	}
	now := time.Now()
	user, created, err := login.resolve(tx, now, policy.Mode == registrationOpen || activation != nil)
	if errors.Is(err, ErrUserNotRegistered) && policy.Mode == registrationInviteOnly && activation == nil {
		ticket := randomToken(32)
		saved := *login
		saved.Request.Invite = ""
		_, err = tx.Exec(`INSERT INTO pending_invite_tickets(ticket_hash,login_context,expires_at) VALUES($1,$2,$3)`,
			tokenHash(ticket), mustJSON(saved), now.Add(inviteTicketTTL))
		if err != nil {
			return User{}, "", err
		}
		return User{}, ticket, tx.Commit()
	}
	if err != nil {
		return User{}, "", err
	}
	if user.Disabled {
		return user, "", errLoginUserDisabled
	}
	if err := validateOIDCClaimsForUser(user, login.Request.Claims); err != nil {
		if created {
			user = User{}
		}
		return user, "", err
	}
	if activation != nil && created {
		if err := a.consumeInviteCode(r, tx, user, policy.Quota, activation.Code); err != nil {
			return User{}, "", err
		}
	}
	return user, "", a.store.commitVerifiedUser(tx, user, created)
}

func (a *App) checkInviteAuthorization(tx *sql.Tx, login verifiedLogin) error {
	req := login.Request
	client, err := a.store.scanClient(tx.QueryRow("SELECT "+clientSelectColumns+" FROM clients WHERE id=$1 FOR SHARE", req.ClientID))
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if err != nil || client.Disabled || !slices.Contains(client.RedirectURIs, req.RedirectURI) || (req.Audience != client.ID && !slices.Contains(client.AllowedResources, req.Audience)) {
		return errInvalidInviteTicket
	}
	for _, scope := range req.Scope {
		if !slices.Contains(client.AllowedScopes, scope) {
			return errInvalidInviteTicket
		}
	}
	provider := a.selfIdentityProvider()
	if req.IdentityProvider != "self" {
		if a.config.ExternalProvidersDisabled {
			return errInvalidInviteTicket
		}
		provider.ID = req.IdentityProvider
		err = tx.QueryRow("SELECT type,issuer FROM identity_providers WHERE id=$1 AND enabled FOR SHARE", provider.ID).Scan(&provider.Type, &provider.Issuer)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		if err != nil || strings.TrimRight(provider.Issuer, "/") != login.Issuer {
			return errInvalidInviteTicket
		}
	}
	if !clientAllowsProvider(client, provider) {
		return errInvalidInviteTicket
	}
	return nil
}

func (a *App) consumeInviteCode(r *http.Request, tx *sql.Tx, user User, quota int, code string) error {
	var id, creator string
	var used int
	err := tx.QueryRow(`UPDATE invite_codes SET used_count=used_count+1
		WHERE code=$1 AND revoked_at IS NULL AND (expires_at IS NULL OR expires_at>clock_timestamp())
		AND (creator_type='admin' OR creator_user_id IS NOT NULL)
		AND used_count < CASE WHEN creator_type='user' THEN $2::integer ELSE max_uses END
		RETURNING id, COALESCE(creator_user_id,''),used_count`, normalizeInviteCode(code), quota).Scan(&id, &creator, &used)
	if errors.Is(err, sql.ErrNoRows) {
		return errInvalidInviteCode
	}
	if err != nil {
		return err
	}
	_, err = tx.Exec(`INSERT INTO invite_code_uses(invite_code_id,creator_user_id,invited_user_id,used_at)
		VALUES ($1,NULLIF($2,''),$3,clock_timestamp())`, id, creator, user.ID)
	if err != nil {
		return err
	}
	// The creator link lives in the usage row and is cleared on account deletion.
	return insertAdminAudit(tx, a.adminAuditEntry(r, user, "invite_code.use", "invite_code", id, nil, map[string]any{"used_count": used}))
}
