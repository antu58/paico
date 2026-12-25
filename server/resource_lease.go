package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"

	"github.com/lib/pq"
)

// The account lock serializes lease admission, dispatch and wait registration.
// Operation replay never changes the lease generation or extends its deadline.
func (a *app) coordinate(ctx context.Context, c callContext, tool string, i input) json.RawMessage {
	var out json.RawMessage
	user, task := c.Actor.UserID, i.str("task_id")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		requireWorkspaceTurn(ctx, t, c)
		var epoch int64
		err := t.QueryRowContext(ctx, `SELECT epoch FROM items WHERE user_id=$1 AND id=$2 AND bot_id=$3 AND session_id=$4 AND status IN `+taskActive+` FOR UPDATE`, user, task, c.Bot, c.Session).Scan(&epoch)
		require(err != sql.ErrNoRows, 403, "active task in this session required")
		must(err)
		receipt := toolIntent(ctx)
		if saved := receipt.lookup(ctx, t); saved != "" {
			out = json.RawMessage(saved)
			return
		}
		if tool == "resource_lease" {
			out = resourceLease(ctx, t, c, epoch, i)
		} else {
			out = registerWait(ctx, t, c, epoch, i)
		}
		receipt.save(ctx, t, string(out))
		onTransactionCommit(t, a.collaborationDispatcher().signal)
	})
	return out
}

type deviceLease struct {
	ID       string    `json:"lease_id,omitempty"`
	Task     string    `json:"task_id,omitempty"`
	Bot      string    `json:"bot_id,omitempty"`
	Session  string    `json:"session_id,omitempty"`
	Device   string    `json:"device"`
	Resource string    `json:"resource"`
	Expires  time.Time `json:"expires_at,omitzero"`
	Worker   string    `json:"worker_id,omitempty"`
	Status   string    `json:"status,omitempty"`
}

// The lease follows one specific execution past TTL until its device reports
// a result. Losing the connection alone is not proof the process has exited.
const leaseEnd = `CASE WHEN l.event_type='resource.lease' THEN CASE WHEN l.evidence_ref::jsonb ? 'worker_id' THEN 'infinity'::timestamptz
 WHEN l.evidence_ref::jsonb->>'status'='released' THEN (l.evidence_ref::jsonb->>'expires_at')::timestamptz
 ELSE least((l.evidence_ref::jsonb->>'expires_at')::timestamptz,(SELECT min(x.created_at) FROM task_events x WHERE
 (x.user_id,x.task_id,x.epoch)=(l.user_id,l.task_id,l.epoch) AND x.event_type IN ('task.done','task.canceled'))) END END`

func currentLease(ctx context.Context, t *sql.Tx, user string, i input) deviceLease {
	l := deviceLease{Device: required(i.str("node_id")), Resource: required(i.str("resource")), Status: "free"}
	var data []byte
	err := t.QueryRowContext(ctx, `SELECT evidence_ref FROM task_events l WHERE user_id=$1 AND event_type='resource.lease' AND summary=$2
 AND CASE WHEN event_type='resource.lease' THEN evidence_ref::jsonb->>'device' END=$3 AND `+leaseEnd+`>clock_timestamp()`, user, l.Resource, l.Device).Scan(&data)
	mustUnlessNoRows(err)
	if err == nil {
		must(json.Unmarshal(data, &l))
		l.Status = "busy"
	}
	return l
}

func resourceLease(ctx context.Context, t *sql.Tx, c callContext, epoch int64, i input) json.RawMessage {
	user, task, op := c.Actor.UserID, i.str("task_id"), i.str("op")
	var ttl int
	timed := op == "acquire" || op == "renew"
	require(timed == (i["ttl_seconds"] != nil) && (!timed || json.Unmarshal(i["ttl_seconds"], &ttl) == nil) && (op == "renew" || op == "release") == (i["lease_id"] != nil), 400, "invalid lease parameters")
	l := currentLease(ctx, t, user, i)
	if op == "inspect" || op == "acquire" && l.ID != "" {
		return mustJSON(l)
	}
	if op == "acquire" {
		l.ID, l.Task, l.Bot, l.Session, l.Status = id(), task, c.Bot, c.Session, "acquired"
	} else {
		require(l.ID == i.str("lease_id") && l.Task == task && l.Bot == c.Bot && l.Session == c.Session, 409, "not lease holder")
		l.Status = "renewed"
		if op == "release" {
			require(l.Worker == "", 409, "execution still active")
			l.Status = "released"
		}
	}
	l.Expires = time.Now().UTC().Add(time.Duration(ttl) * time.Second)
	data := mustJSON(l)
	if op == "acquire" {
		exec(ctx, t, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,actor_id,event_type,summary,evidence_ref) VALUES($1,$2,$3,$4,'pai',$5,'resource.lease',$6,$7)`, user, task, epoch, l.ID, c.Bot, l.Resource, string(data))
	} else {
		changed(ctx, t, `UPDATE task_events SET evidence_ref=$4 WHERE user_id=$1 AND task_id=$2 AND epoch=$3 AND activity_id=$5 AND event_type='resource.lease'`, user, task, epoch, string(data), l.ID)
	}
	return data
}

// Terminal database state alone can be a disconnect. Only the assigned
// device's result or an authoritative active set confirms the handoff.
func (a *app) releaseFinishedLeases(ctx context.Context, t *sql.Tx, user, node, worker string, active []string) {
	result, err := t.ExecContext(ctx, `UPDATE task_events l SET evidence_ref=((l.evidence_ref::jsonb-'worker_id')||jsonb_build_object('expires_at',clock_timestamp(),'status','released'))::text
    FROM workers w WHERE l.user_id=$1 AND l.event_type='resource.lease' AND w.user_id=l.user_id AND w.task_id=l.task_id AND w.node_id=$2
    AND w.status IN ('succeeded','failed','canceled') AND (w.id=$3 OR $3='' AND w.id<>ALL($4))
    AND CASE WHEN l.event_type='resource.lease' THEN l.evidence_ref::jsonb->>'worker_id'=w.id END`, user, node, worker, pq.Array(active))
	must(err)
	n, err := result.RowsAffected()
	must(err)
	if n > 0 {
		onTransactionCommit(t, a.collaborationDispatcher().signal)
	}
}

func pinLease(ctx context.Context, t *sql.Tx, c callContext, task, node, lease, worker string) {
	require(c.pass().internal && c.RootOrigin == originOwner && c.WorkspaceWriteMode != "milestone", 403, "owner lease required")
	res, err := t.ExecContext(ctx, `UPDATE task_events l SET evidence_ref=(evidence_ref::jsonb||jsonb_build_object('worker_id',$7::text))::text
 WHERE user_id=$1 AND task_id=$2 AND activity_id=$3 AND actor_id=$4 AND event_type='resource.lease'
 AND CASE WHEN event_type='resource.lease' THEN evidence_ref::jsonb->>'session_id'=$5 AND evidence_ref::jsonb->>'device'=$6 AND NOT evidence_ref::jsonb ? 'worker_id' END
 AND `+leaseEnd+`>clock_timestamp()`, c.Actor.UserID, task, lease, c.Bot, c.Session, node, worker)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	require(n == 1, 409, "resource lease unavailable")
}
