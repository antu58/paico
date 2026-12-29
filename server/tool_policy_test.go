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

func TestToolPolicyHostProjection(t *testing.T) {
	// Include conditional grants even when their facts are false in this turn.
	grants := map[string]bool{}
	for _, rule := range policyMatrix(callContext{}, toolFacts{}) {
		for _, backend := range rule.names {
			grants[backend] = true
		}
	}
	// Collaboration history is a Core query, not a public card action.
	delete(grants, "list_collaborations")
	projected := map[string]bool{}
	check := func(name, backend string) {
		projected[backend] = true
		if !grants[backend] {
			t.Errorf("%s has no policy grant for %s", name, backend)
		}
		switch backend {
		case "web_search", "fetch_content", "read_memory_index", "remember_fact", "forget_fact", "list_mcp_actions", "call_mcp_tool",
			"lookup_nodes", "lookup_bots", "list_tasks", "create_pai", "delete_pai":
			// Native routes do not use the generic action envelope.
		default:
			if hostActions[backend] != name && bridgeActions[backend] != name {
				t.Errorf("%s: no Host callback mapping for %s", name, backend)
			}
		}
	}
	for name, op := range actionCatalog {
		if len(op.Targets) == 0 {
			check(name, op.Backend)
		}
		for _, target := range op.Targets {
			check(name, target.Backend)
		}
	}
	for backend := range grants {
		if !projected[backend] {
			t.Errorf("no catalog action for %s", backend)
		}
	}
}

func TestToolGrantCeiling(t *testing.T) {
	unknown := callContext{Permission: "plain_chat", RootOrigin: "restricted", Session: id(), Turn: id()}
	admitWorkspaceOrigin(t.Context(), nil, &unknown)
	if unknown.pass().bound || unknown.origin() == originOwner {
		t.Fatal("unknown origin fell back to owner")
	}
	for _, tc := range []struct {
		name        string
		call        callContext
		allow, deny []string
	}{
		{"direct", callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct", Session: id(), Turn: id()},
			[]string{"list_topics", "read_topic", "send_topic", "manage_topics", "suggest_topic_split", "remember_fact", "forget_fact", "create_task", "search_workspace", "propose_transfer", "create_pai", "delete_pai", "update_self_profile", "trigger_update", "mount_skill", "create_mcp_server", "list_workers", "inspect_worker_progress", "steer_worker", "cancel_worker"}, []string{"update_item", "forward_to_session", "update_collaboration_progress", "rename_device"}},
		{"owner continuation", callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "continuation", Collaboration: true, Session: id(), Turn: id()}, []string{"list_mcp_actions"}, nil},
		{"trusted IM", callContext{Permission: "plain_chat", RootOrigin: originIM, WorkspaceWriteMode: "ingress", IngressID: id(), TrustMode: fullTrust, Session: id(), Turn: id()}, nil, nil},
		{"stateless", callContext{Permission: "plain_chat", RootOrigin: originOwner, WorkspaceWriteMode: "direct"},
			nil, []string{"dispatch_worker", "rename_device", "mount_skill", "remember_fact", "forget_fact", "create_schedule", "trigger_update"}},
		{"forwarded", callContext{Permission: "plain_chat", RootOrigin: originIM, Collaboration: true, Session: id(), Turn: id()},
			nil, []string{"list_tasks", "lookup_bots", "create_pai", "delete_pai", "remember_fact", "forget_fact", "update_task", "search_workspace", "mount_skill"}},
		{"unadmitted owner root", callContext{Permission: "plain_chat", RootOrigin: originOwner, Session: id(), Turn: id()},
			nil, []string{"search_workspace", "remember_fact", "forget_fact", "read_memory_index", "dispatch_worker", "save_secret", "export_secret_card"}},
		{"unknown scope", callContext{Permission: "full", RootOrigin: originOwner, WorkspaceWriteMode: "restricted"},
			nil, []string{"lookup_bots", "list_tasks", "read_memory_index", "dispatch_worker"}},
		{"unknown restricted origin", callContext{Permission: "full", RootOrigin: "restricted", WorkspaceWriteMode: "direct", Session: id(), Turn: id()},
			nil, []string{"lookup_bots", "list_tasks", "read_memory_index", "remember_fact", "forget_fact", "save_secret", "export_secret_card", "dispatch_worker", "send_to_bot"}},
		{"webhook", callContext{Permission: "plain_chat", External: true, RootOrigin: originWebhook},
			nil, []string{"dispatch_worker", "send_to_bot", "read_memory_index", "update_task", "trigger_update"}},
		{"upkeep", callContext{Permission: "memory_upkeep", Turn: id()},
			[]string{"remember_fact", "forget_fact"}, []string{"save_memory", "create_skill"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			payload := map[string]any{"has_connectors": true, "is_main": true, "internal_chat": true, "search_restricted": false}
			c := tc.call
			c.issueTools(payload)
			names := payload["allowed_tools"].([]string)
			for backend := range hostActions {
				if slices.Contains(names, backend) != (tc.name == "direct" || tc.name == "owner continuation" && backend == "list_secrets") {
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
			if tc.name == "upkeep" && !slices.Equal(names, []string{"forget_fact", "read_memory_index", "remember_fact"}) {
				t.Fatal("unexpected upkeep grant", names)
			}
			if len(slices.Compact(names)) != len(names) {
				t.Fatal("duplicate operation")
			}
		})
	}
}

func TestPiWebPolicy(t *testing.T) {
	for _, tc := range []struct {
		origin, mode       string
		scheduled, allowed bool
	}{
		{originOwner, "direct", false, true}, {originSchedule, "continuation", true, true},
		{originSchedule, "", true, false}, {originIM, "ingress", false, false}, {originWebhook, "direct", false, false}, {originMemory, "", false, false},
	} {
		c := callContext{Permission: "plain_chat", Session: id(), Turn: id(), RootOrigin: tc.origin, WorkspaceWriteMode: tc.mode, Scheduled: tc.scheduled}
		for _, ready := range []bool{true, false} {
			hints := map[string]any{"pi_web_access": ready}
			c.issueTools(hints)
			for _, name := range []string{"web_search", "fetch_content"} {
				if slices.Contains(hints["allowed_tools"].([]string), name) != (tc.allowed && ready) {
					t.Errorf("%s ready=%v %s", tc.origin, ready, name)
				}
			}
		}
	}
}
