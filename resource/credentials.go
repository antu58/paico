package resource

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"strings"
)

const ciphertextPrefix = "resource1."

// Legacy provider rows used the connector AES-GCM key. Rewrap under a
// dedicated key atomically, before serving any requests or importing seeds.
func (a *Service) migrateCredentials(ctx context.Context, previous string) {
	tx(ctx, a.db, func(t *sql.Tx) {
		exec(ctx, t, "SELECT pg_advisory_xact_lock(4075140)")
		rows, err := t.QueryContext(ctx, "SELECT id,api_key_ciphertext FROM platform_llm_providers WHERE api_key_ciphertext<>'' AND api_key_ciphertext NOT LIKE 'resource1.%' FOR UPDATE")
		must(err)
		defer rows.Close()
		replacements := map[string]string{}
		for rows.Next() {
			var id, encrypted string
			must(rows.Scan(&id, &encrypted))
			require(len(previous) >= 32, 503, "legacy provider encryption key required")
			replacements[id] = a.encrypt(decryptValue(previous, encrypted))
		}
		must(rows.Err())
		must(rows.Close())
		for id, encrypted := range replacements {
			exec(ctx, t, "UPDATE platform_llm_providers SET api_key_ciphertext=$1 WHERE id=$2", encrypted, id)
		}
	})
}
func providerCipher(key string) cipher.AEAD {
	hash := sha256.Sum256([]byte(key))
	block, err := aes.NewCipher(hash[:])
	must(err)
	gcm, err := cipher.NewGCM(block)
	must(err)
	return gcm
}
func (a *Service) encrypt(secret string) string {
	if secret == "" {
		return ""
	}
	c := providerCipher(a.encryptionKey)
	nonce := make([]byte, c.NonceSize())
	_, err := rand.Read(nonce)
	must(err)
	return ciphertextPrefix + base64.RawStdEncoding.EncodeToString(c.Seal(nonce, nonce, []byte(secret), nil))
}
func decryptValue(key, encrypted string) string {
	c := providerCipher(key)
	b, err := base64.RawStdEncoding.DecodeString(encrypted)
	must(err)
	require(len(b) >= c.NonceSize(), 500, "invalid provider credential")
	value, err := c.Open(nil, b[:c.NonceSize()], b[c.NonceSize():], nil)
	must(err)
	return string(value)
}
func (a *Service) decrypt(encrypted string) string {
	value, ok := strings.CutPrefix(encrypted, ciphertextPrefix)
	require(ok, 500, "invalid provider credential version")
	return decryptValue(a.encryptionKey, value)
}
