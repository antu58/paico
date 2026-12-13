package main

import (
	"errors"
	"fmt"
	"log"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/antu58/paico/platform/Identity/internal/app"

	"github.com/golang-migrate/migrate/v4"
	_ "github.com/golang-migrate/migrate/v4/database/postgres"
	_ "github.com/golang-migrate/migrate/v4/source/file"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) < 2 {
		usage()
		os.Exit(2)
	}

	databaseURL, err := app.PostgresDatabaseURLFromEnv()
	if err != nil {
		log.Fatal(err)
	}

	migrationsPath := os.Getenv("IDENTITY_MIGRATIONS_PATH")
	if strings.TrimSpace(migrationsPath) == "" {
		migrationsPath = "internal/app/migrations"
	}
	sourceURL, err := fileSourceURL(migrationsPath)
	if err != nil {
		log.Fatal(err)
	}

	migrator, err := migrate.New(sourceURL, databaseURL)
	if err != nil {
		log.Fatal(err)
	}
	defer migrator.Close()

	switch os.Args[1] {
	case "version":
		printVersion(migrator)
	case "up":
		if err := migrator.Up(); err != nil && !errors.Is(err, migrate.ErrNoChange) {
			log.Fatal(err)
		}
		printVersion(migrator)
	case "force":
		if len(os.Args) != 3 {
			log.Fatal("force requires a version, for example: identity-migrate force 4")
		}
		version, err := strconv.Atoi(os.Args[2])
		if err != nil {
			log.Fatalf("invalid version %q: %v", os.Args[2], err)
		}
		if err := migrator.Force(version); err != nil {
			log.Fatal(err)
		}
		printVersion(migrator)
	default:
		usage()
		os.Exit(2)
	}
}

func printVersion(migrator *migrate.Migrate) {
	version, dirty, err := migrator.Version()
	if errors.Is(err, migrate.ErrNilVersion) {
		fmt.Println("version=0 dirty=false")
		return
	}
	if err != nil {
		log.Fatal(err)
	}
	fmt.Printf("version=%d dirty=%t\n", version, dirty)
}

func fileSourceURL(path string) (string, error) {
	absolute, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(absolute); err != nil {
		return "", err
	} else if !info.IsDir() {
		return "", fmt.Errorf("migrations path is not a directory: %s", absolute)
	}
	return "file://" + filepath.ToSlash(absolute), nil
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: identity-migrate version|up|force <version>")
}
