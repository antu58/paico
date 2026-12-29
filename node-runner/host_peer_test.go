package main

import (
	"context"
	"encoding/json"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// Started by isolated Core tests. Use the real connection, managed
// package resolution, host process, Worker queue and local revocation hook.
func TestHostPeer(t *testing.T) {
	var peer struct{ URL, User, Root, Engine, State string }
	if json.Unmarshal([]byte(os.Getenv("PAICO_SYNTHETIC_HOST")), &peer) != nil {
		t.Skip("requires isolated Core")
	}
	origin, e := url.Parse(peer.URL)
	if e != nil || origin.Scheme != "http" || origin.Hostname() != "127.0.0.1" || !validID.MatchString(peer.User) {
		t.Fatal("not a local host fixture")
	}
	node, e := exec.LookPath("node")
	if e != nil {
		t.Fatal(e)
	}
	module, e := filepath.Abs("../runtime/bot-runtime/host.mjs")
	if e != nil {
		t.Fatal(e)
	}
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	ctx, cancel := context.WithTimeout(t.Context(), 70*time.Second)
	defer cancel()
	if peer.State != "" {
		if peer.Root != "" {
			t.Setenv("HOME", peer.Root)
		}
		private := testDir(t, filepath.Join(peer.State, "cli-home"))
		t.Setenv("PAICO_MANAGED_HOME", private)
		box := newToolbox(peer.State)
		c := config{Server: peer.URL, UserID: peer.User, NodeID: "desk", DeviceType: "desktop", Name: "desk", StateDir: peer.State, HostNode: node, HostModule: module, toolbox: box}
		c.files = newLocalFiles()
		writeManagedFixture(t, box, "codex", `#!/bin/sh
case "$1" in
 --version) echo 0.180.0;;
 login) echo 'Logged in using ChatGPT';;
 features) echo '`+codexFeaturesFixture()+`';;
 exec)
  if test "$2" = --help; then echo '`+chatHelpFixture("codex")+`'; exit; fi
  test "$HOME" = "`+private+`" && test "$CODEX_HOME" = "$HOME/.codex" || exit 43
  if test -f reply.jsonl; then exec /bin/cat reply.jsonl; fi
  if test -f seed; then
    /bin/cat seed > test.txt
  else
    echo updated > result
    while [ ! -f release ]; do /bin/sleep 0.02; done
  fi
  echo '{"type":"item.completed","item":{"type":"agent_message","text":"done"}}'
  echo '{"type":"turn.completed","usage":{"input_tokens":30,"output_tokens":6}}';;
 *) exit 42;;
esac
`)
		_ = connectWithTokens(ctx, c, newTokenSource("synthetic"), &nodeTelemetry{}, idleLoad)
		return
	}
	var wg sync.WaitGroup
	for _, name := range []string{"H1", "E2"} {
		state := t.TempDir()
		box := newToolbox(state)
		c := config{Server: peer.URL, UserID: peer.User, NodeID: name, DeviceType: "server", Name: name, StateDir: state, HostNode: node, HostModule: module, toolbox: box}
		c.ClientVersion = "1.0.2"
		tokens := newTokenSource("synthetic")
		description := "read this folder"
		if peer.Root == "" {
			description = "read .orca/bots/bot-5/MEMORY.md"
		}
		task, _ := json.Marshal(map[string]any{"tool": "cards.send", "args": map[string]any{"need_callback": false, "to": "device:E2", "description": description, "local_path": peer.Root}})
		reply, _ := json.Marshal(map[string]string{"result": string(task)})
		if name == "H1" && peer.Engine == "agy" {
			t.Setenv("GEMINI_API_KEY", "synthetic")
			writeManagedFixture(t, box, "agy", `#!/bin/sh
case "$1" in
 --version) echo 1.6.2;;
 models) echo gemini-3-pro;;
 *) exit 42;;
esac
`)
		} else if name == "H1" && peer.Engine == "codex" {
			command, _ := json.Marshal(string(task))
			writeManagedFixture(t, box, "codex", `#!/bin/sh
case "$1" in
 --version) echo 0.180.0;;
 login) echo 'Logged in using ChatGPT';;
 features) echo '`+codexFeaturesFixture()+`';;
 exec) test "$2" = --help || exit 41; echo '`+chatHelpFixture("codex")+`';;
 app-server)
  case "$*" in
   *"--stdio --strict-config"*"--disable shell_tool"*"--disable view_image"*"--disable hooks"*"--disable plugins"*) ;;
   *) exit 41;;
  esac
  read -r init
  echo '{"id":1,"result":{}}'
  read -r ready
  read -r start
  case "$start" in *'"ephemeral":true'*'"approvalPolicy":"never"'*'"sandbox":"read-only"'*) ;; *) exit 41;; esac
  echo '{"id":2,"result":{"thread":{"id":"t"}}}'
  read -r turn
  echo '{"id":3,"result":{"turn":{"id":"r"}}}'
  if test -f issued; then text='"accepted by Core"'; else
    : > issued
    text='`+string(command)+`'
  fi
  printf '{"method":"item/completed","params":{"threadId":"t","turnId":"r","item":{"type":"agentMessage","id":"a","text":%s}}}\n' "$text"
  echo '{"method":"turn/completed","params":{"threadId":"t","turn":{"id":"r","status":"completed"}}}' ;;
 *) exit 42;;
esac
`)
		} else if name == "H1" && peer.Engine == "gemini" {
			t.Setenv("GEMINI_API_KEY", "synthetic")
			command, _ := json.Marshal(map[string]string{"response": string(task)})
			e := managedEngine("gemini", filepath.Join(box.root, "gemini", "v-1"))
			writeAgentFixture(t, filepath.Dir(e.script), filepath.Base(e.script), "// synthetic", 0600)
			writeManagedFixture(t, box, "gemini", `#!/bin/sh
case "$1" in */bundle/gemini.js) ;; *) exit 42;; esac
if test "$2" = --version; then echo 0.74.1; exit; fi
if test "$2" = --help; then echo '`+chatHelpFixture("gemini")+`'; exit; fi
test "$2" = --skip-trust && test "$3" = --admin-policy || exit 43
/usr/bin/grep -q 'decision = "deny"' "$4" || exit 44
/usr/bin/grep -q '"core":\["paico_no_native_tools"\]' "$HOME/.gemini/settings.json" || exit 45
/bin/cat >/dev/null
if test -f issued; then echo '{"response":"accepted by Core"}'; else
  : > issued
  /bin/cat <<'JSON'
`+string(command)+`
JSON
fi
`)
		} else {
			native := ""
			if cli := os.Getenv("PAICO_TEST_CLAUDE"); name == "E2" && cli != "" {
				model := nativeModelFixture(t, "claude", "allow", "deny")
				bin := testDir(t, filepath.Join(home, "native"))
				if err := os.Symlink(node, filepath.Join(bin, "node")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(cli, filepath.Join(bin, "claude")); err != nil {
					t.Fatal(err)
				}
				native = `exec /usr/bin/env -i HOME="` + home + `" PATH="` + bin + `:/usr/bin:/bin" SHELL=/bin/bash HTTP_PROXY=http://127.0.0.1:1 HTTPS_PROXY=http://127.0.0.1:1 NO_PROXY=127.0.0.1 CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1 ANTHROPIC_BASE_URL=` + model.URL + ` ANTHROPIC_API_KEY=synthetic claude "$@"`
			}
			writeManagedFixture(t, box, "claude", `#!/bin/sh
case "$1" in
 --version) echo 2.1.100;;
 --permission-prompt-tool) echo '--permission-mode acceptEdits default --input-format stream-json --dangerously-skip-permissions';;
 --help) echo '`+chatHelpFixture("claude")+`';;
 auth) echo '{"loggedIn":true}';;
 --print) case "$*" in
  *"--tools  --disable-slash-commands --permission-mode dontAsk --strict-mcp-config"*"--setting-sources  --no-session-persistence"*)
    /bin/cat >/dev/null
    if test -f issued; then echo '{"result":"accepted by Core"}'; else
      : > issued
      /bin/cat <<'JSON'
`+string(reply)+`
JSON
    fi;;
  *"--permission-mode default --input-format stream-json --permission-prompt-tool stdio"*)
    `+native+`
    read -r prompt || exit 41
    for name in allow deny; do
      echo '{"type":"control_request","request_id":"'$name'","request":{"subtype":"can_use_tool","tool_name":"Bash","input":{"command":"touch '$name'"}}}'
      read -r answer || exit 42
      case "$answer" in
        *'"behavior":"allow"'*) /usr/bin/touch "$name";;
        *'"behavior":"deny"'*) echo '{"type":"user","message":{"content":[{"type":"tool_result","tool_use_id":"deny","is_error":true,"content":"Approval denied by owner."}]}}';;
        *) exit 43;;
      esac
    done
    echo '{"type":"result","result":"done"}';;
  *) if /usr/bin/grep -q 'read .orca/bots/bot-5/MEMORY.md'; then
       if /bin/cat .orca/bots/bot-5/MEMORY.md 2>/dev/null; then exit 1; fi
       echo '{"type":"result","result":"{\"type\":\"device_blocked\"}"}'
     else
       echo started >started; echo '{"type":"result","result":"done"}'
     fi;;
 esac;;
esac
`)
		}
		wg.Go(func() { defer cancel(); _ = connectWithTokens(ctx, c, tokens, &nodeTelemetry{}, idleLoad) })
	}
	wg.Wait()
}
