package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/url"
	"os"
	"time"
)

const userAvatarDirectoryClient = "skiff-user-avatar-directory"

// Identity owns account deletion (self-service, administrator and delegated
// directory deletion). Core has no account-deletion callback. Use the
// existing restricted read-only directory API for owners with retained
// avatars; never read Identity's database or grant account management scopes.
func (a *app) identityUserDeleted(ctx context.Context, subject string) (bool, error) {
	token, err := a.userAvatarDirectoryIdentity.workloadToken(ctx, userAvatarDirectoryClient,
		a.issuer+"/api/directory", "identity.directory.read", os.Getenv("USER_AVATAR_DIRECTORY_CLIENT_SECRET"))
	if err != nil {
		return false, err
	}
	query := url.Values{"sub": {subject}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env("IDENTITY_INTERNAL_URL", os.Getenv("FILE_IDENTITY_URL"))+"/api/directory/users?"+query.Encode(), nil)
	if err != nil {
		return false, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := fileHTTP.Do(req)
	if err != nil {
		return false, err
	}
	defer resp.Body.Close()
	// An exact machine-readable absence is required. A proxy 404, missing
	// endpoint, invalid credentials, disabled account or outage is NOT proof.
	var result struct {
		Issuer  string `json:"issuer"`
		Subject string `json:"sub"`
		Error   string `json:"error"`
	}
	if err = json.NewDecoder(io.LimitReader(resp.Body, 65536)).Decode(&result); err != nil {
		return false, fmt.Errorf("invalid Identity directory response")
	}
	switch {
	case resp.StatusCode == http.StatusNotFound && result.Error == "user_not_found":
		return true, nil
	case resp.StatusCode == http.StatusOK && result.Issuer == a.issuer && result.Subject == subject:
		return false, nil
	default:
		return false, fmt.Errorf("Identity directory unavailable")
	}
}

// Scan only current avatar owners, in bounded keyset batches. Deleting
// avatars does not delete Core's other account data or revoke sessions.
func (a *app) reconcileDeletedUserAvatars(ctx context.Context, after string) (string, error) {
	rows, err := a.db.QueryContext(ctx, `SELECT u.id,u.subject FROM user_profiles p JOIN users u ON u.id=p.user_id
		WHERE p.avatar_file_id IS NOT NULL AND u.id>$1 ORDER BY u.id LIMIT 64`, after)
	if err != nil {
		return after, err
	}
	var owners [][2]string
	for rows.Next() {
		var owner [2]string
		if err = rows.Scan(&owner[0], &owner[1]); err != nil {
			rows.Close()
			return after, err
		}
		owners = append(owners, owner)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return after, err
	}
	for _, owner := range owners {
		if err = ctx.Err(); err != nil {
			return after, err
		}
		deleted, err := a.identityUserDeleted(ctx, owner[1])
		if err != nil {
			return after, err
		}
		if deleted {
			if err = a.clearDeletedUserAvatar(ctx, owner[0], owner[1]); err != nil {
				return after, err
			}
		}
		after = owner[0]
	}
	if len(owners) < 64 {
		return "", nil
	}
	return after, nil
}

func (a *app) clearDeletedUserAvatar(ctx context.Context, user, subject string) error {
	t, err := a.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer t.Rollback()
	var acquired bool
	if err = t.QueryRowContext(ctx, "SELECT pg_try_advisory_xact_lock(hashtextextended($1,1))", user).Scan(&acquired); err != nil {
		return err
	}
	if !acquired {
		return nil
	} // A subsequent scan retries after the active write.
	var file, hash string
	err = t.QueryRowContext(ctx, `SELECT p.avatar_file_id,p.avatar_sha256 FROM user_profiles p JOIN users u ON u.id=p.user_id
		WHERE p.user_id=$1 AND u.subject=$2 AND p.avatar_file_id IS NOT NULL FOR UPDATE OF p`, user, subject).Scan(&file, &hash)
	if err == sql.ErrNoRows {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err = t.ExecContext(ctx, `UPDATE user_profiles SET avatar_file_id=NULL,avatar_sha256=NULL,avatar_mime=NULL,
		avatar_updated_at=NULL,avatar_batch_id=NULL,avatar_upload_id=NULL,updated_at=clock_timestamp() WHERE user_id=$1`, user); err != nil {
		return err
	}
	if err = t.Commit(); err != nil {
		return err
	}
	a.userAvatarCache.remove(user + ":" + hash)
	// The durable profile trigger has already queued exact remote cleanup.
	return nil
}

func (a *app) runDeletedUserAvatarReconciliation(ctx context.Context) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	after := ""
	for {
		work, cancel := context.WithTimeout(ctx, 50*time.Second)
		var err error
		after, err = a.reconcileDeletedUserAvatars(work, after)
		cancel()
		if err != nil && ctx.Err() == nil {
			log.Print("user avatar identity reconciliation deferred")
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
