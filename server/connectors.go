package main

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
)

func connectorCipher() cipher.AEAD {
	key := env("CONNECTOR_ENCRYPTION_KEY", "")
	require(len(key) >= 32, 503, "connector encryption key not configured")
	h := sha256.Sum256([]byte(key))
	b, err := aes.NewCipher(h[:])
	must(err)
	c, err := cipher.NewGCM(b)
	must(err)
	return c
}
func (a *app) encrypt(secret string) string {
	if secret == "" {
		return ""
	}
	c := connectorCipher()
	nonce := make([]byte, c.NonceSize())
	_, err := rand.Read(nonce)
	must(err)
	return base64.RawStdEncoding.EncodeToString(c.Seal(nonce, nonce, []byte(secret), nil))
}
func (a *app) decrypt(enc string) string {
	c := connectorCipher()
	b, err := base64.RawStdEncoding.DecodeString(enc)
	must(err)
	require(len(b) >= c.NonceSize(), 500, "invalid connector credential")
	clear, err := c.Open(nil, b[:c.NonceSize()], b[c.NonceSize():], nil)
	must(err)
	return string(clear)
}
