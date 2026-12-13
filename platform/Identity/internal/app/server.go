package app

import (
	"context"
	"errors"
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

	newServer := func(addr string, handler http.Handler) *http.Server {
		return &http.Server{
			Addr:              addr,
			Handler:           handler,
			ReadHeaderTimeout: 5 * time.Second,
			ReadTimeout:       15 * time.Second,
			WriteTimeout:      30 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}
	servers := []*http.Server{newServer(config.Addr, routes(identity))}
	if config.InternalAddr != "" {
		servers = append(servers, newServer(config.InternalAddr, identity.InternalRoutes()))
	}
	errCh := make(chan error, len(servers))
	for _, server := range servers {
		log.Printf("%s listening on %s, issuer %s", serviceName, server.Addr, config.Issuer)
		go func() { errCh <- server.ListenAndServe() }()
	}

	select {
	case <-ctx.Done():
	case err = <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
	}
	stop()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, server := range servers {
		err = errors.Join(err, server.Shutdown(shutdownCtx))
	}
	return err
}
