// Package resource owns platform provider credentials, model configuration and
// metered model inference. Core and Pi only receive public model metadata.
package resource

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/antu58/skiff/packages/gatewayauth"
	"github.com/antu58/skiff/packages/protocol"
	"github.com/antu58/skiff/resource/account"
)

type Config struct {
	Secret, EncryptionKey, LegacyEncryptionKey string
	GatewayIP, Issuer, CoreURL                 string
}
type Service struct {
	db                                                *sql.DB
	writers, leases                                   sync.Map
	secret, encryptionKey, gatewayIP, issuer, coreURL string
	llmConfigMu                                       sync.Mutex
	llmMu                                             sync.RWMutex
	llm                                               *llmProxy
}

func New(ctx context.Context, db *sql.DB, c Config) *Service {
	require(len(c.Secret) >= 32 && len(c.EncryptionKey) >= 32 && net.ParseIP(c.GatewayIP) != nil && c.Issuer != "", 500, "missing resource service configuration")
	_ = account.DefaultPolicy()
	a := &Service{db: db, secret: c.Secret, encryptionKey: c.EncryptionKey, gatewayIP: c.GatewayIP, issuer: c.Issuer, coreURL: c.CoreURL}
	a.migrateCredentials(ctx, c.LegacyEncryptionKey)
	a.initPlatformLLM(ctx)
	a.reloadLLMProxy(ctx)
	return a
}
func (a *Service) catalog() protocol.FuelCatalog {
	p := a.llmSnapshot()
	return protocol.FuelCatalog{LLMModelList: p.list, Version: p.version, Available: len(p.models) > 0}
}

type identityKey struct{}

func who(r *http.Request) claims { return r.Context().Value(identityKey{}).(claims) }
func (a *Service) gatewayUser(r *http.Request, op string) claims {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	h := func(key string) string { return gatewayauth.SingleHeader(r, key) }
	require(host == a.gatewayIP && h("X-Gateway-Service") == "skiff" && h("X-Gateway-Operation-ID") == op && h("X-Gateway-Authenticated") == "true" && h("X-Gateway-Context-Version") == "1" && h("X-Gateway-Principal-Type") == "user", 401, "trusted gateway user required")
	sub := h("X-User-Subject")
	exp, err := time.Parse(time.RFC3339Nano, h("X-User-Token-Expires-At"))
	require(sub != "" && h("X-Gateway-Issuer") == a.issuer && err == nil && exp.After(time.Now()), 401, "invalid or expired user")
	var uid string
	err = a.db.QueryRowContext(r.Context(), "SELECT id FROM users WHERE subject=$1", sub).Scan(&uid)
	if err == sql.ErrNoRows {
		// First use may be a desktop preflight before the first workspace request.
		body, err := json.Marshal(map[string]string{"subject": sub})
		must(err)
		req, err := http.NewRequestWithContext(r.Context(), "POST", strings.TrimRight(a.coreURL, "/")+"/internal/resource/users", bytes.NewReader(body))
		must(err)
		req.Header.Set("Authorization", "Bearer "+a.secret)
		for _, language := range r.Header.Values("Accept-Language") {
			req.Header.Add("Accept-Language", language)
		}
		req.Header.Set("X-Skiff-Client", protocol.ClientHint(r.Header))
		res, err := coreClient.Do(req)
		require(err == nil, 503, "user service unavailable")
		defer res.Body.Close()
		require(res.StatusCode == 200, 503, "user service unavailable")
		err = a.db.QueryRowContext(r.Context(), "SELECT id FROM users WHERE subject=$1", sub).Scan(&uid)
		must(err)
	} else {
		must(err)
	}
	return claims{UserID: uid, Subject: sub, Expires: exp.Unix()}
}

var coreClient = &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{}, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

func (a *Service) authorize(op string, h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		var c claims
		if gatewayauth.SingleHeader(r, "X-Gateway-Authenticated") != "" {
			c = a.gatewayUser(r, op)
		} else {
			token, _ := strings.CutPrefix(gatewayauth.SingleHeader(r, "Authorization"), "Bearer ")
			var ok bool
			c, ok = a.verify(token, time.Now())
			require(ok, 401, "valid fuel token required")
			require(exists(r.Context(), a.db, "SELECT 1 FROM users WHERE id=$1 AND subject=$2", c.UserID, c.Subject), 403, "user access denied")
		}
		h(w, r.WithContext(context.WithValue(r.Context(), identityKey{}, c)))
	}
}
func (a *Service) Handler() http.Handler {
	m := http.NewServeMux()
	a.storageRoutes(m)
	m.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		require(a.db.PingContext(r.Context()) == nil, 503, "database unavailable")
		jsonOut(w, 200, map[string]bool{"ok": true})
	})
	m.HandleFunc("GET /internal/catalog/current", a.internal(func(w http.ResponseWriter, r *http.Request) {
		p := a.loadProviders(r.Context(), a.db)
		jsonOut(w, 200, protocol.FuelCatalog{LLMModelList: p.list, Available: len(p.models) > 0})
	}))
	m.HandleFunc("GET /internal/catalog", a.internal(func(w http.ResponseWriter, r *http.Request) { jsonOut(w, 200, a.catalog()) }))
	m.HandleFunc("POST /internal/fuel-tokens", a.internal(a.issue))
	for _, prefix := range []string{"/v1", "/api/v1/llm/v1"} {
		m.HandleFunc("GET "+prefix+"/models", a.authorize("listManagedModels", a.llmModels))
		m.HandleFunc("POST "+prefix+"/chat/completions", a.authorize("managedChatCompletions", a.llmChatCompletions))
		m.HandleFunc("POST "+prefix+"/messages", a.authorize("managedMessages", func(w http.ResponseWriter, r *http.Request) {
			llmError(w, 501, "LLM_API_UNSUPPORTED", "messages API is unavailable")
		}))
	}
	for _, rt := range []struct {
		method, path string
		handler      http.HandlerFunc
	}{
		{"GET", "/config", a.adminLLMConfig}, {"POST", "/providers", a.adminLLMProvider}, {"PATCH", "/providers/{id}", a.adminLLMProvider}, {"DELETE", "/providers/{id}", a.adminLLMProvider},
		{"POST", "/models", a.adminLLMModel}, {"PATCH", "/models/{id}", a.adminLLMModel}, {"DELETE", "/models/{id}", a.adminLLMModel},
	} {
		m.HandleFunc(rt.method+" /api/v1/admin/llm"+rt.path, gatewayauth.Admin(a.gatewayIP, a.issuer, env("IDENTITY_INTERNAL_URL", "http://identity-provider:18081"), fail, rt.method != "GET", rt.handler))
	}
	return recoverHTTP(m)
}
