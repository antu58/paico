package main

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/paico/server/secrets"
)

func TestProviderOfflinePromotion(t *testing.T) {
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("b", 64))
	ctx := t.Context()
	a := platformTestApp(t)
	user := a.initUser(ctx, "platform-owner")
	generation := id()
	exec(ctx, a.db, `UPDATE users SET cloud_preferences=jsonb_build_object('google_binding',$2::text) WHERE id=$1`, user, generation)
	key := "oauth_anthropic"
	tx(ctx, a.db, func(t *sql.Tx) {
		for _, provider := range []string{"anthropic", "openai-codex"} {
			r := accountRecord{CloudModel: secrets.CloudModel{Owner: user, ID: "oauth_" + provider, Provider: provider, Binding: id()}, Enabled: true}
			r.save(ctx, t, []byte("synthetic-grant"))
		}
	})
	marker := filepath.Join(t.TempDir(), ".paico-binding")
	promote := func(commit bool) bool { return copyProviders(ctx, a.db, user, []string{key, googleID}, marker, commit) }
	must(os.WriteFile(marker, []byte(id()), 0600))
	if promote(true) {
		t.Fatal("accepted wrong staged home")
	}
	must(os.WriteFile(marker, []byte(generation), 0600))
	if !promote(false) || exists(ctx, a.db, "SELECT FROM cloud_model_accounts WHERE user_id=$1", providerPool) {
		t.Fatal("dry run or failed transaction wrote accounts")
	}
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("a", 64))
	if promote(true) {
		t.Fatal("accepted wrong master key")
	}
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("b", 64))
	if !promote(true) || promote(true) {
		t.Fatal("promotion failed or allowed overwrite")
	}
	if readCLI(ctx, a.db, providerPool).GoogleBinding != generation || exists(ctx, a.db, "SELECT FROM cloud_model_accounts WHERE user_id=$1 AND id<>$2", providerPool, key) {
		t.Fatal("wrong promoted set")
	}
	tx(ctx, a.db, func(tx *sql.Tx) {
		for _, owner := range []string{user, providerPool} {
			r, found := loadAccount(ctx, tx, owner, key, true)
			if !found || string(r.open(tx)) != "synthetic-grant" {
				t.Fatal("source or target unreadable")
			}
		}
	})
}
