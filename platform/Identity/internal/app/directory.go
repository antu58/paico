package app

import (
	"database/sql"
	"errors"
	"net/http"
	"slices"
	"time"
)

// Directory is a minimal, read-only workload API. It never grants account
// administration or exposes login identifiers, credentials, or session data.
type directoryUser struct {
	Issuer   string `json:"issuer"`
	Sub      string `json:"sub"`
	Name     string `json:"name"`
	Disabled bool   `json:"disabled"`
}

func directoryTokenAllowed(token AccessToken, issuer string) bool {
	return principalType(token) == "workload" && token.Audience == issuer+"/api/directory" && slices.Contains(token.Scope, "identity.directory.read")
}

func (a *App) handleDirectoryUsers(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	token, _, err := a.authenticatedAccessToken(bearerToken(r.Header.Get("Authorization")), time.Now())
	if err != nil {
		writeJSON(w, 401, map[string]string{"error": "invalid_token"})
		return
	}
	if !directoryTokenAllowed(token, a.config.Issuer) {
		writeJSON(w, 403, map[string]string{"error": "directory_access_denied"})
		return
	}
	if sub := r.URL.Query().Get("sub"); sub != "" {
		var user directoryUser
		user.Issuer = a.config.Issuer
		err := a.store.db.QueryRowContext(r.Context(), "SELECT subject,name,disabled FROM users WHERE subject=$1", sub).Scan(&user.Sub, &user.Name, &user.Disabled)
		if errors.Is(err, sql.ErrNoRows) {
			writeJSON(w, 404, map[string]string{"error": "user_not_found"})
			return
		}
		if err != nil {
			writeJSON(w, 503, map[string]string{"error": "directory_unavailable"})
			return
		}
		writeJSON(w, 200, user)
		return
	}
	limit, offset, ok := parseAdminUsersPage(w, r)
	if !ok {
		return
	}
	tx, total, err := a.store.userPageSnapshot(r.Context())
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": "directory_unavailable"})
		return
	}
	defer tx.Rollback()
	rows, err := tx.QueryContext(r.Context(), "SELECT subject,name,disabled FROM users ORDER BY subject LIMIT $1 OFFSET $2", limit, offset)
	if err != nil {
		writeJSON(w, 503, map[string]string{"error": "directory_unavailable"})
		return
	}
	defer rows.Close()
	users := []directoryUser{}
	for rows.Next() {
		u := directoryUser{Issuer: a.config.Issuer}
		if rows.Scan(&u.Sub, &u.Name, &u.Disabled) != nil {
			writeJSON(w, 503, map[string]string{"error": "directory_unavailable"})
			return
		}
		users = append(users, u)
	}
	if rows.Err() != nil {
		writeJSON(w, 503, map[string]string{"error": "directory_unavailable"})
		return
	}
	if err := tx.Commit(); err != nil {
		writeJSON(w, 503, map[string]string{"error": "directory_unavailable"})
		return
	}
	writeJSON(w, 200, map[string]any{"items": users, "limit": limit, "offset": offset, "total": total})
}
