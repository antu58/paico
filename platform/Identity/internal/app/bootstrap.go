package app

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"
)

type BootstrapResult struct {
	Kind   string
	ID     string
	Action string
}

type bootstrapPublicClientsDocument struct {
	Clients []bootstrapPublicClientSpec `json:"clients"`
}

type bootstrapPublicClientSpec struct {
	ClientID                  string   `json:"client_id"`
	Name                      string   `json:"name"`
	RedirectURIs              []string `json:"redirect_uris"`
	AllowedScopes             []string `json:"allowed_scopes"`
	GrantTypes                []string `json:"grant_types"`
	AllowedResources          []string `json:"allowed_resources"`
	IntrospectionResources    []string `json:"introspection_resources"`
	AllowedLoginWays          []string `json:"allowed_login_ways"`
	SessionIdleTimeoutSeconds int      `json:"session_idle_timeout_seconds"`
	AccountCenterSelfService  bool     `json:"allow_account_center_self_service"`
	DefaultIdentityProvider   string   `json:"default_identity_provider"`
}

type bootstrapConfidentialClientsDocument struct {
	Workloads []bootstrapWorkloadSpec           `json:"workloads"`
	Clients   []bootstrapConfidentialClientSpec `json:"clients"`
}

type bootstrapWorkloadSpec struct {
	ID          string `json:"id"`
	Name        string `json:"name"`
	Description string `json:"description"`
}

type bootstrapConfidentialClientSpec struct {
	ClientRole                string   `json:"client_role"`
	ClientID                  string   `json:"client_id"`
	WorkloadID                string   `json:"workload_id"`
	Name                      string   `json:"name"`
	RedirectURIs              []string `json:"redirect_uris"`
	AllowedScopes             []string `json:"allowed_scopes"`
	GrantTypes                []string `json:"grant_types"`
	AllowedResources          []string `json:"allowed_resources"`
	IntrospectionResources    []string `json:"introspection_resources"`
	AllowedLoginWays          []string `json:"allowed_login_ways"`
	SessionIdleTimeoutSeconds int      `json:"session_idle_timeout_seconds"`
	AccountCenterSelfService  bool     `json:"allow_account_center_self_service"`
	DefaultIdentityProvider   string   `json:"default_identity_provider"`
	TokenEndpointAuthMethods  []string `json:"token_endpoint_auth_methods"`
	ClientSecretEnv           string   `json:"client_secret_env"`
}

const maxBootstrapPublicClientsFileBytes = 1 << 20

func Bootstrap(config Config) ([]BootstrapResult, error) {
	config = config.withDefaults()
	if strings.TrimSpace(config.DatabaseURL) == "" {
		return nil, errors.New("postgres database configuration is required")
	}

	store, err := NewStore(config)
	if err != nil {
		return nil, err
	}
	defer store.Close()

	now := time.Now()
	var results []BootstrapResult
	clients, err := firstPartyClientSpecs(config, now)
	if err != nil {
		return nil, err
	}
	extraClients, err := bootstrapPublicClientSpecs(config, now)
	if err != nil {
		return nil, err
	}
	clients = append(clients, extraClients...)
	workloads, confidentialClients, err := bootstrapConfidentialClientSpecs(config, now)
	if err != nil {
		return nil, err
	}
	for _, workload := range workloads {
		action, err := store.EnsureWorkload(workload, now)
		if err != nil {
			return nil, err
		}
		results = append(results, BootstrapResult{Kind: "workload", ID: workload.ID, Action: action})
	}
	clients = append(clients, confidentialClients...)
	seenClientIDs := make(map[string]struct{}, len(clients))
	for _, client := range clients {
		if _, exists := seenClientIDs[client.ID]; exists {
			return nil, fmt.Errorf("duplicate bootstrap client_id %q", client.ID)
		}
		seenClientIDs[client.ID] = struct{}{}
		if client.Secret != "" {
			if existing, ok := store.Client(client.ID); ok && verifyClientSecret(existing.Secret, client.Secret) {
				client.Secret = existing.Secret
			}
		}
		action, err := store.EnsureBootstrapClient(client, now)
		if err != nil {
			return nil, err
		}
		results = append(results, BootstrapResult{Kind: "client", ID: client.ID, Action: action})
		if client.ProvisioningSecret != "" {
			credentialAction, err := store.EnsureBootstrapOAuthClientCredential(client.ID, client.ProvisioningSecret, now)
			if err != nil {
				return nil, err
			}
			results = append(results, BootstrapResult{Kind: "client_credential", ID: client.ID, Action: credentialAction})
		}
	}

	if identifier := strings.TrimSpace(config.BootstrapAdminIdentifier); identifier != "" {
		admin, action, err := store.EnsureAdminUser(identifier, config.BootstrapAdminName, now)
		if err != nil {
			return nil, err
		}
		results = append(results, BootstrapResult{Kind: "admin_user", ID: admin.ID, Action: action})
	}

	return results, nil
}

