package app

import (
	"errors"
	"strings"
	"testing"
)

func TestParseOIDCClaimsRejectsDuplicateFields(t *testing.T) {
	t.Parallel()
	_, err := parseOIDCClaims(`{"userinfo":{"email":{"essential":true,"essential":false}}}`)
	if err == nil || !strings.Contains(err.Error(), "duplicate json field") {
		t.Fatalf("parseOIDCClaims error = %v, want duplicate field rejection", err)
	}
}

func TestValidateOIDCClaimsForUserRejectsValueMismatch(t *testing.T) {
	user := User{
		Subject:       "usr_test",
		Email:         "alice@example.com",
		EmailVerified: true,
	}
	claims := OIDCClaimsRequest{
		IDToken: map[string]OIDCClaimRequest{
			"email": {Essential: true, Value: "bob@example.com"},
		},
	}

	err := validateOIDCClaimsForUser(user, claims)
	if !errors.Is(err, errOIDCClaimsNotSatisfied) {
		t.Fatalf("validateOIDCClaimsForUser error = %v, want oidc claims not satisfied", err)
	}
}

func TestValidateOIDCClaimSetAgainstValuesAcceptsMatchingValues(t *testing.T) {
	requested := map[string]OIDCClaimRequest{
		"email_verified": {Value: "true"},
		"amr":            {Values: []string{"otp"}},
	}
	values := map[string]any{
		"email_verified": true,
		"amr":            []string{"otp"},
	}

	if err := validateOIDCClaimSetAgainstValues("id_token", requested, values); err != nil {
		t.Fatalf("validateOIDCClaimSetAgainstValues error = %v, want nil", err)
	}
}
