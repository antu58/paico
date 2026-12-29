package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type createClientRequest struct {
	ClientRole                string   `json:"client_role"`
	ClientID                  string   `json:"client_id"`
	Name                      string   `json:"name"`
	WorkloadID                string   `json:"workload_id"`
	RedirectURIs              []string `json:"redirect_uris"`
	AllowedScopes             []string `json:"allowed_scopes"`
	GrantTypes                []string `json:"grant_types"`
	AllowedResources          []string `json:"allowed_resources"`
	IntrospectionResources    []string `json:"introspection_resources"`
	AllowedLoginWays          []string `json:"allowed_login_ways"`
	DefaultIdentityProvider   string   `json:"default_identity_provider"`
	TokenEndpointAuthMethods  []string `json:"token_endpoint_auth_methods"`
	SessionIdleTimeoutSeconds int      `json:"session_idle_timeout_seconds"`
	AccountCenterSelfService  bool     `json:"allow_account_center_self_service"`
	Disabled                  bool     `json:"disabled"`
}

type clientResponse struct {
	ClientID                  string                         `json:"client_id"`
	ClientSecret              string                         `json:"client_secret,omitempty"`
	ClientType                string                         `json:"client_type"`
	ClientRole                string                         `json:"client_role"`
	HasClientSecret           bool                           `json:"has_client_secret"`
	Name                      string                         `json:"name"`
	WorkloadID                string                         `json:"workload_id,omitempty"`
	RedirectURIs              []string                       `json:"redirect_uris"`
	AllowedScopes             []string                       `json:"allowed_scopes"`
	GrantTypes                []string                       `json:"grant_types"`
	AllowedResources          []string                       `json:"allowed_resources"`
	IntrospectionResources    []string                       `json:"introspection_resources"`
	AllowedLoginWays          []string                       `json:"allowed_login_ways"`
	DefaultIdentityProvider   string                         `json:"default_identity_provider,omitempty"`
	TokenEndpointAuthMethods  []string                       `json:"token_endpoint_auth_methods"`
	SessionIdleTimeoutSeconds int                            `json:"session_idle_timeout_seconds"`
	AccountCenterSelfService  bool                           `json:"allow_account_center_self_service"`
	Disabled                  bool                           `json:"disabled"`
	CreatedAt                 time.Time                      `json:"created_at"`
	UpdatedAt                 time.Time                      `json:"updated_at"`
	InitialCredential         *oauthClientCredentialResponse `json:"initial_credential,omitempty"`
}

const (
	clientAuthMethodBasic  = "client_secret_basic"
	clientAuthMethodPost   = "client_secret_post"
	clientAuthMethodNone   = "none"
	grantAuthorizationCode = "authorization_code"
	grantRefreshToken      = "refresh_token"
	grantClientCredentials = "client_credentials"
	clientRoleInteractive  = "interactive"
	clientRoleWorkload     = "workload"
	clientRoleResource     = "resource_server"

	defaultAdminClientsLimit = 50
	maxAdminClientsLimit     = 500
)

var defaultTokenEndpointAuthMethods = []string{clientAuthMethodBasic, clientAuthMethodPost}
var defaultInteractiveGrantTypes = []string{grantAuthorizationCode, grantRefreshToken, personalAccessTokenGrantType}

func normalizeGrantTypes(values []string, role string) ([]string, error) {
	values = dedupeTrimmed(values)
	if role == clientRoleResource {
		if len(values) != 0 {
			return nil, errors.New("resource_server client must not request OAuth grant types")
		}
		return []string{}, nil
	}
	if len(values) == 0 {
		return nil, errors.New("grant_types is required")
	}
	for _, value := range values {
		switch value {
		case grantClientCredentials:
			if role != clientRoleWorkload {
				return nil, errors.New("client_credentials requires workload_id")
			}
		case grantAuthorizationCode, grantRefreshToken, personalAccessTokenGrantType:
			if role == clientRoleWorkload {
				return nil, errors.New("workload client only supports client_credentials")
			}
		default:
			return nil, errors.New("unsupported grant_type: " + value)
		}
	}
	if role == clientRoleWorkload && (len(values) != 1 || values[0] != grantClientCredentials) {
		return nil, errors.New("workload client grant_types must contain only client_credentials")
	}
	return values, nil
}

