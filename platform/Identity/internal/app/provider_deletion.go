package app

import (
	"database/sql"
	"errors"
	"net/http"
	"strings"
)

var (
	ErrProviderEnabled = errors.New("identity provider must be disabled before deletion")
	ErrProviderClients = errors.New("identity provider is referenced by clients; remove their login configuration first")
	ErrProviderUsers   = errors.New("identity provider has linked external identities; keep it disabled instead")
)

func (a *App) handleDeleteIdentityProvider(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok || !a.requireIdentityProviderManagement(w) {
		return
	}
	deleted, err := a.store.DeleteIdentityProvider(r.PathValue("provider_id"))
	if err != nil {
		switch {
		case errors.Is(err, ErrNotFound):
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "identity provider not found"})
		case errors.Is(err, ErrProviderEnabled), errors.Is(err, ErrProviderClients), errors.Is(err, ErrProviderUsers):
			writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		default:
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete identity provider"})
		}
		return
	}
	a.recordAdminAudit(r, admin, "identity_provider.delete", "identity_provider", deleted.ID, a.identityProviderToResponse(deleted, false), nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted", "provider_id": deleted.ID})
}

func (s *Store) DeleteIdentityProvider(id string) (IdentityProvider, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return IdentityProvider{}, err
	}
	defer tx.Rollback()
	// These references are JSON login settings and issuer/sub bindings rather
	// than foreign keys. Keep the reference check and deletion in one snapshot
	// while existing writers finish and new writes wait.
	if _, err := tx.Exec(`LOCK TABLE clients, external_identities IN SHARE ROW EXCLUSIVE MODE`); err != nil {
		return IdentityProvider{}, err
	}
	provider, err := s.scanIdentityProvider(tx.QueryRow(`SELECT id, type, name, issuer, authorization_endpoint, token_endpoint,
		jwks_uri, userinfo_endpoint, upstream_client_id, upstream_client_secret, scopes, config, secret_config, enabled, created_at, updated_at
		FROM identity_providers WHERE id=$1 FOR UPDATE`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return IdentityProvider{}, ErrNotFound
	}
	if err != nil {
		return IdentityProvider{}, err
	}
	if provider.Enabled {
		return IdentityProvider{}, ErrProviderEnabled
	}
	var inUse bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM clients WHERE allowed_login_ways ? $1 OR default_identity_provider=$1)`, id).Scan(&inUse); err != nil {
		return IdentityProvider{}, err
	}
	if inUse {
		return IdentityProvider{}, ErrProviderClients
	}
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM external_identities WHERE issuer=$1)`, strings.TrimRight(provider.Issuer, "/")).Scan(&inUse); err != nil {
		return IdentityProvider{}, err
	}
	if inUse {
		return IdentityProvider{}, ErrProviderUsers
	}
	if _, err := tx.Exec(`DELETE FROM identity_providers WHERE id=$1`, id); err != nil {
		return IdentityProvider{}, err
	}
	return provider, tx.Commit()
}
