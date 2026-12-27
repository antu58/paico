package main

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func fixtureCLIName(name string) string {
	if name == "cursor" {
		return "cursor-agent"
	}
	return name
}

var accountFiles = map[string]string{"copilot": ".copilot/config.json", "cursor": ".config/cursor/auth.json", "kimi": ".kimi/credentials/kimi-code.json"}

func seedAccountCLIs(t *testing.T, home string) {
	for name, rel := range accountFiles {
		content := `{"accessToken":"fixture-private","refreshToken":"tiny"}`
		if name == "copilot" {
			content = `{"copilot_tokens":{"github.com:user":"fixture-private"},"model":"gpt-mini","models":["gpt-mini","claude-opus"]}`
		}
		writeAgentFixture(t, home, rel, content, 0600)
	}
	writeAgentFixture(t, home, ".cursor/cli-config.json", `{"model":{"modelId":"auto"},"models":["auto","composer"]}`, 0600)
	writeAgentFixture(t, home, ".kimi/config.toml", `default_model = "kimi-code/flash"
[models."kimi-code/flash"]
[models."kimi-code/pro"]
[providers.kimi]
api_key="tiny"
`, 0600)
}

func TestAccountCatalogAndFileReference(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	t.Setenv("OPENAI_API_KEY", "not-for-this-engine")
	writeAgentFixture(t, home, "bin/copilot", `#!/bin/sh
test -z "$OPENAI_API_KEY" || exit 2
case "$1" in
 --help) echo '--model <model> Set model (choices: "gpt-mini", "claude-opus")';;
 --version) echo "1.0.0";;
esac`, 0700)
	writeAgentFixture(t, home, ".copilot/hosts.json", `{"github.com":{"oauth_token":"fixture-private"}}`, 0600)
	p := probeAgentWithCache(t.Context(), nil, "copilot", true, false, nil)
	if !p.Available || len(p.Models) != 2 || p.Version != "1.0.0" {
		t.Fatal(p)
	}
	writeAgentFixture(t, home, "bin/kimi", "#!/bin/sh\\nexit 0", 0700)
	writeAgentFixture(t, home, ".kimi/config.toml", `[providers.kimi.oauth]
storage="file"
key="oauth/kimi-code"`, 0600)
	if p := probeAgentWithCache(t.Context(), nil, "kimi", true, true, nil); p.Available {
		t.Fatal("reference without credentials")
	}
}

func TestCursorCLIIdentity(t *testing.T) {
	home := isolatedAgentHome(t)
	t.Setenv("PATH", filepath.Join(home, "bin"))
	t.Setenv("CURSOR_API_KEY", "fixture-private")
	writeAgentFixture(t, home, "bin/agent", "#!/bin/sh\necho 'Some other agent'\n", 0700)
	if _, ok := resolveEngine(nil, "cursor"); ok {
		t.Fatal("unrelated agent")
	}
	writeAgentFixture(t, home, "bin/agent", `#!/bin/sh
case "$1" in
 --help) test -z "$CURSOR_API_KEY" && echo "Cursor Agent CLI";;
 --list-models) echo 'composer - Composer';echo 'fixture-private - sensitive';;
 --version) echo "1.2.3";;
esac`, 0700)
	if p := probeAgentWithCache(t.Context(), nil, "cursor", true, true, nil); p.Found {
		t.Fatal("fast scan cannot verify agent")
	}
	if p := probeAgentWithCache(t.Context(), nil, "cursor", true, false, nil); !p.Available || p.DefaultModel != "composer" || len(p.Models) != 1 {
		t.Fatal(p)
	}
	writeAgentFixture(t, home, "bin/cursor-agent", "#!/bin/sh\nexit 0", 0700)
	if e, ok := resolveEngine(nil, "cursor"); !ok || filepath.Base(e.Executable) != "cursor-agent" {
		t.Fatal(e)
	}
}

func accountRecord(engine, message string) string {
	data, _ := json.Marshal(message)
	switch engine {
	case "copilot":
		return `{"type":"session.start","data":{"sessionId":"native-id"}}
{"type":"assistant.message","data":{"content":` + string(data) + `}}`
	case "cursor":
		return `{"type":"result","session_id":"native-id","result":` + string(data) + `}`
	default:
		return `{"role":"assistant","content":[{"type":"text","text":` + string(data) + `}]}`
	}
}

func TestAccountCLIWorkers(t *testing.T) {
	for engine, rel := range accountFiles {
		t.Run(engine, func(t *testing.T) {
			home := isolatedAgentHome(t)
			seedAccountCLIs(t, home)
			question := `{"type":"worker_question","kind":"decision","title":"Choose","summary":"Choose a path","options":[{"id":"retry","label":"Continue"}]}`
			ref, flag := "native-id", "--resume native-id"
			if engine == "kimi" {
				ref = strings.Repeat("b", 32)
				flag = "--session " + ref
			}
			script := `set -eu
grep -q fixture-private "$HOME/` + rel + `"
test ! -e "$HOME/.paico/mcp.cjs"
case "$*" in *--thinking*|*--effort*)exit 3;; *"--model chosen"*) ;; *) exit 4;; esac
echo "private diagnostics" >&2
if test -e "$HOME/history";then
 case "$*" in *"` + flag + `"*) ;; *)exit 5;; esac
 printf '%s\n' '` + accountRecord(engine, "done fixture-private") + `'
else
 touch "$HOME/history"
 printf '%s\n' '` + accountRecord(engine, question) + `'
fi`
			c, j, _ := localFixture(t, engine, script)
			j.Model = "chosen"
			conn, frames := workerSocket(t)
			unsupported := j
			unsupported.Thinking = "high"
			runJob(t.Context(), c, &cache{}, conn, unsupported)
			if failed := requireFrame(t, frames, protocol.WorkerResult, j.ID); failed.Failure == nil || failed.Failure.Code != "model_unavailable" {
				t.Fatal("accepted effort without an adapter flag")
			}
			q := runJob(t.Context(), c, &cache{}, conn, j)
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			if q == nil || q.SessionRef != ref {
				t.Fatalf("missing question %v", q)
			}
			if _, err := os.Stat(filepath.Join(workerSessionDir(c, j.ID), "home", rel)); !os.IsNotExist(err) {
				t.Fatal("credential retained")
			}
			j.SessionRef = ref
			j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "first", OptionID: "retry"}}
			if runJob(context.Background(), c, &cache{}, conn, j) != nil {
				t.Fatal("resume failed")
			}
			requireFrame(t, frames, protocol.WorkerRunning, j.ID)
			result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
			if result.Status != "succeeded" || result.Log != "done [redacted]" {
				t.Fatal(result)
			}
			var store liveProgressStore
			store.enqueue(j.ID, engine, 1)
			s := newWorkerSummary(engine, nil, "")
			s.secrets = cliSecrets(home, engine)
			s.live = &progressObserver{store: &store, id: j.ID, redact: s.redactCredentials}
			s.Write([]byte(accountRecord(engine, "checking fixture-private") + "\n"))
			if tail := store.snapshot(j.ID).OutputTail; !strings.Contains(tail, "checking [redacted]") {
				t.Fatal(tail)
			}
		})
	}
}
