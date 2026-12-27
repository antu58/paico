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

	"github.com/antu58/paico/platform/file-platform/internal/files"
)

func main() {
	if len(os.Args) >= 2 && os.Args[1] == "migrate" {
		runMigrateCommand(os.Args[2:])
		return
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	storageRoot := env("FILE_STORAGE_ROOT", "/var/lib/file-platform/files")
	dsn := strings.TrimSpace(os.Getenv("FILE_DATABASE_URL"))

	var store files.MetadataStore
	var err error
	if dsn != "" {
		autoMigrate := boolEnv("FILE_AUTO_MIGRATE", true)
		store, err = files.OpenPGStore(ctx, storageRoot, dsn, autoMigrate)
		if err != nil {
			log.Fatalf("open postgres store: %v", err)
		}
		log.Printf("file-service metadata backend=postgres auto_migrate=%t storage_root=%s", autoMigrate, storageRoot)
	} else {
		store, err = files.OpenStore(storageRoot)
		if err != nil {
			log.Fatalf("open local store: %v", err)
		}
		log.Printf("WARN file-service metadata backend=local (development/single-node fallback; set FILE_DATABASE_URL for PostgreSQL production mode) storage_root=%s", storageRoot)
	}

	cidrs, err := files.ParseCIDRs(os.Getenv("FILE_TRUSTED_GATEWAY_CIDRS"))
	if err != nil {
		log.Fatal(err)
	}
	allowInsecureAnyGateway := boolEnv("FILE_ALLOW_INSECURE_ANY_GATEWAY", false)
	if len(cidrs) == 0 {
		if allowInsecureAnyGateway {
			log.Printf("WARN FILE_TRUSTED_GATEWAY_CIDRS is empty and FILE_ALLOW_INSECURE_ANY_GATEWAY=true; Gateway identity headers are accepted from any source IP (dev/test only)")
		} else {
			log.Printf("INFO FILE_TRUSTED_GATEWAY_CIDRS is empty; Gateway user header auth is disabled (deny-by-default). Configure FILE_TRUSTED_GATEWAY_CIDRS for admin Gateway traffic; service calls via Authorization: Kubernetes/Bearer remain active.")
		}
	}

	service := files.NewService(store, files.Config{
		DefaultChunkSize:       bytesEnv("FILE_DEFAULT_CHUNK_BYTES", 1024*1024),
		MaxChunkSize:           bytesEnv("FILE_MAX_CHUNK_BYTES", 20*1024*1024),
		MaxFileBytes:           bytesEnv("FILE_MAX_FILE_BYTES", 100*1024*1024*1024),
		MaxBatchBytes:          bytesEnv("FILE_MAX_BATCH_BYTES", 200*1024*1024*1024),
		MaxManagedBytes:        bytesEnv("FILE_MAX_MANAGED_BYTES", 0),
		MinimumFreeBytes:       bytesEnv("FILE_MINIMUM_FREE_BYTES", 256*1024*1024),
		CapabilityTTL:          durationEnv("FILE_CAPABILITY_TTL", 5*time.Minute),
		RetentionTTL:           durationEnv("FILE_RETENTION_TTL", 5*time.Minute),
		SessionIdleTTL:         durationEnv("FILE_UPLOAD_IDLE_TTL", 24*time.Hour),
		SessionAbsoluteTTL:     durationEnv("FILE_UPLOAD_ABSOLUTE_TTL", 7*24*time.Hour),
		IdempotencyTTL:         durationEnv("FILE_IDEMPOTENCY_TTL", 7*24*time.Hour),
		UnboundDraftTTL:        optionalDurationEnv("FILE_UNBOUND_DRAFT_TTL", 0),
		DeletedTombstoneTTL:    optionalDurationEnv("FILE_DELETED_TOMBSTONE_TTL", 30*24*time.Hour),
		MaxConcurrentWriters:   intEnv("FILE_MAX_CONCURRENT_WRITERS", 16),
		MaxConcurrentVerifiers: intEnv("FILE_MAX_CONCURRENT_VERIFIERS", 2),
		DataPublicBaseURL:      env("FILE_DATA_PUBLIC_BASE_URL", "http://gateway.localhost:18080/file-data"),
	})

	auth := files.NewAuthenticator(files.AuthConfig{
		OrganizationURL:           os.Getenv("ORGANIZATION_INTERNAL_URL"),
		OrganizationToken:         os.Getenv("ORG_INTERNAL_TOKEN"),
		ServiceIdentityTokenFile:  os.Getenv("SERVICE_IDENTITY_TOKEN_FILE"),
		InternalServiceName:       env("FILE_INTERNAL_SERVICE_NAME", "file-service"),
		PermissionServiceName:     env("FILE_PERMISSION_SERVICE", "file"),
		GatewayService:            env("FILE_GATEWAY_SERVICE", "file-service"),
		TrustedGatewayCIDRs:       cidrs,
		AllowInsecureAnyGateway:   allowInsecureAnyGateway,
		GatewayAdminOnly:          boolEnv("FILE_GATEWAY_ADMIN_ONLY", false),
		IntrospectionURL:          os.Getenv("FILE_IDENTITY_INTROSPECTION_URL"),
		IntrospectionClientID:     os.Getenv("FILE_INTROSPECTION_CLIENT_ID"),
		IntrospectionClientSecret: os.Getenv("FILE_INTROSPECTION_CLIENT_SECRET"),
		IdentityIssuer:            os.Getenv("FILE_IDENTITY_ISSUER"),
		WorkloadResource:          os.Getenv("FILE_WORKLOAD_RESOURCE"),
	})

	httpAPI := &files.HTTPServer{
		Service:               service,
		WorkloadOwnerIssuer:   strings.TrimSpace(os.Getenv("FILE_WORKLOAD_OWNER_ISSUER")),
		WorkloadOwnerSubjects: strings.Fields(os.Getenv("FILE_WORKLOAD_OWNER_SUBJECTS")),
		Auth:                  auth,
		AllowedOrigins:        files.ParseOrigins(os.Getenv("FILE_DATA_ALLOWED_ORIGINS")),
	}

	controlHandler := httpAPI.ControlHandler()
	var gateway *http.Server
	if addr := strings.TrimSpace(os.Getenv("FILE_GATEWAY_ADDR")); addr != "" {
		workload, gatewayHandler := httpAPI.SplitControlHandlers()
		controlHandler = workload
		gateway = newControlServer(addr, gatewayHandler)
	}
	control := newControlServer(env("FILE_CONTROL_ADDR", ":18301"), controlHandler)
	data := newDataServer(env("FILE_DATA_ADDR", ":18302"), httpAPI.DataHandler())

	if err := service.ResumeVerifications(); err != nil {
		log.Fatalf("resume verifications: %v", err)
	}

	errorsChannel := make(chan error, 3)
	if gateway != nil {
		go serve(gateway, "gateway", errorsChannel)
	}
	go serve(control, "control", errorsChannel)
	go serve(data, "data", errorsChannel)
	go sweep(ctx, service)

	select {
	case <-ctx.Done():
	case err := <-errorsChannel:
		log.Printf("server stopped unexpectedly: %v", err)
		stop()
	}

	shutdownTimeout := durationEnv("FILE_SHUTDOWN_TIMEOUT", 30*time.Second)
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if gateway != nil {
		if err := gateway.Shutdown(shutdownCtx); err != nil {
			log.Printf("WARN gateway server shutdown: %v", err)
		}
	}
	if err := control.Shutdown(shutdownCtx); err != nil {
		log.Printf("WARN control server shutdown: %v", err)
	}
	if err := data.Shutdown(shutdownCtx); err != nil {
		log.Printf("WARN data server shutdown: %v", err)
	}
	if err := service.Close(shutdownCtx); err != nil {
		log.Printf("WARN service close: %v", err)
	}
}

func runMigrateCommand(args []string) {
	if len(args) != 1 || (args[0] != "up" && args[0] != "down" && args[0] != "import-local") {
		log.Fatalf("usage: file-service migrate <up|down|import-local>")
	}
	dsn := strings.TrimSpace(os.Getenv("FILE_DATABASE_URL"))
	if dsn == "" {
		log.Fatal("FILE_DATABASE_URL is required for file-service migrate")
	}
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGINT)
	defer stop()
	if args[0] != "import-local" {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, 60*time.Second)
		defer cancel()
	}
	var err error
	if args[0] == "import-local" {
		err = files.ImportLocal(ctx, env("FILE_STORAGE_ROOT", "/var/lib/file-platform/files"), dsn)
	} else if args[0] == "up" {
		err = files.MigrateUp(ctx, dsn)
	} else {
		err = files.MigrateDown(ctx, dsn)
	}
	if err != nil {
		log.Fatalf("migration %s failed: %v", args[0], err)
	}
	log.Printf("file-service migration %s completed successfully", args[0])
}

func newControlServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           files.RequestTimeout(handler, 30*time.Second),
		ReadHeaderTimeout: 5 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1024 * 1024,
	}
}

func newDataServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		// A net/http WriteTimeout is an absolute response deadline. Leave both
		// directions unlimited so an active multi-gigabyte transfer is never cut
		// off merely because it lasts longer than a configured number of minutes.
		IdleTimeout:    90 * time.Second,
		WriteTimeout:   0,
		MaxHeaderBytes: 1024 * 1024,
	}
}

func serve(server *http.Server, name string, result chan<- error) {
	log.Printf("file-service %s plane listening on %s", name, server.Addr)
	err := server.ListenAndServe()
	if err != nil && !errors.Is(err, http.ErrServerClosed) {
		result <- err
	}
}

func sweep(ctx context.Context, service *files.Service) {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := service.ResumeVerifications(); err != nil {
				log.Printf("WARN resume verifications: %v", err)
			}
			if err := service.SweepExpired(); err != nil {
				log.Printf("WARN sweep expired: %v", err)
			}
		}
	}
}

func env(name, fallback string) string {
	if value := strings.TrimSpace(os.Getenv(name)); value != "" {
		return value
	}
	return fallback
}

func bytesEnv(name string, fallback int64) int64 {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value < 0 {
		log.Fatalf("%s must be a non-negative integer", name)
	}
	return value
}

func intEnv(name string, fallback int) int {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value <= 0 {
		log.Fatalf("%s must be a positive integer", name)
	}
	return value
}

func boolEnv(name string, fallback bool) bool {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := strconv.ParseBool(raw)
	if err != nil {
		log.Fatalf("%s must be a boolean", name)
	}
	return value
}

func durationEnv(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value <= 0 {
		log.Fatalf("%s must be a positive duration", name)
	}
	return value
}

func optionalDurationEnv(name string, fallback time.Duration) time.Duration {
	raw := strings.TrimSpace(os.Getenv(name))
	if raw == "" {
		return fallback
	}
	if raw == "0" || raw == "0s" {
		return 0
	}
	value, err := time.ParseDuration(raw)
	if err != nil || value < 0 {
		log.Fatalf("%s must be a non-negative duration", name)
	}
	return value
}
