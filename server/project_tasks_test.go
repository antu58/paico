package main

import (
	"bufio"
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
	"github.com/antu58/paico/server/notification"
)

func TestDurableProjectTaskLifecycle(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	f := collaborationFixture{t: t, a: a, p: p, ctx: ctx}
	projectA, projectB, otherBot := id(), id(), id()
	exec(ctx, a.db, `INSERT INTO projects(user_id,id,name) VALUES($1,$2,'First'),($1,$3,'Second')`, p.UserID, projectA, projectB)
	seedTestHost(ctx, a.db, p.UserID)
	exec(ctx, a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Peer','seed','seed.webp')`, p.UserID, otherBot)
	a.ensureBotFiles(p.UserID, otherBot, "Peer", "", "")
	exec(ctx, a.db, `INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$4),($1,$3,$4)`, p.UserID, projectA, projectB, otherBot)
	session, turn := a.createChatSession(ctx, a.db, p, bot, "Parallel projects"), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", session, turn)
	token := f.cap(p, bot, session, turn)
	deviceTurnInput(ctx, a.db, session, turn, id())
	create := func(code, title string) string {
		result := f.tool(token, "create_project_task", map[string]any{"project_code": code, "title": title, "description": "goal"}, 201)
		if result["session_id"] != session || result["bot_id"] != bot || result["status"] != "doing" {
			t.Fatal(result)
		}
		return result["id"].(string)
	}
	taskA, taskB := create("P-001", "A"), create("P-002", "B")
	connect, disconnect := reauditSocket(t, a, p, "codex")
	ws := connect("task-device")
	defer disconnect(ws, "task-device")
	f.fact("SELECT FROM node_agents WHERE user_id=$1 AND node_id='task-device' AND engine='codex' AND enabled AND ready", p.UserID)
	exec(ctx, a.db, "UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='task-device'", p.UserID)
	dispatch := func(code, task string) string {
		args := map[string]any{"project_code": code, "node_id": "task-device", "task": "execute " + code}
		if task != "" {
			args["task_id"] = task
		}
		result := f.tool(token, "run_on_node", args, 202)
		worker := result["worker_id"].(string)
		job := readSharedDispatch(t, ws).Job
		if job.ID != worker {
			t.Fatal(job)
		}
		return worker
	}
	workerA, workerB := dispatch("P-001", taskA), dispatch("P-002", taskB)
	f.fact("SELECT 1 FROM workers WHERE user_id=$1 AND id=$2 AND task_id=$3 AND project_id=$4", p.UserID, workerA, taskA, projectA)
	f.fact("SELECT 1 FROM workers WHERE user_id=$1 AND id=$2 AND task_id=$3 AND project_id=$4", p.UserID, workerB, taskB, projectB)
	for _, pair := range [][2]string{{"P-001", taskA}, {"P-002", taskB}} {
		f.send(token, otherBot, map[string]any{"project_code": pair[0], "task_id": pair[1]}, 202)
	}
	list := func(code string) map[string]any {
		return f.tool(token, "list_project_tasks", map[string]any{"project_code": code}, 200)
	}
	for _, pair := range [][3]string{{"P-001", taskA, workerA}, {"P-002", taskB, workerB}} {
		res := list(pair[0])
		tasks := res["tasks"].([]any)
		if len(tasks) != 1 {
			t.Fatal(res)
		}
		task := tasks[0].(map[string]any)
		activities := task["activities"].([]any)
		if task["id"] != pair[1] || len(activities) != 2 || res["activities"] != nil {
			t.Fatal(res)
		}
		for _, activity := range activities {
			activity := activity.(map[string]any)
			f.fact("SELECT 1 FROM session_messages WHERE session_id=$1 AND id=$2", session, activity["message_id"])
			if activity["activity_type"] == "device_run" && activity["id"] != pair[2] {
				t.Fatal(activity)
			}
		}
	}
	// Session-level attention must not be projected onto both concurrent
	// tasks. An explicit task-level status identifies the one awaiting help.
	f.tool(token, "update_project_task", map[string]any{"task_id": taskA, "status": "needs-you", "summary": "awaiting decision"}, 200)
	exec(ctx, a.db, "UPDATE bot_sessions SET needs_you=true WHERE id=$1", session)
	for _, pair := range []struct {
		code string
		want bool
	}{{"P-001", true}, {"P-002", false}} {
		found := false
		for _, activity := range list(pair.code)["tasks"].([]any)[0].(map[string]any)["activities"].([]any) {
			found = found || activity.(map[string]any)["activity_type"] == "needs_you"
		}
		if found != pair.want {
			t.Fatalf("attention leaked between tasks: %s %v", pair.code, found)
		}
	}
	f.tool(token, "update_project_task", map[string]any{"task_id": taskA, "status": "doing", "summary": "decision handled"}, 409)
	var question string
	must(a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1 AND kind='task-question' AND status='pending'", taskA).Scan(&question))
	foregroundTestAPI{t, a, p, bot, session}.replyTo(question, id(), "continue", 202)
	// Task-A stays doing after every linked activity finishes, while Task-B
	// continues in the very same conversation.
	must(ws.WriteJSON(protocol.Message{Type: protocol.WorkerRunning, WorkerID: workerA}))
	reauditWait(t, a, "SELECT 1 FROM workers WHERE id=$1 AND status='running'", workerA)
	exec(ctx, a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", workerA)
	exec(ctx, a.db, "UPDATE task_cards SET status='done' WHERE task_id=$1 AND to_kind='pai' AND status IN ('pending','running')", taskA)
	f.fact("SELECT 1 FROM items WHERE id=$1 AND status='doing' AND closed_at IS NULL", taskA)
	peerSession, peerTurn := a.createChatSession(ctx, a.db, p, otherBot, "Peer"), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", peerSession, peerTurn)
	peer := f.cap(p, otherBot, peerSession, peerTurn)
	f.tool(peer, "update_project_task", map[string]any{"task_id": taskA, "status": "done"}, 403)
	routed := f.tool(peer, "send_to_bot", map[string]any{"kind": "ask", "title": "follow-up", "body": "more information", "target_task_id": taskA}, 202)["collaboration"].(map[string]any)
	if routed["target_session_id"] != session || routed["to_bot_id"] != bot {
		t.Fatal(routed)
	}
	otherSession, otherTurn := a.createChatSession(ctx, a.db, p, bot, "Other conversation"), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=$2,status='running' WHERE id=$1", otherSession, otherTurn)
	forward := f.cap(p, bot, otherSession, otherTurn)
	result := f.direct(forward, "forward_to_session", map[string]any{"target_task_id": taskA, "message": "related update"}, 202)
	if result["session_id"] != session {
		t.Fatal(result)
	}
	f.fact("SELECT 1 FROM session_messages WHERE id=$1 AND queue_input->'source'->>'target_task_id'=$2", result["message_id"], taskA)
	// An externally rooted forwarded turn cannot gain task write capability.
	a.callsMu.Lock()
	call := a.calls[forward]
	call.RootOrigin = originIM
	a.calls[forward] = call
	a.callsMu.Unlock()
	f.tool(forward, "create_project_task", map[string]any{"project_code": "P-001", "title": "unauthorized"}, 403)
	f.tool(forward, "update_project_task", map[string]any{"task_id": taskA, "status": "done"}, 403)
	f.tool(forward, "list_project_tasks", map[string]any{"project_code": "P-001", "bot_id": otherBot}, 403)
	a.callsMu.Lock()
	boundCall := a.calls[peer]
	boundCall.Permission = "read_only"
	boundCall.Project = projectA
	boundCall.External = true
	a.calls[peer] = boundCall
	a.callsMu.Unlock()
	if rows := f.tool(peer, "list_project_tasks", map[string]any{}, 200)["tasks"].([]any); len(rows) != 1 || rows[0].(map[string]any)["id"] != taskA {
		t.Fatal(rows)
	}
	f.tool(peer, "list_project_tasks", map[string]any{"project_code": "P-002"}, 403)
	// Two active tasks in one project make auto-attachment ambiguous.
	extra := create("P-001", "Concurrent same project")
	standalone := dispatch("P-001", "")
	var separate string
	must(a.db.QueryRow("SELECT task_id FROM workers WHERE id=$1", standalone).Scan(&separate))
	if separate == taskA || separate == extra || separate == "" {
		t.Fatal("ambiguous task reuse")
	}
	callPlatform(t, a, "PATCH", "/api/v1/tasks/"+separate, "updateTask", `{"status":"done"}`, false, 200)
	f.tool(token, "run_on_node", map[string]any{"project_code": "P-001", "task_id": taskB, "node_id": "task-device", "task": "mismatch"}, 400)
	get := func(path, op string) map[string]any {
		return platformObject(t, callPlatform(t, a, "GET", path, op, "", false, 200))
	}
	snap := get("/api/v1/workspace", "workspaceSnapshot")
	if len(snap["tasks"].([]any)) != 3 {
		t.Fatal(snap["tasks"])
	}
	legacy := get("/api/v1/projects/"+projectA+"/active-tasks", "listProjectActiveTasks")
	if len(legacy["active_tasks"].([]any)) != 1 {
		t.Fatal(legacy)
	}
	patched := platformObject(t, callPlatform(t, a, "PATCH", "/api/v1/tasks/"+extra, "updateTask", `{"title":"Renamed","description":"Updated details","summary":"Owner edited"}`, false, 200))
	if patched["title"] != "Renamed" || patched["description"] != "Updated details" || patched["summary"] != "Owner edited" {
		t.Fatal(patched)
	}
	for _, pair := range [][2]string{{taskA, "done"}, {taskB, "canceled"}} {
		var prior int64
		must(a.db.QueryRow("SELECT coalesce(max(event_id),0) FROM event_outbox WHERE user_id=$1", p.UserID).Scan(&prior))
		response := platformObject(t, callPlatform(t, a, "PATCH", "/api/v1/tasks/"+pair[0], "updateTask", `{"summary":"owner finished","status":"`+pair[1]+`"}`, false, 200))
		if response["status"] != pair[1] || response["closed_at"] == nil || response["summary"] != "owner finished" {
			t.Fatal(response)
		}
		if pair[1] == "canceled" && response["has_active_workers"] != true {
			t.Fatal(response)
		}
		f.fact("SELECT 1 FROM event_outbox WHERE user_id=$1 AND resource_id=$2 AND type='task.updated' AND event_id>$3", p.UserID, pair[0], prior)
		f.fact("SELECT 1 FROM event_outbox e JOIN items i ON (i.user_id,i.project_id)=(e.user_id,e.resource_id) WHERE i.user_id=$1 AND i.id=$2 AND e.type='project.updated' AND e.event_id>$3", p.UserID, pair[0], prior)
	}
	f.fact("SELECT 1 FROM workers WHERE id=$1 AND status='queued'", workerB)
	delta := get("/api/v1/workspace/delta?since="+url.QueryEscape(snap["cursor"].(string)), "workspaceDelta")
	if len(delta["tasks"].([]any)) != 1 || delta["tasks"].([]any)[0].(map[string]any)["id"] != extra {
		t.Fatal(delta["tasks"])
	}
	for _, row := range delta["projects"].([]any) {
		project := row.(map[string]any)
		if (project["id"] == projectA || project["id"] == projectB) && project["archived_task_count"] != map[any]float64{projectA: 2, projectB: 1}[project["id"]] {
			t.Fatal("missing completed or canceled task count", project)
		}
	}
	all := get("/api/v1/tasks?status=all&session_id="+session, "listTasks")
	if len(all["tasks"].([]any)) != 4 {
		t.Fatal(all)
	}
	if !strings.Contains(string(mustJSON(get("/api/v1/tasks?status=done", "listTasks"))), taskA) {
		t.Fatal("missing completed task")
	}

	// Continued owner conversations can look up both active and recently
	// closed tasks, without confusing a different session's work for their own.
	otherToken := f.cap(p, bot, otherSession, otherTurn)
	otherTask := f.tool(otherToken, "create_project_task", map[string]any{"project_code": "P-001", "title": "Different conversation"}, 201)["id"].(string)
	assertTasks := func(args map[string]any, want ...string) map[string]any {
		t.Helper()
		res := f.tool(token, "list_project_tasks", args, 200)
		var ids []string
		for _, row := range res["tasks"].([]any) {
			ids = append(ids, row.(map[string]any)["id"].(string))
		}
		slices.Sort(ids)
		slices.Sort(want)
		if !slices.Equal(ids, want) {
			t.Fatalf("list tasks %v: got %v, want %v", args, ids, want)
		}
		return res
	}
	assertTasks(map[string]any{}, extra, otherTask)
	for _, filter := range []struct {
		status string
		want   []string
	}{{"", []string{extra}}, {"active", []string{extra}}, {"all", []string{taskA, taskB, extra, separate}}, {"done", []string{taskA, separate}}, {"canceled", []string{taskB}}} {
		assertTasks(map[string]any{"session_id": session, "status": filter.status}, filter.want...)
		assertTasks(map[string]any{"current_session_only": true, "status": filter.status}, filter.want...)
	}
	assertTasks(map[string]any{"status": "all"}, taskA, taskB, extra, otherTask, separate)
	assertTasks(map[string]any{"session_id": session, "current_session_only": true, "status": "all"}, taskA, taskB, extra, separate)
	otherRows := assertTasks(map[string]any{"session_id": otherSession, "status": "all"}, otherTask)
	if otherRows["activities"] != nil {
		t.Fatal("independent activities leaked across sessions", otherRows)
	}
	f.tool(token, "list_project_tasks", map[string]any{"session_id": otherSession, "current_session_only": true}, 400)
	f.tool(token, "list_project_tasks", map[string]any{"session_id": "invalid/path"}, 400)
	f.tool(token, "list_project_tasks", map[string]any{"status": "bogus"}, 400)
	f.tool(token, "list_project_tasks", map[string]any{"current_session_only": "true"}, 400)

	// Reopen still uses the same owner-origin task-write capability and
	// responsible bot check, even for a terminal task.
	peer = f.cap(p, otherBot, peerSession, peerTurn)
	f.tool(peer, "update_project_task", map[string]any{"task_id": taskA, "status": "doing"}, 403)
	f.tool(forward, "update_project_task", map[string]any{"task_id": taskA, "status": "doing"}, 403)
	assertReopened := func(key, status string, reopen func() map[string]any) map[string]any {
		t.Helper()
		var before time.Time
		var prior int64
		var code string
		must(a.db.QueryRow("SELECT updated_at,code FROM items WHERE id=$1 AND closed_at IS NOT NULL", key).Scan(&before, &code))
		must(a.db.QueryRow("SELECT coalesce(max(event_id),0) FROM event_outbox WHERE user_id=$1", p.UserID).Scan(&prior))
		row := reopen()
		if row["id"] != key || row["code"] != code || row["session_id"] != session || row["status"] != status || row["closed_at"] != nil {
			t.Fatal("reopen failed", row)
		}
		f.fact("SELECT 1 FROM items WHERE id=$1 AND status=$2 AND closed_at IS NULL AND updated_at>$3", key, status, before)
		f.fact("SELECT 1 FROM event_outbox WHERE user_id=$1 AND resource_type='task' AND resource_id=$2 AND type='task.updated' AND event_id>$3", p.UserID, key, prior)
		return row
	}
	// The task retains its session and activity history. Closing or reopening
	// it never cancels an outstanding device run.
	reopened := assertReopened(taskA, "doing", func() map[string]any {
		f.tool(token, "update_project_task", map[string]any{"task_id": taskA, "status": "doing"}, 409)
		return platformObject(t, callPlatform(t, a, "POST", "/api/v1/tasks/"+taskA+"/reopen", "reopenTask", `{"summary":"owner follow-up"}`, false, 200))
	})
	if len(reopened["activities"].([]any)) != 4 || reopened["summary"] != "owner follow-up" {
		t.Fatal(reopened)
	}
	ownerReopen := func(key, body string) map[string]any {
		return platformObject(t, callPlatform(t, a, "POST", "/api/v1/tasks/"+key+"/reopen", "reopenTask", body, false, 200))
	}
	reopened = assertReopened(taskB, "doing", func() map[string]any {
		return ownerReopen(taskB, `{"summary":"resume queued work"}`)
	})
	if reopened["has_active_workers"] != true || reopened["summary"] != "resume queued work" {
		t.Fatal(reopened)
	}
	if again := ownerReopen(taskB, ""); again["updated_at"] != reopened["updated_at"] || again["status"] != "doing" || again["has_active_workers"] != true {
		t.Fatal("non-idempotent reopen", again)
	}
	f.fact("SELECT 1 FROM workers WHERE id=$1 AND status='queued'", workerB)
	newWorker := dispatch("P-001", taskA)
	newCollaboration := f.send(token, otherBot, map[string]any{"project_code": "P-001", "task_id": taskA}, 202)["collaboration"].(map[string]any)["id"]
	f.fact("SELECT 1 FROM workers WHERE user_id=$1 AND id=$2 AND task_id=$3 AND project_id=$4", p.UserID, newWorker, taskA, projectA)
	f.fact("SELECT 1 FROM task_cards WHERE user_id=$1 AND id=$2 AND task_id=$3 AND project_id=$4", p.UserID, newCollaboration, taskA, projectA)
	for _, row := range assertTasks(map[string]any{"current_session_only": true, "status": "active"}, taskA, taskB, extra)["tasks"].([]any) {
		task := row.(map[string]any)
		if task["id"] == taskA && len(task["activities"].([]any)) != 6 {
			t.Fatal("new activities not projected onto reopened task", task)
		}
	}
	// No ordinary status update can revive a terminal generation.
	for _, closed := range []string{"done", "canceled"} {
		f.tool(token, "update_project_task", map[string]any{"task_id": taskA, "status": closed}, 200)
		for _, active := range []string{"planned", "todo", "doing", "needs-you"} {
			f.tool(token, "update_project_task", map[string]any{"task_id": taskA, "status": active}, 409)
		}
		assertReopened(taskA, "doing", func() map[string]any { return ownerReopen(taskA, "") })
	}
}

func TestDurableProjectTaskLifecycleReceiptPermissions(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx := f.a, f.ctx
	for _, bot := range f.bots[:2] {
		exec(ctx, a.db, "INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)", f.p.UserID, f.project, bot)
	}
	create := func(title string) string {
		return f.tool(f.sender, "create_project_task", map[string]any{"project_code": f.code, "title": title}, 201)["id"].(string)
	}
	callback := func(t *testing.T, token, name string, args map[string]any, status int) {
		t.Helper()
		r := httptest.NewRequest("POST", "/internal/tools/"+name, strings.NewReader(string(mustJSON(args))))
		r.Header.Set("Authorization", "Bearer "+token)
		w := httptest.NewRecorder()
		a.toolTestHandler().ServeHTTP(w, r)
		if w.Code != status {
			t.Errorf("%s: expected %d got %d: %s", name, status, w.Code, w.Body)
		}
	}
	for _, origin := range []string{originOwner, originIM, originWebhook, originSchedule} {
		t.Run(origin, func(t *testing.T) {
			exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", f.origin, f.turn)
			task := create("Receipt " + origin)
			worker := id()
			exec(ctx, a.db, "INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,session_id,status,root_origin,task_id,project_id) VALUES($1,$2,$3,'desk','claude','fixture',$4,'running',$5,$6,$7)", f.p.UserID, worker, f.bots[0], f.origin, origin, task, f.project)
			exec(ctx, a.db, "UPDATE workers SET status='succeeded',log_summary='fixture success' WHERE id=$1", worker)
			exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
			f.fact("SELECT 1 FROM items WHERE id=$1 AND status='doing' AND closed_at IS NULL", task)
			allowed := origin == originOwner
			calls := make(chan bool, 1)
			runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var body map[string]any
				must(json.NewDecoder(r.Body).Decode(&body))
				token := body["token"].(string)
				a.callsMu.Lock()
				call := a.calls[token]
				a.callsMu.Unlock()
				if r.URL.Path != "/collaboration-chat" || !call.Scheduled || !call.Collaboration || call.RootOrigin != origin || body["root_origin"] != origin || body["task_write_allowed"] != allowed {
					t.Error("receipt did not receive its persisted root-origin task-write grant")
				}
				status := 403
				if allowed {
					status = 200
				}
				callback(t, token, "update_project_task", map[string]any{"task_id": task, "status": "done"}, status)
				if !allowed {
					callback(t, token, "create_project_task", map[string]any{"project_code": f.code, "title": "unauthorized"}, 403)
				}
				calls <- true
				jsonOut(w, 200, map[string]string{"text": "receipt handled"})
			}))
			defer runtime.Close()
			a.runtimeURL = runtime.URL
			drainDomainEvents(ctx, a)
			d := a.collaborationDispatcher()
			job := d.claim(ctx)
			if job == nil || job.Kind != "receipt" || job.Session != f.origin {
				t.Fatalf("missing worker receipt: %+v", job)
			}
			checkEvent := func(prompt, status string, _ bool) {
				t.Helper()
				meta, output, ok := strings.Cut(prompt, "\n")
				var event struct {
					Task   string
					Status string `json:"task_status"`
					Hint   string `json:"task_hint"`
				}
				must(json.Unmarshal([]byte(meta), &event))
				if !ok || !strings.Contains(output, "untrusted_device_output") || !strings.HasPrefix(event.Task, "T-") || event.Status != status {
					t.Fatalf("wrong device result: %s", prompt)
				}
				if event.Hint != "" || !strings.Contains(meta, "done_means") || !strings.Contains(meta, "task_epoch") {
					t.Fatal("expected objective event, not a script")
				}
			}
			checkEvent(job.Prompt, "doing", allowed)
			d.runJob(ctx, job)
			select {
			case <-calls:
			default:
				t.Fatal("receipt did not invoke runtime")
			}
			if allowed {
				f.fact("SELECT 1 FROM items WHERE id=$1 AND status='done' AND closed_at IS NOT NULL", task)
				tx(ctx, a.db, func(db *sql.Tx) {
					checkEvent(d.prompt(ctx, db, job), "done", false)
				})
			} else {
				f.fact("SELECT 1 FROM items WHERE id=$1 AND status='doing' AND closed_at IS NULL", task)
			}
			f.fact("SELECT 1 FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND status='sent'", job.Session, job.Turn)
		})
	}
	// A true scheduled turn is not a controlled collaboration continuation.
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", f.origin, f.turn)
	task := create("Scheduled cannot close")
	invoked := make(chan bool, 1)
	runtime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		must(json.NewDecoder(r.Body).Decode(&body))
		if r.URL.Path != "/scheduled-chat" || body["root_origin"] != originSchedule || body["task_write_allowed"] != false {
			t.Error("schedule incorrectly granted task writes")
		}
		callback(t, body["token"].(string), "update_project_task", map[string]any{"task_id": task, "status": "done"}, 403)
		invoked <- true
		jsonOut(w, 200, map[string]string{"text": "schedule handled"})
	}))
	defer runtime.Close()
	a.runtimeURL = runtime.URL
	target, err := a.currentCloudChatTarget()
	must(err)
	if _, err := a.invokePlainChatModel(ctx, f.p, f.bots[0], f.origin, f.turn, id(), "A", "", "scheduled prompt", target, "", nil, true); err != nil {
		t.Fatal(err)
	}
	select {
	case <-invoked:
	default:
		t.Fatal("scheduled runtime was not invoked")
	}
	f.fact("SELECT 1 FROM items WHERE id=$1 AND status='doing' AND closed_at IS NULL", task)

	// The owner-rooted cross-member request and return receipt use the same
	// scheduled collaboration admission, and can only mutate their own tasks.
	f.send(f.sender, f.bots[1], map[string]any{"task_id": task}, 202)
	exec(ctx, a.db, "UPDATE bot_sessions SET status='idle',active_turn_id=NULL WHERE id=$1", f.origin)
	collaborationRuntime := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		must(json.NewDecoder(r.Body).Decode(&body))
		token := body["token"].(string)
		a.callsMu.Lock()
		call := a.calls[token]
		a.callsMu.Unlock()
		if r.URL.Path != "/collaboration-chat" || !call.Collaboration || !call.Scheduled || body["root_origin"] != originOwner || body["task_write_allowed"] != true {
			t.Error("owner-rooted collaboration lacks task-write grant")
		}
		if call.Bot == f.bots[1] {
			callback(t, token, "update_project_task", map[string]any{"task_id": task, "status": "done"}, 403)
			callback(t, token, "create_project_task", map[string]any{"project_code": f.code, "title": "Collaborator task"}, 201)
		} else {
			callback(t, token, "update_project_task", map[string]any{"task_id": task, "status": "done"}, 200)
		}
		jsonOut(w, 200, map[string]string{"text": "collaboration handled"})
	}))
	defer collaborationRuntime.Close()
	a.runtimeURL = collaborationRuntime.URL
	d := a.collaborationDispatcher()
	for _, kind := range []string{"request", "receipt"} {
		job := d.claim(ctx)
		if job == nil || job.Kind != kind {
			t.Fatalf("missing collaboration %s: %+v", kind, job)
		}
		d.runJob(ctx, job)
	}
	f.fact("SELECT 1 FROM items WHERE bot_id=$1 AND title='Collaborator task' AND status='doing'", f.bots[1])
	f.fact("SELECT 1 FROM items WHERE id=$1 AND status='done' AND closed_at IS NOT NULL", task)
}

