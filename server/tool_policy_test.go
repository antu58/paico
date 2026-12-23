package main

import (
	"context"
	"slices"
	"testing"
)

// Exercise write tools with the same live owner lease as a real conversation.
func testOwnerToolTurn(ctx context.Context, a *app, p actor, bot string) callContext {
	session, turn := a.createChatSession(ctx, a.db, p, bot, "Tool test"), id()
	exec(ctx, a.db, "UPDATE bot_sessions SET status='running',active_turn_id=$2 WHERE id=$1", session, turn)
	return callContext{Actor: p, Bot: bot, Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: session, Turn: turn, Until: p.Expires}
}

func TestToolGrantCeiling(t *testing.T) {
	for _, tc := range []struct {
		name        string
		call        callContext
		allow, deny []string
	}{
		{"direct", callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: id(), Turn: id()},
			[]string{"save_memory", "create_project_task", "search_workspace", "create_pai", "trigger_update", "mount_skill", "create_mcp_server"}, []string{"remember_fact", "update_item", "forward_to_session", "list_workers", "update_collaboration_progress", "rename_device"}},
		{"owner continuation", callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "continuation", Collaboration: true, Session: id(), Turn: id()}, []string{"list_mcp_actions"}, nil},
		{"trusted IM", callContext{Permission: "plain_chat", RootOrigin: originIM, WorkspaceWriteMode: "ingress", IngressID: id(), TrustMode: fullTrust, Session: id(), Turn: id()}, nil, nil},
		{"stateless", callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct"},
			nil, []string{"dispatch_worker", "rename_device", "mount_skill", "save_memory", "create_schedule", "trigger_update"}},
		{"forwarded", callContext{Permission: "plain_chat", RootOrigin: originIM, Collaboration: true, Session: id(), Turn: id()},
			nil, []string{"list_project_tasks", "lookup_projects", "lookup_bots", "create_pai", "save_memory", "update_project_task", "search_workspace", "mount_skill"}},
		{"unadmitted owner root", callContext{Permission: "plain_chat", RootOrigin: originOwner, Session: id(), Turn: id()},
			nil, []string{"search_workspace", "save_memory", "read_memory_index", "dispatch_worker", "save_secret", "export_secret_card"}},
		{"shared project", callContext{Permission: "read_only", Project: id(), RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: id(), Turn: id()},
			[]string{"lookup_projects", "list_project_tasks"}, []string{"read_memory_index", "save_memory", "save_secret", "export_secret_card", "update_project", "dispatch_worker", "send_to_bot"}},
		{"webhook", callContext{Permission: "plain_chat", External: true, RootOrigin: originWebhook},
			nil, []string{"request_external_admission", "dispatch_worker", "send_to_bot", "read_memory_index", "update_project_task", "trigger_update"}},
		{"upkeep", callContext{Permission: "memory_upkeep", Turn: id()},
			[]string{"remember_fact", "forget_fact"}, []string{"update_session_title", "save_memory", "create_skill"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{"has_connectors": true, "memory_audience": originOwner, "owner_memory_write": true, "search_restricted": false}
			c := tc.call
			c.issueTools(payload)
			names := payload["allowed_tools"].([]string)
			for backend := range hostActions {
				if slices.Contains(names, backend) != (tc.name == "direct") {
					t.Errorf("unexpected extension policy: %s", backend)
				}
			}
			for _, name := range tc.allow {
				if !slices.Contains(names, name) {
					t.Errorf("missing %s", name)
				}
			}
			for _, name := range tc.deny {
				if slices.Contains(names, name) {
					t.Errorf("unexpected %s", name)
				}
			}
			slices.Sort(names)
			if len(slices.Compact(names)) != len(names) {
				t.Fatal("duplicate operation")
			}
		})
	}
}
