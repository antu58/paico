package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// Called only for an accepted successful terminal transition. Paths and file
// hashes are available on demand, not copied into task history or prompts.
func recordReview(ctx context.Context, t *sql.Tx, user string, m protocol.Message) {
	var receipt struct{ Review protocol.WorkspaceReview }
	if json.Unmarshal(m.Payload, &receipt) != nil {
		return
	}
	pin := receipt.Review
	if pin.ID != m.WorkerID || len(pin.Version) != 64 || len(pin.Baseline) != 64 || pin.ExpiresAt <= time.Now().Unix() {
		return
	}
	pin.Changes = nil
	pin.Diff = ""
	exec(ctx, t, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,event_type,evidence_ref)
 SELECT user_id,task_id,epoch,activity_id,'device','review.ready',$4 FROM task_events
 WHERE user_id=$1 AND activity_id=$2 AND epoch=$3 AND event_type='review.requested'`, user, m.WorkerID, pin.Epoch, string(mustJSON(pin)))
}

const openReview = `e.event_type='review.ready' AND NOT EXISTS(SELECT FROM task_events x
 WHERE (x.user_id,x.task_id,x.activity_id,x.epoch)=(e.user_id,e.task_id,e.activity_id,e.epoch)
 AND x.event_type IN ('review.applied','review.discarded'))`

const liveReview = openReview + ` AND CASE WHEN e.event_type='review.ready' THEN (e.evidence_ref::jsonb->>'expires_at')::bigint>extract(epoch FROM now()) END`

// Owner API only: neither a tool call nor a successful worker receipt can
// authorize publication. Hold the task generation through the bounded RPC.
func (a *app) workerReview(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx := who(r), r.Context()
	worker := safeID(r.PathValue("id"))
	i := readInput(w, r)
	scheduleFields(i, "action", "version", "epoch")
	action := i.str("action")
	require(action == "inspect" || action == "apply" || action == "discard", 400, "invalid review action")
	var result protocol.WorkspaceReview
	var replay bool
	tx(ctx, a.db, func(t *sql.Tx) {
		var node, generation, task string
		var epoch int64
		err := t.QueryRowContext(ctx, `SELECT w.node_id,n.connection_id,i.id,i.epoch FROM workers w
 JOIN items i ON (i.user_id,i.id,i.epoch)=(w.user_id,w.task_id,w.task_epoch)
 JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
 WHERE w.user_id=$1 AND w.id=$2 AND w.status='succeeded' AND n.online AND n.owner_subject=$3 FOR UPDATE OF i`, p.UserID, worker, p.Subject).Scan(&node, &generation, &task, &epoch)
		require(err != sql.ErrNoRows, 409, "review unavailable")
		must(err)
		var data []byte
		err = t.QueryRowContext(ctx, `SELECT e.evidence_ref FROM task_events e WHERE e.user_id=$1 AND e.task_id=$2 AND e.activity_id=$3 AND e.epoch=$4 AND `+openReview, p.UserID, task, worker, epoch).Scan(&data)
		require(err != sql.ErrNoRows, 409, "review unavailable")
		must(err)
		var pin protocol.WorkspaceReview
		must(json.Unmarshal(data, &pin))
		require(pin.ExpiresAt > time.Now().Unix(), 409, "review expired")
		if action != "inspect" {
			var expected int64
			require(json.Unmarshal(i["epoch"], &expected) == nil && expected == epoch && i.str("version") == pin.Version, 409, "review changed")
		}
		a.nodesMu.Lock()
		n := a.nodes[nodeKey(p.UserID, node)]
		a.nodesMu.Unlock()
		require(n != nil && n.reviewSupported && n.generation == generation && n.expiresAt.Load() > time.Now().UnixNano(), 409, "review device offline")
		m := n.deviceRPC(ctx, protocol.Message{Type: protocol.ReviewRequest, UserID: p.UserID, NodeID: node, ConnectionID: generation, WorkerID: worker, Status: action, Payload: data}, 30*time.Second, "REVIEW")
		require(m.Error != "workspace_conflict", 409, "workspace conflict")
		require(m.WorkerID == worker, 409, "review unavailable")
		switch m.Error {
		case "already_applied":
			action, replay = "apply", true
		case "already_discarded":
			action, replay = "discard", true
		default:
			require(m.Error == "" && m.Status == action && json.Unmarshal(m.Payload, &result) == nil && result.ID == worker && result.Version == pin.Version && result.Epoch == epoch, 409, "review unavailable")
		}
		if action != "inspect" {
			event := "review.applied"
			if action == "discard" {
				event = "review.discarded"
			}
			exec(ctx, t, `INSERT INTO task_events(user_id,task_id,epoch,activity_id,actor_kind,event_type,evidence_ref) VALUES($1,$2,$3,$4,'owner',$5,$6)`, p.UserID, task, epoch, worker, event, pin.Version)
			settleDispatch(ctx, t, p.UserID, task)
		}
	})
	require(!replay, 409, "review already settled")
	w.Header().Set("Cache-Control", "no-store")
	jsonOut(w, 200, result)
}
