package app

import (
	"crypto"
	"crypto/rsa"
	"crypto/sha256"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

type authenticatedAccessTokenPrincipal struct {
	Client      Client
	Token       AccessToken
	Claims      map[string]any
	User        User
	HasUser     bool
	Workload    WorkloadIdentity
	HasWorkload bool
}

func (a *App) authenticatedUser(r *http.Request) (User, AccessToken, error) {
	principal, err := a.authenticatedUserPrincipal(r)
	return principal.User, principal.Token, err
}

func (a *App) authenticatedUserPrincipal(r *http.Request) (authenticatedAccessTokenPrincipal, error) {
	tokenText := bearerToken(r.Header.Get("Authorization"))
	if tokenText == "" {
		return authenticatedAccessTokenPrincipal{}, errors.New("missing bearer token")
	}

	now := time.Now()
	principal, err := a.authenticateAccessTokenPrincipal(tokenText, now)
	if err != nil || principalType(principal.Token) != "user" || !principal.HasUser {
		return authenticatedAccessTokenPrincipal{}, errors.New("invalid bearer token")
	}
	return principal, nil
}

func (a *App) authenticatedAccessToken(tokenText string, now time.Time) (AccessToken, map[string]any, error) {
	principal, err := a.authenticateAccessTokenPrincipal(tokenText, now)
	if err != nil {
		return AccessToken{}, nil, err
	}
	return principal.Token, principal.Claims, nil
}

func (a *App) authenticateAccessTokenPrincipal(tokenText string, now time.Time) (authenticatedAccessTokenPrincipal, error) {
	claims, err := a.validateAccessTokenJWT(tokenText, now)
	if err != nil {
		return authenticatedAccessTokenPrincipal{}, err
	}
	token, err := a.store.AccessToken(tokenText, now)
	if err != nil || accessTokenStateMatchesClaims(token, claims) != nil {
		return authenticatedAccessTokenPrincipal{}, errors.New("invalid access token state")
	}
	client, ok := a.store.Client(token.ClientID)
	if !ok || client.Disabled {
		return authenticatedAccessTokenPrincipal{}, errors.New("client not found or disabled")
	}
	subject, ok := stringClaim(claims, "sub")
	if !ok {
		return authenticatedAccessTokenPrincipal{}, errors.New("missing subject")
	}
	if token.Subject != "" && token.Subject != subject {
		return authenticatedAccessTokenPrincipal{}, errors.New("subject mismatch")
	}
	principal := authenticatedAccessTokenPrincipal{
		Client: client,
		Token:  token,
		Claims: claims,
	}
	switch principalType(token) {
	case "user":
		user, exists := a.store.User(token.UserID)
		if !exists || user.Disabled || subject != user.Subject {
			return authenticatedAccessTokenPrincipal{}, errors.New("user not found or disabled")
		}
		if token.CredentialType != "" {
			if token.CredentialType != personalAccessTokenCredentialType || token.CredentialID == "" {
				return authenticatedAccessTokenPrincipal{}, errors.New("invalid user credential")
			}
			credential, err := a.store.PersonalAccessToken(token.CredentialID)
			if err != nil || credential.UserID != user.ID || credential.RevokedAt != nil ||
				(credential.ExpiresAt != nil && !now.Before(*credential.ExpiresAt)) ||
				(token.AdminAutomation && !credential.AdminEnabled) {
				return authenticatedAccessTokenPrincipal{}, errors.New("invalid user credential")
			}
		}
		principal.User = user
		principal.HasUser = true
	case "workload":
		if client.WorkloadID == "" || token.CredentialType != oauthClientCredentialType || token.CredentialID == "" {
			return authenticatedAccessTokenPrincipal{}, errors.New("invalid workload token")
		}
		workload, err := a.store.Workload(client.WorkloadID)
		if err != nil || workload.Disabled || workload.Subject != subject {
			return authenticatedAccessTokenPrincipal{}, errors.New("workload not found or disabled")
		}
		credential, err := a.store.OAuthClientCredential(token.CredentialID)
		if err != nil || credential.ClientID != client.ID || credential.RevokedAt != nil ||
			(credential.ExpiresAt != nil && !now.Before(*credential.ExpiresAt)) {
			return authenticatedAccessTokenPrincipal{}, errors.New("invalid workload credential")
		}
		principal.Workload = workload
		principal.HasWorkload = true
	default:
		return authenticatedAccessTokenPrincipal{}, errors.New("unsupported principal type")
	}
	return principal, nil
}

func principalType(token AccessToken) string {
	if token.PrincipalType == "" {
		return "user"
	}
	return token.PrincipalType
}

func (a *App) validateAccessTokenJWT(tokenText string, now time.Time) (map[string]any, error) {
	header, claims, signingInput, signature, err := parseJWT(tokenText)
	if err != nil {
		return nil, err
	}
	if header.Algorithm != "RS256" {
		return nil, errors.New("unsupported access_token alg")
	}
	publicKey, err := a.signingKeys.VerificationKey(header.KeyID, now)
	if err != nil {
		return nil, err
	}
	if err := verifyRS256(publicKey, signingInput, signature); err != nil {
		return nil, err
	}
	issuer, ok := stringClaim(claims, "iss")
	if !ok || issuer != a.config.Issuer {
		return nil, errors.New("access_token issuer mismatch")
	}
	tokenUse, ok := stringClaim(claims, "token_use")
	if !ok || tokenUse != "access_token" {
		return nil, errors.New("invalid token_use")
	}
	if !expiryValid(claims["exp"], now, jwtClockSkew) {
		return nil, errors.New("access_token expired")
	}
	if !issuedAtValid(claims["iat"], now, jwtClockSkew) {
		return nil, errors.New("access_token iat is invalid")
	}
	if !notBeforeValid(claims["nbf"], now, jwtClockSkew) {
		return nil, errors.New("access_token is not valid yet")
	}
	if _, ok := stringClaim(claims, "sub"); !ok {
		return nil, errors.New("access_token missing sub")
	}
	if len(audienceList(claims["aud"])) == 0 {
		return nil, errors.New("access_token missing audience")
	}
	return claims, nil
}

func verifyRS256(publicKey *rsa.PublicKey, signingInput string, signature []byte) error {
	digest := sha256.Sum256([]byte(signingInput))
	return rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], signature)
}

