package main

import (
	"context"
	"strings"
	"testing"
)

func TestLegacyItemDeletePreservesManagedTasks(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx := context.Background()
	remove := func(key string, status int) {
		t.Helper()
		callPlatform(t, a, "DELETE", "/api/v1/items/"+key, "delete_items", "", false, status)
	}
	standalone, managed, linked, worker := id(), id(), id(), id()
	exec(ctx, a.db, `INSERT INTO items(user_id,id,title,bot_id) VALUES($1,$2,'legacy',''),($1,$3,'managed',$4),($1,$5,'linked','')`, p.UserID, standalone, managed, bot, linked)
	exec(ctx, a.db, `INSERT INTO workers(user_id,id,bot_id,user_subject,node_id,engine,task,status,task_id) VALUES($1,$2,$3,$4,'cloud','claude','fixture','running',$5)`, p.UserID, worker, bot, p.Subject, linked)
	remove(managed, 409)
	remove(linked, 409)
	exec(ctx, a.db, "UPDATE workers SET status='failed' WHERE id=$1", worker)
	remove(linked, 409)
	remove(standalone, 204)
	if !exists(ctx, a.db, "SELECT FROM workers WHERE id=$1 AND task_id=$2", worker, linked) || !exists(ctx, a.db, "SELECT FROM items WHERE id=$1", managed) {
		t.Fatal("lost managed task or activity")
	}
}

