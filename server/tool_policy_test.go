package main

import (
	"slices"
	"testing"
)

func TestToolGrantCeiling(t *testing.T) {
	for _, tc := range []struct {
		name        string
		call        callContext
		allow, deny []string
	}{
		{"direct", callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: id(), Turn: id()},
			[]string{"create_pai", "save_memory", "create_project_task", "search_workspace"}, []string{"remember_fact", "update_item"}},
		{"forwarded", callContext{Permission: "plain_chat", RootOrigin: originIM, Collaboration: true, Session: id(), Turn: id()},
			[]string{"list_recommended_skills"}, []string{"list_project_tasks", "lookup_projects", "lookup_bots", "create_pai", "save_memory", "update_project_task", "search_workspace", "mount_skill"}},
		{"webhook", callContext{Permission: "plain_chat", External: true, Webhook: webhookTurn{ID: id(), Permission: "analyze_only"}},
			[]string{"webhook_needs_attention"}, []string{"dispatch_worker", "send_to_bot", "read_memory_topic", "update_project_task"}},
		{"upkeep", callContext{Permission: "memory_upkeep", Turn: id(), ReceiptSaveOnly: true},
			[]string{"remember_fact"}, []string{"update_session_title", "forget_fact", "save_memory", "create_skill"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{"is_secretary": true, "has_connectors": true, "memory_audience": originOwner, "owner_memory_write": true, "search_restricted": false}
			c := tc.call
			c.issueTools(payload)
			names := payload["allowed_tools"].([]string)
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
