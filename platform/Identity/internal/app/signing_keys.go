package app

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"log"
	"strings"
	"sync"
	"time"
)

const (
	signingKeyActive          = "active"
	signingKeyRetiring        = "retiring"
	signingKeyDisabled        = "disabled"
	defaultSigningKeyCacheTTL = 30 * time.Second
)

type SigningKey struct {
	KID                  string
	PrivateKey           *rsa.PrivateKey
	Status               string
	CreatedAt            time.Time
	ActivatedAt          time.Time
	RetireAt             time.Time
	ExpiresAt            time.Time
	privateKeyCiphertext string
}

type SigningKeyManager struct {
	mu               sync.RWMutex
	store            *Store
	keys             map[string]*SigningKey
	activeKID        string
	keyTTL           time.Duration
	retiringTTL      time.Duration
	encryptionSecret string
	cacheTTL         time.Duration
	loadedAt         time.Time
	nowFunc          func() time.Time
	reloadCount      int64
	decryptCount     int64
}

func NewSigningKeyManager(store *Store, initialKID string, keyTTL, retiringTTL time.Duration, encryptionSecret string) (*SigningKeyManager, error) {
	if encryptionSecret == "" {
		return nil, errors.New("signing key encryption secret is required")
	}

	manager := &SigningKeyManager{
		store:            store,
		keys:             make(map[string]*SigningKey),
		keyTTL:           keyTTL,
		retiringTTL:      retiringTTL,
		encryptionSecret: encryptionSecret,
		cacheTTL:         defaultSigningKeyCacheTTL,
		nowFunc:          time.Now,
	}
	if err := manager.load(); err != nil {
		return nil, err
	}
	if manager.activeKID == "" {
		if _, err := manager.Rotate(initialKID, time.Now()); err != nil {
			return nil, err
		}
	}
	return manager, nil
}

func (m *SigningKeyManager) currentTime() time.Time {
	if m.nowFunc != nil {
		return m.nowFunc()
	}
	return time.Now()
}

func (m *SigningKeyManager) cacheFreshLocked(now time.Time) bool {
	if m.cacheTTL <= 0 || m.loadedAt.IsZero() {
		return false
	}
	if m.currentTime().Sub(m.loadedAt) >= m.cacheTTL {
		return false
	}
	if !now.IsZero() && now.Sub(m.loadedAt) >= m.cacheTTL {
		return false
	}
	return true
}

func (m *SigningKeyManager) load() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.loadLocked()
}

func (m *SigningKeyManager) loadLocked() error {
	storedKeys, err := m.store.SigningKeys()
	if err != nil {
		return err
	}
	keys := make(map[string]*SigningKey, len(storedKeys))
	activeKID := ""
	for _, storedKey := range storedKeys {
		var privateKey *rsa.PrivateKey
		if existing := m.keys[storedKey.KID]; existing != nil && existing.PrivateKey != nil && existing.privateKeyCiphertext == storedKey.PrivateKeyCiphertext {
			privateKey = existing.PrivateKey
		} else {
			privateKey, err = decryptPrivateKey(storedKey.PrivateKeyCiphertext, m.encryptionSecret)
			if err != nil {
				return err
			}
			m.decryptCount++
		}
		key := &SigningKey{
			KID:                  storedKey.KID,
			PrivateKey:           privateKey,
			Status:               storedKey.Status,
			CreatedAt:            storedKey.CreatedAt,
			ActivatedAt:          storedKey.ActivatedAt,
			RetireAt:             storedKey.RetireAt,
			ExpiresAt:            storedKey.ExpiresAt,
			privateKeyCiphertext: storedKey.PrivateKeyCiphertext,
		}
		keys[key.KID] = key
		if key.Status == signingKeyActive {
			activeKID = key.KID
		}
	}
	m.keys = keys
	m.activeKID = activeKID
	m.loadedAt = m.currentTime()
	m.reloadCount++
	return nil
}

