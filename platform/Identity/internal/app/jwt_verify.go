package app

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"math/big"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
)

const jwtClockSkew = time.Minute

type jwtHeader struct {
	Algorithm string `json:"alg"`
	KeyID     string `json:"kid"`
}

type jwksDocument struct {
	Keys []jwk `json:"keys"`
}

type jwk struct {
	KeyType string `json:"kty"`
	KeyID   string `json:"kid"`
	Use     string `json:"use"`
	Alg     string `json:"alg"`
	N       string `json:"n"`
	E       string `json:"e"`
	Crv     string `json:"crv"`
	X       string `json:"x"`
	Y       string `json:"y"`
}

type JWKSCache struct {
	mu                 sync.Mutex
	client             *http.Client
	ttl                time.Duration
	minRefreshInterval time.Duration
	negativeTTL        time.Duration
	documents          map[string]jwksCacheEntry
	inflight           map[string]*jwksFetch
	negativeKeys       map[string]time.Time
}

type jwksCacheEntry struct {
	document  jwksDocument
	fetchedAt time.Time
	expiresAt time.Time
}

type jwksFetch struct {
	done     chan struct{}
	document jwksDocument
	err      error
}

const maxNegativeJWKSKeys = 1024

func NewJWKSCache(client *http.Client, ttl time.Duration) *JWKSCache {
	if client == nil {
		client = newExternalHTTPClient(10 * time.Second)
	}
	if ttl <= 0 {
		ttl = 5 * time.Minute
	}
	return &JWKSCache{
		client:             client,
		ttl:                ttl,
		minRefreshInterval: 30 * time.Second,
		negativeTTL:        time.Minute,
		documents:          make(map[string]jwksCacheEntry),
		inflight:           make(map[string]*jwksFetch),
		negativeKeys:       make(map[string]time.Time),
	}
}

func (a *App) validateUpstreamIDToken(provider IdentityProvider, token, nonce string, now time.Time) (map[string]any, error) {
	header, claims, signingInput, signature, err := parseJWT(token)
	if err != nil {
		return nil, err
	}

	if provider.JWKSURI == "" {
		return nil, errors.New("identity provider missing jwks_uri")
	}
	key, err := a.jwksCache.Key(context.Background(), provider.JWKSURI, header)
	if err != nil {
		return nil, err
	}
	if err := verifyJWTSignature(key, header, signingInput, signature); err != nil {
		return nil, err
	}

	issuer, ok := stringClaim(claims, "iss")
	if !ok || strings.TrimRight(issuer, "/") != strings.TrimRight(provider.Issuer, "/") {
		return nil, errors.New("id_token issuer mismatch")
	}
	audiences := audienceList(claims["aud"])
	if !slices.Contains(audiences, provider.UpstreamClientID) {
		return nil, errors.New("id_token audience mismatch")
	}
	if len(audiences) > 1 || claims["azp"] != nil {
		azp, ok := stringClaim(claims, "azp")
		if !ok || azp != provider.UpstreamClientID {
			return nil, errors.New("id_token authorized party mismatch")
		}
	}
	if !expiryValid(claims["exp"], now, jwtClockSkew) {
		return nil, errors.New("id_token expired")
	}
	if !issuedAtValid(claims["iat"], now, jwtClockSkew) {
		return nil, errors.New("id_token iat is invalid")
	}
	if !notBeforeValid(claims["nbf"], now, jwtClockSkew) {
		return nil, errors.New("id_token is not valid yet")
	}
	if nonce != "" {
		tokenNonce, ok := stringClaim(claims, "nonce")
		if !ok || tokenNonce != nonce {
			return nil, errors.New("id_token nonce mismatch")
		}
	}
	return claims, nil
}

