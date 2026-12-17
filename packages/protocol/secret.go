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
)

// These fields are never part of Job, resume history or command receipts.
type SecretBox struct {
	PublicKey  []byte `json:"public_key"`
	Ciphertext []byte `json:"ciphertext"`
}
type Credential struct {
	Handle     string `json:"handle"`
	Kind       string `json:"kind"`
	TargetName string `json:"target_name"`
	EnvVarName string `json:"env_var_name"`
	Value      []byte `json:"value"`
}

const MaxSecretRefs = 16

var (
	handlePattern  = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_.-]{0,63}$`)
	envPattern     = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]{0,95}$`)
	filePattern    = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.-]{0,126}$`)
	reservedDevice = regexp.MustCompile(`(?i)^(CON|PRN|AUX|NUL|COM[0-9]|LPT[0-9])(\.|$)`)
)

func ValidSecretHandle(v string) bool { return handlePattern.MatchString(v) }
func ValidSecretTarget(kind, env, file string) bool {
	if !envPattern.MatchString(env) {
		return false
	}
	// A credential is data, not a new executable, loader, sandbox or runtime configuration.
	key := strings.ToUpper(env)
	switch key {
	case "HOME", "USERPROFILE", "PATH", "PATHEXT", "COMSPEC", "SYSTEMROOT", "WINDIR", "TMP", "TEMP", "TMPDIR", "SHELL", "BASH_ENV", "ENV", "IFS", "CDPATH", "PS4", "PROMPT_COMMAND", "ZDOTDIR", "RUBYOPT", "PERL5OPT", "JAVA_TOOL_OPTIONS", "GCONV_PATH", "SSL_CERT_FILE", "SSL_CERT_DIR", "HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "PAICO_SECRET_MASTER_KEY":
		return false
	}
	for _, prefix := range []string{"LD_", "DYLD_", "NODE_", "PYTHON", "DOCKER_", "XDG_", "BASH_FUNC_", "GIT_CONFIG", "GIT_SSH", "SKIFF_"} {
		if strings.HasPrefix(key, prefix) {
			return false
		}
	}
	return kind == "env" && file == "" || kind == "file" && filePattern.MatchString(file) && !strings.HasSuffix(file, ".") && !reservedDevice.MatchString(file)
}
func ValidSecretValue(v []byte) bool {
	return len(bytes.TrimSpace(v)) >= 6 && len(v) <= 32<<10 && !bytes.Contains(v, []byte{0})
}
func (c Credential) Valid() bool {
	file := ""
	if c.Kind == "file" {
		file = c.TargetName
	} else if c.TargetName != c.EnvVarName {
		return false
	}
	return ValidSecretHandle(c.Handle) && ValidSecretTarget(c.Kind, c.EnvVarName, file) && ValidSecretValue(c.Value)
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
	key, err := hkdf.Key(sha256.New, shared, nil, "paico/ws-credentials/v1", 32)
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

func SealCredentials(recipient []byte, j Job, items []Credential) (*SecretBox, error) {
	priv, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, errSecretBox
	}
	aead, err := deliveryCipher(priv, recipient)
	if err != nil {
		return nil, err
	}
	plain, err := json.Marshal(items)
	if err != nil {
		return nil, errSecretBox
	}
	defer clear(plain)
	aad, err := json.Marshal(j)
	if err != nil {
		return nil, errSecretBox
	}
	return &SecretBox{priv.PublicKey().Bytes(), aead.Seal(nil, nil, plain, aad)}, nil
}
func (b *SecretBox) Open(priv *ecdh.PrivateKey, j Job) ([]Credential, error) {
	if priv == nil {
		return nil, errSecretBox
	}
	aead, err := deliveryCipher(priv, b.PublicKey)
	if err != nil {
		return nil, err
	}
	aad, err := json.Marshal(j)
	if err != nil {
		return nil, errSecretBox
	}
	plain, err := aead.Open(nil, nil, b.Ciphertext, aad)
	if err != nil {
		return nil, errSecretBox
	}
	defer clear(plain)
	var items []Credential
	if json.Unmarshal(plain, &items) != nil || len(items) == 0 || len(items) > MaxSecretRefs {
		ClearCredentials(items)
		return nil, errSecretBox
	}
	return items, nil
}
