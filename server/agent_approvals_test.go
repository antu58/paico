package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// Simulate a client posting the identity read from the selected card.
func decisionInput(q querier, session, body string) string {
	var i input
	must(json.Unmarshal([]byte(body), &i))
	var task, activity string
	must(q.QueryRowContext(context.Background(), `SELECT (payload_json->'card')->>'task_id',id FROM decisions WHERE session_id=$1 AND (payload_json->'card') ? 'activity_id'
 AND ($2='' OR coalesce((payload_json->'card')#>>'{workspace_action,proposal_id}',(payload_json->'card')#>>'{worker_decision,question_id}',(payload_json->'card')#>>'{relation,proposal_id}')=$2)
 ORDER BY created_at DESC LIMIT 1`, session, firstConfigured(i.str("proposal_id"), i.str("question_id"))).Scan(&task, &activity))
	i["task_id"] = mustJSON(task)
	i["activity_id"] = mustJSON(activity)
	return string(mustJSON(i))
}

func TestApprovalExpiredBeforeCard(t *testing.T) {
	f := newCollaborationFixture(t)
	lock, err := f.a.db.BeginTx(f.ctx, nil)
	must(err)
	defer lock.Rollback()
	userLock(f.ctx, lock, f.p.UserID)
	r := httptest.NewRequest("POST", "/internal/v1/approvals", strings.NewReader(`{"operation":"command","target":"workspace","timeout_seconds":1}`))
	r.Header.Set("Authorization", "Bearer "+f.sender)
	out := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		defer close(done)
		f.a.toolTestHandler().ServeHTTP(out, r)
	}()
	// Observe the actual PostgreSQL waiter before crossing its deadline.
	deadline := time.Now().Add(3 * time.Second)
	for !exists(f.ctx, lock, `SELECT FROM pg_locks held JOIN pg_locks waiting USING (locktype,database,classid,objid,objsubid)
		WHERE held.pid=pg_backend_pid() AND held.locktype='advisory' AND NOT waiting.granted`) {
		if time.Now().After(deadline) {
			t.Fatal("no approval lock waiter")
		}
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(time.Second)
	must(lock.Commit())
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("callback still waiting")
	}
	var result struct{ Code string }
	must(json.Unmarshal(out.Body.Bytes(), &result))
	if out.Code != 409 || result.Code != "APPROVAL_EXPIRED" {
		t.Fatal(out.Code, out.Body)
	}
	f.fact(`SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE session_id=$1 AND (payload_json->'card')->>'kind'='agent-approval')
		AND NOT EXISTS(SELECT FROM items WHERE session_id=$1)`, f.origin)
	f.a.approvals.Range(func(_, _ any) bool { t.Error("approval waiter leaked"); return false })
}

