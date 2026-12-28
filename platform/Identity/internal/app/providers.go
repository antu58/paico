package app

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

type createIdentityProviderRequest struct {
	ProviderID            string            `json:"provider_id"`
	Type                  string            `json:"type"`
	Name                  string            `json:"name"`
	Issuer                string            `json:"issuer"`
	AuthorizationEndpoint string            `json:"authorization_endpoint"`
	TokenEndpoint         string            `json:"token_endpoint"`
	JWKSURI               string            `json:"jwks_uri"`
	UserInfoEndpoint      string            `json:"userinfo_endpoint"`
	UpstreamClientID      string            `json:"upstream_client_id"`
	UpstreamClientSecret  string            `json:"upstream_client_secret"`
	Scopes                []string          `json:"scopes"`
	Config                map[string]string `json:"config"`
	SecretConfig          map[string]string `json:"secret_config"`
	Enabled               *bool             `json:"enabled"`
}

type identityProviderResponse struct {
	ProviderID              string            `json:"provider_id"`
	Type                    string            `json:"type"`
	Name                    string            `json:"name"`
	Issuer                  string            `json:"issuer,omitempty"`
	AuthorizationURL        string            `json:"authorization_url,omitempty"`
	TokenEndpoint           string            `json:"token_endpoint,omitempty"`
	JWKSURI                 string            `json:"jwks_uri,omitempty"`
	UserInfoEndpoint        string            `json:"userinfo_endpoint,omitempty"`
	UpstreamClientID        string            `json:"upstream_client_id,omitempty"`
	UpstreamClientSecret    string            `json:"upstream_client_secret,omitempty"`
	Scopes                  []string          `json:"scopes"`
	Config                  map[string]string `json:"config,omitempty"`
	SecretConfigKeys        []string          `json:"secret_config_keys,omitempty"`
	HasUpstreamClientSecret bool              `json:"has_upstream_client_secret"`
	CallbackURL             string            `json:"callback_url"`
	Icon                    string            `json:"icon"`
	ButtonVariant           string            `json:"button_variant"`
	SchemaVersion           int               `json:"schema_version"`
	Enabled                 bool              `json:"enabled"`
	CreatedAt               time.Time         `json:"created_at"`
	UpdatedAt               time.Time         `json:"updated_at"`
}

type loginOptionResponse struct {
	ProviderID    string   `json:"provider_id"`
	Type          string   `json:"type"`
	Name          string   `json:"name"`
	AuthorizeURL  string   `json:"authorize_url"`
	LoginMethods  []string `json:"login_methods,omitempty"`
	Icon          string   `json:"icon"`
	ButtonVariant string   `json:"button_variant"`
}

type oidcDiscoveryDocument struct {
	Issuer                string `json:"issuer"`
	AuthorizationEndpoint string `json:"authorization_endpoint"`
	TokenEndpoint         string `json:"token_endpoint"`
	JWKSURI               string `json:"jwks_uri"`
	UserInfoEndpoint      string `json:"userinfo_endpoint"`
}

type identityProviderTestCheck struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Error  string `json:"error,omitempty"`
}

type identityProviderTestResponse struct {
	ProviderID string                      `json:"provider_id"`
	OK         bool                        `json:"ok"`
	Checks     []identityProviderTestCheck `json:"checks"`
}

func (a *App) handleListIdentityProviders(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	if !a.requireIdentityProviderManagement(w) {
		return
	}

	providers, err := a.store.IdentityProviders()
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list identity providers"})
		return
	}
	slices.SortFunc(providers, func(left, right IdentityProvider) int {
		return strings.Compare(left.ID, right.ID)
	})

	response := make([]identityProviderResponse, 0, len(providers))
	for _, provider := range providers {
		response = append(response, a.identityProviderToResponse(provider, false))
	}
	writeJSON(w, http.StatusOK, map[string]any{"identity_providers": response})
}

