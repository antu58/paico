package app

import (
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"
)

func TestNormalizeRedirectURIsSupportsNativeAppSchemes(t *testing.T) {
	redirects, err := normalizeRedirectURIs([]string{
		"com.example.app:/oauth2redirect",
		"https://app.example.com/oauth/callback",
		"http://127.0.0.1:49152/callback",
	})
	if err != nil {
		t.Fatalf("normalize redirect URIs: %v", err)
	}
	if len(redirects) != 3 {
		t.Fatalf("redirect count = %d, want 3", len(redirects))
	}
}

func TestNormalizeRedirectURIsRejectsUnsafeHTTPAndFragments(t *testing.T) {
	if _, err := normalizeRedirectURIs([]string{"http://example.com/callback"}); err == nil {
		t.Fatal("expected non-local http redirect_uri to be rejected")
	}
	if _, err := normalizeRedirectURIs([]string{"com.example.app:/oauth2redirect#fragment"}); err == nil {
		t.Fatal("expected redirect_uri fragment to be rejected")
	}
	if _, err := normalizeRedirectURIs([]string{"myapp:/oauth2redirect"}); err == nil {
		t.Fatal("expected non-reverse-domain native redirect_uri scheme to be rejected")
	}
}

func TestClientCredentialsSupportsNoneAuthMethod(t *testing.T) {
	request := httptest.NewRequest("POST", "/oauth2/token", strings.NewReader(url.Values{
		"client_id": {"mobile-client"},
	}.Encode()))
	request.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if err := request.ParseForm(); err != nil {
		t.Fatalf("parse form: %v", err)
	}

	clientID, secret, method, err := clientCredentials(request)
	if err != nil {
		t.Fatalf("client credentials: %v", err)
	}
	if clientID != "mobile-client" || secret != "" || method != clientAuthMethodNone {
		t.Fatalf("credentials = %q/%q/%q, want mobile-client/<empty>/none", clientID, secret, method)
	}
}

func TestClientFromCreateRequestPublicClientReturnsNoSecret(t *testing.T) {
	app := &App{config: Config{DefaultScopes: []string{"openid", "profile", "email"}}}

	client, plainSecret, err := app.clientFromCreateRequest(createClientRequest{
		ClientID:                 "mobile-client",
		Name:                     "Mobile client",
		RedirectURIs:             []string{"com.example.app:/oauth2redirect"},
		AllowedScopes:            []string{"openid", "profile", "email"},
		AllowedLoginWays:         []string{"self", "google"},
		TokenEndpointAuthMethods: []string{clientAuthMethodNone},
	}, time.Now())
	if err != nil {
		t.Fatalf("create public client: %v", err)
	}
	if plainSecret != "" || client.Secret != "" {
		t.Fatalf("public client secret = %q/%q, want empty", plainSecret, client.Secret)
	}
}

func TestExternalProvidersDisabledClientOnlyAllowsSelfLogin(t *testing.T) {
	app := &App{config: Config{
		ExternalProvidersDisabled: true,
		DefaultScopes:             []string{"openid", "profile", "email"},
	}}

	client, _, err := app.clientFromCreateRequest(createClientRequest{
		ClientID:                 "private-client",
		Name:                     "Private client",
		RedirectURIs:             []string{"https://private.example.com/callback"},
		AllowedScopes:            []string{"openid", "profile", "email"},
		AllowedLoginWays:         []string{"self", "company-a", "google"},
		DefaultIdentityProvider:  "company-a",
		TokenEndpointAuthMethods: []string{clientAuthMethodNone},
	}, time.Now())
	if err != nil {
		t.Fatalf("create private client: %v", err)
	}
	if len(client.AllowedLoginWays) != 1 || client.AllowedLoginWays[0] != "self" {
		t.Fatalf("private client login ways = %#v, want self only", client.AllowedLoginWays)
	}
	if client.DefaultIdentityProvider != "" {
		t.Fatalf("private client default provider = %q, want empty", client.DefaultIdentityProvider)
	}
}
