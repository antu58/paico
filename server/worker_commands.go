package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"

	"github.com/antu58/paico/packages/protocol"
)

// The additive JSON fields also work with older runners, which ignore them.
type workerDecision struct {
	protocol.WorkerDecisionPayload
	QuestionTitle   string `json:"question_title,omitempty"`
	QuestionSummary string `json:"question_summary,omitempty"`
}
type workerJob struct {
	protocol.Job
	SessionRef    string           `json:"session_ref,omitempty"`
	ResumeHistory []workerDecision `json:"resume_history,omitempty"`
}
type workerQuestionWire struct {
	protocol.WorkerQuestionPayload
	SessionRef string `json:"session_ref,omitempty"`
}
type workerMessage struct {
	protocol.Message
	SessionRef string              `json:"session_ref,omitempty"`
	CommandID  string              `json:"command_id,omitempty"`
	DecisionID string              `json:"decision_id,omitempty"`
	Question   *workerQuestionWire `json:"question,omitempty"`
}

// Use explicit wire fields so protocol upgrades cannot introduce duplicate
// command_id or decision_id JSON tags.
type workerCommand struct {
	Type       string          `json:"type"`
	WorkerID   string          `json:"worker_id"`
	CommandID  string          `json:"command_id"`
	DecisionID string          `json:"decision_id"`
	Path       string          `json:"path,omitempty"`
	Job        *workerJob      `json:"job,omitempty"`
	Decision   *workerDecision `json:"decision,omitempty"`
}

func storeWorkerCommand(ctx context.Context, t *sql.Tx, job workerJob, kind, decisionID string, decision *workerDecision) {
	commandID := id()
	var payload any
	if kind == protocol.WorkerCancel {
		payload = map[string]string{"type": kind, "worker_id": job.ID, "command_id": commandID, "decision_id": decisionID, "path": job.Path}
	} else {
		payload = workerCommand{Type: kind, WorkerID: job.ID, CommandID: commandID, DecisionID: decisionID, Job: &job, Decision: decision}
		// A later decision supersedes earlier resumes, even for legacy
		// runners that did not send command ACKs.
		exec(ctx, t, `DELETE FROM worker_commands WHERE user_id=$1 AND worker_id=$2 AND command_type='worker_resume' AND decision_id<>$3`, job.UserID, job.ID, decisionID)
	}
	exec(ctx, t, `INSERT INTO worker_commands(id,user_id,node_id,worker_id,command_type,decision_id,payload)
        VALUES($1,$2,$3,$4,$5,$6,$7) ON CONFLICT(worker_id,command_type,decision_id) DO NOTHING`,
		commandID, job.UserID, job.NodeID, job.ID, kind, decisionID, string(mustJSON(payload)))
}

// Only a receipt on the currently authenticated node connection confirms
// durable acceptance; a socket write alone does not.
func (a *app) acknowledgeWorkerCommand(ctx context.Context, user, node, generation, worker, command string) {
	if !validID.MatchString(worker) || !validID.MatchString(command) {
		return
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		exec(ctx, t, `UPDATE worker_commands c SET delivered_at=now(),payload='{}'::jsonb
            WHERE c.user_id=$1 AND c.node_id=$2 AND c.worker_id=$3 AND c.id=$4 AND c.delivered_at IS NULL
              AND EXISTS(SELECT 1 FROM agent_nodes n WHERE n.user_id=$1 AND n.id=$2 AND n.connection_id=$5 AND n.online)`,
			user, node, worker, command, generation)
		exec(ctx, t, `DELETE FROM worker_commands c USING workers w
            WHERE (w.user_id,w.id)=(c.user_id,c.worker_id) AND c.user_id=$1 AND c.node_id=$2 AND c.worker_id=$3 AND c.id=$4
              AND c.delivered_at IS NOT NULL AND w.status IN ('succeeded','failed','canceled')`, user, node, worker, command)
	})
}

// Check under userLock before touching uploads, decisions or callbacks.
// A legacy start (never a result) can attest to a non-guided resume.
func currentWorkerAttempt(ctx context.Context, t *sql.Tx, user, node, generation, worker, decision string, legacyStart bool) bool {
	return exists(ctx, t, `SELECT FROM workers w JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id)
	WHERE w.user_id=$1 AND w.node_id=$2 AND w.id=$3 AND n.connection_id=$4 AND n.online AND `+workerEpoch+` AND w.status IN ('queued','running','waiting_user')
	AND (`+branchAttempt+`=$5 OR $6 AND $5='' AND NOT (w.resume_history->-1 ? 'guidance'))`,
		user, node, worker, generation, decision, legacyStart)
}

// ACK confirms durable queuing, not execution. Only a running frame or a
// question from the assigned connection proves that the resume has started.
func markWorkerResumeStarted(ctx context.Context, t *sql.Tx, user, node, worker, command, decision string) {
	exec(ctx, t, `UPDATE worker_commands SET started_at=now()
		WHERE user_id=$1 AND node_id=$2 AND worker_id=$3 AND command_type='worker_resume'
		  AND started_at IS NULL AND (id=$4 OR decision_id=$5 OR $4='' AND NOT EXISTS (
            SELECT FROM workers WHERE user_id=$1 AND id=$3 AND resume_history->-1 ? 'guidance'))`, user, node, worker, command, decision)
}

