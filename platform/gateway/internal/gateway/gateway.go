package gateway

import (
	"context"
	"crypto/rand"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync/atomic"
	"time"

	"github.com/antu58/paico/platform/gateway/internal/config"
	"github.com/antu58/paico/platform/gateway/internal/pageprobe"
	"github.com/antu58/paico/platform/gateway/internal/sharedstate"
)

type Gateway struct {
	webAccess      *webAccess
	notFoundProbe  *pageprobe.Probe
	config         config.Config
	router         atomic.Pointer[router]
	runtimeVersion atomic.Int64
	identity       *identityClient
	guard          *requestGuard
	limiter        sharedstate.Limiter
	clientIPs      *clientIPResolver
	backendRootCAs *x509.CertPool
	logger         *slog.Logger
	maxBodyBytes   int64
}

func New(cfg config.Config, limiter sharedstate.Limiter, logger *slog.Logger) (*Gateway, error) {
	if err := cfg.ApplyDefaultsAndValidate(); err != nil {
		return nil, err
	}
	if limiter == nil {
		return nil, errors.New("shared request protection store is required")
	}
	cfg.MaterializeSystemRouteHosts()
	if logger == nil {
		logger = slog.Default()
	}
	backendRootCAs, err := loadBackendRootCAs(cfg.Security.BackendCAFile)
	if err != nil {
		return nil, err
	}
	routes, err := newRouter(cfg)
	if err != nil {
		return nil, err
	}
	identity, err := newIdentityClient(cfg.Identity, cfg.Security)
	if err != nil {
		return nil, err
	}
	if routerHasContractOperations(routes) && !identity.ResourceServerCredentialsConfigured() {
		return nil, fmt.Errorf("identity resource-server secret environment variable %s must contain at least 16 characters for OpenAPI operation routes", cfg.Identity.ResourceServerClientSecretEnv)
	}
	clientIPs, err := newClientIPResolver(cfg.Security.TrustedProxyCIDRs)
	if err != nil {
		return nil, err
	}
	for _, route := range routes.routes {
		route.proxy = newReverseProxy(route, cfg.RouteForwardsAccessKey(route.config), backendRootCAs, cfg.Server.UpstreamResponseHeaderTimeout.Value(), logger)
	}
	gateway := &Gateway{
		notFoundProbe:  pageprobe.New(),
		config:         cfg,
		identity:       identity,
		guard:          newRequestGuard(cfg.Security, limiter),
		limiter:        limiter,
		clientIPs:      clientIPs,
		backendRootCAs: backendRootCAs,
		logger:         logger,
		maxBodyBytes:   cfg.Server.MaxBodyBytes,
	}
	gateway.webAccess, err = newWebAccess(gateway)
	if err != nil {
		return nil, err
	}
	gateway.router.Store(routes)
	if cfg.RuntimeContract.File != "" {
		if err := gateway.loadRuntimeContract(); err != nil {
			return nil, fmt.Errorf("load runtime contract: %w", err)
		}
	}
	return gateway, nil
}

func routerHasContractOperations(routes *router) bool {
	for _, route := range routes.routes {
		if len(route.operations) > 0 {
			return true
		}
	}
	return false
}

func (g *Gateway) StartBackgroundTasks(ctx context.Context) {
	interval := min(time.Minute, g.config.Security.RateLimit.StateTTL.Value()/2)
	if interval <= 0 {
		interval = time.Minute
	}
	ticker := time.NewTicker(interval)
	go func() {
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				g.guard.Cleanup()
				g.identity.Cleanup()
			}
		}
	}()
}

