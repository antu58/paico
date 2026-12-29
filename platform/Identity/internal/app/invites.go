package app

import (
	"crypto/rand"
	"database/sql"
	"errors"
	"math"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"
)

const inviteAlphabet = "ABCDEFGHJKMNPQRSTUVWXYZ23456789"

func newInviteCode() string {
	var code [10]byte
	bound := big.NewInt(int64(len(inviteAlphabet)))
	for i := range code {
		n, err := rand.Int(rand.Reader, bound)
		if err != nil {
			panic(err)
		}
		code[i] = inviteAlphabet[n.Int64()]
	}
	return string(code[:])
}

func normalizeInviteCode(value string) string {
	code := strings.ToUpper(strings.Join(strings.Fields(value), ""))
	if len(code) < 8 || len(code) > 10 || strings.Trim(code, inviteAlphabet) != "" {
		return ""
	}
	return code
}

type inviteCode struct {
	ID               string     `json:"id"`
	Code             string     `json:"code,omitempty"`
	Hint             string     `json:"code_hint"`
	CreatorType      string     `json:"creator_type"`
	CreatorUserID    string     `json:"creator_user_id"`
	MaxUses          int        `json:"max_uses"`
	EffectiveMaxUses int        `json:"effective_max_uses"`
	UsedCount        int        `json:"used_count"`
	RemainingUses    int        `json:"remaining_uses"`
	Active           bool       `json:"active"`
	Status           string     `json:"status"`
	CreatedAt        time.Time  `json:"created_at"`
	ExpiresAt        *time.Time `json:"expires_at,omitempty"`
	RevokedAt        *time.Time `json:"revoked_at,omitempty"`
	RevokedBy        string     `json:"revoked_by,omitempty"`
	Note             string     `json:"note"`
}

type createInviteRequest struct {
	MaxUses   int        `json:"max_uses"`
	ExpiresAt *time.Time `json:"expires_at"`
	Note      string     `json:"note"`
}

type inviteUse struct {
	InviteCodeID  string    `json:"invite_code_id"`
	CreatorUserID string    `json:"creator_user_id"`
	InvitedUserID string    `json:"invited_user_id"`
	UsedAt        time.Time `json:"used_at"`
}

type inviteUsePage struct {
	Uses   []inviteUse `json:"uses"`
	Limit  int         `json:"limit"`
	Offset int         `json:"offset"`
	Total  int         `json:"total"`
}

// Keep database filtering, page counts and the user's own view on the same
// effective limit. The stored max_uses of a personal code is its initial quota.
const inviteProjection = `WITH limits AS (
	SELECT *, CASE WHEN creator_type='user' THEN $1::integer ELSE max_uses END AS effective_max_uses
	FROM invite_codes
), invites AS (
	SELECT *, CASE
		WHEN revoked_at IS NOT NULL THEN 'revoked'
		WHEN expires_at <= CURRENT_TIMESTAMP THEN 'expired'
		WHEN NOT $2::boolean OR effective_max_uses=0 OR (creator_type='user' AND creator_user_id IS NULL) THEN 'disabled'
		WHEN used_count >= effective_max_uses THEN 'exhausted'
		ELSE 'active' END AS status
	FROM limits
) `

const inviteSelect = `SELECT id,code,creator_type,COALESCE(creator_user_id,''),max_uses,effective_max_uses,used_count,
	created_at,expires_at,revoked_at,COALESCE(revoked_by,''),note,status FROM invites `

func scanInvite(row scanner, viewer string) (*inviteCode, error) {
	var c inviteCode
	if err := row.Scan(&c.ID, &c.Code, &c.CreatorType, &c.CreatorUserID, &c.MaxUses, &c.EffectiveMaxUses, &c.UsedCount, &c.CreatedAt, &c.ExpiresAt, &c.RevokedAt, &c.RevokedBy, &c.Note, &c.Status); err != nil {
		return nil, err
	}
	c.Active = c.Status == "active"
	if c.Active {
		c.RemainingUses = c.EffectiveMaxUses - c.UsedCount
	}
	c.Hint = "••••" + c.Code[len(c.Code)-4:]
	if c.CreatorUserID != viewer || c.RevokedAt != nil || (c.CreatorType == "user" && !c.Active) {
		c.Code = ""
	}
	return &c, nil
}