func normalizeResourceURIs(values []string, requireHTTPS bool) ([]string, error) {
	values = dedupeTrimmed(values)
	for _, value := range values {
		parsed, err := url.Parse(value)
		if err != nil || !parsed.IsAbs() || parsed.Host == "" {
			return nil, errors.New("resource must be an absolute URI with host")
		}
		if parsed.User != nil || parsed.Fragment != "" || parsed.RawQuery != "" {
			return nil, errors.New("resource must not contain userinfo, query, or fragment")
		}
		if parsed.Scheme != "https" && (requireHTTPS || parsed.Scheme != "http" || !isLocalRedirectHost(parsed.Hostname())) {
			return nil, errors.New("resource must use https; http is only allowed for localhost in non-production")
		}
	}
	return values, nil
}

func (a *App) handleListClients(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	limit, offset, ok := parseAdminClientsPage(w, r)
	if !ok {
		return
	}
	clients, err := a.store.Clients(limit, offset)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list clients"})
		return
	}
	response := make([]clientResponse, 0, len(clients))
	for _, client := range clients {
		response = append(response, clientToResponse(client, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"clients": response, "limit": limit, "offset": offset})
}

func (a *App) handleCreateClient(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	var request createClientRequest
	if err := decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	client, plainSecret, err := a.clientFromCreateRequest(request, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if _, exists := a.store.Client(client.ID); exists {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "client_id already exists"})
		return
	}
	var initialCredential *oauthClientCredentialResponse
	if clientRole(client) != clientRoleInteractive {
		if clientRole(client) == clientRoleWorkload {
			workload, err := a.store.Workload(client.WorkloadID)
			if err != nil || workload.Disabled {
				writeJSON(w, http.StatusBadRequest, map[string]string{"error": "workload_id is not active"})
				return
			}
		}
		credentialNow := time.Now()
		credentialExpiresAt := credentialNow.Add(defaultClientCredentialDays * 24 * time.Hour)
		credential, plain, err := newOAuthClientCredential(client.ID, "initial", admin.ID, &credentialExpiresAt, credentialNow)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create client credential"})
			return
		}
		if err := a.store.CreateClientWithCredential(client, credential); err != nil {
			if errors.Is(err, ErrClientAlreadyExists) {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "client_id already exists"})
				return
			}
			writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create client"})
			return
		}
		plainSecret = plain
		value := oauthClientCredentialToResponse(credential, plain, time.Now())
		initialCredential = &value
	} else if err := a.store.CreateClient(client); err != nil {
		if errors.Is(err, ErrClientAlreadyExists) {
			writeJSON(w, http.StatusConflict, map[string]string{"error": "client_id already exists"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not create client"})
		return
	}
	response := clientToResponse(client, false)
	response.ClientSecret = plainSecret
	response.InitialCredential = initialCredential
	a.recordAdminAudit(r, admin, "client.create", "client", client.ID, nil, clientToAuditResponse(client))
	writeJSON(w, http.StatusCreated, response)
}

func (a *App) handleGetClient(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	client, ok := a.store.Client(r.PathValue("client_id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "client not found"})
		return
	}
	writeJSON(w, http.StatusOK, clientToResponse(client, false))
}

func (a *App) handleUpdateClient(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	clientID := r.PathValue("client_id")
	var raw map[string]json.RawMessage
	if err := decodeJSONRequest(w, r, &raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := rejectUnknownJSONFields(raw,
		"workload_id", "client_role", "name", "redirect_uris", "allowed_scopes",
		"grant_types", "allowed_resources", "introspection_resources", "allowed_login_ways",
		"default_identity_provider", "token_endpoint_auth_methods", "session_idle_timeout_seconds", "allow_account_center_self_service", "disabled",
	); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	var before Client
	var generatedSecret string
	updated, err := a.store.UpdateClient(clientID, func(client Client) (Client, error) {
		before = client
		next := client
		if _, exists := raw["workload_id"]; exists {
			return Client{}, errors.New("workload_id is immutable; create a new client")
		}
		if _, exists := raw["client_role"]; exists {
			return Client{}, errors.New("client_role is immutable; create a new client")
		}
		role := clientRole(next)
		if value, exists := raw["allow_account_center_self_service"]; exists {
			var enabled *bool
			if err := json.Unmarshal(value, &enabled); err != nil || enabled == nil {
				return Client{}, errors.New("allow_account_center_self_service must be a boolean")
			}
			next.AccountCenterSelfService = *enabled
		}
		if value, exists := raw["session_idle_timeout_seconds"]; exists {
			next.SessionIdleTimeoutSeconds = 0 // null explicitly resets the override.
			if err := json.Unmarshal(value, &next.SessionIdleTimeoutSeconds); err != nil {
				return Client{}, errors.New("invalid session_idle_timeout_seconds")
			}
		}
		if err := validateInteractiveClientPolicy(next.SessionIdleTimeoutSeconds, next.AccountCenterSelfService, role); err != nil {
			return Client{}, err
		}
		if value, exists := raw["name"]; exists {
			if err := json.Unmarshal(value, &next.Name); err != nil {
				return Client{}, errors.New("invalid name")
			}
			next.Name = strings.TrimSpace(next.Name)
		}
		if value, exists := raw["redirect_uris"]; exists {
			if err := json.Unmarshal(value, &next.RedirectURIs); err != nil {
				return Client{}, errors.New("invalid redirect_uris")
			}
			redirectURIs, err := normalizeRedirectURIs(next.RedirectURIs)
			if err != nil {
				return Client{}, err
			}
			next.RedirectURIs = redirectURIs
		}
		if value, exists := raw["allowed_scopes"]; exists {
			if err := json.Unmarshal(value, &next.AllowedScopes); err != nil {
				return Client{}, errors.New("invalid allowed_scopes")
			}
			var scopes []string
			var err error
			if role == clientRoleResource {
				scopes = dedupeTrimmed(next.AllowedScopes)
				if len(scopes) != 0 {
					return Client{}, errors.New("resource_server client must not define allowed_scopes")
				}
			} else {
				scopes, err = normalizeClientScopes(next.AllowedScopes, role == clientRoleWorkload)
			}
			if err != nil {
				return Client{}, err
			}
			next.AllowedScopes = scopes
		}
		if value, exists := raw["grant_types"]; exists {
			if err := json.Unmarshal(value, &next.GrantTypes); err != nil {
				return Client{}, errors.New("invalid grant_types")
			}
			grantTypes, err := normalizeGrantTypes(next.GrantTypes, role)
			if err != nil {
				return Client{}, err
			}
			next.GrantTypes = grantTypes
		}
		if value, exists := raw["allowed_resources"]; exists {
			if err := json.Unmarshal(value, &next.AllowedResources); err != nil {
				return Client{}, errors.New("invalid allowed_resources")
			}
			resources, err := normalizeResourceURIs(next.AllowedResources, a.config.isProduction())
			if err != nil {
				return Client{}, fmt.Errorf("allowed_resources: %w", err)
			}
			next.AllowedResources = resources
		}
		if value, exists := raw["introspection_resources"]; exists {
			if err := json.Unmarshal(value, &next.IntrospectionResources); err != nil {
				return Client{}, errors.New("invalid introspection_resources")
			}
			resources, err := normalizeResourceURIs(next.IntrospectionResources, a.config.isProduction())
			if err != nil {
				return Client{}, fmt.Errorf("introspection_resources: %w", err)
			}
			next.IntrospectionResources = resources
			if role != clientRoleResource && len(resources) != 0 {
				return Client{}, errors.New("introspection_resources is only valid for resource_server clients")
			}
		}
		if value, exists := raw["allowed_login_ways"]; exists {
			if err := json.Unmarshal(value, &next.AllowedLoginWays); err != nil {
				return Client{}, errors.New("invalid allowed_login_ways")
			}
			loginWays, err := normalizeLoginWays(next.AllowedLoginWays)
			if err != nil {
				return Client{}, err
			}
			next.AllowedLoginWays = loginWays
		}
		if value, exists := raw["default_identity_provider"]; exists {
			if err := json.Unmarshal(value, &next.DefaultIdentityProvider); err != nil {
				return Client{}, errors.New("invalid default_identity_provider")
			}
			provider, err := normalizeDefaultIdentityProvider(next.DefaultIdentityProvider)
			if err != nil {
				return Client{}, err
			}
			next.DefaultIdentityProvider = provider
		}
		if role == clientRoleWorkload {
			next.RedirectURIs = []string{}
			next.AllowedLoginWays = []string{}
			next.DefaultIdentityProvider = ""
			if len(next.AllowedResources) == 0 {
				return Client{}, errors.New("workload client requires allowed_resources")
			}
		} else if role == clientRoleResource {
			next.RedirectURIs = []string{}
			next.AllowedScopes = []string{}
			next.AllowedResources = []string{}
			next.GrantTypes = []string{}
			next.AllowedLoginWays = []string{}
			next.DefaultIdentityProvider = ""
			if len(next.IntrospectionResources) == 0 {
				return Client{}, errors.New("resource_server client requires introspection_resources")
			}
		} else if a.config.ExternalProvidersDisabled {
			next.AllowedLoginWays = []string{"self"}
			next.DefaultIdentityProvider = ""
		}
		if value, exists := raw["token_endpoint_auth_methods"]; exists {
			if err := json.Unmarshal(value, &next.TokenEndpointAuthMethods); err != nil {
				return Client{}, errors.New("invalid token_endpoint_auth_methods")
			}
			methods, err := normalizeTokenEndpointAuthMethods(next.TokenEndpointAuthMethods)
			if err != nil {
				return Client{}, err
			}
			next.TokenEndpointAuthMethods = methods
		}
		if role != clientRoleInteractive {
			// Machine clients authenticate only with independently managed
			// oauth_client_credentials. Never create a second secret channel.
			next.Secret = ""
		} else if clientAuthRequiresSecret(next.TokenEndpointAuthMethods) && next.Secret == "" {
			generatedSecret = "ocs_" + randomToken(32)
			next.Secret = generatedSecret
		}
		if !clientAuthRequiresSecret(next.TokenEndpointAuthMethods) {
			if role != clientRoleInteractive {
				return Client{}, errors.New("workload and resource_server clients must use confidential client authentication")
			}
			next.Secret = ""
		}
		if value, exists := raw["disabled"]; exists {
			if err := json.Unmarshal(value, &next.Disabled); err != nil {
				return Client{}, errors.New("invalid disabled")
			}
			if next.Disabled && client.ID == a.config.AccountFrontendClientID {
				return Client{}, errors.New("first-party client cannot be disabled")
			}
		}
		next.UpdatedAt = time.Now()
		return next, nil
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "client not found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	a.recordAdminAudit(r, admin, "client.update", "client", updated.ID, clientToAuditResponse(before), clientToAuditResponse(updated))
	response := clientToResponse(updated, false)
	response.ClientSecret = generatedSecret
	writeJSON(w, http.StatusOK, response)
}

func (a *App) handleDeleteClient(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	clientID := r.PathValue("client_id")
	if clientID == a.config.AccountFrontendClientID {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "first-party client cannot be deleted"})
		return
	}
	deleted, err := a.store.DeleteClient(clientID)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "client not found"})
			return
		}
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not delete client"})
		return
	}
	a.recordAdminAudit(r, admin, "client.delete", "client", deleted.ID, clientToAuditResponse(deleted), nil)
	writeJSON(w, http.StatusOK, map[string]string{"status": "deleted", "client_id": deleted.ID})
}

