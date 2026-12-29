package main

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/lib/pq"
)

func TestPlannedTaskOwnerAndSearch(t *testing.T) {
	a := platformTestApp(t)
	p, _ := reauditOwner(t, a)
	ctx := context.Background()
	request := func(method, path, op, body string, want int) map[string]any {
		t.Helper()
		return platformObject(t, callPlatform(t, a, method, "/api/v1"+path, op, body, false, want))
	}
	path := "/tasks"
	for _, body := range []string{`{"title":"A","project_id":null}`, `{"title":"A","status":"blocked"}`, `{"title":"A","bot_id":"x"}`, `{"title":"` + strings.Repeat("字", 121) + `"}`} {
		request("POST", path, "createTask", body, 400)
	}
	plan := request("POST", path, "createTask", `{"title":"Review","description":"Queue","client_request_id":"plan"}`, 201)
	original := digest(`["",{"client_request_id":"plan","description":"Queue","title":"Review"}]`)
	if !exists(ctx, a.db, "SELECT FROM session_intent_receipts WHERE user_id=$1 AND scope='task-create' AND request_hash=$2 AND result_id=$3", p.UserID, original, plan["id"]) {
		t.Fatal("task fingerprint changed")
	}
	if plan["code"] != "T-001" || plan["status"] != "planned" || plan["session_id"] != "" || plan["closed_at"] != nil {
		t.Fatal(plan)
	}
	request("PATCH", "/tasks/T-001", "updateTask", `{"project_id":null}`, 400)
	request("PATCH", "/tasks/T-001", "updateTask", `{"status":"start"}`, 400)
	request("POST", "/tasks/T-001/start", "startTask", `{"status":"done"}`, 400)
	request("GET", "/tasks?task_code=T-001&task_id="+id(), "listTasks", "", 400)
	for _, q := range []string{"", "&status=active", "&status=planned&task_code=t-001"} {
		result := request("GET", path+"?"+q, "listTasks", "", 200)
		if rows := result["tasks"].([]any); result["activities"] != nil || len(rows) != 1 || rows[0].(map[string]any)["code"] != "T-001" {
			t.Fatal(rows)
		}
	}
	if rows := request("GET", "/tasks?status=in_progress", "listTasks", "", 200)["tasks"].([]any); len(rows) != 0 {
		t.Fatal(rows)
	}
	started := request("POST", "/tasks/t-001/start", "startTask", "", 200)
	if started["id"] != plan["id"] || started["status"] != "doing" || started["has_active_workers"] != false {
		t.Fatal(started)
	}
	request("PATCH", "/tasks/"+plan["id"].(string), "updateTask", `{"status":"planned"}`, 200)
	closed := request("PATCH", "/tasks/T-001", "updateTask", `{"status":"canceled"}`, 200)
	if closed["status"] != "canceled" || closed["closed_at"] == nil {
		t.Fatal(closed)
	}
	request("POST", "/tasks/t-001/start", "startTask", "", 409)
	request("PATCH", "/tasks/T-001", "updateTask", `{"status":"reopen"}`, 409)
	hits := request("GET", "/search?q=t-001", "searchWorkspace", "", 200)["tasks"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["matched_field"] != "code" || hits[0].(map[string]any)["snippet"] != "T-001" {
		t.Fatal(hits)
	}
	request("POST", "/tasks/t-001/reopen", "reopenTask", "", 200)
	request("PATCH", "/tasks/T-001", "updateTask", `{"status":"done"}`, 200)
	if !exists(ctx, a.db, `SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='task.updated' AND resource_id=$2 AND payload->>'code'='T-001'`, p.UserID, plan["id"]) {
		t.Fatal("missing task event code")
	}
	other := platformObject(t, callPlatformAs(t, a, "other-owner", "POST", "/api/v1/tasks", "createTask", `{"title":"Other"}`, false, 201))
	if other["code"] != "T-001" {
		t.Fatalf("second account first code = %v", other["code"])
	}
	if reopened := request("POST", "/tasks/t-001/reopen", "reopenTask", "", 200); reopened["id"] != plan["id"] {
		t.Fatal("cross-account reopen")
	}
	check := func(subject string, want any, status string) {
		t.Helper()
		rows := platformObject(t, callPlatformAs(t, a, subject, "GET", "/api/v1/tasks?task_code=T-001", "listTasks", "", false, 200))["tasks"].([]any)
		if len(rows) != 1 || rows[0].(map[string]any)["id"] != want || rows[0].(map[string]any)["status"] != status {
			t.Fatal(subject, rows)
		}
	}
	check("platform-owner", plan["id"], "doing")
	check("other-owner", other["id"], "planned")
	_, err := a.db.ExecContext(ctx, `UPDATE items SET code='T-999' WHERE user_id=$1 AND id=$2`, p.UserID, plan["id"])
	if e, ok := err.(*pq.Error); !ok || e.Code != "23514" || e.Message != "task code is immutable" {
		t.Fatalf("changing task code: %v", err)
	}
	item := request("POST", path, "createTask", `{"title":"Legacy"}`, 201)
	if item["code"] != "T-002" {
		t.Fatal(item)
	}
	if todo := request("POST", path, "createTask", `{"title":"Follow up","status":"todo"}`, 201); todo["status"] != "todo" {
		t.Fatal(todo)
	}
}

func TestConcurrentTaskCodes(t *testing.T) {
	a := platformTestApp(t)
	ctx := t.Context()
	user := a.initUser(ctx, "concurrent-owner")
	// Exercise the database allocator without the API's per-user advisory lock.
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 20 {
		wg.Go(func() {
			<-start
			if _, err := a.db.ExecContext(ctx, `INSERT INTO items(user_id,id,title,status) VALUES($1,$2,'Concurrent','planned')`, user, id()); err != nil {
				t.Error(err)
			}
		})
	}
	close(start)
	wg.Wait()
	var codes pq.StringArray
	if err := a.db.QueryRowContext(ctx, `SELECT array_agg(code ORDER BY code) FROM items WHERE user_id=$1`, user).Scan(&codes); err != nil {
		t.Fatal(err)
	}
	if len(codes) != 20 {
		t.Fatal(codes)
	}
	for i, code := range codes {
		if code != fmt.Sprintf("T-%03d", i+1) {
			t.Fatal(codes)
		}
	}
}

func TestPlannedTaskToolsAndAttachment(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx, peer := context.Background(), id()
	seedTestHost(ctx, a.db, p.UserID)
	exec(ctx, a.db, `INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Peer','seed','seed.webp')`, p.UserID, peer)
	f := collaborationFixture{t: t, ctx: ctx, a: a, p: p}
	session, turn := a.createChatSession(ctx, a.db, p, bot, "Queue"), id()
	exec(ctx, a.db, `UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1`, session, turn)
	cap := f.cap(p, bot, session, turn)
	deviceTurnInput(ctx, a.db, session, turn, id())
	plan := f.tool(cap, "create_task", map[string]any{"title": "Queued", "status": "planned"}, 201)
	if plan["code"] != "T-001" || plan["status"] != "planned" || len(plan["activities"].([]any)) != 0 {
		t.Fatal(plan)
	}
	exec(ctx, a.db, `UPDATE bot_sessions SET needs_you=true WHERE id=$1`, session)
	rows := f.tool(cap, "list_tasks", map[string]any{"task_code": "t-001", "status": "planned"}, 200)["tasks"].([]any)
	if len(rows) != 1 || len(rows[0].(map[string]any)["activities"].([]any)) != 0 {
		t.Fatal(rows)
	}
	for _, name := range []string{"list_tasks", "update_task", "dispatch_worker", "send_to_bot"} {
		for _, bad := range []map[string]any{{"task_code": "T-001", "task_id": id()}, {"task_code": "P-001"}, {"task_code": "T-1x"}} {
			switch name {
			case "dispatch_worker":
				bad["task"] = "run"
			case "send_to_bot":
				f.send(cap, peer, bad, 400)
				continue
			}
			f.tool(cap, name, bad, 400)
		}
	}
	peerSession, peerTurn := a.createChatSession(ctx, a.db, p, peer, "Other"), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", peerSession, peerTurn)
	f.tool(f.cap(p, peer, peerSession, peerTurn), "update_task", map[string]any{"task_code": "t-001", "status": "doing"}, 403)
	f.send(cap, peer, map[string]any{"task_code": "t-001"}, 409)
	f.tool(cap, "dispatch_worker", map[string]any{"task": "run", "task_id": plan["id"]}, 409)
	connect, disconnect := reauditSocket(t, a, p, "codex")
	ws := connect("queue-device")
	defer disconnect(ws, "queue-device")
	f.fact("SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='queue-device' AND engine='codex' AND enabled AND ready", p.UserID)
	exec(ctx, a.db, `UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='queue-device'`, p.UserID)
	dispatch := func(code string, want any) {
		t.Helper()
		args := map[string]any{"task": "run", "node_id": "queue-device"}
		if code != "" {
			args["task_code"] = code
		}
		f.tool(cap, "dispatch_worker", args, 202)
		if job := readSharedDispatch(t, ws).Job; job.TaskID == "" || want != nil && job.TaskID != want {
			t.Fatal(job.TaskID, want)
		}
	}
	dispatch("", nil)
	second := f.tool(cap, "create_task", map[string]any{"title": "Current"}, 201)
	if second["code"] != "T-003" || second["status"] != "doing" {
		t.Fatal(second)
	}
	dispatch("t-003", second["id"])
	if rows := f.tool(cap, "list_tasks", map[string]any{"status": "in_progress"}, 200)["tasks"].([]any); len(rows) != 2 || rows[0].(map[string]any)["id"] != second["id"] {
		t.Fatal(rows)
	}
	for _, status := range []string{"canceled", "planned", "doing"} {
		if status == "planned" {
			f.tool(cap, "update_task", map[string]any{"task_code": "t-001", "status": status}, 409)
			callPlatform(t, a, "POST", "/api/v1/tasks/T-001/reopen", "reopenTask", "", false, 200)
		}
		updated := f.tool(cap, "update_task", map[string]any{"task_code": "t-001", "status": status}, 200)
		if updated["status"] != status || updated["id"] != plan["id"] || (updated["closed_at"] != nil) != (status == "canceled") {
			t.Fatal(updated)
		}
	}
	dispatch("t-001", plan["id"])
	f.send(cap, peer, map[string]any{"task_code": "t-001", "task_id": plan["id"]}, 202)
	f.fact("SELECT 1 FROM task_cards WHERE task_id=$1", plan["id"])
}
