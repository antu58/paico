package main

import (
	"database/sql"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

func (f *collaborationFixture) folderCard(node string, paths []string) input {
	t := f.t
	t.Helper()
	m, next := f.startOwnerTurn("Build the application")
	args := map[string]any{"reason": "Build the application", "paths": paths}
	if node != "" {
		args["node_id"] = node
	}
	tool := protocol.ToolCallPayload{OperationID: digest(id()), Tool: "request_folder_grant", Args: mustJSON(args)}
	var result input
	for attempt := range 3 {
		if attempt == 2 {
			tool.OperationID = digest(id())
		}
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, tool)))
		var response protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &response))
		if !response.OK {
			t.Fatal("request rejected", response.Code)
		}
		var row input
		must(json.Unmarshal(response.Result, &row))
		if row.str("status") != "needs-you" || result != nil && row.str("activity_id") != result.str("activity_id") {
			t.Fatal("unexpected grant replay")
		}
		result = row
	}
	text := "Please confirm."
	must(m.send(hostEnvelope(protocol.TurnFinish, m.Message, protocol.TurnFinishPayload{Seq: 1, Status: "succeeded", Text: &text})))
	next(protocol.TurnCommitted)
	var proposal string
	expected := string(mustJSON(protocol.GrantPaths(paths)))
	must(f.a.db.QueryRow(`SELECT payload_json#>>'{card,workspace_action,proposal_id}' FROM decisions
 WHERE id=$1 AND status='pending' AND revision=1 AND target_id=$2 AND payload_json#>'{card,workspace_action,paths}'=$3::jsonb
 AND payload_json#>'{proposal,args,paths}'=$3::jsonb AND expires_at>now()`, result.str("activity_id"), firstConfigured(node, "fixture-host"), expected).Scan(&proposal))
	return input{"activity_id": result["activity_id"], "task_id": result["task_id"], "proposal_id": mustJSON(proposal), "choice": mustJSON("confirm"), "expected_version": mustJSON(1)}
}

func (f *collaborationFixture) answerFolderCard(body input, want int) string {
	f.t.Helper()
	return workspaceHTTP(f.t, f, f.a.answerWorkspaceActionHTTP, "POST", f.origin, "", string(mustJSON(body)), want).Body.String()
}

func (f *collaborationFixture) folderReceipt(body input, expected string) {
	f.t.Helper()
	j := f.a.collaborationDispatcher().claim(f.ctx)
	if j == nil || j.Kind != "receipt" || j.Session != f.origin || j.Collaboration != body.str("activity_id") || !strings.Contains(j.Prompt, expected) || !strings.Contains(j.Prompt, handoffStart) {
		f.t.Fatalf("wrong grant receipt: %+v", j)
	}
	wake, _, finish := f.a.startTestCard(f.t, j)
	if slices.Contains(wake.AllowedTools, "request_folder_grant") || !slices.Contains(wake.AllowedTools, "dispatch_worker") {
		f.t.Fatal("receipt grant escalation or lost dispatch")
	}
	finish("ok")
}

