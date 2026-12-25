package main

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func milestoneInput(card string, v int, hash string) map[string]any {
	return map[string]any{"action": "cards.milestone", "input": map[string]any{"card_id": card, "milestone_key": "contract.ready", "version": v, "digest": hash, "summary": "API frozen"}}
}

func TestAudit866MilestoneOverlap(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	upstream, _ := f.claim()
	_, token, exit := f.a.startTestCard(t, upstream)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
	hash := digest("contract")
	f.tool(token, "use_action", milestoneInput(upstream.ID, 1, hash), 200)
	frozen := time.Now()
	release, exited := make(chan struct{}), make(chan time.Time, 1)
	go func() {
		select {
		case <-release:
		case <-t.Context().Done():
			return
		}
		exit("final")
		exited <- time.Now()
	}()
	wake, _ := f.claim()
	claimed := time.Now()
	if wake.Kind != "milestone" || wake.Session != f.origin || !strings.Contains(wake.Prompt, hash) {
		t.Fatal("wrong wake")
	}
	data, parent, finish := f.a.startTestCard(t, wake)
	if slices.Contains(data.AllowedTools, "create_schedule") || slices.Contains(data.AllowedTools, "reply_collaboration") || data.MemoryMode == "read_write" {
		t.Fatal("expanded grant")
	}
	f.tool(parent, "use_action", map[string]any{"action": "cards.send", "input": map[string]any{"to": "pai:" + f.bots[2], "task_id": id(), "description": "wrong task"}}, 403)
	f.tool(parent, "use_action", map[string]any{"action": "cards.send", "input": map[string]any{"to": "pai:" + f.bots[2], "description": hash}}, 202)
	finish("parallel")
	child, _ := f.claim()
	d, _, done := f.a.startTestCard(t, child)
	started := time.Now()
	if child.Bot != f.bots[2] || !strings.Contains(string(d.Input), hash) {
		t.Fatal("wrong downstream contract")
	}
	f.fact("SELECT FROM task_cards WHERE id=$1 AND status='running' AND turn_id=$2 AND NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=$1) AND NOT EXISTS(SELECT FROM decisions) AND (SELECT count(*) FROM task_cards)=2", upstream.ID, upstream.Turn)
	close(release)
	var end time.Time
	select {
	case end = <-exited:
	case <-time.After(5 * time.Second):
		t.Fatal("upstream did not exit")
	}
	t.Log("freeze, parent claim, downstream start, upstream exit", frozen, claimed, started, end)
	if !frozen.Before(claimed) || !claimed.Before(started) || !started.Before(end) {
		t.Fatal("no execution overlap")
	}
	done("reviewed")
	f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND description='final' HAVING count(*)=1", upstream.ID)
}

func TestAudit866MilestoneFence(t *testing.T) {
	for _, mode := range []string{"busy", "canceled", "epoch", "failed", "revoked"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			f.send(f.sender, f.bots[1], nil, 202)
			j, _ := f.claim()
			_, token, finish := f.a.startTestCard(t, j)
			send := func(v int, hash string, status int) {
				f.tool(token, "use_action", milestoneInput(j.ID, v, hash), status)
			}
			for range 10 {
				send(2, digest("v2"), 200)
			}
			send(2, digest("other"), 409)
			send(1, digest("v1"), 409)
			send(3, digest("v3"), 200)
			f.fact("SELECT FROM task_events WHERE activity_id=$1 AND event_type='milestone' HAVING count(*)=2", j.ID)
			if f.a.collaborationDispatcher().claim(f.ctx) != nil {
				t.Fatal("preempted foreground")
			}
			switch mode {
			case "epoch":
				exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", j.Task)
				exec(f.ctx, f.a.db, "UPDATE items SET status='doing',epoch=epoch+1 WHERE id=$1", j.Task)
			case "canceled":
				f.a.cancelCollaboration(f.ctx, f.p, nil, j.ID)
			case "failed":
				f.tool(token, "use_action", map[string]any{"action": "cards.finish", "input": map[string]any{"card_id": j.ID, "status": "failed", "summary": "revoked"}}, 200)
				finish("failed")
			}
			exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
			if mode == "busy" {
				for _, v := range []string{"v2", "v3"} {
					wake, _ := f.claim()
					if wake.Kind != "milestone" || !strings.Contains(wake.Prompt, digest(v)) {
						t.Fatal("wrong order")
					}
					_, _, end := f.a.startTestCard(t, wake)
					end("received")
				}
			} else if mode == "revoked" {
				wake, _ := f.claim()
				_, parent, end := f.a.startTestCard(t, wake)
				f.a.cancelCollaboration(f.ctx, f.p, nil, j.ID)
				f.tool(parent, "use_action", map[string]any{"action": "cards.send", "input": map[string]any{"to": "pai:" + f.bots[2], "description": "stale"}}, 403)
				end("ignored")
				f.fact("SELECT FROM task_cards HAVING count(*)=1")
			} else if mode == "failed" {
				r, _ := f.claim()
				if r.Kind != "receipt" || r.ResultStatus != "failed" || strings.Contains(r.Prompt, digest("v3")) {
					t.Fatal("stale success")
				}
			}
			if f.a.collaborationDispatcher().claim(f.ctx) != nil {
				t.Fatal("duplicate or stale wake")
			}
		})
	}
}

func TestAudit866WorkerMilestone(t *testing.T) {
	f := newCollaborationFixture(t)
	ws, n := connectProgressFixture(t, f, "desk", true)
	task := f.tool(f.sender, "create_task", map[string]any{"title": "contract", "status": "doing"}, 201)["id"].(string)
	w := f.workerOnTask(f.origin, f.bots[0], "desk", "running", task)
	other := f.workerOnTask(f.origin, f.bots[0], "worker", "running", task)
	send := func(gen, worker string, seq, v int) {
		p := map[string]any{"seq": seq, "milestone_key": "contract.ready", "version": v, "digest": digest("contract"), "summary": "frozen"}
		must(ws.WriteJSON(protocol.Message{Type: "worker_milestone", WorkerID: worker, ConnectionID: gen, Payload: mustJSON(p)}))
	}
	send(id(), w, 1, 1)
	send(n.generation, other, 1, 1)
	send(n.generation, w, 2, 2)
	send(n.generation, w, 2, 3)
	send(n.generation, w, 1, 4)
	must(ws.WriteJSON(protocol.Message{Type: "heartbeat", NodeVersion: currentTestNode}))
	var msg protocol.Message
	for msg.Type != "heartbeat" {
		must(ws.ReadJSON(&msg))
	}
	f.fact("SELECT FROM task_events WHERE event_type='milestone' HAVING count(*)=1")
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='running' WHERE id=$1", f.origin)
	wake, _ := f.claim()
	var payload struct{ Version int }
	must(json.Unmarshal([]byte(wake.Prompt), &payload))
	if wake.Session != f.origin || payload.Version != 2 || !strings.Contains(wake.Prompt, digest("contract")) {
		t.Fatal("wrong device milestone")
	}
	f.fact("SELECT FROM workers WHERE id=$1 AND status='running' AND NOT EXISTS(SELECT FROM task_cards WHERE reply_to_card_id=$1)", w)
}
