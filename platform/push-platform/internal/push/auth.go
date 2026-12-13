package push

import (
	"bytes"
	"context"
	"crypto/subtle"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"strings"
	"time"

	pcrypto "github.com/antu58/paico/platform/push-platform/internal/crypto"
)

// AuthConfig configures authentication for user, service, and admin endpoints.
type AuthConfig struct {
	TrustedGatewayCIDRs     []*net.IPNet
	AllowInsecureAnyGateway bool
	IdentityIssuer          string

	// Static service tokens: token -> list of allowed app_ids ("*" for wildcard)
	ServiceTokens map[string][]string

	// Kubernetes TokenReview integration for Authorization: Kubernetes <token>
	K8sTokenReviewURL    string
	K8sReviewerToken     string
	K8sReviewerTokenFile string
	K8sTokenAudiences    []string
	// ServiceAppBindings maps K8s ServiceAccount subject -> allowed app_ids ("*" for wildcard)
	ServiceAppBindings map[string][]string

	// Optional Organization service authorization check (compatible with file-platform)
	OrganizationURL   string
	OrganizationToken string

	HTTPClient *http.Client
	Clock      func() time.Time
}

type Authenticator struct {
	config AuthConfig
	store  Store
}

func NewAuthenticator(config AuthConfig, store Store) *Authenticator {
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	}
	if config.Clock == nil {
		config.Clock = time.Now
	}
	return &Authenticator{config: config, store: store}
}

func ParseCIDRs(raw string) ([]*net.IPNet, error) {
	var result []*net.IPNet
	for _, value := range strings.Split(raw, ",") {
		value = strings.TrimSpace(value)
		if value == "" {
			continue
		}
		_, network, err := net.ParseCIDR(value)
		if err != nil {
			return nil, fmt.Errorf("invalid trusted gateway CIDR %q: %w", value, err)
		}
		result = append(result, network)
	}
	return result, nil
}

// ParseAppBindings parses entries like "key1=skiff,example-app;key2=*".
func ParseAppBindings(raw string) map[string][]string {
	out := map[string][]string{}
	for _, entry := range strings.Split(raw, ";") {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		parts := strings.SplitN(entry, "=", 2)
		if len(parts) != 2 {
			continue
		}
		key := strings.TrimSpace(parts[0])
		if key == "" {
			continue
		}
		apps := []string{}
		for _, a := range strings.Split(parts[1], ",") {
			a = strings.TrimSpace(a)
			if a != "" {
				apps = append(apps, a)
			}
		}
		if len(apps) > 0 {
			out[key] = apps
		}
	}
	return out
}

func (a *Authenticator) now() time.Time {
	return a.config.Clock().UTC()
}

// AuthenticateUser authenticates an end-user device request coming through the trusted Gateway.
func (a *Authenticator) AuthenticateUser(r *http.Request) (Principal, error) {
	return a.gatewayUserPrincipal(r, false, false)
}

// AuthenticateAdmin authenticates an operations console admin request coming through the trusted Gateway.
func (a *Authenticator) AuthenticateAdmin(r *http.Request, requireWrite bool) (Principal, error) {
	return a.gatewayUserPrincipal(r, true, requireWrite)
}

