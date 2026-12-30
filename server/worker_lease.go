package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"slices"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/internal/region"
	"github.com/lib/pq"
)

const workerEpoch = `(w.task_id IS NULL OR EXISTS(SELECT FROM items i
    WHERE (i.user_id,i.id,i.epoch)=(w.user_id,w.task_id,w.task_epoch) AND i.status<>'canceled'))`

const pendingResume = `EXISTS(SELECT FROM worker_commands c
    WHERE (c.user_id,c.node_id,c.worker_id)=(w.user_id,w.node_id,w.id)
    AND c.command_type='worker_resume' AND c.started_at IS NULL`

func validWorkerSnapshot(m protocol.Message) bool {
	if m.WorkerRuntimeV1 && m.ActiveWorkerIDs == nil || m.ActiveWorkerIDs != nil && (len(*m.ActiveWorkerIDs) > protocol.MaxWorkerSlots || slices.ContainsFunc(*m.ActiveWorkerIDs, func(id string) bool { return !validID.MatchString(id) })) {
		return false
	}
	if len(m.Reconcile) > 2*protocol.MaxWorkerSlots {
		return false
	}
	for _, v := range m.Reconcile {
		if !validID.MatchString(v.WorkerID) || v.DecisionID != "" && !validID.MatchString(v.DecisionID) || v.CommandID != "" && !validID.MatchString(v.CommandID) {
			return false
		}
	}
	return true
}

// The user lock serializes registration, heartbeat, cancellation and terminal
// commits. A result in transit proves liveness without claiming a live process.
func (n *nodeConn) reconcileWorkers(ctx context.Context, t *sql.Tx, user, node string, m protocol.Message, register bool) (failed []string, drop []protocol.WorkerReconcileItem, retry bool) {
	if !register && m.ActiveWorkerIDs == nil && len(n.recovering) == 0 {
		n.missingWorkers = nil
		return
	}
	active := map[string]bool{}
	if m.ActiveWorkerIDs != nil {
		for _, id := range *m.ActiveWorkerIDs {
			active[id] = true
		}
	}
	attempts := map[string]string{}
	results := map[[2]string]bool{}
	if n.workerRuntime {
		for _, item := range m.Reconcile {
			if item.Status == "result" || item.Status == "question" {
				results[[2]string{item.WorkerID, item.DecisionID}] = true
			} else {
				attempts[item.WorkerID] = item.DecisionID
			}
		}
	}
	var rows []struct {
		ID, Decision, Status            string
		Expired, Durable, Unsent, Valid bool
	}
	must(json.Unmarshal(many(ctx, t, `SELECT w.id,w.status,`+branchAttempt+` AS decision,
        w.updated_at<=now()-$3::interval AS expired,`+pendingResume+`) AS durable,
        `+pendingResume+` AND c.delivered_at IS NULL) AS unsent,`+workerEpoch+` AS valid
        FROM workers w WHERE user_id=$1 AND node_id=$2 AND status IN ('queued','running','waiting_user') FOR UPDATE`, user, node, protocol.WorkerLease.String()), &rows))
	var live, missing, lost, expired []string
	if register {
		n.recovering = map[string]string{}
	}
	for _, w := range rows {
		prior, unknown := n.recovering[w.ID]
		reconnect := register || unknown && prior == w.Decision
		seen := active[w.ID] && (!n.workerRuntime || attempts[w.ID] == w.Decision)
		if w.Valid && seen {
			delete(active, w.ID)
		} else if register && n.workerRuntime && w.Valid && w.Durable && active[w.ID] {
			// Core has already issued a newer decision. Retire only the old
			// attempt before unfreezing the queue, keeping the ID reusable.
			drop = append(drop, protocol.WorkerReconcileItem{WorkerID: w.ID, DecisionID: attempts[w.ID], Status: "superseded"})
			delete(active, w.ID)
		}
		if w.Status == "waiting_user" {
			continue
		}
		switch {
		case !w.Valid:
			lost = append(lost, w.ID)
		case reconnect && w.Expired && !w.Durable:
			expired = append(expired, w.ID)
			if seen {
				active[w.ID] = true
			}
		case seen || results[[2]string{w.ID, w.Decision}]:
			live = append(live, w.ID)
		case reconnect && m.ActiveWorkerIDs == nil:
			n.recovering[w.ID] = w.Decision
			continue
		case reconnect && !w.Durable:
			lost = append(lost, w.ID)
		case !register && n.workerRuntime && w.Unsent && len(m.Reconcile) < protocol.MaxWorkerSlots:
			// A full host left this resume unacknowledged. Retry only the
			// durable command, never the original dispatch.
			retry = true
		case m.ActiveWorkerIDs != nil && !w.Unsent:
			missing = append(missing, w.ID)
			if w.Expired && slices.Contains(n.missingWorkers, w.ID) {
				lost = append(lost, w.ID)
			}
		}
		delete(n.recovering, w.ID)
	}
	n.missingWorkers = missing
	if len(live) > 0 {
		exec(ctx, t, `UPDATE workers SET updated_at=now() WHERE user_id=$1 AND node_id=$2 AND id=ANY($3)`, user, node, pq.Array(live))
	}
	failWorkerLeases(ctx, t, user, lost, "host_lost")
	failWorkerLeases(ctx, t, user, expired, "disconnect_expired")
	if register && n.workerRuntime {
		for id := range active {
			drop = append(drop, protocol.WorkerReconcileItem{WorkerID: id, DecisionID: attempts[id], Status: "drop"})
		}
	}
	return append(lost, expired...), drop, retry
}

