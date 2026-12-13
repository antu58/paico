package app

import (
	"crypto/ecdsa"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"math/big"
	"time"
)

func signAppleClientSecret(provider IdentityProvider, now time.Time) (string, error) {
	teamID := provider.Config["team_id"]
	keyID := provider.Config["key_id"]
	privateKeyPEM := provider.SecretConfig["private_key"]
	if teamID == "" || keyID == "" || privateKeyPEM == "" {
		return "", errors.New("apple identity provider requires upstream_client_secret or team_id, key_id, and private_key")
	}

	privateKey, err := parseECDSAPrivateKey([]byte(privateKeyPEM))
	if err != nil {
		return "", err
	}

	header := map[string]string{
		"alg": "ES256",
		"kid": keyID,
		"typ": "JWT",
	}
	claims := map[string]any{
		"iss": teamID,
		"iat": unix(now),
		"exp": unix(now.Add(180 * 24 * time.Hour)),
		"aud": "https://appleid.apple.com",
		"sub": provider.UpstreamClientID,
	}

	headerJSON, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}

	signingInput := base64.RawURLEncoding.EncodeToString(headerJSON) + "." + base64.RawURLEncoding.EncodeToString(claimsJSON)
	digest := sha256.Sum256([]byte(signingInput))
	r, s, err := ecdsa.Sign(rand.Reader, privateKey, digest[:])
	if err != nil {
		return "", err
	}
	signature := append(padECDSAInt(r, 32), padECDSAInt(s, 32)...)
	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func parseECDSAPrivateKey(input []byte) (*ecdsa.PrivateKey, error) {
	block, _ := pem.Decode(input)
	if block == nil {
		return nil, errors.New("invalid apple private key pem")
	}

	if key, err := x509.ParsePKCS8PrivateKey(block.Bytes); err == nil {
		if privateKey, ok := key.(*ecdsa.PrivateKey); ok {
			return privateKey, nil
		}
	}
	if privateKey, err := x509.ParseECPrivateKey(block.Bytes); err == nil {
		return privateKey, nil
	}
	return nil, errors.New("invalid apple private key")
}

func padECDSAInt(value *big.Int, size int) []byte {
	bytes := value.Bytes()
	if len(bytes) >= size {
		return bytes
	}
	padded := make([]byte, size)
	copy(padded[size-len(bytes):], bytes)
	return padded
}
