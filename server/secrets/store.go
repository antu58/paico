// Package secrets protects proxy credentials (remote MCP), not device secrets.
package secrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
)

type Store struct{ master cipher.AEAD }

var ErrUnavailable = errors.New("secret store unavailable")

func Open() (*Store, error) {
	if d := os.Getenv("PAICO_SECRET_STORE"); d != "" && d != "local" {
		return nil, ErrUnavailable
	}
	key, err := hex.DecodeString(os.Getenv("PAICO_SECRET_MASTER_KEY"))
	defer clear(key)
	if err != nil || len(key) != 32 {
		return nil, ErrUnavailable
	}
	master, err := aead(key)
	if err != nil {
		return nil, ErrUnavailable
	}
	return &Store{master}, nil
}
func aead(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func (s *Store) seal(plain, additional []byte) (ct, nonce, wrapped []byte) {
	dek := make([]byte, 32)
	defer clear(dek)
	rand.Read(dek)
	data, _ := aead(dek) // fixed 256-bit key
	nonce = make([]byte, data.NonceSize())
	rand.Read(nonce)
	wrap := make([]byte, s.master.NonceSize())
	rand.Read(wrap)
	return data.Seal(nil, nonce, plain, additional), nonce, s.master.Seal(wrap, wrap, dek, additional)
}
func (s *Store) unseal(ct, nonce, wrapped, additional []byte) ([]byte, error) {
	n := s.master.NonceSize()
	if len(wrapped) != n+32+s.master.Overhead() {
		return nil, ErrUnavailable
	}
	dek, err := s.master.Open(nil, wrapped[:n], wrapped[n:], additional)
	if err != nil {
		return nil, ErrUnavailable
	}
	defer clear(dek)
	data, err := aead(dek)
	if err != nil || len(nonce) != data.NonceSize() {
		return nil, ErrUnavailable
	}
	plain, err := data.Open(nil, nonce, ct, additional)
	if err != nil {
		return nil, ErrUnavailable
	}
	return plain, nil
}

type CloudModel struct {
	Owner, ID, Provider, URL, Binding string
	Version                           int64
	Ciphertext, Nonce, Wrapped        []byte
}

func (m CloudModel) aad() []byte {
	b, _ := json.Marshal([]any{"paico/cloud-model/v1", m.Owner, m.ID, m.Provider, m.URL, m.Binding, m.Version})
	return b
}
func (m *CloudModel) Seal(s *Store, value []byte) error {
	if s == nil || len(value) == 0 {
		return ErrUnavailable
	}
	m.Ciphertext, m.Nonce, m.Wrapped = s.seal(value, m.aad())
	return nil
}
func (m CloudModel) Open(s *Store) ([]byte, error) {
	if s == nil {
		return nil, ErrUnavailable
	}
	return s.unseal(m.Ciphertext, m.Nonce, m.Wrapped, m.aad())
}
