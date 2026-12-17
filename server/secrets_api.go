package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/secrets"
)

// Deliberately separate owner and model projections. Neither can be expanded
// by adding a new column to the encrypted storage record.
const secretMetadata = `SELECT s.id,s.name,s.handle,s.kind,s.env_var_name,s.file_name,s.description,
 s.enabled,s.version,s.created_at,s.updated_at,s.last_used_at,
 ARRAY(SELECT g.bot_id FROM user_secret_grants g JOIN bots b ON (b.user_id,b.id)=(g.user_id,g.bot_id)
       WHERE (g.user_id,g.secret_id)=(s.user_id,s.id) AND b.deleted_at IS NULL AND b.deleting_at IS NULL ORDER BY g.bot_id) AS authorized_bot_ids
 FROM user_secrets s WHERE s.user_id=$1`
const grantedSecrets = ` FROM user_secrets s JOIN user_secret_grants g ON (s.user_id,s.id)=(g.user_id,g.secret_id)
 JOIN bots b ON (b.user_id,b.id)=(g.user_id,g.bot_id)
 WHERE s.user_id=$1 AND g.bot_id=$2 AND s.enabled AND b.deleted_at IS NULL AND b.deleting_at IS NULL`

func openVault(t *sql.Tx) secrets.Store {
	store, err := secrets.Open(t)
	require(err == nil, 503, "secret store unavailable")
	return store
}
func (a *app) secretsHTTP(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	w.Header().Set("Cache-Control", "no-store")
	ctx, p := r.Context(), who(r)
	if r.Method == http.MethodGet {
		jsonOut(w, 200, many(ctx, a.db, secretMetadata+" ORDER BY s.created_at DESC,s.id", p.UserID))
		return
	}
	create := r.Method == http.MethodPost
	remove := r.Method == http.MethodDelete
	ref := secrets.Ref{UserID: p.UserID, ID: id()}
	if !create {
		ref.ID = safeID(r.PathValue("id"))
	}
	var i input
	var value []byte
	if !remove {
		i = readInputLimit(w, r, 256<<10)
		allowed := []string{"name", "description", "enabled", "authorized_bot_ids", "value"}
		if create {
			allowed = append(allowed, "handle", "kind", "env_var_name", "file_name")
		} else {
			allowed = append(allowed, "if_updated_at")
		}
		for k := range i {
			require(slices.Contains(allowed, k), 400, "unknown secret field")
		}
		if i["if_updated_at"] != nil {
			_, err := time.Parse(time.RFC3339Nano, i.raw("if_updated_at"))
			require(err == nil, 400, "invalid revision timestamp")
		}
		if create || i["value"] != nil {
			value = []byte(i.raw("value"))
			defer clear(value)
			clear(i["value"])
			require(protocol.ValidSecretValue(value), 400, "invalid secret value")
		}
	}
	var result json.RawMessage
	defer a.secretLocks.lock(p.UserID)()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		require(a.owner(ctx, t, p), 403, "owner required")
		var m secrets.Meta
		if create {
			m = secrets.Meta{Handle: i.raw("handle"), Kind: i.raw("kind"), EnvVarName: i.raw("env_var_name"), FileName: i.raw("file_name"), Enabled: true}
		} else {
			var current bool
			must(t.QueryRowContext(ctx, `SELECT name,description,enabled,handle,kind,env_var_name,file_name,
    ($3='' OR updated_at=NULLIF($3,'')::timestamptz) FROM user_secrets WHERE user_id=$1 AND id=$2 FOR UPDATE`, p.UserID, ref.ID, i.str("if_updated_at")).Scan(&m.Name, &m.Description, &m.Enabled, &m.Handle, &m.Kind, &m.EnvVarName, &m.FileName, &current))
			require(current, 409, "secret was edited elsewhere")
		}
		if remove {
			require(openVault(t).Delete(ctx, ref) == nil, 503, "secret store unavailable")
			return
		}
		scheduleString(i, "name", &m.Name)
		scheduleString(i, "description", &m.Description)
		m.Enabled = scheduleBool(i, "enabled", m.Enabled)
		if create {
			insertSecret(ctx, t, ref, value, m)
		} else {
			validateSecretMetadata(m, value)
			if value != nil {
				_, err := openVault(t).Rotate(ctx, ref, value)
				require(err == nil, 503, "secret store unavailable")
			}
			exec(ctx, t, "UPDATE user_secrets SET name=$3,description=$4,enabled=$5,updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2", p.UserID, ref.ID, m.Name, m.Description, m.Enabled)
		}
		if raw := i["authorized_bot_ids"]; raw != nil {
			var bots []string
			require(json.Unmarshal(raw, &bots) == nil && bots != nil && len(bots) <= 256, 400, "invalid Pai selection")
			exec(ctx, t, "DELETE FROM user_secret_grants WHERE user_id=$1 AND secret_id=$2", p.UserID, ref.ID)
			for _, bot := range bots {
				require(exists(ctx, t, "SELECT FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL", p.UserID, bot), 403, "Pai unavailable")
				exec(ctx, t, `INSERT INTO user_secret_grants(user_id,secret_id,bot_id) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, p.UserID, ref.ID, bot)
			}
		}
		result = one(ctx, t, secretMetadata+" AND s.id=$2", p.UserID, ref.ID)
	})
	switch {
	case remove:
		w.WriteHeader(204)
	case create:
		jsonOut(w, 201, result)
	default:
		jsonOut(w, 200, result)
	}
}

func validateSecretMetadata(m secrets.Meta, value []byte) {
	require(m.Name != "" && utf8.RuneCountInString(m.Name) <= 100 && utf8.RuneCountInString(m.Description) <= 500, 400, "invalid secret metadata")
	if value != nil {
		trimmed := strings.TrimSpace(string(value))
		for _, field := range []string{m.Name, m.Handle, m.Description, m.EnvVarName, m.FileName} {
			require(!strings.Contains(field, trimmed), 400, "value must not appear in metadata")
		}
	}
}

// Caller holds the account lock. Both entry points are strictly insert-only.
func insertSecret(ctx context.Context, t *sql.Tx, ref secrets.Ref, value []byte, m secrets.Meta) int64 {
	require(protocol.ValidSecretHandle(m.Handle), 400, "invalid secret handle")
	if m.Kind == "file" && m.EnvVarName == "" {
		m.EnvVarName = "PAICO_" + strings.NewReplacer("-", "_", ".", "_").Replace(strings.ToUpper(m.Handle)) + "_FILE"
	}
	require(protocol.ValidSecretTarget(m.Kind, m.EnvVarName, m.FileName), 400, "invalid secret target")
	require(!exists(ctx, t, "SELECT FROM user_secrets WHERE user_id=$1 AND handle=$2", ref.UserID, m.Handle), 409, "secret handle already exists")
	validateSecretMetadata(m, value)
	version, err := openVault(t).Put(ctx, ref, value, m)
	require(err == nil, 503, "secret store unavailable")
	return version
}

func (a *app) revealSecret(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	a.requireOwner(r)
	ctx, p := r.Context(), who(r)
	ref := secrets.Ref{UserID: p.UserID, ID: safeID(r.PathValue("id"))}
	var value []byte
	defer func() { clear(value) }()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, ref.UserID)
		require(a.owner(ctx, t, p), 403, "owner required")
		require(exists(ctx, t, "SELECT FROM user_secrets WHERE user_id=$1 AND id=$2 AND enabled FOR UPDATE", ref.UserID, ref.ID), 404, "secret unavailable")
		var err error
		value, _, err = openVault(t).Get(ctx, ref)
		require(err == nil, 503, "secret unavailable")
		exec(ctx, t, "UPDATE user_secrets SET last_used_at=clock_timestamp() WHERE user_id=$1 AND id=$2", ref.UserID, ref.ID)
	})
	jsonOut(w, 200, map[string]string{"value": string(value)})
}

func secretReferences(i input) []string {
	if i["secret_refs"] == nil {
		return nil
	}
	var refs []string
	require(json.Unmarshal(i["secret_refs"], &refs) == nil && refs != nil && len(refs) <= protocol.MaxSecretRefs, 400, "invalid secret references")
	for _, h := range refs {
		require(protocol.ValidSecretHandle(h), 400, "invalid secret handle")
	}
	return refs
}

func authorizedCredentials(ctx context.Context, t *sql.Tx, j protocol.Job, refs []string) []secrets.Ref {
	var keys []secrets.Ref
	used := map[string]bool{}
	for _, h := range refs {
		ref := secrets.Ref{UserID: j.UserID}
		var env string
		err := t.QueryRowContext(ctx, "SELECT s.id,upper(s.env_var_name)"+grantedSecrets+" AND s.handle=$3 FOR UPDATE OF s", j.UserID, j.BotID, h).Scan(&ref.ID, &env)
		require(err == nil, 403, "secret unavailable or not authorized for this Pai")
		require(!used[env], 400, "conflicting secret targets")
		used[env] = true
		keys = append(keys, ref)
	}
	return keys
}

func sealWorkerSecrets(ctx context.Context, t *sql.Tx, node *nodeConn, j protocol.Job, keys []secrets.Ref) *protocol.SecretBox {
	if len(keys) == 0 {
		return nil
	}
	require(time.Now().UnixNano() < node.expiresAt.Load(), 409, "device connection expired")
	require(len(node.secretPublicKey) == 32, 409, "update the device to use secrets")
	items := make([]protocol.Credential, len(keys))
	defer protocol.ClearCredentials(items)
	store := openVault(t)
	for k, ref := range keys {
		item := &items[k]
		must(t.QueryRowContext(ctx, `SELECT handle,kind,env_var_name,coalesce(nullif(file_name,''),env_var_name)
   FROM user_secrets WHERE user_id=$1 AND id=$2`, ref.UserID, ref.ID).Scan(&item.Handle, &item.Kind, &item.EnvVarName, &item.TargetName))
		var err error
		item.Value, _, err = store.Get(ctx, ref)
		require(err == nil && item.Valid(), 503, "secret unavailable")
	}
	box, err := protocol.SealCredentials(node.secretPublicKey, j, items)
	require(err == nil, 409, "device credential delivery unavailable")
	return box
}
