package main

import (
	"context"
	"encoding/json"
	"github.com/antu58/paico/packages/protocol"
	"net/http/httptest"
	osExec "os/exec"
	"strings"
	"testing"
	"time"
)

// Use the real loopback bridge and a disposable PG-backed Core, not a mock
// accepting any action. The child receives only the test lease on stdin.
func TestActionBridgeReplay(t *testing.T) {
	t.Setenv("PAICO_SECRET_STORE", "local")
	t.Setenv("PAICO_SECRET_MASTER_KEY", digest(id()))
	f := newCollaborationFixture(t)
	frame, next := f.startOwnerTurn("Bridge")
	n := f.a.hosts(f.ctx, f.a.db, f.p)["fixture-host"].conn
	n.host.mu.Lock()
	c := n.host.turns[frame.TurnID].call
	n.host.mu.Unlock()
	f.a.callsMu.Lock()
	f.a.calls[f.sender] = c
	f.a.callsMu.Unlock()
	exec(f.ctx, f.a.db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", f.p.UserID, f.project, f.bots[0])
	server := httptest.NewServer(f.a.toolTestHandler())
	defer server.Close()
	node, err := osExec.LookPath("node")
	if err != nil {
		t.Skip("Node required for cross-runtime replay")
	}
	cmd := osExec.Command(node, "testdata/action-replay.mjs")
	cmd.Env = []string{}
	cmd.Stdin = strings.NewReader(string(mustJSON(map[string]string{"callback": server.URL, "token": f.sender, "project": f.code})))
	f.a.avatars = newAvatarStore()
	f.a.avatars.catalog = testAvatarCatalog(t)
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	must(cmd.Start())
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	defer cmd.Process.Kill()
	const pending = "FROM decisions WHERE session_id=$1 AND status='pending' AND payload_json#>>'{card,action_key}'='pais.create'"
	queueEventually(t, func() bool {
		select {
		case err := <-done:
			t.Fatalf("premature exit: %v %s", err, out.String())
		default:
		}
		return exists(f.ctx, f.a.db, "SELECT "+pending, f.origin)
	})
	var approval, task, activity string
	must(f.a.db.QueryRow("SELECT target_id,task_id,id "+pending, f.origin).Scan(&approval, &task, &activity))
	f.answerReview(approval, task, activity, "allow")
	if err := <-done; err != nil {
		t.Fatalf("bridge: %v %s", err, out.String())
	}
	f.fact("SELECT FROM bots WHERE user_id=$1 AND name='Bridge Pai' AND summary='Design & UI'", f.p.UserID)
	f.fact(`SELECT FROM task_cards WHERE user_id=$1 AND to_kind='pai'`, f.p.UserID)
	reply := "done"
	must(frame.send(hostEnvelope(protocol.TurnFinish, frame.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &reply})))
	next(protocol.TurnCommitted)
}

func (f *collaborationFixture) answerReview(approval, task, activity, choice string) {
	r := httptest.NewRequest("POST", "/", strings.NewReader(string(mustJSON(map[string]string{"task_id": task, "activity_id": activity, "decision": choice}))))
	r.SetPathValue("id", f.origin)
	r.SetPathValue("approval", approval)
	f.a.answerApproval(httptest.NewRecorder(), r.WithContext(context.WithValue(f.ctx, contextKey{}, f.p)))
}

func TestCodexApprovalBoundOnce(t *testing.T) {
	f := newCollaborationFixture(t)
	exec(f.ctx, f.a.db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", f.p.UserID, f.project, f.bots[0])
	token := f.sender
	c := f.a.calls[token]
	c.ChatEngine = "codex"
	f.a.calls[token] = c
	const action = "projects.update"
	envelope := func(alias string) string {
		return string(mustJSON(map[string]any{"action": action, "input": map[string]string{"code": f.code, "context_note": alias}}))
	}
	item := digest("item")
	req := string(mustJSON(map[string]any{"operation": "tool", "target": "skiff", "action": action, "args_digest": digest(envelope("A & B")), "item_digest": item, "timeout_seconds": 5}))
	post := func(path, body, approval, item string) *httptest.ResponseRecorder {
		r := httptest.NewRequest("POST", path, strings.NewReader(body))
		r.Header.Set("Authorization", "Bearer "+token)
		if approval != "" {
			r.Header.Set("X-Skiff-Approval", approval)
			r.Header.Set("X-Skiff-Item", item)
		}
		w := httptest.NewRecorder()
		f.a.toolTestHandler().ServeHTTP(w, r)
		return w
	}
	const route = "/internal/v1/approvals"
	done := make(chan *httptest.ResponseRecorder, 1)
	go func() { done <- post(route, req, "", "") }()
	reauditWait(t, f.a, "SELECT FROM session_messages WHERE session_id=$1 AND queue_input->>'approval_item'=$2", f.origin, item)
	var activity, task, approval string
	must(f.a.db.QueryRow(`SELECT id,(payload_json->'card')->>'task_id',(payload_json->'card')->>'approval_id' FROM session_messages JOIN decisions USING(session_id,id) WHERE session_id=$1 AND queue_input->>'approval_item'=$2 AND (payload_json->'card')::text NOT LIKE '%A & B%'`, f.origin, item).Scan(&activity, &task, &approval))
	if out := post(route, req, "", ""); out.Code != 409 {
		t.Fatal("repeated item", out.Code)
	}
	f.answerReview(approval, task, activity, "allow")
	select {
	case out := <-done:
		var reply map[string]string
		must(json.Unmarshal(out.Body.Bytes(), &reply))
		if reply["status"] != "allowed" {
			t.Fatal(reply)
		}
	case <-time.After(6 * time.Second):
		t.Fatal("no approval")
	}
	call := func(name, approval, item string, want int) {
		t.Helper()
		if out := post("/internal/tools/use_action", envelope(name), approval, item); out.Code != want {
			t.Fatal(out.Code, out.Body)
		}
	}
	call("A & B", "", "", 403)
	call("different", approval, item, 403)
	call("A & B", approval, digest("other"), 403)
	call("A & B", approval, item, 200)
	call("A & B", approval, item, 403)
	f.nextWorkspaceTurn()
	token = f.sender
	call("A & B", approval, item, 403)
}
