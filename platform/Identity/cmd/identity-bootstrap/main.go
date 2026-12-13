package main

import (
	"fmt"
	"log"
	"os"

	"github.com/antu58/paico/platform/Identity/internal/app"
)

func main() {
	log.SetFlags(0)
	if len(os.Args) != 2 || os.Args[1] != "up" {
		usage()
		os.Exit(2)
	}

	config := app.ConfigFromEnv()
	databaseURL, err := app.PostgresDatabaseURLFromEnv()
	if err != nil {
		log.Fatal(err)
	}
	config.DatabaseURL = databaseURL

	results, err := app.Bootstrap(config)
	if err != nil {
		log.Fatal(err)
	}
	for _, result := range results {
		fmt.Printf("%s id=%s action=%s\n", result.Kind, result.ID, result.Action)
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: identity-bootstrap up")
}
