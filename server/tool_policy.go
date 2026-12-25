package main

import (
	"context"
	"slices"
)

// Snapshot volatile facts at issue time. A callback can lose, not gain, tools.
type toolFacts struct {
	connectors, received, milestone, save, topics, main bool
}

type toolRule struct {
	allowed, workspaceWrite bool
	names                   []string
}

// Names are Core operations, not the grouped MCP display names.
func policyMatrix(c callContext, f toolFacts) []toolRule {
	p := c.pass()
	if p.mode == "wait_once" {
		return []toolRule{{true, true, []string{"resource_lease", "dispatch_worker", "send_to_bot"}}}
	}
	if p.mode == "milestone" {
		return []toolRule{{true, true, []string{"send_to_bot", "dispatch_worker"}}}
	}
	return []toolRule{
		{p.audience != externalMemoryAudience, false, []string{"read_memory_index"}},
		{p.upkeep || f.save && p.original, false, []string{"remember_fact", "forget_fact"}},
		{p.direct, false, []string{"save_secret", "read_context"}},
		{p.direct && f.topics, false, []string{"list_topics", "read_topic", "send_topic"}},
		{p.direct && f.main, false, []string{"suggest_topic_split"}},
		{p.internal && c.RootOrigin == originOwner, false, []string{"list_secrets"}},
		{p.execute, true, []string{"dispatch_worker"}},
		{p.internal && c.RootOrigin == originOwner, true, []string{"resource_lease", "wait_once"}},
		{p.execute, false, []string{"send_to_bot", "update_task"}},
		{p.mode != "none", false, []string{"ask_task"}},
		{p.workspace || p.execute, false, []string{"lookup_nodes", "lookup_bots"}},
		{p.workspace, false, []string{"list_tasks"}},
		{p.internal, false, []string{"list_mcp_actions", "call_mcp_tool", "list_collaborations", "create_task", "list_schedules"}},
		{p.internal && f.received, false, []string{"reply_collaboration"}},
		{p.internal && f.milestone, false, []string{"publish_milestone"}},
		{p.internal && f.connectors, false, []string{"list_connectors", "send_connector_message"}},
		{p.direct, true, []string{"list_skills", "list_recommended_skills", "install_recommended_skill", "create_skill", "update_skill", "mount_skill", "unmount_skill",
			"list_mcp_servers", "create_mcp_server", "update_mcp_server", "delete_mcp_server"}},
		{p.direct, true, []string{"create_pai", "create_schedule", "update_schedule", "delete_schedule"}},
		{p.direct, false, []string{"list_workers", "inspect_worker_progress", "cancel_worker", "steer_worker", "search_workspace", "propose_transfer", "trigger_update", "request_folder_grant"}},
		{p.direct || p.internal && c.AllowOwnerWorkerMemorySave && c.RootOrigin == originOwner, false, []string{"reference_files", "publish_artifact"}},
	}
}

func (c *callContext) issueTools(payload map[string]any) {
	c.Tools = &toolFacts{connectors: payload["has_connectors"] == true, received: payload["has_received_collaborations"] == true,
		milestone: payload["can_publish_milestone"] == true, save: payload["owner_memory_write"] == true, topics: payload["internal_chat"] == true, main: payload["is_main"] == true}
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
	if name == "run_on_node" {
		name = "dispatch_worker"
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
		f = &toolFacts{connectors: p["has_connectors"] == true, received: p["has_received_collaborations"] == true, milestone: p["can_publish_milestone"] == true, save: true, topics: p["internal_chat"] == true, main: p["is_main"] == true}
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
