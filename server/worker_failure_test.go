package main

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func Test671DispatchRejection(t *testing.T) {
	f, _, mid := personalFixture(t)
	memoryDeviceDispatcher(t, f, mid)
	ctx, db := f.ctx, f.a.db
	reject := func(device, path, code string, status int) {
		t.Helper()
		args := map[string]string{"to": "device:" + device, "description": "fixture"}
		if path != "" {
			args["local_path"] = path
		}
		out := f.tool(f.sender, "use_action", map[string]any{"action": "cards.send", "input": args}, status)
		if out["code"] != code || out["reason"] == nil || out["suggested_action"] == nil || strings.Contains(string(mustJSON(out)), "private") || strings.HasPrefix(code, "agent_") && out["engine"] != "codex" {
			t.Fatalf("expected %s, got %v", code, out)
		}
	}
	reject("My laptop", "private/relative", "invalid_directory", 400)
	for _, tc := range []struct{ status, reason, code string }{
		{"not_installed", "", "agent_not_installed"}, {"needs_login", "", "agent_not_logged_in"},
		{"update_required", "", "agent_update_required"}, {"unavailable", "self_test", "agent_unhealthy"},
		{"unavailable", "private", "agent_unhealthy"}, {"update_available", "", "agent_disabled"},
	} {
		p := cleanAgentProbe(protocol.AgentProbeStatus{Engine: "codex", Managed: true, Version: "1.0.0", Found: tc.status != "not_installed", Available: true, Runnable: true, Status: tc.status, Reason: tc.reason})
		exec(ctx, db, "UPDATE agent_nodes SET agent_probes=$1 WHERE id='test-device'", probeJSON([]protocol.AgentProbeStatus{p}))
		exec(ctx, db, "UPDATE node_agents SET enabled=$1,ready=false WHERE node_id='test-device'", tc.code != "agent_disabled")
		reject("My laptop", "", tc.code, 409)
	}
	exec(ctx, db, "UPDATE agent_nodes SET default_worker_engine=NULL WHERE id='test-device'")
	reject("My laptop", "", "agent_disabled", 409)
	exec(ctx, db, "UPDATE agent_nodes SET online=false WHERE id='test-device'")
	reject("My laptop", "", "device_offline", 409)
	out := f.tool(f.sender, "use_action", map[string]any{"action": "cards.send", "input": map[string]string{"to": "device:cloud", "description": "fixture"}}, 404)
	if out["code"] != "HTTP_404" {
		t.Fatal(out)
	}
	f.fact("SELECT 1 WHERE NOT EXISTS(SELECT FROM workers)")
}

func Test671OfflineClientCompatibility(t *testing.T) {
	f := newAgentProbeFixture(t)
	bot := id()
	seedTestHost(t.Context(), f.a.db, f.p.UserID)
	exec(t.Context(), f.a.db, "INSERT INTO bots(host_node_id,user_id,id,name,avatar_file_id,avatar_filename) VALUES('fixture-host',$1,$2,'Bot','file','avatar.webp')", f.p.UserID, bot)
	exec(t.Context(), f.a.db, "INSERT INTO agent_nodes(user_id,id,owner_subject,name,device_type) VALUES($1,'offline',$2,'Offline','desktop')", f.p.UserID, f.p.Subject)
	w := f.call(f.p.Subject, "POST", "/bots/"+bot+"/workers", "dispatchWorker", `{"task":"test","node_id":"offline"}`)
	assertProbeHTTP(t, w, 409, "NODE_OFFLINE")
	var out struct{ Failure protocol.WorkerFailure }
	must(json.Unmarshal(w.Body.Bytes(), &out))
	if out.Failure.Code != "device_offline" || out.Failure.Reason == "" || out.Failure.SuggestedAction == "" {
		t.Fatal("missing structured device error")
	}
}

