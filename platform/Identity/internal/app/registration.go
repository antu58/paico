package app

import (
	"database/sql"
	"errors"
	"math"
	"net/http"
	"time"
)

const (
	registrationOpen       = "open"
	registrationInviteOnly = "invite_only"
	registrationAdminOnly  = "admin_only"
)

type registrationPolicy struct {
	Mode      string     `json:"registration_mode"`
	Quota     int        `json:"user_invite_quota"`
	UpdatedAt *time.Time `json:"updated_at"`
	UpdatedBy string     `json:"updated_by,omitempty"`
}

func (p registrationPolicy) userInvitesEnabled() bool {
	return p.Mode == registrationInviteOnly && p.Quota > 0
}

func (p registrationPolicy) auditFields() map[string]any {
	return map[string]any{"registration_mode": p.Mode, "user_invite_quota": p.Quota}
}

func (a *App) registrationPolicy(db interface{ QueryRow(string, ...any) *sql.Row }) (registrationPolicy, error) {
	var p registrationPolicy
	err := db.QueryRow(`SELECT registration_mode, user_invite_quota, updated_at, COALESCE(updated_by,'') FROM registration_policy`).Scan(&p.Mode, &p.Quota, &p.UpdatedAt, &p.UpdatedBy)
	if errors.Is(err, sql.ErrNoRows) {
		p.Mode = registrationAdminOnly
		if a.config.AutoRegistrationEnabled {
			p.Mode = registrationOpen
		}
		return p, nil
	}
	return p, err
}

// The shared lock also covers the first policy change, when there is no row
// to lock yet. Registrations run concurrently but cannot race a policy write.
func (a *App) lockedRegistrationPolicy(tx *sql.Tx) (registrationPolicy, error) {
	if _, err := tx.Exec("LOCK TABLE registration_policy IN SHARE MODE"); err != nil {
		return registrationPolicy{}, err
	}
	return a.registrationPolicy(tx)
}

func (a *App) handleRegistrationPolicy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !a.requireAdmin(w, r) {
		return
	}
	p, err := a.registrationPolicy(a.store.db)
	if err != nil {
		registrationUnavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, p)
}

func (a *App) handleUpdateRegistrationPolicy(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	var input struct {
		Mode  string `json:"registration_mode"`
		Quota *int   `json:"user_invite_quota"`
	}
	if err := decodeJSONRequest(w, r, &input); err != nil || input.Quota == nil || *input.Quota < 0 || *input.Quota > math.MaxInt32 ||
		(input.Mode != registrationOpen && input.Mode != registrationInviteOnly && input.Mode != registrationAdminOnly) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_registration_policy"})
		return
	}
	tx := a.beginRegistrationChange(w, r, admin)
	if tx == nil {
		return
	}
	defer tx.Rollback()
	before, err := a.registrationPolicy(tx)
	if err != nil {
		registrationUnavailable(w)
		return
	}
	now := time.Now().UTC()
	after := registrationPolicy{Mode: input.Mode, Quota: *input.Quota, UpdatedBy: admin.ID, UpdatedAt: &now}
	_, err = tx.Exec(`INSERT INTO registration_policy (registration_mode,user_invite_quota,updated_at,updated_by)
		VALUES ($1,$2,$3,$4) ON CONFLICT (singleton) DO UPDATE SET
		registration_mode=EXCLUDED.registration_mode, user_invite_quota=EXCLUDED.user_invite_quota,
		updated_at=EXCLUDED.updated_at, updated_by=EXCLUDED.updated_by`, after.Mode, after.Quota, now, admin.ID)
	if err != nil || insertAdminAudit(tx, a.adminAuditEntry(r, admin, "registration_policy.update", "registration_policy", "global", before.auditFields(), after.auditFields())) != nil || tx.Commit() != nil {
		registrationUnavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, after)
}

func (a *App) beginRegistrationChange(w http.ResponseWriter, r *http.Request, actor User) *sql.Tx {
	tx, err := a.store.db.BeginTx(r.Context(), nil)
	if err == nil {
		if actor.IsAdmin {
			err = guardAdminChange(tx, actor.ID, User{}, false)
		} else {
			// Hold the grant and active account through invite creation/revocation.
			var role string
			err = tx.QueryRow(`SELECT role FROM user_app_roles JOIN users ON id=user_id WHERE id=$1 AND NOT disabled AND app='paico' AND role='sales' FOR SHARE`, actor.ID).Scan(&role)
			if errors.Is(err, sql.ErrNoRows) {
				err = errInactiveAdmin
			}
		}
		if err == nil {
			return tx
		}
		tx.Rollback()
	}
	if errors.Is(err, errInactiveAdmin) {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": "admin authorization required"})
	} else {
		registrationUnavailable(w)
	}
	return nil
}

func registrationUnavailable(w http.ResponseWriter) {
	writeOAuthError(w, http.StatusServiceUnavailable, "temporarily_unavailable", "registration service unavailable")
}
