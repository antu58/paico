package main

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestUserCLIWorkerProfiles(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root = filepath.Join(root, "profiles")
	t.Setenv("SKIFF_USER_CLI_HOMES_DIR", root)
	a, b := strings.Repeat("a", 32), strings.Repeat("b", 32)
	c := config{UserID: a, StateDir: t.TempDir(), shared: &sharedTenant{}}
	j := protocol.Job{UserID: a, Engine: "gemini", Model: "gemini-3-flash", Thinking: "medium", AuthKind: "cli_login", Task: "fixture"}
	file := ".gemini/oauth_creds.json"
	for _, user := range []string{a, b} {
		writeAgentFixture(t, root, user+"/gemini/"+file, `{"refresh_token":"`+user+`"}`, 0600)
	}
	home, err := prepareUserHome(c, j)
	if err != nil {
		t.Fatal(err)
	}
	if keys := cliSecrets(home, "gemini"); !slices.Contains(keys, a) || slices.Contains(keys, b) {
		t.Fatal("wrong credential profile")
	}
	if len(readProbeFile(filepath.Join(home, ".gemini/settings.json"))) == 0 {
		t.Fatal("missing gemini config")
	}
	args := executionArguments(j, engine{}, nil, nil)
	if !slices.Contains(args, "stream-json") || !slices.Contains(args, j.Model) || !strings.HasPrefix(args[len(args)-1], "--prompt=") {
		t.Fatal("bad noninteractive Gemini arguments")
	}
	if err = removeProfile(c.StateDir, j.Engine); err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(home, file)); !os.IsNotExist(err) {
		t.Fatal("credential in resumable state")
	}
	j.UserID = b
	if _, err = prepareUserHome(c, j); err == nil {
		t.Fatal("accepted wrong user")
	}
	j.UserID = a
	j.Engine = "../../gemini"
	if _, err = prepareUserHome(c, j); err == nil {
		t.Fatal("accepted invalid engine")
	}
	j.Engine = "gemini"
	src := filepath.Join(root, a, j.Engine, file)
	if err = os.Remove(src); err != nil {
		t.Fatal(err)
	}
	if err = os.Link(filepath.Join(root, b, j.Engine, file), src); err == nil {
		if _, err = prepareUserHome(c, j); err == nil {
			t.Fatal("accepted a multiply-linked credential")
		}
		if err = os.Remove(src); err != nil {
			t.Fatal(err)
		}
	}
	if err = os.Symlink(filepath.Join(root, b, j.Engine, file), src); err != nil {
		t.Skip("symlinks unavailable")
	}
	if _, err = prepareUserHome(c, j); err == nil {
		t.Fatal("followed another profile")
	}
	s := newWorkerSummary("gemini", nil, "")
	s.event([]byte(`{"type":"init","session_id":"fixture"}`))
	s.event([]byte(`{"type":"message","role":"assistant","content":"done"}`))
	s.event([]byte(`{"type":"result","status":"success"}`))
	if s.summary != "done" || s.sessionRef != "fixture" || s.failed {
		t.Fatal("Gemini result missing")
	}
	z := newWorkerSummary("zcode", nil, "")
	z.event([]byte(`{"type":"result","response":"v2 answer"}`))
	if z.summary != "v2 answer" {
		t.Fatal("missing ZCode result")
	}
}
