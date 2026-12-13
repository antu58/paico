package pageprobe

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"
)

func TestAvailablePagesAndFailures(t *testing.T) {
	for _, status := range []int{200, 404, 500, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var requests atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				if r.URL.RawQuery != "" || r.Header.Get("Cookie") != "" || r.Header.Get("Authorization") != "" || r.Header.Get("Sec-Fetch-Dest") != "empty" {
					t.Error("probe leaked request context or used document navigation")
				}
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(status)
			}))
			defer server.Close()
			p := New()
			for range 2 {
				if got := p.Available(context.Background(), server.URL+"/page?login_challenge=private"); got != (status == 200) {
					t.Fatalf("available=%v status=%d", got, status)
				}
			}
			if requests.Load() != 1 {
				t.Fatalf("cache did not reuse result: %d", requests.Load())
			}
		})
	}
}

func TestProbeRedirectAndFallbackToGet(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/page", 302)
			return
		}
		if r.Method == "HEAD" {
			w.WriteHeader(405)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(200)
	}))
	defer server.Close()
	if !New().Available(context.Background(), server.URL+"/start") {
		t.Fatal("same-origin redirect and GET fallback failed")
	}
}

func TestProbeRejectsExternalRedirectAndRecovers(t *testing.T) {
	var status atomic.Int32
	status.Store(404)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/external" {
			http.Redirect(w, r, "http://127.0.0.1:1/private", 302)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(int(status.Load()))
	}))
	defer server.Close()
	p := New()
	if p.Available(context.Background(), server.URL+"/external") {
		t.Fatal("external redirect followed")
	}
	if p.Available(context.Background(), server.URL+"/page") {
		t.Fatal("missing page accepted")
	}
	status.Store(200)
	p.expires = time.Now().Add(-time.Second)
	if !p.Available(context.Background(), server.URL+"/page") {
		t.Fatal("page did not recover after cache expiration")
	}
}

func TestProbeTimeoutAndNonHTML(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/slow" {
			<-r.Context().Done()
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(200)
	}))
	defer server.Close()
	p := New()
	p.client.Timeout = 20 * time.Millisecond
	if p.Available(context.Background(), server.URL+"/slow") || p.Available(context.Background(), server.URL+"/json") {
		t.Fatal("unavailable page accepted")
	}
}
