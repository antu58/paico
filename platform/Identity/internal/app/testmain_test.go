package app

import (
	"database/sql"
	"fmt"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	baseDatabaseURL := strings.TrimSpace(os.Getenv("IDENTITY_TEST_DATABASE_URL"))
	if baseDatabaseURL == "" {
		os.Exit(m.Run())
	}

	db, err := sql.Open("postgres", baseDatabaseURL)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open integration test database: %v\n", err)
		os.Exit(1)
	}
	if err := db.Ping(); err != nil {
		_ = db.Close()
		fmt.Fprintf(os.Stderr, "connect integration test database: %v\n", err)
		os.Exit(1)
	}

	schema := fmt.Sprintf("identity_test_%d_%s", os.Getpid(), randomDigits(8))
	if _, err := db.Exec(`CREATE SCHEMA "` + schema + `"`); err != nil {
		_ = db.Close()
		fmt.Fprintf(os.Stderr, "create integration test schema: %v\n", err)
		os.Exit(1)
	}

	scopedDatabaseURL, err := databaseURLWithSearchPath(baseDatabaseURL, schema)
	if err != nil {
		_, _ = db.Exec(`DROP SCHEMA "` + schema + `" CASCADE`)
		_ = db.Close()
		fmt.Fprintf(os.Stderr, "scope integration test database URL: %v\n", err)
		os.Exit(1)
	}
	previousDatabaseURL, hadPreviousDatabaseURL := os.LookupEnv("IDENTITY_TEST_DATABASE_URL")
	if err := os.Setenv("IDENTITY_TEST_DATABASE_URL", scopedDatabaseURL); err != nil {
		_, _ = db.Exec(`DROP SCHEMA "` + schema + `" CASCADE`)
		_ = db.Close()
		fmt.Fprintf(os.Stderr, "configure integration test database URL: %v\n", err)
		os.Exit(1)
	}

	exitCode := m.Run()
	if hadPreviousDatabaseURL {
		_ = os.Setenv("IDENTITY_TEST_DATABASE_URL", previousDatabaseURL)
	} else {
		_ = os.Unsetenv("IDENTITY_TEST_DATABASE_URL")
	}
	if _, err := db.Exec(`DROP SCHEMA "` + schema + `" CASCADE`); err != nil {
		fmt.Fprintf(os.Stderr, "drop integration test schema: %v\n", err)
		exitCode = 1
	}
	if err := db.Close(); err != nil {
		fmt.Fprintf(os.Stderr, "close integration test database: %v\n", err)
		exitCode = 1
	}
	os.Exit(exitCode)
}

func databaseURLWithSearchPath(databaseURL, schema string) (string, error) {
	parsed, err := url.Parse(databaseURL)
	if err != nil {
		return "", err
	}
	query := parsed.Query()
	query.Set("search_path", schema)
	parsed.RawQuery = query.Encode()
	return parsed.String(), nil
}
