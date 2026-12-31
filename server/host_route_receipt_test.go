package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"log"
	"strings"
	"testing"

	"github.com/antu58/paico/packages/protocol"
)

func TestHostTurnVersionConflict(t *testing.T) {
	f := newCollaborationFixture(t)
	task := id()
	exec(f.ctx, f.a.db, `INSERT INTO items(user_id,id,title,bot_id,session_id,status) VALUES($1,$2,'owner task',$3,$4,'doing')`, f.p.UserID, task, f.bots[0], f.origin)
	m, next := f.startOwnerTurn("update task")
	args := map[string]any{"task_id": task, "expected_version": 2, "title": "changed"}
	must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "update_task", OperationID: digest(id()), Args: mustJSON(args)})))
	var out protocol.ToolResultPayload
	must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
	if out.OK || out.Code != "VERSION_CONFLICT" || !strings.Contains(string(out.Result), `"current_version":1`) {
		t.Fatal(out.Code, string(out.Result))
	}
}

func TestHostTaskModes(t *testing.T) {
	f := newCollaborationFixture(t)
	m, next := f.startOwnerTurn("tasks")
	for _, tc := range []struct{ args, want, deny string }{
		{`{"limit":1}`, "task_id", "cursor"},
		{`{"overview":true,"status":"doing"}`, "cursor", "task_id"},
		{`{"pai_id":"` + f.bots[0] + `"}`, "", ""},
	} {
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "list_tasks", OperationID: digest(id()), Args: json.RawMessage(tc.args)})))
		var out protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
		raw := string(out.Result)
		if out.OK != (tc.want == "") || !out.OK && (out.Code != "invalid_arguments" || !strings.Contains(raw, tc.want) || !strings.Contains(raw, "pai_id") || strings.Contains(raw, tc.deny)) {
			t.Fatal("incorrect task mode guidance", out.Code)
		}
	}
}

func TestHostDispatchConflict(t *testing.T) {
	f := newCollaborationFixture(t)
	ctx, db, bot := f.ctx, f.a.db, f.bots[0]
	runtimeDeviceDispatcher(t, f)
	m, next := f.startOwnerTurn("retry device work")
	invoke := func(task, path string) protocol.ToolResultPayload {
		args := map[string]string{"to": "device:test-device", "description": "private-body", "task_id": task}
		if path != "" {
			args["local_path"] = path
		}
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "dispatch_worker", OperationID: digest(id()), Args: mustJSON(args)})))
		var out protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
		return out
	}
	create := func(status string) string {
		task := id()
		exec(ctx, db, "INSERT INTO items(user_id,id,title,bot_id,session_id,status) VALUES($1,$2,'fixture',$3,$4,$5)", f.p.UserID, task, bot, f.origin, status)
		return task
	}
	for _, tc := range []struct{ status, reason, hint string }{
		{"done", "task_closed", "omit task_id"},
		{"canceled", "task_closed", "omit task_id"},
		{"planned", "task_not_started", "start"},
		{"needs-you", "pending_owner_decision", "owner"},
		{"blocked", "active_worker_exists", "wait"},
		{"blocked", "pending_owner_decision", "owner"},
	} {
		t.Run(tc.status+"/"+tc.reason, func(t *testing.T) {
			task := create(tc.status)
			if tc.reason == "active_worker_exists" {
				f.workerOnTask(f.origin, bot, "test-device", "running", task)
			} else if tc.status == "blocked" {
				tx(ctx, db, func(t *sql.Tx) { f.a.askTask(ctx, t, f.p.UserID, task, f.origin, "confirm?", nil) })
			}
			var logs bytes.Buffer
			out := func() protocol.ToolResultPayload {
				defer log.SetOutput(log.Writer())
				log.SetOutput(&logs)
				return invoke(task, "")
			}()
			var detail struct{ Reason, Message string }
			if out.OK || out.Code != "conflict" || json.Unmarshal(out.Result, &detail) != nil || detail.Reason != tc.reason ||
				!strings.Contains(detail.Message, tc.status) || !strings.Contains(detail.Message, tc.hint) {
				t.Fatalf("conflict: %s %s", out.Code, out.Result)
			}
			line := logs.String()
			if !strings.Contains(line, "tool=dispatch_worker explicit_device=true code=conflict reason="+tc.reason) ||
				strings.Contains(line, "private-body") || strings.Contains(line, task) || strings.Contains(line, detail.Message) {
				t.Fatal("missing or unsafe dispatch log")
			}
			f.fact("SELECT FROM items WHERE id=$1 AND status=$2 AND version=1 AND NOT EXISTS(SELECT FROM workers WHERE task_id=$1 AND status='queued')", task, tc.status)
		})
	}

	task := create("doing")
	failed := f.workerOnTask(f.origin, bot, "test-device", "failed", task)
	exec(ctx, db, "INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,event_type) VALUES($1,$2,1,$3,'system','dispatch.auto')", f.p.UserID, task, failed)
	f.a.recoverDispatchTasks(ctx)
	f.fact("SELECT FROM items WHERE id=$1 AND status='doing' AND version=1", task)
	// A preexisting blocked task can still be retried, without rewriting it at recovery.
	exec(ctx, db, "UPDATE items SET status='blocked' WHERE id=$1", task)
	f.fact("SELECT FROM items WHERE id=$1 AND status='blocked' AND version=2", task)
	if out := invoke(task, "relative"); out.Code != "invalid_directory" {
		t.Fatal(out.Code)
	}
	f.fact("SELECT FROM items WHERE id=$1 AND status='blocked' AND version=2", task)
	if out := invoke(task, ""); !out.OK {
		t.Fatal(out.Code, string(out.Result))
	}
	f.fact("SELECT FROM items WHERE id=$1 AND status='doing' AND version=3 AND epoch=1", task)
	f.fact("SELECT FROM workers WHERE task_id=$1 AND status='queued' AND task_epoch=1 HAVING count(*)=1", task)
	f.fact("SELECT FROM task_events WHERE task_id=$1 AND event_type='dispatch.auto'", task)
	f.fact("SELECT FROM task_events WHERE task_id=$1 AND event_type='task.doing' AND actor_kind='pai' AND actor_id=$2 HAVING count(*)=1", task, bot)
	f.fact("SELECT FROM event_outbox o JOIN task_events e ON e.xmin=o.xmin AND e.task_id=o.resource_id WHERE o.type='task.updated' AND o.resource_id=$1 AND e.event_type='task.doing'", task)
}