func TestProjectlessTaskAndLiveApprovals(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	session, turn := a.createChatSession(ctx, a.db, p, bot, "Parallel"), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", session, turn)
	f := collaborationFixture{t: t, ctx: ctx, p: p, a: a}
	token := f.cap(p, bot, session, turn)
	if exists(ctx, a.db, "SELECT FROM items WHERE user_id=$1", p.UserID) {
		t.Fatal("chat created a task")
	}
	var previous string
	for _, result := range []string{"allowed", "denied", "expired", "disconnect"} {
		if previous != "" {
			turn = id()
			exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2 WHERE id=$1", session, turn)
			token = f.cap(p, bot, session, turn)
		}
		a.callsMu.Lock()
		call := a.calls[token]
		call.ChatEngine = "claude"
		a.calls[token] = call
		a.callsMu.Unlock()
		callback, cancel := context.WithCancel(ctx)
		body := `{"operation":"command","target":"workspace","timeout_seconds":1}`
		if result == "denied" {
			for _, action := range []string{"", "unknown", "dispatch_worker"} {
				bad := httptest.NewRequest("POST", "/internal/v1/approvals", strings.NewReader(string(mustJSON(map[string]string{"operation": "tool", "target": "skiff", "action": action}))))
				bad.Header.Set("Authorization", "Bearer "+token)
				out := httptest.NewRecorder()
				a.toolTestHandler().ServeHTTP(out, bad)
				if out.Code != 400 {
					t.Fatal(out.Code, out.Body)
				}
			}
			body = string(mustJSON(map[string]any{"operation": "tool", "target": "skiff", "action": "projects.create", "args_digest": digest("args"), "item_digest": digest("item"), "timeout_seconds": 1}))
		}
		r := httptest.NewRequest("POST", "/internal/v1/approvals", strings.NewReader(body)).WithContext(callback)
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		done := make(chan struct{})
		go func() { defer close(done); a.toolTestHandler().ServeHTTP(w, r) }()
		var activity, approval, task, code string
		for n := 0; n < 100; n++ {
			err := a.db.QueryRow(`SELECT m.id,(m.payload_json->'card')->>'approval_id',i.id,i.code FROM decisions m JOIN items i ON i.id=(m.payload_json->'card')->>'task_id' WHERE m.turn_id=$1 AND m.status='pending' AND i.project_id IS NULL`, turn).Scan(&activity, &approval, &task, &code)
			if err == nil {
				break
			}
			time.Sleep(5 * time.Millisecond)
		}
		if task == "" || task == previous {
			cancel()
			<-done
			t.Fatalf("missing or misrouted card: %d %s", w.Code, w.Body)
		}
		f.fact("SELECT FROM bot_sessions WHERE id=$1 AND needs_you", session)
		if result == "denied" {
			f.fact("SELECT FROM decisions WHERE id=$1 AND (payload_json->'card')->>'action_key'='projects.create' AND (payload_json->'card')->>'action_label'='创建项目'", activity)
		} else {
			f.fact("SELECT FROM decisions WHERE id=$1 AND (payload_json->'card')->>'target'='workspace' AND (payload_json->'card')->>'description'='Claude Code 请求执行命令 · 当前工作区'", activity)
		}
		f.fact("SELECT FROM event_outbox WHERE type='question.updated' AND payload->>'activity_id'=$1", activity)
		path := "/api/v1/sessions/" + session + "/approvals/" + approval
		answer := func(key, choice string, status int) {
			t.Helper()
			callPlatform(t, a, "POST", path, "answerApproval", string(mustJSON(map[string]string{"task_id": key, "activity_id": activity, "decision": choice})), false, status)
		}
		if previous != "" {
			answer(previous, "allow", 409)
		}
		switch result {
		case "allowed":
			answer(task, "allow", 200)
		case "denied":
			answer(task, "deny", 200)
		case "disconnect":
			cancel()
		}
		select {
		case <-done:
		case <-time.After(3 * time.Second):
			cancel()
			t.Fatal("runtime not resumed")
		}
		cancel()
		want := result
		if want == "disconnect" {
			want = "expired"
		}
		if w.Code != 200 || !strings.Contains(w.Body.String(), want) {
			t.Fatal(w.Code, w.Body)
		}
		answer(task, "deny", 409)
		f.fact("SELECT FROM bot_sessions WHERE id=$1 AND NOT needs_you", session)
		var row struct {
			Activities []struct {
				Status string
				Task   string `json:"task_id"`
			}
		}
		must(json.Unmarshal(a.taskRow(ctx, a.db, p.UserID, task), &row))
		if len(row.Activities) != 1 || row.Activities[0].Status != want || row.Activities[0].Task != task {
			t.Fatal(row)
		}
		if previous == "" {
			first, second := id(), id()
			exec(ctx, a.db, `INSERT INTO projects(user_id,id,name) VALUES($1,$2,'A'),($1,$3,'B')`, p.UserID, first, second)
			for _, project := range []any{first, second, nil} {
				linked := platformObject(t, callPlatform(t, a, "PATCH", "/api/v1/tasks/"+code, "updateTask", string(mustJSON(map[string]any{"project_id": project})), false, 200))
				if linked["code"] != code || linked["project_id"] != project || len(linked["activities"].([]any)) != 1 ||
					linked["activities"].([]any)[0].(map[string]any)["message_id"] != activity {
					t.Fatal(linked)
				}
			}
			if _, err := a.db.Exec("UPDATE items SET code='T-98765' WHERE id=$1", task); err == nil {
				t.Fatal("mutable code")
			}
		}
		previous = task
	}
}

