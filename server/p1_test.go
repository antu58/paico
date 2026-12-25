package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func (f *collaborationFixture) action(token, name string, args map[string]any, status int, op ...string) map[string]any {
	f.t.Helper()
	return f.tool(token, "use_action", map[string]any{"action": name, "input": args}, status, op...)
}
func (f *collaborationFixture) doing(token string) string {
	return f.tool(token, "create_task", map[string]any{"title": "test", "status": "doing"}, 201)["id"].(string)
}
func (f *collaborationFixture) idle() {
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
}

func TestP1Host(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("exclusive")
	auditHost(t, m, next, fmt.Sprintf(`const task_id=results[0]?.result?.id, device="desk",resource="ios-sim:iPad";
 return [call("tasks.create",{title:"test",status:"doing"}),call("resources.lease",{op:"acquire",task_id,device,resource,ttl_seconds:60}),
 call("tasks.wait_once",{task_id,event:"resource.released",device,resource,deadline:"%s"}),
 call("resources.lease",{op:"release",task_id,device,resource,lease_id:results[1]?.result?.lease_id})][results.length]`, time.Now().Add(time.Hour).Format(time.RFC3339)), "", "", "", "")
	j, _ := f.claim()
	if !strings.Contains(j.Prompt, "resource.released") || j.Session != f.origin {
		t.Fatal(j.Prompt)
	}
	_, _, finish := f.a.startTestCard(t, j)
	finish("received")
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM scheduled_tasks) AND NOT EXISTS(SELECT FROM task_cards)")
}

func TestP1Lease(t *testing.T) {
	f := newCollaborationFixture(t)
	other := testOwnerToolTurn(f.ctx, f.a, f.p, f.bots[1])
	peer := f.cap(f.p, other.Bot, other.Session, other.Turn)
	tokens := []string{f.sender, peer}
	tasks := []string{f.doing(f.sender), f.doing(peer)}
	lease := func(n int, device, op, lease string, ttl, status int) map[string]any {
		args := map[string]any{"device": device, "op": op, "resource": "ios-sim:iPad", "task_id": tasks[n]}
		if lease != "" {
			args["lease_id"] = lease
		}
		if ttl > 0 {
			args["ttl_seconds"] = ttl
		}
		return f.action(tokens[n], "resources.lease", args, status)
	}
	start := make(chan struct{})
	done := make(chan int, 2)
	var res [2]map[string]any
	for n := range tokens {
		go func() { defer func() { done <- n }(); <-start; res[n] = lease(n, "desk", "acquire", "", 30, 200) }()
	}
	close(start)
	<-done
	<-done
	win := 0
	if res[1]["status"] == "acquired" {
		win = 1
	}
	lose := 1 - win
	if res[win]["status"] != "acquired" || res[lose]["status"] != "busy" || res[lose]["task_id"] != tasks[win] || res[lose]["bot_id"] != f.bots[win] || res[lose]["session_id"] == nil || res[lose]["expires_at"] == nil {
		t.Fatal(res)
	}
	key := res[win]["lease_id"].(string)
	if lease(lose, "worker", "acquire", "", 10, 200)["status"] != "acquired" {
		t.Fatal("unrelated device blocked")
	}
	lease(lose, "desk", "renew", key, 60, 409)
	lease(lose, "desk", "release", key, 0, 409)
	renewed := lease(win, "desk", "renew", key, 90, 200)
	if renewed["expires_at"] == res[win]["expires_at"] {
		t.Fatal("not renewed")
	}
	lease(win, "desk", "release", key, 0, 200)
	next := lease(lose, "desk", "acquire", "", 1, 200)
	if next["status"] != "acquired" {
		t.Fatal(next)
	}
	lease(win, "desk", "release", key, 0, 409)
	time.Sleep(1100 * time.Millisecond)
	if lease(win, "desk", "inspect", "", 0, 200)["status"] != "free" {
		t.Fatal("lease did not expire")
	}
}

