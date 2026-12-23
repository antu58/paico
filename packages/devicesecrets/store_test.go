package devicesecrets

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestLocalSecrets(t *testing.T) {
	root := t.TempDir()
	open := func(origin, user, node string) *Store {
		s, err := New(root, origin, user, node)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open("one", "a", "desk")
	raw := []byte("tenant-synthetic-value")
	r := protocol.SecretRequest{Method: "PUT", Name: "CI_KEY", Description: "build", BotID: "alpha"}
	if err := r.Seal(s.PublicKey(), raw); err != nil {
		t.Fatal(err)
	}
	call := func(s *Store, r protocol.SecretRequest) protocol.Message {
		m := s.Reply(protocol.Message{Type: protocol.DeviceSecrets, SecretRequest: &r})
		data, _ := json.Marshal(m)
		if bytes.Contains(data, raw) || bytes.Contains(data, []byte(`"value"`)) {
			t.Fatal("credential response")
		}
		return m
	}
	changed := r
	changed.BotID = ""
	if call(s, changed).Error == "" || call(s, r).Error != "" || call(s, r).Error != "exists" {
		t.Fatal("scope authentication or create-only violation")
	}
	for _, name := range []string{"env", "key"} {
		path := filepath.Join(s.dir, name)
		info, err := os.Stat(path)
		if err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0600 {
			t.Fatal("private file required")
		}
		b, err := os.ReadFile(path)
		if err != nil || bytes.Contains(b, raw) || bytes.Contains(b, []byte("CI_KEY")) {
			t.Fatal("plaintext snapshot")
		}
	}
	for _, other := range []*Store{open("two", "a", "desk"), open("one", "b", "desk"), open("one", "a", "other")} {
		if len(call(other, protocol.SecretRequest{Method: "GET"}).Secrets) != 0 || call(other, r).Error == "" {
			t.Fatal("cross-scope access")
		}
	}
	s = open("one", "a", "desk")
	refs := []string{r.Name}
	values, err := s.Resolve("alpha", refs)
	if err != nil || len(values) != 1 || !bytes.Equal(values[0].Value, raw) {
		t.Fatal("restart")
	}
	protocol.ClearCredentials(values)
	if len(call(s, protocol.SecretRequest{Method: "GET", BotID: "beta"}).Secrets) != 0 {
		t.Fatal("foreign projection")
	}
	for _, names := range [][]string{{r.Name, "MISSING"}, {r.Name, r.Name}} {
		if v, err := s.Resolve("alpha", names); err == nil || v != nil {
			t.Fatal("partial resolution")
		}
	}
	if _, err := s.Resolve("beta", refs); err == nil {
		t.Fatal("foreign job")
	}
	data := filepath.Join(s.dir, "env")
	b, err := os.ReadFile(data)
	if err != nil {
		t.Fatal(err)
	}
	b[0] ^= 1
	if err = os.WriteFile(data, b, 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Resolve("alpha", refs); err == nil || call(s, protocol.SecretRequest{Method: "GET"}).Error == "" {
		t.Fatal("tampered snapshot accepted")
	}
}