func bootstrapConfidentialClientSpecs(config Config, now time.Time) ([]WorkloadIdentity, []Client, error) {
	path := strings.TrimSpace(config.BootstrapConfidentialClientsFile)
	if path == "" {
		return nil, nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, nil, fmt.Errorf("open bootstrap confidential clients file: %w", err)
	}
	defer file.Close()

	var document bootstrapConfidentialClientsDocument
	decoder := json.NewDecoder(io.LimitReader(file, maxBootstrapPublicClientsFileBytes+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return nil, nil, fmt.Errorf("decode bootstrap confidential clients file: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, nil, errors.New("bootstrap confidential clients file must contain one JSON object")
	}
	if len(document.Clients) > 100 {
		return nil, nil, errors.New("bootstrap confidential clients file cannot contain more than 100 clients")
	}
	if len(document.Workloads) > 100 {
		return nil, nil, errors.New("bootstrap confidential clients file cannot contain more than 100 workloads")
	}
	workloads := make([]WorkloadIdentity, 0, len(document.Workloads))
	workloadIDs := make(map[string]struct{}, len(document.Workloads))
	for index, spec := range document.Workloads {
		id, name, description := strings.TrimSpace(spec.ID), strings.TrimSpace(spec.Name), strings.TrimSpace(spec.Description)
		if id == "" || len(id) > 120 || name == "" || len(name) > 120 || len(description) > 1000 || !strings.HasPrefix(id, "wld_") {
			return nil, nil, fmt.Errorf("bootstrap workloads[%d]: id must start with wld_; name is required", index)
		}
		if _, duplicate := workloadIDs[id]; duplicate {
			return nil, nil, fmt.Errorf("bootstrap workloads[%d]: duplicate id %q", index, id)
		}
		workloadIDs[id] = struct{}{}
		workloads = append(workloads, WorkloadIdentity{ID: id, Subject: "workload:" + id, Name: name, Description: description, CreatedAt: now, UpdatedAt: now})
	}

	clients := make([]Client, 0, len(document.Clients))
	seen := make(map[string]struct{}, len(document.Clients))
	for index, spec := range document.Clients {
		secretEnv := strings.TrimSpace(spec.ClientSecretEnv)
		secret := strings.TrimSpace(os.Getenv(secretEnv))
		if secretEnv == "" || len(secret) < 16 {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: client_secret_env must name a secret of at least 16 characters", index)
		}
		client := Client{
			ID:                        strings.TrimSpace(spec.ClientID),
			WorkloadID:                strings.TrimSpace(spec.WorkloadID),
			Secret:                    secret,
			Name:                      strings.TrimSpace(spec.Name),
			RedirectURIs:              spec.RedirectURIs,
			AllowedScopes:             spec.AllowedScopes,
			GrantTypes:                spec.GrantTypes,
			AllowedResources:          spec.AllowedResources,
			IntrospectionResources:    spec.IntrospectionResources,
			AllowedLoginWays:          spec.AllowedLoginWays,
			SessionIdleTimeoutSeconds: spec.SessionIdleTimeoutSeconds,
			AccountCenterSelfService:  spec.AccountCenterSelfService,
			DefaultIdentityProvider:   strings.TrimSpace(spec.DefaultIdentityProvider),
			TokenEndpointAuthMethods:  spec.TokenEndpointAuthMethods,
			CreatedAt:                 now,
			UpdatedAt:                 now,
		}
		role := strings.TrimSpace(spec.ClientRole)
		if role == "" {
			role = clientRoleInteractive
		}
		if role != clientRoleInteractive && role != clientRoleWorkload && role != clientRoleResource {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: client_role must be interactive, workload, or resource_server", index)
		}
		if err := validateInteractiveClientPolicy(client.SessionIdleTimeoutSeconds, client.AccountCenterSelfService, role); err != nil {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: %w", index, err)
		}
		if client.Name == "" {
			client.Name = client.ID
		}
		if len(client.AllowedScopes) == 0 && role == clientRoleInteractive {
			client.AllowedScopes = config.DefaultScopes
		}
		if len(client.GrantTypes) == 0 && role == clientRoleInteractive {
			client.GrantTypes = append([]string(nil), defaultInteractiveGrantTypes...)
		}
		if role == clientRoleInteractive && (len(client.AllowedLoginWays) == 0 || config.ExternalProvidersDisabled) {
			client.AllowedLoginWays = []string{"self"}
			client.DefaultIdentityProvider = ""
		} else if role == clientRoleResource {
			client.ProvisioningSecret = client.Secret
			client.Secret = ""
			client.RedirectURIs = []string{}
			client.AllowedScopes = []string{}
			client.GrantTypes = []string{}
			client.AllowedResources = []string{}
			client.AllowedLoginWays = []string{}
			client.DefaultIdentityProvider = ""
			if len(client.IntrospectionResources) == 0 {
				return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: resource_server requires introspection_resources", index)
			}
		} else if role == clientRoleWorkload {
			if _, ok := workloadIDs[client.WorkloadID]; !ok {
				return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: workload_id must reference a declared workload", index)
			}
			client.ProvisioningSecret = client.Secret
			client.Secret = ""
			client.RedirectURIs = []string{}
			client.GrantTypes = []string{grantClientCredentials}
			client.IntrospectionResources = []string{}
			client.AllowedLoginWays = []string{}
			client.DefaultIdentityProvider = ""
			if len(client.AllowedScopes) == 0 || len(client.AllowedResources) == 0 {
				return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: workload requires allowed_scopes and allowed_resources", index)
			}
		}
		if len(client.TokenEndpointAuthMethods) == 0 {
			client.TokenEndpointAuthMethods = []string{clientAuthMethodPost}
		}
		if err := validateClientID(client.ID); err != nil {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: %w", index, err)
		}
		if client.ID == config.AccountFrontendClientID {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: client_id conflicts with account frontend", index)
		}
		if _, exists := seen[client.ID]; exists {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: duplicate client_id %q", index, client.ID)
		}
		seen[client.ID] = struct{}{}
		if role == clientRoleInteractive {
			client.RedirectURIs, err = normalizeRedirectURIs(client.RedirectURIs)
			if err != nil {
				return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: %w", index, err)
			}
		}
		if role == clientRoleInteractive {
			client.AllowedScopes, err = normalizeScopes(client.AllowedScopes)
			if err != nil {
				return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: %w", index, err)
			}
		} else if role == clientRoleWorkload {
			client.AllowedScopes, err = normalizeClientScopes(client.AllowedScopes, true)
			if err != nil {
				return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: %w", index, err)
			}
		}
		if role != clientRoleResource && len(client.IntrospectionResources) != 0 {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: introspection_resources is only valid for resource_server", index)
		}
		client.GrantTypes, err = normalizeGrantTypes(client.GrantTypes, role)
		if err != nil {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: %w", index, err)
		}
		client.AllowedResources, err = normalizeResourceURIs(client.AllowedResources, config.isProduction())
		if err != nil {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d] allowed_resources: %w", index, err)
		}
		client.IntrospectionResources, err = normalizeResourceURIs(client.IntrospectionResources, config.isProduction())
		if err != nil {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d] introspection_resources: %w", index, err)
		}
		if role == clientRoleInteractive {
			client.AllowedLoginWays, err = normalizeLoginWays(client.AllowedLoginWays)
			if err != nil {
				return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: %w", index, err)
			}
			client.DefaultIdentityProvider, err = normalizeDefaultIdentityProvider(client.DefaultIdentityProvider)
			if err != nil {
				return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: %w", index, err)
			}
		}
		client.TokenEndpointAuthMethods, err = normalizeTokenEndpointAuthMethods(client.TokenEndpointAuthMethods)
		if err != nil {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: %w", index, err)
		}
		if !clientAuthRequiresSecret(client.TokenEndpointAuthMethods) {
			return nil, nil, fmt.Errorf("bootstrap confidential clients[%d]: token endpoint authentication must require a client secret", index)
		}
		clients = append(clients, client)
	}
	return workloads, clients, nil
}

