package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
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
		var public []map[string]any
		if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &public) != nil || len(public) != 1 || public[0]["slug"] != "public-projection" || strings.Contains(rec.Body.String(), `"installed`) {
			t.Errorf("external recommendation projection missing or includes private state: %d", rec.Code)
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
			`{"action":"tasks.list","input":{}}`, `{"action":"tasks.list","input":{"status":"all"}}`, `{"action":"tasks.list","input":{"task_code":"` + code + `"}}`,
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
	f.tool(f.sender, "use_action", map[string]any{"action": "admissions.request", "input": map[string]string{"goal": "核对公开状态"}}, 202)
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
		data := map[string]any{"action": "collaborations.send", "input": map[string]string{"kind": "delegate", "title": "Verify", "body": "Check", "target_task_id": key}}
		f.tool(f.sender, "use_action", data, 409)
		f.fact("SELECT 1 WHERE NOT EXISTS(SELECT FROM bot_collaborations WHERE task_id=$1)", key)
		exec(f.ctx, f.a.db, "UPDATE items SET status='doing' WHERE user_id=$1 AND id=$2", f.p.UserID, key)
		f.tool(f.sender, "use_action", data, 202)
		f.fact("SELECT FROM bot_collaborations WHERE task_id=$1", key)
	}
}

