package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"time"

	"github.com/antu58/paico/packages/protocol"
)

// The additive JSON fields also work with older runners, which ignore them.
type workerDecision struct {
	protocol.WorkerDecisionPayload
	AnswerMessage   string `json:"answer_message_id,omitempty"` // internal, stripped before delivery
	QuestionTitle   string `json:"question_title,omitempty"`
	QuestionSummary string `json:"question_summary,omitempty"`
}
type workerJob struct {
	protocol.Job
	Documents     []cardDocument   `json:"document_inputs,omitempty"` // internal; resolved only for the authorized device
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

const currentResume = `c.command_type='worker_resume' AND w.status IN ('queued','running') AND ` + workerEpoch + ` AND c.decision_id=` + branchAttempt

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
	rows, err := a.db.QueryContext(ctx, `SELECT c.payload,CASE WHEN c.payload->'job' ? 'document_inputs' OR jsonb_path_exists(c.payload,'$.job.resume_history[*].answer_message_id') THEN u.subject ELSE '' END FROM worker_commands c JOIN users u ON u.id=c.user_id AND (u.deleted_at IS NULL OR c.command_type='worker_cancel') JOIN workers w ON (w.user_id,w.id)=(c.user_id,c.worker_id) AND w.node_id=c.node_id
        WHERE c.user_id=$1 AND c.node_id=$2 AND c.delivered_at IS NULL AND c.started_at IS NULL
          AND ((NOT $3 AND `+currentResume+`) OR (c.command_type='worker_cancel' AND w.status IN ('canceled','failed')))
        ORDER BY c.created_at,c.id`, user, node, n.paused.Load())
	if err != nil {
		log.Printf("read pending worker commands: %v", err)
		return false
	}
	type pending struct {
		payload json.RawMessage
		subject string
	}
	var commands []pending
	for rows.Next() {
		var cmd pending
		if err = rows.Scan(&cmd.payload, &cmd.subject); err != nil {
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
		if cmd.subject != "" {
			var resume workerCommand
			if json.Unmarshal(cmd.payload, &resume) != nil || resume.Job == nil || resume.Decision == nil || len(resume.Job.ResumeHistory) == 0 {
				return false
			}
			if n.loadingAnswers == nil {
				n.loadingAnswers = map[string]bool{}
			}
			if !n.loadingAnswers[resume.CommandID] {
				n.loadingAnswers[resume.CommandID] = true
				go a.sendResumeWithAnswers(actor{UserID: user, Subject: cmd.subject}, node, n, resume)
			}
			continue
		}
		if err = n.sendControl(cmd.payload); err != nil {
			return false
		}
	}
	return true
}

// The device can also be the source computer. Let its reader handle the
// artifact RPC rather than blocking registration or heartbeat on itself.
// A failed read leaves the same durable command pending, never a partial job.
func (a *app) sendResumeWithAnswers(p actor, node string, n *nodeConn, cmd workerCommand) {
	defer func() {
		n.commandMu.Lock()
		delete(n.loadingAnswers, cmd.CommandID)
		n.commandMu.Unlock()
		if v := recover(); v != nil {
			log.Printf("worker resume original command=%s error=%T", cmd.CommandID, v)
		}
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	valid := func() bool {
		return !n.paused.Load() && exists(ctx, a.db, `SELECT FROM worker_commands c JOIN workers w ON (w.user_id,w.id,w.node_id)=(c.user_id,c.worker_id,c.node_id)
 JOIN agent_nodes n ON (n.user_id,n.id)=(w.user_id,w.node_id) JOIN users u ON u.id=w.user_id
 WHERE c.user_id=$1 AND c.node_id=$2 AND c.id=$3 AND c.delivered_at IS NULL AND c.started_at IS NULL AND c.worker_id=$6
 AND n.connection_id=$4 AND n.online AND n.connection_expires_at>clock_timestamp() AND n.owner_subject=$5 AND u.subject=$5 AND u.deleted_at IS NULL
 AND `+currentResume, p.UserID, node, cmd.CommandID, n.generation, p.Subject, cmd.WorkerID)
	}
	if !valid() {
		return
	}
	a.readWithOriginals(ctx, p, func(t *sql.Tx, reads *textReads) {
		for i := range cmd.Job.ResumeHistory {
			d := &cmd.Job.ResumeHistory[i]
			if d.AnswerMessage == "" {
				continue
			}
			var raw []byte
			err := t.QueryRowContext(ctx, `SELECT m.queue_input->'full_text' FROM workers w JOIN decisions d ON (d.user_id,d.target_id,d.session_id)=(w.user_id,w.id,w.session_id)
 JOIN session_messages m ON (m.session_id,m.queue_input->>'quoted_message_id')=(d.session_id,d.id)
 WHERE w.user_id=$1 AND w.node_id=$2 AND w.id=$3 AND d.kind='worker-decision' AND d.status='accepted'
 AND d.payload_json#>>'{card,worker_decision,question_id}'=$4 AND m.id=$5 AND m.role='user'
 AND m.queue_input#>>'{full_text,session_id}'=w.session_id AND m.queue_input#>>'{full_text,bot_id}'=w.bot_id
 AND NOT m.queue_input ?| array['canceling','sensitive']`, p.UserID, node, cmd.WorkerID, d.QuestionID, d.AnswerMessage).Scan(&raw)
			mustUnlessNoRows(err)
			require(err == nil && len(raw) > 0, 403, topicDenied)
			d.CustomInput = reads.resolve("", raw)
		}
	})
	if len(cmd.Job.Documents) > 0 {
		p.Expires, _ = ctx.Deadline()
		cmd.Job.Task += a.workerDocuments(ctx, p, cmd.Job.Documents)
		cmd.Job.Documents = nil
	}
	history := cmd.Job.ResumeHistory
	for i := range history {
		history[i].AnswerMessage = ""
	}
	cmd.Decision = &history[len(history)-1]
	if cmd.Decision.QuestionID != cmd.DecisionID {
		return
	}
	if err := n.send(cmd, valid); err != nil && err != context.Canceled && err != errDevicePaused {
		_ = n.ws.Close()
	}
}
