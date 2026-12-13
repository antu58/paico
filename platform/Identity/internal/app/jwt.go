package app

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"slices"
	"strings"
	"time"
)

func (a *App) signJWT(claims map[string]any) (string, error) {
	signingKey, err := a.signingKeys.ActiveKey(time.Now())
	if err != nil {
		return "", err
	}

	header := map[string]string{
		"alg": "RS256",
		"typ": "JWT",
		"kid": signingKey.KID,
	}

	headerJSON, err := json.Marshal(header)
	if err != nil {
		return "", err
	}
	claimsJSON, err := json.Marshal(claims)
	if err != nil {
		return "", err
	}

	encodedHeader := base64.RawURLEncoding.EncodeToString(headerJSON)
	encodedClaims := base64.RawURLEncoding.EncodeToString(claimsJSON)
	signingInput := encodedHeader + "." + encodedClaims

	digest := sha256.Sum256([]byte(signingInput))
	signature, err := rsa.SignPKCS1v15(rand.Reader, signingKey.PrivateKey, crypto.SHA256, digest[:])
	if err != nil {
		return "", err
	}

	return signingInput + "." + base64.RawURLEncoding.EncodeToString(signature), nil
}

func (a *App) jwks() map[string]any {
	keys := a.signingKeys.PublicKeys(time.Now())
	slices.SortFunc(keys, func(left, right *SigningKey) int {
		return strings.Compare(left.KID, right.KID)
	})

	jwks := make([]map[string]string, 0, len(keys))
	for _, key := range keys {
		publicKey := key.PrivateKey.Public().(*rsa.PublicKey)
		jwks = append(jwks, map[string]string{
			"kty": "RSA",
			"use": "sig",
			"kid": key.KID,
			"alg": "RS256",
			"n":   base64.RawURLEncoding.EncodeToString(publicKey.N.Bytes()),
			"e":   base64.RawURLEncoding.EncodeToString(big.NewInt(int64(publicKey.E)).Bytes()),
		})
	}

	return map[string]any{
		"keys": jwks,
	}
}

func unix(t time.Time) int64 {
	return t.Unix()
}