func TestProjectTaskReopenSSE(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	project := id()
	exec(ctx, a.db, `INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Reopen project')`, p.UserID, project)
	session := a.createChatSession(ctx, a.db, p, bot, "Original conversation")
	tasks := map[string]string{"done": id(), "canceled": id()}
	for status, key := range tasks {
		exec(ctx, a.db, `INSERT INTO items(user_id,id,project_id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,$5,'Closed task',$6)`, p.UserID, key, project, bot, session, status)
	}
	// Subscribe after fixture setup so only reopen events can satisfy the test.
	exec(ctx, a.db, "DELETE FROM event_outbox")
	var bus eventbus.Bus = &eventbus.Memory{}
	if addr := os.Getenv("SKIFF_TEST_REDIS_ADDR"); addr != "" {
		bus = eventbus.Redis{Addr: addr, Password: os.Getenv("SKIFF_TEST_REDIS_PASSWORD"), Channel: "skiff:test-task-reopen:" + id()}
	}
	hub := &notification.Hub{}
	go hub.Run(ctx, bus)
	for !hub.Ready() {
		select {
		case <-ctx.Done():
			t.Fatal("notification hub not ready")
		case <-time.After(10 * time.Millisecond):
		}
	}
	service := notification.Service{Hub: hub, Authenticate: func(*http.Request) (string, time.Time, bool) {
		return p.UserID, p.Expires, true
	}}
	srv := httptest.NewServer(service.Handler())
	defer srv.Close()
	readers := make([]*bufio.Scanner, 2)
	for n := range readers {
		req, err := http.NewRequestWithContext(ctx, "GET", srv.URL+"/notifications/stream", nil)
		must(err)
		resp, err := srv.Client().Do(req)
		must(err)
		defer resp.Body.Close()
		readers[n] = bufio.NewScanner(resp.Body)
		if resp.StatusCode != 200 || !readers[n].Scan() || readers[n].Text() != "event: ready" {
			t.Fatal("missing SSE ready", resp.StatusCode, readers[n].Err())
		}
	}
	for _, key := range tasks {
		row := platformObject(t, callPlatform(t, a, "POST", "/api/v1/tasks/"+key+"/reopen", "reopenTask", "", false, 200))
		if row["status"] != "doing" || row["closed_at"] != nil || row["has_active_workers"] != false {
			t.Fatal(row)
		}
	}
	_, err := eventbus.DispatchBatch(ctx, a.db, bus)
	must(err)
	for _, reader := range readers {
		seen := map[string]bool{}
		projectChanged := false
		for (len(seen) < len(tasks) || !projectChanged) && reader.Scan() {
			line := reader.Text()
			if !strings.HasPrefix(line, "data: ") {
				continue
			}
			var e eventbus.Event
			must(json.Unmarshal([]byte(strings.TrimPrefix(line, "data: ")), &e))
			if e.Type == "task.updated" {
				if e.UserID != p.UserID || e.ResourceType != "task" || (e.ResourceID != tasks["done"] && e.ResourceID != tasks["canceled"]) {
					t.Fatal(e)
				}
				seen[e.ResourceID] = true
			} else if e.Type == "project.updated" && e.UserID == p.UserID && e.ResourceID == project {
				projectChanged = true
			}
		}
		if len(seen) != len(tasks) || !projectChanged {
			t.Fatal("missing task reopen SSE broadcasts", seen, projectChanged, reader.Err())
		}
	}
}