func (g *Gateway) ServeHTTP(writer http.ResponseWriter, request *http.Request) {
	startedAt := time.Now()
	requestID := newRequestID()
	writer.Header().Set("X-Request-ID", requestID)
	ctx := context.WithValue(request.Context(), contextRequestID, requestID)
	request = request.WithContext(ctx)

	clientIP := g.clientIPs.Resolve(request)
	scheme := g.clientIPs.Scheme(request)
	ctx = context.WithValue(request.Context(), contextClientIP, clientIP)
	ctx = context.WithValue(ctx, contextRequestScheme, scheme)
	request = request.WithContext(ctx)

	safePath := requestPathIsSafe(request.URL.Path, request.URL.RawPath)
	management := safePath && isManagementPath(request.URL.Path)
	var route *runtimeRoute
	if !management {
		if currentRouter := g.router.Load(); currentRouter != nil {
			route = currentRouter.match(request.Host, request.URL.Path)
		}
	}
	service := "unmatched"
	if management {
		service = "gateway"
	} else if route != nil {
		service = route.config.Service
	}
	decision := g.guard.Acquire(request.Context(), clientIP, requestSignature(request, service))
	if !decision.Allowed {
		writer.Header().Set("Retry-After", retryAfterSeconds(decision.RetryAfter))
		status := http.StatusTooManyRequests
		message := "request rejected by gateway protection"
		if decision.Err != nil {
			status = http.StatusServiceUnavailable
			message = "gateway request protection state is unavailable"
			g.logger.Error("gateway request protection failed closed", "request_id", requestID, "error", decision.Err)
		}
		writeJSONError(writer, status, decision.Reason, message, requestID)
		g.logAccess(request, clientIP, service, status, 0, startedAt)
		return
	}
	defer decision.Release()
	if !safePath {
		writeJSONError(writer, http.StatusBadRequest, "invalid_request_path", "request path is ambiguous or unsafe", requestID)
		g.logAccess(request, clientIP, service, http.StatusBadRequest, 0, startedAt)
		return
	}
	if management {
		recorder := &responseRecorder{ResponseWriter: writer, status: http.StatusOK}
		g.serveManagementEndpoint(recorder, request)
		g.logAccess(request, clientIP, service, recorder.status, recorder.bytes, startedAt)
		return
	}

	if g.webAccess != nil && g.webAccess.serve(writer, request) {
		return
	}

	g.serveRoute(writer, request, route, startedAt)
}

// Both bearer requests and Web session requests enter the same operation
// authorization pipeline after the outer request protection has run once.
func (g *Gateway) serveRoute(writer http.ResponseWriter, request *http.Request, route *runtimeRoute, startedAt time.Time) {
	requestID := contextString(request.Context(), contextRequestID)
	clientIP := contextString(request.Context(), contextClientIP)
	ctx := request.Context()
	service := "unmatched"
	if route != nil {
		service = route.config.Service
	}
	if route == nil {
		status := g.writeNotFound(writer, request, "route_not_found", "no service route matches this host and path", requestID)
		g.logAccess(request, clientIP, service, status, 0, startedAt)
		return
	}
	if g.maxBodyBytes > 0 && request.ContentLength > g.maxBodyBytes {
		writeJSONError(writer, http.StatusRequestEntityTooLarge, "request_body_too_large", "request body exceeds gateway limit", requestID)
		g.logAccess(request, clientIP, service, http.StatusRequestEntityTooLarge, 0, startedAt)
		return
	}
	if g.maxBodyBytes > 0 && request.Body != nil {
		request.Body = http.MaxBytesReader(writer, request.Body, g.maxBodyBytes)
	}

	operation, contractManaged := route.matchOperation(request.Method, request.URL.Path)
	if contractManaged && operation == nil {
		status := g.writeNotFound(writer, request, "operation_not_found", "request does not match a published OpenAPI operation", requestID)
		g.logAccess(request, clientIP, service, status, 0, startedAt)
		return
	}
	if operation != nil {
		request.Pattern = operation.PathTemplate
		headers, authError := g.authorizeOperation(request.Context(), request, route, *operation)
		if authError != nil {
			if authError.Header != "" {
				writer.Header().Set("WWW-Authenticate", authError.Header)
			}
			writeJSONError(writer, authError.Status, authError.Code, authError.Message, requestID)
			g.logAccess(request, clientIP, service, authError.Status, 0, startedAt)
			return
		}
		ctx = context.WithValue(request.Context(), contextUserInfo, headers)
		request = request.WithContext(ctx)
	} else {
		mode := route.config.AuthMode
		if route.isPublicPath(request.URL.Path) {
			mode = config.AuthDisabled
		}
		if mode != config.AuthDisabled {
			accessKey, err := extractAccessKey(request.Header)
			if err != nil {
				if !(mode == config.AuthOptional && errors.Is(err, errMissingAccessKey)) {
					writer.Header().Set("WWW-Authenticate", `Bearer realm="gateway"`)
					writeJSONError(writer, http.StatusUnauthorized, "unauthorized", err.Error(), requestID)
					g.logAccess(request, clientIP, service, http.StatusUnauthorized, 0, startedAt)
					return
				}
			} else {
				user, err := g.identity.Authenticate(request.Context(), accessKey)
				if err != nil {
					status := http.StatusUnauthorized
					code := "invalid_access_key"
					message := errInvalidAccessKey.Error()
					var serviceError *identityError
					if errors.As(err, &serviceError) && serviceError.Temporary {
						status = http.StatusServiceUnavailable
						code = "identity_unavailable"
						message = serviceError.Message
					} else {
						writer.Header().Set("WWW-Authenticate", `Bearer error="invalid_token"`)
					}
					writeJSONError(writer, status, code, message, requestID)
					g.logAccess(request, clientIP, service, status, 0, startedAt)
					return
				}
				ctx = context.WithValue(request.Context(), contextUserInfo, userHeaders(user))
				request = request.WithContext(ctx)
			}
		}
	}

	recorder := &responseRecorder{ResponseWriter: writer, status: http.StatusOK}
	if target := g.notFoundTarget(request); target != "" {
		request = request.WithContext(context.WithValue(request.Context(), contextNotFoundRedirect, target))
	}
	route.proxy.ServeHTTP(recorder, request)
	g.logAccess(request, clientIP, service, recorder.status, recorder.bytes, startedAt)
}

