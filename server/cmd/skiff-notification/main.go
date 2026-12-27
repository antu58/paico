package main

import (
	"context"
	"database/sql"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/internal/region"
	"github.com/antu58/paico/server/notification"
	_ "github.com/lib/pq"
)

func main() {
	if err := region.Validate(); err != nil {
		log.Fatal(err)
	}
	issuer, gatewayIP, redisAddr := os.Getenv("IDENTITY_ISSUER"), os.Getenv("GATEWAY_IP"), os.Getenv("REDIS_ADDR")
	if issuer == "" || net.ParseIP(gatewayIP) == nil || redisAddr == "" {
		log.Fatal("missing notification gateway or Redis configuration")
	}
	db, err := sql.Open("postgres", os.Getenv("DATABASE_URL"))
	if err != nil {
		log.Fatal(err)
	}
	defer db.Close()
	db.SetMaxOpenConns(8)
	bus := &eventbus.Redis{Addr: redisAddr, Password: os.Getenv("REDIS_PASSWORD")}
	hub := &notification.Hub{}
	if client, err := notification.PushClient(os.Getenv); err != nil {
		log.Print("offline push disabled: invalid configuration")
	} else if client != nil {
		hub.Push = notification.NewPushDispatcher(context.Background(), db, client)
	}
	if hub.Push == nil {
		hub.Push = notification.NewPushDispatcher(context.Background(), db, nil)
	}
	go hub.Run(context.Background(), bus)
	service := notification.Service{DB: db, Hub: hub, Authenticate: notification.GatewayAuth(db, gatewayIP, issuer), CheckDB: db.PingContext, PresenceBus: bus}
	server := &http.Server{Addr: ":8080", Handler: service.Handler(), ReadHeaderTimeout: 5 * time.Second, IdleTimeout: 60 * time.Second, MaxHeaderBytes: 32 << 10}
	log.Print("skiff-notification listening :8080")
	err = server.ListenAndServe()
	if closeErr := bus.Close(); closeErr != nil {
		log.Print(closeErr)
	}
	log.Fatal(err)
}