func TestP1LeaseWorker(t *testing.T) {
	f := newCollaborationFixture(t)
	ws, _ := connectProgressFixture(t, f, "desk", true)
	task := f.doing(f.sender)
	args := map[string]any{"device": "desk", "resource": "port:9000", "op": "acquire", "task_id": task, "ttl_seconds": 1}
	lease := f.action(f.sender, "resources.lease", args, 200)
	send := map[string]any{"to": "device:desk", "task_id": task, "lease_id": lease["lease_id"], "description": "check"}
	worker := f.action(f.sender, "cards.send", send, 202)["activity"].(string)
	f.action(f.sender, "cards.send", send, 409)
	time.Sleep(1100 * time.Millisecond)
	args["task_id"] = f.doing(f.sender)
	if f.action(f.sender, "resources.lease", args, 200)["status"] != "busy" {
		t.Fatal("reissued while executing")
	}
	f.fact("SELECT FROM workers HAVING count(*)=1")
	must(ws.Close())
	reauditWait(t, f.a, "SELECT 1 FROM workers WHERE id=$1 AND status='failed'", worker)
	ws, _ = connectProgressFixture(t, f, "desk", true)
	for _, ids := range [][]string{nil, {worker}, {}} {
		m := protocol.Message{Type: "heartbeat", NodeVersion: currentTestNode}
		if ids != nil {
			m.ActiveWorkerIDs = &ids
		}
		must(ws.WriteJSON(m))
		var ack protocol.Message
		for ack.Type != "heartbeat" {
			must(ws.ReadJSON(&ack))
		}
		want := "busy"
		if ids != nil && len(ids) == 0 {
			want = "acquired"
		}
		if got := f.action(f.sender, "resources.lease", args, 200); got["status"] != want {
			t.Fatal(ids, got)
		}
	}
}

func TestP1Choice(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	task := f.doing(f.sender)
	args := map[string]any{"to": "owner", "task_id": task, "description": "color?", "options": []string{"red", "blue"}, "recommended": 2}
	f.action(f.sender, "cards.send", args, 400)
	args["recommended"] = 1
	args["options"] = []string{"red", "red"}
	f.action(f.sender, "cards.send", args, 400)
	args["options"] = []string{"red", "blue"}
	f.action(f.sender, "cards.send", args, 200)
	var mid string
	must(f.a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1 AND status='pending'", task).Scan(&mid))
	msg := api.history()[mid]
	if msg["reply_kind"] != nil || !strings.Contains(string(mustJSON(msg["question_card"])), `"recommended":true`) {
		t.Fatal("not a selectable card", msg)
	}
	submit := func(option string, want int) {
		api.call(f.a.answerWorkerDecision, "POST", f.origin, string(mustJSON(map[string]any{"activity_id": mid, "worker_id": mid, "question_id": mid, "task_id": task, "option_id": option})), "", want)
	}
	submit("choice-9", 400)
	cursor := workspaceCursorAt(f.ctx, f.a.db, f.p.UserID).encode()
	submit("choice-0", 200)
	r := httptest.NewRequest("GET", "/workspace/delta?message_limit=30&since="+cursor, nil).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
	w := httptest.NewRecorder()
	f.a.workspaceDelta(w, r)
	if !strings.Contains(w.Body.String(), `"option_id":"choice-0"`) {
		t.Fatal("delta omitted selected option")
	}
	submit("choice-1", 409)
	if !strings.Contains(string(mustJSON(api.history()[mid]["question_card"])), `"option_id":"choice-0"`) {
		t.Fatal("selection missing from history")
	}
	f.idle()
	j, _ := f.claim()
	if j.Task != task || !strings.Contains(j.Prompt, `"option_id":"choice-0"`) || !strings.Contains(j.Prompt, `"option_label":"red"`) {
		t.Fatal(j.Prompt)
	}
	f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 HAVING count(*)=1", mid)
}

func TestP1ChoiceText(t *testing.T) {
	f := newCollaborationFixture(t)
	api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
	m, next := f.startOwnerTurn("ask")
	auditHost(t, m, next, `if (!results.length) return call("cards.send",{to:"owner",description:"color?",options:["red","blue"],recommended:0})`, "")
	var task, mid string
	must(f.a.db.QueryRow("SELECT task_id,id FROM decisions WHERE status='pending'").Scan(&task, &mid))
	api.call(f.a.answerWorkerDecision, "POST", f.origin, string(mustJSON(map[string]any{"activity_id": mid, "worker_id": mid, "question_id": mid, "task_id": task, "custom_input": "green"})), "", 200)
	j, _ := f.claim()
	if !strings.Contains(j.Prompt, `"answer":"green"`) || !strings.Contains(j.Prompt, `"option_id":""`) {
		t.Fatal(j.Prompt)
	}
}

func TestP1Wait(t *testing.T) {
	for _, mode := range []string{"event", "already", "timeout", "silent", "canceled", "reopen", "foreign"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			source, target := f.doing(f.sender), f.doing(f.sender)
			closeTarget := func() { exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", target) }
			if mode == "already" {
				closeTarget()
			}
			deadline := time.Now().Add(400 * time.Millisecond)
			args := map[string]any{"task_id": source, "event": "task.done", "target_task_id": target, "deadline": deadline}
			if mode == "foreign" {
				u := id()
				exec(f.ctx, f.a.db, "INSERT INTO users(id,subject) VALUES($1,$1)", u)
				args["target_task_id"] = id()
				exec(f.ctx, f.a.db, "INSERT INTO items(user_id,id,title,status) VALUES($1,$2,'private','doing')", u, args["target_task_id"])
				f.action(f.sender, "tasks.wait_once", args, 404)
				return
			}
			op := digest(id())
			reg := func() any { return f.action(f.sender, "tasks.wait_once", args, 200, op)["wait_id"] }
			key := reg()
			if key == nil || key != reg() {
				t.Fatal("non-idempotent registration")
			}
			if mode == "timeout" {
				time.Sleep(time.Until(deadline) + time.Millisecond)
			}
			if mode != "already" && mode != "silent" {
				closeTarget()
			}
			if mode == "canceled" || mode == "reopen" {
				exec(f.ctx, f.a.db, "UPDATE items SET status='canceled' WHERE id=$1", source)
				if mode == "reopen" {
					exec(f.ctx, f.a.db, "UPDATE items SET status='doing',epoch=epoch+1 WHERE id=$1", source)
				}
			}
			d := &collaborationDispatcher{app: f.a}
			if d.claim(f.ctx) != nil {
				t.Fatal("preempted foreground")
			}
			f.idle()
			if mode == "canceled" || mode == "reopen" {
				if d.claim(f.ctx) != nil {
					t.Fatal("stale wake")
				}
				return
			}
			if mode == "event" || mode == "silent" {
				time.Sleep(time.Until(deadline) + time.Millisecond)
			}
			ready := make(chan *collaborationJob, 2)
			for range 2 {
				go func() { ready <- d.claim(f.ctx) }()
			}
			j, other := <-ready, <-ready
			if j == nil {
				j = other
			} else if other != nil {
				t.Fatal("two simultaneous claims")
			}
			if j == nil || j.Session != f.origin || j.Task != source {
				t.Fatal("lost wake")
			}
			var result map[string]any
			must(json.Unmarshal([]byte(j.Prompt), &result))
			want := "event"
			if mode == "timeout" || mode == "silent" {
				want = "timeout"
			}
			if result["wait_id"] != key || result["status"] != want {
				t.Fatal(j.Prompt)
			}
			_, _, finish := f.a.startTestCard(t, j)
			finish("received")
			f.fact("SELECT FROM notification_intents WHERE visible_session_id=$1 AND logical_turn=$2 HAVING count(*)=1", j.Session, j.Turn)
			if f.a.collaborationDispatcher().claim(f.ctx) != nil {
				t.Fatal("duplicate")
			}
		})
	}
}