func (a *App) handleCreateIdentityProvider(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	if !a.requireIdentityProviderManagement(w) {
		return
	}

	var request createIdentityProviderRequest
	if err := decodeJSONRequest(w, r, &request); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	provider, err := a.identityProviderFromCreateRequest(request, time.Now())
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := a.store.CreateIdentityProvider(provider); err != nil {
		writeJSON(w, http.StatusConflict, map[string]string{"error": err.Error()})
		return
	}

	a.recordAdminAudit(r, admin, "identity_provider.create", "identity_provider", provider.ID, nil, a.identityProviderToResponse(provider, false))
	writeJSON(w, http.StatusCreated, a.identityProviderToResponse(provider, true))
}

func (a *App) handleGetIdentityProvider(w http.ResponseWriter, r *http.Request) {
	if !a.requireAdmin(w, r) {
		return
	}
	if !a.requireIdentityProviderManagement(w) {
		return
	}

	provider, ok := a.store.IdentityProvider(r.PathValue("provider_id"))
	if !ok {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "identity provider not found"})
		return
	}
	writeJSON(w, http.StatusOK, a.identityProviderToResponse(provider, false))
}

func (a *App) handleUpdateIdentityProvider(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	if !a.requireIdentityProviderManagement(w) {
		return
	}

	var raw map[string]json.RawMessage
	if err := decodeJSONRequest(w, r, &raw); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	if err := rejectUnknownJSONFields(raw,
		"name", "issuer", "authorization_endpoint", "token_endpoint", "jwks_uri",
		"userinfo_endpoint", "upstream_client_id", "upstream_client_secret", "scopes",
		"config", "secret_config", "enabled",
	); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	var before IdentityProvider
	updated, err := a.store.UpdateIdentityProvider(r.PathValue("provider_id"), func(provider IdentityProvider) (IdentityProvider, error) {
		before = provider
		next := provider
		if err := patchString(raw, "name", &next.Name); err != nil {
			return IdentityProvider{}, err
		}
		if err := patchString(raw, "issuer", &next.Issuer); err != nil {
			return IdentityProvider{}, err
		}
		if err := patchString(raw, "authorization_endpoint", &next.AuthorizationEndpoint); err != nil {
			return IdentityProvider{}, err
		}
		if err := patchString(raw, "token_endpoint", &next.TokenEndpoint); err != nil {
			return IdentityProvider{}, err
		}
		if err := patchString(raw, "jwks_uri", &next.JWKSURI); err != nil {
			return IdentityProvider{}, err
		}
		if err := patchString(raw, "userinfo_endpoint", &next.UserInfoEndpoint); err != nil {
			return IdentityProvider{}, err
		}
		if err := patchString(raw, "upstream_client_id", &next.UpstreamClientID); err != nil {
			return IdentityProvider{}, err
		}
		if err := patchString(raw, "upstream_client_secret", &next.UpstreamClientSecret); err != nil {
			return IdentityProvider{}, err
		}
		if rawScopes, ok := raw["scopes"]; ok {
			if err := json.Unmarshal(rawScopes, &next.Scopes); err != nil {
				return IdentityProvider{}, errors.New("invalid scopes")
			}
			next.Scopes = dedupeTrimmed(next.Scopes)
		}
		if rawConfig, ok := raw["config"]; ok {
			if err := json.Unmarshal(rawConfig, &next.Config); err != nil {
				return IdentityProvider{}, errors.New("invalid config")
			}
		}
		if rawSecretConfig, ok := raw["secret_config"]; ok {
			if err := json.Unmarshal(rawSecretConfig, &next.SecretConfig); err != nil {
				return IdentityProvider{}, errors.New("invalid secret_config")
			}
		}
		if rawEnabled, ok := raw["enabled"]; ok {
			if err := json.Unmarshal(rawEnabled, &next.Enabled); err != nil {
				return IdentityProvider{}, errors.New("invalid enabled")
			}
		}
		if err := a.prepareIdentityProvider(&next); err != nil {
			return IdentityProvider{}, err
		}
		next.UpdatedAt = time.Now()
		return next, nil
	})
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "identity provider not found"})
			return
		}
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	a.recordAdminAudit(r, admin, "identity_provider.update", "identity_provider", updated.ID, a.identityProviderToResponse(before, false), a.identityProviderToResponse(updated, false))
	writeJSON(w, http.StatusOK, a.identityProviderToResponse(updated, false))
}