func (a *App) handleRotateClientSecret(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	plainSecret := "ocs_" + randomToken(32)
	var before Client
	updated, err := a.store.UpdateClient(r.PathValue("client_id"), func(client Client) (Client, error) {
		before = client
		if clientRole(client) != clientRoleInteractive {
			return Client{}, errors.New("machine client credentials are rotated through /credentials")
		}
		if !clientAuthRequiresSecret(client.TokenEndpointAuthMethods) {
			return Client{}, errors.New("public client does not use a client_secret")
		}
		client.Secret = plainSecret
		client.UpdatedAt = time.Now()
		return client, nil
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "client not found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	response := clientToResponse(updated, false)
	response.ClientSecret = plainSecret
	a.recordAdminAudit(r, admin, "client.secret.rotate", "client", updated.ID, clientToAuditResponse(before), clientToAuditResponse(updated))
	writeJSON(w, http.StatusOK, response)
}

func (a *App) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	_, ok := a.requireAdminUser(w, r)
	return ok
}

func (a *App) requireAdminUser(w http.ResponseWriter, r *http.Request) (User, bool) {
	return a.requireOperator(w, r, false)
}
func (a *App) requireSalesOrAdmin(w http.ResponseWriter, r *http.Request) (User, bool) {
	return a.requireOperator(w, r, true)
}
func (a *App) requireOperator(w http.ResponseWriter, r *http.Request, sales bool) (User, bool) {
	user, token, ok := a.requireOperatorBase(w, r, sales)
	if !ok {
		return User{}, false
	}
	if r.Method != http.MethodGet && !token.AdminAutomation && !a.requireRecentAuthentication(w, user, token) {
		return User{}, false
	}
	return user, true
}

func (a *App) requireAdminUserBase(w http.ResponseWriter, r *http.Request) (User, AccessToken, bool) {
	return a.requireOperatorBase(w, r, false)
}
func (a *App) requireOperatorBase(w http.ResponseWriter, r *http.Request, sales bool) (User, AccessToken, bool) {
	if !a.allowRateLimit(w, "admin:ip:"+rateLimitPart(a.requestIP(r)), a.config.AdminRateLimit) {
		return User{}, AccessToken{}, false
	}
	user, token, err := a.authenticatedUser(r)
	scope := adminScopeForRequest(r)
	if err == nil && !user.IsAdmin {
		roles, lookupErr := a.operationsRoles(user, token)
		if lookupErr != nil {
			w.WriteHeader(503)
			return User{}, AccessToken{}, false
		}
		if len(roles) == 0 {
			err = errInactiveAdmin
		} else if !sales || !slices.Contains(roles, "sales") {
			w.WriteHeader(403)
			return User{}, AccessToken{}, false
		}
		scope = scopeAccountRead
		if r.Method != http.MethodGet {
			scope = scopeAccountWrite
		}
	}
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"error": "admin authorization required"})
		return User{}, AccessToken{}, false
	}
	if err := a.accountFrontendAccessAllowed(token, scope); err != nil {
		writeJSON(w, http.StatusForbidden, map[string]string{"error": err.Error()})
		return User{}, AccessToken{}, false
	}
	return user, token, true
}

