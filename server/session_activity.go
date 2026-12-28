package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"slices"

	"github.com/antu58/paico/packages/protocol"
)

// Called under the user lock, before stopping the model so its normal
// turn-only retry path cannot recreate a request. Cancel only owned branches, leaving unrelated
// turns and workers in a shared target session intact.
func stopSessionWork(ctx context.Context, t *sql.Tx, p actor, session string, stops *collaborationStops) ([]string, int) {
	user := p.UserID
	exec(ctx, t, "DELETE FROM pending_outputs WHERE user_id=$1 AND session_id=$2", user, session)
	var jobs []struct{ ID, Node, Path, Decision string }
	must(json.Unmarshal(many(ctx, t, `SELECT id,node_id AS node,local_path AS path,coalesce(pending_question_id,'') AS decision
		FROM workers WHERE user_id=$1 AND session_id=$2 AND status IN `+collaborationActive+` FOR UPDATE`, user, session), &jobs))
	var nodes []string
	for _, row := range jobs {
		job := workerJob{Job: protocol.Job{ID: row.ID, NodeID: row.Node, Path: row.Path, UserID: user}}
		cancelWorkerTx(ctx, t, job, session, firstConfigured(row.Decision, id()))
		if !slices.Contains(nodes, row.Node) {
			nodes = append(nodes, row.Node)
		}
	}
	var orders []struct{ ID string }
	must(json.Unmarshal(many(ctx, t, `SELECT id FROM `+deliveryCards+` c WHERE user_id=$1 AND to_kind='pai' AND (delivery_session_id=$2 OR (origin_session_id=$2 AND need_callback)) AND status IN ('pending','running') FOR UPDATE`, user, session), &orders))
	for _, order := range orders {
		stops.cancelTree(ctx, t, p, order.ID)
	}
	refreshSessionNeedsYou(ctx, t, user, session)
	releaseOrderSession(ctx, t, user, session)
	exec(ctx, t, `UPDATE bot_sessions SET updated_at=clock_timestamp() WHERE user_id=$1 AND id=$2`, user, session)
	return nodes, len(jobs)
}