// AuthenticateService authenticates a business backend caller via:
//   - X-Push-App-Key: <app-key> (strictly scoped to one app_id)
//   - Authorization: Kubernetes <projected-sa-token>
//   - Authorization: Bearer <static-service-token>
func (a *Authenticator) AuthenticateService(r *http.Request) (Principal, error) {
	if appKeys := r.Header.Values("X-Push-App-Key"); len(appKeys) > 0 {
		if len(appKeys) != 1 || strings.TrimSpace(appKeys[0]) == "" {
			return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_app_key", Message: "exactly one X-Push-App-Key header is required"}
		}
		key := strings.TrimSpace(appKeys[0])
		app, err := a.store.GetAppByKeyHash(r.Context(), pcrypto.HashAppKey(key))
		if err != nil {
			return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_app_key", Message: "invalid application service key"}
		}
		if !app.Enabled {
			return Principal{}, &Fault{Status: http.StatusForbidden, Code: "app_disabled", Message: "application is disabled"}
		}
		return Principal{
			Type:        "SERVICE",
			ID:          "appkey:" + app.AppID,
			AllowedApps: map[string]bool{app.AppID: true},
		}, nil
	}

	authValues := r.Header.Values("Authorization")
	if len(authValues) == 0 {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "service_credential_required", Message: "service credential is required"}
	}
	if len(authValues) != 1 {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_authorization", Message: "exactly one Authorization header is required"}
	}
	parts := strings.SplitN(authValues[0], " ", 2)
	if len(parts) != 2 || strings.TrimSpace(parts[1]) == "" || strings.ContainsAny(parts[1], " \t\r\n") {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_authorization", Message: "malformed Authorization header"}
	}
	scheme, token := parts[0], parts[1]
	switch {
	case strings.EqualFold(scheme, "Kubernetes"):
		return a.authenticateKubernetesToken(r.Context(), token)
	case strings.EqualFold(scheme, "Bearer"):
		return a.authenticateStaticBearer(token)
	default:
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "unsupported_auth_scheme", Message: "supported service auth schemes: Kubernetes, Bearer, or X-Push-App-Key"}
	}
}

func (a *Authenticator) authenticateStaticBearer(token string) (Principal, error) {
	for candidate, apps := range a.config.ServiceTokens {
		if len(candidate) == len(token) && subtle.ConstantTimeCompare([]byte(candidate), []byte(token)) == 1 {
			allowed := make(map[string]bool, len(apps))
			for _, appID := range apps {
				allowed[appID] = true
			}
			return Principal{
				Type:        "SERVICE",
				ID:          "static-service",
				AllowedApps: allowed,
			}, nil
		}
	}
	return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_service_token", Message: "invalid service token"}
}

func (a *Authenticator) authenticateKubernetesToken(ctx context.Context, token string) (Principal, error) {
	if strings.TrimSpace(a.config.K8sTokenReviewURL) != "" {
		return a.verifyK8sTokenReview(ctx, token)
	}
	if strings.TrimSpace(a.config.OrganizationURL) != "" {
		return a.verifyOrganizationProjectedToken(ctx, token)
	}
	return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "k8s_auth_unconfigured", Message: "Kubernetes service authentication is not configured"}
}