func TestP1WaitMilestoneLate(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	var card, task string
	must(f.a.db.QueryRow("SELECT id,task_id FROM task_cards WHERE status='pending'").Scan(&card, &task))
	deadline := time.Now().Add(300 * time.Millisecond)
	f.action(f.sender, "tasks.wait_once", map[string]any{"task_id": task, "event": "milestone", "card_id": card, "milestone_key": "contract.ready", "deadline": deadline}, 200)
	j, _ := f.claim()
	_, token, _ := f.a.startTestCard(t, j)
	f.idle()
	time.Sleep(time.Until(deadline) + time.Millisecond)
	wake, _ := f.claim()
	var got struct{ Status string }
	if json.Unmarshal([]byte(wake.Prompt), &got) != nil || got.Status != "timeout" {
		t.Fatal(wake.Prompt)
	}
	_, _, finish := f.a.startTestCard(t, wake)
	finish("timeout")
	f.tool(token, "use_action", milestoneInput(j.ID, 1, digest("v1")), 200)
	if f.a.collaborationDispatcher().claim(f.ctx) != nil {
		t.Fatal("late wake")
	}
}

func TestP1WaitMilestone(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	j, _ := f.claim()
	_, token, _ := f.a.startTestCard(t, j)
	f.action(f.sender, "tasks.wait_once", map[string]any{"task_id": j.Task, "event": "milestone", "card_id": j.ID, "milestone_key": "contract.ready", "deadline": time.Now().Add(time.Hour)}, 200)
	f.tool(token, "use_action", milestoneInput(j.ID, 1, digest("v1")), 200)
	f.idle()
	wake, _ := f.claim()
	if !strings.Contains(wake.Prompt, "wait_id") || !strings.Contains(wake.Prompt, digest("v1")) {
		t.Fatal(wake.Prompt)
	}
	_, _, finish := f.a.startTestCard(t, wake)
	finish("accepted")
	if f.a.collaborationDispatcher().claim(f.ctx) != nil {
		t.Fatal("duplicate milestone")
	}
}
