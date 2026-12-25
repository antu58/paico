package main

import (
	"encoding/json"
	"github.com/antu58/paico/packages/protocol"
	"strings"
	"testing"
)

func TestAudit866WorkerMilestone(t *testing.T) {
	msg := `{"type":"worker_milestone","milestone_key":"contract.ready","version":2,"digest":"` + strings.Repeat("a", 64) + `","summary":"frozen"}`
	quoted, _ := json.Marshal(msg)
	for _, text := range []string{strings.Replace(msg, "frozen", "", 1), strings.Replace(msg, "2", "0", 1), strings.Replace(msg, "contract.ready", "wrong key", 1), msg[:len(msg)-1] + ",\"seq\":1}", msg[:len(msg)-1] + ",\"worker_id\":\"other\"}"} {
		s := newWorkerSummary("codex", nil, "")
		s.milestone = func(protocol.WorkerMilestonePayload) { t.Fatal("invalid or caller-bound frame") }
		s.set(text)
	}
	c, j, _ := localFixture(t, "codex", `echo 'ignored `+msg+`'
 echo '`+msg+`' >&2
 echo '{"type":"item.completed","item":{"type":"agent_message","text":`+string(quoted)+`}}'
 echo '{"type":"item.completed","item":{"type":"agent_message","text":"continued"}}'
 echo '{"type":"turn.completed"}'`)
	conn, frames := workerSocket(t)
	conn.generation = "generation"
	conn.milestones = true
	if runJob(t.Context(), c, &cache{}, conn, j) != nil {
		t.Fatal("suspended")
	}
	requireFrame(t, frames, protocol.WorkerRunning, j.ID)
	m := requireFrame(t, frames, "worker_milestone", j.ID)
	var p struct {
		Seq, Version int
		Digest       string
	}
	if json.Unmarshal(m.Payload, &p) != nil || p.Seq != 1 || p.Version != 2 || p.Digest != strings.Repeat("a", 64) || m.ConnectionID != conn.generation {
		t.Fatal("invalid milestone")
	}
	if result := requireFrame(t, frames, protocol.WorkerResult, j.ID); result.Status != "succeeded" {
		t.Fatal("did not continue")
	}
}