func TestWorkingFolderGrantHome(t *testing.T) {
	f := newCollaborationFixture(t)
	exec(f.ctx, f.a.db, `UPDATE agent_nodes SET metrics=metrics||'{"user_home":"/Users/demo","working_folders":["/Users/demo/Downloads/Allowed"]}'::jsonb WHERE id='fixture-host'`)
	for _, p := range []actor{f.p, {UserID: f.p.UserID, Subject: "other"}} {
		if rows := string(f.a.lookupNodes(f.ctx, f.a.db, p, false, p.Subject != f.p.Subject)); strings.Contains(rows, "/Users/demo") {
			t.Fatal("non-owner or background lookup leaked workspace")
		}
	}
	m, next := f.startOwnerTurn("Check my desktop")
	var d protocol.TurnStartPayload
	must(json.Unmarshal(m.Payload, &d))
	if !strings.Contains(string(d.Input), "/Users/demo/Downloads/Allowed") || !strings.Contains(string(d.Input), `"user_home":"/Users/demo"`) || !slices.Contains(d.AllowedTools, "request_folder_grant") {
		t.Error("missing direct owner workspace contract")
	}
	invoke := func(name string, args any) protocol.ToolResultPayload {
		must(m.send(hostEnvelope(protocol.HostToolCall, m.Message, protocol.ToolCallPayload{Tool: name, OperationID: digest(id()), Args: mustJSON(args)})))
		var r protocol.ToolResultPayload
		must(json.Unmarshal(next(protocol.HostToolResult).Payload, &r))
		return r
	}
	if r := invoke("lookup_nodes", map[string]any{}); !r.OK || !strings.Contains(string(r.Result), "/Users/demo/Downloads/Allowed") || !strings.Contains(string(r.Result), `"user_home":"/Users/demo"`) {
		t.Error("owner lookup missing home or roots")
	}
	for _, tc := range []struct{ target, task, want string }{
		{"~/Desktop/Project", "inspect", "/Users/demo/Desktop/Project"},
		{"/Users/demo/Desktop", "inspect", "/Users/demo/Desktop"},
		{"~/Downloads/AllowedSibling", "inspect", "/Users/demo/Downloads/AllowedSibling"},
		{"~/Downloads/Allowed", "check ~/Desktop/Project", "/Users/demo/Desktop/Project"},
		{"", "check ~/Desktop/Project", "/Users/demo/Desktop/Project"},
		{"", "check /Users/demo/Desktop", "/Users/demo/Desktop"},
	} {
		r := invoke("dispatch_worker", map[string]string{"node_id": "fixture-host", "local_path": tc.target, "task": tc.task})
		var failure input
		if r.OK || r.Code != "folder_grant_required" || json.Unmarshal(r.Result, &failure) != nil || failure.str("local_path") != tc.want || failure.str("node_id") != "fixture-host" || failure.str("action") != "request_folder_grant" {
			t.Errorf("unactionable directory rejection for %q: %+v", tc.target, r)
		}
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM workers WHERE session_id=$1)", f.origin)
	if r := invoke("dispatch_worker", map[string]string{"node_id": "fixture-host", "task": "inspect ~/Downloads/Allowed/Sub"}); r.OK || r.Code != "invalid_directory" {
		t.Error("task text must not select a directory")
	}
	if r := invoke("dispatch_worker", map[string]string{"node_id": "fixture-host", "local_path": "~/Downloads/Allowed/Sub", "task": "inspect ~/Downloads/Allowed/Sub/file"}); !r.OK {
		t.Fatal("authorized descendant rejected", r.Code)
	}
	f.fact("SELECT FROM workers WHERE session_id=$1 AND local_path='/Users/demo/Downloads/Allowed/Sub'", f.origin)
	r := invoke("request_folder_grant", map[string]any{"paths": []string{"~/Desktop"}, "reason": "Check desktop"})
	if !r.OK {
		t.Fatal(r.Code)
	}
	f.fact(`SELECT FROM decisions WHERE session_id=$1 AND status='pending' AND payload_json#>>'{card,workspace_action,paths,0}'='/Users/demo/Desktop' AND payload_json#>>'{proposal,args,paths,0}'='/Users/demo/Desktop'`, f.origin)
}

