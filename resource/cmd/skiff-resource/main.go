package main

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"time"

	"github.com/antu58/skiff/resource"
)

func main() {
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(20)
	a := resource.New(context.Background(), db, resource.Config{Secret: os.Getenv("RESOURCE_SERVICE_SECRET"), EncryptionKey: os.Getenv("RESOURCE_ENCRYPTION_KEY"), LegacyEncryptionKey: os.Getenv("RESOURCE_LEGACY_ENCRYPTION_KEY"), GatewayIP: os.Getenv("GATEWAY_IP"), Issuer: os.Getenv("IDENTITY_ISSUER"), CoreURL: os.Getenv("CORE_SERVICE_URL")})
	addr := os.Getenv("LISTEN_ADDR")
	if addr == "" {
		addr = ":8080"
	}
	server := http.Server{Addr: addr, Handler: a.Handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	log.Fatal(server.ListenAndServe())
}
