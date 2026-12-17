package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

const privateTaskMark = "PRIVATE_OCCURRENCE_MARK"

func seedPrivateTasks(t *testing.T, a *app, p actor, bot string) func(map[string]any) {
	ctx := context.Background()
	s := a.createChatSession(ctx, a.db, p, bot, privateTaskMark)
	rule := a.createSchedule(ctx, p, bot, input{"schedule_kind": mustJSON("once"), "run_at": mustJSON(time.Now().Add(time.Hour)), "content": mustJSON(privateTaskMark)})
	project, key := id(), id()
	exec(ctx, a.db, "INSERT INTO projects(user_id,id,name,context_note) VALUES($1,$2,'internal',$3)", p.UserID, project, privateTaskMark)
	var code string
	must(a.db.QueryRow("INSERT INTO items(user_id,id,bot_id,session_id,title,description,status) VALUES($1,$2,$3,$4,'private',$5,'doing') RETURNING code", p.UserID, key, bot, s, rule.Content).Scan(&code))
	exec(ctx, a.db, "INSERT INTO items(user_id,id,bot_id,session_id,title,description,status,project_id) VALUES($1,$2,$3,$4,$5,$5,'doing',$6)", p.UserID, id(), bot, s, privateTaskMark, project)
	tx(ctx, a.db, func(t *sql.Tx) {
		insertDecision(ctx, t, p.UserID, s, "", key, id(), "", map[string]any{"kind": "worker-decision", "description": privateTaskMark}, nil, nil)
	})
	if !strings.Contains(string(a.taskRow(ctx, a.db, p.UserID, key)), "worker-decision") {
		t.Fatal("missing fixture decision")
	}
	exec(ctx, a.db, "INSERT INTO recommended_skills(id,slug,name,content,content_hash) VALUES($1,'public-projection','Public projection','fixture',$2)", id(), digest("fixture"))
	return func(payload map[string]any) {
		req := httptest.NewRequest("POST", "/internal/tools/use_action", strings.NewReader(`{"action":"skills.list_recommended","input":{"query":"public-projection"}}`))
		req.Header.Set("Authorization", "Bearer "+payload["token"].(string))
		rec := httptest.NewRecorder()
		a.handler().ServeHTTP(rec, req)
		if rec.Code != 403 {
			t.Error("retired skill action available", rec.Code)
		}
		values := string(mustJSON(payload))
		if strings.Contains(values, privateTaskMark) || strings.Contains(values, s) || strings.Contains(values, key) {
			t.Error("private context on external turn")
		}
		grants := string(mustJSON(payload["allowed_tools"]))
		for _, tool := range []string{"list_workers", "lookup_projects", "list_project_tasks", "list_schedules", "lookup_bots"} {
			if strings.Contains(grants, tool) {
				t.Error("external grant", tool)
			}
		}
		for _, body := range []string{
			`{"action":"memory","input":{"op":"find"}}`, `{"action":"memory","input":{"op":"add","text":"no"}}`, `{"action":"tasks.list","input":{}}`, `{"action":"tasks.list","input":{"status":"all"}}`, `{"action":"tasks.list","input":{"task_code":"` + code + `"}}`,
			`{"action":"tasks.list","input":{"task_id":"` + key + `"}}`, `{"action":"projects.list","input":{}}`, `{"action":"projects.linked","input":{}}`,
			`{"action":"schedules.list","input":{}}`, `{"action":"activities.list","input":{}}`,
		} {
			r := httptest.NewRequest("POST", "/internal/tools/use_action", strings.NewReader(body))
			r.Header.Set("Authorization", "Bearer "+payload["token"].(string))
			w := httptest.NewRecorder()
			a.handler().ServeHTTP(w, r)
			if w.Code != 403 || strings.Contains(w.Body.String(), privateTaskMark) {
				t.Errorf("external %s: %d", body, w.Code)
			}
		}
	}
}

