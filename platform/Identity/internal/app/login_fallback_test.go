package app

import (
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/antu58/paico/platform/Identity/internal/pageprobe"
)

func TestLoginPageFallbackPreservesChallenge(t *testing.T) {
	for _, status := range []int{200, 404, 503} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			page := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.RawQuery != "" {
					t.Error("login challenge sent in probe")
				}
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(status)
			}))
			defer page.Close()
			a := &App{config: Config{LoginFrontendURL: page.URL + "/custom", DefaultLoginFrontendURL: "https://identity.example.com/login/default/", ProjectName: "Test"}, loginPageProbe: pageprobe.New()}
			r := httptest.NewRequest("GET", "https://identity.example.com/oauth2/authorize", nil)
			w := httptest.NewRecorder()
			if !a.redirectToLoginFrontend(w, r, "login", url.Values{"login_challenge": {"challenge"}, "restart_url": {"https://identity.example.com/oauth2/authorize?client_id=test"}}) {
				t.Fatal("no redirect")
			}
			target, err := url.Parse(w.Header().Get("Location"))
			if err != nil {
				t.Fatal(err)
			}
			if w.Code != 302 || target.Query().Get("login_challenge") != "challenge" || target.Query().Get("mode") != "login" {
				t.Fatalf("lost login context: %d %s", w.Code, target)
			}
			if status == 200 && target.Host != rHost(page.URL) {
				t.Fatalf("healthy custom page ignored: %s", target)
			}
			if status != 200 && (target.Host != "identity.example.com" || target.Path != "/login/default/") {
				t.Fatalf("default page not selected: %s", target)
			}
		})
	}
}
func rHost(raw string) string { u, _ := url.Parse(raw); return u.Host }
