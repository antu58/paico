package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"strconv"
	"strings"
)

const (
	responseModeQuery    = "query"
	responseModeFormPost = "form_post"
)

var supportedPromptValues = []string{"none", "login"}

var errOIDCClaimsNotSatisfied = errors.New("oidc claims not satisfied")

type OIDCClaimsRequest struct {
	IDToken  map[string]OIDCClaimRequest `json:"id_token,omitempty"`
	UserInfo map[string]OIDCClaimRequest `json:"userinfo,omitempty"`
}

type OIDCClaimRequest struct {
	Essential bool     `json:"essential,omitempty"`
	Value     string   `json:"value,omitempty"`
	Values    []string `json:"values,omitempty"`
}

func parsePrompt(value string) ([]string, error) {
	prompts := dedupeTrimmed(strings.Fields(value))
	if len(prompts) == 0 {
		return nil, nil
	}
	for _, prompt := range prompts {
		if !slices.Contains(supportedPromptValues, prompt) {
			return nil, errors.New("unsupported prompt value: " + prompt)
		}
	}
	if slices.Contains(prompts, "none") && len(prompts) > 1 {
		return nil, errors.New("prompt none cannot be combined with other prompt values")
	}
	return prompts, nil
}

func parseMaxAge(value string) (*int, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return nil, nil
	}
	seconds, err := strconv.Atoi(value)
	if err != nil || seconds < 0 {
		return nil, errors.New("max_age must be a non-negative integer")
	}
	return &seconds, nil
}

func normalizeResponseMode(value string) (string, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return responseModeQuery, nil
	}
	switch value {
	case responseModeQuery, responseModeFormPost:
		return value, nil
	default:
		return "", errors.New("unsupported response_mode: " + value)
	}
}

func parseOIDCClaims(value string) (OIDCClaimsRequest, error) {
	value = strings.TrimSpace(value)
	if value == "" {
		return OIDCClaimsRequest{}, nil
	}
	if err := rejectDuplicateJSONKeys([]byte(value)); err != nil {
		return OIDCClaimsRequest{}, fmt.Errorf("claims: %w", err)
	}

	var root map[string]json.RawMessage
	if err := json.Unmarshal([]byte(value), &root); err != nil {
		return OIDCClaimsRequest{}, errors.New("claims must be a JSON object")
	}

	var claims OIDCClaimsRequest
	for section, raw := range root {
		switch section {
		case "id_token":
			parsed, err := parseOIDCClaimSet(raw)
			if err != nil {
				return OIDCClaimsRequest{}, fmt.Errorf("invalid id_token claims: %w", err)
			}
			claims.IDToken = parsed
		case "userinfo":
			parsed, err := parseOIDCClaimSet(raw)
			if err != nil {
				return OIDCClaimsRequest{}, fmt.Errorf("invalid userinfo claims: %w", err)
			}
			claims.UserInfo = parsed
		default:
			return OIDCClaimsRequest{}, errors.New("claims only supports id_token and userinfo sections")
		}
	}
	return claims, nil
}

func encodeOIDCClaims(claims OIDCClaimsRequest) string {
	if len(claims.IDToken) == 0 && len(claims.UserInfo) == 0 {
		return ""
	}
	data, err := json.Marshal(claims)
	if err != nil {
		return ""
	}
	return string(data)
}

func parseOIDCClaimSet(raw json.RawMessage) (map[string]OIDCClaimRequest, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var rawClaims map[string]json.RawMessage
	if err := json.Unmarshal(raw, &rawClaims); err != nil {
		return nil, errors.New("claim section must be a JSON object")
	}
	claims := make(map[string]OIDCClaimRequest, len(rawClaims))
	for name, rawClaim := range rawClaims {
		request, err := parseOIDCClaimRequest(rawClaim)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if !supportedOIDCClaim(name) && request.Essential {
			return nil, errors.New("unsupported essential claim: " + name)
		}
		claims[name] = request
	}
	return claims, nil
}

func parseOIDCClaimRequest(raw json.RawMessage) (OIDCClaimRequest, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return OIDCClaimRequest{}, nil
	}
	var payload struct {
		Essential bool            `json:"essential"`
		Value     json.RawMessage `json:"value"`
		Values    json.RawMessage `json:"values"`
	}
	if err := json.Unmarshal(raw, &payload); err != nil {
		return OIDCClaimRequest{}, errors.New("claim request must be null or an object")
	}

	value, hasValue, err := parseOIDCClaimValue(payload.Value)
	if err != nil {
		return OIDCClaimRequest{}, err
	}
	values, err := parseOIDCClaimValues(payload.Values)
	if err != nil {
		return OIDCClaimRequest{}, err
	}
	request := OIDCClaimRequest{
		Essential: payload.Essential,
		Values:    values,
	}
	if hasValue {
		request.Value = value
	}
	return request, nil
}