func TestWorkingFolderGrantDecision(t *testing.T) {
	f := newCollaborationFixture(t)
	a, ctx := f.a, f.ctx
	use := func(node string, paths []string, status int) {
		f.tool(f.sender, "use_action", map[string]any{"action": "working_folders.request_grant", "input": map[string]any{"node_id": node, "paths": paths, "reason": "build"}}, status)
	}
	for _, origin := range []string{originIM, originWebhook, originSchedule, originOwner} {
		workspaceCapability(f, f.sender, origin, "continuation", true)
		use("fixture-host", []string{"/src/a"}, 403)
	}
	workspaceCapability(f, f.sender, originOwner, "direct", false)
	use("fixture-host", []string{"/src/a"}, 403) // no actual owner input
	exec(ctx, a.db, `INSERT INTO session_messages(id,session_id,turn_id,role,content,queue_input) VALUES($1,$2,$3,'user','build','{"owner_workbench":true}')`, id(), f.origin, f.turn)
	guest := f.p
	guest.Subject = id()
	f.tool(f.cap(guest, f.bots[0], f.origin, f.turn), "use_action", map[string]any{"action": "working_folders.request_grant", "input": map[string]any{"paths": []string{"/src/a"}, "reason": "build"}}, 403)
	exec(ctx, a.db, `UPDATE agent_nodes SET metrics=coalesce(metrics,'{}')||'{"user_home":"/data/people/me"}'::jsonb WHERE id='fixture-host'`)
	for _, path := range []string{"", "relative", "/etc/keys", "/home/me/.ssh", "/src/../src/a", "/", "~", "~/.", "/data/people", "~/.codex", "~/Desktop/../.ssh"} {
		use("fixture-host", []string{"/src/a", path}, 400)
	}
	for _, node := range []string{"cloud", "unknown"} {
		use(node, []string{"/src/a"}, 403)
	}
	f.fact("SELECT WHERE NOT EXISTS(SELECT FROM decisions WHERE session_id=$1)", f.origin)
	body := f.folderCard("", []string{"/src/a", "/src/a/", "/src/b", "/src/c"})
	body["expected_version"] = mustJSON(2)
	f.answerFolderCard(body, 409)
	delete(body, "expected_version")
	if !strings.Contains(f.answerFolderCard(body, 409), "FOLDER_GRANT_CLIENT_UPDATE") {
		t.Fatal("blind confirmation accepted")
	}
	body["choice"] = mustJSON("cancel")
	f.answerFolderCard(body, 200)
	body["choice"] = mustJSON("confirm")
	f.answerFolderCard(body, 409)
	f.fact("SELECT FROM decisions WHERE id=$1 AND status='declined' AND revision=2", body.str("activity_id"))
	f.folderReceipt(body, "declined")
	body = f.folderCard("", []string{"/src/a"})
	exec(ctx, a.db, "UPDATE agent_nodes SET online=false WHERE id='fixture-host'")
	if !strings.Contains(f.answerFolderCard(body, 409), "FOLDER_GRANT_OFFLINE") {
		t.Fatal("offline not reported")
	}
	f.fact("SELECT FROM decisions WHERE id=$1 AND status='pending'", body.str("activity_id"))
	tx(ctx, a.db, func(tx *sql.Tx) {
		settleDecision(ctx, tx, f.p.UserID, f.origin, body.str("activity_id"), "revoked", nil)
	})
	f.answerFolderCard(body, 409)
	key, proposal := id(), id()
	tx(ctx, a.db, func(tx *sql.Tx) {
		fixtureDecision(ctx, tx, f.p.UserID, f.origin, key, map[string]any{"kind": "workspace-action", "target_kind": "working-folder-grant", "expires_at": time.Now().Add(-time.Minute)}, workspaceAction{ID: proposal, Action: folderGrantAction, Target: "fixture-host"})
	})
	var task string
	must(a.db.QueryRow("SELECT task_id FROM decisions WHERE id=$1", key).Scan(&task))
	body["task_id"], body["proposal_id"], body["activity_id"] = mustJSON(task), mustJSON(proposal), mustJSON(key)
	if strings.Contains(f.answerFolderCard(body, 409), "FOLDER_GRANT_OFFLINE") {
		t.Fatal("expiry ignored")
	}
	a.expireAdmissions(ctx)
	f.fact("SELECT FROM decisions WHERE id=$1 AND status='expired'", key)
}