func accessTokenStateMatchesClaims(token AccessToken, claims map[string]any) error {
	if token.JTI != "" {
		jti, ok := stringClaim(claims, "jti")
		if !ok || jti != token.JTI {
			return errors.New("jti mismatch")
		}
	}
	if token.ClientID != "" {
		clientID, ok := stringClaim(claims, "client_id")
		if !ok || clientID != token.ClientID {
			return errors.New("client_id mismatch")
		}
	}
	if token.Audience != "" && !slices.Contains(audienceList(claims["aud"]), token.Audience) {
		return errors.New("audience mismatch")
	}
	if token.SessionFamilyID != "" {
		sessionID, ok := stringClaim(claims, "sid")
		if !ok || sessionID != token.SessionFamilyID {
			return errors.New("sid mismatch")
		}
	}
	if token.CredentialType != "" {
		credentialType, ok := stringClaim(claims, "credential_type")
		if !ok || credentialType != token.CredentialType {
			return errors.New("credential_type mismatch")
		}
		credentialID, ok := stringClaim(claims, "credential_id")
		if !ok || credentialID != token.CredentialID {
			return errors.New("credential_id mismatch")
		}
		if boolClaim(claims, "admin_automation") != token.AdminAutomation {
			return errors.New("admin_automation mismatch")
		}
	}
	if token.PrincipalType != "" {
		value, ok := stringClaim(claims, "principal_type")
		if !ok || value != token.PrincipalType {
			return errors.New("principal_type mismatch")
		}
	}
	scope, _ := stringClaim(claims, "scope")
	if strings.Join(token.Scope, " ") != scope {
		return errors.New("scope mismatch")
	}
	return nil
}
