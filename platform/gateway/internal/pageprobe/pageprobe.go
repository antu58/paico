// Package pageprobe checks deployment-owned static webpage URLs without sending
// browser credentials, login challenges or request query parameters.
package pageprobe

import (
	"context"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

type Probe struct {
	mu        sync.Mutex
	client    *http.Client
	address   string
	expires   time.Time
	available bool
}

func New() *Probe {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &Probe{client: &http.Client{
		Transport: transport, Timeout: 1500 * time.Millisecond,
		CheckRedirect: func(r *http.Request, via []*http.Request) error {
			if len(via) >= 3 || r.URL.Scheme != via[0].URL.Scheme || r.URL.Host != via[0].URL.Host || r.URL.User != nil {
				return http.ErrUseLastResponse
			}
			r.URL.RawQuery = ""
			r.URL.Fragment = ""
			return nil
		},
	}}
}

func (p *Probe) Available(ctx context.Context, address string) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.address == address && time.Now().Before(p.expires) {
		return p.available
	}
	p.address = address
	p.available = p.check(ctx, address)
	ttl := 30 * time.Second
	if !p.available {
		ttl = 5 * time.Second
	}
	p.expires = time.Now().Add(ttl)
	return p.available
}

func (p *Probe) check(ctx context.Context, address string) bool {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return false
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.ForceQuery = false
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		r, err := http.NewRequestWithContext(ctx, method, u.String(), nil)
		if err != nil {
			return false
		}
		r.Header.Set("Accept", "text/html")
		// A probe is not a browser navigation, including when routed back through Gateway.
		r.Header.Set("Sec-Fetch-Dest", "empty")
		if method == http.MethodGet {
			r.Header.Set("Range", "bytes=0-0")
		}
		response, err := p.client.Do(r)
		if err != nil {
			return false
		}
		_ = response.Body.Close()
		if method == http.MethodHead && (response.StatusCode == 405 || response.StatusCode == 501) {
			continue
		}
		mediaType, _, _ := mime.ParseMediaType(response.Header.Get("Content-Type"))
		return response.StatusCode >= 200 && response.StatusCode < 300 && (strings.EqualFold(mediaType, "text/html") || strings.EqualFold(mediaType, "application/xhtml+xml"))
	}
	return false
}