func TestOnceScheduleFailureBoundaries(t *testing.T) {
	for _, mode := range []string{"cancel", "legacy", "claimed", "restart", "recover", "automatic", "manual", "device", "delegate", "changed", "busy"} {
		t.Run(mode, func(t *testing.T) {
			f := newCollaborationFixture(t)
			ctx, a, p := f.ctx, f.a, f.p
			d := a.scheduler()
			now := time.Now()
			d.now = func() time.Time { return now }
			s := a.createSchedule(ctx, p, f.bots[0], input{"schedule_kind": mustJSON("once"), "run_at": mustJSON(now.Add(time.Hour)), "content": mustJSON("check")})
			candidate := scheduleCandidate{UserID: p.UserID, ID: s.ID}
			now = now.Add(2 * time.Hour)
			attempts := 0
			var key, occurrence string
			cancelTask := func() {
				r := httptest.NewRequest("PATCH", "/api/v1/items/"+key, strings.NewReader(`{"status":"canceled"}`))
				r.SetPathValue("id", key)
				r = r.WithContext(context.WithValue(r.Context(), contextKey{}, p))
				if mode == "legacy" {
					a.update(httptest.NewRecorder(), r, "items")
				} else {
					r.Body = nil
					a.taskHTTP(httptest.NewRecorder(), r, "canceled")
				}
			}
			d.execute = func(ctx context.Context, s scheduledTask, p actor, session, turn, msg, name, persona string, target cloudChatTarget, ext string) (chatModelReply, error) {
				attempts++
				c := callContext{Actor: p, Bot: s.ExecutorBotID, Session: session, Turn: turn, Permission: "plain_chat", SourceMessageID: msg, Scheduled: true, Until: p.Expires}
				tx(ctx, a.db, func(tx *sql.Tx) { admitWorkspaceOrigin(ctx, tx, &c) })
				if c.TaskID == "" || c.ScheduleOccurrence == "" {
					t.Fatal("unbound schedule")
				}
				if attempts > 1 {
					same := mode == "automatic" || mode == "recover"
					if (key == c.TaskID) != same || (occurrence == c.ScheduleOccurrence) != same {
						t.Fatal("wrong occurrence")
					}
					return chatModelReply{Text: "ok"}, nil
				}
				key, occurrence = c.TaskID, c.ScheduleOccurrence
				if mode == "delegate" {
					token := id() + id()
					a.callsMu.Lock()
					a.calls[token] = c
					a.callsMu.Unlock()
					f.tool(token, "use_action", map[string]any{"action": "collaborations.send", "input": map[string]string{"kind": "delegate", "title": "Test", "body": "check", "pai": "B"}}, 202)
				}
				if mode == "device" {
					a.nodes = map[string]*nodeConn{}
					connect, disconnect := reauditSocket(t, a, p, "codex")
					ws := connect("schedule-device")
					defer disconnect(ws, "schedule-device")
					exec(ctx, a.db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,'schedule-device',$2,'codex','Codex',true,true) ON CONFLICT(user_id,node_id,engine) DO UPDATE SET enabled=true,ready=true", p.UserID, id())
					exec(ctx, a.db, "UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='schedule-device'", p.UserID)
					token := id() + id()
					a.callsMu.Lock()
					a.calls[token] = c
					a.callsMu.Unlock()
					f.tool(token, "use_action", map[string]any{"action": "devices.use", "input": map[string]string{"device": "schedule-device", "goal": "test"}}, 202)
					if readSharedDispatch(t, ws).Job.TaskID != key {
						t.Fatal("wrong device task")
					}
				}
				return chatModelReply{}, errors.New("model response lost")
			}
			j := d.claim(ctx, candidate, true)
			if j == nil {
				t.Fatal("missing claim")
			}
			d.runJob(ctx, *j)
			f.fact("SELECT FROM items WHERE id=$1 AND status='needs-you'", key)
			now = now.Add(time.Hour)
			switch mode {
			case "cancel", "legacy":
				cancelTask()
			case "delegate":
				f.fact("SELECT FROM bot_collaborations WHERE task_id=$1 HAVING count(*)=1", key)
			case "changed":
				exec(ctx, a.db, "UPDATE scheduled_tasks SET content='changed' WHERE user_id=$1 AND id=$2", p.UserID, s.ID)
			case "busy":
				second := d.claim(ctx, candidate, true)
				if second == nil {
					t.Fatal("missing retry")
				}
				exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", *second.task.SessionID, id())
				d.runJob(ctx, *second)
				f.fact("SELECT 1 WHERE NOT EXISTS (SELECT FROM schedule_run_requests WHERE schedule_id=$1)", s.ID)
				exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", *second.task.SessionID)
				cancelTask()
				now = now.Add(time.Hour)
			case "claimed":
				second := d.claim(ctx, candidate, true)
				if second == nil {
					t.Fatal("missing retry")
				}
				cancelTask()
				d.runJob(ctx, *second)
			case "restart", "recover":
				// A process stopped before persisting its outcome; simulate both
				// an already committed cancellation and an eligible interrupted turn.
				exec(ctx, a.db, "UPDATE scheduled_tasks SET running_at=last_run_at,last_run_status='running',next_run_at=NULL,consecutive_failures=0 WHERE id=$1", s.ID)
				if mode == "restart" {
					exec(ctx, a.db, "UPDATE items SET status='canceled' WHERE user_id=$1 AND id=$2", p.UserID, key)
				}
				a.recoverRunningSchedules(ctx)
			case "manual":
				tx(ctx, a.db, func(tx *sql.Tx) { userLock(ctx, tx, p.UserID); a.requestScheduleRun(ctx, tx, p.UserID, s.ID, false) })
			case "automatic":
				// Same text is neither sufficient nor necessary for identity.
				exec(ctx, a.db, "UPDATE session_messages SET content='redacted' WHERE id=$1", occurrence)
			case "device":
				f.fact("SELECT FROM workers WHERE task_id=$1 HAVING count(*)=1", key)
				f.fact("SELECT FROM session_messages WHERE id=$1 AND queue_input ? 'effect_attempted'", occurrence)
			}
			retry := d.claim(ctx, candidate, true)
			if mode == "automatic" || mode == "manual" || mode == "recover" {
				if retry == nil {
					t.Fatal("expected retry")
				}
				d.runJob(ctx, *retry)
				if attempts != 2 {
					t.Fatal("missing execution")
				}
			} else {
				if retry != nil || attempts != 1 {
					t.Fatal("unsafe replay")
				}
				f.fact("SELECT FROM scheduled_tasks WHERE id=$1 AND running_at IS NULL AND NOT enabled AND next_run_at IS NULL", s.ID)
				f.fact("SELECT FROM items WHERE user_id=$1 HAVING count(*)=1", p.UserID)
			}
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
