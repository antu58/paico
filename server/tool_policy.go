package main

import (
	"context"
	"slices"
)

// Snapshot volatile facts at issue time. A callback can lose, not gain, tools.
type toolFacts struct {
	connectors, received, save bool
}

type toolRule struct {
	allowed, workspaceWrite bool
	names                   []string
}

func isMemoryTool(tool string) bool {
	switch tool {
	case "save_memory", "remember_fact", "forget_fact", "read_memory_index":
		return true
	}
	return false
}

// Names are Core operations, not the grouped MCP display names.
func policyMatrix(c callContext, f toolFacts) []toolRule {
	p := c.pass()
	return []toolRule{
		{p.audience != externalMemoryAudience, false, []string{"read_memory_index"}},
		{f.save && (p.internal || p.original), false, []string{"save_memory"}},
		{p.original, false, []string{"save_secret", "export_secret_card"}},
		{p.execute, false, []string{"list_secrets"}},
		{p.execute, true, []string{"dispatch_worker"}},
		{p.execute, false, []string{"send_to_bot", "update_project_task"}},
		{p.mode != "none", false, []string{"ask_project_task"}},
		{p.workspace || p.execute, false, []string{"lookup_nodes"}},
		{p.workspace || p.execute || p.shared, false, []string{"lookup_bots"}},
		{p.workspace || p.shared, false, []string{"lookup_projects", "list_project_tasks"}},
		{p.internal, false, []string{"list_mcp_actions", "call_mcp_tool"}},
		{p.internal, true, []string{"update_project"}},
		{p.internal, false, []string{"list_collaborations", "create_project_task"}},
		{p.internal && f.received, false, []string{"reply_collaboration"}},
		{p.internal && f.connectors, false, []string{"list_connectors", "send_connector_message"}},
		{p.shared && c.Permission == "read_only", false, []string{"request_external_admission"}},
		{p.internal || p.shared && c.Permission == "read_only", false, []string{"list_schedules"}},
		{p.direct, true, []string{"list_skills", "list_recommended_skills", "install_recommended_skill", "create_skill", "update_skill", "mount_skill", "unmount_skill",
			"list_mcp_servers", "create_mcp_server", "update_mcp_server", "delete_mcp_server"}},
		{p.direct, true, []string{"create_pai", "create_project", "create_schedule", "update_schedule", "delete_schedule"}},
		{p.direct, false, []string{"search_workspace", "propose_transfer", "trigger_update"}},
		{p.direct || p.internal && c.AllowOwnerWorkerMemorySave && c.RootOrigin == originOwner, false, []string{"reference_files", "publish_artifact"}},
		{p.upkeep, false, []string{"remember_fact", "forget_fact"}},
		{p.upkeep && len(c.MemoryTitleSessions) > 0, false, []string{"update_session_title"}},
	}
}

func (c *callContext) issueTools(payload map[string]any) {
	c.Tools = &toolFacts{connectors: payload["has_connectors"] == true, received: payload["has_received_collaborations"] == true,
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
	f := c.Tools
	if f == nil {
		p := map[string]any{}
		runtimeToolHints(ctx, a.db, p, c.Actor.UserID, c.Bot, c.Session, c.Turn)
		f = &toolFacts{connectors: p["has_connectors"] == true, received: p["has_received_collaborations"] == true, save: true}
	}
	for _, rule := range policyMatrix(c, *f) {
		if rule.allowed && slices.Contains(rule.names, name) {
			if rule.workspaceWrite {
				return context.WithValue(ctx, workspaceCallContextKey{}, c)
			}
			return ctx
		}
	}
	if execution && (c.IngressID != "" || c.IM || c.Permission == "read_only") {
		fail(403, executionApprovalRequired)
	}
	fail(403, "tool not permitted in this conversation")
	return ctx
}