func firstPartyClientSpecs(config Config, now time.Time) ([]Client, error) {
	config = config.withDefaults()
	clients := []Client{
		{
			ID:                       config.AccountFrontendClientID,
			Name:                     config.ProjectName + " Account Frontend",
			RedirectURIs:             config.accountFrontendURLs(),
			AllowedScopes:            []string{"openid", "profile", "email", "phone", scopeAccountRead, scopeAccountWrite, scopeAdminRead, scopeAdminWrite},
			GrantTypes:               append([]string(nil), defaultInteractiveGrantTypes...),
			AllowedLoginWays:         firstPartyLoginWaysForConfig(config),
			TokenEndpointAuthMethods: []string{clientAuthMethodNone},
			CreatedAt:                now,
			UpdatedAt:                now,
		},
	}
	for i := range clients {
		if err := validateClientID(clients[i].ID); err != nil {
			return nil, err
		}
		redirectURIs, err := normalizeRedirectURIs(clients[i].RedirectURIs)
		if err != nil {
			return nil, err
		}
		scopes, err := normalizeScopes(clients[i].AllowedScopes)
		if err != nil {
			return nil, err
		}
		loginWays, err := normalizeLoginWays(clients[i].AllowedLoginWays)
		if err != nil {
			return nil, err
		}
		authMethods, err := normalizeTokenEndpointAuthMethods(clients[i].TokenEndpointAuthMethods)
		if err != nil {
			return nil, err
		}
		clients[i].RedirectURIs = redirectURIs
		clients[i].AllowedScopes = scopes
		clients[i].AllowedLoginWays = loginWays
		clients[i].TokenEndpointAuthMethods = authMethods
	}
	return clients, nil
}

