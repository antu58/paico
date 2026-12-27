package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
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

func TestNativeDispatchContract(t *testing.T) {
	f, _, mid := personalFixture(t)
	memoryDeviceDispatcher(t, f, mid)
	args := map[string]any{"to": "device:My laptop", "description": "discuss ~/example", "delivery_mode": "review_only"}
	f.action(f.sender, "cards.send", args, 400)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers)")
	delete(args, "delivery_mode")
	args["thinking"] = "max"
	if result := f.action(f.sender, "cards.send", args, 409); result["code"] != "model_unavailable" {
		t.Fatal(result)
	}
	f.action(f.sender, "cards.send", map[string]any{"to": "owner", "description": "?", "thinking": "max"}, 400)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers)")
	delete(args, "thinking")
	f.action(f.sender, "cards.send", args, 202)
	f.fact("SELECT FROM workers WHERE local_path=''")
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
			grant, _, finish := f.a.startTestCard(t, j)
			if slices.Contains(grant.AllowedTools, "cancel_worker") {
				t.Fatal("unbound wait gained stop authority")
			}
			finish("received")
			f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Second))
			f.fact("SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND content='received' HAVING count(*)=1", j.Session, j.Turn)
			f.fact("SELECT FROM notification_intents WHERE visible_session_id=$1 AND logical_turn=$2 HAVING count(*)=0", j.Session, j.Turn)
			if f.a.collaborationDispatcher().claim(f.ctx) != nil {
				t.Fatal("duplicate")
			}
		})
	}
}
