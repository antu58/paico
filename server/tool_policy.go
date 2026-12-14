package main

import (
	"context"
	"slices"
)

// Facts come only from Core admission. Persist the same ceiling on the
// callback capability; changes to data or a lease can revoke, never expand it.
type toolFacts struct {
	secretary, connectors, received bool
	private, search, save           bool
}

type toolRule struct {
	allowed        bool
	workspaceWrite bool
	names          []string
}

// Names are Core operations, not the grouped MCP display names. The runtime
// only projects the resulting set. Resource and lease checks stay transactional.
func policyMatrix(c callContext, f toolFacts) []toolRule {
	plain, full, ro := c.Permission == "plain_chat", c.Permission == "full", c.Permission == "read_only" && c.Project != ""
	hook := c.Webhook.ID != "" || c.Webhook.Permission != ""
	auto := hook && c.Webhook.Permission == "auto_dispatch"
	internal := !c.External && !c.IM && !hook && c.Project == ""
	chat := plain && c.Project == "" && (internal || c.IM || auto)
	direct := (plain || full) && internal && c.workspaceMode() == "direct"
	self := direct || (plain && internal && c.workspaceMode() == "self_skills")
	upkeep := internal && c.Permission == "memory_upkeep" && c.origin() == originMemory && !c.Scheduled && !c.Collaboration && c.Turn != ""
	private := internal && (plain || full) && c.origin() == originOwner && f.private
	return []toolRule{
		{plain || full || ro, false, []string{"lookup_bots", "lookup_projects", "list_skills", "list_project_tasks"}},
		{plain || full || c.Permission == "read_only", false, []string{"list_recommended_skills"}},
		{!hook && !c.IM && (full || ro), false, []string{"list_projects"}},
		{(plain || full) && (!hook || auto), false, []string{"lookup_nodes"}},
		{chat || (full && !hook && !c.IM), false, []string{"dispatch_worker"}},
		{full && !hook && !c.IM, false, []string{"update_item", "list_agents"}},
		{chat, false, []string{"send_to_bot", "forward_to_session"}},
		{chat && !hook, false, []string{"list_workers", "inspect_worker_progress", "cancel_worker", "list_collaborations", "cancel_collaboration"}},
		{plain && internal && f.received, false, []string{"reply_collaboration", "update_collaboration_progress"}},
		{chat && !hook && (c.IM || f.connectors), false, []string{"list_connectors", "send_connector_message"}},
		{plain && hook, false, []string{"webhook_needs_attention"}},
		{plain && internal || ro, false, []string{"list_schedules"}},
		{(plain || full) && internal, false, []string{"list_event_subscriptions"}},
		{taskWriteAllowed(c), false, []string{"create_project_task", "update_project_task"}},
		{self, false, []string{"list_skill_library", "list_project_node_relations"}},
		{self, true, []string{"mount_skill", "unmount_skill"}},
		{direct, true, []string{"update_self_profile", "create_project", "update_project", "install_recommended_skill", "create_skill", "update_skill", "delete_skill", "rename_device", "set_device_defaults", "disable_device_agent", "create_project_group", "move_project_to_group", "update_project_node_relation"}},
		{direct && plain, true, []string{"create_schedule", "update_schedule", "delete_schedule"}},
		{direct && plain && c.Session != "" && c.Turn != "", true, []string{"propose_project_relation", "rename_session", "close_session", "create_event_subscription", "update_event_subscription", "delete_event_subscription"}},
		{direct && f.secretary && c.RootOrigin == originOwner && c.WorkspaceWriteMode == "direct" && (full || c.Session != "" && c.Turn != ""), true, []string{"create_pai"}},
		{direct && plain && f.search, false, []string{"search_workspace"}},
		{private || upkeep, false, []string{"list_memory_topics", "read_memory_topic"}},
		{plain && private && f.save && (direct || c.AllowOwnerWorkerMemorySave), false, []string{"save_memory"}},
		{upkeep, false, []string{"remember_fact"}},
		{upkeep && !c.ReceiptSaveOnly, false, []string{"forget_fact", "demote_fact"}},
		{upkeep && !c.ReceiptSaveOnly && len(c.MemoryTitleSessions) > 0, false, []string{"update_session_title"}},
	}
}

func (c *callContext) issueTools(payload map[string]any) {
	f := toolFacts{secretary: payload["is_secretary"] == true, connectors: payload["has_connectors"] == true, received: payload["has_received_collaborations"] == true,
		private: payload["memory_audience"] == originOwner, search: payload["search_restricted"] == false, save: payload["owner_memory_write"] == true || payload["owner_worker_memory_save"] == true}
	c.Tools = &f
	names := []string{}
	for _, rule := range policyMatrix(*c, f) {
		if rule.allowed {
			names = append(names, rule.names...)
		}
	}
	payload["allowed_tools"] = names
}

func (a *app) authorizeTool(ctx context.Context, c callContext, name string) context.Context {
	// These verify a runtime lease, and are not callable MCP actions.
	if name == "schedule_turn_valid" || name == "collaboration_turn_valid" {
		return ctx
	}
	switch name {
	case "route_to_active_task_session":
		name = "forward_to_session"
	case "run_on_node":
		name = "dispatch_worker"
	case "list_project_active_tasks":
		name = "list_project_tasks"
	}
	f := c.Tools
	if f == nil {
		// Internal capabilities without a runtime snapshot use live facts.
		p := map[string]any{}
		runtimeToolHints(ctx, a.db, p, c.Actor.UserID, c.Bot, c.Session, c.Turn)
		_, save := ownerMemoryEvidence(ctx, a.db, c)
		f = &toolFacts{secretary: isSecretary(ctx, a.db, c.Actor.UserID, c.Bot), connectors: p["has_connectors"] == true, received: p["has_received_collaborations"] == true,
			private: a.memoryAudience(ctx, a.db, c) == originOwner, search: searchOwnerTurn(ctx, a.db, c), save: save}
	}
	for _, rule := range policyMatrix(c, *f) {
		if rule.allowed && slices.Contains(rule.names, name) {
			if rule.workspaceWrite {
				require(a.owner(ctx, a.db, c.Actor), 403, "owner workbench conversation required")
				return context.WithValue(ctx, workspaceCallContextKey{}, c)
			}
			return ctx
		}
	}
	fail(403, "tool not permitted in this conversation")
	return ctx
}
