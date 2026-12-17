package main

import (
	"context"
	"database/sql"
)

type workspaceCallContextKey struct{}

func recheckWorkspaceTurn(ctx context.Context, t *sql.Tx) {
	if call, ok := ctx.Value(workspaceCallContextKey{}).(callContext); ok {
		requireWorkspaceTurn(ctx, t, call)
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

// The pass is the policy projection of Core's admission. A session's creator
// is not a principal. In particular neither a blank mode nor an owner-looking
// root on a forwarded message is a grant.
type turnPass struct {
	mode, audience                                 string
	direct, internal, workspace, execute, original bool
	shared, connector, bound, upkeep, readOnly     bool
}

func (c callContext) pass() turnPass {
	p := turnPass{mode: "none", audience: externalMemoryAudience}
	p.shared = c.Project != "" && (c.Permission == "read_only" || c.Permission == "full")
	p.connector = c.IM || c.Webhook != (webhookTurn{})
	if c.Project != "" || c.External || p.connector {
		return p
	}
	p.bound = c.Permission == "plain_chat" && c.Session != "" && c.Turn != ""
	background := c.Collaboration || c.Scheduled
	switch {
	case c.IngressID != "":
		if p.bound && c.WorkspaceWriteMode == "ingress" {
			p.mode, p.audience = "ingress", originOwner
			p.execute = c.TrustMode == requireApproval || c.TrustMode == fullTrust
			p.original = c.TrustMode == fullTrust && c.SourceMessageID == c.IngressID
			p.readOnly = !p.original
		}
	case c.Permission == "memory_upkeep" && c.origin() == originMemory && !background && c.Turn != "":
		p.upkeep, p.audience = true, originMemory
	case c.Permission == "full" && c.origin() == originOwner && !background:
		p.workspace, p.readOnly, p.audience = true, true, originOwner
	case p.bound:
		p.direct = !background && c.RootOrigin == originOwner && c.WorkspaceWriteMode == "direct"
		if p.direct || c.WorkspaceWriteMode == "continuation" &&
			(c.Collaboration && c.RootOrigin == originOwner || c.Scheduled && c.RootOrigin == originSchedule) {
			p.mode, p.audience = c.WorkspaceWriteMode, originOwner
			p.internal, p.workspace, p.execute, p.original = true, true, true, p.direct
		}
	}
	return p
}

// SQL aliases s and origin denote the session and the authoritative input.
// A webhook thread is not the separate, private owner admission conversation.
const workbenchSession = `s.connector_kind IS NULL
  AND NOT EXISTS(SELECT FROM bot_webhook_event_sessions h WHERE h.session_id=s.id)
  AND NOT EXISTS(SELECT FROM bot_webhook_deliveries d WHERE d.user_id=s.user_id AND d.session_id=s.id)`
const ownerInput = `origin.role='user' AND origin.queue_input @> '{"owner_workbench":true}'
  AND NOT origin.webhook_origin AND NOT (origin.queue_input ? 'source')`

const activeSession = ` FROM bot_sessions s JOIN users u ON u.id=s.user_id JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND s.active_turn_id=$4 AND s.status='running'
   AND u.subject=$5 AND u.deleted_at IS NULL AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL
   AND (s.active_turn_expires_at IS NULL OR s.active_turn_expires_at>clock_timestamp())`

func (c callContext) liveArgs() []any {
	return []any{c.Actor.UserID, c.Bot, c.Session, c.Turn, c.Actor.Subject}
}

// The same proof binds direct saves, search and explicit delegation. Never
// substitute a different message, even within the current conversation.
func (c callContext) directInput(ctx context.Context, q querier) (id, content string) {
	err := q.QueryRowContext(ctx, `SELECT origin.id,origin.content FROM session_messages origin
       WHERE `+ownerInput+` AND origin.session_id=$3 AND origin.turn_id=$4 AND ($6='' OR origin.id=$6)
       AND origin.status IN ('sending','sent') AND EXISTS(SELECT`+activeSession+` AND `+workbenchSession+`)`,
		append(c.liveArgs(), c.SourceMessageID)...).Scan(&id, &content)
	mustUnlessNoRows(err)
	return
}

// A successful cards.finish clears the lease. Only the transcript probe can
// accept that terminal state; tool callbacks still need a running card.
const cardTurn = ` FROM task_cards j
 WHERE (j.user_id,j.to_bot_id,j.target_session_id,j.turn_id)=($1,$2,$3,$4)
 AND EXISTS(SELECT` + activeSession + ` AND ` + workbenchSession + `)
 AND (j.task_id IS NULL OR EXISTS(SELECT FROM items i WHERE (i.user_id,i.id,i.epoch)=(j.user_id,j.task_id,j.task_epoch)))
 AND (j.origin<>'schedule' OR EXISTS(SELECT FROM task_cards root JOIN scheduled_tasks r ON ` + currentOccurrence + `
     JOIN items i ON (i.user_id,i.id,i.epoch)=(root.user_id,root.task_id,root.task_epoch)
     WHERE root.user_id=j.user_id AND root.id=j.root_id AND root.status='running' AND i.status NOT IN ('done','canceled')))`
const runningCard = `j.status='running' AND j.lease_until>clock_timestamp()`

func continuationSource(ctx context.Context, q querier, c callContext) (origin, kind, task string) {
	err := q.QueryRowContext(ctx, `SELECT j.origin,CASE WHEN j.from_kind='device' THEN 'device_result' ELSE j.kind END,
    coalesce((SELECT i.id FROM items i WHERE i.user_id=j.user_id AND i.id=coalesce(j.target_task_id,j.task_id) AND i.bot_id=j.to_bot_id),'')`+cardTurn+
		` AND ($6='' OR j.id=$6) AND j.grant_ref IS NULL AND `+runningCard, append(c.liveArgs(), c.SourceMessageID)...).Scan(&origin, &kind, &task)
	mustUnlessNoRows(err)
	return
}

// An issued capability can expire, never expand. Repeat this check inside
// mutation transactions after acquiring the account lock.
func (c callContext) workspaceLive(ctx context.Context, q querier) bool {
	switch c.pass().mode {
	case "ingress":
		return ingressLive(ctx, q, c)
	case "continuation":
		origin, kind, _ := continuationSource(ctx, q, c)
		return origin == c.RootOrigin && (kind == "device_result") == c.AllowOwnerWorkerMemorySave
	case "direct":
		return exists(ctx, q, "SELECT"+activeSession+" AND "+workbenchSession, c.liveArgs()...)
	}
	return false
}

func requireWorkspaceTurn(ctx context.Context, q querier, c callContext) {
	if !c.workspaceLive(ctx, q) {
		require(c.IngressID == "", 403, executionApprovalRequired)
		fail(403, "conversation access expired")
	}
}

func admitWorkspaceOrigin(ctx context.Context, t *sql.Tx, call *callContext) (ownerText string) {
	call.AllowOwnerWorkerMemorySave = false
	call.RootOrigin, call.WorkspaceWriteMode = call.origin(), "none"
	if !call.pass().bound || bindIngress(ctx, t, call) {
		return
	}
	if call.Collaboration || call.Scheduled {
		origin, kind, task := continuationSource(ctx, t, *call)
		if origin == "" {
			return
		}
		call.RootOrigin, call.WorkspaceWriteMode = origin, "continuation"
		if call.pass().internal {
			call.AllowOwnerWorkerMemorySave = kind == "device_result"
			call.TaskID, call.SourceTaskID = task, task
		}
		return
	}
	mid, ownerText := call.directInput(ctx, t)
	if mid == "" {
		// Forwarded inputs retain their origin, never the destination's rights.
		var root, channel string
		var webhook bool
		err := t.QueryRowContext(ctx, `SELECT coalesce(m.queue_input#>>'{source,root_origin}',''),coalesce(m.queue_input#>>'{source,channel}',''),m.webhook_origin
          FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
          WHERE s.user_id=$1 AND s.bot_id=$2 AND m.session_id=$3 AND m.turn_id=$4 AND m.role='user'`,
			call.Actor.UserID, call.Bot, call.Session, call.Turn).Scan(&root, &channel, &webhook)
		mustUnlessNoRows(err)
		switch {
		case validRootOrigin(root):
			call.RootOrigin = root
		case webhook || channel == "webhook":
			call.RootOrigin = originWebhook
		case channel == "feishu" || channel == "wechat":
			call.RootOrigin = originIM
		default:
			call.RootOrigin = originSchedule
		}
		return
	}
	call.RootOrigin, call.WorkspaceWriteMode = originOwner, "direct"
	// An original question, unlike the free text of an answer, binds the task.
	errAnswer := t.QueryRowContext(ctx, `SELECT d.task_id FROM decisions d JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
      WHERE d.user_id=$1 AND d.session_id=$2 AND d.result_ref=$3 AND d.kind='task-question' AND d.status='accepted' AND i.bot_id=$4 AND i.status IN `+taskActive, call.Actor.UserID, call.Session, call.SourceMessageID, call.Bot).Scan(&call.SourceTaskID)
	mustUnlessNoRows(errAnswer)
	call.TaskID = call.SourceTaskID
	return
}
