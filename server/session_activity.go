package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/antu58/paico/packages/protocol"
	"github.com/lib/pq"
)

// Called under the user lock, before stopping the model so its normal
// turn-only retry path cannot recreate a request. Cancel only owned branches, leaving unrelated
// turns and workers in a shared target session intact.
func stopSessionWork(ctx context.Context, t *sql.Tx, p actor, session string, stops *collaborationStops) ([]string, int) {
	user := p.UserID
	exec(ctx, t, "DELETE FROM pending_outputs WHERE user_id=$1 AND session_id=$2", user, session)
	nodes, count := cancelWorkers(ctx, t, user, "execution_canceled", `(w.session_id=$2 OR (w.task_id,w.task_epoch) IN (
        SELECT task_id,task_epoch FROM workers WHERE user_id=$1 AND session_id=$2 AND task_id IS NOT NULL AND status IN `+collaborationActive+`))`, session)
	var orders []struct{ ID string }
	must(json.Unmarshal(many(ctx, t, `SELECT id FROM `+deliveryCards+` c WHERE user_id=$1 AND to_kind='pai' AND (delivery_session_id=$2 OR (origin_session_id=$2 AND need_callback)) AND status IN ('pending','running') FOR UPDATE`, user, session), &orders))
	for _, order := range orders {
		stops.cancelTree(ctx, t, p, order.ID)
	}
	refreshSessionNeedsYou(ctx, t, user, session)
	releaseOrderSession(ctx, t, user, session)
	exec(ctx, t, `UPDATE bot_sessions SET updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2`, user, session)
	return nodes, count
}

func cancelWorkers(ctx context.Context, t *sql.Tx, user, cause, scope string, args ...any) ([]string, int) {
	var jobs []struct{ ID, Node, Path, Session, Decision string }
	must(json.Unmarshal(many(ctx, t, `SELECT w.id,w.node_id AS node,w.local_path AS path,coalesce(w.session_id,'') AS session,coalesce(w.pending_question_id,'') AS decision
        FROM workers w WHERE w.user_id=$1 AND w.status IN `+collaborationActive+` AND `+scope+` FOR UPDATE OF w`, append([]any{user}, args...)...), &jobs))
	var nodes []string
	for _, row := range jobs {
		job := workerJob{Job: protocol.Job{ID: row.ID, NodeID: row.Node, Path: row.Path, UserID: user}}
		stopWorkerTx(ctx, t, job, row.Session, firstConfigured(row.Decision, id()), cause, "", "")
		if !slices.Contains(nodes, row.Node) {
			nodes = append(nodes, row.Node)
		}
	}
	return nodes, len(jobs)
}

func (a *app) stopWorkers(ctx context.Context, t *sql.Tx, user, cause, scope string, args ...any) int {
	nodes, count := cancelWorkers(ctx, t, user, cause, scope, args...)
	for _, node := range nodes {
		onTransactionCommit(t, func() { a.workerCanceled(context.WithoutCancel(ctx), user, node) })
	}
	return count
}

// Every resume has a new question ID. A stale panel can never cancel a
// later attempt, a newly dispatched sibling, or a pending owner decision.
const workerStopID = `coalesce(nullif(w.resume_history->-1->>'question_id',''),w.id)`

func (a *app) stopSelectedWorkers(ctx context.Context, p actor, session string, raw json.RawMessage, call *callContext) map[string]any {
	var ids []string
	require(json.Unmarshal(raw, &ids) == nil && len(ids) > 0, 400, "select activities to stop")
	for _, id := range ids {
		safeID(id)
	}
	var count int
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		var bot string
		if call != nil {
			require(call.pass().direct && call.Session == session, 403, "activity outside cancellation scope")
			requireWorkspaceTurn(ctx, t, *call)
			bot = call.Bot
		} else {
			err := t.QueryRowContext(ctx, `SELECT bot_id FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3 AND deleting_at IS NULL`, p.UserID, p.Subject, session).Scan(&bot)
			require(err != sql.ErrNoRows, 404, "session not found")
			must(err)
		}
		count = a.stopWorkers(ctx, t, p.UserID, "execution_canceled", `w.session_id=$2 AND w.bot_id=$3 AND w.status IN ('queued','running')
		 AND `+workerStopID+`=ANY($4) AND EXISTS(SELECT FROM agent_nodes n WHERE n.user_id=w.user_id AND n.id=w.node_id AND n.owner_subject=$5)`,
			session, bot, pq.Array(ids), p.Subject)
	})
	return map[string]any{"canceled_workers": count}
}

const sameWorkerTask = `(w.id=$2 OR (w.task_id,w.task_epoch)=(SELECT task_id,task_epoch FROM workers WHERE user_id=$1 AND id=$2))`

// A session can contain independent tasks. Select the exact originating
// dispatch, then stop its generation across nodes, including pending siblings.
const turnWorkers = `EXISTS(SELECT FROM workers origin
        JOIN bot_sessions s ON (s.user_id,s.id,s.active_turn_id)=(origin.user_id,origin.session_id,$3)
        WHERE origin.user_id=$1 AND origin.session_id=$2
        AND (origin.id=w.id OR (origin.task_id,origin.task_epoch)=(w.task_id,w.task_epoch))
        AND (EXISTS(SELECT FROM session_messages m WHERE m.session_id=$2 AND m.id=origin.message_id AND m.queue_input->>'activity_turn_id'=$3)
        OR EXISTS(SELECT FROM task_cards c WHERE c.user_id=$1 AND c.id=origin.collaboration_id AND c.turn_id=$3)))`