func (a *App) handleTestIdentityProvider(w http.ResponseWriter, r *http.Request) {
	admin, ok := a.requireAdminUser(w, r)
	if !ok {
		return
	}
	if !a.requireIdentityProviderManagement(w) {
		return
	}

	provider, found := a.store.IdentityProvider(r.PathValue("provider_id"))
	if !found {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "identity provider not found"})
		return
	}
	result := a.testIdentityProvider(provider)
	a.recordAdminAudit(r, admin, "identity_provider.test", "identity_provider", provider.ID, nil, map[string]any{"ok": result.OK})
	status := http.StatusOK
	if !result.OK {
		status = http.StatusBadRequest
	}
	writeJSON(w, status, result)
}

func (a *App) requireIdentityProviderManagement(w http.ResponseWriter) bool {
	if !a.config.ExternalProvidersDisabled {
		return true
	}
	writeJSON(w, http.StatusForbidden, map[string]string{
		"error":             "identity_provider_management_disabled",
		"error_description": "external identity providers are disabled for this deployment",
	})
	return false
}

func (a *App) handleLoginOptions(w http.ResponseWriter, r *http.Request) {
	values := r.URL.Query()
	if err := rejectDuplicateParameters(values); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}
	client, err := a.clientForLoginOptions(values)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": err.Error()})
		return
	}

	scope := strings.TrimSpace(values.Get("scope"))
	if scope == "" {
		scope = strings.Join(a.config.DefaultScopes, " ")
	}

	providers, err := a.availableIdentityProviders(client)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "could not list identity providers"})
		return
	}
	options := make([]loginOptionResponse, 0, len(providers))
	for _, provider := range providers {
		var loginMethods []string
		if provider.Type == "self" {
			loginMethods = []string{"otp"}
		}
		options = append(options, loginOptionResponse{
			ProviderID:    provider.ID,
			Type:          provider.Type,
			Name:          provider.Name,
			AuthorizeURL:  a.identityProviderAuthorizeURL(provider, values, scope),
			LoginMethods:  loginMethods,
			Icon:          providerDisplayIcon(provider.Type),
			ButtonVariant: providerButtonVariant(provider.Type),
		})
	}
	effectiveDefaultProvider := client.DefaultIdentityProvider
	if a.config.ExternalProvidersDisabled && effectiveDefaultProvider != "self" {
		effectiveDefaultProvider = ""
	}

	policy, err := a.registrationPolicy(a.store.db)
	if err != nil {
		registrationUnavailable(w)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, http.StatusOK, map[string]any{
		"registration_mode":         policy.Mode,
		"auto_registration_enabled": policy.Mode == registrationOpen,
		"client_id":                 client.ID,
		"default_identity_provider": effectiveDefaultProvider,
		"login_options":             options,
	})
}

