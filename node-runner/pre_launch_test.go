package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/antu58/skiff/packages/protocol"
)

func confirmPreLaunch(t *testing.T, ctx context.Context, c config, cache *cache, conn *connection, frames <-chan protocol.Message, j protocol.Job, repo string) protocol.Job {
	t.Helper()
	j.Path = filepath.Join(repo, "missing-directory")
	card := runJob(ctx, c, cache, conn, j)
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if card == nil || card.Kind != "decision" || card.SessionRef != "" || card.Options[0].ID != chooseTaskDirectory {
		t.Fatalf("expected pre-launch directory card, got %+v", card)
	}
	saved, err := readWorkerSession(c, j.ID, j.Engine)
	if err != nil || !saved.firstLaunch("") {
		t.Fatalf("pre-launch marker missing: %+v %v", saved, err)
	}
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "directory", OptionID: chooseTaskDirectory, CustomInput: repo}}
	return j
}

func TestPreLaunchExternal(t *testing.T) {
	for _, kind := range []string{"codex", "claude"} {
		for _, mode := range []string{"intact", "deleted-record", "missing-marker", "foreign-ref", "lost-while-reselecting"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				const ref = "f184c0a1-1234-4321-abcd-112233445566"
				const question = `{"type":"worker_question","kind":"decision","title":"Continue?","summary":"First launch","options":[{"id":"retry","label":"Continue"}]}`
				escaped := strings.ReplaceAll(question, `"`, `\"`)
				first := `{"type":"thread.started","thread_id":"` + ref + `"}` + "\n" + `{"type":"item.completed","item":{"type":"agent_message","text":"` + escaped + `"}}`
				next := `{"type":"item.completed","item":{"type":"agent_message","text":"resumed"}}`
				if kind == "claude" {
					first = `{"type":"system","subtype":"init","session_id":"` + ref + `"}` + "\n" + `{"type":"result","result":"` + escaped + `","session_id":"` + ref + `"}`
					next = `{"type":"result","result":"resumed","session_id":"` + ref + `"}`
				}
				script := fmt.Sprintf(`printf launched >> calls.txt
case "$*" in
*'exec resume '*|*'--resume '*)
  [ -f report.txt ] || exit 8
  printf '%%s\n' '%s';;
*)
  printf 'first launch' > report.txt
  printf '%%s\n' '%s';;
esac`, next, first)
				c, j, _ := localFixture(t, kind, script)
				repo := j.Path
				if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
					t.Fatalf("git init: %s %v", out, err)
				}
				conn, frames := workerSocket(t)
				cache := &cache{}
				ctx := context.Background()
				j = confirmPreLaunch(t, ctx, c, cache, conn, frames, j, repo)
				if _, err := os.Stat(filepath.Join(repo, "calls.txt")); !os.IsNotExist(err) {
					t.Fatal("CLI ran before directory confirmation")
				}
				if mode == "missing-marker" || mode == "lost-while-reselecting" {
					if err := os.Remove(sessionRefPath(c, j.ID)); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "lost-while-reselecting" {
					j.ResumeHistory[0].CustomInput = filepath.Join(repo, "still-missing")
				}
				if mode == "foreign-ref" {
					j.SessionRef = ref
				}
				card := runJob(ctx, c, cache, conn, j)
				requireFrame(t, frames, protocol.WorkerRunning, j.ID)
				if mode == "missing-marker" || mode == "foreign-ref" || mode == "lost-while-reselecting" {
					if card != nil {
						t.Fatalf("missing/conflicting marker produced a new card: %+v", card)
					}
					if m := requireFrame(t, frames, protocol.WorkerResult, j.ID); m.Status != "failed" || m.Log != unrecoverableSession {
						t.Fatal(m)
					}
					if _, err := os.Stat(filepath.Join(repo, "calls.txt")); !os.IsNotExist(err) {
						t.Fatal("missing/conflicting marker launched CLI")
					}
					return
				}
				if card == nil || card.SessionRef != ref {
					t.Fatalf("first engine launch did not suspend with a real reference: %+v", card)
				}
				if body, err := os.ReadFile(filepath.Join(repo, "report.txt")); err != nil || string(body) != "first launch" {
					t.Fatalf("first launch output: %q %v", body, err)
				}
				if saved, err := readWorkerSession(c, j.ID, kind); err != nil || saved.PreLaunch || saved.Ref != ref {
					t.Fatalf("real session did not replace pre-launch marker: %+v %v", saved, err)
				}
				fixtureExternalHistory(t, kind, ref, "intact")
				j.ResumeHistory = append(j.ResumeHistory, protocol.WorkerDecisionPayload{QuestionID: "first-turn", OptionID: "retry"})
				j.SessionRef = ref
				if mode == "deleted-record" {
					if err := os.Remove(sessionRefPath(c, j.ID)); err != nil {
						t.Fatal(err)
					}
					// Even without a server-supplied ref, the intact external
					// transcript cannot authorize a fresh engine launch.
					j.SessionRef = ""
				}
				if card = runJob(ctx, c, cache, conn, j); card != nil {
					t.Fatal(card)
				}
				requireFrame(t, frames, protocol.WorkerRunning, j.ID)
				m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
				calls, err := os.ReadFile(filepath.Join(repo, "calls.txt"))
				if err != nil {
					t.Fatal(err)
				}
				if mode == "deleted-record" {
					if m.Status != "failed" || m.Log != unrecoverableSession || string(calls) != "launched" {
						t.Fatalf("lost record ran CLI: %+v calls=%q", m, calls)
					}
				} else if m.Status != "succeeded" || m.Log != "resumed" || string(calls) != "launchedlaunched" {
					t.Fatalf("valid session failed to resume: %+v calls=%q", m, calls)
				}
			})
		}
	}
}