func (a *App) clientFromCreateRequest(request createClientRequest, now time.Time) (Client, string, error) {
	clientID := strings.TrimSpace(request.ClientID)
	if clientID == "" {
		clientID = "cli_" + randomToken(16)
	}
	if err := validateClientID(clientID); err != nil {
		return Client{}, "", err
	}
	workloadID := strings.TrimSpace(request.WorkloadID)
	role := strings.TrimSpace(request.ClientRole)
	if role == "" {
		if workloadID != "" {
			role = clientRoleWorkload
		} else {
			role = clientRoleInteractive
		}
	}
	if role != clientRoleInteractive && role != clientRoleWorkload && role != clientRoleResource {
		return Client{}, "", errors.New("client_role must be interactive, workload, or resource_server")
	}
	if (role == clientRoleWorkload) != (workloadID != "") {
		return Client{}, "", errors.New("workload client_role requires workload_id and workload_id requires workload client_role")
	}
	var redirectURIs []string
	var err error
	if role == clientRoleInteractive {
		redirectURIs, err = normalizeRedirectURIs(request.RedirectURIs)
		if err != nil {
			return Client{}, "", err
		}
	} else if len(request.RedirectURIs) != 0 {
		return Client{}, "", errors.New("workload and resource_server clients must not define redirect_uris")
	}
	scopes := request.AllowedScopes
	if len(scopes) == 0 && role == clientRoleInteractive {
		scopes = a.config.DefaultScopes
	}
	var normalizedScopes []string
	if role == clientRoleResource {
		normalizedScopes = dedupeTrimmed(scopes)
	} else {
		normalizedScopes, err = normalizeClientScopes(scopes, role == clientRoleWorkload)
		if err != nil {
			return Client{}, "", err
		}
	}
	grantTypes := request.GrantTypes
	if len(grantTypes) == 0 {
		if role == clientRoleInteractive {
			grantTypes = defaultInteractiveGrantTypes
		} else if role == clientRoleWorkload {
			grantTypes = []string{grantClientCredentials}
		}
	}
	grantTypes, err = normalizeGrantTypes(grantTypes, role)
	if err != nil {
		return Client{}, "", err
	}
	resources, err := normalizeResourceURIs(request.AllowedResources, a.config.isProduction())
	if err != nil {
		return Client{}, "", fmt.Errorf("allowed_resources: %w", err)
	}
	introspectionResources, err := normalizeResourceURIs(request.IntrospectionResources, a.config.isProduction())
	if err != nil {
		return Client{}, "", fmt.Errorf("introspection_resources: %w", err)
	}
	if workloadID != "" && len(resources) == 0 {
		return Client{}, "", errors.New("workload client requires allowed_resources")
	}
	if role == clientRoleResource {
		if len(introspectionResources) == 0 {
			return Client{}, "", errors.New("resource_server client requires introspection_resources")
		}
		if len(normalizedScopes) != 0 || len(resources) != 0 || len(request.AllowedLoginWays) != 0 || strings.TrimSpace(request.DefaultIdentityProvider) != "" {
			return Client{}, "", errors.New("resource_server client only accepts introspection_resources and confidential authentication metadata")
		}
	} else if len(introspectionResources) != 0 {
		return Client{}, "", errors.New("introspection_resources is only valid for resource_server clients")
	}
	loginWays := request.AllowedLoginWays
	if len(loginWays) == 0 && role == clientRoleInteractive {
		loginWays = defaultFirstPartyLoginWays()
	}
	var normalizedLoginWays []string
	if role == clientRoleInteractive {
		normalizedLoginWays, err = normalizeLoginWays(loginWays)
		if err != nil {
			return Client{}, "", err
		}
	}
	defaultProvider, err := normalizeDefaultIdentityProvider(request.DefaultIdentityProvider)
	if err != nil {
		return Client{}, "", err
	}
	if role != clientRoleInteractive {
		normalizedLoginWays = []string{}
		defaultProvider = ""
	} else if a.config.ExternalProvidersDisabled {
		normalizedLoginWays = []string{"self"}
		defaultProvider = ""
	}
	authMethods := request.TokenEndpointAuthMethods
	if len(authMethods) == 0 {
		authMethods = defaultTokenEndpointAuthMethods
	}
	normalizedAuthMethods, err := normalizeTokenEndpointAuthMethods(authMethods)
	if err != nil {
		return Client{}, "", err
	}
	var plainSecret, storedSecret string
	if role != clientRoleInteractive && !clientAuthRequiresSecret(normalizedAuthMethods) {
		return Client{}, "", errors.New("workload and resource_server clients must use confidential client authentication")
	}
	if clientAuthRequiresSecret(normalizedAuthMethods) && role == clientRoleInteractive {
		plainSecret = "ocs_" + randomToken(32)
		storedSecret, err = hashClientSecret(plainSecret)
		if err != nil {
			return Client{}, "", err
		}
	}
	if err := validateInteractiveClientPolicy(request.SessionIdleTimeoutSeconds, request.AccountCenterSelfService, role); err != nil {
		return Client{}, "", err
	}
	return Client{
		SessionIdleTimeoutSeconds: request.SessionIdleTimeoutSeconds,
		AccountCenterSelfService:  request.AccountCenterSelfService,
		ID:                        clientID,
		Secret:                    storedSecret,
		Name:                      strings.TrimSpace(request.Name),
		WorkloadID:                workloadID,
		RedirectURIs:              redirectURIs,
		AllowedScopes:             normalizedScopes,
		GrantTypes:                grantTypes,
		AllowedResources:          resources,
		IntrospectionResources:    introspectionResources,
		AllowedLoginWays:          normalizedLoginWays,
		DefaultIdentityProvider:   defaultProvider,
		TokenEndpointAuthMethods:  normalizedAuthMethods,
		Disabled:                  request.Disabled,
		CreatedAt:                 now,
		UpdatedAt:                 now,
	}, plainSecret, nil
}

