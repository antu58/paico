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

// Only an original owner turn can create or hand off credentials. An ingress
// grant can also travel with a receipt; that is not another owner request.
func (c callContext) secretWriteAllowed() bool {
	if c.Permission != "plain_chat" || c.Session == "" || c.Turn == "" {
		return false
	}
	if c.IngressID != "" {
		return c.ingressExecution() && c.TrustMode == fullTrust && c.SourceMessageID == c.IngressID
	}
	return c.RootOrigin == originOwner && c.WorkspaceWriteMode == "direct" && c.workspaceMode() == "direct"
}

// Names are Core operations, not the grouped MCP display names. The runtime
// only projects the resulting set. Resource and lease checks stay transactional.
func policyMatrix(c callContext, f toolFacts) []toolRule {
	if c.IngressID != "" {
		execute := c.ingressExecution()
		return []toolRule{
			{f.private, false, []string{"list_memory_topics", "read_memory_topic", "read_memory_index"}},
			{f.private && f.save && c.TrustMode == fullTrust, false, []string{"save_memory"}},
			{true, true, []string{"ask_project_task"}},
			{execute, false, []string{"lookup_nodes", "lookup_bots", "list_secrets"}},
			{c.secretWriteAllowed(), true, []string{"save_secret", "export_secret_card"}},
			{execute, true, []string{"dispatch_worker", "send_to_bot", "update_project_task"}},
		}
	}
	plain, full, ro := c.Permission == "plain_chat", c.Permission == "full", c.Permission == "read_only" && c.Project != ""
	hook := c.Webhook.ID != "" || c.Webhook.Permission != ""
	internal := !c.External && !c.IM && !hook && c.Project == ""
	// Legacy /tool-chat has no active turn or approval card. "full" only
	// distinguishes the owner's read scope from a shared-project audience.
	ownerFull := full && !c.External && !c.IM && !hook && !c.Scheduled && !c.Collaboration && c.origin() == originOwner
	direct := plain && internal && c.workspaceMode() == "direct" && c.Session != "" && c.Turn != ""
	chat := direct || plain && internal && c.workspaceMode() == "continuation"
	self := chat || ownerFull && internal
	upkeep := internal && c.Permission == "memory_upkeep" && c.origin() == originMemory && !c.Scheduled && !c.Collaboration && c.Turn != ""
	private := (self || plain && c.MemoryMode == "read_only") && f.private
	return []toolRule{
		{self || ownerFull || ro, false, []string{"lookup_bots", "lookup_projects", "list_project_tasks"}},
		{self || ownerFull, false, []string{"lookup_nodes"}},
		{chat, true, []string{"dispatch_worker", "update_project"}},
		{chat, false, []string{"list_secrets"}},
		{c.secretWriteAllowed(), true, []string{"save_secret", "export_secret_card"}},
		{chat, false, []string{"send_to_bot", "list_collaborations"}},
		{chat && f.received, false, []string{"reply_collaboration"}},
		{chat && f.connectors, false, []string{"list_connectors", "send_connector_message"}},
		{ro || plain && (c.IM || hook), false, []string{"request_external_admission"}},
		{chat || ro, false, []string{"list_schedules"}},
		{taskWriteAllowed(c), false, []string{"create_project_task", "update_project_task", "ask_project_task"}},
		{direct, true, []string{"create_project", "create_schedule", "update_schedule", "delete_schedule"}},
		{direct && f.search, false, []string{"search_workspace"}},
		{private || upkeep, false, []string{"list_memory_topics", "read_memory_topic", "read_memory_index"}},
		{plain && private && f.save && c.MemoryMode != "read_only", false, []string{"save_memory"}},
		{upkeep, false, []string{"remember_fact"}},
		{upkeep, false, []string{"forget_fact", "demote_fact"}},
		{upkeep && len(c.MemoryTitleSessions) > 0, false, []string{"update_session_title"}},
	}
}

func legacyToolRules(c callContext, f toolFacts) []toolRule {
	plain, full, ro := c.Permission == "plain_chat", c.Permission == "full", c.Permission == "read_only" && c.Project != ""
	hook := c.Webhook.ID != "" || c.Webhook.Permission != ""
	ownerFull := full && !c.External && !c.IM && !hook && !c.Scheduled && !c.Collaboration && c.origin() == originOwner
	direct := plain && c.workspaceMode() == "direct" && c.Session != "" && c.Turn != ""
	chat := direct || plain && c.workspaceMode() == "continuation"
	self := chat || ownerFull && c.Project == ""
	return []toolRule{
		{self || ownerFull || ro, false, []string{"list_skills"}},
		{plain || full || c.Permission == "read_only", false, []string{"list_recommended_skills"}},
		{ownerFull || ro, false, []string{"list_projects"}},
		{ownerFull, false, []string{"list_agents"}},
		{chat, false, []string{"forward_to_session", "list_workers", "inspect_worker_progress", "cancel_worker", "cancel_collaboration"}},
		{chat && f.received, false, []string{"update_collaboration_progress"}},
		{plain && hook, false, []string{"webhook_needs_attention"}},
		{self, false, []string{"list_skill_library", "read_skill", "list_project_node_relations"}},
		{chat, true, []string{"mount_skill", "unmount_skill"}},
		{direct, true, []string{"update_self_profile", "install_recommended_skill", "create_skill", "update_skill", "delete_skill", "rename_device", "set_device_defaults", "disable_device_agent", "create_project_group", "move_project_to_group", "update_project_node_relation", "propose_project_relation", "rename_session", "close_session"}},
		{direct && f.secretary && c.RootOrigin == originOwner && c.WorkspaceWriteMode == "direct", true, []string{"create_pai"}},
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

const executionApprovalRequired = "execution not authorized; cards.send(to=\"owner\") requests approval on an active request"

func (a *app) authorizeTool(ctx context.Context, c callContext, name string) context.Context {
	execution := name == "dispatch_worker" || name == "run_on_node" || name == "send_to_bot"
	if c.IngressID != "" && !ingressLive(ctx, a.db, c) {
		require(!execution, 403, executionApprovalRequired)
		fail(403, "request no longer active")
	}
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
	if c.workspaceMode() == "continuation" {
		require(liveContinuation(ctx, a.db, c), 403, "continuation expired")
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
	rules := policyMatrix(c, *f)
	// Legacy in-process capabilities are never sent to the runtime. Retain
	// the non-MCP business handlers without granting them to issued calls.
	if c.Tools == nil {
		rules = append(rules, legacyToolRules(c, *f)...)
	}
	for _, rule := range rules {
		if rule.allowed && slices.Contains(rule.names, name) {
			if rule.workspaceWrite {
				require(a.owner(ctx, a.db, c.Actor), 403, "owner workbench conversation required")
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
