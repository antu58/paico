package main

import (
	"database/sql"
	"os"
	osExec "os/exec"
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
	promote := func(mode string) bool { return copyProviders(ctx, a.db, []string{mode, user, key, googleID}, marker) }
	must(os.WriteFile(marker, []byte(id()), 0600))
	if promote("--commit") {
		t.Fatal("accepted wrong staged home")
	}
	must(os.WriteFile(marker, []byte(generation), 0600))
	if !promote("--check") || exists(ctx, a.db, "SELECT FROM cloud_model_accounts WHERE user_id=$1", providerPool) {
		t.Fatal("dry run or failed transaction wrote accounts")
	}
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("a", 64))
	if promote("--commit") {
		t.Fatal("accepted wrong master key")
	}
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("b", 64))
	if !promote("--commit") || promote("--commit") {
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

func TestProviderLegacyGoogleThenCodex(t *testing.T) {
	const flag = "--allow-legacy-unbound-google"
	const codex = "oauth_openai-codex"
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("b", 64))
	ctx := t.Context()
	a := platformTestApp(t)
	googleUser, codexUser := a.initUser(ctx, "google-owner"), a.initUser(ctx, "codex-owner")
	tx(ctx, a.db, func(tx *sql.Tx) {
		r := accountRecord{CloudModel: secrets.CloudModel{Owner: codexUser, ID: codex, Provider: "openai-codex", Binding: id()}, Enabled: true}
		r.save(ctx, tx, []byte("synthetic-grant"))
	})

	// Use the real offline stager; only the generated marker goes to Core.
	root, err := filepath.EvalSymlinks(t.TempDir())
	must(err)
	must(os.Chmod(root, 0700))
	home := filepath.Join(root, googleUser, "agy")
	main := filepath.Join(home, ".gemini", "antigravity-cli", "antigravity-oauth-token-unified")
	must(os.MkdirAll(filepath.Dir(main), 0700))
	must(os.WriteFile(main, []byte("synthetic-login"), 0600))
	must(os.WriteFile(main+"-session", nil, 0600))
	marker := filepath.Join(root, providerPool, "agy", ".paico-binding")
	promote := func(args ...string) bool { return copyProviders(ctx, a.db, args, marker) }
	google := func(mode string) bool { return promote(mode, googleUser, googleID, flag) }
	for _, mode := range []string{"--check", "--stage"} {
		cmd := osExec.CommandContext(ctx, "node", "../runtime/bot-runtime/stage-google.mjs", mode, googleUser, flag)
		cmd.Env = []string{"SKIFF_USER_CLI_HOMES_DIR=" + root}
		if err := cmd.Run(); err != nil {
			t.Fatalf("staging %s: %v", mode, err)
		}
		if mode == "--check" && google("--commit") {
			t.Fatal("published without a staged marker")
		}
	}
	generation, err := os.ReadFile(marker)
	must(err)
	if !validID.Match(generation) || promote("--check", googleUser, googleID) || promote("--commit", googleUser, googleID) {
		t.Fatal("invalid marker or implicit legacy promotion")
	}
	if promote("--commit", codexUser, codex, flag) || promote("--commit", googleUser, googleID, flag, flag) {
		t.Fatal("misplaced or repeated legacy authorization")
	}
	for _, prefs := range []string{`{"google_pending":"active"}`, `{"google_binding":null}`, `{"google_binding":"` + id() + `"}`, `{"google_binding":"disconnected"}`, `{"google_disabled":true}`} {
		exec(ctx, a.db, "UPDATE users SET cloud_preferences=$2 WHERE id=$1", googleUser, prefs)
		if google("--check") || google("--commit") {
			t.Fatal("bypassed source state")
		}
	}
	exec(ctx, a.db, "UPDATE users SET cloud_preferences='{}',deleted_at=now() WHERE id=$1", googleUser)
	if google("--commit") {
		t.Fatal("accepted inactive source")
	}
	exec(ctx, a.db, "UPDATE users SET deleted_at=NULL WHERE id=$1", googleUser)
	must(os.WriteFile(marker, []byte(strings.Repeat("z", 32)), 0600))
	if google("--commit") {
		t.Fatal("accepted malformed marker")
	}
	must(os.WriteFile(marker, generation, 0600))
	if !google("--check") || exists(ctx, a.db, "SELECT FROM users WHERE id=$1 AND cloud_preferences ? 'google_binding'", providerPool) {
		t.Fatal("check failed or persisted a binding")
	}
	if !google("--commit") {
		t.Fatal("failed to publish Google")
	}
	must(os.WriteFile(marker, []byte(id()), 0600))
	if google("--check") || google("--commit") || readCLI(ctx, a.db, providerPool).GoogleBinding != string(generation) {
		t.Fatal("accepted replacement Google binding")
	}
	if _, err := os.Lstat(filepath.Join(home, ".paico-binding")); !os.IsNotExist(err) || exists(ctx, a.db, "SELECT FROM users WHERE id=$1 AND cloud_preferences <> '{}'", googleUser) {
		t.Fatal("modified the Google source")
	}

	// A second source needs neither a Google mount nor a new pool.
	must(os.Remove(marker))
	if !promote("--check", codexUser, codex) || !promote("--commit", codexUser, codex) || promote("--commit", codexUser, codex) {
		t.Fatal("failed to promote Codex exactly once")
	}
	if readCLI(ctx, a.db, providerPool).GoogleBinding != string(generation) {
		t.Fatal("Codex overwrote Google")
	}
	tx(ctx, a.db, func(tx *sql.Tx) {
		for _, owner := range []string{codexUser, providerPool} {
			r, found := loadAccount(ctx, tx, owner, codex, true)
			if !found || string(r.open(tx)) != "synthetic-grant" {
				t.Fatal("Codex source or promoted credential unreadable")
			}
		}
	})
}