func clientToResponse(client Client, includeSecret bool) clientResponse {
	clientType := "public"
	if clientAuthRequiresSecret(client.TokenEndpointAuthMethods) {
		clientType = "confidential"
	}
	response := clientResponse{
		SessionIdleTimeoutSeconds: client.SessionIdleTimeoutSeconds,
		AccountCenterSelfService:  client.AccountCenterSelfService,
		ClientID:                  client.ID,
		ClientType:                clientType,
		ClientRole:                clientRole(client),
		HasClientSecret:           client.Secret != "",
		Name:                      client.Name,
		WorkloadID:                client.WorkloadID,
		RedirectURIs:              append([]string(nil), client.RedirectURIs...),
		AllowedScopes:             append([]string(nil), client.AllowedScopes...),
		GrantTypes:                append([]string(nil), client.GrantTypes...),
		AllowedResources:          append([]string(nil), client.AllowedResources...),
		IntrospectionResources:    append([]string(nil), client.IntrospectionResources...),
		AllowedLoginWays:          append([]string(nil), client.AllowedLoginWays...),
		DefaultIdentityProvider:   client.DefaultIdentityProvider,
		TokenEndpointAuthMethods:  append([]string(nil), client.TokenEndpointAuthMethods...),
		Disabled:                  client.Disabled,
		CreatedAt:                 client.CreatedAt,
		UpdatedAt:                 client.UpdatedAt,
	}
	if includeSecret {
		response.ClientSecret = client.Secret
	}
	return response
}

