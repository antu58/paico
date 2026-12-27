package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// Only the CLI and load sample are synthetic. File changes are made by a real
// child of the runner, never by the server observing the actions.
func TestPaperboatPeer(t *testing.T) {
	var peer struct{ URL, User, State string }
	if json.Unmarshal([]byte(os.Getenv("PAPERBOAT_PEER_CONFIG")), &peer) != nil {
		t.Skip("requires disposable Core")
	}
	u, err := url.Parse(peer.URL)
	if err != nil || u.Scheme != "http" || u.Hostname() != "127.0.0.1" || !validID.MatchString(peer.User) ||
		!filepath.IsAbs(peer.State) || !filepath.IsLocal(filepath.Base(peer.State)) || filepath.Dir(peer.State) != os.Getenv("HOME") {
		t.Fatal("not an isolated host")
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Fatal("missing Node.js")
	}
	module, err := filepath.Abs("../runtime/bot-runtime/host.mjs")
	if err != nil {
		t.Fatal("missing host")
	}
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	t.Setenv("PAICO_MANAGED_HOME", testDir(t, filepath.Join(peer.State, "cli-home")))
	box := newToolbox(peer.State)
	writeManagedFixture(t, box, "codex", `#!/bin/sh
set -eu
case "$1" in
 --version) echo 0.180.0;;
 login) echo 'Logged in using ChatGPT';;
 features) echo '`+codexFeaturesFixture()+`';;
 exec)
  if test "$2" = --help; then echo '`+chatHelpFixture("codex")+`'; exit; fi
  test -f .paperboat
  prompt=$(/bin/cat)
  case "$prompt" in
    *edition-two*) edition=two;;
    *edition-one*) edition=one;;
    *) exit 45;;
  esac
  echo '{"type":"thread.started","thread_id":"paperboat"}'
  test -f checkpoint || echo "proof-$$" > checkpoint
  proof=$(/bin/cat checkpoint)
  case "$prompt" in
    *build-proof-*) printf '%s' "$prompt" | /usr/bin/grep -Eo 'build-proof-[0-9]+' | /usr/bin/head -1 > milestone;;
    *archive-approved*) /bin/mv draft archived;;
  esac
  /bin/sleep 30 &
  child=$!
  echo "$$ $child" >> "$edition.starts"
  printf '{"type":"item.updated","item":{"type":"command_execution","command":"check %s","aggregated_output":"%s","status":"in_progress"}}\n' "$edition" "$proof"
  count=0
  while ! test -f "$edition.release"; do
    printf . >> "$edition.actions"
    if test "$count" = 0; then : > "$edition.first"; fi
    count=$((count + 1))
    test "$count" -lt 1200 || exit 46
    /bin/sleep 0.02
  done
  kill "$child" 2>/dev/null || true
  wait "$child" 2>/dev/null || true
  if test -f reject; then exit 7; fi
  echo "$proof $edition" >> output
  printf '{"type":"item.completed","item":{"type":"agent_message","text":"%s %s"}}\n' "$proof" "$edition"
  echo '{"type":"turn.completed","usage":{"input_tokens":3,"output_tokens":1}}';;
 *) exit 42;;
esac
`)
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	c := config{Server: peer.URL, UserID: peer.User, NodeID: "paper", DeviceType: "server", Name: "paper", StateDir: peer.State,
		HostNode: node, HostModule: module, toolbox: box, files: newLocalFiles()}
	load := func(ctx context.Context) (float64, float64) {
		if _, err := os.Stat(filepath.Join(peer.State, "busy")); err == nil {
			return highLoad(ctx)
		}
		return idleLoad(ctx)
	}
	_ = connectWithTokens(ctx, c, newTokenSource("synthetic"), &nodeTelemetry{}, load)
}
