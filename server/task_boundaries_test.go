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

func TestDeviceReceiptTaskAttachment(t *testing.T) {
	for _, status := range []string{"doing", "done", "canceled"} {
		t.Run(status, func(t *testing.T) {
			f, _, mid := personalFixture(t)
			ctx, db := f.ctx, f.a.db
			exec(ctx, db, "UPDATE bots SET name='  开发Pai  ' WHERE id=$1", f.bots[1])
			exec(ctx, db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", f.p.UserID, f.project, f.bots[0])
			dispatch := memoryDeviceDispatcher(t, f, mid)
			worker := dispatch("核对数据")
			exec(ctx, db, "UPDATE workers SET status='succeeded',log_summary='核对完成' WHERE id=$1", worker)
			exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=NULL WHERE id=$1", f.origin)
			j, _ := f.claim()
			memoryContinuation(f, j.Bot, j.Session, j.Turn, j.ID, true)
			if c := f.a.calls[f.sender]; j.WorkerID != worker || c.SourceTaskID != j.Task || j.Task == "" || c.IngressID != "" {
				t.Fatal("missing owner receipt task")
			}
			use := func(action string, args map[string]any, code int) map[string]any {
				t.Helper()
				return f.tool(f.sender, "use_action", map[string]any{"action": action, "input": args}, code)
			}
			args := map[string]any{"to": "pai:开发pai", "description": "核对完成", "need_callback": false}
			closed := status != "doing"
			if closed {
				task := use("tasks.update", map[string]any{"task_id": j.Task, "status": status}, 200)
				for _, field := range []string{"task_id", "task_code"} {
					args[field] = task[strings.TrimPrefix(field, "task_")]
					out := use("cards.send", args, 409)
					if !strings.Contains(out["error"].(string), "task_id/task_code") {
						t.Fatal("missing closed task recovery hint")
					}
					delete(args, field)
				}
				args["project_id"] = f.project
			}
			use("cards.send", args, 202)
			f.fact(`SELECT FROM task_cards c JOIN items i ON i.id=c.task_id
				WHERE c.parent_id=$1 AND c.to_bot_id=$2 AND (i.id<>$3)=$4 AND i.status='doing'
				AND i.project_id IS NOT DISTINCT FROM nullif($5,'') AND i.bot_id=$6`, j.ID, f.bots[1], j.Task, closed, args["project_id"], j.Bot)
			next := dispatch("再次核对")
			f.fact("SELECT FROM workers WHERE id=$1 AND (task_id<>$2)=$3", next, j.Task, closed)
			f.fact("SELECT FROM items WHERE id=$1 AND status=$2", j.Task, status)
		})
	}
}

func TestCollaborationTargetScopeAndStatus(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, "B", map[string]any{"project_id": f.project}, 202)
	f.send(f.sender, "B", map[string]any{"project_id": id()}, 400)
	f.send(f.sender, "B", map[string]any{"project_id": id(), "project_code": ""}, 403)
	f.send(f.sender, "missing", nil, 404)
	f.send(f.sender, id(), nil, 403)
	f.send(f.sender, "B", map[string]any{"task_id": id()}, 403)
	session := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "Target")
	key := id()
	exec(f.ctx, f.a.db, "INSERT INTO items(user_id,id,bot_id,session_id,title,status,project_id) VALUES($1,$2,$3,$4,'target','done',$5)", f.p.UserID, key, f.bots[1], session, f.project)
	f.send(f.sender, "B", map[string]any{"task_id": key}, 403)
	f.send(f.sender, "C", map[string]any{"target_task_id": key}, 403)
	f.send(f.sender, "B", map[string]any{"target_task_id": key}, 409)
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