func TestHostDispatchRoute(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx, user := f.a, f.ctx, f.p.UserID
	runtimeDeviceDispatcher(t, f)
	for _, node := range []string{"other", "legacy"} {
		connect, disconnect := nativeSocket(t, a, f.p, "codex", node != "legacy")
		ws := connect(node)
		t.Cleanup(func() { disconnect(ws, node) })
		exec(ctx, a.db, "INSERT INTO node_agents(user_id,node_id,id,engine,name,enabled,ready) VALUES($1,$2,$3,'codex','Codex',true,true) ON CONFLICT(user_id,node_id,engine) DO UPDATE SET enabled=true,ready=true", user, node, id())
	}
	exec(ctx, a.db, "UPDATE agent_nodes SET supports_agents=false WHERE user_id=$1 AND id='fixture-host'", user)
	m, next := f.startOwnerTurn("read probe")
	invoke := func(to string) protocol.ToolResultPayload {
		args := map[string]string{"to": to, "description": "read probe"}
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: "dispatch_worker", OperationID: digest(id()), Args: mustJSON(args)})))
		var out protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &out))
		return out
	}
	out := invoke("device")
	var choice struct {
		Candidates []map[string]string
		Action     string `json:"suggested_action"`
	}
	if out.OK || out.Code != "select_node" || json.Unmarshal(out.Result, &choice) != nil || len(choice.Candidates) != 2 || !strings.Contains(choice.Action, "device:<node_id>") {
		t.Fatalf("choice: %s %s", out.Code, out.Result)
	}
	want := map[string]string{"test-device": "My laptop", "other": "Device"}
	for _, n := range choice.Candidates {
		if len(n) != 2 || n["name"] == "" || n["name"] != want[n["node_id"]] {
			t.Fatal(n)
		}
		delete(want, n["node_id"])
	}
	if out := invoke("device:Device"); out.Code != "conflict" || !strings.Contains(string(out.Result), "ambiguous_device") {
		t.Fatal(out.Code, string(out.Result))
	}
	for to, code := range map[string]string{"device:wrong": "permission_denied", "device:legacy": "device_update_required"} {
		if out := invoke(to); out.OK || out.Code != code {
			t.Fatal(to, out.Code)
		}
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers) AND NOT EXISTS(SELECT FROM items) AND NOT EXISTS(SELECT FROM task_cards)")
	for _, to := range []string{"device:test-device", "device:My laptop"} {
		if out := invoke(to); !out.OK {
			t.Fatal(to, out.Code)
		}
	}
	f.fact("SELECT FROM workers WHERE node_id='test-device' HAVING count(*)=2")
}

func TestDelegateReturnsQuestionsUpstream(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	job, _ := f.claim()
	data, token, finish := f.a.startTestCard(t, job)
	for _, tool := range data.AllowedTools {
		if tool == "ask_task" {
			t.Fatal("delegate can bypass requesting Pai")
		}
	}
	f.action(token, "cards.send", map[string]any{"to": "owner", "description": "Which file?"}, 403)
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE status='pending')")
	finish("Which file?")
}