// A durable local queue may survive a disconnect, but it cannot resume a
// terminal or superseded decision. Resolve against the current generation.
func (a *app) reconcileWorkerCommands(ctx context.Context, user, node string, n *nodeConn, items []protocol.WorkerReconcileItem) bool {
	if len(items) > protocol.MaxWorkerSlots {
		return false
	}
	a.registerMu.Lock()
	defer a.registerMu.Unlock()
	// A previously acknowledged resume exists only on the device. Recheck
	// it against current decisions on re-enable, without dropping it now.
	if n.paused.Load() {
		if len(n.pendingReconcile)+len(items) <= protocol.MaxWorkerSlots {
			n.pendingReconcile = append(n.pendingReconcile, items...)
		}
		return true
	}
	var current bool
	results := make([]protocol.WorkerReconcileItem, 0, len(items))
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, user)
		current = exists(ctx, t, "SELECT 1 FROM agent_nodes WHERE user_id=$1 AND id=$2 AND connection_id=$3 AND online", user, node, n.generation)
		if !current {
			return
		}
		for _, item := range items {
			item.Status = "drop"
			if validID.MatchString(item.WorkerID) && (item.CommandID == "" || validID.MatchString(item.CommandID)) && (item.DecisionID == "" || validID.MatchString(item.DecisionID)) {
				var status string
				var pending bool
				err := t.QueryRowContext(ctx, `SELECT w.status,EXISTS(
					SELECT 1 FROM worker_commands c WHERE (c.user_id,c.node_id,c.worker_id)=(w.user_id,w.node_id,w.id)
					  AND c.command_type='worker_resume' AND c.started_at IS NULL
					  AND ($4='' OR c.id=$4 OR c.decision_id=$5) AND `+branchAttempt+`=$5 AND `+workerEpoch+`)
					FROM workers w WHERE w.user_id=$1 AND w.node_id=$2 AND w.id=$3`, user, node, item.WorkerID, item.CommandID, item.DecisionID).Scan(&status, &pending)
				if err != sql.ErrNoRows {
					must(err)
					switch {
					case status == "canceled":
						item.Status = "canceled"
					case (status == "queued" || status == "running") && pending:
						item.Status = "proceed"
					}
				}
			}
			results = append(results, item)
		}
	})
	// ACK-based command delivery remains independent of reconciliation:
	// cancellations are still drained at registration and pushed on commit.
	return current && n.sendControl(protocol.Message{Type: protocol.WorkerReconcileResult, Reconcile: results}) == nil
}

func (a *app) pushWorkerCommands(ctx context.Context, user, node string) {
	a.nodesMu.Lock()
	conn := a.nodes[nodeKey(user, node)]
	a.nodesMu.Unlock()
	if conn != nil && !a.deliverWorkerCommands(ctx, user, node, conn) {
		_ = conn.ws.Close()
	}
}

// The command mutex serializes the registration drain and decision handlers.
// A failed socket write leaves the command pending for the next connection.
func (a *app) deliverWorkerCommands(ctx context.Context, user, node string, n *nodeConn) bool {
	a.registerMu.Lock()
	defer a.registerMu.Unlock()
	n.commandMu.Lock()
	defer n.commandMu.Unlock()
	if !n.registered {
		return true
	}
	a.nodesMu.Lock()
	current := a.nodes[nodeKey(user, node)] == n
	a.nodesMu.Unlock()
	if !current {
		return false
	}
	rows, err := a.db.QueryContext(ctx, `SELECT c.payload FROM worker_commands c JOIN users u ON u.id=c.user_id AND (u.deleted_at IS NULL OR c.command_type='worker_cancel') JOIN workers w ON (w.user_id,w.id)=(c.user_id,c.worker_id) AND w.node_id=c.node_id
        WHERE c.user_id=$1 AND c.node_id=$2 AND c.delivered_at IS NULL AND c.started_at IS NULL
          AND ((c.command_type='worker_resume' AND NOT $3 AND w.status IN ('queued','running') AND `+workerEpoch+` AND c.decision_id=`+branchAttempt+`) OR (c.command_type='worker_cancel' AND w.status IN ('canceled','failed')))
        ORDER BY c.created_at,c.id`, user, node, n.paused.Load())
	if err != nil {
		log.Printf("read pending worker commands: %v", err)
		return false
	}
	var commands []json.RawMessage
	for rows.Next() {
		var cmd json.RawMessage
		if err = rows.Scan(&cmd); err != nil {
			rows.Close()
			return false
		}
		commands = append(commands, cmd)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return false
	}
	for _, cmd := range commands {
		if err = n.sendControl(cmd); err != nil {
			return false
		}
	}
	return true
}
