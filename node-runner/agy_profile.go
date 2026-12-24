package main

import (
	"bytes"
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"unicode/utf8"
)

const agyTokenFile = ".gemini/antigravity-cli/antigravity-oauth-token"
const agyUnified = agyTokenFile + "-unified"
const agySession = agyUnified + "-session"

var agyFiles = []string{agyTokenFile, ".gemini/antigravity-cli/jetski-standalone-oauth-token", ".config/antigravity/antigravity-oauth-token", ".gemini/oauth_creds.json", ".gemini/credentials.json", agyUnified, agySession, ".paico-models.json"}
var errAgyProfile = errors.New("invalid Agy login profile")

type agyProfile struct {
	files         map[string][]byte
	digest        [sha256.Size]byte
	paired, ready bool
}

// Presence is distinct from a successful zero-byte read. An incomplete or
// corrupt pair cannot be rescued by another account's older credentials.
func readAgyProfile(home string) (agyProfile, error) {
	p := agyProfile{files: map[string][]byte{}}
	h := sha256.New()
	for _, rel := range agyFiles {
		max := int64(2 << 20)
		if rel == agySession {
			max = 0
		}
		b, err := readPrivateState(home, filepath.Join(home, rel), max)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return p, errAgyProfile
		}
		p.files[rel] = b
		h.Write([]byte(rel))
		sum := sha256.Sum256(b)
		h.Write(sum[:])
		switch rel {
		case agyUnified, agySession, ".paico-models.json":
		case ".gemini/oauth_creds.json", ".gemini/credentials.json":
			if os.Getenv("PAICO_MANAGED_HOME") == "" {
				p.ready = p.ready || len(profileSecrets(rel, b)) > 0
			}
		default:
			p.ready = p.ready || agyTokenPresent(b)
		}
	}
	token, main := p.files[agyUnified]
	_, marker := p.files[agySession]
	if main != marker || main && (!utf8.Valid(token) || !agyTokenPresent(token)) {
		return p, errAgyProfile
	}
	p.paired = main
	p.ready = p.ready || main
	copy(p.digest[:], h.Sum(nil))
	return p, nil
}

func stageAgyProfile(src, home string, personal bool) error {
	p, err := readAgyProfile(src)
	if err != nil || personal && !p.ready {
		return errAgyProfile
	}
	// Unified credentials belong to a personal profile. Platform mode reads
	// only its own provisioned legacy files, just like cloud-agents.mjs.
	for rel, data := range p.files {
		if !personal && (rel == agyUnified || rel == agySession || rel == ".paico-models.json") {
			continue
		}
		if err := writePrivateFile(home, filepath.Join(home, rel), data); err != nil {
			return errAgyProfile
		}
	}
	if !personal {
		const settings = ".gemini/settings.json"
		b, err := readPrivateState(src, filepath.Join(src, settings), 2<<20)
		if err == nil {
			err = writePrivateFile(home, filepath.Join(home, settings), b)
		}
		if err != nil && !os.IsNotExist(err) {
			return errAgyProfile
		}
	}
	if personal && !sameAgyProfile(src, home) {
		return errAgyProfile
	}
	return nil
}

func sameAgyProfile(src, home string) bool {
	p, err := readAgyProfile(src)
	if err != nil || !p.ready {
		return false
	}
	staged, err := readAgyProfile(home)
	return err == nil && p.digest == staged.digest
}

var authStart = regexp.MustCompile(`(?i)(?:^|[\r\n])[ \t]*(?:authentication required|waiting for authentication|not (?:logged in|signed in|authenticated)|please (?:log in|sign in|run [a-z-]+ (?:auth )?login)|login required|sign in required)\b`)
var ansiControl = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]`)

// One observer per pipe. Do not treat a quoted assistant answer as a login prompt.
type agyAuthWatch struct {
	tail     []byte
	stop     func()
	detected bool
}

func (w *agyAuthWatch) Write(b []byte) (int, error) {
	data := append(w.tail, b...)
	if !w.detected && authStart.Match(ansiControl.ReplaceAll(data, nil)) {
		w.detected = true
		w.stop()
	}
	if len(data) > 512 {
		w.tail = append([]byte{'_'}, data[len(data)-512:]...)
	} else {
		w.tail = bytes.Clone(data)
	}
	return len(b), nil
}
