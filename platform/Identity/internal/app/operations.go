package app

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/lib/pq"
)

func appRoles(db interface{ QueryRow(string, ...any) *sql.Row }, id string) ([]string, error) {
	var roles pq.StringArray
	err := db.QueryRow(`SELECT ARRAY(SELECT role FROM user_app_roles WHERE user_id=$1 AND app='paico' ORDER BY role)`, id).Scan(&roles)
	return roles, err
}

// Roles are live UserInfo/account data, not grants in a JWT or ID token.
func (a *App) operationsRoles(user User, token AccessToken) ([]string, error) {
	if token.UserID != user.ID || token.CredentialType != "" || token.SessionFamilyID == "" || a.accountFrontendAccessAllowed(token, scopeAccountRead) != nil {
		return nil, nil
	}
	return appRoles(a.store.db, user.ID)
}

type appRoleSet struct {
	Roles []string `json:"roles"`
}

func (a *App) handleAppRoles(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	actor, token, ok := a.requireAdminUserBase(w, r)
	if !ok {
		return
	}
	if token.CredentialType != "" || token.SessionFamilyID == "" {
		w.WriteHeader(403)
		return
	}
	if !a.requireRecentAuthentication(w, actor, token) {
		return
	}
	var next appRoleSet
	write := r.Method == http.MethodPut
	if write {
		if decodeJSONRequest(w, r, &next) != nil || next.Roles == nil || len(next.Roles) > 3 {
			w.WriteHeader(400)
			return
		}
		slices.Sort(next.Roles)
		for i, role := range next.Roles {
			if (role != "release" && role != "model" && role != "sales") || i > 0 && role == next.Roles[i-1] {
				w.WriteHeader(400)
				return
			}
		}
	}
	id := r.PathValue("user_id")
	tx, err := a.store.db.BeginTx(r.Context(), nil)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	defer tx.Rollback()
	if err = guardAdminChange(tx, actor.ID, User{}, false); err != nil {
		if errors.Is(err, errInactiveAdmin) {
			w.WriteHeader(403)
		} else {
			w.WriteHeader(503)
		}
		return
	}
	var disabled bool
	if err = tx.QueryRow("SELECT disabled FROM users WHERE id=$1 FOR UPDATE", id).Scan(&disabled); errors.Is(err, sql.ErrNoRows) {
		w.WriteHeader(404)
		return
	}
	if err != nil {
		w.WriteHeader(503)
		return
	}
	if disabled && len(next.Roles) > 0 {
		w.WriteHeader(409)
		return
	}
	roles, err := appRoles(tx, id)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	before := appRoleSet{roles}
	action := "roles.read"
	if write {
		action = "roles.replace"
		if _, err = tx.Exec("DELETE FROM user_app_roles WHERE user_id=$1 AND app='paico'", id); err == nil {
			_, err = tx.Exec("INSERT INTO user_app_roles SELECT $1,'paico',unnest($2::text[])", id, pq.Array(next.Roles))
		}
	} else {
		next = before
	}
	if err != nil || insertAdminAudit(tx, a.adminAuditEntry(r, actor, action, "app_roles", id, before, next)) != nil || tx.Commit() != nil {
		w.WriteHeader(503)
		return
	}
	writeJSON(w, 200, next)
}

func (a *App) handleSubscribers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if _, ok := a.requireSalesOrAdmin(w, r); !ok {
		return
	}
	limit, offset, ok := parseAdminUsersPage(w, r)
	if !ok {
		return
	}
	users, total, err := a.store.Users(r.Context(), limit, offset)
	if err != nil {
		w.WriteHeader(503)
		return
	}
	items := make([]map[string]string, 0, len(users))
	for _, u := range users {
		name := strings.TrimSpace(u.Name)
		if strings.EqualFold(name, u.Email) || name == u.Phone {
			name = ""
		}
		contact := u.Email
		if contact == "" {
			contact = u.Phone
		}
		items = append(items, map[string]string{"sub": u.Subject, "name": name, "identifier": maskIdentifier(contact)})
	}
	writeJSON(w, 200, map[string]any{"users": items, "total": total})
}
