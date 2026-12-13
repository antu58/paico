package app

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"strings"
)

const (
	clientSecretHashPrefix = "sha256$"
	encryptedSecretPrefix  = "enc:v1:"
	minEncryptionSecretLen = 32
)

func validateEncryptionSecrets(signingKeySecret, providerSecret string) error {
	signingKeySecret = strings.TrimSpace(signingKeySecret)
	providerSecret = strings.TrimSpace(providerSecret)
	if len(signingKeySecret) < minEncryptionSecretLen {
		return errors.New("signing key encryption key must be at least 32 characters")
	}
	if len(providerSecret) < minEncryptionSecretLen {
		return errors.New("provider secret encryption key must be at least 32 characters")
	}
	if signingKeySecret == providerSecret {
		return errors.New("signing key encryption key and provider secret encryption key must be different")
	}
	return nil
}

func hashClientSecret(secret string) (string, error) {
	secret = strings.TrimSpace(secret)
	if secret == "" {
		return "", errors.New("client_secret is required")
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return "", err
	}
	sum := sha256.Sum256(append(salt, []byte(secret)...))
	return clientSecretHashPrefix + base64.RawURLEncoding.EncodeToString(salt) + "$" + base64.RawURLEncoding.EncodeToString(sum[:]), nil
}

func verifyClientSecret(stored, secret string) bool {
	secret = strings.TrimSpace(secret)
	if secret == "" || stored == "" {
		return false
	}
	if !strings.HasPrefix(stored, clientSecretHashPrefix) {
		return false
	}

	parts := strings.Split(stored, "$")
	if len(parts) != 3 || parts[0] != strings.TrimSuffix(clientSecretHashPrefix, "$") {
		return false
	}
	salt, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return false
	}
	expected, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil {
		return false
	}
	sum := sha256.Sum256(append(salt, []byte(secret)...))
	return subtle.ConstantTimeCompare(expected, sum[:]) == 1
}

func isClientSecretHashed(secret string) bool {
	return strings.HasPrefix(secret, clientSecretHashPrefix)
}

func encryptSecret(plain, secret string) (string, error) {
	if plain == "" || strings.HasPrefix(plain, encryptedSecretPrefix) {
		return plain, nil
	}
	block, err := aes.NewCipher(secretKey(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	sealed := gcm.Seal(nonce, nonce, []byte(plain), nil)
	return encryptedSecretPrefix + base64.RawURLEncoding.EncodeToString(sealed), nil
}

func decryptSecret(value, secret string) (string, error) {
	if value == "" {
		return value, nil
	}
	if !strings.HasPrefix(value, encryptedSecretPrefix) {
		return "", errors.New("secret is not encrypted")
	}
	sealed, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(value, encryptedSecretPrefix))
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(secretKey(secret))
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	if len(sealed) <= gcm.NonceSize() {
		return "", errors.New("invalid encrypted secret")
	}
	nonce := sealed[:gcm.NonceSize()]
	ciphertext := sealed[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, ciphertext, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func encryptSecretMap(values map[string]string, secret string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	result := make(map[string]string, len(values))
	for key, value := range values {
		encrypted, err := encryptSecret(value, secret)
		if err != nil {
			return nil, err
		}
		result[key] = encrypted
	}
	return result, nil
}

func decryptSecretMap(values map[string]string, secret string) (map[string]string, error) {
	if len(values) == 0 {
		return nil, nil
	}
	result := make(map[string]string, len(values))
	for key, value := range values {
		decrypted, err := decryptSecret(value, secret)
		if err != nil {
			return nil, err
		}
		result[key] = decrypted
	}
	return result, nil
}
