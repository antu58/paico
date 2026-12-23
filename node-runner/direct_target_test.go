package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestCodexDecisionConfirmedGitTargetRunsIsolated(t *testing.T) {
	c, j, agent := localFixture(t, "codex", "exit 0")
	repo := j.Path
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %s %v", args, out, err)
		}
		return string(out)
	}
	git("init", "-q")
	git("-c", "user.name=Fixture", "-c", "user.email=fixture@example.com", "commit", "--allow-empty", "-qm", "base")
	base := git("rev-parse", "HEAD")
	question, _ := json.Marshal(protocol.WorkerQuestionPayload{Kind: "decision", Title: "Choose", Summary: "Pick directory", AllowCustomInput: true, Options: []protocol.WorkerOption{{ID: chooseTaskDirectory, Label: "Choose"}}})
	var q map[string]any
	if err := json.Unmarshal(question, &q); err != nil {
		t.Fatal(err)
	}
	q["type"] = protocol.WorkerQuestion
	question, _ = json.Marshal(q)
	event, _ := json.Marshal(map[string]any{"type": "item.completed", "item": map[string]string{"type": "agent_message", "text": string(question)}})
	script := fmt.Sprintf(`#!/bin/sh
case "$*" in
*'exec --sandbox workspace-write resume'*)
  [ "$PWD" = %q ] || exit 8
  case "$*" in *'sandbox_workspace_write.writable_roots=[]'*) ;; *) exit 9;; esac
  printf 'direct report' > report.txt
  printf '%%s\n' '{"type":"thread.started","thread_id":"fixture-session"}' '{"type":"item.completed","item":{"type":"agent_message","text":"completed"}}'
  ;;
*)
  [ "$PWD" = %q ] || exit 10
  printf '%%s\n' '{"type":"thread.started","thread_id":"fixture-session"}' '%s'
  ;;
esac
`, filepath.Join(workspaceRoot(c, j.ID), "merged"), emptyWorkspace(c, j.ID), event)
	if err := os.WriteFile(agent, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	j.Path = ""
	conn, frames := workerSocket(t)
	card := runJob(context.Background(), c, &cache{}, conn, j)
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if card == nil || card.SessionRef != "fixture-session" {
		t.Fatalf("first round: %+v", card)
	}
	j.ResumeHistory = []protocol.WorkerDecisionPayload{{QuestionID: "fixture", OptionID: chooseTaskDirectory, CustomInput: repo}}
	j.SessionRef = card.SessionRef
	if card = runJob(context.Background(), c, &cache{}, conn, j); card != nil {
		t.Fatalf("unexpected suspension: %+v", card)
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	if m := requireFrame(t, frames, protocol.WorkerResult, j.ID); m.Status != "succeeded" {
		t.Fatal(m)
	}
	body, err := os.ReadFile(filepath.Join(repo, "report.txt"))
	if err != nil || string(body) != "direct report" || git("rev-parse", "HEAD") != base {
		t.Fatalf("confirmed Git target did not preserve original output/history: %q %v", body, err)
	}
	for _, name := range []string{"worktrees", "deliverables"} {
		if _, err := os.Stat(filepath.Join(c.StateDir, name)); !os.IsNotExist(err) {
			t.Fatalf("unexpected runner-created %s: %v", name, err)
		}
	}
}
