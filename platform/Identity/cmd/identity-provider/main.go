package main

import (
	"log"
	"net/http"

	"github.com/antu58/paico/platform/Identity/internal/app"
)

func main() {
	cfg := app.ConfigFromEnv()
	if err := app.Serve(cfg, "identity-provider", func(identity *app.App) http.Handler {
		return identity.Routes()
	}, true); err != nil {
		log.Fatalf("serve identity-provider: %v", err)
	}
}
