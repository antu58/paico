package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// A milestone has no card of its own. Its only destination is the requester
// on a live, callback-enabled owner branch; a receipt or grant is not a source.
const milestoneFrom = ` FROM task_cards c
 JOIN items i ON (i.user_id,i.id,i.epoch)=(c.user_id,c.task_id,c.task_epoch)
 JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(c.user_id,c.from_bot_id,c.origin_session_id)
 JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 JOIN users u ON u.id=s.user_id AND u.deleted_at IS NULL
 `
const milestoneSource = ` WHERE c.kind='request' AND c.from_kind='pai' AND c.need_callback
 AND c.origin='owner_workbench' AND c.grant_ref IS NULL AND i.status='doing'
 AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND ` + workbenchSession + `
 AND (c.to_kind='pai' OR c.to_kind='device' AND c.secret_refs='[]')`

const milestoneLive = milestoneSource + ` AND c.status='running' AND (c.to_kind='pai' OR
 EXISTS(SELECT FROM workers w WHERE (w.user_id,w.id,w.status)=(c.user_id,c.id,'running')))`

// Serialize version checks, the fact and its task.updated outbox entry under
// the account lock. No status transition or synthetic reverse edge.
func (a *app) recordMilestone(ctx context.Context, t *sql.Tx, user, card string, p protocol.WorkerMilestonePayload, call *callContext, node, generation string) bool {
	userLock(ctx, t, user)
	var task, actor, kind string
	var epoch int64
	if call != nil {
		requireWorkspaceTurn(ctx, t, *call)
		require(call.SourceMessageID == card && exists(ctx, t, "SELECT"+cardBinding+" AND j.id=$6 AND "+runningCard, append(call.liveArgs(), card)...), 403, "wrong source")
	}
	err := t.QueryRowContext(ctx, `SELECT c.task_id,c.task_epoch,c.to_kind,coalesce(c.to_bot_id,c.node_id)`+milestoneFrom+milestoneLive+`
 AND c.user_id=$1 AND c.id=$2 AND (($3='' AND c.to_kind='pai') OR
 (c.node_id=$3 AND EXISTS(SELECT FROM agent_nodes n WHERE (n.user_id,n.id,n.connection_id)=($1,$3,$4)
 AND n.online AND n.connection_expires_at>clock_timestamp()))) FOR UPDATE OF c,i`, user, card, node, generation).Scan(&task, &epoch, &kind, &actor)
	mustUnlessNoRows(err)
	if err != nil {
		return false
	}
	var prior []struct {
		Payload protocol.WorkerMilestonePayload
	}
	must(json.Unmarshal(many(ctx, t, `SELECT evidence_ref::jsonb AS payload FROM task_events
 WHERE user_id=$1 AND task_id=$2 AND epoch=$3 AND activity_id=$4 AND event_type='milestone' ORDER BY seq DESC`, user, task, epoch, card), &prior))
	for _, row := range prior {
		old := row.Payload
		if old.Key != p.Key {
			continue
		}
		if p.Version <= old.Version {
			return p.Version == old.Version && p.Digest == old.Digest
		}
		break
	}
	if len(prior) >= 16 {
		return false
	}
	p.Summary = a.collaborationSummary(a.sourceMask(ctx, t, user).text(p.Summary), 240)
	exec(ctx, t, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,activity_type,actor_kind,actor_id,event_type,summary,evidence_ref)
 VALUES($1,$2,$3,$4,CASE WHEN $5='pai' THEN 'collaboration' ELSE 'device_run' END,$5,$6,'milestone',$7,$8)`,
		user, task, epoch, card, kind, actor, p.Summary, string(mustJSON(p)))
	exec(ctx, t, "UPDATE items SET last_activity_at=clock_timestamp() WHERE user_id=$1 AND id=$2", user, task)
	onTransactionCommit(t, a.collaborationDispatcher().signal)
	return true
}

func (a *app) workerMilestone(ctx context.Context, user, node, generation, worker string, p protocol.WorkerMilestonePayload) bool {
	var ok bool
	tx(ctx, a.db, func(t *sql.Tx) { ok = a.recordMilestone(ctx, t, user, worker, p, nil, node, generation) })
	return ok
}

const pendingMilestone = `SELECT c.user_id,s.id,s.bot_id,u.subject,c.id,c.task_id,coalesce(c.parent_id,''),e.seq,e.evidence_ref
 ` + milestoneFrom + `
 JOIN agent_nodes n ON (n.user_id,n.id)=(s.user_id,b.host_node_id) AND n.online AND n.connection_expires_at>clock_timestamp()
 JOIN LATERAL (SELECT seq,evidence_ref FROM task_events m
 WHERE (user_id,task_id,epoch,activity_id)=(c.user_id,c.task_id,c.task_epoch,c.id)
 AND CASE WHEN event_type='milestone' THEN NOT (evidence_ref::jsonb ? 'claimed') AND NOT EXISTS(
 SELECT FROM task_events w WHERE (w.user_id,w.task_id,w.epoch)=(m.user_id,m.task_id,m.epoch)
 AND w.event_type IN ('wait.pending','wait.claimed') AND w.summary='milestone'
 AND CASE WHEN w.event_type IN ('wait.pending','wait.claimed') THEN w.evidence_ref::jsonb->>'card_id'=c.id
 AND w.evidence_ref::jsonb->>'milestone_key'=m.evidence_ref::jsonb->>'milestone_key' END
 AND NOT EXISTS(SELECT FROM task_events prev WHERE (prev.user_id,prev.task_id,prev.epoch,prev.activity_id)=(m.user_id,m.task_id,m.epoch,m.activity_id)
 AND prev.seq<m.seq AND CASE WHEN prev.event_type='milestone' THEN prev.evidence_ref::jsonb->>'milestone_key'=m.evidence_ref::jsonb->>'milestone_key' END)) END
 ORDER BY seq LIMIT 1) e ON true
 ` + milestoneLive + `
 AND s.active_turn_id IS NULL AND NOT EXISTS(SELECT FROM session_messages m WHERE m.session_id=s.id AND ` + foregroundRunnable + `)`

func (d *collaborationDispatcher) claimSignal(ctx context.Context, kind, query string) *collaborationJob {
	a := d.app
	j := &collaborationJob{ID: id(), Kind: kind, Turn: id()}
	var seq int64
	fields := []any{&j.User, &j.Session, &j.Bot, &j.Actor.Subject, &j.Collaboration, &j.Task, &j.Parent, &seq, &j.Body}
	err := a.db.QueryRowContext(ctx, query+" ORDER BY e.seq LIMIT 1").Scan(fields...)
	mustUnlessNoRows(err)
	if err != nil {
		return nil
	}
	j.Actor.UserID, j.Actor.Expires = j.User, time.Now().Add(11*time.Minute)
	candidate := &foregroundJob{p: j.Actor, bot: j.Bot, session: j.Session, turn: j.Turn, messageID: j.ID}
	preflight := a.offerHost(ctx, candidate, "internal")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, j.User)
		err := t.QueryRowContext(ctx, query+" AND s.user_id=$1 AND s.id=$2 AND e.seq=$3 FOR UPDATE OF s", j.User, j.Session, seq).Scan(fields...)
		mustUnlessNoRows(err)
		if err != nil {
			return
		}
		if preflight.code != "" || a.recheckHost(ctx, t, candidate).code != "" {
			return
		}
		if kind == "wait_once" {
			changed(ctx, t, `UPDATE task_events SET event_type='wait.claimed',evidence_ref=$4 WHERE user_id=$1 AND task_id=$2 AND seq=$3 AND event_type='wait.pending'`, j.User, j.Task, seq, j.Body)
			var event input
			must(json.Unmarshal([]byte(j.Body), &event))
			event["task"] = one(ctx, t, `SELECT code,title,description,summary FROM items WHERE user_id=$1 AND id=$2`, j.User, j.Task)
			j.Prompt = string(mustJSON(event))
		} else {
			changed(ctx, t, `UPDATE task_events SET evidence_ref=(evidence_ref::jsonb||'{"claimed":true}')::text WHERE user_id=$1 AND task_id=$2 AND seq=$3`, j.User, j.Task, seq)
			var event map[string]any
			must(json.Unmarshal([]byte(j.Body), &event))
			event["event"], event["role"], event["status"] = "milestone", "reference", "running"
			event["activity"], event["task_id"] = j.Collaboration, j.Task
			j.Prompt = string(mustJSON(event))
		}
		j.hostJob, candidate.host.card = candidate, j
		a.activateHost(ctx, t, candidate)
		if kind == "wait_once" {
			touchTask(ctx, t, j.User, j.Task, j.Session)
		}
	})
	if j.hostJob == nil {
		return nil
	}
	return j
}
