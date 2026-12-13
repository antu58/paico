package platform

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fixture(t *testing.T) Manifest {
	t.Helper()
	m, e := Load("testdata/events.json")
	if e != nil {
		t.Fatal(e)
	}
	return m
}

func TestProjectOwnedManifestAndLeastPrivilege(t *testing.T) {
	m := fixture(t)
	m.Services = append(m.Services, Service{Principal: Principal{Name: "another-service", PasswordEnv: "ANOTHER_PASSWORD"}, Publish: []string{"nb.another-service.>"}, Consume: []Consumer{{Name: "another-reader", Stream: "BASE_EVENTS", FilterSubject: "nb.event-demo.>", AckWaitSeconds: 5, MaxAckPending: 8, MaxDeliver: 3, BackoffSeconds: []int64{5, 10, 30}}}})
	raw, e := Render(m, func(string) string { return strings.Repeat("x", 24) })
	if e != nil {
		t.Fatal(e)
	}
	if strings.Contains(string(raw), `\u003e`) {
		t.Fatal("NATS does not accept escaped wildcard delimiters")
	}
	var cfg struct {
		Authorization struct {
			Users []struct {
				User        string `json:"user"`
				Permissions struct {
					Publish struct {
						Allow []string `json:"allow"`
					} `json:"publish"`
					Subscribe struct {
						Allow []string `json:"allow"`
					} `json:"subscribe"`
				} `json:"permissions"`
			} `json:"users"`
		} `json:"authorization"`
	}
	if e = json.Unmarshal(raw, &cfg); e != nil {
		t.Fatal(e)
	}
	if len(cfg.Authorization.Users) != 4 {
		t.Fatal("new service did not render")
	}
	for _, u := range cfg.Authorization.Users {
		if u.User == m.Admin.Name {
			continue
		}
		for _, p := range u.Permissions.Publish.Allow {
			if p == "$JS.API.>" || p == "$JS.ACK.>" || strings.Contains(p, "CREATE") {
				t.Fatalf("runtime can administer resources: %s", p)
			}
		}
		if len(u.Permissions.Subscribe.Allow) != 1 || u.Permissions.Subscribe.Allow[0] != "_INBOX."+u.User+".>" {
			t.Fatal("reply inbox isolation missing")
		}
	}
}

func TestManifestRejectsUnsafeContracts(t *testing.T) {
	cases := map[string]func(*Manifest){
		"cross namespace":     func(m *Manifest) { m.Services[0].Publish = []string{"other.>"} },
		"management publish":  func(m *Manifest) { m.Services[0].Publish = []string{"$JS.API.>"} },
		"duplicate durable":   func(m *Manifest) { m.Services[1].Consume = m.Services[0].Consume },
		"unbounded stream":    func(m *Manifest) { m.Streams[0].MaxBytes = -1 },
		"unbounded retries":   func(m *Manifest) { m.Services[0].Consume[0].MaxDeliver = -1 },
		"unknown stream":      func(m *Manifest) { m.Services[0].Consume[0].Stream = "MISSING" },
		"overlapping streams": func(m *Manifest) { s := m.Streams[0]; s.Name = "SECOND"; m.Streams = append(m.Streams, s) },
		"wrong filter":        func(m *Manifest) { m.Services[0].Consume[0].FilterSubject = "outside.>" },
		"shared credentials":  func(m *Manifest) { m.Services[0].PasswordEnv = m.Admin.PasswordEnv },
		"invalid backoff":     func(m *Manifest) { m.Services[0].Consume[0].BackoffSeconds = []int64{1} },
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			m := fixture(t)
			change(&m)
			if m.Validate() == nil {
				t.Fatal("invalid manifest accepted")
			}
		})
	}
}

func TestSubjectContainmentAndOverlap(t *testing.T) {
	for _, c := range []struct {
		parent, child string
		want          bool
	}{{"nb.>", "nb.a.*", true}, {"nb.a.*", "nb.a.>", false}, {"nb.a.*", "nb.a.x.y", false}, {"nb.*.created", "nb.a.created", true}, {"nb.a.>", "nb.*.created", false}, {"nb.a.>", "nb.a", false}} {
		if contains(c.parent, c.child) != c.want {
			t.Fatalf("contains(%s,%s)", c.parent, c.child)
		}
	}
	if !overlaps("nb.*.created", "nb.a.>") || overlaps("nb.a.>", "nb.b.>") {
		t.Fatal("bad overlap detection")
	}
}

func TestSecretsAndUnknownFields(t *testing.T) {
	m := fixture(t)
	if _, e := Render(m, func(string) string { return "" }); e == nil {
		t.Fatal("missing credential accepted")
	}
	data, _ := json.Marshal(m)
	p := filepath.Join(t.TempDir(), "manifest.json")
	if e := os.WriteFile(p, append(data[:len(data)-1], []byte(`,"typo":true}`)...), 0600); e != nil {
		t.Fatal(e)
	}
	if _, e := Load(p); e == nil {
		t.Fatal("unknown field accepted")
	}
}