func clientRole(client Client) string {
	if client.WorkloadID != "" {
		return clientRoleWorkload
	}
	if len(client.GrantTypes) == 0 && len(client.IntrospectionResources) > 0 {
		return clientRoleResource
	}
	return clientRoleInteractive
}

func clientToAuditResponse(client Client) clientResponse {
	return clientToResponse(client, false)
}

func normalizeDefaultIdentityProvider(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return "", nil
	}
	if err := validateClientID(value); err != nil {
		return "", errors.New("default_identity_provider can only contain letters, numbers, hyphen, and underscore")
	}
	return value, nil
}

func validateClientID(clientID string) error {
	clientID = strings.TrimSpace(clientID)
	if clientID == "" {
		return errors.New("client_id is required")
	}
	for _, char := range clientID {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || char == '-' || char == '_' {
			continue
		}
		return errors.New("client_id can only contain letters, numbers, hyphen, and underscore")
	}
	return nil
}

func parseAdminClientsPage(w http.ResponseWriter, r *http.Request) (int, int, bool) {
	limit := defaultAdminClientsLimit
	offset := 0
	var err error
	if value := strings.TrimSpace(r.URL.Query().Get("limit")); value != "" {
		limit, err = strconv.Atoi(value)
		if err != nil || limit < 1 || limit > maxAdminClientsLimit {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be between 1 and 500"})
			return 0, 0, false
		}
	}
	if value := strings.TrimSpace(r.URL.Query().Get("offset")); value != "" {
		offset, err = strconv.Atoi(value)
		if err != nil || offset < 0 {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "offset must be a non-negative integer"})
			return 0, 0, false
		}
	}
	return limit, offset, true
}

