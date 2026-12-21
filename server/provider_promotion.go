package main

import (
	"bytes"
	"context"
	"database/sql"
	"log"
	"os"
	"slices"
	"time"
)

// Offline, explicit allowlist only. Never put credentials, database errors
// or account metadata in command output. The source stays intact for rollback.
func promoteProviders(args []string) bool {
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		return false
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	return copyProviders(ctx, db, args, "/run/paico-google-binding")
}

func copyProviders(ctx context.Context, db *sql.DB, args []string, marker string) (ok bool) {
	const legacyFlag = "--allow-legacy-unbound-google"
	legacy := slices.Index(args, legacyFlag)
	if legacy >= 0 {
		args = slices.Concat(args[:legacy], args[legacy+1:])
	}
	if len(args) < 3 || args[0] != "--check" && args[0] != "--commit" || legacy >= 0 && !slices.Contains(args[2:], googleID) {
		log.Print("usage: promote-cloud-providers --check|--commit SOURCE_USER_ID ACCOUNT_ID... [" + legacyFlag + "]")
		return false
	}
	source, accounts := args[1], args[2:]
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
	if !validID.MatchString(source) || source == providerPool ||
		!exists(ctx, t, "SELECT FROM users WHERE id=$1 AND deleted_at IS NULL FOR UPDATE", source) {
		return false
	}
	for _, key := range accounts {
		if !accountID(key) {
			return false
		}
		if key == googleID {
			// Read only the staged generation marker, never the OAuth files.
			info, err := os.Lstat(marker)
			if err != nil || !info.Mode().IsRegular() || info.Size() != 32 {
				return false
			}
			b, err := os.ReadFile(marker)
			if err != nil || !validID.Match(b) {
				return false
			}
			changed(ctx, t, `UPDATE users SET cloud_preferences=jsonb_set(cloud_preferences,'{google_binding}',to_jsonb($2::text))
                WHERE id=$1 AND NOT cloud_preferences ?| array['google_binding','google_pending','google_disabled']
                AND EXISTS(SELECT FROM users WHERE id=$3 AND jsonb_typeof(cloud_preferences)='object'
                    AND NOT cloud_preferences ? 'google_pending'
                    AND (cloud_preferences->'google_binding'=to_jsonb($2::text)
                        OR ($4 AND NOT cloud_preferences ?| array['google_binding','google_disabled'])))`, providerPool, string(b), source, legacy >= 0)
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
	if args[0] == "--commit" {
		must(t.Commit())
	}
	log.Printf("provider promotion %s: verified %d selected accounts", args[0], len(accounts))
	return true
}