func (a *Authenticator) verifyK8sTokenReview(ctx context.Context, token string) (Principal, error) {
	reqBody := map[string]any{
		"apiVersion": "authentication.k8s.io/v1",
		"kind":       "TokenReview",
		"spec": map[string]any{
			"token":     token,
			"audiences": a.config.K8sTokenAudiences,
		},
	}
	payload, _ := json.Marshal(reqBody)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.config.K8sTokenReviewURL, bytes.NewReader(payload))
	if err != nil {
		return Principal{}, &Fault{Status: http.StatusServiceUnavailable, Code: "k8s_tokenreview_unavailable", Message: "TokenReview request failed"}
	}
	req.Header.Set("Content-Type", "application/json")
	reviewerToken := strings.TrimSpace(a.config.K8sReviewerToken)
	if reviewerToken == "" && strings.TrimSpace(a.config.K8sReviewerTokenFile) != "" {
		if raw, readErr := os.ReadFile(a.config.K8sReviewerTokenFile); readErr == nil {
			reviewerToken = strings.TrimSpace(string(raw))
		}
	}
	if reviewerToken != "" {
		req.Header.Set("Authorization", "Bearer "+reviewerToken)
	}
	resp, err := a.config.HTTPClient.Do(req)
	if err != nil {
		return Principal{}, &Fault{Status: http.StatusServiceUnavailable, Code: "k8s_tokenreview_unavailable", Message: "TokenReview endpoint unavailable"}
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_k8s_token", Message: "Kubernetes token verification failed"}
	}
	var review struct {
		Status struct {
			Authenticated bool `json:"authenticated"`
			User          struct {
				Username string `json:"username"`
			} `json:"user"`
		} `json:"status"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 32768)).Decode(&review); err != nil {
		return Principal{}, &Fault{Status: http.StatusServiceUnavailable, Code: "k8s_tokenreview_invalid", Message: "invalid TokenReview response"}
	}
	if !review.Status.Authenticated || !strings.HasPrefix(review.Status.User.Username, "system:serviceaccount:") {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_k8s_token", Message: "Kubernetes service account token is invalid or unauthenticated"}
	}
	subject := review.Status.User.Username
	allowed := a.allowedAppsForSubject(subject)
	return Principal{
		Type:        "SERVICE",
		ID:          subject,
		Issuer:      "kubernetes",
		AllowedApps: allowed,
	}, nil
}

func (a *Authenticator) verifyOrganizationProjectedToken(ctx context.Context, token string) (Principal, error) {
	body, _ := json.Marshal(map[string]any{
		"credential":  token,
		"service":     "push",
		"permissions": []string{"push.message.send"},
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.config.OrganizationURL, "/")+"/internal/v1/service-authorization/check", bytes.NewReader(body))
	if err != nil {
		return Principal{}, &Fault{Status: http.StatusServiceUnavailable, Code: "authorization_unavailable", Message: "service authorization check unavailable"}
	}
	req.Header.Set("Content-Type", "application/json")
	if a.config.OrganizationToken != "" {
		req.Header.Set("Authorization", "Bearer "+a.config.OrganizationToken)
	}
	resp, err := a.config.HTTPClient.Do(req)
	if err != nil {
		return Principal{}, &Fault{Status: http.StatusServiceUnavailable, Code: "authorization_unavailable", Message: "service authorization check unavailable"}
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusUnauthorized {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_service_identity", Message: "invalid service identity"}
	}
	if resp.StatusCode != http.StatusOK {
		return Principal{}, &Fault{Status: http.StatusServiceUnavailable, Code: "authorization_unavailable", Message: "service authorization check unavailable"}
	}
	var result struct {
		Allowed   bool `json:"allowed"`
		Principal struct {
			Issuer string `json:"issuer"`
			Sub    string `json:"sub"`
		} `json:"principal"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 16384)).Decode(&result); err != nil {
		return Principal{}, &Fault{Status: http.StatusServiceUnavailable, Code: "authorization_unavailable", Message: "invalid authorization response"}
	}
	if !result.Allowed || result.Principal.Sub == "" {
		return Principal{}, &Fault{Status: http.StatusForbidden, Code: "permission_denied", Message: "service is not authorized for push operations"}
	}
	return Principal{
		Type:        "SERVICE",
		ID:          result.Principal.Sub,
		Issuer:      result.Principal.Issuer,
		AllowedApps: a.allowedAppsForSubject(result.Principal.Sub),
	}, nil
}

func (a *Authenticator) allowedAppsForSubject(subject string) map[string]bool {
	allowed := map[string]bool{}
	if apps, ok := a.config.ServiceAppBindings[subject]; ok {
		for _, appID := range apps {
			allowed[appID] = true
		}
		return allowed
	}
	if apps, ok := a.config.ServiceAppBindings["*"]; ok {
		for _, appID := range apps {
			allowed[appID] = true
		}
	}
	return allowed
}

