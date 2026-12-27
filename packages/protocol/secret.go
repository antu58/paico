package protocol

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	DeviceSecrets       = "device_secrets"
	DeviceSecretsResult = "device_secrets_result"
	MaxSecretRefs       = 16
)

type SecretMeta struct {
	Name        string    `json:"name"`
	Description string    `json:"description"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// Only writes carry a value, sealed to the connection's ephemeral public key.
type SecretRequest struct {
	Method      string `json:"method"`
	Name        string `json:"name,omitempty"`
	Description string `json:"description,omitempty"`
	BotID       string `json:"bot_id,omitempty"`
	CreateOnly  bool   `json:"create_only,omitempty"`
	PublicKey   []byte `json:"public_key,omitempty"`
	Ciphertext  []byte `json:"ciphertext,omitempty"`
}

type Credential struct {
	Name  string
	Value []byte
}

var handlePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
var envPattern = regexp.MustCompile(`^[A-Z][A-Z0-9_]{0,63}$`)

func ValidSecretHandle(v string) bool { return handlePattern.MatchString(v) }
func ValidSecretName(key string) bool {
	if !envPattern.MatchString(key) || LoginProxy(key) {
		return false
	}
	switch key {
	case "HOME", "USERPROFILE", "PATH", "PATHEXT", "COMSPEC", "SYSTEMROOT", "WINDIR", "TMP", "TEMP", "TMPDIR", "SHELL", "BASH_ENV", "ENV", "IFS", "CDPATH", "PS4", "PROMPT_COMMAND", "ZDOTDIR", "RUBYOPT", "JAVA_TOOL_OPTIONS", "GCONV_PATH", "SSL_CERT_FILE", "SSL_CERT_DIR", "GIT_PROXY_COMMAND", "GIT_EDITOR", "GIT_PAGER", "PAGER", "EDITOR", "BASHOPTS", "SHELLOPTS", "RUSTC_WRAPPER", "JDK_JAVA_OPTIONS":
		return false
	}
	for _, prefix := range []string{"LD_", "DYLD_", "NODE_", "PYTHON", "DOCKER_", "XDG_", "BASH_FUNC_", "GIT_CONFIG", "GIT_SSH", "SKIFF_", "PAICO_", "PERL5", "RUBYLIB", "GODEBUG", "GOTOOLCHAIN", "GORACE", "GOTRACEBACK", "GOCOVERDIR", "GOMAXPROCS", "GIT_EXEC", "GIT_ASKPASS", "SSH_ASKPASS"} {
		if strings.HasPrefix(key, prefix) {
			return false
		}
	}
	return true
}

// Login proxies are owner settings, never task secret_refs or Pai writes.
func LoginProxy(name string) bool {
	switch name {
	case "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY":
		return true
	}
	return false
}

func (r SecretRequest) ValidName() bool {
	return ValidSecretName(r.Name) || r.BotID == "" && LoginProxy(r.Name)
}

func (r SecretRequest) ValidWrite(value []byte) bool {
	trimmed := string(bytes.TrimSpace(value))
	return r.ValidName() && (!LoginProxy(r.Name) || !bytes.ContainsAny(value, "\r\n")) && len(trimmed) >= 6 && len(value) <= 32<<10 && !bytes.Contains(value, []byte{0}) &&
		utf8.RuneCountInString(r.Description) <= 500 && !strings.Contains(r.Name, trimmed) && !strings.Contains(r.Description, trimmed)
}

func ClearCredentials(items []Credential) {
	for i := range items {
		clear(items[i].Value)
		items[i] = Credential{}
	}
}

var errSecretBox = errors.New("invalid credential delivery")

func deliveryCipher(priv *ecdh.PrivateKey, peer []byte) (cipher.AEAD, error) {
	pub, err := ecdh.X25519().NewPublicKey(peer)
	if err != nil {
		return nil, errSecretBox
	}
	shared, err := priv.ECDH(pub)
	if err != nil {
		return nil, errSecretBox
	}
	defer clear(shared)
	key, err := hkdf.Key(sha256.New, shared, nil, "paico/device-secrets/v1", 32)
	if err != nil {
		return nil, errSecretBox
	}
	defer clear(key)
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, errSecretBox
	}
	return cipher.NewGCMWithRandomNonce(block)
}

func (r SecretRequest) aad() []byte {
	fields := []string{r.Method, r.Name, r.Description, r.BotID}
	if r.CreateOnly {
		fields = append(fields, "create_only")
	}
	b, _ := json.Marshal(fields)
	return b
}

func (r *SecretRequest) Seal(recipient, value []byte) error {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	aead, err := deliveryCipher(priv, recipient)
	if err != nil {
		return err
	}
	r.PublicKey = priv.PublicKey().Bytes()
	r.Ciphertext = aead.Seal(nil, nil, value, r.aad())
	return nil
}

func (r SecretRequest) Open(priv *ecdh.PrivateKey) ([]byte, error) {
	aead, err := deliveryCipher(priv, r.PublicKey)
	if err != nil {
		return nil, err
	}
	return aead.Open(nil, nil, r.Ciphertext, r.aad())
}
