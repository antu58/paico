package main

import (
	"bytes"
	"context"
	"crypto/hmac"
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/antu58/skiff/packages/protocol"
	"github.com/lib/pq"
)

type resourceClient struct{ url, secret, executorURL string }

var resourceTransport = &http.Transport{}
var resourceHTTP = &http.Client{Transport: resourceTransport, Timeout: 10 * time.Second, CheckRedirect: resourceNoRedirect}
var errResourceUnavailable = errors.New("resource service unavailable")

type resourceDenial struct {
	status int
	body   json.RawMessage
}

func (e resourceDenial) Error() string { return "resource quota denied" }

var leaseHTTP = &http.Client{Transport: resourceTransport, Timeout: 12 * time.Second, CheckRedirect: resourceNoRedirect}

func resourceNoRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func (c resourceClient) call(ctx context.Context, method, path string, body any, out any) error {
	if c.url == "" || c.secret == "" {
		return errResourceUnavailable
	}
	var data io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		data = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.url+path, data)
	if err != nil {
		return errResourceUnavailable
	}
	req.Header.Set("Authorization", "Bearer "+c.secret)
	req.Header.Set("Content-Type", "application/json")
	client := resourceHTTP
	if strings.HasSuffix(path, "/lease") {
		client = leaseHTTP
	}
	resp, err := client.Do(req)
	if err != nil {
		return errResourceUnavailable
	}
	defer resp.Body.Close()
	if resp.StatusCode == 413 || resp.StatusCode == 403 || resp.StatusCode == 429 {
		b, err := io.ReadAll(io.LimitReader(resp.Body, 4096))
		if err == nil && json.Valid(b) {
			return resourceDenial{resp.StatusCode, b}
		}
	}
	if resp.StatusCode != 200 || json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(out) != nil {
		return errResourceUnavailable
	}
	return nil
}
func (c resourceClient) grant(ctx context.Context, p actor, purpose string) (protocol.FuelGrant, error) {
	var g protocol.FuelGrant
	err := c.call(ctx, "POST", "/internal/fuel-tokens", map[string]string{"user_id": p.UserID, "subject": p.Subject, "purpose": purpose}, &g)
	if err == nil && g.Token == "" {
		return g, errResourceUnavailable
	}
	return g, err
}
func (a *app) piRequest(ctx context.Context, path string, payload map[string]any, p actor, purpose string, stream ...*liveChatStream) (json.RawMessage, error) {
	g, err := a.resource.grant(ctx, p, purpose)
	if err != nil {
		return nil, err
	}
	payload["fuel_token"] = g.Token
	base := a.resource.executorURL
	if base == "" {
		base = a.resource.url
	}
	payload["fuel_base_url"] = base + "/v1"
	payload["catalog"] = g.Catalog
	return a.runtimeRequest(ctx, path, payload, stream...)
}

// Single-process development mounts the original gateway routes on Core.
// Forward only the user's fuel token and the optional node attribution.
func (a *app) forwardFuel(w http.ResponseWriter, r *http.Request) {
	if r.Method == "GET" {
		var c protocol.FuelCatalog
		if err := a.resource.call(r.Context(), "GET", "/internal/catalog", nil, &c); err != nil || !c.Available {
			jsonOut(w, 503, map[string]string{"error": "managed models are not configured", "code": "LLM_PROXY_UNAVAILABLE"})
			return
		}
		jsonOut(w, 200, c.LLMModelList)
		return
	}
	g, err := a.resource.grant(r.Context(), who(r), "api")
	if d, ok := err.(resourceDenial); ok {
		jsonOut(w, d.status, d.body)
		return
	}
	if err != nil {
		jsonOut(w, 503, map[string]string{"error": errResourceUnavailable.Error(), "code": "LLM_PROXY_UNAVAILABLE"})
		return
	}
	target, err := url.Parse(a.resource.url)
	must(err)
	proxy := httputil.ReverseProxy{Transport: resourceTransport, Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(target)
		pr.Out.URL.Path = strings.TrimPrefix(r.URL.Path, "/api/v1/llm")
		pr.Out.Header = make(http.Header)
		pr.Out.Header.Set("Authorization", "Bearer "+g.Token)
		pr.Out.Header.Set("Content-Type", "application/json")
		if n := r.Header.Get("X-Skiff-Node-Id"); n != "" {
			pr.Out.Header.Set("X-Skiff-Node-Id", n)
		}
	}}
	proxy.ServeHTTP(w, r)
}
func (a *app) resourceUser(w http.ResponseWriter, r *http.Request) {
	require(a.resource.secret != "" && hmac.Equal([]byte(singleHeader(r, "Authorization")), []byte("Bearer "+a.resource.secret)), 401, "resource service credential required")
	sub := required(readInput(w, r).str("subject"))
	jsonOut(w, 200, map[string]string{"user_id": a.initUser(r.Context(), sub, r.Header)})
}

// Notifications invalidate the projection after the resource service publishes a complete
// snapshot. Retry failed initial syncs and reconcile a missed reconnect.
func (a *app) watchResourceCatalog(ctx context.Context, dsn string) {
	listener := pq.NewListener(dsn, time.Second, time.Minute, nil)
	defer listener.Close()
	if err := listener.Listen("skiff_resource_catalog"); err != nil {
		log.Print("resource catalog notifications unavailable")
	}
	interval := time.Minute
	for {
		if err := a.refreshResourceCatalog(ctx); err != nil {
			interval = 2 * time.Second
		} else {
			interval = time.Minute
		}
		select {
		case <-ctx.Done():
			return
		case <-listener.Notify:
		case <-time.After(interval):
		}
	}
}