func (m *SigningKeyManager) ActiveKey(now time.Time) (*SigningKey, error) {
	m.mu.RLock()
	if m.cacheFreshLocked(now) {
		active := m.keys[m.activeKID]
		if active != nil && active.Status == signingKeyActive && !now.After(active.RetireAt) {
			m.mu.RUnlock()
			return active, nil
		}
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.cacheFreshLocked(now) || m.keys[m.activeKID] == nil {
		if err := m.loadLocked(); err != nil {
			return nil, err
		}
	}
	active := m.keys[m.activeKID]
	if active == nil || active.Status != signingKeyActive {
		return nil, errors.New("active signing key not found")
	}
	if now.After(active.RetireAt) {
		return m.rotateWithDistributedLockLocked("", now, false)
	}
	return active, nil
}

func (m *SigningKeyManager) Rotate(kid string, now time.Time) (*SigningKey, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.rotateWithDistributedLockLocked(kid, now, true)
}

func (m *SigningKeyManager) rotateWithDistributedLockLocked(kid string, now time.Time, force bool) (*SigningKey, error) {
	var key *SigningKey
	err := m.store.WithSigningKeyRotationLock(context.Background(), func() error {
		if err := m.loadLocked(); err != nil {
			return err
		}
		if kid == "" && !force {
			active := m.keys[m.activeKID]
			if active != nil && active.Status == signingKeyActive && !now.After(active.RetireAt) {
				key = active
				return nil
			}
		}
		rotated, err := m.rotateLocked(kid, now)
		if err != nil {
			return err
		}
		key = rotated
		return nil
	})
	return key, err
}

func (m *SigningKeyManager) StartAutoRotation(ctx context.Context, interval time.Duration) {
	m.StartAutoRotationWithCallback(ctx, interval, nil)
}

func (m *SigningKeyManager) StartAutoRotationWithCallback(ctx context.Context, interval time.Duration, onRotate func(*SigningKey, time.Time)) {
	if interval <= 0 {
		interval = time.Hour
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case now := <-ticker.C:
				beforeStatus := m.Status(now)
				beforeKID, _ := beforeStatus["active_kid"].(string)
				key, err := m.ActiveKey(now)
				if err != nil {
					log.Printf("signing key rotation check failed: %v", err)
				} else if onRotate != nil && key != nil && beforeKID != "" && key.KID != beforeKID {
					onRotate(key, now)
				}
				if deleted, err := m.CleanupExpired(now); err != nil {
					log.Printf("signing key cleanup failed: %v", err)
				} else if deleted > 0 {
					log.Printf("cleaned up %d expired signing keys", deleted)
				}
			}
		}
	}()
}

func (m *SigningKeyManager) rotateLocked(kid string, now time.Time) (*SigningKey, error) {
	if kid == "" {
		kid = "sk_" + randomToken(12)
	}
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, err
	}

	if active := m.keys[m.activeKID]; active != nil && active.Status == signingKeyActive {
		retired := *active
		retired.Status = signingKeyRetiring
		retired.RetireAt = now
		retired.ExpiresAt = now.Add(m.retiringTTL)
		if err := m.store.UpdateSigningKeyLifecycle(retired.KID, retired.Status, retired.RetireAt, retired.ExpiresAt); err != nil {
			return nil, err
		}
		m.keys[retired.KID] = &retired
	}

	key := &SigningKey{
		KID:         kid,
		PrivateKey:  privateKey,
		Status:      signingKeyActive,
		CreatedAt:   now,
		ActivatedAt: now,
		RetireAt:    now.Add(m.keyTTL),
		ExpiresAt:   now.Add(m.keyTTL + m.retiringTTL),
	}
	ciphertext, err := encryptPrivateKey(privateKey, m.encryptionSecret)
	if err != nil {
		return nil, err
	}
	key.privateKeyCiphertext = ciphertext
	if err := m.store.SaveSigningKey(StoredSigningKey{
		KID:                  key.KID,
		PrivateKeyCiphertext: ciphertext,
		Status:               key.Status,
		CreatedAt:            key.CreatedAt,
		ActivatedAt:          key.ActivatedAt,
		RetireAt:             key.RetireAt,
		ExpiresAt:            key.ExpiresAt,
	}); err != nil {
		return nil, err
	}

	m.keys[kid] = key
	m.activeKID = kid
	m.loadedAt = m.currentTime()
	return key, nil
}

func verificationPublicKey(key *SigningKey, now time.Time) (*rsa.PublicKey, error) {
	if key.Status == signingKeyDisabled || now.After(key.ExpiresAt) {
		return nil, errors.New("signing key is not valid")
	}
	if key.Status != signingKeyActive && key.Status != signingKeyRetiring {
		return nil, errors.New("signing key is not valid")
	}
	return &key.PrivateKey.PublicKey, nil
}

