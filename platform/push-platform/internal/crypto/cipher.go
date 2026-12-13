package crypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"strings"
)

const cipherVersionPrefix = "v1:"

// MasterCipher encrypts and decrypts channel secrets at rest with AES-256-GCM.
type MasterCipher struct {
	aead cipher.AEAD
}

// NewMasterCipher constructs an AES-256-GCM cipher from PUSH_MASTER_KEY.
// Supported encodings:
//   - 64-character hex string (32 bytes)
//   - standard or raw URL base64 encoding of 32 bytes
//   - raw string of at least 16 bytes (derived via SHA-256 to 32 bytes)
func NewMasterCipher(rawKey string) (*MasterCipher, error) {
	trimmed := strings.TrimSpace(rawKey)
	if trimmed == "" {
		return nil, errors.New("master key is required")
	}
	key, err := parseMasterKey(trimmed)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create aes cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create gcm aead: %w", err)
	}
	return &MasterCipher{aead: aead}, nil
}

// NewEphemeralDevCipher generates a random in-memory 32-byte key for local
// development or tests when no persistent PUSH_MASTER_KEY is configured.
func NewEphemeralDevCipher() (*MasterCipher, error) {
	var raw [32]byte
	if _, err := io.ReadFull(rand.Reader, raw[:]); err != nil {
		return nil, fmt.Errorf("generate ephemeral master key: %w", err)
	}
	return NewMasterCipher(hex.EncodeToString(raw[:]))
}

func parseMasterKey(raw string) ([]byte, error) {
	if len(raw) == 64 {
		if decoded, err := hex.DecodeString(raw); err == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.RawStdEncoding, base64.URLEncoding, base64.RawURLEncoding} {
		if decoded, err := enc.DecodeString(raw); err == nil && len(decoded) == 32 {
			return decoded, nil
		}
	}
	if len(raw) < 16 {
		return nil, errors.New("master key must be 32-byte base64/hex or at least 16 characters")
	}
	sum := sha256.Sum256([]byte(raw))
	return sum[:], nil
}

// Encrypt seals plaintext with a fresh random nonce and returns a versioned string.
func (c *MasterCipher) Encrypt(plaintext []byte) (string, error) {
	if c == nil || c.aead == nil {
		return "", errors.New("master cipher is not initialized")
	}
	nonce := make([]byte, c.aead.NonceSize())
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("generate gcm nonce: %w", err)
	}
	sealed := c.aead.Seal(nonce, nonce, plaintext, nil)
	return cipherVersionPrefix + base64.StdEncoding.EncodeToString(sealed), nil
}

// Decrypt authenticates and decrypts a versioned AES-256-GCM string.
func (c *MasterCipher) Decrypt(encoded string) ([]byte, error) {
	if c == nil || c.aead == nil {
		return nil, errors.New("master cipher is not initialized")
	}
	if !strings.HasPrefix(encoded, cipherVersionPrefix) {
		return nil, errors.New("unsupported ciphertext format")
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(encoded, cipherVersionPrefix))
	if err != nil {
		return nil, fmt.Errorf("decode ciphertext: %w", err)
	}
	nonceSize := c.aead.NonceSize()
	if len(raw) < nonceSize+c.aead.Overhead() {
		return nil, errors.New("ciphertext too short")
	}
	plaintext, err := c.aead.Open(nil, raw[:nonceSize], raw[nonceSize:], nil)
	if err != nil {
		return nil, fmt.Errorf("decrypt ciphertext: %w", err)
	}
	return plaintext, nil
}

// GenerateAppKey generates a high-entropy application service key (shown once),
// its SHA-256 hex digest for persistence, and a safe display prefix.
func GenerateAppKey() (plain, hash, prefix string, err error) {
	var raw [32]byte
	if _, err = io.ReadFull(rand.Reader, raw[:]); err != nil {
		return "", "", "", fmt.Errorf("generate app key: %w", err)
	}
	plain = "nbp_" + base64.RawURLEncoding.EncodeToString(raw[:])
	hash = HashAppKey(plain)
	prefix = plain[:12] + "..."
	return plain, hash, prefix, nil
}

// HashAppKey hashes an app key with SHA-256.
func HashAppKey(plain string) string {
	sum := sha256.Sum256([]byte(plain))
	return hex.EncodeToString(sum[:])
}

// VerifyAppKey compares a candidate app key against a stored SHA-256 hash in constant time.
func VerifyAppKey(plain, expectedHash string) bool {
	if plain == "" || expectedHash == "" {
		return false
	}
	actual := HashAppKey(plain)
	if len(actual) != len(expectedHash) {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(actual), []byte(expectedHash)) == 1
}
