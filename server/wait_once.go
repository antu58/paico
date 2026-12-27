package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"time"
)

func (a *app) waitOnce(ctx context.Context, c callContext, i input) json.RawMessage {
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
		out = registerWait(ctx, t, c, epoch, i)
		receipt.save(ctx, t, string(out))
		onTransactionCommit(t, a.collaborationDispatcher().signal)
	})
	return out
}

func registerWait(ctx context.Context, t *sql.Tx, c callContext, epoch int64, i input) json.RawMessage {
	user, task, event := c.Actor.UserID, i.str("task_id"), i.str("event")
	var deadline time.Time
	require(json.Unmarshal(i["deadline"], &deadline) == nil && deadline.After(time.Now()), 400, "future RFC3339 deadline required")
	i["deadline"] = mustJSON(deadline.UTC())
	require(event == "task.done", 400, "unsupported wait event")
	scheduleFields(i, "task_id", "event", "deadline", "target_task_id", "dependent_activities")
	if ids := i["dependent_activities"]; ids != nil {
		var activities []string
		require(c.pass().direct && json.Unmarshal(ids, &activities) == nil && len(activities) > 0 && len(activities) <= 32, 403, "owner activity binding required")
		bound := branchActivities(ctx, t, user, c.Bot, c.Session, ` AND $4::jsonb ? w.id AND EXISTS(
 SELECT FROM session_messages m WHERE m.session_id=w.session_id AND m.id=w.message_id AND m.queue_input->>'activity_turn_id'=$5)`, string(ids), c.Turn)
		require(len(bound) == len(activities), 403, "activity outside this turn")
		i["dependent_activities"] = mustJSON(bound)
	}
	target := required(i.str("target_task_id"))
	require(target != task, 400, "cannot wait on self")
	var generation int64
	err := t.QueryRowContext(ctx, `SELECT epoch FROM items WHERE user_id=$1 AND id=$2`, user, target).Scan(&generation)
	require(err != sql.ErrNoRows, 404, "target task not found")
	must(err)
	i["target_epoch"] = mustJSON(generation)
	key := id()
	i["wait_id"] = jsonString(key)
	i["session_id"] = jsonString(c.Session)
	exec(ctx, t, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,actor_id,event_type,summary,evidence_ref)
 VALUES($1,$2,$3,$4,'pai',$5,'wait.pending',$6,$7)`, user, task, epoch, key, c.Bot, event, string(mustJSON(i)))
	touchTask(ctx, t, user, task, c.Session)
	return mustJSON(map[string]string{"wait_id": key, "status": "registered"})
}

// Compare the fact timestamp, not the time the host became available. A
// deadline tie belongs to the event. A late result cannot change a timeout.
const pendingWait = `SELECT e.user_id,s.id,s.bot_id,u.subject,e.activity_id,e.task_id,'',e.seq,
 (spec || '{"role":"reference"}'::jsonb || CASE WHEN hit.at <= deadline THEN '{"status":"event"}'::jsonb ELSE '{"status":"timeout"}'::jsonb END)::text
 FROM task_events e
 CROSS JOIN LATERAL (SELECT CASE WHEN e.event_type='wait.pending' THEN nullif(e.evidence_ref,'')::jsonb END AS spec) data
 CROSS JOIN LATERAL (SELECT (spec->>'deadline')::timestamptz AS deadline) timer
 JOIN items i ON (i.user_id,i.id,i.epoch,i.bot_id,i.session_id)=(e.user_id,e.task_id,e.epoch,e.actor_id,spec->>'session_id')
 JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
 JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
 JOIN users u ON u.id=s.user_id AND u.deleted_at IS NULL
 JOIN agent_nodes n ON (n.user_id,n.id)=(s.user_id,b.host_node_id) AND n.online AND n.connection_expires_at>clock_timestamp()
 LEFT JOIN LATERAL (
SELECT x.created_at AS at FROM task_events x
 WHERE x.user_id=e.user_id AND x.event_type='task.done' AND e.summary='task.done'
 AND x.task_id=spec->>'target_task_id' AND x.epoch=(spec->>'target_epoch')::bigint
  ORDER BY 1 LIMIT 1
 ) hit ON true
 WHERE e.event_type='wait.pending' AND e.evidence_ref<>'' AND i.status IN ` + taskActive + ` AND least(hit.at,deadline)<=clock_timestamp()
 AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND ` + workbenchSession + `
 AND s.active_turn_id IS NULL AND NOT EXISTS(SELECT FROM session_messages m WHERE m.session_id=s.id AND ` + foregroundRunnable + `)`

func (d *collaborationDispatcher) claimWait(ctx context.Context) *collaborationJob {
	a := d.app
	j := &collaborationJob{ID: id(), Kind: "wait_once", Turn: id()}
	var seq int64
	fields := []any{&j.User, &j.Session, &j.Bot, &j.Actor.Subject, &j.Collaboration, &j.Task, &j.Parent, &seq, &j.Body}
	err := a.db.QueryRowContext(ctx, pendingWait+" ORDER BY e.seq LIMIT 1").Scan(fields...)
	mustUnlessNoRows(err)
	if err != nil {
		return nil
	}
	j.Actor.UserID, j.Actor.Expires = j.User, time.Now().Add(11*time.Minute)
	candidate := &foregroundJob{p: j.Actor, bot: j.Bot, session: j.Session, turn: j.Turn, messageID: j.ID}
	preflight := a.offerHost(ctx, candidate, "internal")
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, j.User)
		err := t.QueryRowContext(ctx, pendingWait+" AND s.user_id=$1 AND s.id=$2 AND e.seq=$3 FOR UPDATE OF s,i", j.User, j.Session, seq).Scan(fields...)
		mustUnlessNoRows(err)
		if err != nil {
			return
		}
		if preflight.code != "" || a.recheckHost(ctx, t, candidate).code != "" {
			return
		}
		var event input
		must(json.Unmarshal([]byte(j.Body), &event))
		// Consume the private condition once. The visible claim needs a new
		// sequence number for readers that already saw the registration.
		changed(ctx, t, `WITH claimed AS (
		 UPDATE task_events SET evidence_ref=''
		 WHERE user_id=$1 AND task_id=$2 AND seq=$3 AND event_type='wait.pending' AND evidence_ref<>''
		 RETURNING user_id,task_id,epoch,activity_id
		)
		INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,event_type,summary)
		SELECT user_id,task_id,epoch,activity_id,'system','wait.claimed',$4 FROM claimed`, j.User, j.Task, seq, event.str("status"))
		if bound := event["dependent_activities"]; bound != nil {
			if event.str("status") == "timeout" {
				j.cancelable = branchActivities(ctx, t, j.User, j.Bot, j.Session, " AND $4::jsonb->>w.id="+branchAttempt, string(bound))
			}
			delete(event, "dependent_activities")
		}
		event["task"] = one(ctx, t, `SELECT code,title,description,summary FROM items WHERE user_id=$1 AND id=$2`, j.User, j.Task)
		j.Prompt = string(mustJSON(event))
		j.hostJob, candidate.host.card = candidate, j
		a.activateHost(ctx, t, candidate)
		touchTask(ctx, t, j.User, j.Task, j.Session)
	})
	if j.hostJob == nil {
		return nil
	}
	return j
}
