package app

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"
)

type RouteBuilder func(*App) http.Handler

func Serve(config Config, serviceName string, routes RouteBuilder, startBackgroundTasks bool) error {
	identity, err := New(config)
	if err != nil {
		return err
	}
	defer identity.Close()

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if startBackgroundTasks {
		identity.StartBackgroundTasks(ctx)
	}

	server := &http.Server{
		Addr:              config.Addr,
		Handler:           routes(identity),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Printf("%s listening on %s, issuer %s", serviceName, config.Addr, config.Issuer)
	errCh := make(chan error, 1)
	go func() {
		errCh <- server.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	case err := <-errCh:
		if err != nil && err != http.ErrServerClosed {
			return err
		}
		return nil
	}
}
