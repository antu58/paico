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
	if c.RootOrigin != "" {
		return c.RootOrigin
	}
	switch {
	case c.Permission == "memory_upkeep":
		return originMemory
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
	mode                                                string
	direct, internal, workspace, execute, bound, upkeep bool
}

func (c callContext) pass() turnPass {
	p := turnPass{mode: "none"}
	if c.External || c.IM || c.RootOrigin != "" && !validRootOrigin(c.RootOrigin) {
		return p
	}
	p.bound = c.Permission == "plain_chat" && c.Session != "" && c.Turn != ""
	background := c.Collaboration || c.Scheduled
	switch {
	case c.IngressID != "":
		if p.bound && c.WorkspaceWriteMode == "ingress" {
			p.mode = "ingress"
			p.execute = c.TrustMode == requireApproval || c.TrustMode == fullTrust
		}
	case c.Permission == "memory_upkeep" && c.origin() == originMemory && !background && c.Turn != "":
		p.upkeep = true
	case c.Permission == "full" && c.origin() == originOwner && !background && (c.WorkspaceWriteMode == "" || c.WorkspaceWriteMode == "none"):
		p.workspace = true
	case p.bound && c.WorkspaceWriteMode == "wait_once" && c.Collaboration && c.RootOrigin == originOwner && c.host != nil && c.host.card != nil && c.host.card.Kind == c.WorkspaceWriteMode:
		p.mode, p.internal, p.execute = c.WorkspaceWriteMode, true, true
	case p.bound:
		p.direct = !background && c.RootOrigin == originOwner && c.WorkspaceWriteMode == "direct"
		if p.direct || c.WorkspaceWriteMode == "continuation" &&
			(c.Collaboration && c.RootOrigin == originOwner || c.Scheduled && c.RootOrigin == originSchedule) {
			p.mode = c.WorkspaceWriteMode
			p.internal, p.workspace, p.execute = true, true, true
		}
	}
	return p
}

// SQL aliases s and origin denote the session and the authoritative input.
// A webhook thread is not the separate, private owner admission conversation.
const workbenchSession = `s.connector_kind IS NULL
  AND NOT EXISTS(SELECT FROM bot_webhook_deliveries h WHERE h.event_bound_at IS NOT NULL AND h.session_id=s.id)
  AND NOT EXISTS(SELECT FROM bot_webhook_deliveries d WHERE d.user_id=s.user_id AND d.session_id=s.id)`
const ownerInput = `origin.role='user' AND origin.queue_input @> '{"owner_workbench":true}'
  AND NOT origin.webhook_origin AND NOT (origin.queue_input ? 'source')`

// Historical imports can lack a turn. Live messages are not evidence until
// an uninterrupted, same-audience reply is durable.
const ownerReply = `SELECT FROM session_messages r WHERE r.session_id=origin.session_id AND r.reply_to_message_id=origin.id AND r.turn_id=origin.turn_id AND r.role='assistant'
 AND r.status='sent' AND r.history_audience='' AND NOT r.interrupted AND NOT r.webhook_origin AND NOT (r.queue_input ?| array['source','failed_source'])
 AND NOT EXISTS(SELECT FROM decisions d WHERE d.session_id=r.session_id AND d.id=r.id)`
const ownerExchangeComplete = `(origin.turn_id IS NULL OR EXISTS(` + ownerReply + ` AND NOT (r.queue_input ? 'sensitive')))`

// Completion bounds the pending suffix. It grants no access to the reply.
const ownerAnswered = `(origin.turn_id IS NULL OR origin.queue_input ? 'context_budget' OR EXISTS(` + ownerReply + `))`

const activeSession = ` FROM bot_sessions s JOIN users u ON u.id=s.user_id JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 WHERE s.user_id=$1 AND s.bot_id=$2 AND s.id=$3 AND s.active_turn_id=$4 AND s.status='running'
   AND u.subject=$5 AND u.deleted_at IS NULL AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL
   AND (s.active_turn_expires_at IS NULL OR s.active_turn_expires_at>clock_timestamp())`

func (c callContext) liveArgs() []any {
	return []any{c.Actor.UserID, c.Bot, c.Session, c.Turn, c.Actor.Subject}
}

// The same proof binds direct saves, search and Pai creation. Never
// substitute a different message, even within the current conversation.
func (c callContext) directInput(ctx context.Context, q querier) (id, content string) {
	err := q.QueryRowContext(ctx, `SELECT origin.id,origin.content FROM session_messages origin
       WHERE `+ownerInput+` AND origin.session_id=$3 AND origin.turn_id=$4 AND ($6='' OR origin.id=$6)
       AND origin.status IN ('sending','sent') AND EXISTS(SELECT`+activeSession+` AND `+workbenchSession+`)`,
		append(c.liveArgs(), c.SourceMessageID)...).Scan(&id, &content)
	mustUnlessNoRows(err)
	return
}

const cardBinding = ` FROM ` + deliveryCards + ` j
 WHERE (j.user_id,j.to_bot_id,j.delivery_session_id,j.turn_id)=($1,$2,$3,$4)
 AND EXISTS(SELECT` + activeSession + ` AND ` + workbenchSession + `)
 AND (j.task_id IS NULL OR EXISTS(SELECT FROM items i WHERE (i.user_id,i.id,i.epoch)=(j.user_id,j.task_id,j.task_epoch)))`
