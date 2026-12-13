package gateway

import (
	"net/http/httptest"
	"net/url"
	"testing"
)

func TestWebSameSiteBoundary(t *testing.T) {
	for _, item := range []struct {
		a, b    string
		allowed bool
	}{
		{"http://127.0.0.1:18130/", "http://127.0.0.1:18131", true},
		{"https://console.example.com/", "https://api.example.com", true},
		{"https://tenant-a.github.io/", "https://tenant-b.github.io", false},
		{"https://console.example.com/", "http://api.example.com", false},
		{"https://console.other.com/", "https://api.example.com", false},
		{"http://127.0.0.1/", "http://127.0.0.2", false},
	} {
		a, _ := url.Parse(item.a)
		b, _ := url.Parse(item.b)
		if sameWebSite(a, b) != item.allowed {
			t.Fatalf("same site mismatch: %s %s", item.a, item.b)
		}
	}
}

func TestCookieCORSIsBoundToApplication(t *testing.T) {
	frontend, _ := url.Parse("http://127.0.0.1:18130/console/")
	app := webApp{ID: "console", frontend: frontend}
	wa := &webAccess{cfg: webAccessConfig{PublicOrigin: "http://127.0.0.1:18131"}}
	request := httptest.NewRequest("OPTIONS", "http://127.0.0.1:18131/_web/console/logout", nil)
	request.Header.Set("Origin", "http://127.0.0.1:18130")
	request.Header.Set("Access-Control-Request-Method", "POST")
	request.Header.Set("Access-Control-Request-Headers", "x-csrf-token")
	response := httptest.NewRecorder()
	if !wa.cookieCORS(response, request, app, "logout") || response.Code != 204 || response.Header().Get("Access-Control-Allow-Credentials") != "true" {
		t.Fatal("registered frontend preflight failed")
	}
	request.Header.Set("Access-Control-Request-Headers", "authorization")
	response = httptest.NewRecorder()
	wa.cookieCORS(response, request, app, "logout")
	if response.Code != 403 {
		t.Fatal("unexpected request header accepted")
	}
	request.Header.Set("Origin", "http://127.0.0.1:19999")
	response = httptest.NewRecorder()
	wa.cookieCORS(response, request, app, "session")
	if response.Code != 403 || response.Header().Get("Access-Control-Allow-Origin") != "" {
		t.Fatal("unregistered same-site origin accepted")
	}
}
