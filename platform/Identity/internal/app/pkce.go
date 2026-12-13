package app

import (
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

const pkceMethodS256 = "S256"

func validatePKCEChallenge(challenge, method string) error {
	challenge = strings.TrimSpace(challenge)
	method = strings.TrimSpace(method)
	if challenge == "" {
		return errors.New("code_challenge is required")
	}
	if method == "" {
		return errors.New("code_challenge_method is required")
	}
	if method != pkceMethodS256 {
		return errors.New("code_challenge_method must be S256")
	}
	if !validPKCEValue(challenge) {
		return errors.New("code_challenge is invalid")
	}
	return nil
}

func verifyPKCE(codeVerifier, challenge, method string) bool {
	codeVerifier = strings.TrimSpace(codeVerifier)
	if method != pkceMethodS256 || !validPKCEValue(codeVerifier) {
		return false
	}
	return pkceS256Challenge(codeVerifier) == challenge
}

func pkceS256Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func validPKCEValue(value string) bool {
	if len(value) < 43 || len(value) > 128 {
		return false
	}
	for _, char := range value {
		if (char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') {
			continue
		}
		switch char {
		case '-', '.', '_', '~':
			continue
		default:
			return false
		}
	}
	return true
}