func normalizeRedirectURIs(values []string) ([]string, error) {
	redirects := dedupeTrimmed(values)
	if len(redirects) == 0 {
		return nil, errors.New("redirect_uris is required")
	}
	for _, value := range redirects {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Scheme == "" || parsed.Fragment != "" || parsed.User != nil {
			return nil, errors.New("redirect_uri must be an absolute URI without fragment or userinfo")
		}
		switch strings.ToLower(parsed.Scheme) {
		case "https":
			if parsed.Hostname() == "" {
				return nil, errors.New("https redirect_uri must include host")
			}
		case "http":
			if parsed.Hostname() == "" || !isLocalRedirectHost(parsed.Hostname()) {
				return nil, errors.New("http redirect_uri is only allowed for localhost or loopback hosts")
			}
		default:
			if !isNativeRedirectScheme(parsed.Scheme) || parsed.Host != "" || !strings.HasPrefix(parsed.Path, "/") {
				return nil, errors.New("native redirect_uri must use a reverse-domain scheme and an absolute path")
			}
		}
	}
	return redirects, nil
}

func isNativeRedirectScheme(scheme string) bool {
	parts := strings.Split(strings.ToLower(strings.TrimSpace(scheme)), ".")
	return len(parts) >= 3 && parts[0] != "" && parts[1] != "" && parts[2] != ""
}

