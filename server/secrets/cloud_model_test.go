package secrets

import (
	"bytes"
	"strings"
	"testing"
)

func TestCloudEnvelopeIsolation(t *testing.T) {
	t.Setenv("PAICO_SECRET_STORE", "local")
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("1", 64))
	s, err := Open(nil)
	if err != nil {
		t.Fatal(err)
	}
	r := CloudModel{Owner: "a", ID: "key_1", Provider: "openai-completions", URL: "https://example.org", Binding: "generation", Version: 1}
	plain := []byte("synthetic-canary")
	if err = r.Seal(s, plain); err != nil {
		t.Fatal(err)
	}
	b, err := r.Open(s)
	if err != nil || !bytes.Equal(b, plain) {
		t.Fatal("not reversible")
	}
	clear(b)
	for _, mutate := range []func(*CloudModel){
		func(m *CloudModel) { m.Owner = "b" }, func(m *CloudModel) { m.ID = "key_2" },
		func(m *CloudModel) { m.Provider = "anthropic" }, func(m *CloudModel) { m.URL += ".invalid" },
		func(m *CloudModel) { m.Binding = "next" }, func(m *CloudModel) { m.Version++ },
		func(m *CloudModel) { m.Nonce = nil }, func(m *CloudModel) { m.Wrapped = nil },
	} {
		other := r
		mutate(&other)
		if _, err = other.Open(s); err == nil {
			t.Fatal("envelope substitution accepted")
		}
	}
	local := s.(*LocalEnvelopeStore)
	if _, _, err = local.unseal(r.Ciphertext, r.Nonce, r.Wrapped, aad(Ref{"a", "key_1"}, Meta{}, 1), 1); err == nil {
		t.Fatal("opened as vault credential")
	}
	t.Setenv("PAICO_SECRET_MASTER_KEY", strings.Repeat("2", 64))
	wrong, _ := Open(nil)
	if _, err = r.Open(wrong); err == nil {
		t.Fatal("accepted other master")
	}
}
