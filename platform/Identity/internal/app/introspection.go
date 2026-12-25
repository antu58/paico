package app

import (
	"net/http"
	"slices"
	"strings"
	"time"
)

func (a *App) handleIntrospection(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxRequestBodyBytes)
	if err := r.ParseForm(); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "invalid form")
		return
	}
	if err := rejectDuplicateParameters(r.PostForm); err != nil {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", err.Error())
		return
	}
	resourceServer, credentialID, ok := a.authenticatedClientWithCredential(w, r)
	if !ok {
		return
	}
	if clientRole(resourceServer) != clientRoleResource || credentialID == "" {
		writeOAuthError(w, http.StatusUnauthorized, "invalid_client", "dedicated resource_server client authentication is required")
		return
	}
	tokenText := strings.TrimSpace(r.PostForm.Get("token"))
	if tokenText == "" {
		writeOAuthError(w, http.StatusBadRequest, "invalid_request", "token is required")
		return
	}
	principal, err := a.authenticateAccessTokenPrincipal(tokenText, time.Now())
	if err != nil || !slices.Contains(resourceServer.IntrospectionResources, principal.Token.Audience) {
		writeJSON(w, http.StatusOK, map[string]bool{"active": false})
		return
	}
	token := principal.Token
	claims := principal.Claims
	response := map[string]any{
		"active": true, "scope": strings.Join(token.Scope, " "), "client_id": token.ClientID,
		"token_type": "Bearer", "sub": claims["sub"], "aud": claims["aud"], "iss": claims["iss"],
		"exp": claims["exp"], "iat": claims["iat"], "nbf": claims["nbf"], "jti": claims["jti"],
		"principal_type": principalType(token),
	}
	// Use the verified credential record, never the absence of a session ID.
	switch token.CredentialType {
	case personalAccessTokenCredentialType:
		response["credential_type"] = "pat"
	case oauthClientCredentialType:
		response["credential_type"] = "client_credentials"
	case "":
		response["credential_type"] = "interactive"
		if token.SessionFamilyID != "" {
			response["sid"] = token.SessionFamilyID
		}
		if token.BrowserSessionID != "" {
			response["browser_session_id"] = token.BrowserSessionID
		}
	}
	if principalType(token) == "user" && principal.HasUser {
		if slices.Contains(token.Scope, "profile") && strings.TrimSpace(principal.User.Name) != "" {
			response["name"] = principal.User.Name
		}
		if slices.Contains(token.Scope, scopeAdminRead) {
			response["is_admin"] = principal.User.IsAdmin
		}
	} else if principalType(token) == "workload" && principal.HasWorkload {
		response["workload_id"] = principal.Workload.ID
	}
	writeJSON(w, http.StatusOK, response)
}