func parseJWT(token string) (jwtHeader, map[string]any, string, []byte, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return jwtHeader{}, nil, "", nil, errors.New("invalid jwt format")
	}

	headerJSON, err := base64.RawURLEncoding.DecodeString(parts[0])
	if err != nil {
		return jwtHeader{}, nil, "", nil, errors.New("invalid jwt header")
	}
	claimsJSON, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return jwtHeader{}, nil, "", nil, errors.New("invalid jwt claims")
	}
	signature, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return jwtHeader{}, nil, "", nil, errors.New("invalid jwt signature")
	}

	var header jwtHeader
	if err := json.Unmarshal(headerJSON, &header); err != nil {
		return jwtHeader{}, nil, "", nil, errors.New("invalid jwt header json")
	}
	var claims map[string]any
	decoder := json.NewDecoder(strings.NewReader(string(claimsJSON)))
	decoder.UseNumber()
	if err := decoder.Decode(&claims); err != nil {
		return jwtHeader{}, nil, "", nil, errors.New("invalid jwt claims json")
	}

	return header, claims, parts[0] + "." + parts[1], signature, nil
}

func verifyJWTSignature(key jwk, header jwtHeader, signingInput string, signature []byte) error {
	digest := sha256.Sum256([]byte(signingInput))

	if key.Use != "" && key.Use != "sig" {
		return errors.New("jwks key is not for signatures")
	}
	if key.Alg != "" && key.Alg != header.Algorithm {
		return errors.New("jwks key alg mismatch")
	}

	switch header.Algorithm {
	case "RS256":
		publicKey, err := rsaPublicKey(key)
		if err != nil {
			return err
		}
		return rsa.VerifyPKCS1v15(publicKey, crypto.SHA256, digest[:], signature)
	case "ES256":
		publicKey, err := ecdsaPublicKey(key)
		if err != nil {
			return err
		}
		if len(signature) != 64 {
			return errors.New("invalid ES256 signature length")
		}
		r := new(big.Int).SetBytes(signature[:32])
		s := new(big.Int).SetBytes(signature[32:])
		if !ecdsa.Verify(publicKey, digest[:], r, s) {
			return errors.New("invalid ES256 signature")
		}
		return nil
	default:
		return errors.New("unsupported id_token alg: " + header.Algorithm)
	}
}

func (c *JWKSCache) Key(ctx context.Context, jwksURI string, header jwtHeader) (jwk, error) {
	if header.KeyID == "" {
		return jwk{}, errors.New("id_token header missing kid")
	}
	document, err := c.document(ctx, jwksURI, false)
	if err != nil {
		return jwk{}, err
	}
	if key, ok := document.key(header.KeyID); ok {
		return key, nil
	}

	negativeKey := jwksURI + "\x00" + header.KeyID
	now := time.Now()
	c.mu.Lock()
	if expiresAt, ok := c.negativeKeys[negativeKey]; ok && now.Before(expiresAt) {
		c.mu.Unlock()
		return jwk{}, errors.New("jwks key not found")
	}
	delete(c.negativeKeys, negativeKey)
	if entry, ok := c.documents[jwksURI]; ok && now.Sub(entry.fetchedAt) < c.minRefreshInterval {
		c.rememberNegativeKeyLocked(negativeKey, now)
		c.mu.Unlock()
		return jwk{}, errors.New("jwks key not found")
	}
	c.mu.Unlock()

	document, err = c.document(ctx, jwksURI, true)
	if err != nil {
		return jwk{}, err
	}
	if key, ok := document.key(header.KeyID); ok {
		return key, nil
	}
	c.mu.Lock()
	c.rememberNegativeKeyLocked(negativeKey, time.Now())
	c.mu.Unlock()
	return jwk{}, errors.New("jwks key not found")
}

func (c *JWKSCache) rememberNegativeKeyLocked(key string, now time.Time) {
	if len(c.negativeKeys) >= maxNegativeJWKSKeys {
		for cachedKey, expiresAt := range c.negativeKeys {
			if !now.Before(expiresAt) {
				delete(c.negativeKeys, cachedKey)
			}
		}
	}
	if len(c.negativeKeys) < maxNegativeJWKSKeys {
		c.negativeKeys[key] = now.Add(c.negativeTTL)
	}
}