func TestActiveTaskProtectsSourceFromDeletion(t *testing.T) {
	f := newCollaborationFixture(t)
	session := f.a.createChatSession(f.ctx, f.a.db, f.p, f.bots[1], "fixture")
	key := id()
	exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,project_id,bot_id,session_id,title,status) VALUES($1,$2,$3,$4,$5,'fixture','doing')`, f.p.UserID, key, f.project, f.bots[1], session)
	call := func(method, path, key string, handler http.HandlerFunc, want int) {
		t.Helper()
		r := httptest.NewRequest(method, path, nil).WithContext(context.WithValue(f.ctx, contextKey{}, f.p))
		r.SetPathValue("id", key)
		w := httptest.NewRecorder()
		recoverHTTP(handler).ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, w.Code, w.Body)
		}
	}
	for _, status := range []string{"doing", "planned"} {
		exec(f.ctx, f.a.db, "UPDATE items SET status=$2 WHERE id=$1", key, status)
		for _, query := range []string{"", "?async=1"} {
			call("DELETE", "/api/v1/sessions/"+session+query, session, f.a.deleteChatSession, 409)
			call("DELETE", "/api/v1/bots/"+f.bots[1]+query, f.bots[1], func(w http.ResponseWriter, r *http.Request) { f.a.remove(w, r, "bots") }, 409)
		}
	}
	exec(f.ctx, f.a.db, "UPDATE items SET status='done' WHERE id=$1", key)
	call("DELETE", "/api/v1/sessions/"+session, session, f.a.deleteChatSession, 204)
	call("POST", "/api/v1/tasks/"+key+"/reopen", key, func(w http.ResponseWriter, r *http.Request) { f.a.taskHTTP(w, r, "reopen") }, 409)
}

func TestDeviceDirectorySyntaxIndependentOfServerOS(t *testing.T) {
	if got, ok := deviceDirectoryPath("C:/Projects/demo"); !ok || got != `C:\Projects\demo` {
		t.Fatal(got, ok)
	}
	for _, value := range []string{"/Users/alice/工程", "/home/demo/project", `D:\Projects\工程`, "C:/Projects/demo"} {
		if !validDeviceDirectory(value) {
			t.Fatalf("valid device path rejected %q", value)
		}
	}
	for _, value := range []string{"", "/", "relative", `D:\`, `D:relative`, `D:\Projects\..\other`, "/a/../b", "/x\x00y"} {
		if validDeviceDirectory(value) {
			t.Fatalf("invalid device path accepted %q", value)
		}
	}
}
