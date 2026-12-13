package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadNotFoundPageFromEnvironment(t *testing.T) {
	path := filepath.Join(t.TempDir(), "gateway.yaml")
	err := os.WriteFile(path, []byte(`
server:
  not_found_page_url: https://pages.example.com/default.html
security:
  allowed_upstream_dns_suffixes: [orders]
system_routes:
  - service: orders
    hosts: [orders.api.test]
    upstreams: [http://orders:8080]
    auth_mode: disabled
`), 0600)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value string
		valid bool
	}{
		{"https://pages.example.com/404.html", true}, {"http://localhost:8080/404.html", true}, {"", true},
		{"javascript:alert(1)", false}, {"//pages.example.com/404", false}, {"https://user:password@pages.example.com/404", false},
		{"https://pages.example.com/404?target=x", false}, {"https://pages.example.com/404#x", false}, {"https://pages.example.com/a/../404", false},
	} {
		t.Run(tc.value, func(t *testing.T) {
			t.Setenv("GATEWAY_NOT_FOUND_PAGE_URL", tc.value)
			cfg, err := Load(path)
			if tc.valid {
				if err != nil || cfg.Server.NotFoundPageURL != tc.value {
					t.Fatalf("config=%q err=%v", cfg.Server.NotFoundPageURL, err)
				}
			} else if err == nil {
				t.Fatal("unsafe URL accepted")
			}
		})
	}
	cfg := Config{Security: SecurityConfig{RequireBackendTLS: true}, Server: ServerConfig{NotFoundPageURL: "http://pages.example.com/404"}}
	if cfg.ValidateEnvironment("production") == nil {
		t.Fatal("production allowed HTTP page")
	}
}