func TestOwnerDeviceBranches(t *testing.T) {
	f, _, _ := personalFixture(t)
	task := id()
	exec(f.ctx, f.a.db, "INSERT INTO items(user_id,id,title,bot_id,session_id,status) VALUES($1,$2,'owner task',$3,$4,'doing')", f.p.UserID, task, f.bots[0], f.origin)
	first := f.workerOnTask(f.origin, f.bots[0], "worker", "running", task)
	exec(f.ctx, f.a.db, "UPDATE workers SET status='succeeded' WHERE id=$1", first)
	exec(f.ctx, f.a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	parent, _ := f.claim()
	left := f.workerOnTask(f.origin, parent.Bot, "worker", "running", parent.Task)
	right := f.workerOnTask(f.origin, parent.Bot, "worker", "running", parent.Task)
	d := f.a.collaborationDispatcher()
	if !d.saveOutcome(parent, chatModelReply{}, nil) {
		t.Fatal("parent not parked")
	}
	for _, w := range []string{left, right} {
		exec(f.ctx, f.a.db, "UPDATE workers SET status='failed' WHERE id=$1", w)
		j, _ := f.claim()
		if j.WorkerID != w || j.Parent != parent.ID || !d.saveOutcome(j, chatModelReply{Text: "Device conclusion"}, nil) {
			t.Fatal("wrong device branch")
		}
		f.a.collaborationDispatcher().releaseOutputs(f.ctx, time.Now().Add(time.Second))
		if w == left {
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND content='Device conclusion')", f.origin)
		}
	}
	f.fact("SELECT FROM session_messages WHERE session_id=$1 AND content='Device conclusion' HAVING count(*)=1", f.origin)
}

func Test671BackgroundFailureReceipt(t *testing.T) {
	for _, origin := range []string{"schedule", "collaboration"} {
		t.Run(origin, func(t *testing.T) {
			f := newCollaborationFixture(t)
			if origin == "schedule" {
				queuedOccurrence(t, f, f.p, f.bots[0], false)
			} else {
				f.send(f.sender, f.bots[1], nil, 202)
			}
			parent, _ := f.claim()
			worker := id()
			exec(f.ctx, f.a.db, `INSERT INTO workers(user_id,id,bot_id,node_id,engine,task,session_id,status,task_id,collaboration_id,root_origin)
				SELECT user_id,$2,to_bot_id,'worker','claude','fixture',target_session_id,'running',task_id,id,origin FROM task_cards WHERE id=$1`, parent.ID, worker)
			if !f.a.collaborationDispatcher().saveOutcome(parent, chatModelReply{}, nil) {
				t.Fatal("did not park parent")
			}
			exec(f.ctx, f.a.db, "UPDATE workers SET status='failed',log_summary=$2 WHERE id=$1", worker, "Rate limited.\n[agent_rate_limited] Retry later.")
			wake, _ := f.claim()
			if wake.WorkerID != worker || wake.Session != parent.Session || !strings.Contains(wake.Prompt, `"code":"agent_rate_limited"`) || !strings.Contains(wake.Prompt, `"suggested_action":"Retry later`) {
				t.Fatal("background receipt lost failure or session")
			}
			if !f.a.collaborationDispatcher().saveOutcome(wake, chatModelReply{Text: "Internal result"}, nil) {
				t.Fatal("background result not settled")
			}
			f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE content='Internal result')")
		})
	}
}

func TestSingleLineFailureReceipt(t *testing.T) {
	f := newCollaborationFixture(t)
	task := f.doing(f.sender)
	worker := f.workerOnTask(f.origin, f.bots[0], "desk", "running", task)
	exec(f.ctx, f.a.db, "UPDATE workers SET status='failed',log_summary='设备执行超时。' WHERE id=$1", worker)
	f.fact("SELECT FROM ("+chatCardProjection+") h WHERE reply_to_card_id=$1 AND NOT to_jsonb(h) ? 'reason'", worker)
	f.fact("SELECT FROM task_cards WHERE reply_to_card_id=$1 AND description='设备执行超时。'", worker)
}

