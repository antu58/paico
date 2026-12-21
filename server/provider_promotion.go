package main

import (
	"bytes"
	"context"
	"database/sql"
	"log"
	"os"
	"time"
)

// Offline, explicit allowlist only. Never put credentials, database errors
// or account metadata in command output. The source stays intact for rollback.
func promoteProviders(args []string) bool {
	if len(args) < 3 || args[0] != "--check" && args[0] != "--commit" {
		log.Print("usage: promote-cloud-providers --check|--commit SOURCE_USER_ID ACCOUNT_ID...")
		return false
	}
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		return false
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	if !copyProviders(ctx, db, args[1], args[2:], "/run/paico-google-binding", args[0] == "--commit") {
		return false
	}
	log.Printf("provider promotion %s: verified %d selected accounts", args[0], len(args)-2)
	return true
}

func copyProviders(ctx context.Context, db *sql.DB, source string, accounts []string, marker string, commit bool) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	t, err := db.BeginTx(ctx, nil)
	must(err)
	defer t.Rollback()
	providerLock(ctx, t)
	ensureProviderPool(ctx, t)
	if !validID.MatchString(source) || source == providerPool || len(accounts) == 0 ||
		!exists(ctx, t, "SELECT FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", source) {
		return false
	}
	for _, key := range accounts {
		if !accountID(key) {
			return false
		}
		if key == googleID {
			// Read only the staged generation marker, never the OAuth files.
			b, err := os.ReadFile(marker)
			if err != nil || !validID.Match(b) {
				return false
			}
			changed(ctx, t, `UPDATE users SET cloud_preferences=jsonb_set(cloud_preferences,'{google_binding}',to_jsonb($2::text))
                WHERE id=$1 AND NOT cloud_preferences ?| array['google_binding','google_pending','google_disabled']
                AND EXISTS(SELECT FROM users WHERE id=$3 AND cloud_preferences->>'google_binding'=$2
                    AND NOT cloud_preferences ? 'google_pending')`, providerPool, string(b), source)
			continue
		}
		if _, found := loadAccount(ctx, t, providerPool, key, true); found {
			return false
		}
		r, found := loadAccount(ctx, t, source, key, true)
		if !found {
			return false
		}
		// Owner is authenticated data. A SQL UPDATE of user_id would
		// invalidate the original envelope.
		plain := r.open(t)
		defer clear(plain)
		r.Owner = providerPool
		r.save(ctx, t, plain)
		copied, found := loadAccount(ctx, t, providerPool, key, true)
		if !found {
			return false
		}
		verified := copied.open(t)
		defer clear(verified)
		if !bytes.Equal(plain, verified) {
			return false
		}
	}
	return !commit || t.Commit() == nil
}