func bootstrapPublicClientSpecs(config Config, now time.Time) ([]Client, error) {
	path := strings.TrimSpace(config.BootstrapPublicClientsFile)
	if path == "" {
		return nil, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("open bootstrap public clients file: %w", err)
	}
	defer file.Close()

	var document bootstrapPublicClientsDocument
	decoder := json.NewDecoder(io.LimitReader(file, maxBootstrapPublicClientsFileBytes+1))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&document); err != nil {
		return nil, fmt.Errorf("decode bootstrap public clients file: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		return nil, errors.New("bootstrap public clients file must contain one JSON object")
	}
	if len(document.Clients) > 100 {
		return nil, errors.New("bootstrap public clients file cannot contain more than 100 clients")
	}

	clients := make([]Client, 0, len(document.Clients))
	seen := make(map[string]struct{}, len(document.Clients))
	for index, spec := range document.Clients {
		client := Client{
			ID:                        strings.TrimSpace(spec.ClientID),
			Name:                      strings.TrimSpace(spec.Name),
			RedirectURIs:              spec.RedirectURIs,
			AllowedScopes:             spec.AllowedScopes,
			GrantTypes:                spec.GrantTypes,
			AllowedResources:          spec.AllowedResources,
			IntrospectionResources:    spec.IntrospectionResources,
			AllowedLoginWays:          spec.AllowedLoginWays,
			SessionIdleTimeoutSeconds: spec.SessionIdleTimeoutSeconds,
			AccountCenterSelfService:  spec.AccountCenterSelfService,
			DefaultIdentityProvider:   strings.TrimSpace(spec.DefaultIdentityProvider),
			TokenEndpointAuthMethods:  []string{clientAuthMethodNone},
			CreatedAt:                 now,
			UpdatedAt:                 now,
		}
		if err := validateInteractiveClientPolicy(client.SessionIdleTimeoutSeconds, client.AccountCenterSelfService, clientRole(client)); err != nil {
			return nil, fmt.Errorf("bootstrap public clients[%d]: %w", index, err)
		}
		if client.Name == "" {
			client.Name = client.ID
		}
		if len(client.AllowedScopes) == 0 {
			client.AllowedScopes = config.DefaultScopes
		}
		if len(client.GrantTypes) == 0 {
			client.GrantTypes = append([]string(nil), defaultInteractiveGrantTypes...)
		}
		if len(client.AllowedLoginWays) == 0 || config.ExternalProvidersDisabled {
			client.AllowedLoginWays = []string{"self"}
			client.DefaultIdentityProvider = ""
		}
		if err := validateClientID(client.ID); err != nil {
			return nil, fmt.Errorf("bootstrap public clients[%d]: %w", index, err)
		}
		if client.ID == config.AccountFrontendClientID {
			return nil, fmt.Errorf("bootstrap public clients[%d]: client_id conflicts with account frontend", index)
		}
		if _, exists := seen[client.ID]; exists {
			return nil, fmt.Errorf("bootstrap public clients[%d]: duplicate client_id %q", index, client.ID)
		}
		seen[client.ID] = struct{}{}
		client.RedirectURIs, err = normalizeRedirectURIs(client.RedirectURIs)
		if err != nil {
			return nil, fmt.Errorf("bootstrap public clients[%d]: %w", index, err)
		}
		client.AllowedScopes, err = normalizeScopes(client.AllowedScopes)
		if err != nil {
			return nil, fmt.Errorf("bootstrap public clients[%d]: %w", index, err)
		}
		client.GrantTypes, err = normalizeGrantTypes(client.GrantTypes, clientRoleInteractive)
		if err != nil {
			return nil, fmt.Errorf("bootstrap public clients[%d]: %w", index, err)
		}
		client.AllowedResources, err = normalizeResourceURIs(client.AllowedResources, config.isProduction())
		if err != nil {
			return nil, fmt.Errorf("bootstrap public clients[%d] allowed_resources: %w", index, err)
		}
		client.IntrospectionResources, err = normalizeResourceURIs(client.IntrospectionResources, config.isProduction())
		if err != nil {
			return nil, fmt.Errorf("bootstrap public clients[%d] introspection_resources: %w", index, err)
		}
		if len(client.IntrospectionResources) != 0 {
			return nil, fmt.Errorf("bootstrap public clients[%d]: introspection_resources is only valid for resource_server", index)
		}
		client.AllowedLoginWays, err = normalizeLoginWays(client.AllowedLoginWays)
		if err != nil {
			return nil, fmt.Errorf("bootstrap public clients[%d]: %w", index, err)
		}
		client.DefaultIdentityProvider, err = normalizeDefaultIdentityProvider(client.DefaultIdentityProvider)
		if err != nil {
			return nil, fmt.Errorf("bootstrap public clients[%d]: %w", index, err)
		}
		clients = append(clients, client)
	}
	return clients, nil
}