func TestPlannedTaskOwnerAndSearch(t *testing.T) {
	a := platformTestApp(t)
	p, _ := reauditOwner(t, a)
	ctx, project := context.Background(), id()
	exec(ctx, a.db, `INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Project')`, p.UserID, project)
	request := func(method, path, op, body string, want int) map[string]any {
		t.Helper()
		return platformObject(t, callPlatform(t, a, method, "/api/v1"+path, op, body, false, want))
	}
	path := "/projects/" + project + "/tasks"
	for _, body := range []string{`{"title":"A","status":"blocked"}`, `{"title":"A","bot_id":"x"}`, `{"title":"` + strings.Repeat("字", 121) + `"}`} {
		request("POST", path, "createProjectTask", body, 400)
	}
	plan := request("POST", path, "createProjectTask", `{"title":"Review","description":"Queue"}`, 201)
	if plan["code"] != "T-001" || plan["status"] != "planned" || plan["session_id"] != "" || plan["closed_at"] != nil {
		t.Fatal(plan)
	}
	request("DELETE", "/projects/"+project, "delete_projects", "", 409)
	request("PATCH", "/tasks/T-001", "updateTask", `{"status":"start"}`, 400)
	request("POST", "/tasks/T-001/start", "startTask", `{"status":"done"}`, 400)
	request("GET", "/tasks?task_code=T-001&task_id="+id(), "listTasks", "", 400)
	for _, q := range []string{"", "?status=active", "?status=planned&task_code=t-001"} {
		if rows := request("GET", path+q, "listProjectTasks", "", 200)["tasks"].([]any); len(rows) != 1 || rows[0].(map[string]any)["code"] != "T-001" {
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
	closed := request("POST", "/tasks/T-001/cancel", "cancelTask", "", 200)
	if closed["status"] != "canceled" || closed["closed_at"] == nil {
		t.Fatal(closed)
	}
	request("POST", "/tasks/t-001/start", "startTask", "", 409)
	request("PATCH", "/tasks/T-001", "updateTask", `{"status":"reopen"}`, 409)
	request("PATCH", "/items/"+plan["id"].(string), "update_items", `{"status":"reopen"}`, 409)
	request("DELETE", "/items/"+plan["id"].(string), "delete_items", "", 409)
	hits := request("GET", "/search?q=t-001", "searchWorkspace", "", 200)["projects"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["matched_field"] != "task_code" || hits[0].(map[string]any)["snippet"] != "T-001 Review" {
		t.Fatal(hits)
	}
	request("POST", "/tasks/t-001/reopen", "reopenTask", "", 200)
	request("POST", "/tasks/T-001/complete", "completeTask", "", 200)
	if !exists(ctx, a.db, `SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='task.updated' AND resource_id=$2 AND payload->>'code'='T-001'`, p.UserID, plan["id"]) {
		t.Fatal("missing task event code")
	}
	other := a.initUser(ctx, "other-owner")
	exec(ctx, a.db, `INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Other')`, other, project)
	exec(ctx, a.db, `INSERT INTO items(user_id,id,project_id,title,status) VALUES($1,$2,$3,'Other','planned')`, other, id(), project)
	request("POST", "/tasks/t-001/reopen", "reopenTask", "", 200)
	if !exists(ctx, a.db, `SELECT 1 FROM items WHERE user_id=$1 AND status='planned' AND code='T-002'`, other) {
		t.Fatal("cross-account update")
	}
	item := request("POST", "/items", "create_items", `{"title":"Legacy"}`, 201)
	if item["code"] != "T-003" {
		t.Fatal(item)
	}
	if todo := request("POST", path, "createProjectTask", `{"title":"Follow up","status":"todo"}`, 201); todo["status"] != "todo" {
		t.Fatal(todo)
	}
}

func TestPlannedTaskToolsAndAttachment(t *testing.T) {
	a := platformTestApp(t)
	p, bot := reauditOwner(t, a)
	ctx, project, peer := context.Background(), id(), id()
	exec(ctx, a.db, `INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Project')`, p.UserID, project)
	exec(ctx, a.db, `INSERT INTO bots(user_id,id,name,avatar_file_id,avatar_filename) VALUES($1,$2,'Peer','seed','seed.webp')`, p.UserID, peer)
	exec(ctx, a.db, `INSERT INTO project_bots(user_id,project_id,bot_id) VALUES($1,$2,$3)`, p.UserID, project, peer)
	f := collaborationFixture{t: t, ctx: ctx, a: a, p: p, code: "P-001"}
	session, turn := a.createChatSession(ctx, a.db, p, bot, "Queue"), id()
	exec(ctx, a.db, `UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1`, session, turn)
	cap := f.cap(p, bot, session, turn)
	deviceTurnInput(ctx, a.db, session, turn, id())
	plan := f.tool(cap, "create_project_task", map[string]any{"project_code": f.code, "title": "Queued", "status": "planned"}, 201)
	if plan["code"] != "T-001" || plan["status"] != "planned" || len(plan["activities"].([]any)) != 0 {
		t.Fatal(plan)
	}
	exec(ctx, a.db, `UPDATE bot_sessions SET needs_you=true WHERE id=$1`, session)
	rows := f.tool(cap, "list_project_tasks", map[string]any{"task_code": "t-001", "status": "planned"}, 200)["tasks"].([]any)
	if len(rows) != 1 || len(rows[0].(map[string]any)["activities"].([]any)) != 0 {
		t.Fatal(rows)
	}
	for _, name := range []string{"list_project_tasks", "update_project_task", "dispatch_worker", "send_to_bot"} {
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
	f.tool(f.cap(p, peer, peerSession, peerTurn), "update_project_task", map[string]any{"task_code": "t-001", "status": "doing"}, 403)
	f.send(cap, peer, map[string]any{"task_code": "t-001"}, 409)
	f.tool(cap, "dispatch_worker", map[string]any{"task": "run", "task_id": plan["id"]}, 409)
	connect, disconnect := reauditSocket(t, a, p, "codex")
	ws := connect("queue-device")
	defer disconnect(ws, "queue-device")
	f.fact("SELECT 1 FROM node_agents WHERE user_id=$1 AND node_id='queue-device' AND engine='codex' AND enabled AND ready", p.UserID)
	exec(ctx, a.db, `UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='queue-device'`, p.UserID)
	dispatch := func(code string, want any) {
		t.Helper()
		args := map[string]any{"task": "run", "project_code": f.code, "node_id": "queue-device"}
		if code != "" {
			args["task_code"] = code
		}
		f.tool(cap, "dispatch_worker", args, 202)
		if job := readSharedDispatch(t, ws).Job; job.TaskID == "" || want != nil && job.TaskID != want {
			t.Fatal(job.TaskID, want)
		}
	}
	dispatch("", nil)
	second := f.tool(cap, "create_project_task", map[string]any{"project_code": f.code, "title": "Current"}, 201)
	if second["code"] != "T-003" || second["status"] != "doing" {
		t.Fatal(second)
	}
	dispatch("t-003", second["id"])
	if rows := f.tool(cap, "list_project_tasks", map[string]any{"status": "in_progress"}, 200)["tasks"].([]any); len(rows) != 2 || rows[0].(map[string]any)["id"] != second["id"] {
		t.Fatal(rows)
	}
	for _, status := range []string{"canceled", "planned", "doing"} {
		if status == "planned" {
			f.tool(cap, "update_project_task", map[string]any{"task_code": "t-001", "status": status}, 409)
			callPlatform(t, a, "POST", "/api/v1/tasks/T-001/reopen", "reopenTask", "", false, 200)
		}
		updated := f.tool(cap, "update_project_task", map[string]any{"task_code": "t-001", "status": status}, 200)
		if updated["status"] != status || updated["id"] != plan["id"] || (updated["closed_at"] != nil) != (status == "canceled") {
			t.Fatal(updated)
		}
	}
	dispatch("t-001", plan["id"])
	f.send(cap, peer, map[string]any{"task_code": "t-001", "task_id": plan["id"]}, 202)
	f.fact("SELECT 1 FROM bot_collaborations WHERE task_id=$1", plan["id"])
}
