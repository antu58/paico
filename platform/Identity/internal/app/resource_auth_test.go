package app

import "testing"

func TestAccessTokenAllowsUserInfoRequiresClientAudience(t *testing.T) {
	tests := []struct {
		name    string
		token   AccessToken
		wantErr bool
	}{
		{
			name:  "client audience",
			token: AccessToken{ClientID: "client", Audience: "client"},
		},
		{
			name:    "different audience",
			token:   AccessToken{ClientID: "client", Audience: "other"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := accessTokenAllowsUserInfo(tt.token)
			if tt.wantErr && err == nil {
				t.Fatal("expected error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}

func TestAccessTokenAllowsAdminAPIRequiresAccountClientAndScope(t *testing.T) {
	identity := &App{config: Config{AccountFrontendClientID: "account-client"}}
	tests := []struct {
		name    string
		token   AccessToken
		wantErr bool
	}{
		{
			name:  "account client",
			token: AccessToken{ClientID: "account-client", Audience: "account-client", Scope: []string{scopeAdminRead}},
		},
		{
			name:    "missing admin scope",
			token:   AccessToken{ClientID: "account-client", Audience: "account-client", Scope: []string{scopeAccountRead}},
			wantErr: true,
		},
		{
			name:    "different client",
			token:   AccessToken{ClientID: "business-client", Audience: "business-client", Scope: []string{scopeAdminRead}},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := identity.accountFrontendAccessAllowed(tt.token, scopeAdminRead)
			if tt.wantErr && err == nil {
				t.Fatal("expected error")
			}
			if !tt.wantErr && err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
		})
	}
}
