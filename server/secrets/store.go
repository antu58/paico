// Package secrets is the only layer that handles vault keys. A store is bound
// to the caller's transaction so grants, metadata and rotations commit together.
package secrets

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
)

type Ref struct{ UserID, ID string }
type Meta struct {
	Handle, Name, Kind, EnvVarName, FileName, Description string
	Enabled                                               bool
}
type Capabilities struct {
	Driver   string
	Rotation bool
}

type Store interface {
	Put(context.Context, Ref, []byte, Meta) (int64, error)
	Get(context.Context, Ref) ([]byte, int64, error)
	Delete(context.Context, Ref) error
	Rotate(context.Context, Ref, []byte) (int64, error)
	Health(context.Context) error
	Capabilities() Capabilities
}

var ErrUnavailable = errors.New("secret store unavailable")

func Open(tx *sql.Tx) (Store, error) {
	switch os.Getenv("PAICO_SECRET_STORE") {
	case "", "local":
		key, err := hex.DecodeString(os.Getenv("PAICO_SECRET_MASTER_KEY"))
		defer clear(key)
		if err != nil || len(key) != 32 {
			return nil, ErrUnavailable
		}
		master, err := aead(key)
		if err != nil {
			return nil, ErrUnavailable
		}
		return &LocalEnvelopeStore{tx, master}, nil
	case "openbao":
		return OpenBaoStore{}, nil
	default:
		return nil, ErrUnavailable
	}
}

// OpenBaoStore reserves the adapter boundary. Do not silently fall back to
// LocalEnvelopeStore if the external provider is selected but unavailable.
type OpenBaoStore struct{}

func (OpenBaoStore) Capabilities() Capabilities                            { return Capabilities{Driver: "openbao"} }
func (OpenBaoStore) Health(context.Context) error                          { return ErrUnavailable }
func (OpenBaoStore) Put(context.Context, Ref, []byte, Meta) (int64, error) { return 0, ErrUnavailable }
func (OpenBaoStore) Get(context.Context, Ref) ([]byte, int64, error)       { return nil, 0, ErrUnavailable }
func (OpenBaoStore) Rotate(context.Context, Ref, []byte) (int64, error)    { return 0, ErrUnavailable }
func (OpenBaoStore) Delete(context.Context, Ref) error                     { return ErrUnavailable }

type LocalEnvelopeStore struct {
	tx     *sql.Tx
	master cipher.AEAD
}

