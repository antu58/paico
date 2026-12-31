package main

import (
	"context"
	"slices"
	"sync"
)

// Snapshot volatile facts at issue time. A callback can lose, not gain, tools.
type toolFacts struct {
	connectors, received, topics, main, pi bool
}

type toolRule struct {
	allowed, workspaceWrite bool
	names                   []string
}

func (c callContext) cancelableActivities() map[string]string {
	if !c.pass().internal || c.RootOrigin != originOwner || c.host == nil || c.host.card == nil {
		return nil
	}
	return c.host.card.cancelable
}

// Names are Core operations, not the grouped MCP display names.
func policyMatrix(c callContext, f toolFacts) []toolRule {
	p := c.pass()
	// A claimed card has passed queue admission even if it carries no workspace rights.
	memory := toolRule{p.mode != "none" || p.upkeep || p.bound && c.host != nil && c.host.card != nil, false, []string{"read_memory_index", "remember_fact", "forget_fact"}}
	skills := toolRule{c.host != nil && len(c.host.skills) > 0 && (p.execute || c.origin() == originBusinessEvent), false, []string{"read_skill"}}
	cancel := toolRule{p.direct || len(c.cancelableActivities()) != 0, false, []string{"cancel_worker"}}
	if p.mode == "wait_once" {
		return []toolRule{memory, skills, cancel, {true, true, []string{"dispatch_worker", "send_to_bot"}}}
	}
	// Delegates return ordinary questions upstream. Live permission prompts
	// have their own device-bound decision path.
	device := p.internal && c.DeviceReceipt && c.RootOrigin == originOwner
	delegate := p.internal && c.RootOrigin == originOwner && c.host != nil && c.host.card != nil && c.host.card.From == "pai" && c.host.card.Kind == "request"
	answer := p.mode == "continuation" && c.RootOrigin == originOwner && c.host != nil && c.host.card != nil &&
		c.host.card.From == "owner" && c.host.card.Kind == "receipt" && c.SourceTaskID != "" && c.SourceTaskID == c.host.card.Task &&
		c.TaskID == c.SourceTaskID && c.Session == c.host.card.Session && c.SourceMessageID == c.host.card.ID
	ask := !c.Collaboration || c.SourceTaskID != "" && c.host != nil && c.host.card != nil && c.host.card.Kind == "receipt" && (c.host.card.Parent == "" || c.host.card.From == "owner")
	return []toolRule{
		memory, skills, cancel,
		{p.internal && f.pi, false, []string{"web_search", "fetch_content"}},
		{p.direct, false, []string{"save_secret", "read_context", "relink_resource"}},
		{p.direct && f.topics, false, []string{"list_topics", "read_topic", "send_topic", "manage_topics"}},
		{p.direct && f.main, false, []string{"suggest_topic_split"}},
		{p.internal && c.RootOrigin == originOwner, false, []string{"list_secrets"}},
		{p.execute, true, []string{"dispatch_worker"}},
		{p.internal && c.RootOrigin == originOwner, true, []string{"wait_once"}},
		{p.execute, false, []string{"send_to_bot", "update_task"}},
		{p.mode != "none" && ask, false, []string{"ask_task"}},
		{p.workspace || p.execute, false, []string{"lookup_nodes", "lookup_bots"}},
		{p.workspace, false, []string{"list_tasks"}},
		{p.internal, false, []string{"list_mcp_actions", "call_mcp_tool", "read_mcp_result", "list_collaborations", "create_task", "list_schedules"}},
		{p.internal && f.received, false, []string{"reply_collaboration"}},
		{p.internal && f.connectors, false, []string{"list_connectors", "send_connector_message"}},
		{p.direct, true, []string{"list_skills", "list_recommended_skills", "install_recommended_skill", "create_skill", "update_skill", "mount_skill", "unmount_skill",
			"list_mcp_servers", "create_mcp_server", "update_mcp_server", "delete_mcp_server"}},
		{p.direct, true, []string{"create_pai", "delete_pai", "update_self_profile", "create_schedule", "update_schedule", "delete_schedule"}},
		{p.direct, false, []string{"list_workers", "inspect_worker_progress", "steer_worker", "search_workspace", "trigger_update"}},
		{p.direct || device, false, []string{"reference_files"}},
		{p.direct || device || delegate || answer, false, []string{"publish_artifact"}},
		{p.direct || device && (c.host == nil || c.host.card != nil && c.host.card.Parent == ""), false, []string{"propose_transfer"}},
	}
}

func (c *callContext) issueTools(payload map[string]any) {
	c.mcpResults = new(sync.Map)
	c.Tools = &toolFacts{pi: payload["pi_web_access"] == true, connectors: payload["has_connectors"] == true, received: payload["has_received_collaborations"] == true,
		topics: payload["internal_chat"] == true, main: payload["is_main"] == true}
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
		f = &toolFacts{connectors: p["has_connectors"] == true, received: p["has_received_collaborations"] == true, topics: p["internal_chat"] == true, main: p["is_main"] == true}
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
