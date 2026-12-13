package gateway

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strings"

	"github.com/antu58/paico/platform/gateway/internal/config"
)

type operationAuthError struct {
	Status  int
	Code    string
	Message string
	Header  string
}

func (g *Gateway) authorizeOperation(ctx context.Context, request *http.Request, route *runtimeRoute, operation config.OperationConfig) (http.Header, *operationAuthError) {
	security := operation.Security
	anonymous := operationSecurityAllowsAnonymous(security)
	if len(security.Alternatives) == 0 {
		return operationHeaders(nil, operation), nil
	}
	accessKey, err := extractAccessKey(request.Header)
	if err != nil {
		if anonymous && errors.Is(err, errMissingAccessKey) {
			return operationHeaders(nil, operation), nil
		}
		return nil, &operationAuthError{Status: http.StatusUnauthorized, Code: "unauthorized", Message: err.Error(), Header: `Bearer realm="gateway"`}
	}
	claims, err := g.identity.Introspect(ctx, accessKey, route.config.ResourceURI)
	if err != nil {
		var serviceError *identityError
		if errors.As(err, &serviceError) && serviceError.Temporary {
			return nil, &operationAuthError{Status: http.StatusServiceUnavailable, Code: "identity_unavailable", Message: serviceError.Message}
		}
		return nil, &operationAuthError{Status: http.StatusUnauthorized, Code: "invalid_access_token", Message: errInvalidAccessKey.Error(), Header: `Bearer error="invalid_token"`}
	}
	if principalType := strings.TrimSpace(stringClaim(claims, "principal_type")); principalType != "" && principalType != "user" {
		return nil, &operationAuthError{
			Status:  http.StatusForbidden,
			Code:    "workload_principal_not_supported",
			Message: "gateway only authenticates end-user traffic; use Kubernetes Projected ServiceAccount Tokens and NetworkPolicy for service-to-service communication",
		}
	}
	tokenScopes := strings.Fields(stringClaim(claims, "scope"))
	for _, alternative := range security.Alternatives {
		if len(alternative.Requirements) == 0 {
			continue
		}
		required := alternative.Requirements[0].Scopes
		if slices.ContainsFunc(required, func(scope string) bool { return !slices.Contains(tokenScopes, scope) }) {
			continue
		}
		return operationHeaders(claims, operation), nil
	}
	return nil, &operationAuthError{
		Status: http.StatusForbidden, Code: "insufficient_scope", Message: "access token does not satisfy the operation security requirements",
		Header: `Bearer error="insufficient_scope"`,
	}
}

func operationSecurityAllowsAnonymous(security config.OperationSecurityConfig) bool {
	if len(security.Alternatives) == 0 {
		return true
	}
	return slices.ContainsFunc(security.Alternatives, func(alternative config.SecurityAlternativeConfig) bool {
		return len(alternative.Requirements) == 0
	})
}

func operationHeaders(claims map[string]any, operation config.OperationConfig) http.Header {
	var headers http.Header
	if claims == nil {
		headers = make(http.Header)
	} else {
		headers = principalHeaders(claims)
	}
	headers.Set("X-Gateway-Operation-ID", operation.OperationID)
	return headers
}

func stringClaim(claims map[string]any, name string) string {
	value, _ := claims[name].(string)
	return value
}
