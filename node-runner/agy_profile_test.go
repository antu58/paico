package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestAgyUnifiedProfile1531(t *testing.T) {
	home := isolatedAgentHome(t)
	root, err := filepath.EvalSymlinks(home)
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("SKIFF_USER_CLI_HOMES_DIR", filepath.Join(root, "profiles"))
	user := strings.Repeat("c", 32)
	src := filepath.Join(cliHomesRoot(), protocol.ProviderPool, "agy")
	c := config{UserID: user, StateDir: t.TempDir(), shared: &sharedTenant{}}
	j := protocol.Job{UserID: user, Engine: "agy", AuthKind: "cli_login"}
	put := func(file, body string) { t.Helper(); writeAgentFixture(t, src, file, body, 0600) }
	reject := func() {
		t.Helper()
		if _, e := prepareUserHome(c, j); e == nil {
			t.Fatal("invalid pair admitted")
		}
	}
	put(".paico-models.json", `{"models":[]}`)
	reject()
	put(agyUnified, `{"access_token":"synthetic-pair-a"}`)
	reject()
	put(agyTokenFile, "synthetic-legacy")
	reject()
	put(agySession, "not empty")
	reject()
	put(agySession, "")
	put(agyUnified, "{}")
	reject()
	put(agyUnified, `{"access_token":"synthetic-pair-a"}`)
	staged, e := prepareUserHome(c, j)
	if e != nil {
		t.Fatal(e)
	}
	info, e := os.Stat(filepath.Join(staged, agySession))
	if e != nil || info.Size() != 0 {
		t.Fatal("missing marker")
	}
	if !slices.Contains(cliSecrets(staged, "agy"), "synthetic-pair-a") {
		t.Fatal("unredacted login")
	}
	put(agyUnified, "synthetic-pair-b")
	if sameAgyProfile(src, staged) {
		t.Fatal("stale account accepted")
	}
	if _, e = prepareUserHome(c, j); e != nil {
		t.Fatal(e)
	}
	if !slices.Contains(cliSecrets(staged, "agy"), "synthetic-pair-b") {
		t.Fatal("stale staged profile")
	}
	if e = removeProfile(c.StateDir, "agy"); e != nil {
		t.Fatal(e)
	}
	if _, e = os.Lstat(filepath.Join(staged, agySession)); !os.IsNotExist(e) {
		t.Fatal("marker retained")
	}
	marker := filepath.Join(src, agySession)
	if e = os.Link(marker, marker+".alias"); e != nil {
		t.Fatal(e)
	}
	reject()
	if e = os.Remove(marker); e != nil {
		t.Fatal(e)
	}
	reject()
	if e = os.Symlink(marker+".alias", marker); e == nil {
		reject()
	}
}

func TestAgyUnifiedFastProbeAndEvents1531(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", home)
	writeAgentFixture(t, home, "agy", "#!/bin/sh\necho 'gemini-test'\n", 0700)
	writeAgentFixture(t, home, agyUnified, "synthetic-first", 0600)
	writeAgentFixture(t, home, agySession, "", 0600)
	p := probeAgentWithCache(context.Background(), nil, "agy", false, true, nil)
	if !p.Found || !p.Available {
		t.Fatal("cold probe missed unified pair")
	}
	before, _ := agyCredentials(home, "agy")
	writeAgentFixture(t, home, agyUnified, "synthetic-other", 0600)
	if after, _ := agyCredentials(home, "agy"); after == before {
		t.Fatal("cache survived rotation")
	}
	writeAgentFixture(t, home, agySession, "x", 0600)
	if probeAgentWithCache(context.Background(), nil, "agy", false, false, nil).Available {
		t.Fatal("models overrode invalid pair")
	}
	for _, denied := range []string{`{"command":true}`, `["command"]`} {
		s := newWorkerSummary("agy", nil, "")
		s.agyEvent([]byte(`{"event":"step_update","step_index":8,"step_type":"CORTEX_STEP_TYPE_AGENT_RESPONSE","step_update":{"text_delta":"partial"}}`))
		if s.agyStepIndex != 8 || s.agyStepType != "agent_response" || s.summary != "" {
			t.Fatal("bad progress")
		}
		s.agyEvent([]byte(`{"event":"result","denied_actions":` + denied + `,"result":{"status":"SUCCESS","conversation_id":"fixture-test","response":"answer"}}`))
		if s.summary != "answer" || s.outcome.failure() != approvalFailure {
			t.Fatal("denied action lost")
		}
	}
	stopped := 0
	w := agyAuthWatch{stop: func() { stopped++ }}
	w.Write([]byte("{\"text\":\"Waiting for authentication\"}\n"))
	if stopped != 0 {
		t.Fatal("quoted text stopped process")
	}
	w.Write([]byte("Waiting for authen"))
	w.Write([]byte("tication..."))
	if stopped != 1 {
		t.Fatal("did not stop auth wait")
	}
}