func (a *App) issueInvite(r *http.Request, tx *sql.Tx, actor User, kind string, input createInviteRequest) (string, error) {
	for range 4 {
		if kind == "user" {
			var id string
			err := tx.QueryRow(`SELECT id FROM invite_codes WHERE creator_type='user' AND creator_user_id=$1`, actor.ID).Scan(&id)
			if !errors.Is(err, sql.ErrNoRows) {
				return id, err
			}
		}
		id := "inv_" + randomToken(16)
		res, err := tx.Exec(`INSERT INTO invite_codes(id,code,creator_type,creator_user_id,max_uses,created_at,expires_at,note)
			VALUES($1,$2,$3,$4,$5,now(),$6,$7) ON CONFLICT DO NOTHING`, id, newInviteCode(), kind, actor.ID, input.MaxUses, input.ExpiresAt, input.Note)
		if err != nil {
			return "", err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return "", err
		}
		if n == 0 {
			continue
		}
		audit := a.adminAuditEntry(r, actor, "invite_code.create", "invite_code", id, nil, map[string]any{
			"creator_type": kind, "max_uses": input.MaxUses, "expires_at": input.ExpiresAt,
		})
		return id, insertAdminAudit(tx, audit)
	}
	return "", errors.New("could not allocate an invitation")
}

func (a *App) handleCreateInviteCode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	admin, ok := a.requireSalesOrAdmin(w, r)
	if !ok {
		return
	}
	var input createInviteRequest
	if err := decodeJSONRequest(w, r, &input); err != nil || input.MaxUses < 1 || input.MaxUses > math.MaxInt32 ||
		(input.ExpiresAt != nil && !input.ExpiresAt.After(time.Now())) || utf8.RuneCountInString(input.Note) > 500 {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_invite_settings"})
		return
	}
	input.Note = strings.TrimSpace(input.Note)
	tx := a.beginRegistrationChange(w, r, admin)
	if tx == nil {
		return
	}
	defer tx.Rollback()
	p, err := a.registrationPolicy(tx)
	if err != nil {
		registrationUnavailable(w)
		return
	}
	id, err := a.issueInvite(r, tx, admin, "admin", input)
	if err != nil {
		registrationUnavailable(w)
		return
	}
	invite, err := scanInvite(tx.QueryRow(inviteProjection+inviteSelect+"WHERE id=$3", p.Quota, p.Mode == registrationInviteOnly, id), admin.ID)
	if err != nil || tx.Commit() != nil {
		registrationUnavailable(w)
		return
	}
	writeJSON(w, http.StatusCreated, invite)
}

func (a *App) handleRevokeInviteCode(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	admin, ok := a.requireSalesOrAdmin(w, r)
	if !ok {
		return
	}
	tx := a.beginRegistrationChange(w, r, admin)
	if tx == nil {
		return
	}
	defer tx.Rollback()
	id := r.PathValue("code_id")
	var previous *time.Time
	err := tx.QueryRow("SELECT revoked_at FROM invite_codes WHERE id=$1 FOR UPDATE", id).Scan(&previous)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "invite_code_not_found"})
		return
	}
	if err != nil {
		registrationUnavailable(w)
		return
	}
	if previous == nil {
		now := time.Now()
		_, err = tx.Exec("UPDATE invite_codes SET revoked_at=$2,revoked_by=$3 WHERE id=$1", id, now, admin.ID)
		if err != nil || insertAdminAudit(tx, a.adminAuditEntry(r, admin, "invite_code.revoke", "invite_code", id, nil, map[string]any{"revoked_at": now})) != nil || tx.Commit() != nil {
			registrationUnavailable(w)
			return
		}
	}
	writeJSON(w, http.StatusOK, map[string]string{"status": "revoked", "id": id})
}

func (a *App) handleListInviteCodes(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	admin, ok := a.requireSalesOrAdmin(w, r)
	if !ok {
		return
	}
	limit, offset, ok := parseAdminUsersPage(w, r)
	if !ok {
		return
	}
	kind, status := r.URL.Query().Get("creator_type"), r.URL.Query().Get("status")
	if !slices.Contains([]string{"", "admin", "user"}, kind) || !slices.Contains([]string{"", "active", "expired", "revoked", "disabled", "exhausted"}, status) {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid_invite_filter"})
		return
	}
	tx, err := a.store.db.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		registrationUnavailable(w)
		return
	}
	defer tx.Rollback()
	p, err := a.registrationPolicy(tx)
	if err != nil {
		registrationUnavailable(w)
		return
	}
	const filter = "WHERE ($3='' OR creator_type=$3) AND ($4='' OR status=$4)"
	var total int
	if err := tx.QueryRow(inviteProjection+"SELECT count(*) FROM invites "+filter, p.Quota, p.Mode == registrationInviteOnly, kind, status).Scan(&total); err != nil {
		registrationUnavailable(w)
		return
	}
	rows, err := tx.Query(inviteProjection+inviteSelect+filter+" ORDER BY created_at DESC,id DESC LIMIT $5 OFFSET $6", p.Quota, p.Mode == registrationInviteOnly, kind, status, limit, offset)
	if err != nil {
		registrationUnavailable(w)
		return
	}
	defer rows.Close()
	codes := make([]*inviteCode, 0, limit)
	for rows.Next() {
		c, err := scanInvite(rows, admin.ID)
		if err != nil {
			registrationUnavailable(w)
			return
		}
		codes = append(codes, c)
	}
	if rows.Err() != nil {
		registrationUnavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"invite_codes": codes, "total": total, "limit": limit, "offset": offset})
}