func (g *Gateway) serveManagementEndpoint(writer http.ResponseWriter, request *http.Request) bool {
	switch request.URL.Path {
	case "/__gateway/healthz":
		if request.Method != http.MethodGet {
			writeJSONError(writer, http.StatusMethodNotAllowed, "method_not_allowed", "only GET is allowed", contextString(request.Context(), contextRequestID))
			return true
		}
		writeJSON(writer, http.StatusOK, map[string]any{"status": "ok"})
		return true
	case "/__gateway/readyz":
		if request.Method != http.MethodGet {
			writeJSONError(writer, http.StatusMethodNotAllowed, "method_not_allowed", "only GET is allowed", contextString(request.Context(), contextRequestID))
			return true
		}
		if err := g.limiter.Ping(request.Context()); err != nil {
			writeJSONError(writer, http.StatusServiceUnavailable, "protection_state_not_ready", "gateway request protection state is not ready", contextString(request.Context(), contextRequestID))
			return true
		}
		if err := g.identity.Ready(request.Context()); err != nil {
			writeJSONError(writer, http.StatusServiceUnavailable, "identity_not_ready", "identity service is not ready", contextString(request.Context(), contextRequestID))
			return true
		}
		writeJSON(writer, http.StatusOK, map[string]any{"status": "ready"})
		return true
	case "/__gateway/config":
		if request.Method != http.MethodGet {
			writeJSONError(writer, http.StatusMethodNotAllowed, "method_not_allowed", "only GET is allowed", contextString(request.Context(), contextRequestID))
			return true
		}
		writeJSON(writer, http.StatusOK, map[string]any{
			"gateway_group":    g.config.RuntimeGatewayGroup(),
			"runtime_version":  g.runtimeVersion.Load(),
			"runtime_contract": g.config.RuntimeContract.File != "",
		})
		return true
	default:
		return false
	}
}

func isManagementPath(path string) bool {
	return path == "/__gateway/healthz" || path == "/__gateway/readyz" || path == "/__gateway/config"
}

func (g *Gateway) logAccess(request *http.Request, clientIP, service string, status int, bytes int64, startedAt time.Time) {
	g.logger.Info("gateway access",
		"request_id", contextString(request.Context(), contextRequestID),
		"client_ip", clientIP,
		"method", request.Method,
		"host", normalizeRequestHost(request.Host),
		// Only a published template is safe to log. Paths may contain login session IDs.
		"path", request.Pattern,
		"service", service,
		"status", status,
		"bytes", bytes,
		"duration_ms", time.Since(startedAt).Milliseconds(),
	)
}

type responseRecorder struct {
	http.ResponseWriter
	status      int
	bytes       int64
	wroteHeader bool
}

func (r *responseRecorder) WriteHeader(status int) {
	if r.wroteHeader {
		return
	}
	r.wroteHeader = true
	r.status = status
	r.ResponseWriter.WriteHeader(status)
}

func (r *responseRecorder) Write(data []byte) (int, error) {
	if !r.wroteHeader {
		r.WriteHeader(http.StatusOK)
	}
	written, err := r.ResponseWriter.Write(data)
	r.bytes += int64(written)
	return written, err
}

func (r *responseRecorder) Unwrap() http.ResponseWriter {
	return r.ResponseWriter
}

func writeJSONError(writer http.ResponseWriter, status int, code, message, requestID string) {
	writer.Header().Set("Cache-Control", "no-store")
	writeJSON(writer, status, map[string]any{
		"error":      code,
		"message":    message,
		"request_id": requestID,
	})
}

func writeJSON(writer http.ResponseWriter, status int, value any) {
	writer.Header().Set("Content-Type", "application/json; charset=utf-8")
	writer.Header().Set("X-Content-Type-Options", "nosniff")
	writer.WriteHeader(status)
	_ = json.NewEncoder(writer).Encode(value)
}

func newRequestID() string {
	buffer := make([]byte, 16)
	if _, err := rand.Read(buffer); err == nil {
		return hex.EncodeToString(buffer)
	}
	return strings.ReplaceAll(time.Now().UTC().Format("20060102T150405.000000000"), ".", "")
}
