package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

// A wait is a task event, not a synthetic delegation or a schedule. Pin the
// exact generation at registration, including a lease released before claim.
func registerWait(ctx context.Context, t *sql.Tx, c callContext, epoch int64, i input) json.RawMessage {
	user, task, event := c.Actor.UserID, i.str("task_id"), i.str("event")
	var deadline time.Time
	require(json.Unmarshal(i["deadline"], &deadline) == nil && deadline.After(time.Now()), 400, "future RFC3339 deadline required")
	i["deadline"] = mustJSON(deadline.UTC())
	switch event {
	case "task.done":
		scheduleFields(i, "task_id", "event", "deadline", "target_task_id")
		target := required(i.str("target_task_id"))
		require(target != task, 400, "cannot wait on self")
		var generation int64
		err := t.QueryRowContext(ctx, `SELECT epoch FROM items WHERE user_id=$1 AND id=$2`, user, target).Scan(&generation)
		require(err != sql.ErrNoRows, 404, "target task not found")
		must(err)
		i["target_epoch"] = mustJSON(generation)
	case "resource.released":
		scheduleFields(i, "task_id", "event", "deadline", "node_id", "resource")
		l := currentLease(ctx, t, user, i)
		i["lease_id"] = jsonString(l.ID)
	case "milestone":
		scheduleFields(i, "task_id", "event", "deadline", "card_id", "milestone_key")
		card, key := required(i.str("card_id")), required(i.str("milestone_key"))
		require(exists(ctx, t, "SELECT"+milestoneFrom+milestoneSource+` AND c.status IN ('pending','running') AND c.user_id=$1 AND c.id=$2 AND c.task_id=$3 AND s.id=$4`, user, card, task, c.Session), 409, "inactive milestone source")
		// Own the first occurrence instead of scheduling a second native wake.
		require(!exists(ctx, t, `SELECT FROM task_events WHERE user_id=$1 AND task_id=$2 AND epoch=$3 AND activity_id=$4
   AND CASE WHEN event_type='milestone' THEN evidence_ref::jsonb->>'milestone_key'=$5 AND evidence_ref::jsonb ? 'claimed' END`, user, task, epoch, card, key), 409, "already delivered")
	}
	key := id()
	i["wait_id"] = jsonString(key)
	i["session_id"] = jsonString(c.Session)
	exec(ctx, t, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,actor_id,event_type,summary,evidence_ref)
 VALUES($1,$2,$3,$4,'pai',$5,'wait.pending',$6,$7)`, user, task, epoch, key, c.Bot, event, string(mustJSON(i)))
	return mustJSON(map[string]string{"wait_id": key, "status": "registered"})
}

// Compare the fact timestamp, not the time the host became available. A
// deadline tie belongs to the event. A late result cannot change a timeout.
const pendingWait = `SELECT e.user_id,s.id,s.bot_id,u.subject,e.activity_id,e.task_id,'',e.seq,
 (spec || '{"role":"reference"}'::jsonb || CASE WHEN hit.at <= deadline THEN coalesce(hit.payload,'{}')||'{"status":"event"}'::jsonb ELSE '{"status":"timeout"}'::jsonb END)::text
 FROM task_events e
 CROSS JOIN LATERAL (SELECT CASE WHEN e.event_type='wait.pending' THEN e.evidence_ref::jsonb END AS spec) data
 CROSS JOIN LATERAL (SELECT (spec->>'deadline')::timestamptz AS deadline) timer
 JOIN items i ON (i.user_id,i.id,i.epoch,i.bot_id,i.session_id)=(e.user_id,e.task_id,e.epoch,e.actor_id,spec->>'session_id')
 JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
 JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 JOIN users u ON u.id=s.user_id AND u.deleted_at IS NULL
 JOIN agent_nodes n ON (n.user_id,n.id)=(s.user_id,b.host_node_id) AND n.online AND n.connection_expires_at>clock_timestamp()
 LEFT JOIN LATERAL (
  SELECT x.created_at AS at, CASE WHEN x.event_type='milestone' THEN x.evidence_ref::jsonb END AS payload FROM task_events x
  WHERE x.user_id=e.user_id AND x.event_type=e.summary AND (
   (e.summary='task.done' AND x.task_id=spec->>'target_task_id' AND x.epoch=(spec->>'target_epoch')::bigint) OR
   (e.summary='milestone' AND x.task_id=e.task_id AND x.epoch=e.epoch AND x.activity_id=spec->>'card_id'
    AND CASE WHEN x.event_type='milestone' THEN x.evidence_ref::jsonb->>'milestone_key'=spec->>'milestone_key' END))
  UNION ALL SELECT ` + leaseEnd + `,NULL FROM task_events l WHERE e.summary='resource.released' AND l.user_id=e.user_id AND l.event_type='resource.lease' AND l.activity_id=spec->>'lease_id'
  UNION ALL SELECT e.created_at,NULL WHERE spec->>'lease_id'=''
  ORDER BY 1 LIMIT 1
 ) hit ON true
 WHERE e.event_type='wait.pending' AND i.status IN ` + taskActive + ` AND least(hit.at,deadline)<=clock_timestamp()
 AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND ` + workbenchSession + `
 AND s.active_turn_id IS NULL AND NOT EXISTS(SELECT FROM session_messages m WHERE m.session_id=s.id AND ` + foregroundRunnable + `)`