func defaultFirstPartyLoginWays() []string {
	return []string{"self", "google", "apple", "enterprise_oidc"}
}

func firstPartyLoginWaysForConfig(config Config) []string {
	if config.ExternalProvidersDisabled {
		return []string{"self"}
	}
	return defaultFirstPartyLoginWays()
}

func withTrailingSlash(value string) string {
	value = strings.TrimRight(strings.TrimSpace(value), "/")
	if value == "" {
		return ""
	}
	return value + "/"
}

func (s *Store) EnsureClient(desired Client, now time.Time) (string, error) {
	if len(desired.GrantTypes) == 0 && len(desired.IntrospectionResources) == 0 {
		desired.GrantTypes = append([]string(nil), defaultInteractiveGrantTypes...)
	}
	existing, ok := s.Client(desired.ID)
	if !ok {
		if desired.CreatedAt.IsZero() {
			desired.CreatedAt = now
		}
		if desired.UpdatedAt.IsZero() {
			desired.UpdatedAt = now
		}
		if err := s.CreateClient(desired); err != nil {
			return "", err
		}
		return "created", nil
	}
	if clientsEquivalent(existing, desired) {
		return "unchanged", nil
	}

	desired.CreatedAt = existing.CreatedAt
	desired.UpdatedAt = now
	if _, err := s.UpdateClient(desired.ID, func(Client) (Client, error) {
		return desired, nil
	}); err != nil {
		return "", err
	}
	return "updated", nil
}