func failWorkerLeases(ctx context.Context, t *sql.Tx, user string, workers []string, code string) {
	if len(workers) == 0 {
		return
	}
	f := protocol.ExecutionFailure(code, 0, userLanguage(ctx, t, user) == region.English).WithDiagnostics(protocol.WorkerDiagnostics{Stage: "reconcile"})
	exec(ctx, t, `UPDATE workers SET status='failed',log_summary=$3,failure=$4,updated_at=now()
        WHERE user_id=$1 AND id=ANY($2) AND status IN ('queued','running')`, user, pq.Array(workers), f.Reason, storedFailure(f, "dispatch"))
	for _, worker := range workers {
		syncWorker(ctx, t, user, worker)
	}
}

// Age is measured from the last proof, not from detection of a dead socket.
// A durable, never-started resume remains subject to command reconciliation.
func expireDisconnected(ctx context.Context, t *sql.Tx, user, node string) []string {
	var jobs []string
	must(t.QueryRowContext(ctx, `SELECT coalesce(array_agg(w.id),'{}') FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
        WHERE w.user_id=$1 AND w.node_id=$2 AND NOT n.online AND w.status IN ('queued','running')
        AND w.updated_at<=now()-$3::interval AND NOT `+pendingResume+`)`, user, node, protocol.WorkerLease.String()).Scan(pq.Array(&jobs)))
	failWorkerLeases(ctx, t, user, jobs, "disconnect_expired")
	return jobs
}

func (a *app) reapWorkerLeases(ctx context.Context) {
	defer func() {
		if v := recover(); v != nil {
			log.Printf("event=worker_lease_scan error=%T", v)
		}
	}()
	var nodes []struct{ User, Node string }
	must(json.Unmarshal(many(ctx, a.db, `SELECT DISTINCT w.user_id AS "User",w.node_id AS "Node" FROM workers w
        JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
        WHERE NOT n.online AND w.status IN ('queued','running') AND w.updated_at<=now()-$1::interval
        AND NOT `+pendingResume+`) LIMIT 64`, protocol.WorkerLease.String()), &nodes))
	for _, n := range nodes {
		var failed []string
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, n.User)
			failed = expireDisconnected(ctx, t, n.User, n.Node)
		})
		a.finalizeFailedWorkers(n.User, failed)
	}
}