func readInviteUses(tx *sql.Tx, id string, limit, offset int) (inviteUsePage, error) {
	page := inviteUsePage{Uses: []inviteUse{}, Limit: limit, Offset: offset}
	if id == "" {
		return page, nil
	}
	if err := tx.QueryRow("SELECT used_count FROM invite_codes WHERE id=$1", id).Scan(&page.Total); err != nil {
		return page, err
	}
	rows, err := tx.Query(`SELECT invite_code_id,COALESCE(creator_user_id,''),COALESCE(invited_user_id,''),used_at FROM invite_code_uses
		WHERE invite_code_id=$1 ORDER BY used_at DESC,id DESC LIMIT $2 OFFSET $3`, id, limit, offset)
	if err != nil {
		return page, err
	}
	defer rows.Close()
	for rows.Next() {
		var u inviteUse
		if err := rows.Scan(&u.InviteCodeID, &u.CreatorUserID, &u.InvitedUserID, &u.UsedAt); err != nil {
			return page, err
		}
		page.Uses = append(page.Uses, u)
	}
	return page, rows.Err()
}

func (a *App) handleInviteCodeUses(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, ok := a.requireSalesOrAdmin(w, r); !ok {
		return
	}
	limit, offset, ok := parseAdminUsersPage(w, r)
	if !ok {
		return
	}
	tx, err := a.store.db.BeginTx(r.Context(), &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		registrationUnavailable(w)
		return
	}
	defer tx.Rollback()
	page, err := readInviteUses(tx, r.PathValue("code_id"), limit, offset)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "invite_code_not_found"})
		return
	}
	if err != nil {
		registrationUnavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, page)
}

func (a *App) handleMyInviteCode(w http.ResponseWriter, r *http.Request) {
	issue := r.Method == http.MethodPost
	scope := scopeAccountRead
	opts := &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true}
	if issue {
		scope = scopeAccountWrite
		opts = nil
	}
	user, _, ok := a.requireUserAccess(w, r, scope)
	if !ok {
		return
	}
	limit, offset, ok := parseAdminUsersPage(w, r)
	if !ok {
		return
	}
	tx, err := a.store.db.BeginTx(r.Context(), opts)
	if err != nil {
		registrationUnavailable(w)
		return
	}
	defer tx.Rollback()
	var p registrationPolicy
	if issue {
		p, err = a.lockedRegistrationPolicy(tx)
	} else {
		p, err = a.registrationPolicy(tx)
	}
	if err != nil {
		registrationUnavailable(w)
		return
	}
	if issue {
		if !p.userInvitesEnabled() {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "user_invites_disabled"})
			return
		}
		if _, err := a.issueInvite(r, tx, user, "user", createInviteRequest{MaxUses: p.Quota}); err != nil {
			registrationUnavailable(w)
			return
		}
	}
	invite, err := scanInvite(tx.QueryRow(inviteProjection+inviteSelect+"WHERE creator_type='user' AND creator_user_id=$3", p.Quota, p.Mode == registrationInviteOnly, user.ID), user.ID)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		registrationUnavailable(w)
		return
	}
	id, remaining := "", 0
	if invite != nil {
		id, remaining = invite.ID, invite.RemainingUses
		if issue && invite.RevokedAt != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "invite_code_revoked"})
			return
		}
	} else if p.userInvitesEnabled() {
		remaining = p.Quota
	}
	page, err := readInviteUses(tx, id, limit, offset)
	if err != nil || tx.Commit() != nil {
		registrationUnavailable(w)
		return
	}
	writeJSON(w, http.StatusOK, struct {
		Mode      string      `json:"registration_mode"`
		Enabled   bool        `json:"enabled"`
		Quota     int         `json:"user_invite_quota"`
		Used      int         `json:"used_count"`
		Remaining int         `json:"remaining_uses"`
		Code      *inviteCode `json:"invite_code"`
		inviteUsePage
	}{p.Mode, p.userInvitesEnabled(), p.Quota, page.Total, remaining, invite, page})
}
