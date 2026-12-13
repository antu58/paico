package files

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"time"
)

type AuthConfig struct {
	OrganizationURL           string
	OrganizationToken         string
	ServiceIdentityTokenFile  string
	InternalServiceName       string
	PermissionServiceName     string
	GatewayService            string
	TrustedGatewayCIDRs       []*net.IPNet
	AllowInsecureAnyGateway   bool
	GatewayAdminOnly          bool
	IntrospectionURL          string
	IntrospectionClientID     string
	IntrospectionClientSecret string
	IdentityIssuer            string
	WorkloadResource          string
	HTTPClient                *http.Client
	Clock                     func() time.Time
}

type Authenticator struct{ config AuthConfig }

func NewAuthenticator(config AuthConfig) *Authenticator {
	if config.HTTPClient == nil {
		config.HTTPClient = &http.Client{Timeout: 5 * time.Second}
	}
	if strings.TrimSpace(config.InternalServiceName) == "" {
		config.InternalServiceName = "file-service"
	}
	if strings.TrimSpace(config.PermissionServiceName) == "" {
		config.PermissionServiceName = "file"
	}
	if config.Clock == nil {
		config.Clock = time.Now
	}
	return &Authenticator{config: config}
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

func (a *Authenticator) now() time.Time {
	return a.config.Clock().UTC()
}

func (a *Authenticator) Authenticate(r *http.Request, operation string) (Principal, error) {
	permission, known := servicePermission(operation)
	if !known {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "unknown_operation", Message: "unsupported authenticated operation"}
	}
	if len(r.Header.Values("Authorization")) > 0 {
		values := r.Header.Values("Authorization")
		if len(values) != 1 {
			return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_authorization", Message: "one credential is required"}
		}
		parts := strings.SplitN(values[0], " ", 2)
		if len(parts) != 2 || parts[1] == "" || strings.ContainsAny(parts[1], " \t\r\n") {
			return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_authorization", Message: "invalid credential"}
		}
		if strings.EqualFold(parts[0], "Kubernetes") {
			return a.projectedPrincipal(r.Context(), parts[1], permission)
		}
		if !strings.EqualFold(parts[0], "Bearer") {
			return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_authorization", Message: "unsupported credential type"}
		}
		principal, err := a.introspect(r.Context(), parts[1])
		if err == nil && permission != "" {
			err = a.checkPermission(r.Context(), principal.Issuer, principal.ID, permission)
		}
		return principal, err
	}
	principal, err := a.gatewayPrincipal(r, operation)
	if err != nil {
		return principal, err
	}
	if a.config.GatewayAdminOnly && singleHeader(r, "X-User-Is-Admin") != "true" {
		return Principal{}, &Fault{Status: http.StatusForbidden, Code: "gateway_admin_required", Message: "a platform administrator is required"}
	}
	// Authenticated user reads remain available to the admin console;
	// write/retention operations require explicit Organization permission grants.
	if permission == "" {
		return principal, nil
	}
	if operation == "fileManagementCreateBatch" || operation == "fileManagementCompleteBatch" || permission == "file.file.retain" {
		permission = "file.file.manage"
	}
	return principal, a.checkPermission(r.Context(), principal.Issuer, singleHeader(r, "X-User-Subject"), permission)
}

func bearerToken(r *http.Request) string {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return ""
	}
	parts := strings.SplitN(values[0], " ", 2)
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") || strings.TrimSpace(parts[1]) != parts[1] {
		return ""
	}
	return parts[1]
}

func singleHeader(r *http.Request, name string) string {
	values := r.Header.Values(name)
	if len(values) != 1 || strings.TrimSpace(values[0]) != values[0] {
		return ""
	}
	return values[0]
}