func (a *App) identityProviderFromCreateRequest(request createIdentityProviderRequest, now time.Time) (IdentityProvider, error) {
	providerType := normalizeProviderType(request.Type)
	if providerType == "" {
		return IdentityProvider{}, errors.New("type is required")
	}
	if providerType == "self" {
		return IdentityProvider{}, errors.New("self identity provider is built in")
	}

	providerID := strings.TrimSpace(request.ProviderID)
	if providerID == "" {
		providerID = defaultProviderID(providerType)
	}
	if providerID == "self" {
		return IdentityProvider{}, errors.New("provider_id self is reserved")
	}
	if err := validateClientID(providerID); err != nil {
		return IdentityProvider{}, errors.New("provider_id can only contain letters, numbers, hyphen, and underscore")
	}

	enabled := true
	if request.Enabled != nil {
		enabled = *request.Enabled
	}
	provider := IdentityProvider{
		ID:                    providerID,
		Type:                  providerType,
		Name:                  strings.TrimSpace(request.Name),
		Issuer:                strings.TrimRight(strings.TrimSpace(request.Issuer), "/"),
		AuthorizationEndpoint: strings.TrimSpace(request.AuthorizationEndpoint),
		TokenEndpoint:         strings.TrimSpace(request.TokenEndpoint),
		JWKSURI:               strings.TrimSpace(request.JWKSURI),
		UserInfoEndpoint:      strings.TrimSpace(request.UserInfoEndpoint),
		UpstreamClientID:      strings.TrimSpace(request.UpstreamClientID),
		UpstreamClientSecret:  request.UpstreamClientSecret,
		Scopes:                dedupeTrimmed(request.Scopes),
		Config:                copyStringMap(request.Config),
		SecretConfig:          copyStringMap(request.SecretConfig),
		Enabled:               enabled,
		CreatedAt:             now,
		UpdatedAt:             now,
	}
	if err := a.prepareIdentityProvider(&provider); err != nil {
		return IdentityProvider{}, err
	}
	return provider, nil
}

func normalizeIdentityProvider(provider *IdentityProvider) error {
	provider.Type = normalizeProviderType(provider.Type)
	if provider.Type == "" {
		return errors.New("type is required")
	}
	switch provider.Type {
	case "google", "apple", "oidc", "enterprise_oidc":
	default:
		return errors.New("unsupported identity provider type: " + provider.Type)
	}
	if provider.Name == "" {
		provider.Name = defaultProviderName(provider.Type)
	}
	if len(provider.Scopes) == 0 {
		provider.Scopes = []string{"openid", "profile", "email"}
	}
	provider.Scopes = dedupeTrimmed(provider.Scopes)
	if !slices.Contains(provider.Scopes, "openid") {
		provider.Scopes = append([]string{"openid"}, provider.Scopes...)
	}

	applyKnownProviderDefaults(provider)
	if err := normalizeProviderSpecificConfiguration(provider); err != nil {
		return err
	}

	if provider.UpstreamClientID == "" {
		return errors.New("upstream_client_id is required for external identity provider")
	}

	var err error
	if provider.Issuer, err = validateProviderURL("issuer", provider.Issuer, true, true); err != nil {
		return err
	}
	if provider.AuthorizationEndpoint, err = validateProviderURL("authorization_endpoint", provider.AuthorizationEndpoint, true, false); err != nil {
		return err
	}
	if provider.TokenEndpoint, err = validateProviderURL("token_endpoint", provider.TokenEndpoint, true, false); err != nil {
		return err
	}
	if provider.JWKSURI, err = validateProviderURL("jwks_uri", provider.JWKSURI, true, false); err != nil {
		return err
	}
	if provider.UserInfoEndpoint, err = validateProviderURL("userinfo_endpoint", provider.UserInfoEndpoint, false, false); err != nil {
		return err
	}
	return nil
}

func (a *App) prepareIdentityProvider(provider *IdentityProvider) error {
	provider.Type = normalizeProviderType(provider.Type)
	switch provider.Type {
	case "google", "apple", "oidc", "enterprise_oidc":
	default:
		if provider.Type == "" {
			return errors.New("type is required")
		}
		return errors.New("unsupported identity provider type: " + provider.Type)
	}
	applyKnownProviderDefaults(provider)
	if provider.Type != "google" && provider.Type != "apple" &&
		(provider.AuthorizationEndpoint == "" || provider.TokenEndpoint == "" || provider.JWKSURI == "") {
		if err := a.applyOIDCDiscovery(provider); err != nil {
			return err
		}
	}
	return normalizeIdentityProvider(provider)
}

