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
	if c.IngressID != "" && c.WorkspaceWriteMode == "ingress" {
		return "ingress"
	}
	if c.External || c.IM || c.Webhook.ID != "" || c.Webhook.Permission != "" || c.Project != "" ||
		(c.Permission != "plain_chat" && c.Permission != "full") {
		return "none"
	}
	if c.Collaboration || c.Scheduled {
		if c.WorkspaceWriteMode == "continuation" && c.Permission == "plain_chat" &&
			(c.Collaboration && c.origin() == originOwner || c.Scheduled && c.origin() == originSchedule) {
			return "continuation"
		}
		return "none"
	}
	if c.origin() == originOwner && (c.WorkspaceWriteMode == "" || c.WorkspaceWriteMode == "direct") {
		return "direct"
	}
	return "none"
}

// A schedule is trusted only after matching the live scheduler claim. Old
// records with the defensive default root_origin=schedule are not proof.
func (c callContext) downstreamOrigin() string {

	return c.origin()
}

func continuationSource(ctx context.Context, q querier, c callContext) (origin, kind, task string) {
	args := []any{c.Actor.UserID, c.Bot, c.Session, c.Turn}
	base := ` WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND s.active_turn_id=$4 AND s.status='running'
  AND s.deleting_at IS NULL AND s.connector_kind IS NULL
  AND NOT EXISTS(SELECT FROM bot_webhook_event_sessions h WHERE h.session_id=s.id)
  AND NOT EXISTS(SELECT FROM bot_webhook_deliveries d WHERE d.user_id=s.user_id AND d.session_id=s.id)`
	err := q.QueryRowContext(ctx, `SELECT j.origin,CASE WHEN j.from_kind='device' THEN 'device_result' WHEN j.from_kind='schedule' THEN 'schedule' ELSE j.kind END,
    coalesce((SELECT i.id FROM items i WHERE i.user_id=s.user_id AND i.id=coalesce(j.target_task_id,j.task_id) AND i.bot_id=s.bot_id),'')
   FROM bot_sessions s JOIN task_cards j ON (j.user_id,j.to_bot_id,j.target_session_id,j.turn_id)=(s.user_id,s.bot_id,s.id,s.active_turn_id)
   `+base+` AND j.status='running' AND j.lease_until>now() AND j.grant_ref IS NULL
    AND (j.origin<>'schedule' OR EXISTS(SELECT FROM task_cards root JOIN scheduled_tasks r ON `+currentOccurrence+`
     JOIN items i ON (i.user_id,i.id,i.epoch)=(root.user_id,root.task_id,root.task_epoch)
     WHERE root.user_id=j.user_id AND root.id=j.root_id AND root.status='running' AND i.status NOT IN ('done','canceled')))`, args...).Scan(&origin, &kind, &task)
	mustUnlessNoRows(err)
	return
}

func liveContinuation(ctx context.Context, q querier, c callContext) bool {
	if c.workspaceMode() != "continuation" {
		return false
	}
	origin, kind, _ := continuationSource(ctx, q, c)
	return origin == c.origin() && (kind == "device_result") == c.AllowOwnerWorkerMemorySave
}

func admitWorkspaceOrigin(ctx context.Context, t *sql.Tx, call *callContext) {
	call.AllowOwnerWorkerMemorySave = false
	call.RootOrigin, call.WorkspaceWriteMode = call.origin(), "none"
	if bindIngress(ctx, t, call) {
		return
	}
	if call.IM || call.External || call.Webhook.ID != "" || call.Webhook.Permission != "" || call.Project != "" {
		return
	}
	if call.Collaboration || call.Scheduled {
		origin, kind, task := continuationSource(ctx, t, *call)
		if validRootOrigin(origin) {
			call.RootOrigin = origin
		}
		if origin == originOwner && call.Collaboration || origin == originSchedule && kind != "" {
			call.WorkspaceWriteMode = "continuation"
			call.AllowOwnerWorkerMemorySave = kind == "device_result"
			call.TaskID, call.SourceTaskID = task, task
			if kind == "schedule" {
				call.ScheduleOccurrence = call.SourceMessageID
			}
		}
		return
	}
	if call.RootOrigin != originOwner {
		return
	}
	// An original question, unlike the free text of an answer, binds the task.
	errAnswer := t.QueryRowContext(ctx, `SELECT d.task_id FROM decisions d JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
      WHERE d.user_id=$1 AND d.session_id=$2 AND d.result_ref=$3 AND d.kind='task-question' AND d.status='accepted' AND i.bot_id=$4 AND i.status IN `+taskActive, call.Actor.UserID, call.Session, call.SourceMessageID, call.Bot).Scan(&call.SourceTaskID)
	mustUnlessNoRows(errAnswer)
	call.TaskID = call.SourceTaskID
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
