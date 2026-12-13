package crypto

import (
	"bytes"
	"encoding/base64"
	"encoding/hex"
	"strings"
	"testing"
)

func TestMasterCipherRoundTrip(t *testing.T) {
	raw32 := bytes.Repeat([]byte{0x42}, 32)
	keys := []string{
		hex.EncodeToString(raw32),
		base64.StdEncoding.EncodeToString(raw32),
		"a-strong-passphrase-for-push-platform-tests",
	}
	for _, key := range keys {
		c, err := NewMasterCipher(key)
		if err != nil {
			t.Fatalf("NewMasterCipher(%q): %v", key, err)
		}
		secret := []byte(`{"private_key":"-----BEGIN PRIVATE KEY-----\nabc\n-----END PRIVATE KEY-----"}`)
		enc1, err := c.Encrypt(secret)
		if err != nil {
			t.Fatalf("Encrypt: %v", err)
		}
		enc2, err := c.Encrypt(secret)
		if err != nil {
			t.Fatalf("Encrypt 2: %v", err)
		}
		if enc1 == enc2 {
			t.Fatal("expected distinct nonces for identical plaintexts")
		}
		if strings.Contains(enc1, "BEGIN PRIVATE KEY") {
			t.Fatal("ciphertext leaked plaintext")
		}
		dec, err := c.Decrypt(enc1)
		if err != nil {
			t.Fatalf("Decrypt: %v", err)
		}
		if !bytes.Equal(dec, secret) {
			t.Fatalf("decrypted mismatch: got %q want %q", dec, secret)
		}
		if _, err := c.Decrypt(enc1 + "tampered"); err == nil {
			t.Fatal("expected tampered ciphertext to fail")
		}
	}

	if _, err := NewMasterCipher("short"); err == nil {
		t.Fatal("expected short master key to be rejected")
	}
}

func TestAppKeyLifecycle(t *testing.T) {
	plain, hash, prefix, err := GenerateAppKey()
	if err != nil {
		t.Fatalf("GenerateAppKey: %v", err)
	}
	if !strings.HasPrefix(plain, "nbp_") {
		t.Fatalf("unexpected key format: %q", plain)
	}
	if !strings.HasPrefix(prefix, "nbp_") || len(prefix) >= len(plain) {
		t.Fatalf("unexpected prefix: %q", prefix)
	}
	if !VerifyAppKey(plain, hash) {
		t.Fatal("expected VerifyAppKey to match")
	}
	if VerifyAppKey(plain+"x", hash) {
		t.Fatal("expected modified key to fail")
	}
}