func (a *App) applyOIDCDiscovery(provider *IdentityProvider) error {
	issuer, err := validateProviderURL("issuer", provider.Issuer, true, true)
	if err != nil {
		return err
	}
	discoveryURL, err := oidcDiscoveryURL(issuer)
	if err != nil {
		return err
	}
	request, err := http.NewRequest(http.MethodGet, discoveryURL, nil)
	if err != nil {
		return err
	}
	request.Header.Set("Accept", "application/json")
	var document oidcDiscoveryDocument
	if err := doExternalJSON(a.httpClient, request, &document, externalRequestOptions{EndpointName: "openid configuration"}); err != nil {
		return errors.New("could not discover upstream OIDC configuration: " + err.Error())
	}
	discoveredIssuer, err := validateProviderURL("issuer", document.Issuer, true, true)
	if err != nil || discoveredIssuer != issuer {
		return errors.New("openid configuration issuer does not match configured issuer")
	}
	provider.Issuer = issuer
	if provider.AuthorizationEndpoint == "" {
		provider.AuthorizationEndpoint = document.AuthorizationEndpoint
	}
	if provider.TokenEndpoint == "" {
		provider.TokenEndpoint = document.TokenEndpoint
	}
	if provider.JWKSURI == "" {
		provider.JWKSURI = document.JWKSURI
	}
	if provider.UserInfoEndpoint == "" {
		provider.UserInfoEndpoint = document.UserInfoEndpoint
	}
	return nil
}

func oidcDiscoveryURL(issuer string) (string, error) {
	parsed, err := url.Parse(issuer)
	if err != nil || parsed.Host == "" {
		return "", errors.New("issuer must be an absolute URL")
	}
	issuerPath := strings.TrimRight(parsed.EscapedPath(), "/")
	parsed.Path = "/.well-known/openid-configuration" + issuerPath
	parsed.RawPath = ""
	parsed.RawQuery = ""
	parsed.Fragment = ""
	return parsed.String(), nil
}

func normalizeProviderSpecificConfiguration(provider *IdentityProvider) error {
	if provider.Config == nil {
		provider.Config = map[string]string{}
	}
	if provider.SecretConfig == nil {
		provider.SecretConfig = map[string]string{}
	}
	version := strings.TrimSpace(provider.Config["schema_version"])
	if version == "" {
		version = "1"
		provider.Config["schema_version"] = version
	}
	if version != "1" {
		return errors.New("unsupported provider config schema_version: " + version)
	}
	if order := strings.TrimSpace(provider.Config["sort_order"]); order != "" {
		value, err := strconv.Atoi(order)
		if err != nil || value < 0 || value > 9999 {
			return errors.New("sort_order must be an integer between 0 and 9999")
		}
		provider.Config["sort_order"] = strconv.Itoa(value)
	}

	switch provider.Type {
	case "google":
		if err := rejectUnknownProviderConfig(provider.Config, "schema_version", "sort_order", "hosted_domain", "prompt"); err != nil {
			return err
		}
		if prompt := provider.Config["prompt"]; prompt != "" && prompt != "none" && prompt != "consent" && prompt != "select_account" {
			return errors.New("google prompt must be none, consent, or select_account")
		}
		if provider.UpstreamClientSecret == "" {
			return errors.New("google identity provider requires upstream_client_secret")
		}
	case "apple":
		if err := rejectUnknownProviderConfig(provider.Config, "schema_version", "sort_order", "team_id", "key_id"); err != nil {
			return err
		}
		if provider.UpstreamClientSecret == "" {
			if provider.Config["team_id"] == "" || provider.Config["key_id"] == "" || provider.SecretConfig["private_key"] == "" {
				return errors.New("apple identity provider requires upstream_client_secret or team_id, key_id, and private_key")
			}
			if _, err := parseECDSAPrivateKey([]byte(provider.SecretConfig["private_key"])); err != nil {
				return err
			}
		}
	case "oidc", "enterprise_oidc":
		// 通用 OIDC 保留扩展配置，但所有协议核心字段仍由标准字段承载并校验。
	}
	return nil
}

func rejectUnknownProviderConfig(config map[string]string, allowed ...string) error {
	allowedKeys := make(map[string]struct{}, len(allowed))
	for _, key := range allowed {
		allowedKeys[key] = struct{}{}
	}
	for key := range config {
		if _, ok := allowedKeys[key]; !ok {
			return errors.New("unsupported provider config key: " + key)
		}
	}
	return nil
}

