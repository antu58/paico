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
	for _, path := range []string{"", "relative", "/etc/keys", "/home/me/.ssh", "/src/../src/a", "/"} {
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
