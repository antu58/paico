package main

import (
	"context"
	"slices"
)

// Snapshot volatile facts at issue time. A callback can lose, not gain, tools.
type toolFacts struct {
	secretary, connectors, received, save bool
}

type toolRule struct {
	allowed, workspaceWrite bool
	names                   []string
}

// Names are Core operations, not the grouped MCP display names.
func policyMatrix(c callContext, f toolFacts) []toolRule {
	p := c.pass()
	rules := []toolRule{
		{p.audience != externalMemoryAudience, false, []string{"list_memory_topics", "read_memory_topic", "read_memory_index"}},
		{f.save && (p.internal || p.original), false, []string{"save_memory"}},
		{p.original, true, []string{"save_secret", "export_secret_card"}},
		{p.execute, false, []string{"list_secrets"}},
		{p.execute, true, []string{"dispatch_worker"}},
		{p.execute, false, []string{"send_to_bot", "update_project_task"}},
		{p.mode != "none", true, []string{"ask_project_task"}},
		{p.workspace || p.execute, false, []string{"lookup_nodes"}},
		{p.workspace || p.execute || p.shared, false, []string{"lookup_bots"}},
		{p.workspace || p.shared, false, []string{"lookup_projects", "list_project_tasks"}},
		{p.internal, true, []string{"update_project"}},
		{p.internal, false, []string{"list_collaborations", "create_project_task"}},
		{p.internal && f.received, false, []string{"reply_collaboration"}},
		{p.internal && f.connectors, false, []string{"list_connectors", "send_connector_message"}},
		{p.shared || c.Permission == "plain_chat" && p.connector, false, []string{"request_external_admission"}},
		{p.internal || p.shared, false, []string{"list_schedules"}},
		{p.direct, true, []string{"create_project", "create_schedule", "update_schedule", "delete_schedule"}},
		{p.direct, false, []string{"search_workspace"}},
		{p.upkeep, false, []string{"remember_fact", "forget_fact", "demote_fact"}},
		{p.upkeep && len(c.MemoryTitleSessions) > 0, false, []string{"update_session_title"}},
	}
	if c.Tools != nil || c.IngressID != "" {
		return rules
	}
	// Legacy in-process operations are never issued to the runtime.
	ownerFull := p.workspace && !p.internal
	return append(rules, []toolRule{
		{p.workspace || p.shared, false, []string{"list_skills"}},
		{c.Permission == "plain_chat" || c.Permission == "full" || c.Permission == "read_only", false, []string{"list_recommended_skills"}},
		{ownerFull || p.shared, false, []string{"list_projects"}},
		{ownerFull, false, []string{"list_agents"}},
		{p.internal, false, []string{"forward_to_session", "list_workers", "inspect_worker_progress", "cancel_worker", "cancel_collaboration"}},
		{p.internal && f.received, false, []string{"update_collaboration_progress"}},
		{c.Permission == "plain_chat" && c.Webhook.ID != "", false, []string{"webhook_needs_attention"}},
		{p.workspace, false, []string{"list_skill_library", "read_skill", "list_project_node_relations"}},
		{p.internal, true, []string{"mount_skill", "unmount_skill"}},
		{p.direct, true, []string{"update_self_profile", "install_recommended_skill", "create_skill", "update_skill", "delete_skill", "rename_device", "set_device_defaults", "disable_device_agent", "create_project_group", "move_project_to_group", "update_project_node_relation", "propose_project_relation", "rename_session", "close_session"}},
		{p.direct && f.secretary, true, []string{"create_pai"}},
	}...)
}

func (c *callContext) issueTools(payload map[string]any) {
	c.Tools = &toolFacts{secretary: payload["is_secretary"] == true, connectors: payload["has_connectors"] == true, received: payload["has_received_collaborations"] == true,
		save: payload["owner_memory_write"] == true || payload["owner_worker_memory_save"] == true}
	names := []string{}
	for _, rule := range policyMatrix(*c, *c.Tools) {
		if rule.allowed {
			names = append(names, rule.names...)
		}
	}
	payload["allowed_tools"] = names
}

const executionApprovalRequired = "execution not authorized; cards.send(to=\"owner\") requests approval on an active request"

func (a *app) authorizeTool(ctx context.Context, c callContext, name string) context.Context {
	switch name {
	case "route_to_active_task_session":
		name = "forward_to_session"
	case "run_on_node":
		name = "dispatch_worker"
	case "list_project_active_tasks":
		name = "list_project_tasks"
	}
	execution := name == "dispatch_worker" || name == "send_to_bot"
	if c.pass().mode != "none" {
		requireWorkspaceTurn(ctx, a.db, c)
	} else if c.Permission == "plain_chat" && c.Session != "" && c.Turn != "" {
		require(exists(ctx, a.db, "SELECT"+activeSession, c.liveArgs()...), 403, "conversation access expired")
	} else if c.Permission == "full" {
		require(a.owner(ctx, a.db, c.Actor) && a.botAccess(ctx, a.db, c.Actor, c.Bot), 403, "owner required")
	} else {
		require(activeUser(ctx, a.db, c.Actor.UserID) && a.botAccess(ctx, a.db, c.Actor, c.Bot), 403, "Pai access revoked")
	}
	// Runtime lease probes, not callable MCP operations.
	if name == "schedule_turn_valid" || name == "collaboration_turn_valid" {
		return ctx
	}
	f := c.Tools
	if f == nil {
		p := map[string]any{}
		runtimeToolHints(ctx, a.db, p, c.Actor.UserID, c.Bot, c.Session, c.Turn)
		f = &toolFacts{secretary: isSecretary(ctx, a.db, c.Actor.UserID, c.Bot), connectors: p["has_connectors"] == true, received: p["has_received_collaborations"] == true, save: true}
	}
	for _, rule := range policyMatrix(c, *f) {
		if rule.allowed && slices.Contains(rule.names, name) {
			if rule.workspaceWrite {
				return context.WithValue(ctx, workspaceCallContextKey{}, c)
			}
			return ctx
		}
	}
	if execution && (c.IngressID != "" || c.IM || c.Webhook.ID != "" || c.Permission == "read_only") {
		fail(403, executionApprovalRequired)
	}
	fail(403, "tool not permitted in this conversation")
	return ctx
}