func validateProviderURL(field, value string, required, issuer bool) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		if required {
			return "", errors.New(field + " is required for external identity provider")
		}
		return "", nil
	}
	parsed, err := url.Parse(value)
	if err != nil || !parsed.IsAbs() || parsed.Host == "" || parsed.Hostname() == "" {
		return "", errors.New(field + " must be an absolute URL")
	}
	if parsed.Scheme != "https" && parsed.Scheme != "http" {
		return "", errors.New(field + " scheme must be http or https")
	}
	if parsed.Scheme == "http" && !isLocalRedirectHost(parsed.Hostname()) {
		return "", errors.New("http " + field + " is only allowed for localhost or loopback hosts")
	}
	if parsed.User != nil {
		return "", errors.New(field + " must not include userinfo")
	}
	if parsed.Fragment != "" {
		return "", errors.New(field + " must not include fragment")
	}
	if issuer && parsed.RawQuery != "" {
		return "", errors.New("issuer must not include query")
	}
	parsed.Scheme = strings.ToLower(parsed.Scheme)
	parsed.Host = strings.ToLower(parsed.Host)
	if issuer {
		return strings.TrimRight(parsed.String(), "/"), nil
	}
	return parsed.String(), nil
}

func (a *App) testIdentityProvider(provider IdentityProvider) identityProviderTestResponse {
	result := identityProviderTestResponse{ProviderID: provider.ID, OK: true}
	addCheck := func(name string, err error) {
		check := identityProviderTestCheck{Name: name, Status: "ok"}
		if err != nil {
			check.Status = "failed"
			check.Error = err.Error()
			result.OK = false
		}
		result.Checks = append(result.Checks, check)
	}

	normalized := provider
	addCheck("configuration", normalizeIdentityProvider(&normalized))
	if !result.OK {
		return result
	}
	timeout := a.config.ExternalHTTPTimeout
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()
	document, err := a.jwksCache.document(ctx, normalized.JWKSURI, true)
	if err == nil && len(document.Keys) == 0 {
		err = errors.New("jwks endpoint returned no keys")
	}
	addCheck("jwks", err)
	return result
}

func applyKnownProviderDefaults(provider *IdentityProvider) {
	switch provider.Type {
	case "google":
		if provider.ID == "" {
			provider.ID = "google"
		}
		if provider.Issuer == "" {
			provider.Issuer = "https://accounts.google.com"
		}
		if provider.AuthorizationEndpoint == "" {
			provider.AuthorizationEndpoint = "https://accounts.google.com/o/oauth2/v2/auth"
		}
		if provider.TokenEndpoint == "" {
			provider.TokenEndpoint = "https://oauth2.googleapis.com/token"
		}
		if provider.JWKSURI == "" {
			provider.JWKSURI = "https://www.googleapis.com/oauth2/v3/certs"
		}
	case "apple":
		if provider.ID == "" {
			provider.ID = "apple"
		}
		if provider.Issuer == "" {
			provider.Issuer = "https://appleid.apple.com"
		}
		if provider.AuthorizationEndpoint == "" {
			provider.AuthorizationEndpoint = "https://appleid.apple.com/auth/authorize"
		}
		if provider.TokenEndpoint == "" {
			provider.TokenEndpoint = "https://appleid.apple.com/auth/token"
		}
		if provider.JWKSURI == "" {
			provider.JWKSURI = "https://appleid.apple.com/auth/keys"
		}
	}
}

func (a *App) clientForLoginOptions(values url.Values) (Client, error) {
	clientID := strings.TrimSpace(values.Get("client_id"))
	redirectURI := strings.TrimSpace(values.Get("redirect_uri"))
	client, ok := a.store.Client(clientID)
	if !ok {
		return Client{}, errors.New("unknown client_id")
	}
	if client.Disabled {
		return Client{}, errors.New("client is disabled")
	}
	if redirectURI == "" {
		return Client{}, errors.New("redirect_uri is required")
	}
	if !slices.Contains(client.RedirectURIs, redirectURI) {
		return Client{}, errors.New("redirect_uri is not allowed")
	}
	if scope := values.Get("scope"); scope != "" {
		for _, requestedScope := range splitScopes(scope) {
			if !slices.Contains(client.AllowedScopes, requestedScope) {
				return Client{}, errors.New("scope is not allowed: " + requestedScope)
			}
		}
	}
	return client, nil
}

