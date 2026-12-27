// Package devicesecrets runs on the target device, outside the shared workspace.
package devicesecrets

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

type Store struct {
	dir string
	key *ecdh.PrivateKey
	mu  sync.Mutex
}

type record struct {
	protocol.SecretMeta
	BotID string
	Value []byte
}

type records map[string]record

func (m records) clear() {
	for _, r := range m {
		clear(r.Value)
	}
}

func New(state, origin, user, node string) (*Store, error) {
	if !filepath.IsAbs(state) || user == "" || node == "" {
		return nil, os.ErrInvalid
	}
	key, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	scope := sha256.Sum256([]byte(origin + "\x00" + user + "\x00" + node))
	return &Store{dir: filepath.Join(state, ".secrets-"+hex.EncodeToString(scope[:])), key: key}, nil
}
func (s *Store) PublicKey() []byte { return s.key.PublicKey().Bytes() }

// Windows reports synthetic POSIX modes. Mkdir(0700) restricts the ACL to
// the current user and administrators there.
func privateRead(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 || info.Size() > 8<<20 {
		return nil, os.ErrPermission
	}
	return os.ReadFile(path)
}

// Write a complete new snapshot before replacing the previous one. The key never
// leaves the device and is never regenerated over an unreadable snapshot.
func (s *Store) write(name string, data []byte) error {
	f, err := os.CreateTemp(s.dir, ".tmp-")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if err = errors.Join(err, f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(s.dir, name))
}

func (s *Store) load(create bool) (records, cipher.AEAD, error) {
	if err := os.Mkdir(s.dir, 0700); err != nil && !os.IsExist(err) {
		return nil, nil, err
	}
	info, err := os.Lstat(s.dir)
	if err != nil || !info.IsDir() || runtime.GOOS != "windows" && info.Mode().Perm()&0077 != 0 {
		return nil, nil, os.ErrPermission
	}
	data, err := privateRead(filepath.Join(s.dir, "env"))
	if err != nil && !os.IsNotExist(err) {
		return nil, nil, err
	}
	if !create && data == nil {
		return records{}, nil, nil
	}
	key, err := privateRead(filepath.Join(s.dir, "key"))
	if os.IsNotExist(err) && data == nil {
		key = make([]byte, 32)
		rand.Read(key)
		err = s.write("key", key)
	}
	defer clear(key)
	if err != nil || len(key) != 32 {
		return nil, nil, os.ErrPermission
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, nil, err
	}
	box, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, nil, err
	}
	m := records{}
	if data != nil {
		plain, err := box.Open(nil, nil, data, []byte(filepath.Base(s.dir)))
		if err != nil {
			return nil, nil, err
		}
		defer clear(plain)
		if json.Unmarshal(plain, &m) != nil || m == nil {
			m.clear()
			return nil, nil, os.ErrInvalid
		}
	}
	return m, box, nil
}

func (s *Store) Reply(msg protocol.Message) protocol.Message {
	out := protocol.Message{Type: protocol.DeviceSecretsResult, RequestID: msg.RequestID, Error: "unavailable"}
	r := msg.SecretRequest
	if r == nil || msg.Type != protocol.DeviceSecrets {
		return out
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, box, err := s.load(r.Method == "PUT")
	if err != nil {
		return out
	}
	defer m.clear()
	switch r.Method {
	case "GET":
		for _, v := range m {
			if r.BotID == "" || !protocol.LoginProxy(v.Name) && (v.BotID == "" || r.BotID == v.BotID) {
				out.Secrets = append(out.Secrets, v.SecretMeta)
			}
		}
		slices.SortFunc(out.Secrets, func(a, b protocol.SecretMeta) int { return strings.Compare(a.Name, b.Name) })
		out.Error = ""
		return out
	case "PUT":
		value, err := r.Open(s.key)
		defer clear(value)
		if err != nil || !r.ValidWrite(value) {
			return out
		}
		botID := r.BotID
		if old, ok := m[r.Name]; ok {
			if r.CreateOnly || r.BotID != "" {
				out.Error = "exists"
				return out
			}
			botID = old.BotID
			clear(old.Value)
		} else if len(m) >= 128 {
			return out
		}
		meta := protocol.SecretMeta{Name: r.Name, Description: r.Description, UpdatedAt: time.Now().UTC()}
		m[r.Name] = record{meta, botID, value}
		out.Secrets = []protocol.SecretMeta{meta}
	case "DELETE":
		if r.BotID != "" || !r.ValidName() {
			return out
		}
		if _, ok := m[r.Name]; !ok {
			out.Error = ""
			return out
		}
		clear(m[r.Name].Value)
		delete(m, r.Name)
	default:
		return out
	}
	plain, err := json.Marshal(m)
	defer clear(plain)
	if err == nil && s.write("env", box.Seal(nil, nil, plain, []byte(filepath.Base(s.dir)))) == nil {
		out.Error = ""
	}
	return out
}

// ContainsValue checks device-local literals without exporting the store.
func (s *Store) ContainsValue(text string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, _, err := s.load(false)
	if err != nil {
		return true
	}
	defer m.clear()
	for _, r := range m {
		if len(r.Value) > 0 && strings.Contains(text, string(r.Value)) {
			return true
		}
	}
	return false
}

// LoginProxies takes a fresh snapshot under the connection's device scope.
func (s *Store) LoginProxies() ([]protocol.Credential, error) {
	if s == nil {
		return nil, nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, _, err := s.load(false)
	if err != nil {
		return nil, err
	}
	defer m.clear()
	var items []protocol.Credential
	for name, r := range m {
		if r.BotID == "" && protocol.LoginProxy(name) && name == r.Name {
			items = append(items, protocol.Credential{Name: name, Value: r.Value})
			delete(m, name)
		}
	}
	return items, nil
}

// Resolve the entire selection at launch, not when queued. A Pai-created entry
// belongs only to that Pai; an owner PUT explicitly configures the device.
func (s *Store) Resolve(bot string, refs []string) ([]protocol.Credential, error) {
	if len(refs) == 0 {
		return nil, nil
	}
	if s == nil || len(refs) > protocol.MaxSecretRefs {
		return nil, os.ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m, _, err := s.load(false)
	if err != nil {
		return nil, err
	}
	defer m.clear()
	var items []protocol.Credential
	for _, name := range refs {
		v, ok := m[name]
		if !ok || !protocol.ValidSecretName(name) || v.BotID != "" && v.BotID != bot {
			protocol.ClearCredentials(items)
			return nil, os.ErrPermission
		}
		items = append(items, protocol.Credential{Name: name, Value: v.Value})
		delete(m, name)
	}
	return items, nil
}