func TestApprovalRechecksTurn(t *testing.T) {
	for _, loss := range []string{"foreground", "epoch", "card", "ingress"} {
		t.Run(loss, func(t *testing.T) {
			var f *collaborationFixture
			if loss == "ingress" {
				f, _ = admittedIM(t, fullTrust, "check")
			} else {
				f = newEllaFixture(t)
				if loss == "card" {
					f.send(f.sender, f.bots[1], nil, 202)
					j, token := f.claim()
					c := f.a.calls[token]
					c.Scheduled, c.Collaboration, c.SourceMessageID = true, true, j.ID
					tx(f.ctx, f.a.db, func(q *sql.Tx) { admitWorkspaceOrigin(f.ctx, q, &c) })
					f.a.calls[token] = c
					f.sender = token
				}
			}
			c := f.a.calls[f.sender]
			req := httptest.NewRequest("POST", "/internal/v1/approvals", strings.NewReader(`{"operation":"command","target":"workspace","timeout_seconds":10}`))
			req.Header.Set("Authorization", "Bearer "+f.sender)
			w, done := httptest.NewRecorder(), make(chan struct{})
			go func() { defer close(done); f.a.toolTestHandler().ServeHTTP(w, req) }()
			var activity, approval, task string
			for n := 0; n < 200; n++ {
				err := f.a.db.QueryRow(`SELECT id,target_id,task_id FROM decisions WHERE turn_id=$1 AND status='pending'`, c.Turn).Scan(&activity, &approval, &task)
				if err == nil {
					break
				}
				time.Sleep(5 * time.Millisecond)
			}
			if task == "" {
				t.Fatal("missing live decision")
			}
			switch loss {
			case "foreground":
				exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_expires_at=now()-interval '1 second' WHERE id=$1", c.Session)
			case "epoch":
				exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", task)
				exec(f.ctx, f.a.db, "UPDATE items SET status='doing',epoch=epoch+1 WHERE id=$1", task)
			case "card":
				exec(f.ctx, f.a.db, "UPDATE task_cards SET lease_until=now()-interval '1 second' WHERE id=$1", c.SourceMessageID)
			case "ingress":
				exec(f.ctx, f.a.db, "UPDATE connectors SET enabled=false WHERE user_id=$1", f.p.UserID)
			}
			f.fact("SELECT FROM decisions WHERE id=$1 AND status='pending' AND expires_at>clock_timestamp()", activity)
			body := string(mustJSON(map[string]string{"activity_id": activity, "task_id": task, "decision": "allow"}))
			answer := httptest.NewRequest("POST", "/", strings.NewReader(body)).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
			answer.SetPathValue("id", c.Session)
			answer.SetPathValue("approval", approval)
			out := httptest.NewRecorder()
			recoverHTTP(http.HandlerFunc(f.a.answerApproval)).ServeHTTP(out, answer)
			if out.Code != 409 || !strings.Contains(out.Body.String(), approvalExpiredCode) {
				t.Fatal("expected approval expiration", out.Code, out.Body)
			}
			select {
			case <-done:
			case <-time.After(2 * time.Second):
				t.Fatal("waiter not released")
			}
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"expired"`) {
				t.Fatal("expired approval resumed execution")
			}
			f.fact("SELECT FROM decisions WHERE id=$1 AND status='expired'", activity)
			if loss == "epoch" {
				f.fact("SELECT FROM items WHERE id=$1 AND status='doing'", task)
			}
		})
	}
}

func TestProjectlessHandoffIsTaskScoped(t *testing.T) {
	f := newCollaborationFixture(t)
	exec(f.ctx, f.a.db, "INSERT INTO items(user_id,id,project_id,title) VALUES($1,$2,$3,'unrelated-private-asset')", f.p.UserID, id(), f.project)
	task := f.tool(f.sender, "create_project_task", map[string]any{"title": "public-goal"}, 201)
	f.send(f.sender, f.bots[1], map[string]any{"project_code": "", "task_id": task["id"]}, 202)
	j, _ := f.claim()
	if !strings.Contains(j.Prompt, "public-goal") || strings.Contains(j.Prompt, "unrelated-private-asset") || strings.Contains(j.Prompt, "MEMORY.md") {
		t.Fatal(j.Prompt)
	}
}
