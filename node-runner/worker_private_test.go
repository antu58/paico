package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func TestWorkerPrivateInput(t *testing.T) {
	for _, name := range protocol.ExternalEngines() {
		t.Run(name, func(t *testing.T) {
			home := isolatedAgentHome(t)
			t.Setenv("PAICO_WORKSPACES_DIR", "")
			seedAccountCLIs(t, home)
			t.Setenv("PAICO_MANAGED_HOME", home)
			script := fmt.Sprintf(`printf '%%s\0' "$@" > '%[1]s/argv'
printf '%%s' "$PAICO_WORKSPACES_DIR" > '%[1]s/workspaces'
/bin/cat > '%[1]s/input'
file=$(/usr/bin/grep -Eo '/[^"\\]*/paico-instruction-[[:alnum:]]+/instruction.txt' '%[1]s/input')
/bin/cat "$file" > '%[1]s/task'
`, home)
			c, j, _ := localFixture(t, name, script)
			if protocol.ManagedCLI(name) {
				c.DeviceType = "desktop"
				c.toolbox = newToolbox(c.StateDir)
				e := c.toolbox.engine(name, filepath.Join(c.toolbox.root, name, "v-1"))
				if e.home != "" {
					if err := os.MkdirAll(e.home, 0700); err != nil {
						t.Fatal(err)
					}
				}
				if e.script != "" {
					writeAgentFixture(t, filepath.Dir(e.script), filepath.Base(e.script), "// fixture", 0600)
				}
				writeManagedFixture(t, c.toolbox, name, "#!/bin/sh\nif test \"$1\" = --help; then echo '--new-project --dangerously-skip-permissions --input-format'; exit; fi\n"+script)
			}
			dir, err := ensureRouterBotDir(c.StateDir)
			if err != nil {
				t.Fatal(err)
			}
			const memory = "memory-marker '\"\n第二行"
			writeAgentFixture(t, dir, "MEMORY.md", memory, 0600)
			j.Task = "--task-marker '\"\n" + strings.Repeat("X", 42<<10) + "\nEND"
			conn, _ := workerSocket(t)
			runJob(t.Context(), c, &cache{}, conn, j)
			args, err := os.ReadFile(filepath.Join(home, "argv"))
			if err != nil {
				t.Fatal(err)
			}
			flags := strings.ReplaceAll(string(args), "\x00", " ")
			suffix := map[string]string{"codex": "- ", "agy": "--input-format=stream-json ", "kimi": "-p --stdin "}[name]
			if !strings.HasSuffix(flags, suffix) {
				t.Errorf("missing %s transport", name)
			}
			if len(args) > 32766 || strings.Contains(string(args), "-marker") {
				t.Errorf("private prompt in %d bytes of argv", len(args))
			}
			input, err := os.ReadFile(filepath.Join(home, "input"))
			if err != nil {
				t.Fatal(err)
			}
			if name == "agy" {
				var m struct {
					Event   string
					Message struct{ Content string }
				}
				if json.Unmarshal(input, &m) != nil || m.Event != "user" {
					t.Fatal("invalid stream input")
				}
				input = []byte(m.Message.Content)
			}
			root, err := os.ReadFile(filepath.Join(home, "workspaces"))
			if err != nil || string(root) != filepath.Join(home, ".paico", "workspaces") || strings.Count(string(input), "$PAICO_WORKSPACES_DIR/<repo>/<name>") != 1 || !strings.Contains(string(input), "never beside the main checkout") {
				t.Fatal("missing default workspace root or worktree rule")
			}
			if _, err := os.Stat(string(root)); !os.IsNotExist(err) {
				t.Fatal("worker launch created an unused workspace")
			}
			task, err := os.ReadFile(filepath.Join(home, "task"))
			if err != nil || string(task) != j.Task || strings.Contains(string(input), "--task-marker") || strings.Count(string(input), memory) != 1 {
				t.Fatalf("incomplete prompt: %d bytes", len(input))
			}
		})
	}
}

func TestWorkerSteerUsage(t *testing.T) {
	c, j, exe := localFixture(t, "codex", `cat >/dev/null
echo '{"type":"thread.started","thread_id":"original"}'
if [ ! -f "$0.first" ]; then
 echo '{"type":"turn.completed","usage":{"input_tokens":20,"output_tokens":7}}'
 touch "$0.first"
 exec sleep 20
elif [ ! -f "$0.second" ]; then
 echo '{"type":"turn.completed","usage":{"input_tokens":30,"output_tokens":10}}'
 touch "$0.second"
 exec sleep 20
fi
echo '{"type":"item.completed","item":{"type":"agent_message","text":"done"}}'
echo '{"type":"turn.completed","usage":{"input_tokens":45,"output_tokens":13}}'`)
	conn, frames := workerSocket(t)
	conn.workerUsage = true
	ctx, cancel := context.WithCancel(t.Context())
	var wg sync.WaitGroup
	defer func() { cancel(); wg.Wait() }()
	q := &workerQueue{ctx: ctx, config: c, cache: &cache{}, conn: conn, wg: &wg, running: map[string]context.CancelCauseFunc{}, canceled: map[string]bool{}}
	q.submitDispatch(j, "")
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	for _, note := range []string{"first", "second"} {
		deadline := time.Now().Add(5 * time.Second)
		for {
			if _, err := os.Stat(exe + "." + note); err == nil {
				break
			}
			if time.Now().After(deadline) {
				t.Fatal("missing step", note)
			}
			time.Sleep(10 * time.Millisecond)
		}
		d := protocol.WorkerDecisionPayload{QuestionID: note, Guidance: note}
		j.ResumeHistory = append(j.ResumeHistory, d)
		job := j
		if err := q.accept(protocol.Message{Type: protocol.WorkerResume, WorkerID: j.ID, DecisionID: note, CommandID: "cmd-" + note, Job: &job, Decision: &d}); err != nil {
			t.Fatal(err)
		}
	}
	var input, output int64
	var count int
	for {
		select {
		case m := <-frames:
			switch m.Type {
			case "worker_usage":
				if m.Usage.ResumeIndex != count {
					t.Fatal(m.Usage)
				}
				count++
				input += m.Usage.Input
				output += m.Usage.Output
			case protocol.WorkerResult:
				if count != 3 || input != 45 || output != 13 || m.Status != "succeeded" {
					t.Fatalf("steps=%d input=%d output=%d status=%s", count, input, output, m.Status)
				}
				return
			}
		case <-time.After(5 * time.Second):
			t.Fatal("missing terminal frame")
		}
	}
}