func (a *App) availableIdentityProviders(client Client) ([]IdentityProvider, error) {
	externalProviders, err := a.availableExternalIdentityProviders(client)
	if err != nil {
		return nil, err
	}
	result := make([]IdentityProvider, 0, len(externalProviders)+1)
	selfProvider := a.selfIdentityProvider()
	if a.selfLoginAvailable(client, externalProviders) {
		result = append(result, selfProvider)
	}
	result = append(result, externalProviders...)
	sortIdentityProviders(result)
	return result, nil
}

func (a *App) availableExternalIdentityProviders(client Client) ([]IdentityProvider, error) {
	if a.config.ExternalProvidersDisabled {
		return nil, nil
	}
	providers, err := a.store.IdentityProviders()
	if err != nil {
		return nil, err
	}
	result := make([]IdentityProvider, 0, len(providers))
	for _, provider := range providers {
		if !provider.Enabled {
			continue
		}
		if clientAllowsProvider(client, provider) {
			result = append(result, provider)
		}
	}
	sortIdentityProviders(result)
	return result, nil
}

func (a *App) selfLoginAvailable(client Client, externalProviders []IdentityProvider) bool {
	selfProvider := a.selfIdentityProvider()
	if !clientAllowsProvider(client, selfProvider) {
		return false
	}
	return a.config.SelfLoginEnabled || len(externalProviders) == 0
}

func sortIdentityProviders(providers []IdentityProvider) {
	slices.SortFunc(providers, func(left, right IdentityProvider) int {
		leftOrder, rightOrder := providerSortOrder(left), providerSortOrder(right)
		if leftOrder != rightOrder {
			return leftOrder - rightOrder
		}
		return strings.Compare(left.ID, right.ID)
	})
}

func providerSortOrder(provider IdentityProvider) int {
	if value, err := strconv.Atoi(provider.Config["sort_order"]); err == nil && value >= 0 {
		return value
	}
	switch provider.Type {
	case "google":
		return 10
	case "apple":
		return 20
	case "oidc", "enterprise_oidc":
		return 50
	case "self":
		return 100
	default:
		return 90
	}
}

func (a *App) selfIdentityProvider() IdentityProvider {
	now := configNow()
	return IdentityProvider{
		ID:        "self",
		Type:      "self",
		Name:      "本地账户",
		Scopes:    append([]string(nil), a.config.DefaultScopes...),
		Enabled:   true,
		CreatedAt: now,
		UpdatedAt: now,
	}
}

func (a *App) identityProviderAuthorizeURL(provider IdentityProvider, values url.Values, scope string) string {
	next := url.Values{}
	next.Set("response_type", "code")
	next.Set("client_id", values.Get("client_id"))
	next.Set("redirect_uri", values.Get("redirect_uri"))
	next.Set("scope", scope)
	next.Set("identity_provider", provider.ID)
	if resource := values.Get("resource"); resource != "" {
		next.Set("resource", resource)
	}
	if state := values.Get("state"); state != "" {
		next.Set("state", state)
	}
	if nonce := values.Get("nonce"); nonce != "" {
		next.Set("nonce", nonce)
	}
	if prompt := values.Get("prompt"); prompt != "" {
		next.Set("prompt", prompt)
	}
	if maxAge := values.Get("max_age"); maxAge != "" {
		next.Set("max_age", maxAge)
	}
	if loginHint := values.Get("login_hint"); loginHint != "" {
		next.Set("login_hint", loginHint)
	}
	if responseMode := values.Get("response_mode"); responseMode != "" {
		next.Set("response_mode", responseMode)
	}
	if claims := values.Get("claims"); claims != "" {
		next.Set("claims", claims)
	}
	if codeChallenge := values.Get("code_challenge"); codeChallenge != "" {
		next.Set("code_challenge", codeChallenge)
	}
	if codeChallengeMethod := values.Get("code_challenge_method"); codeChallengeMethod != "" {
		next.Set("code_challenge_method", codeChallengeMethod)
	}
	return a.config.Issuer + "/oauth2/authorize?" + next.Encode()
}

