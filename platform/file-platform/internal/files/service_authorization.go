package files

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

func (a *Authenticator) projectedPrincipal(ctx context.Context, token, permission string) (Principal, error) {
	unavailable := &Fault{Status: http.StatusServiceUnavailable, Code: "authorization_unavailable", Message: "服务权限验证暂时不可用"}
	if strings.TrimSpace(a.config.OrganizationURL) == "" {
		return Principal{}, unavailable
	}
	permissions := []string{}
	if permission != "" {
		permissions = append(permissions, permission)
	}
	body, _ := json.Marshal(map[string]any{
		"credential":  token,
		"service":     a.config.PermissionServiceName,
		"permissions": permissions,
	})
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	r, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(a.config.OrganizationURL, "/")+"/internal/v1/service-authorization/check", bytes.NewReader(body))
	if err != nil {
		return Principal{}, unavailable
	}
	r.Header.Set("Content-Type", "application/json")
	if err := a.applyOrganizationAuth(r.Header); err != nil {
		return Principal{}, err
	}
	client := *a.config.HTTPClient
	client.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	response, err := client.Do(r)
	if err != nil {
		return Principal{}, unavailable
	}
	defer response.Body.Close()
	if response.StatusCode == http.StatusUnauthorized {
		return Principal{}, &Fault{Status: http.StatusUnauthorized, Code: "invalid_service_identity", Message: "服务身份无效或已过期"}
	}
	if response.StatusCode != http.StatusOK {
		return Principal{}, unavailable
	}
	var result struct {
		Allowed   bool `json:"allowed"`
		Principal struct {
			Issuer string `json:"issuer"`
			Sub    string `json:"sub"`
		} `json:"principal"`
		Checks []struct {
			Permission string `json:"permission"`
			Allowed    bool   `json:"allowed"`
		} `json:"checks"`
	}
	if json.NewDecoder(io.LimitReader(response.Body, 16384)).Decode(&result) != nil {
		return Principal{}, unavailable
	}
	if !result.Allowed || len(result.Checks) != len(permissions) || (permission != "" && (!result.Checks[0].Allowed || result.Checks[0].Permission != permission)) {
		return Principal{}, &Fault{Status: http.StatusForbidden, Code: "permission_denied", Message: "服务未获文件操作权限"}
	}
	if result.Principal.Issuer == "" || !strings.HasPrefix(result.Principal.Sub, "system:serviceaccount:") || !validPrincipalID(result.Principal.Sub) {
		return Principal{}, unavailable
	}
	return Principal{Type: "SERVICE", ID: result.Principal.Sub, Issuer: result.Principal.Issuer}, nil
}
