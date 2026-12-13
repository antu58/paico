package app

import (
	"encoding/json"
	"net/http"
	"net/url"
	"testing"
)

func TestAuthorizeWithoutFrontendKeepsJSONProtocol(t *testing.T) {
	_, server, _ := newTestServer(t, Config{Issuer: "http://identity.test"})
	values := url.Values{
		"response_type": {"code"}, "client_id": {testClientID},
		"redirect_uri": {testClientRedirectURI}, "scope": {"openid profile"},
		"identity_provider": {"self"}, "code_challenge": {pkceS256Challenge(testCodeVerifier)},
		"code_challenge_method": {pkceMethodS256},
	}
	for _, accept := range []string{"text/html", "application/json"} {
		t.Run(accept, func(t *testing.T) {
			request, _ := http.NewRequest(http.MethodGet, server.URL+"/oauth2/authorize?"+values.Encode(), nil)
			request.Header.Set("Accept", accept)
			response, err := http.DefaultClient.Do(request)
			if err != nil {
				t.Fatal(err)
			}
			defer response.Body.Close()
			var body map[string]any
			if err := json.NewDecoder(response.Body).Decode(&body); err != nil {
				t.Fatal(err)
			}
			if accept == "text/html" {
				if response.StatusCode != http.StatusServiceUnavailable || body["error"] != "temporarily_unavailable" || response.Header.Get("Location") != "" {
					t.Fatalf("unconfigured UI must fail explicitly: status=%d body=%v", response.StatusCode, body)
				}
			} else if response.StatusCode != http.StatusOK || body["login_challenge"] == nil || body["login_challenge"] == "" {
				t.Fatalf("JSON clients still need the login challenge: status=%d", response.StatusCode)
			}
		})
	}
}
