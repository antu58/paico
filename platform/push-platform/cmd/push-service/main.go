package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	pcrypto "github.com/antu58/paico/platform/push-platform/internal/crypto"
	"github.com/antu58/paico/platform/push-platform/internal/push"
)

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "migrate" {
		runMigrateCommand(os.Args[2:])
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	dsn := strings.TrimSpace(os.Getenv("PUSH_DATABASE_URL"))
	var store push.Store
	var err error
	if dsn != "" {
		autoMigrate := boolEnv("PUSH_AUTO_MIGRATE", true)
		store, err = push.OpenPGStore(ctx, dsn, autoMigrate)
		if err != nil {
			log.Fatalf("open postgres store: %v", err)
		}
		log.Printf("push-service storage backend=postgres auto_migrate=%t", autoMigrate)
	} else {
		store = push.NewMemoryStore()
		log.Printf("WARN push-service storage backend=memory (local development fallback; set PUSH_DATABASE_URL for PostgreSQL production mode)")
	}
	defer func() { _ = store.Close() }()

	masterKey := strings.TrimSpace(os.Getenv("PUSH_MASTER_KEY"))
	var cipher *pcrypto.MasterCipher
	if masterKey != "" {
		cipher, err = pcrypto.NewMasterCipher(masterKey)
		if err != nil {
			log.Fatalf("invalid PUSH_MASTER_KEY: %v", err)
		}
	} else if dsn != "" {
		log.Fatalf("PUSH_MASTER_KEY is required when PUSH_DATABASE_URL is configured")
	} else {
		cipher, err = pcrypto.NewEphemeralDevCipher()
		if err != nil {
			log.Fatalf("create dev cipher: %v", err)
		}
		log.Printf("WARN PUSH_MASTER_KEY is unset; using ephemeral in-memory encryption key (development only)")
	}

	cidrs, err := push.ParseCIDRs(os.Getenv("PUSH_TRUSTED_GATEWAY_CIDRS"))
	if err != nil {
		log.Fatal(err)
	}
	allowInsecureAnyGateway := boolEnv("PUSH_ALLOW_INSECURE_ANY_GATEWAY", false)
	if len(cidrs) == 0 {
		if allowInsecureAnyGateway {
			log.Printf("WARN PUSH_TRUSTED_GATEWAY_CIDRS is empty and PUSH_ALLOW_INSECURE_ANY_GATEWAY=true; Gateway identity headers accepted from any source IP (dev/test only)")
		} else {
			log.Printf("INFO PUSH_TRUSTED_GATEWAY_CIDRS is empty; Gateway user/admin header auth is deny-by-default. Service calls via X-Push-App-Key / Authorization remain active.")
		}
	}

	service := push.NewService(store, cipher, push.DefaultProviderRegistry(nil, time.Now), push.Config{
		DefaultTTL:            durationEnv("PUSH_DEFAULT_TTL", 24*time.Hour),
		MaxTTL:                durationEnv("PUSH_MAX_TTL", 7*24*time.Hour),
		DefaultSuppressWindow: durationEnv("PUSH_SUPPRESS_WINDOW", 30*time.Second),
		MaxRetryAttempts:      intEnv("PUSH_MAX_RETRY_ATTEMPTS", 5),
		InitialRetryBackoff:   durationEnv("PUSH_INITIAL_RETRY_BACKOFF", 5*time.Second),
		MaxRetryBackoff:       durationEnv("PUSH_MAX_RETRY_BACKOFF", 10*time.Minute),
		WorkerPollInterval:    durationEnv("PUSH_WORKER_POLL_INTERVAL", 500*time.Millisecond),
		WorkerBatchSize:       intEnv("PUSH_WORKER_BATCH_SIZE", 20),
	})

	var k8sAudiences []string
	if rawAud := strings.TrimSpace(os.Getenv("PUSH_K8S_TOKEN_AUDIENCES")); rawAud != "" {
		for _, a := range strings.Split(rawAud, ",") {
			if a = strings.TrimSpace(a); a != "" {
				k8sAudiences = append(k8sAudiences, a)
			}
		}
	}

	auth := push.NewAuthenticator(push.AuthConfig{
		TrustedGatewayCIDRs:     cidrs,
		AllowInsecureAnyGateway: allowInsecureAnyGateway,
		IdentityIssuer:          strings.TrimSpace(os.Getenv("PUSH_IDENTITY_ISSUER")),
		ServiceTokens:           push.ParseAppBindings(os.Getenv("PUSH_SERVICE_TOKENS")),
		K8sTokenReviewURL:       strings.TrimSpace(os.Getenv("PUSH_K8S_TOKENREVIEW_URL")),
		K8sReviewerToken:        strings.TrimSpace(os.Getenv("PUSH_K8S_REVIEWER_TOKEN")),
		K8sReviewerTokenFile:    strings.TrimSpace(os.Getenv("PUSH_K8S_REVIEWER_TOKEN_FILE")),
		K8sTokenAudiences:       k8sAudiences,
		ServiceAppBindings:      push.ParseAppBindings(os.Getenv("PUSH_SERVICE_APP_BINDINGS")),
		OrganizationURL:         strings.TrimSpace(os.Getenv("ORGANIZATION_INTERNAL_URL")),
		OrganizationToken:       strings.TrimSpace(os.Getenv("ORG_INTERNAL_TOKEN")),
	}, store)

	httpAPI := &push.HTTPServer{
		Service:        service,
		Auth:           auth,
		AllowedOrigins: push.ParseOrigins(os.Getenv("PUSH_ALLOWED_ORIGINS")),
	}

	workerCtx, cancelWorkers := context.WithCancel(ctx)
	workers := push.NewWorkerPool(service, intEnv("PUSH_WORKERS", 4))
	workers.Start(workerCtx)

	addr := env("PUSH_ADDR", ":18311")
	server := &http.Server{
		Addr:              addr,
		Handler:           httpAPI.Handler(),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      30 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 20,
	}

	errCh := make(chan error, 1)
	go func() {
		log.Printf("push-service listening on %s", addr)
		if serveErr := server.ListenAndServe(); serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
			errCh <- serveErr
		}
	}()

	select {
	case <-ctx.Done():
	case serveErr := <-errCh:
		log.Printf("push-service stopped unexpectedly: %v", serveErr)
		stop()
	}

	shutdownTimeout := durationEnv("PUSH_SHUTDOWN_TIMEOUT", 20*time.Second)
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancelShutdown()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("WARN push-service HTTP shutdown: %v", err)
	}
	cancelWorkers()
	workers.Wait()
}

func runMigrateCommand(args []string) {
	if len(args) != 1 || (args[0] != "up" && args[0] != "down") {
		log.Fatalf("usage: push-service migrate <up|down>")
	}
	dsn := strings.TrimSpace(os.Getenv("PUSH_DATABASE_URL"))
	if dsn == "" {
		log.Fatal("PUSH_DATABASE_URL is required for push-service migrate")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()

	var err error
	if args[0] == "up" {
		err = push.MigrateUp(ctx, dsn)
	} else {
		err = push.MigrateDown(ctx, dsn)
	}
	if err != nil {
		log.Fatalf("migration %s failed: %v", args[0], err)
	}
	log.Printf("push-service migration %s completed successfully", args[0])
}

func env(name, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return fallback
}

func intEnv(name string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v <= 0 {
		log.Fatalf("%s must be a positive integer", name)
	}
	return v
}

func boolEnv(name string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		log.Fatalf("%s must be a boolean", name)
	}
	return v
}

func durationEnv(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	v, err := time.ParseDuration(raw)
	if err != nil || v <= 0 {
		log.Fatalf("%s must be a positive duration", name)
	}
	return v
}