func (a *App) identityProviderToResponse(provider IdentityProvider, includeSecret bool) identityProviderResponse {
	response := identityProviderResponse{
		ProviderID:              provider.ID,
		Type:                    provider.Type,
		Name:                    provider.Name,
		Issuer:                  provider.Issuer,
		AuthorizationURL:        provider.AuthorizationEndpoint,
		TokenEndpoint:           provider.TokenEndpoint,
		JWKSURI:                 provider.JWKSURI,
		UserInfoEndpoint:        provider.UserInfoEndpoint,
		UpstreamClientID:        provider.UpstreamClientID,
		Scopes:                  append([]string(nil), provider.Scopes...),
		Config:                  copyStringMap(provider.Config),
		SecretConfigKeys:        mapKeys(provider.SecretConfig),
		HasUpstreamClientSecret: provider.UpstreamClientSecret != "",
		CallbackURL:             a.upstreamCallbackURL(provider.ID),
		Icon:                    providerDisplayIcon(provider.Type),
		ButtonVariant:           providerButtonVariant(provider.Type),
		SchemaVersion:           providerSchemaVersion(provider),
		Enabled:                 provider.Enabled,
		CreatedAt:               provider.CreatedAt,
		UpdatedAt:               provider.UpdatedAt,
	}
	if includeSecret {
		response.UpstreamClientSecret = provider.UpstreamClientSecret
	}
	return response
}

func providerSchemaVersion(provider IdentityProvider) int {
	version, err := strconv.Atoi(provider.Config["schema_version"])
	if err != nil || version < 1 {
		return 1
	}
	return version
}

func providerDisplayIcon(providerType string) string {
	switch providerType {
	case "google":
		return "google"
	case "apple":
		return "apple"
	case "self":
		return "account"
	default:
		return "oidc"
	}
}

func providerButtonVariant(providerType string) string {
	switch providerType {
	case "google", "apple", "self":
		return providerType
	default:
		return "oidc"
	}
}

func clientAllowsProvider(client Client, provider IdentityProvider) bool {
	return slices.Contains(client.AllowedLoginWays, provider.ID) || slices.Contains(client.AllowedLoginWays, provider.Type)
}

func patchString(raw map[string]json.RawMessage, key string, target *string) error {
	value, ok := raw[key]
	if !ok {
		return nil
	}
	if err := json.Unmarshal(value, target); err != nil {
		return errors.New("invalid " + key)
	}
	*target = strings.TrimSpace(*target)
	return nil
}

func normalizeProviderType(providerType string) string {
	providerType = strings.ToLower(strings.TrimSpace(providerType))
	if providerType == "enterprise" {
		return "enterprise_oidc"
	}
	return providerType
}

func defaultProviderID(providerType string) string {
	switch providerType {
	case "google", "apple", "self":
		return providerType
	default:
		return providerType + "_" + randomToken(8)
	}
}

func defaultProviderName(providerType string) string {
	switch providerType {
	case "self":
		return "邮箱或手机号验证码"
	case "google":
		return "Google"
	case "apple":
		return "Apple"
	case "enterprise_oidc":
		return "企业 OIDC"
	default:
		return "OIDC"
	}
}

func copyStringMap(values map[string]string) map[string]string {
	if len(values) == 0 {
		return nil
	}
	copied := make(map[string]string, len(values))
	for key, value := range values {
		copied[key] = value
	}
	return copied
}

func mapKeys(values map[string]string) []string {
	if len(values) == 0 {
		return nil
	}
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}