func (m *SigningKeyManager) VerificationKey(kid string, now time.Time) (*rsa.PublicKey, error) {
	if strings.TrimSpace(kid) == "" {
		return nil, errors.New("jwt header missing kid")
	}

	m.mu.RLock()
	if m.cacheFreshLocked(now) {
		if key := m.keys[kid]; key != nil {
			m.mu.RUnlock()
			return verificationPublicKey(key, now)
		}
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()

	key := m.keys[kid]
	if !m.cacheFreshLocked(now) || key == nil {
		if err := m.loadLocked(); err != nil {
			return nil, err
		}
		key = m.keys[kid]
	}
	if key == nil {
		return nil, errors.New("signing key not found")
	}
	return verificationPublicKey(key, now)
}

func (m *SigningKeyManager) Disable(kid string, force bool, now time.Time) error {
	kid = strings.TrimSpace(kid)
	if kid == "" {
		return errors.New("kid is required")
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	return m.store.WithSigningKeyRotationLock(context.Background(), func() error {
		if err := m.loadLocked(); err != nil {
			return err
		}
		key := m.keys[kid]
		if key == nil {
			return ErrNotFound
		}
		if key.Status == signingKeyDisabled {
			return nil
		}
		if key.Status == signingKeyActive {
			if !force {
				return errors.New("active signing key requires force disable")
			}
			if _, err := m.rotateLocked("", now); err != nil {
				return err
			}
			key = m.keys[kid]
			if key == nil {
				return ErrNotFound
			}
		}
		disabled := *key
		disabled.Status = signingKeyDisabled
		disabled.RetireAt = now
		disabled.ExpiresAt = now.Add(m.retiringTTL)
		if err := m.store.UpdateSigningKeyLifecycle(disabled.KID, disabled.Status, disabled.RetireAt, disabled.ExpiresAt); err != nil {
			return err
		}
		m.keys[disabled.KID] = &disabled
		m.loadedAt = m.currentTime()
		return nil
	})
}

func (m *SigningKeyManager) CleanupExpired(now time.Time) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	deleted, err := m.store.DeleteExpiredSigningKeys(now)
	if err != nil {
		return 0, err
	}
	if deleted > 0 {
		if err := m.loadLocked(); err != nil {
			return deleted, err
		}
	}
	return deleted, nil
}

func (m *SigningKeyManager) publicKeysLocked(now time.Time) []*SigningKey {
	keys := make([]*SigningKey, 0, len(m.keys))
	for _, key := range m.keys {
		if key.Status == signingKeyDisabled || now.After(key.ExpiresAt) {
			continue
		}
		keys = append(keys, key)
	}
	return keys
}

func (m *SigningKeyManager) PublicKeys(now time.Time) []*SigningKey {
	m.mu.RLock()
	if m.cacheFreshLocked(now) {
		keys := m.publicKeysLocked(now)
		m.mu.RUnlock()
		return keys
	}
	m.mu.RUnlock()

	m.mu.Lock()
	defer m.mu.Unlock()

	if !m.cacheFreshLocked(now) {
		if err := m.loadLocked(); err != nil {
			log.Printf("reload signing keys for jwks failed: %v", err)
		}
	}
	return m.publicKeysLocked(now)
}

func (m *SigningKeyManager) Status(now time.Time) map[string]any {
	m.mu.Lock()
	defer m.mu.Unlock()

	if err := m.loadLocked(); err != nil {
		log.Printf("reload signing keys for status failed: %v", err)
	}

	keys := make([]map[string]any, 0, len(m.keys))
	for _, key := range m.keys {
		keys = append(keys, map[string]any{
			"kid":          key.KID,
			"status":       key.Status,
			"created_at":   key.CreatedAt,
			"activated_at": key.ActivatedAt,
			"retire_at":    key.RetireAt,
			"expires_at":   key.ExpiresAt,
		})
	}
	return map[string]any{
		"active_kid": m.activeKID,
		"keys":       keys,
	}
}

func (m *SigningKeyManager) cacheStats() (reloads, decrypts int64) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	return m.reloadCount, m.decryptCount
}

func encryptPrivateKey(privateKey *rsa.PrivateKey, secret string) (string, error) {
	plain, err := x509.MarshalPKCS8PrivateKey(privateKey)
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
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", err
	}
	ciphertext := gcm.Seal(nil, nonce, plain, nil)
	sealed := append(nonce, ciphertext...)
	return base64.RawURLEncoding.EncodeToString(sealed), nil
}

func decryptPrivateKey(ciphertext string, secret string) (*rsa.PrivateKey, error) {
	sealed, err := base64.RawURLEncoding.DecodeString(ciphertext)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(secretKey(secret))
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	if len(sealed) <= gcm.NonceSize() {
		return nil, errors.New("invalid encrypted signing key")
	}
	nonce := sealed[:gcm.NonceSize()]
	rawCiphertext := sealed[gcm.NonceSize():]
	plain, err := gcm.Open(nil, nonce, rawCiphertext, nil)
	if err != nil {
		return nil, err
	}
	parsed, err := x509.ParsePKCS8PrivateKey(plain)
	if err != nil {
		return nil, err
	}
	privateKey, ok := parsed.(*rsa.PrivateKey)
	if !ok {
		return nil, errors.New("signing key is not RSA")
	}
	return privateKey, nil
}

func secretKey(secret string) []byte {
	sum := sha256.Sum256([]byte(secret))
	return sum[:]
}