func parseOIDCClaimValue(raw json.RawMessage) (string, bool, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return "", false, nil
	}
	var value any
	if err := json.Unmarshal(raw, &value); err != nil {
		return "", false, errors.New("claim value must be a JSON scalar")
	}
	switch typed := value.(type) {
	case string:
		return strings.TrimSpace(typed), true, nil
	case bool:
		return strconv.FormatBool(typed), true, nil
	case float64:
		return strconv.FormatFloat(typed, 'f', -1, 64), true, nil
	default:
		return "", false, errors.New("claim value must be a string, boolean, or number")
	}
}

func parseOIDCClaimValues(raw json.RawMessage) ([]string, error) {
	if len(raw) == 0 || string(raw) == "null" {
		return nil, nil
	}
	var values []json.RawMessage
	if err := json.Unmarshal(raw, &values); err != nil {
		return nil, errors.New("claim values must be an array")
	}
	result := make([]string, 0, len(values))
	for _, rawValue := range values {
		value, ok, err := parseOIDCClaimValue(rawValue)
		if err != nil {
			return nil, err
		}
		if ok {
			result = append(result, value)
		}
	}
	return dedupeTrimmed(result), nil
}

func supportedOIDCClaim(name string) bool {
	switch name {
	case "sub", "name", "email", "email_verified", "phone_number", "phone_number_verified",
		"iss", "aud", "exp", "iat", "nbf", "auth_time", "nonce", "azp", "amr", "acr":
		return true
	default:
		return false
	}
}

func validateOIDCClaimsForUser(user User, claims OIDCClaimsRequest) error {
	if err := validateOIDCUserClaimSet(user, "id_token", claims.IDToken); err != nil {
		return err
	}
	return validateOIDCUserClaimSet(user, "userinfo", claims.UserInfo)
}

func validateOIDCUserClaimSet(user User, section string, requested map[string]OIDCClaimRequest) error {
	for name, request := range requested {
		value, ok := oidcUserClaimValue(user, name)
		if !ok {
			if request.Essential && supportedOIDCClaim(name) && !oidcProtocolClaim(name) {
				return fmt.Errorf("%w: %s claim %q is not available", errOIDCClaimsNotSatisfied, section, name)
			}
			continue
		}
		if err := validateOIDCClaimValue(section, name, request, claimValueStrings(value)); err != nil {
			return err
		}
	}
	return nil
}

func validateOIDCClaimSetAgainstValues(section string, requested map[string]OIDCClaimRequest, values map[string]any) error {
	for name, request := range requested {
		value, ok := values[name]
		if !ok {
			if request.Essential {
				return fmt.Errorf("%w: %s claim %q is not available", errOIDCClaimsNotSatisfied, section, name)
			}
			continue
		}
		if err := validateOIDCClaimValue(section, name, request, claimValueStrings(value)); err != nil {
			return err
		}
	}
	return nil
}

func validateOIDCClaimValue(section, name string, request OIDCClaimRequest, actualValues []string) error {
	if request.Value != "" && !slices.Contains(actualValues, request.Value) {
		return fmt.Errorf("%w: %s claim %q does not match requested value", errOIDCClaimsNotSatisfied, section, name)
	}
	if len(request.Values) > 0 && !hasAnyString(actualValues, request.Values) {
		return fmt.Errorf("%w: %s claim %q does not match requested values", errOIDCClaimsNotSatisfied, section, name)
	}
	return nil
}

func oidcUserClaimValue(user User, name string) (any, bool) {
	switch name {
	case "sub":
		return user.Subject, true
	case "name":
		return user.Name, true
	case "email":
		if user.Email == "" {
			return nil, false
		}
		return user.Email, true
	case "email_verified":
		if user.Email == "" {
			return nil, false
		}
		return user.EmailVerified, true
	case "phone_number":
		if user.Phone == "" {
			return nil, false
		}
		return user.Phone, true
	case "phone_number_verified":
		if user.Phone == "" {
			return nil, false
		}
		return user.PhoneVerified, true
	default:
		return nil, false
	}
}

func oidcProtocolClaim(name string) bool {
	switch name {
	case "iss", "aud", "exp", "iat", "nbf", "auth_time", "nonce", "azp", "amr", "acr":
		return true
	default:
		return false
	}
}

func claimValueStrings(value any) []string {
	switch typed := value.(type) {
	case string:
		return []string{typed}
	case bool:
		return []string{strconv.FormatBool(typed)}
	case int:
		return []string{strconv.Itoa(typed)}
	case int64:
		return []string{strconv.FormatInt(typed, 10)}
	case float64:
		return []string{strconv.FormatFloat(typed, 'f', -1, 64)}
	case []string:
		return typed
	case []any:
		values := make([]string, 0, len(typed))
		for _, item := range typed {
			values = append(values, claimValueStrings(item)...)
		}
		return values
	default:
		return []string{fmt.Sprint(typed)}
	}
}

func hasAnyString(values []string, candidates []string) bool {
	for _, value := range values {
		if slices.Contains(candidates, value) {
			return true
		}
	}
	return false
}

func requestedPromptText(prompts []string) string {
	if len(prompts) == 0 {
		return ""
	}
	return strings.Join(prompts, " ")
}

func addAuthorizeParam(values url.Values, key, value string) {
	if strings.TrimSpace(value) != "" {
		values.Set(key, value)
	}
}
