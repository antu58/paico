package main

import (
	"encoding/json"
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

func TestHostReceiptTask(t *testing.T) {
	for _, when := range []string{"receipt", "followup"} {
		t.Run(when, func(t *testing.T) {
			f := newCollaborationFixture(t)
			m, next := f.startOwnerTurn("17 + 25")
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
			source := `JSON.parse(input.message.split("\n")[0])`
			if when == "followup" {
				auditHost(t, m, next, "")
				f.a.recoverDispatchTasks(f.ctx)
				f.fact("SELECT FROM items WHERE id=$1 AND status='doing' AND version=1", j.Task)
				m, next = f.startOwnerTurn("close this task")
				source = `input.receipt_tasks?.length===1 && input.receipt_tasks[0]`
			}
			auditHost(t, m, next, `const task=`+source+`;
   if(!results.length && task?.status==="doing" && task.task_code?.startsWith("T-") && task.version===1)
    return call("tasks.update",{task_id:task.task_id,expected_version:task.version,status:"done"})`, "")
			f.fact("SELECT FROM items WHERE id=$1 AND status='done' AND version=2", j.Task)
		})
	}
}
