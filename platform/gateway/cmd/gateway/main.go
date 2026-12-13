package main

import (
	"context"
	"crypto/tls"
	"errors"
	"flag"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"

	"github.com/antu58/paico/platform/gateway/internal/config"
	"github.com/antu58/paico/platform/gateway/internal/gateway"
	"github.com/antu58/paico/platform/gateway/internal/sharedstate"
)

func main() {
	configPath := flag.String("config", env("GATEWAY_CONFIG", "config/gateway.yaml"), "path to gateway YAML config")
	flag.Parse()

	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	cfg, err := config.Load(*configPath)
	if err != nil {
		logger.Error("load gateway config failed", "error", err)
		os.Exit(1)
	}
	deploymentEnvironment := env("GATEWAY_ENV", cfg.Environment)
	if err := cfg.ValidateEnvironment(deploymentEnvironment); err != nil {
		logger.Error("gateway deployment security policy rejected config", "environment", deploymentEnvironment, "error", err)
		os.Exit(1)
	}
	redisConfig, err := sharedstate.ConfigFromEnv()
	if err != nil {
		logger.Error("load gateway shared-state config failed", "error", err)
		os.Exit(1)
	}
	limiter, err := sharedstate.NewRedisLimiter(redisConfig)
	if err != nil {
		logger.Error("initialize gateway shared-state failed", "error", err)
		os.Exit(1)
	}
	defer limiter.Close()
	handler, err := gateway.New(cfg, limiter, logger)
	if err != nil {
		logger.Error("initialize gateway failed", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	handler.StartBackgroundTasks(ctx)

	servers := make([]*http.Server, 0, 2)
	if cfg.Server.HTTPAddr != "" {
		httpHandler := http.Handler(handler)
		if cfg.Server.RedirectHTTPToHTTPS {
			httpHandler = httpsRedirectHandler(handler)
		}
		servers = append(servers, newServer(cfg.Server.HTTPAddr, httpHandler, cfg))
	}
	if cfg.Server.HTTPSAddr != "" {
		server := newServer(cfg.Server.HTTPSAddr, handler, cfg)
		server.TLSConfig = &tls.Config{MinVersion: tls.VersionTLS12}
		servers = append(servers, server)
	}

	errCh := make(chan error, len(servers))
	for _, server := range servers {
		server := server
		go func() {
			logger.Info("gateway listener started", "addr", server.Addr, "tls", server.TLSConfig != nil)
			var serveErr error
			if server.TLSConfig != nil {
				serveErr = server.ListenAndServeTLS(cfg.Server.TLSCertFile, cfg.Server.TLSKeyFile)
			} else {
				serveErr = server.ListenAndServe()
			}
			if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
				errCh <- serveErr
				return
			}
			errCh <- nil
		}()
	}

	var serveErr error
	select {
	case <-ctx.Done():
		logger.Info("gateway shutdown requested")
	case serveErr = <-errCh:
		if serveErr != nil {
			logger.Error("gateway listener failed", "error", serveErr)
		}
		stop()
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.Server.ShutdownTimeout.Value())
	defer cancel()
	var shutdownWG sync.WaitGroup
	for _, server := range servers {
		shutdownWG.Add(1)
		go func(server *http.Server) {
			defer shutdownWG.Done()
			if err := server.Shutdown(shutdownCtx); err != nil {
				logger.Error("gateway listener shutdown failed", "addr", server.Addr, "error", err)
			}
		}(server)
	}
	shutdownWG.Wait()
	if serveErr != nil {
		os.Exit(1)
	}
	logger.Info("gateway stopped")
}

func newServer(addr string, handler http.Handler, cfg config.Config) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: cfg.Server.ReadHeaderTimeout.Value(),
		IdleTimeout:       cfg.Server.IdleTimeout.Value(),
		MaxHeaderBytes:    cfg.Server.MaxHeaderBytes,
	}
}

func httpsRedirectHandler(next http.Handler) http.Handler {
	return http.HandlerFunc(func(writer http.ResponseWriter, request *http.Request) {
		if request.URL.Path == "/__gateway/healthz" {
			next.ServeHTTP(writer, request)
			return
		}
		host := request.Host
		if parsedHost, _, err := net.SplitHostPort(host); err == nil {
			host = parsedHost
		}
		host = strings.Trim(host, "[]")
		if strings.Contains(host, ":") {
			host = "[" + host + "]"
		}
		target := "https://" + host + request.URL.RequestURI()
		http.Redirect(writer, request, target, http.StatusPermanentRedirect)
	})
}

func env(key, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(key)); value != "" {
		return value
	}
	return fallback
}