func TestSharedProjectMinimalProjection(t *testing.T) {
	f := newCollaborationFixture(t)
	user, bot := f.p.UserID, f.bots[0]
	seedPrivateTasks(t, f.a, f.p, bot)
	exec(f.ctx, f.a.db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", user, f.project, bot)
	exec(f.ctx, f.a.db, "UPDATE projects SET context_note=$2 WHERE id=$1", f.project, privateTaskMark)
	exec(f.ctx, f.a.db, "INSERT INTO items(user_id,id,bot_id,session_id,title,description,summary,status,project_id) VALUES($1,$2,$3,$4,$5,$5,$5,'done',$6)", user, id(), bot, f.origin, privateTaskMark, f.project)
	c := f.a.calls[f.sender]
	c.Permission = "read_only"
	c.Actor.Subject = id()
	c.External = true
	c.Project = f.project
	c.SourceMessageID = id()
	f.a.calls[f.sender] = c
	f.tool(f.sender, "use_action", map[string]any{"action": "cards.send", "input": map[string]string{"to": "owner", "description": "核对公开状态"}}, 202)
	f.fact("SELECT FROM admissions WHERE source_id=$1 AND channel='shared' AND status='pending'", c.SourceMessageID)
	result := f.tool(f.sender, "list_project_tasks", map[string]any{"status": "all"}, 200)
	if len(result["tasks"].([]any)) != 1 || len(result["tasks"].([]any)[0].(map[string]any)) != 3 || strings.Contains(string(mustJSON(result)), privateTaskMark) {
		t.Fatal(result)
	}
	if rows := f.tool(f.sender, "list_project_tasks", map[string]any{"task_code": "T-001"}, 200)["tasks"].([]any); len(rows) != 0 {
		t.Fatal(rows)
	}
	projects := f.a.lookupBoundProject(f.ctx, f.a.db, c.Actor, c.Project, "", "")
	if strings.Contains(string(projects), privateTaskMark) || strings.Contains(string(projects), "internal") {
		t.Fatal(string(projects))
	}
}

func TestDirectedCollaborationMustStartParent(t *testing.T) {
	f := newCollaborationFixture(t)
	for _, status := range []string{"planned", "todo", "needs-you", "blocked"} {
		session := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "Target")
		key := id()
		exec(f.ctx, f.a.db, "INSERT INTO items(user_id,id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,'target',$5)", f.p.UserID, key, f.bots[1], session, status)
		data := map[string]any{"action": "cards.send", "input": map[string]string{"to": "pai:B", "title": "Verify", "description": "Check", "target_task_id": key}}
		f.tool(f.sender, "use_action", data, 409)
		f.fact("SELECT 1 WHERE NOT EXISTS(SELECT FROM task_cards WHERE task_id=$1)", key)
		exec(f.ctx, f.a.db, "UPDATE items SET status='doing' WHERE user_id=$1 AND id=$2", f.p.UserID, key)
		f.tool(f.sender, "use_action", data, 202)
		f.fact("SELECT FROM task_cards WHERE task_id=$1", key)
	}
}

func TestOnceScheduleFailureBoundaries(t *testing.T) {
	for _, mode := range []string{"safe", "effect", "restart", "busy", "cancel"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			ctx, a, p := f.ctx, f.a, f.p
			d := a.scheduler()
			now := time.Now()
			d.now = func() time.Time { return now }
			s := a.createSchedule(ctx, p, f.bots[0], input{"schedule_kind": mustJSON("once"), "run_at": mustJSON(now.Add(time.Hour)), "content": mustJSON("check")})
			now = now.Add(2 * time.Hour)
			candidate := scheduleCandidate{UserID: p.UserID, ID: s.ID}
			first := d.claim(ctx, candidate, true)
			if first == nil || d.claim(ctx, candidate, true) != nil {
				t.Fatal("occurrence not unique")
			}
			if mode == "busy" {
				exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", s.SessionID, id())
				if a.collaborationDispatcher().claim(ctx) != nil {
					t.Fatal("overlap")
				}
				exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", s.SessionID)
			}
			j, _ := f.claim()
			if j.Task != s.TaskID || j.ID != first.card {
				t.Fatal("wrong task or occurrence")
			}
			switch mode {
			case "effect", "restart":
				if mode == "effect" {
					exec(ctx, a.db, "UPDATE task_cards SET effect_attempted=true WHERE id=$1", j.ID)
				}
				a.recoverChatTurns(ctx)
				a.recoverCollaborationTurns(ctx)
			case "cancel":
				a.cancelCollaboration(ctx, p, nil, j.ID)
			default:
				a.collaborationDispatcher().saveOutcome(j, chatModelReply{}, modelTimeout)
			}
			if mode == "cancel" || mode == "effect" {
				f.fact("SELECT FROM task_cards WHERE id=$1 AND status IN ('failed','canceled')", j.ID)
				f.fact("SELECT FROM scheduled_tasks WHERE id=$1 AND NOT enabled AND running_at IS NULL", s.ID)
			} else {
				exec(ctx, a.db, "UPDATE task_cards SET available_at=now() WHERE id=$1", j.ID)
				retry, _ := f.claim()
				if retry.ID != j.ID || retry.Turn == j.Turn {
					t.Fatal("retry changed occurrence or reused capability")
				}
			}
			f.fact("SELECT FROM items WHERE user_id=$1 HAVING count(*)=1", p.UserID)
		})
	}
}

func TestTaskModelDecisionProjection(t *testing.T) {
	f := newCollaborationFixture(t)
	seedPrivateTasks(t, f.a, f.p, f.bots[0])
	raw := f.a.projectTasks(f.ctx, f.a.db, f.p.UserID, "", "", "", "all")
	value := modelEvent(json.RawMessage(raw))
	if !strings.Contains(value, `"decision_kind":"device-decision"`) || !strings.Contains(value, `"message_id"`) || !strings.Contains(value, `"action_title"`) {
		t.Fatal(value)
	}
}
