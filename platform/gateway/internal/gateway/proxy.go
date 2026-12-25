package gateway

import (
	"crypto/tls"
	"crypto/x509"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"os"
	"strings"
	"time"
)

func loadBackendRootCAs(path string) (*x509.CertPool, error) {
	path = strings.TrimSpace(path)
	if path == "" {
		return nil, nil
	}
	pemData, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read backend CA file %q: %w", path, err)
	}
	pool, err := x509.SystemCertPool()
	if err != nil || pool == nil {
		pool = x509.NewCertPool()
	}
	if !pool.AppendCertsFromPEM(pemData) {
		return nil, fmt.Errorf("backend CA file %q contains no valid certificates", path)
	}
	return pool, nil
}

func newReverseProxy(route *runtimeRoute, forwardAccessKey bool, backendRootCAs *x509.CertPool, responseHeaderTimeout time.Duration, logger *slog.Logger) *httputil.ReverseProxy {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = &tls.Config{
		MinVersion: tls.VersionTLS12,
		RootCAs:    backendRootCAs,
	}
	if route.policy != nil {
		transport.DialContext = route.policy.DialContext
	}
	transport.ForceAttemptHTTP2 = true
	transport.MaxIdleConns = 256
	transport.MaxIdleConnsPerHost = 64
	transport.IdleConnTimeout = 90 * time.Second
	transport.ResponseHeaderTimeout = responseHeaderTimeout
	transport.ExpectContinueTimeout = time.Second

	proxy := &httputil.ReverseProxy{
		Transport:     transport,
		FlushInterval: -1,
	}
	proxy.Rewrite = func(proxyRequest *httputil.ProxyRequest) {
		incoming := proxyRequest.In
		outgoing := proxyRequest.Out
		target := route.nextUpstream()
		forwardedPath := incoming.URL.Path
		if route.config.StripPrefix && route.config.PathPrefix != "/" {
			forwardedPath = strings.TrimPrefix(forwardedPath, route.config.PathPrefix)
			if forwardedPath == "" {
				forwardedPath = "/"
			}
		}

		proxyRequest.SetURL(target)
		outgoing.URL.Path = joinProxyPath(target.Path, forwardedPath)
		outgoing.URL.RawPath = ""
		if route.config.PreserveHost {
			outgoing.Host = incoming.Host
		}

		// Explicit protocol passthrough does not apply to published operations.
		removeUntrustedHeaders(outgoing.Header, forwardAccessKey && len(route.operations) == 0)
		outgoing.Header.Set("X-Forwarded-For", contextString(incoming.Context(), contextClientIP))
		outgoing.Header.Set("X-Forwarded-Host", incoming.Host)
		outgoing.Header.Set("X-Forwarded-Proto", contextString(incoming.Context(), contextRequestScheme))
		outgoing.Header.Set("X-Request-ID", contextString(incoming.Context(), contextRequestID))
		outgoing.Header.Set("X-Gateway-Service", route.config.Service)
		if headers, ok := incoming.Context().Value(contextUserInfo).(http.Header); ok {
			for key, values := range headers {
				outgoing.Header.Del(key)
				for _, value := range values {
					outgoing.Header.Add(key, value)
				}
			}
		}
	}
	proxy.ModifyResponse = func(response *http.Response) error {
		target := contextString(response.Request.Context(), contextNotFoundRedirect)
		if response.StatusCode == http.StatusNotFound && target != "" {
			_ = response.Body.Close()
			response.Body = http.NoBody
			response.StatusCode = http.StatusFound
			response.Status = "302 Found"
			response.ContentLength = 0
			response.TransferEncoding = nil
			response.Header.Del("Content-Type")
			response.Header.Del("Content-Encoding")
			response.Header.Del("Transfer-Encoding")
			response.Header.Del("ETag")
			response.Header.Set("Content-Length", "0")
			response.Header.Set("Location", target)
			response.Header.Set("Cache-Control", "no-store")
			response.Header.Set("Referrer-Policy", "no-referrer")
		}

		return nil
	}
	proxy.ErrorHandler = func(writer http.ResponseWriter, request *http.Request, err error) {
		requestID := contextString(request.Context(), contextRequestID)
		status := http.StatusBadGateway
		code := "bad_gateway"
		message := "upstream service unavailable"
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			status = http.StatusRequestEntityTooLarge
			code = "request_body_too_large"
			message = "request body exceeds gateway limit"
		}
		logger.Warn("proxy request failed", "request_id", requestID, "service", route.config.Service, "code", code)
		writeJSONError(writer, status, code, message, requestID)
	}
	return proxy
}

func removeUntrustedHeaders(header http.Header, forwardAccessKey bool) {
	for key := range header {
		canonical := http.CanonicalHeaderKey(key)
		if strings.HasPrefix(canonical, "X-User-") ||
			strings.HasPrefix(canonical, "X-Gateway-") ||
			strings.HasPrefix(canonical, "X-Identity-") ||
			strings.HasPrefix(canonical, "X-Workload-") ||
			strings.HasPrefix(canonical, "X-Internal-") ||
			strings.HasPrefix(canonical, "X-Organization-Internal-") ||
			strings.HasPrefix(canonical, "X-Example-Internal-") ||
			canonical == "X-Service-Proof" {
			delete(header, key)
			header.Del(canonical)
		}
	}
	for _, key := range []string{
		"Forwarded",
		"X-Forwarded-For",
		"X-Forwarded-Host",
		"X-Forwarded-Proto",
		"X-Real-IP",
		"X-Request-ID",
	} {
		header.Del(key)
	}
	if !forwardAccessKey {
		header.Del("Authorization")
		header.Del("X-Access-Key")
	}
}

func joinProxyPath(basePath, requestPath string) string {
	basePath = strings.TrimRight(basePath, "/")
	if requestPath == "" {
		requestPath = "/"
	}
	return basePath + "/" + strings.TrimLeft(requestPath, "/")
}