func (c *JWKSCache) document(ctx context.Context, jwksURI string, forceRefresh bool) (jwksDocument, error) {
	now := time.Now()
	c.mu.Lock()
	if !forceRefresh {
		if entry, ok := c.documents[jwksURI]; ok && now.Before(entry.expiresAt) {
			document := entry.document
			c.mu.Unlock()
			return document, nil
		}
	}
	if active, ok := c.inflight[jwksURI]; ok {
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return jwksDocument{}, ctx.Err()
		case <-active.done:
			return active.document, active.err
		}
	}
	active := &jwksFetch{done: make(chan struct{})}
	c.inflight[jwksURI] = active
	c.mu.Unlock()

	document, err := c.fetch(ctx, jwksURI)
	c.mu.Lock()
	active.document = document
	active.err = err
	if err == nil {
		fetchedAt := time.Now()
		c.documents[jwksURI] = jwksCacheEntry{
			document:  document,
			fetchedAt: fetchedAt,
			expiresAt: fetchedAt.Add(c.ttl),
		}
	}
	delete(c.inflight, jwksURI)
	close(active.done)
	c.mu.Unlock()
	return document, err
}

func (c *JWKSCache) fetch(ctx context.Context, jwksURI string) (jwksDocument, error) {
	if c.client == nil {
		c.client = newExternalHTTPClient(10 * time.Second)
	}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, jwksURI, nil)
	if err != nil {
		return jwksDocument{}, err
	}

	var document jwksDocument
	if err := doExternalJSON(c.client, request, &document, externalRequestOptions{
		EndpointName: "jwks endpoint",
		Retry:        true,
	}); err != nil {
		return jwksDocument{}, err
	}
	return document, nil
}

func (d jwksDocument) key(keyID string) (jwk, bool) {
	for _, key := range d.Keys {
		if key.KeyID == keyID {
			return key, true
		}
	}
	return jwk{}, false
}

func rsaPublicKey(key jwk) (*rsa.PublicKey, error) {
	nBytes, err := base64.RawURLEncoding.DecodeString(key.N)
	if err != nil {
		return nil, errors.New("invalid rsa modulus")
	}
	eBytes, err := base64.RawURLEncoding.DecodeString(key.E)
	if err != nil {
		return nil, errors.New("invalid rsa exponent")
	}
	exponent := new(big.Int).SetBytes(eBytes).Int64()
	if exponent == 0 {
		return nil, errors.New("invalid rsa exponent")
	}
	return &rsa.PublicKey{
		N: new(big.Int).SetBytes(nBytes),
		E: int(exponent),
	}, nil
}

func ecdsaPublicKey(key jwk) (*ecdsa.PublicKey, error) {
	if key.Crv != "P-256" {
		return nil, errors.New("unsupported ec curve")
	}
	xBytes, err := base64.RawURLEncoding.DecodeString(key.X)
	if err != nil {
		return nil, errors.New("invalid ec x")
	}
	yBytes, err := base64.RawURLEncoding.DecodeString(key.Y)
	if err != nil {
		return nil, errors.New("invalid ec y")
	}
	return &ecdsa.PublicKey{
		Curve: elliptic.P256(),
		X:     new(big.Int).SetBytes(xBytes),
		Y:     new(big.Int).SetBytes(yBytes),
	}, nil
}

func audienceMatches(value any, audience string) bool {
	return slices.Contains(audienceList(value), audience)
}

func audienceList(value any) []string {
	switch typed := value.(type) {
	case string:
		if typed == "" {
			return nil
		}
		return []string{typed}
	case []any:
		audiences := make([]string, 0, len(typed))
		for _, item := range typed {
			if audience, ok := item.(string); ok && audience != "" {
				audiences = append(audiences, audience)
			}
		}
		return audiences
	case []string:
		return typed
	default:
		return nil
	}
}

func expiryValid(value any, now time.Time, skew time.Duration) bool {
	exp, ok := numericDate(value)
	return ok && now.Before(exp.Add(skew))
}

func issuedAtValid(value any, now time.Time, skew time.Duration) bool {
	iat, ok := numericDate(value)
	return ok && !iat.After(now.Add(skew))
}

func notBeforeValid(value any, now time.Time, skew time.Duration) bool {
	if value == nil {
		return true
	}
	nbf, ok := numericDate(value)
	return ok && !nbf.After(now.Add(skew))
}

func numericDate(value any) (time.Time, bool) {
	switch typed := value.(type) {
	case float64:
		return time.Unix(int64(typed), 0), true
	case json.Number:
		value, err := typed.Int64()
		return time.Unix(value, 0), err == nil
	case int64:
		return time.Unix(typed, 0), true
	case int:
		return time.Unix(int64(typed), 0), true
	default:
		return time.Time{}, false
	}
}