func (a *Authenticator) gatewayPrincipal(r *http.Request, operation string) (Principal, error) {
	if !a.trustedGatewayAddress(r.RemoteAddr) {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "untrusted_gateway", Message: "request is not from the trusted Gateway network"}
	}
	if len(r.Header.Values("X-Workload-Subject")) > 0 {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "unsupported_workload_header", Message: "Gateway workload headers are not supported; use Authorization: Kubernetes"}
	}
	for _, name := range []string{
		"X-Gateway-Service", "X-Gateway-Operation-ID", "X-Gateway-Authenticated",
		"X-Gateway-Principal-Type", "X-Gateway-Context-Version", "X-Gateway-Issuer",
		"X-User-Issuer", "X-User-Subject", "X-User-Token-Expires-At", "X-User-Is-Admin",
	} {
		if len(r.Header.Values(name)) > 1 {
			return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "duplicate_identity_header", Message: "identity headers must occur once"}
		}
	}
	if singleHeader(r, "X-Gateway-Service") != a.config.GatewayService || singleHeader(r, "X-Gateway-Operation-ID") != operation {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "gateway_context_mismatch", Message: "Gateway service and operation do not match this endpoint"}
	}
	if singleHeader(r, "X-Gateway-Authenticated") != "true" || singleHeader(r, "X-Gateway-Context-Version") != "1" {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "gateway_authentication_required", Message: "authenticated Gateway context is required"}
	}
	if singleHeader(r, "X-Gateway-Principal-Type") != "user" {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_principal_type", Message: "Gateway principal type must be user"}
	}
	issuer := singleHeader(r, "X-Gateway-Issuer")
	userIssuer := singleHeader(r, "X-User-Issuer")
	if issuer == "" {
		issuer = userIssuer
	}
	if userIssuer != "" && issuer != userIssuer {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "issuer_mismatch", Message: "Gateway issuer headers disagree"}
	}
	if a.config.IdentityIssuer == "" || issuer != a.config.IdentityIssuer {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_issuer", Message: "Gateway issuer does not match the configured Identity issuer"}
	}
	subject := singleHeader(r, "X-User-Subject")
	if !validPrincipalID(subject) {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_user", Message: "valid user subject is required"}
	}
	rawExpires := singleHeader(r, "X-User-Token-Expires-At")
	if rawExpires == "" {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "expired_user_context", Message: "X-User-Token-Expires-At is required"}
	}
	expires, err := time.Parse(time.RFC3339, rawExpires)
	if err != nil || !expires.After(a.now()) {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "expired_user_context", Message: "Gateway user credential has expired"}
	}
	return Principal{Type: "USER", ID: issuer + "#" + subject, Issuer: issuer}, nil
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

func (a *Authenticator) introspect(ctx context.Context, token string) (Principal, error) {
	if a.config.IntrospectionURL == "" || a.config.IntrospectionClientID == "" || a.config.IntrospectionClientSecret == "" || a.config.IdentityIssuer == "" {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "workload_auth_unavailable", Message: "workload token validation is not configured"}
	}
	form := url.Values{"token": {token}}
	if a.config.WorkloadResource != "" {
		form.Set("resource", a.config.WorkloadResource)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, a.config.IntrospectionURL, strings.NewReader(form.Encode()))
	if err != nil {
		return Principal{}, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.SetBasicAuth(a.config.IntrospectionClientID, a.config.IntrospectionClientSecret)
	response, err := a.config.HTTPClient.Do(req)
	if err != nil {
		return Principal{}, &Fault{Status: http.StatusServiceUnavailable, Code: "identity_unavailable", Message: "Identity introspection is unavailable"}
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_workload_token", Message: "Identity rejected workload token introspection"}
	}
	var payload struct {
		Active   bool            `json:"active"`
		Subject  string          `json:"sub"`
		Issuer   string          `json:"iss"`
		Audience json.RawMessage `json:"aud"`
		Resource string          `json:"resource"`
		Expires  any             `json:"exp"`
	}
	if err := json.NewDecoder(response.Body).Decode(&payload); err != nil || !payload.Active {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "inactive_workload_token", Message: "workload token is inactive"}
	}
	if !strings.HasPrefix(payload.Subject, "workload:") || !validPrincipalID(payload.Subject) {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_workload_subject", Message: "workload token has no valid workload subject"}
	}
	if payload.Issuer != a.config.IdentityIssuer {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_workload_issuer", Message: "workload token was not issued by the configured Identity service"}
	}
	if !audienceContains(payload.Audience, payload.Resource, a.config.WorkloadResource) {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_workload_audience", Message: "workload token is not intended for File Service"}
	}
	expiry, ok := numericTime(payload.Expires)
	if !ok || !time.Unix(expiry, 0).After(a.now()) {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "expired_workload_token", Message: "workload token has expired"}
	}
	return Principal{Type: "SERVICE", ID: payload.Subject, Issuer: payload.Issuer}, nil
}