// EnsureBootstrapClient reconciles bootstrap-owned client fields while keeping
// administrator-added resource-server audiences. The last applied bootstrap
// baseline is recorded so a later deployment can remove retired baseline
// audiences without retaining them as administrator extensions.
func (s *Store) EnsureBootstrapClient(desired Client, now time.Time) (string, error) {
	baseline := append([]string(nil), desired.IntrospectionResources...)
	if clientRole(desired) == clientRoleResource {
		previousBaseline, err := s.bootstrapClientResourceBaseline(desired.ID)
		if err != nil {
			return "", err
		}
		if existing, ok := s.Client(desired.ID); ok {
			desired.IntrospectionResources = mergeBootstrapResourceBaseline(
				existing.IntrospectionResources,
				previousBaseline,
				baseline,
			)
		}
	}

	action, err := s.EnsureClient(desired, now)
	if err != nil {
		return "", err
	}
	if clientRole(desired) == clientRoleResource {
		if err := s.recordBootstrapClientResourceBaseline(desired.ID, baseline, now); err != nil {
			return "", err
		}
	}
	return action, nil
}

func mergeBootstrapResourceBaseline(existing, previousBaseline, currentBaseline []string) []string {
	merged := append([]string(nil), currentBaseline...)
	for _, resource := range existing {
		if slices.Contains(previousBaseline, resource) || slices.Contains(merged, resource) {
			continue
		}
		merged = append(merged, resource)
	}
	return merged
}

func bootstrapClientResourceMarkerName(clientID string) string {
	return "client_resource_baseline:" + clientID
}

func (s *Store) bootstrapClientResourceBaseline(clientID string) ([]string, error) {
	var resourcesJSON []byte
	err := s.db.QueryRow(`SELECT metadata->'introspection_resources'
		FROM bootstrap_markers WHERE name=$1 AND resource_type='oauth_client' AND resource_id=$2`,
		bootstrapClientResourceMarkerName(clientID), clientID).Scan(&resourcesJSON)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var resources []string
	if err := json.Unmarshal(resourcesJSON, &resources); err != nil {
		return nil, fmt.Errorf("decode bootstrap resource baseline for %q: %w", clientID, err)
	}
	return resources, nil
}

func (s *Store) recordBootstrapClientResourceBaseline(clientID string, resources []string, now time.Time) error {
	_, err := s.db.Exec(`INSERT INTO bootstrap_markers(name,resource_type,resource_id,metadata,completed_at)
		VALUES($1,'oauth_client',$2,$3,$4)
		ON CONFLICT(name) DO UPDATE SET resource_type=EXCLUDED.resource_type,resource_id=EXCLUDED.resource_id,
			metadata=EXCLUDED.metadata,completed_at=EXCLUDED.completed_at`,
		bootstrapClientResourceMarkerName(clientID), clientID,
		mustJSON(map[string]any{"introspection_resources": resources}), now)
	return err
}

func clientsEquivalent(left, right Client) bool {
	return left.Secret == right.Secret &&
		left.SessionIdleTimeoutSeconds == right.SessionIdleTimeoutSeconds &&
		left.AccountCenterSelfService == right.AccountCenterSelfService &&
		left.Name == right.Name &&
		left.WorkloadID == right.WorkloadID &&
		slices.Equal(left.RedirectURIs, right.RedirectURIs) &&
		slices.Equal(left.AllowedScopes, right.AllowedScopes) &&
		slices.Equal(left.GrantTypes, right.GrantTypes) &&
		slices.Equal(left.AllowedResources, right.AllowedResources) &&
		slices.Equal(left.IntrospectionResources, right.IntrospectionResources) &&
		slices.Equal(left.AllowedLoginWays, right.AllowedLoginWays) &&
		left.DefaultIdentityProvider == right.DefaultIdentityProvider &&
		slices.Equal(left.TokenEndpointAuthMethods, right.TokenEndpointAuthMethods) &&
		left.Disabled == right.Disabled
}

