package main

import (
	"context"
	"os"
	"strings"
	"testing"
)

func TestTaskCodeUpgrade(t *testing.T) {
	a := platformTestApp(t)
	db, ctx := a.db, context.Background()
	// Recreate the prior shape in this test's disposable schema. Keep the
	// real timestamp, projection and workspace triggers during the upgrade.
	exec(ctx, db, `DROP TRIGGER immutable_task_code ON items;
		ALTER TABLE items DROP COLUMN code, DROP CONSTRAINT items_status_check,
		ADD CONSTRAINT items_status_check CHECK (status IN ('todo','doing','needs-you','done','canceled','blocked'));
		ALTER TABLE project_code_counters DROP CONSTRAINT project_code_counters_prefix_check,
		ADD CONSTRAINT project_code_counters_prefix_check CHECK (prefix IN ('P','PG'));
		UPDATE schema_migrations SET checksum='1ea6725a9cfb59796626d0d454f14cc0d5cdecaf513b90a483d7a8e45b71c73b';
		INSERT INTO users(id,subject) VALUES ('a','a'),('b','b');
		INSERT INTO items(user_id,id,title,status,created_at,updated_at) VALUES
		('a','z','Z','done','2025-01-01','2025-01-02'),('a','b','B','todo','2025-01-02','2025-01-02'),
		('a','a','A','doing','2025-01-02','2025-01-02'),('b','b','B','blocked','2025-01-02','2025-01-02')`)
	body, err := os.ReadFile("../deploy/dev/ops/task-codes-and-planned.psql")
	must(err)
	sql := strings.Replace(string(body), `\set ON_ERROR_STOP on`, "", 1)
	var generation string
	must(db.QueryRow("SELECT generation FROM workspace_sync_meta").Scan(&generation))
	for attempt := range 2 {
		exec(ctx, db, sql)
		var after string
		must(db.QueryRow("SELECT generation FROM workspace_sync_meta").Scan(&after))
		if (generation != after) != (attempt == 0) {
			t.Fatal("only the initial backfill should invalidate stale workspace cursors")
		}
		generation = after
		if !exists(ctx, db, "SELECT 1 FROM schema_migrations WHERE checksum='b0afd40875393a3070fa014da9e40e5a1d52f95fdff59b41eb60b941e52a21cf'") {
			t.Fatal("task upgrade ledger mismatch")
		}
		var result string
		must(db.QueryRow(`SELECT string_agg(user_id||id||code,',' ORDER BY user_id,code) FROM items WHERE updated_at='2025-01-02'`).Scan(&result))
		if result != "azT-001,aaT-002,abT-003,bbT-001" {
			t.Fatal(result)
		}
	}
	upgrade, err := os.ReadFile("../deploy/dev/ops/more-cli-agents.psql")
	must(err)
	for range 2 {
		exec(ctx, db, strings.Replace(string(upgrade), `\set ON_ERROR_STOP on`, "", 1))
		must(migrate(db))
	}
	if _, err := db.Exec("UPDATE items SET code='T-200' WHERE user_id='b'"); err == nil {
		t.Fatal("task number must be immutable")
	}
	exec(ctx, db, `DELETE FROM items WHERE user_id='a' AND code='T-003';
		INSERT INTO items(user_id,id,title,status) VALUES ('a','next','Next','planned'),('b','next','Next','doing');
		UPDATE project_code_counters SET last_number=999 WHERE user_id='a' AND prefix='T';
		INSERT INTO items(user_id,id,title,code) VALUES ('a','large','Large','T-001')`)
	for key, code := range map[string]string{"anext": "T-004", "bnext": "T-002", "alarge": "T-1000"} {
		if !exists(ctx, db, "SELECT 1 FROM items WHERE user_id||id=$1 AND code=$2", key, code) {
			t.Fatal(key, code)
		}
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
	hits := request("GET", "/search?q=t-001", "searchWorkspace", "", 200)["projects"].([]any)
	if len(hits) != 1 || hits[0].(map[string]any)["matched_field"] != "task_code" || hits[0].(map[string]any)["snippet"] != "T-001 Review" {
		t.Fatal(hits)
	}
	request("POST", "/tasks/t-001/reopen", "reopenTask", "", 200)
	request("POST", "/tasks/T-001/done", "doneTask", "", 200)
	if !exists(ctx, a.db, `SELECT 1 FROM event_outbox WHERE user_id=$1 AND type='task.updated' AND resource_id=$2 AND payload->>'code'='T-001'`, p.UserID, plan["id"]) {
		t.Fatal("missing task event code")
	}
	other := a.initUser(ctx, "other-owner")
	exec(ctx, a.db, `INSERT INTO projects(user_id,id,name) VALUES($1,$2,'Other')`, other, project)
	exec(ctx, a.db, `INSERT INTO items(user_id,id,project_id,title,status) VALUES($1,$2,$3,'Other','planned')`, other, id(), project)
	request("POST", "/tasks/t-001/reopen", "reopenTask", "", 200)
	if !exists(ctx, a.db, `SELECT 1 FROM items WHERE user_id=$1 AND status='planned' AND code='T-001'`, other) {
		t.Fatal("cross-account update")
	}
	item := request("POST", "/items", "create_items", `{"title":"Legacy"}`, 201)
	if item["code"] != "T-002" {
		t.Fatal(item)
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
	exec(ctx, a.db, `INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,'queue-device',$2,'codex','Codex',true,true)`, p.UserID, id())
	exec(ctx, a.db, `UPDATE agent_nodes SET default_worker_engine='codex' WHERE user_id=$1 AND id='queue-device'`, p.UserID)
	dispatch := func(code string, want any) {
		t.Helper()
		args := map[string]any{"task": "run", "project_code": f.code, "node_id": "queue-device"}
		if code != "" {
			args["task_code"] = code
		}
		f.tool(cap, "dispatch_worker", args, 202)
		if job := readSharedDispatch(t, ws).Job; job.TaskID != want {
			t.Fatal(job.TaskID, want)
		}
	}
	dispatch("", "")
	second := f.tool(cap, "create_project_task", map[string]any{"project_code": f.code, "title": "Current"}, 201)
	if second["code"] != "T-002" || second["status"] != "doing" {
		t.Fatal(second)
	}
	dispatch("", second["id"])
	if rows := f.tool(cap, "list_project_tasks", map[string]any{"status": "in_progress"}, 200)["tasks"].([]any); len(rows) != 1 || rows[0].(map[string]any)["id"] != second["id"] {
		t.Fatal(rows)
	}
	for _, status := range []string{"canceled", "planned", "doing"} {
		updated := f.tool(cap, "update_project_task", map[string]any{"task_code": "t-001", "status": status}, 200)
		if updated["status"] != status || updated["id"] != plan["id"] || (updated["closed_at"] != nil) != (status == "canceled") {
			t.Fatal(updated)
		}
	}
	dispatch("t-001", plan["id"])
	f.send(cap, peer, map[string]any{"task_code": "t-001", "task_id": plan["id"]}, 202)
	f.fact("SELECT 1 FROM bot_collaborations WHERE task_id=$1", plan["id"])
}