func Test671FailureReceipt(t *testing.T) {
	for _, tc := range []struct{ name, code string }{{"timeout", "execution_timeout"}, {"blocked", "device_blocked"}, {"unsafe", "execution_failed"}, {"conclusion", "execution_failed"}, {"windows", "execution_failed"}, {"structured", "agent_auth_expired"}, {"permission", "workspace_permission_denied"}, {"start", "agent_start_failed"}, {"exit", "agent_exit_nonzero"}, {"legacy", "agent_exit_nonzero"}, {"unknown", "execution_failed"}} {
		t.Run(tc.name, func(t *testing.T) {
			f, _, _ := personalFixture(t)
			ctx, a := f.ctx, f.a
			if a.nodes == nil {
				a.nodes = map[string]*nodeConn{}
			}
			connect, closeSocket := reauditSocket(t, a, f.p, "codex")
			ws := connect("fixture")
			defer closeSocket(ws, "fixture")
			exec(ctx, a.db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,'fixture',$2,'codex','Codex',true,true) ON CONFLICT(user_id,node_id,engine) DO UPDATE SET enabled=true,ready=true", f.p.UserID, id())
			out := f.tool(f.sender, "use_action", map[string]any{"action": "cards.send", "input": map[string]string{"to": "device:fixture", "description": "fixture"}}, 202)
			job := readSharedDispatch(t, ws).Job
			frame := map[string]any{"type": "worker_result", "worker_id": job.ID, "status": "failed", "log": "agent exited unsuccessfully (code 7)\nCookie: private\n/Users/private"}
			if tc.name != "legacy" {
				code, reason := tc.code, "private"
				switch tc.name {
				case "unknown":
					code = "/Users/private"
				case "blocked":
					reason = "未找到指定文件"
				case "unsafe":
					code, reason = protocol.DeviceBlocked, "/Users/private"
				}
				frame["failure"] = map[string]any{"code": code, "reason": reason, "suggested_action": "private", "engine": "private", "retryable": true}
				switch tc.name {
				case "exit":
					frame["failure"].(map[string]any)["exit_code"] = 23
				case "conclusion", "windows":
					var exit uint32
					if tc.name == "windows" {
						exit = 0xc0000005
					}
					frame["failure"].(map[string]any)["diagnostics"] = map[string]any{"process_exit_code": exit, "summary_present": true, "terminal_frame_seen": true}
				}
			}
			must(ws.WriteJSON(frame))
			reauditHeartbeat(t, ws)
			list := f.tool(f.sender, "use_action", map[string]any{"action": "tasks.list", "input": map[string]any{"task_id": out["task_id"]}}, 200)
			exec(ctx, a.db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
			wake, _ := f.claim()
			f.fact("SELECT FROM ("+chatCardProjection+") c WHERE id=$1 AND receipt_source='reply' AND description='' AND result_summary IS NULL AND NOT to_jsonb(c) ? 'reason'", wake.ID)
			if channel := map[string]string{"timeout": "timeout", "blocked": "returned", "conclusion": "returned", "windows": "interrupted", "exit": "interrupted", "start": "interrupted", "legacy": "interrupted"}[tc.name]; channel != "" {
				f.fact("SELECT FROM ("+taskActivities+") c WHERE task_id=$2 AND channel_status=$3 GROUP BY task_id HAVING count(*)=2", f.p.UserID, out["task_id"], channel)
			}
			f.fact(`SELECT FROM (`+cardProjection+` WHERE c.id=$4) d JOIN workers w ON w.id=$3
				WHERE d.task_id=$1 AND d.from_kind=$2 AND d.description=w.failure->>'reason' AND length(d.description)>0`,
				out["task_id"], "device", job.ID, wake.ID)
			if wake.WorkerID != job.ID || wake.Kind != "receipt" {
				t.Fatal("wrong receipt")
			}
			var event map[string]any
			must(json.Unmarshal([]byte(strings.Split(wake.Prompt, "\n")[0]), &event))
			for _, value := range []any{event, list} {
				body := string(mustJSON(value))
				if tc.name == "blocked" && !strings.Contains(body, `"reason":"未找到指定文件"`) {
					t.Fatal("blocked reason lost", body)
				}
				if tc.name == "exit" && !strings.Contains(body, `"exit_code":23`) {
					t.Fatal("missing exit code")
				}
				if !strings.Contains(body, `"retryable":false`) || !strings.Contains(body, `"code":"`+tc.code+`"`) || !strings.Contains(body, `"suggested_action":`) || strings.Contains(body, "private") || strings.Contains(wake.Prompt, "private") {
					t.Fatalf("unsafe or incomplete failure: %s", body)
				}
			}
		})
	}
}

func TestWorkerFailureFacts(t *testing.T) {
	f, _, _ := personalFixture(t)
	ctx, db := f.ctx, f.a.db
	connect, closeSocket := reauditSocket(t, f.a, f.p, "codex")
	ws := connect("fixture")
	defer closeSocket(ws, "fixture")
	exec(ctx, db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,'fixture',$2,'codex','Codex',true,true) ON CONFLICT(user_id,node_id,engine) DO UPDATE SET enabled=true,ready=true", f.p.UserID, id())
	params := map[string]any{"to": "device:fixture", "description": "fixture"}
	out := f.action(f.sender, "cards.send", params, 202)
	job := readSharedDispatch(t, ws).Job
	must(ws.WriteJSON(map[string]any{"type": "worker_result", "worker_id": job.ID, "status": "failed", "log": "private", "failure": map[string]any{
		"code": "agent_rate_limited", "exit_code": 17, "reason": "private", "suggested_action": "private", "engine": "private", "retryable": false}}))
	reauditHeartbeat(t, ws)
	// Presentation is independently editable. It must never change the failure.
	exec(ctx, db, `UPDATE workers SET log_summary=E'退出码 7\n[agent_auth_expired] private' WHERE id=$1`, job.ID)
	args := map[string]any{"worker_id": job.ID}
	list := f.direct(f.sender, "list_workers", args, 200)
	other := f.a.createChatSession(ctx, db, f.p, f.bots[0], "Other")
	invisible := f.direct(f.cap(f.p, f.bots[0], other, id()), "list_workers", args, 200)
	if r := invisible["items"].([]any)[0].(map[string]any); r["failure"] != nil || r["log_summary"] != nil {
		t.Fatal("terminal details leaked to another session")
	}
	progress := f.direct(f.sender, "inspect_worker_progress", args, 200)
	tasks := f.action(f.sender, "tasks.list", map[string]any{"task_id": out["task_id"]}, 200)
	exec(ctx, db, "UPDATE bot_sessions SET active_turn_id=NULL,status='idle' WHERE id=$1", f.origin)
	wake, _ := f.claim()
	for key, raw := range map[string]string{"list": string(mustJSON(list)), "progress": string(mustJSON(progress)), "tasks": string(mustJSON(tasks)), "receipt": wake.Prompt} {
		if !strings.Contains(raw, `"code":"agent_rate_limited"`) || !strings.Contains(raw, `"exit_code":17`) || !strings.Contains(raw, `"retryable":true`) || strings.Contains(raw, "private") || strings.Contains(raw, "agent_auth_expired") {
			t.Errorf("%s lost the trusted failure or leaked a diagnostic", key)
		}
	}
	f.fact(`SELECT FROM workers w WHERE w.id=$1 AND w.failure @> '{"code":"agent_rate_limited","retryable":true,"exit_code":17}' AND w.failure::text NOT LIKE '%private%'`, job.ID)
}