func (s *Store) EnsureAdminUser(identifier, name string, now time.Time) (User, string, error) {
	identifier, kind, err := normalizeAndValidateIdentifier(identifier)
	if err != nil {
		return User{}, "", err
	}
	if strings.TrimSpace(name) == "" {
		name = identifier
	}
	tx, err := s.db.BeginTx(context.Background(), &sql.TxOptions{Isolation: sql.LevelSerializable})
	if err != nil {
		return User{}, "", err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`SELECT pg_advisory_xact_lock(hashtext('identity.initial_admin'))`); err != nil {
		return User{}, "", err
	}
	var completedUserID string
	err = tx.QueryRow(`SELECT resource_id FROM bootstrap_markers WHERE name='initial_admin'`).Scan(&completedUserID)
	if err == nil {
		completed, scanErr := scanUser(tx.QueryRow(`SELECT id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at FROM users WHERE id=$1`, completedUserID))
		if errors.Is(scanErr, sql.ErrNoRows) {
			return User{ID: completedUserID}, "unchanged", tx.Commit()
		}
		if scanErr != nil {
			return User{}, "", scanErr
		}
		return completed, "unchanged", tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return User{}, "", err
	}

	preexistingAdmin, adminErr := scanUser(tx.QueryRow(`SELECT id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at
		FROM users WHERE is_admin=true ORDER BY created_at,id LIMIT 1`))
	if adminErr == nil {
		if _, err := tx.Exec(`INSERT INTO bootstrap_markers(name,resource_type,resource_id,metadata,completed_at)
			VALUES('initial_admin','user',$1,$2,$3)`, preexistingAdmin.ID, mustJSON(map[string]any{"mode": "preexisting"}), now); err != nil {
			return User{}, "", err
		}
		return preexistingAdmin, "unchanged", tx.Commit()
	}
	if !errors.Is(adminErr, sql.ErrNoRows) {
		return User{}, "", adminErr
	}

	var existingErr error
	if kind == identifierEmail {
		_, existingErr = scanUser(tx.QueryRow(`SELECT id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at FROM users WHERE email=$1`, identifier))
	} else {
		_, existingErr = scanUser(tx.QueryRow(`SELECT id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at FROM users WHERE phone=$1`, identifier))
	}
	if existingErr == nil {
		return User{}, "", errors.New("bootstrap administrator identifier already belongs to a non-administrator; refusing implicit privilege escalation")
	}
	if !errors.Is(existingErr, sql.ErrNoRows) {
		return User{}, "", existingErr
	}

	user := newUser(now)
	user.Name = name
	user.IsAdmin = true
	if kind == identifierEmail {
		user.Email = identifier
	} else {
		user.Phone = identifier
	}
	created, err := scanUser(tx.QueryRow(`INSERT INTO users
		(id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at)
		VALUES($1,$2,$3,NULLIF($4,''),false,NULLIF($5,''),false,true,false,$6)
		RETURNING id,subject,name,email,email_verified,phone,phone_verified,is_admin,disabled,created_at`,
		user.ID, user.Subject, user.Name, user.Email, user.Phone, user.CreatedAt))
	if err != nil {
		return User{}, "", err
	}
	if _, err := tx.Exec(`INSERT INTO bootstrap_markers(name,resource_type,resource_id,metadata,completed_at)
		VALUES('initial_admin','user',$1,$2,$3)`, created.ID, mustJSON(map[string]any{
		"mode": "created", "identifier_kind": string(kind), "contact_verified_at_bootstrap": false,
	}), now); err != nil {
		return User{}, "", err
	}
	if _, err := tx.Exec(`INSERT INTO admin_audit_logs
		(id,actor_user_id,action,resource_type,resource_id,ip_address,user_agent,before,after,created_at)
		VALUES($1,NULL,'system.bootstrap.initial_admin','user',$2,'bootstrap','identity-bootstrap','{}'::jsonb,$3,$4)`,
		"audit_"+randomToken(16), created.ID, mustJSON(map[string]any{
			"id": created.ID, "is_admin": true, "identifier_kind": string(kind), "contact_verified_at_bootstrap": false,
		}), now); err != nil {
		return User{}, "", err
	}
	if err := s.insertUserLifecycleOutboxTx(context.Background(), tx, userEventCreated, created, now); err != nil {
		return User{}, "", err
	}
	if err := tx.Commit(); err != nil {
		return User{}, "", err
	}
	s.notifyUserLifecycleOutbox()
	return created, "created", nil
}