func (s *LocalEnvelopeStore) Capabilities() Capabilities { return Capabilities{"local", true} }
func (s *LocalEnvelopeStore) Health(ctx context.Context) error {
	var ok bool
	return s.tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT FROM user_secrets LIMIT 1)").Scan(&ok)
}
func aead(key []byte) (cipher.AEAD, error) {
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

// Bind both authentication tags to the account, record, immutable delivery
// target and revision. The KEK's random nonce prefixes the wrapped DEK.
func aad(ref Ref, m Meta, v int64) []byte {
	b, _ := json.Marshal([]any{"paico/vault/v1", ref.UserID, ref.ID, m.Handle, m.Kind, m.EnvVarName, m.FileName, v})
	return b
}
func (s *LocalEnvelopeStore) seal(plain, additional []byte) (ct, nonce, wrapped []byte) {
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
func (s *LocalEnvelopeStore) Put(ctx context.Context, ref Ref, plain []byte, m Meta) (int64, error) {
	ct, nonce, wrapped := s.seal(plain, aad(ref, m, 1))
	_, err := s.tx.ExecContext(ctx, `INSERT INTO user_secrets
 (user_id,id,handle,name,kind,env_var_name,file_name,description,enabled,ciphertext,nonce,wrapped_dek)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12)`, ref.UserID, ref.ID, m.Handle, m.Name, m.Kind, m.EnvVarName, m.FileName, m.Description, m.Enabled, ct, nonce, wrapped)
	if err != nil {
		return 0, err
	}
	return 1, nil
}
func (s *LocalEnvelopeStore) Get(ctx context.Context, ref Ref) ([]byte, int64, error) {
	var m Meta
	var version int64
	var ct, nonce, wrapped []byte
	err := s.tx.QueryRowContext(ctx, `SELECT version,handle,kind,env_var_name,file_name,ciphertext,nonce,wrapped_dek
 FROM user_secrets WHERE user_id=$1 AND id=$2 AND enabled`, ref.UserID, ref.ID).Scan(&version, &m.Handle, &m.Kind, &m.EnvVarName, &m.FileName, &ct, &nonce, &wrapped)
	if err != nil {
		return nil, 0, err
	}
	return s.unseal(ct, nonce, wrapped, aad(ref, m, version), version)
}

func (s *LocalEnvelopeStore) unseal(ct, nonce, wrapped, additional []byte, version int64) ([]byte, int64, error) {
	n := s.master.NonceSize()
	if len(wrapped) != n+32+s.master.Overhead() {
		return nil, 0, ErrUnavailable
	}
	dek, err := s.master.Open(nil, wrapped[:n], wrapped[n:], additional)
	if err != nil {
		return nil, 0, ErrUnavailable
	}
	defer clear(dek)
	data, err := aead(dek)
	if err != nil || len(nonce) != data.NonceSize() {
		return nil, 0, ErrUnavailable
	}
	plain, err := data.Open(nil, nonce, ct, additional)
	if err != nil {
		return nil, 0, ErrUnavailable
	}
	return plain, version, nil
}

// CloudModel is deliberately not a vault Ref. Neither delivery grants nor
// vault export APIs can address credentials in this domain.
type CloudModel struct {
	Owner, ID, Provider, URL, Binding string
	Version                           int64
	Ciphertext, Nonce, Wrapped        []byte
}

func (m CloudModel) aad() []byte {
	b, _ := json.Marshal([]any{"paico/cloud-model/v1", m.Owner, m.ID, m.Provider, m.URL, m.Binding, m.Version})
	return b
}
func (m *CloudModel) Seal(store Store, value []byte) error {
	s, ok := store.(*LocalEnvelopeStore)
	if !ok || len(value) == 0 {
		return ErrUnavailable
	}
	m.Ciphertext, m.Nonce, m.Wrapped = s.seal(value, m.aad())
	return nil
}
func (m CloudModel) Open(store Store) ([]byte, error) {
	s, ok := store.(*LocalEnvelopeStore)
	if !ok {
		return nil, ErrUnavailable
	}
	b, _, err := s.unseal(m.Ciphertext, m.Nonce, m.Wrapped, m.aad(), m.Version)
	return b, err
}

func (s *LocalEnvelopeStore) Rotate(ctx context.Context, ref Ref, plain []byte) (int64, error) {
	var m Meta
	var version int64
	err := s.tx.QueryRowContext(ctx, `SELECT version,handle,kind,env_var_name,file_name FROM user_secrets WHERE user_id=$1 AND id=$2 FOR UPDATE`, ref.UserID, ref.ID).Scan(&version, &m.Handle, &m.Kind, &m.EnvVarName, &m.FileName)
	if err != nil {
		return 0, err
	}
	version++
	ct, nonce, wrapped := s.seal(plain, aad(ref, m, version))
	_, err = s.tx.ExecContext(ctx, `UPDATE user_secrets SET ciphertext=$3,nonce=$4,wrapped_dek=$5,version=$6,updated_at=now()
 WHERE user_id=$1 AND id=$2`, ref.UserID, ref.ID, ct, nonce, wrapped, version)
	if err != nil {
		return 0, err
	}
	return version, nil
}
func (s *LocalEnvelopeStore) Delete(ctx context.Context, ref Ref) error {
	_, err := s.tx.ExecContext(ctx, "DELETE FROM user_secrets WHERE user_id=$1 AND id=$2", ref.UserID, ref.ID)
	return err
}