func TestReceiptAfterTaskDone(t *testing.T) {
	f := newCollaborationFixture(t)
	f.send(f.sender, f.bots[1], nil, 202)
	req, _ := f.claim()
	f.a.collaborationDispatcher().saveOutcome(req, chatModelReply{Text: "reviewed"}, nil)
	f.fact("SELECT FROM task_cards WHERE task_id=$1 AND kind='receipt' AND status='pending'", req.Task)
	f.tool(f.sender, "update_task", map[string]any{"task_id": req.Task, "expected_version": 1, "status": "done"}, 200)
	f.idle()
	r, _ := f.claim()
	data, _, finish := f.a.startTestCard(t, r)
	defer finish("ok")
	var input struct {
		Tasks []struct {
			ID      string `json:"task_id"`
			Status  string
			Version int
			Recent  []struct{ Event, Actor string }
		} `json:"receipt_tasks"`
	}
	must(json.Unmarshal(data.Input, &input))
	if len(input.Tasks) != 1 {
		t.Fatal("missing current task at wake")
	}
	task := input.Tasks[0]
	if task.ID != req.Task || task.Status != "done" || task.Version != 2 || len(task.Recent) == 0 || task.Recent[0].Event != "task.done" || task.Recent[0].Actor != "pai" {
		t.Fatal("missing foreground close evidence", task)
	}
}

func TestHostReceiptTask(t *testing.T) {
	for _, when := range []string{"receipt", "followup", "idle", "choice"} {
		t.Run(when, func(t *testing.T) {
			f := newCollaborationFixture(t)
			m, next := f.startOwnerTurn("核对后让我选，再结项")
			// Commit on the last available tool call; the adapter must still finish.
			auditHost(t, m, next, `
 if(results.length<7)return call("tasks.list",{current_session_only:true})
 if(results.length===7)return call("cards.send",{to:"pai:B",description:"17 + 25"})`, make([]string, 9)...)
			j, _ := f.claim()
			d := f.a.collaborationDispatcher()
			if !d.saveOutcome(j, chatModelReply{Text: "42"}, nil) {
				t.Fatal("peer result")
			}
			r, _ := f.claim()
			f.fact("SELECT FROM task_cards WHERE task_id=$1 AND kind='receipt' HAVING count(*)=1", j.Task)
			f.fact("SELECT FROM items WHERE id=$1 AND status='doing' AND version=1", j.Task)
			d.runJob(f.ctx, r)
			m = next(protocol.TurnStart)
			version := 2
			source := `input.owner_request==="核对后让我选，再结项" && JSON.parse(input.message.split("\n").at(-2))`
			if when == "choice" {
				auditHost(t, m, next, `const task=`+source+`;
 if(!results.length && task)return call("cards.send",{to:"owner",task_id:task.task_id,description:"选哪个？",options:["A","B"]})`, "")
				var q string
				must(f.a.db.QueryRow("SELECT id FROM decisions WHERE task_id=$1 AND status='pending'", j.Task).Scan(&q))
				f.fact("SELECT WHERE NOT EXISTS(SELECT FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='assistant' AND btrim(content)<>'' AND id<>$3)", f.origin, r.Turn, q)
				api := foregroundTestAPI{t, f.a, f.p, f.bots[0], f.origin}
				answer := map[string]string{"task_id": j.Task, "question_id": q, "activity_id": q, "worker_id": q, "option_id": "choice-1"}
				api.call(f.a.answerWorkerDecision, "POST", f.origin, string(mustJSON(answer)), "", 200)
				owner, _ := f.claim()
				d.runJob(f.ctx, owner)
				m = next(protocol.TurnStart)
				version = 4 // needs-you → doing → done
			}
			if when == "followup" || when == "idle" {
				auditHost(t, m, next, "")
				f.a.recoverDispatchTasks(f.ctx)
				f.fact("SELECT FROM items WHERE id=$1 AND status='doing' AND version=1", j.Task)
				if when == "idle" {
					topicTest{f}.longExchanges()
					topicTest{f}.longExchanges()
					exec(f.ctx, f.a.db, "UPDATE session_messages SET created_at=now()-interval '5 hours' WHERE session_id=$1", f.origin)
				}
				m, next = f.startOwnerTurn("close this task")
				if when == "idle" && !bytes.Contains(m.Payload, []byte(`"role":"summary"`)) {
					t.Fatal("missing idle compaction")
				}
				source = `input.receipt_tasks?.length===1 && input.receipt_tasks[0]`
			}
			auditHost(t, m, next, `const task=`+source+`;
   if(!results.length && task?.status==="doing" && task.task_code?.startsWith("T-") && task.version>0)
    return call("tasks.update",{task_id:task.task_id,expected_version:task.version,status:"done"})`, "")
			f.fact("SELECT FROM items WHERE id=$1 AND status='done' AND version=$2", j.Task, version)
		})
	}
}