func (a *Authenticator) gatewayUserPrincipal(r *http.Request, requireAdmin bool, requireWrite bool) (Principal, error) {
	if !a.trustedGatewayAddress(r.RemoteAddr) {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "untrusted_gateway", Message: "request is not from a trusted Gateway network"}
	}
	for _, name := range []string{
		"X-Gateway-User-Id", "X-User-Subject", "X-Gateway-Authenticated",
		"X-Gateway-Issuer", "X-User-Issuer", "X-User-Token-Expires-At",
		"X-User-Is-Admin", "X-Gateway-User-Roles", "X-Gateway-Scopes",
	} {
		if len(r.Header.Values(name)) > 1 {
			return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "duplicate_identity_header", Message: "identity headers must occur at most once"}
		}
	}
	if authFlag := singleHeader(r, "X-Gateway-Authenticated"); authFlag != "" && authFlag != "true" {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "gateway_authentication_required", Message: "authenticated Gateway context is required"}
	}

	issuer := singleHeader(r, "X-Gateway-Issuer")
	userIssuer := singleHeader(r, "X-User-Issuer")
	if issuer == "" {
		issuer = userIssuer
	}
	if userIssuer != "" && issuer != userIssuer {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "issuer_mismatch", Message: "Gateway issuer headers disagree"}
	}
	if a.config.IdentityIssuer != "" && issuer != a.config.IdentityIssuer {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_issuer", Message: "Gateway issuer does not match configured Identity issuer"}
	}

	userID := singleHeader(r, "X-Gateway-User-Id")
	if userID == "" {
		userID = singleHeader(r, "X-User-Subject")
	}
	if err := ValidateIdentifier("user_id", userID); err != nil {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_user", Message: "authenticated Gateway user identity is required"}
	}

	if rawExpires := singleHeader(r, "X-User-Token-Expires-At"); rawExpires != "" {
		expires, err := time.Parse(time.RFC3339, rawExpires)
		if err != nil || !expires.After(a.now()) {
			return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "expired_user_context", Message: "Gateway user credential has expired"}
		}
	}

	isAdmin, canWrite := extractAdminPrivileges(r)
	if requireAdmin {
		if !isAdmin {
			return Principal{}, &Fault{Status: http.StatusForbidden, Code: "admin_required", Message: "platform administrator privileges are required"}
		}
		if requireWrite && !canWrite {
			return Principal{}, &Fault{Status: http.StatusForbidden, Code: "admin_write_required", Message: "admin:write privilege is required for this operation"}
		}
	}

	principalType := "USER"
	if isAdmin && requireAdmin {
		principalType = "ADMIN"
	}
	return Principal{
		Type:          principalType,
		ID:            userID,
		Issuer:        issuer,
		IsAdmin:       isAdmin,
		CanAdminWrite: canWrite,
	}, nil
}

func extractAdminPrivileges(r *http.Request) (isAdmin bool, canWrite bool) {
	if singleHeader(r, "X-User-Is-Admin") == "true" {
		return true, true
	}
	roles := splitTokens(singleHeader(r, "X-Gateway-User-Roles"))
	for _, role := range roles {
		switch strings.ToLower(role) {
		case "admin", "platform_admin", "super_admin", "ops_admin":
			isAdmin = true
			canWrite = true
		case "ops_viewer", "admin_readonly":
			isAdmin = true
		}
	}
	scopes := splitTokens(singleHeader(r, "X-Gateway-Scopes"))
	for _, scope := range scopes {
		switch scope {
		case "admin:write":
			isAdmin = true
			canWrite = true
		case "admin:read":
			isAdmin = true
		}
	}
	return isAdmin, canWrite
}

func splitTokens(raw string) []string {
	if raw == "" {
		return nil
	}
	replacer := strings.NewReplacer(",", " ", ";", " ")
	return strings.Fields(replacer.Replace(raw))
}

func singleHeader(r *http.Request, name string) string {
	values := r.Header.Values(name)
	if len(values) != 1 || strings.TrimSpace(values[0]) != values[0] {
		return ""
	}
	return values[0]
}

func (a *Authenticator) trustedGatewayAddress(remote string) bool {
	if len(a.config.TrustedGatewayCIDRs) == 0 {
		return a.config.AllowInsecureAnyGateway
	}
	host, _, err := net.SplitHostPort(remote)
	if err != nil {
		host = remote
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	for _, network := range a.config.TrustedGatewayCIDRs {
		if network.Contains(ip) {
			return true
		}
	}
	return false
}