const runningCard = `j.status='running' AND j.lease_until>clock_timestamp()`
const scheduleRoot = ` FROM task_cards root JOIN scheduled_tasks r ON ` + currentOccurrence + `
 JOIN items i ON (i.user_id,i.id,i.epoch)=(root.user_id,root.task_id,root.task_epoch)
 WHERE root.user_id=j.user_id AND root.id=j.root_id AND root.from_kind='schedule' AND root.status='running'`

// Pending owner choices outlive their daily report. A later answer is
// bound to the accepted decision, never to the newest occurrence.
const periodicAnswer = `j.kind='receipt' AND j.from_kind='owner' AND j.grant_ref IS NULL
 AND EXISTS(SELECT FROM decisions d JOIN items i ON (i.user_id,i.id,i.epoch)=(d.user_id,d.task_id,d.task_epoch)
 JOIN task_cards root ON (root.user_id,root.id)=(d.user_id,j.root_id)
 JOIN scheduled_tasks r ON (r.user_id,r.id,r.task_id)=(root.user_id,root.schedule_id,i.id)
 WHERE (d.user_id,d.id,d.result_ref,d.session_id,d.task_id,d.task_epoch)=(j.user_id,j.reply_to_card_id,j.id,j.target_session_id,j.task_id,j.task_epoch)
 AND d.kind='task-question' AND d.status='accepted' AND root.status='done' AND root.id=j.parent_id
 AND r.schedule_kind<>'once' AND (i.bot_id,i.session_id)=(j.to_bot_id,j.target_session_id) AND i.status IN ` + taskActive + `)`
const openCard = `(j.origin<>'schedule' OR EXISTS(SELECT` + scheduleRoot + ` AND i.status NOT IN ('done','canceled')) OR ` + periodicAnswer + `)`

const periodicReport = `j.id=j.root_id AND j.origin='schedule' AND j.grant_ref IS NULL AND ` + runningCard + `
 AND EXISTS(SELECT` + scheduleRoot + ` AND r.schedule_kind<>'once' AND i.status IN ` + taskActive + `
 AND (root.scheduled_for_utc IS NULL OR r.enabled AND r.status='active' AND r.rule_revision=root.rule_revision)
 AND (i.bot_id,i.session_id)=(j.to_bot_id,j.target_session_id))`
const cardTurn = cardBinding + " AND " + openCard

const closedByCard = ` AND EXISTS(SELECT FROM task_events e WHERE (e.user_id,e.task_id,e.epoch)=(i.user_id,i.id,i.epoch)
 AND e.event_type='task.done' AND e.actor_kind='pai' AND e.actor_id=j.to_bot_id AND e.evidence_ref='turn:'||j.turn_id)`

// Only the result of the turn that closed this occurrence can outlive tool access.
const scheduleConclusion = `j.origin='schedule' AND ` + runningCard + ` AND j.grant_ref IS NULL
 AND EXISTS(SELECT` + scheduleRoot + ` AND i.status='done'
 AND (j.task_id,j.task_epoch,j.to_bot_id,j.target_session_id)=(root.task_id,root.task_epoch,root.to_bot_id,root.target_session_id)
 AND (i.bot_id,i.session_id)=(j.to_bot_id,j.target_session_id)
` + closedByCard + `)`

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
	if c.host != nil && !c.host.live(ctx, q) {
		return false
	}
	switch c.pass().mode {
	case "ingress":
		return ingressLive(ctx, q, c)
	case "wait_once":
		return exists(ctx, q, "SELECT"+activeSession+" AND "+workbenchSession+` AND EXISTS(SELECT FROM task_events w JOIN items i ON (i.user_id,i.id,i.epoch)=(w.user_id,w.task_id,w.epoch)
             WHERE w.user_id=$1 AND i.bot_id=$2 AND i.session_id=$3 AND w.activity_id=$6 AND w.event_type='wait.claimed' AND i.status IN `+taskActive+")", append(c.liveArgs(), c.host.card.Collaboration)...)
	case "continuation":
		origin, kind, _ := continuationSource(ctx, q, c)
		return origin == c.RootOrigin && (kind == "device_result") == c.DeviceReceipt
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

func admitWorkspaceOrigin(ctx context.Context, t *sql.Tx, call *callContext) {
	call.DeviceReceipt = false
	call.RootOrigin, call.WorkspaceWriteMode = call.origin(), "none"
	if !call.pass().bound || bindIngress(ctx, t, call) {
		return
	}
	if call.host != nil && call.host.card != nil && call.host.card.Kind == "wait_once" {
		call.RootOrigin, call.WorkspaceWriteMode, call.SourceTaskID = originOwner, call.host.card.Kind, call.host.card.Task
		requireWorkspaceTurn(ctx, t, *call)
		return
	}
	if call.Collaboration || call.Scheduled {
		origin, kind, task := continuationSource(ctx, t, *call)
		if origin == "" {
			return
		}
		call.RootOrigin, call.WorkspaceWriteMode = origin, "continuation"
		if call.pass().internal {
			call.DeviceReceipt = kind == "device_result"
			call.TaskID, call.SourceTaskID = task, task
		}
		return
	}
	mid, _ := call.directInput(ctx, t)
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
}
