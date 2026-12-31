package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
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
				next := `{"type":"thread.started","thread_id":"` + ref + `"}` + "\n" + `{"type":"item.completed","item":{"type":"agent_message","text":"resumed"}}`
				first += "\n" + `{"type":"turn.completed"}`
				next += "\n" + `{"type":"turn.completed"}`
				if kind == "claude" {
					first = `{"type":"system","subtype":"init","session_id":"` + ref + `"}` + "\n" + `{"type":"result","result":"` + escaped + `","session_id":"` + ref + `"}`
					next = `{"type":"result","result":"resumed","session_id":"` + ref + `"}`
				}
				script := fmt.Sprintf(`printf launched >> calls.txt
case "$*" in
*'exec --sandbox danger-full-access resume '*|*'--resume '*)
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
				if mode == "deleted-record" {
					if m.Status != "failed" || m.Log != unrecoverableSession || err != nil || string(calls) != "launched" {
						t.Fatalf("lost record ran CLI: %+v calls=%q", m, calls)
					}
				} else if err != nil || m.Status != "succeeded" || m.Log != "resumed" || string(calls) != "launchedlaunched" {
					t.Fatalf("valid session failed to resume: %+v calls=%q", m, calls)
				}
			})
		}
	}
}

func TestPreLaunchMarkerNeverOverwritesRealSession(t *testing.T) {
	c, j, _ := localFixture(t, "codex", "exit 0")
	if err := saveWorkerSession(c, j.ID, j.Engine, "real-session", nil, "", 0); err != nil {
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
	t.Setenv("HOME", "/Users/test")
	c, j, _ := localFixture(t, "codex", "printf launched >> calls.txt\nprintf '/Users/test/Documents: Permission denied\\n' >&2\nexit 7")
	repo := j.Path
	conn, frames := workerSocket(t)
	ctx := context.Background()
	cache := &cache{}
	j = confirmPreLaunch(t, ctx, c, cache, conn, frames, j, repo)
	card := runJob(ctx, c, cache, conn, j)
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if card != nil {
		t.Fatal("exited process left an approval card")
	}
	result := requireFrame(t, frames, protocol.WorkerResult, j.ID)
	if result.Status != "failed" || result.Failure == nil ||
		result.Failure.Code != "access_denied" && result.Failure.Code != "workspace_permission_denied" {
		t.Fatal("expected a terminal permission failure from the already-started CLI")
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