func TestPreLaunchMarkerNeverOverwritesRealSession(t *testing.T) {
	c, j, _ := localFixture(t, "codex", "exit 0")
	if err := saveSessionRef(c, j.ID, j.Engine, "real-session"); err != nil {
		t.Fatal(err)
	}
	if err := savePreLaunchSession(c, j.ID, j.Engine); err != nil {
		t.Fatal(err)
	}
	if s, err := readWorkerSession(c, j.ID, j.Engine); err != nil || s.PreLaunch || s.Ref != "real-session" {
		t.Fatalf("real session overwritten: %+v %v", s, err)
	}
}

func TestPreLaunchMarkerConsumedWithoutSessionRef(t *testing.T) {
	c, j, _ := localFixture(t, "codex", "printf launched >> calls.txt\nprintf 'Permission denied\\n' >&2\nexit 7")
	repo := j.Path
	conn, frames := workerSocket(t)
	ctx := context.Background()
	cache := &cache{}
	j = confirmPreLaunch(t, ctx, c, cache, conn, frames, j, repo)
	card := runJob(ctx, c, cache, conn, j)
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if card == nil || card.Kind != "permission" || card.SessionRef != "" {
		t.Fatalf("expected permission error from already-started CLI: %+v", card)
	}
	if _, err := os.Stat(sessionRefPath(c, j.ID)); !os.IsNotExist(err) {
		t.Fatalf("pre-launch marker survived execution: %v", err)
	}
	j.ResumeHistory = append(j.ResumeHistory, protocol.WorkerDecisionPayload{QuestionID: "permission", OptionID: "retry"})
	if card = runJob(ctx, c, cache, conn, j); card != nil {
		t.Fatal(card)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if m := requireFrame(t, frames, protocol.WorkerResult, j.ID); m.Status != "failed" || m.Log != unrecoverableSession {
		t.Fatal(m)
	}
	if body, err := os.ReadFile(filepath.Join(repo, "calls.txt")); err != nil || string(body) != "launched" {
		t.Fatalf("lost session launched a second process: %q %v", body, err)
	}
}

func TestPreLaunchBundledPi(t *testing.T) {
	pi := bundledPi(t)
	for _, kind := range []string{"builtin_pi", "pi"} {
		for _, mode := range []string{"intact", "deleted-record"} {
			t.Run(kind+"/"+mode, func(t *testing.T) {
				c, j := piWorkerConfig(t, pi, "")
				j.Engine = kind
				c.Engines[kind] = engine{Executable: pi}
				t.Setenv("HOME", t.TempDir())
				repo, err := filepath.EvalSymlinks(t.TempDir())
				if err != nil {
					t.Fatal(err)
				}
				if out, err := exec.Command("git", "-C", repo, "init", "-q").CombinedOutput(); err != nil {
					t.Fatalf("git init: %s %v", out, err)
				}
				var calls atomic.Int32
				const question = `{"type":"worker_question","kind":"decision","title":"Continue?","summary":"First launch with artifact","options":[{"id":"retry","label":"Continue"}]}`
				srv := piModelFixture(t, func(req piRequest) (map[string]any, string) {
					switch calls.Add(1) {
					case 1:
						for _, msg := range req.Messages {
							if msg.Role == "assistant" {
								t.Error("first launch unexpectedly contained assistant history")
							}
						}
						return piTool("write", "artifact", map[string]string{"path": "report.txt", "content": "first launch artifact"})
					case 2:
						return piText(question)
					default:
						return piText("Resumed after first launch")
					}
				}, "", "")
				defer srv.Close()
				c.Server = srv.URL
				ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
				defer cancel()
				if kind == "pi" {
					// The local adapter uses the user's own Pi profile, not
					// the managed runtime's injected environment.
					profile, err := prepareBuiltinPi(ctx, c, srv.Client(), fixtureGatewayToken, "")
					if err != nil {
						t.Fatal(err)
					}
					models := filepath.Join(profile, "models.json")
					body, err := os.ReadFile(models)
					if err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(models, []byte(strings.ReplaceAll(string(body), "$"+managedPiToken, "$OPENAI_API_KEY")), 0600); err != nil {
						t.Fatal(err)
					}
					t.Setenv("PI_CODING_AGENT_DIR", profile)
					t.Setenv("OPENAI_API_KEY", "fixture-key")
				}
				cache := &cache{root: filepath.Join(c.StateDir, "skill-cache"), origin: srv.URL, token: fixtureGatewayToken, client: srv.Client()}
				conn, frames := workerSocket(t)
				j = confirmPreLaunch(t, ctx, c, cache, conn, frames, j, repo)
				if calls.Load() != 0 {
					t.Fatal("model called before directory confirmation")
				}
				card := runJob(ctx, c, cache, conn, j)
				requireFrame(t, frames, protocol.WorkerRunning, j.ID)
				if card == nil || card.SessionRef != j.ID {
					t.Fatalf("first launch failed to produce a real session: %+v", card)
				}
				if body, err := os.ReadFile(filepath.Join(repo, "report.txt")); err != nil || string(body) != "first launch artifact" {
					t.Fatalf("first launch output: %q %v", body, err)
				}
				saved, err := readWorkerSession(c, j.ID, kind)
				if err != nil || saved.PreLaunch || saved.Ref != j.ID || saved.SessionFile == "" {
					t.Fatalf("real session did not replace pre-launch marker: %+v %v", saved, err)
				}
				if calls.Load() != 2 {
					t.Fatalf("unexpected first launch model calls: %d", calls.Load())
				}
				j.ResumeHistory = append(j.ResumeHistory, protocol.WorkerDecisionPayload{QuestionID: "first-turn", OptionID: "retry"})
				j.SessionRef = card.SessionRef
				if mode == "deleted-record" {
					if err := os.Remove(sessionRefPath(c, j.ID)); err != nil {
						t.Fatal(err)
					}
					// The Pi transcript is still present, but the runner-owned
					// record is missing. Never guess a fresh or legacy session.
					j.SessionRef = ""
				}
				if card = runJob(ctx, c, cache, conn, j); card != nil {
					t.Fatal(card)
				}
				requireFrame(t, frames, protocol.WorkerRunning, j.ID)
				m := requireFrame(t, frames, protocol.WorkerResult, j.ID)
				if mode == "deleted-record" {
					if m.Status != "failed" || m.Log != unrecoverableSession || calls.Load() != 2 {
						t.Fatalf("lost record invoked model: %+v calls=%d", m, calls.Load())
					}
				} else if m.Status != "succeeded" || m.Log != "Resumed after first launch" || calls.Load() != 3 {
					t.Fatalf("valid session failed to resume: %+v calls=%d", m, calls.Load())
				}
			})
		}
	}
}
