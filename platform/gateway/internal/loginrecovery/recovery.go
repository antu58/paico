// Package loginrecovery remembers browser-bound navigation independently of a
// short-lived OAuth grant. It never stores a verifier, code, token or identity.
package loginrecovery

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"
)

const TTL = 24 * time.Hour

var ErrExpired = errors.New("login navigation expired")
var ErrBinding = errors.New("login navigation browser binding failed")
var ErrRetry = errors.New("login recovery retry limit")
var ErrUnavailable = errors.New("login recovery unavailable")

type Store interface {
	WebGet(context.Context, string) (string, error)
	WebCreate(context.Context, string, string, time.Duration) (bool, error)
	WebReplace(context.Context, string, string, string, time.Duration) (bool, error)
}
type Record struct {
	Target  string `json:"target"`
	Binding string `json:"binding"`
	Created int64  `json:"created"`
	Retried int64  `json:"retried"`
}
type Manager struct {
	store  Store
	cipher cipher.AEAD
}

func New(store Store, secret []byte) *Manager {
	key := sha256.Sum256(append([]byte("gateway-login-navigation-v1\x00"), secret...))
	block, _ := aes.NewCipher(key[:])
	aead, _ := cipher.NewGCM(block)
	return &Manager{store: store, cipher: aead}
}
func Key(owner, state string) string { return "navigation:" + owner + ":" + Hash(state) }
func Hash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}
func (m *Manager) Save(ctx context.Context, key, binding, target string, retried int64) error {
	data, err := json.Marshal(Record{Target: target, Binding: Hash(binding), Created: time.Now().Unix(), Retried: retried})
	if err != nil {
		return err
	}
	nonce := make([]byte, m.cipher.NonceSize())
	if _, err = rand.Read(nonce); err != nil {
		return err
	}
	raw := base64.RawURLEncoding.EncodeToString(m.cipher.Seal(nonce, nonce, data, []byte(key)))
	ok, err := m.store.WebCreate(ctx, key, raw, TTL)
	if err != nil || !ok {
		return ErrUnavailable
	}
	return nil
}
func (m *Manager) Read(ctx context.Context, key, binding string) (Record, string, error) {
	raw, err := m.store.WebGet(ctx, key)
	if err != nil {
		return Record{}, "", ErrUnavailable
	}
	if raw == "" {
		return Record{}, "", ErrExpired
	}
	data, err := base64.RawURLEncoding.DecodeString(raw)
	n := m.cipher.NonceSize()
	if err != nil || len(data) < n {
		return Record{}, "", ErrUnavailable
	}
	plain, err := m.cipher.Open(nil, data[:n], data[n:], []byte(key))
	if err != nil {
		return Record{}, "", ErrUnavailable
	}
	var record Record
	if json.Unmarshal(plain, &record) != nil {
		return Record{}, "", ErrUnavailable
	}
	now := time.Now().Unix()
	if record.Created > now+60 || record.Created <= now-int64(TTL.Seconds()) {
		return Record{}, "", ErrExpired
	}
	if binding == "" || subtle.ConstantTimeCompare([]byte(Hash(binding)), []byte(record.Binding)) != 1 {
		return Record{}, "", ErrBinding
	}
	return record, raw, nil
}
func (m *Manager) Consume(ctx context.Context, key, raw string) error {
	ok, err := m.store.WebReplace(ctx, key, raw, "", time.Second)
	if err != nil {
		return ErrUnavailable
	}
	if !ok {
		return ErrExpired
	}
	return nil
}
func (m *Manager) Recover(ctx context.Context, key, binding string) (Record, error) {
	record, raw, err := m.Read(ctx, key, binding)
	if err != nil {
		return Record{}, err
	}
	if record.Retried > time.Now().Add(-time.Minute).Unix() {
		return Record{}, ErrRetry
	}
	if err = m.Consume(ctx, key, raw); err != nil {
		return Record{}, err
	}
	return record, nil
}
func (m *Manager) Forget(ctx context.Context, key, binding string) {
	_, raw, err := m.Read(ctx, key, binding)
	if err == nil {
		_ = m.Consume(ctx, key, raw)
	}
}
