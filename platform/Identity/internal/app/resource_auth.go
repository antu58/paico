package app

import (
	"errors"
	"net/http"
	"slices"
	"strings"
)

const (
	scopeAccountRead  = "account:read"
	scopeAccountWrite = "account:write"
	scopeAdminRead    = "admin:read"
	scopeAdminWrite   = "admin:write"
)

var identityResourceScopes = []string{
	scopeAccountRead,
	scopeAccountWrite,
	scopeAdminRead,
	scopeAdminWrite,
}

func (a *App) requireUserAccess(w http.ResponseWriter, r *http.Request, scope string) (User, AccessToken, bool) {
	w.Header().Set("Cache-Control", "no-store")
	principal, err := a.authenticatedUserPrincipal(r)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": err.Error()})
		return User{}, AccessToken{}, false
	}
	if err := a.accountAccessAllowed(principal, scope); err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		return User{}, AccessToken{}, false
	}
	return principal.User, principal.Token, true
}

func (a *App) accountCenterResource() string {
	return strings.TrimRight(a.config.Issuer, "/") + "/api/me"
}

func (a *App) accountAccessAllowed(p authenticatedAccessTokenPrincipal, scope string) error {
	if p.Client.ID == a.config.AccountFrontendClientID {
		return a.accountFrontendAccessAllowed(p.Token, scope)
	}
	if !p.Client.AccountCenterSelfService || clientRole(p.Client) != clientRoleInteractive ||
		p.Token.SessionFamilyID == "" || p.Token.CredentialType != "" {
		return errors.New("access token client is not allowed for account self-service")
	}
	if p.Token.Audience != p.Client.ID && p.Token.Audience != a.accountCenterResource() {
		return errors.New("access token audience is not allowed for this API")
	}
	if !isAccountScope(scope) || !slices.Contains(p.Client.AllowedScopes, scope) || !slices.Contains(p.Token.Scope, scope) {
		return errors.New("access token scope is not allowed for this action")
	}
	return nil
}

func isAccountScope(scope string) bool {
	return scope == scopeAccountRead || scope == scopeAccountWrite
}

func (a *App) accountFrontendAccessAllowed(token AccessToken, scope string) error {
	if token.ClientID != a.config.AccountFrontendClientID || token.Audience != token.ClientID {
		return errors.New("access token audience is not allowed for this API")
	}
	if strings.TrimSpace(scope) != "" && !slices.Contains(token.Scope, scope) {
		return errors.New("access token scope is not allowed for this action")
	}
	return nil
}

func accessTokenAllowsUserInfo(token AccessToken) error {
	if token.Audience != token.ClientID {
		return errors.New("access token audience is not allowed for userinfo")
	}
	return nil
}

func scopesAllowedForUser(user User, scopes []string) []string {
	allowed := make([]string, 0, len(scopes))
	for _, scope := range scopes {
		switch scope {
		case scopeAdminRead, scopeAdminWrite:
			if user.IsAdmin {
				allowed = append(allowed, scope)
			}
		default:
			allowed = append(allowed, scope)
		}
	}
	return allowed
}

func adminScopeForRequest(r *http.Request) string {
	if r.Method == http.MethodGet {
		return scopeAdminRead
	}
	return scopeAdminWrite
}