func isLocalRedirectHost(host string) bool {
	host = strings.TrimSpace(strings.Trim(host, "[]"))
	if strings.EqualFold(host, "localhost") || strings.HasSuffix(strings.ToLower(host), ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func normalizeScopes(values []string) ([]string, error) {
	scopes := dedupeTrimmed(values)
	if len(scopes) == 0 || !slices.Contains(scopes, "openid") {
		return nil, errors.New("allowed_scopes must include openid")
	}
	for _, scope := range scopes {
		if strings.ContainsAny(scope, " \t\r\n") {
			return nil, errors.New("scope must not contain whitespace")
		}
	}
	return scopes, nil
}

func normalizeClientScopes(values []string, workload bool) ([]string, error) {
	if !workload {
		return normalizeScopes(values)
	}
	scopes := dedupeTrimmed(values)
	if len(scopes) == 0 {
		return nil, errors.New("workload allowed_scopes is required")
	}
	for _, scope := range scopes {
		if strings.ContainsAny(scope, " \t\r\n") || scope == "openid" || scope == "offline_access" {
			return nil, errors.New("workload scope must not contain whitespace or user-session scopes")
		}
	}
	return scopes, nil
}

func normalizeLoginWays(values []string) ([]string, error) {
	loginWays := dedupeTrimmed(values)
	if len(loginWays) == 0 {
		return nil, errors.New("allowed_login_ways is required")
	}
	for _, loginWay := range loginWays {
		if err := validateClientID(loginWay); err != nil {
			return nil, errors.New("allowed_login_ways contains invalid provider id or type")
		}
	}
	return loginWays, nil
}

func normalizeTokenEndpointAuthMethods(values []string) ([]string, error) {
	methods := dedupeTrimmed(values)
	if len(methods) == 0 {
		methods = append([]string(nil), defaultTokenEndpointAuthMethods...)
	}
	for _, method := range methods {
		switch method {
		case clientAuthMethodBasic, clientAuthMethodPost, clientAuthMethodNone:
		default:
			return nil, errors.New("unsupported token endpoint auth method: " + method)
		}
	}
	if slices.Contains(methods, clientAuthMethodNone) && len(methods) != 1 {
		return nil, errors.New("token endpoint auth method none cannot be combined with confidential client methods")
	}
	return methods, nil
}

func clientAuthRequiresSecret(methods []string) bool {
	return slices.Contains(methods, clientAuthMethodBasic) || slices.Contains(methods, clientAuthMethodPost)
}

func dedupeTrimmed(values []string) []string {
	seen := make(map[string]struct{}, len(values))
	result := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		if _, exists := seen[value]; exists {
			continue
		}
		seen[value] = struct{}{}
		result = append(result, value)
	}
	return result
}

func validateInteractiveClientPolicy(seconds int, accountCenter bool, role string) error {
	if accountCenter && role != clientRoleInteractive {
		return errors.New("allow_account_center_self_service is only valid for interactive clients")
	}
	return validateSessionIdleTimeout(seconds, role)
}

// Zero inherits the existing deployment policy. Independent sessions are only
// meaningful for interactive clients; machine credentials have their own TTLs.
func validateSessionIdleTimeout(seconds int, role string) error {
	if seconds == 0 {
		return nil
	}
	if role != clientRoleInteractive {
		return errors.New("session_idle_timeout_seconds is only valid for interactive clients")
	}
	if seconds < 60 || seconds > 365*24*60*60 {
		return errors.New("session_idle_timeout_seconds must be 0 (inherit) or between 60 and 31536000")
	}
	return nil
}