func servicePermission(operation string) (string, bool) {
	switch operation {
	case "fileManagementGetBatch", "fileManagementGetUpload", "fileManagementListBatches", "fileManagementListFiles", "fileManagementGetFile", "fileManagementCreateReadCredential", "fileManagementCreateDownloadURL":
		return "", true
	case "fileManagementCreateBatch", "fileManagementCompleteBatch", "fileManagementCreatePersonalBatch", "fileManagementCompletePersonalBatch", "fileManagementRenewUploadCredential":
		return "file.file.upload", true
	case "fileManagementRetainFile", "fileManagementReleaseFile", "fileManagementBindRetention", "fileManagementReleaseRetention":
		return "file.file.retain", true
	case "fileManagementDeleteBatch", "fileManagementDeleteFile":
		return "file.file.manage", true
	default:
		return "", false
	}
}

func audienceContains(raw json.RawMessage, resource, expected string) bool {
	if expected == "" {
		return true
	}
	if resource == expected {
		return true
	}
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return single == expected
	}
	var many []string
	if json.Unmarshal(raw, &many) == nil {
		for _, value := range many {
			if value == expected {
				return true
			}
		}
	}
	return false
}

func numericTime(value any) (int64, bool) {
	switch current := value.(type) {
	case float64:
		return int64(current), true
	case string:
		parsed, err := strconv.ParseInt(current, 10, 64)
		return parsed, err == nil
	case json.Number:
		parsed, err := current.Int64()
		return parsed, err == nil
	default:
		return 0, false
	}
}

func validPrincipalID(value string) bool {
	if len(value) == 0 || len(value) > 256 {
		return false
	}
	for _, r := range value {
		if r < 0x21 || r == 0x7f {
			return false
		}
	}
	return true
}

func validProjectedToken(token string) bool {
	return len(token) >= 16 && len(token) <= 16384 && !strings.ContainsAny(token, " \t\r\n")
}

// applyOrganizationAuth attaches outbound credentials for Organization calls.
// When SERVICE_IDENTITY_TOKEN_FILE is configured, it reads the kubelet-projected
// token on every request (honoring atomic rotations) and sends
// "Authorization: Kubernetes <token>" without silently falling back to static
// secrets. When unset, it falls back to legacy ORG_INTERNAL_TOKEN.
func (a *Authenticator) applyOrganizationAuth(headers http.Header) error {
	unavailable := &Fault{Status: http.StatusServiceUnavailable, Code: "authorization_unavailable", Message: "权限服务认证凭据不可用"}
	if path := strings.TrimSpace(a.config.ServiceIdentityTokenFile); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return unavailable
		}
		token := strings.TrimSpace(string(raw))
		if !validProjectedToken(token) {
			return unavailable
		}
		headers.Set("Authorization", "Kubernetes "+token)
		return nil
	}
	if len(a.config.OrganizationToken) < 32 {
		return unavailable
	}
	headers.Set("X-Internal-Service", a.config.InternalServiceName)
	headers.Set("X-Organization-Internal-Token", a.config.OrganizationToken)
	return nil
}

func (a *Authenticator) checkPermission(ctx context.Context, issuer, subject, permission string) error {
	if a.config.IdentityIssuer == "" || issuer != a.config.IdentityIssuer {
		return &Fault{Status: http.StatusUnauthorized, Code: "invalid_issuer", Message: "身份不属于当前环境"}
	}
	unavailable := &Fault{Status: http.StatusServiceUnavailable, Code: "authorization_unavailable", Message: "权限服务暂时不可用"}
	if strings.TrimSpace(a.config.OrganizationURL) == "" {
		return unavailable
	}
	body, _ := json.Marshal(map[string]any{
		"principal":   map[string]string{"issuer": issuer, "sub": subject},
		"service":     a.config.PermissionServiceName,
		"permissions": []string{permission},
	})
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.config.OrganizationURL, "/")+"/internal/v1/authorization/check", bytes.NewReader(body))
	if err != nil {
		return unavailable
	}
	req.Header.Set("Content-Type", "application/json")
	if err := a.applyOrganizationAuth(req.Header); err != nil {
		return err
	}
	client := *a.config.HTTPClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(req)
	if err != nil {
		return unavailable
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return unavailable
	}
	var result struct {
		Allowed bool `json:"allowed"`
		Checks  []struct {
			Permission string `json:"permission"`
			Allowed    bool   `json:"allowed"`
		} `json:"checks"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 16384)).Decode(&result) != nil {
		return unavailable
	}
	if !result.Allowed || len(result.Checks) != 1 || result.Checks[0].Permission != permission || !result.Checks[0].Allowed {
		return &Fault{Status: http.StatusForbidden, Code: "permission_denied", Message: "暂无文件管理权限"}
	}
	return nil
}
