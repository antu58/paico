package main

import (
	"context"
	"database/sql"
)

type workspaceOriginContextKey struct{}
type workspaceCallContextKey struct{}

func recheckWorkspaceTurn(ctx context.Context, t *sql.Tx) {
	if call, ok := ctx.Value(workspaceCallContextKey{}).(callContext); ok {
		workspaceSessionTurn(ctx, t, call)
	}
}

const (
	originOwner         = "owner_workbench"
	originIM            = "external_im"
	originWebhook       = "external_webhook"
	originSchedule      = "schedule"
	originMemory        = "memory_upkeep"
	originBusinessEvent = "business_event"
)

func validRootOrigin(origin string) bool {
	switch origin {
	case originOwner, originIM, originWebhook, originSchedule, originMemory, originBusinessEvent:
		return true
	}
	return false
}

// Origin is admitted by Core, never accepted from a model or client argument.
// A collaboration receipt inherits the child chain (including when it returns
// into a previously manual conversation); a worker receipt inherits its task.
func (c callContext) origin() string {
	if validRootOrigin(c.RootOrigin) {
		return c.RootOrigin
	}
	switch {
	case c.Permission == "memory_upkeep":
		return originMemory
	case c.Webhook.ID != "":
		return originWebhook
	case c.IM || c.External:
		return originIM
	case c.Collaboration || c.Scheduled:
		return originSchedule
	default:
		return originOwner
	}
}

func (c callContext) workspaceMode() string {
	if c.origin() != originOwner || c.External || c.IM || c.Webhook.ID != "" || c.Project != "" ||
		(c.Permission != "plain_chat" && c.Permission != "full") {
		return "none"
	}
	if c.WorkspaceWriteMode != "" {
		if c.WorkspaceWriteMode == "direct" && (c.Collaboration || c.Scheduled) {
			return "none"
		}
		if c.WorkspaceWriteMode == "self_skills" && !c.Collaboration {
			return "none"
		}
		return c.WorkspaceWriteMode
	}
	if c.Collaboration {
		return "self_skills"
	}
	if c.Scheduled {
		return "none"
	}
	return "direct"
}

func admitWorkspaceOrigin(ctx context.Context, t *sql.Tx, call *callContext) {
	if call.Collaboration {
		var origin, kind string
		var collaborativeWorker bool
		err := t.QueryRowContext(ctx, `SELECT coalesce(c.root_origin,w.root_origin,'schedule'),q.kind,w.collaboration_id IS NOT NULL FROM bot_collaboration_turns q
			LEFT JOIN bot_collaborations c ON (c.user_id,c.id)=(q.user_id,q.collaboration_id)
			LEFT JOIN workers w ON (w.user_id,w.id)=(q.user_id,q.worker_id)
			WHERE q.user_id=$1 AND q.session_id=$2 AND q.turn_id=$3`, call.Actor.UserID, call.Session, call.Turn).Scan(&origin, &kind, &collaborativeWorker)
		mustUnlessNoRows(err)
		if !validRootOrigin(origin) {
			origin = originSchedule
		}
		call.RootOrigin = origin
		call.WorkspaceWriteMode = "none"
		if kind == "request" || kind == "receipt" || collaborativeWorker {
			call.WorkspaceWriteMode = "self_skills"
		} else if kind == "worker_receipt" && origin == originOwner {
			// Raw session provenance for memory evidence only. workspaceMode()
			// still returns none for all scheduled/collaboration config writes.
			call.WorkspaceWriteMode = "direct"
		}
		return
	}
	call.RootOrigin = call.origin()
	if call.RootOrigin != originOwner {
		call.WorkspaceWriteMode = "none"
		return
	}
	// The source of a forwarded input is stored independently of its text.
	// It is never promoted just because the destination was an owner session.
	var forwarded, webhook bool
	var origin, channel string
	err := t.QueryRowContext(ctx, `SELECT m.queue_input ? 'source',m.webhook_origin,
		coalesce(m.queue_input->'source'->>'root_origin',''),
		coalesce(m.queue_input->'source'->>'channel','')
		FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
		WHERE s.user_id=$1 AND s.id=$2 AND m.turn_id=$3 AND m.role='user' LIMIT 1`, call.Actor.UserID, call.Session, call.Turn).Scan(&forwarded, &webhook, &origin, &channel)
	mustUnlessNoRows(err)
	if err == sql.ErrNoRows {
		call.RootOrigin, call.WorkspaceWriteMode = originSchedule, "none"
		return
	}
	if forwarded || webhook {
		call.WorkspaceWriteMode = "none"
		if validRootOrigin(origin) {
			call.RootOrigin = origin
		} else if webhook || channel == "webhook" {
			call.RootOrigin = originWebhook
		} else if channel == "feishu" || channel == "wechat" {
			call.RootOrigin = originIM
		} else {
			call.RootOrigin = originSchedule
		}
		return
	}
	// Actual workbench input remains owner input even in a conversation that
	// originally came from another channel.
	call.WorkspaceWriteMode = "direct"
}

func workspaceWriteTool(tool string) bool {
	switch tool {
	case "create_pai", "update_self_profile", "create_project", "update_project", "propose_project_relation",
		"install_recommended_skill", "create_schedule", "update_schedule", "delete_schedule",
		"create_event_subscription", "update_event_subscription", "delete_event_subscription",
		"mount_skill", "unmount_skill", "create_skill", "update_skill", "delete_skill",
		"rename_device", "set_device_defaults", "disable_device_agent",
		"rename_session", "close_session", "create_project_group", "move_project_to_group", "update_project_node_relation":
		return true
	}
	return false
}

func (a *app) authorizeWorkspaceWrite(ctx context.Context, call callContext, tool string) {
	if !workspaceWriteTool(tool) {
		return
	}
	mode := call.workspaceMode()
	require(a.owner(ctx, a.db, call.Actor) && (mode == "direct" || (mode == "self_skills" && (tool == "mount_skill" || tool == "unmount_skill"))), 403, "当前来源无权修改工作台配置")
}
