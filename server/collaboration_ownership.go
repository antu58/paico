package main

import (
	"context"
	"database/sql"
)

// A shared conversation can handle requests from many orders, each owning
// its own device jobs and child orders. Receipts continue their parent's work.
const queueCollaborationOwner = `coalesce(CASE q.kind
	WHEN 'request' THEN q.collaboration_id
	WHEN 'worker_receipt' THEN (SELECT w.collaboration_id FROM workers w WHERE w.user_id=q.user_id AND w.id=q.worker_id)
	WHEN 'receipt' THEN (SELECT child.parent_id FROM bot_collaborations child WHERE child.user_id=q.user_id AND child.id=q.collaboration_id)
	END, s.collaboration_id)`

func turnCollaboration(ctx context.Context, t *sql.Tx, user, session, turn string) string {
	var owner string
	must(t.QueryRowContext(ctx, `SELECT coalesce(`+queueCollaborationOwner+`,'') FROM bot_sessions s
		LEFT JOIN bot_collaboration_turns q ON q.user_id=s.user_id AND q.session_id=s.id AND q.turn_id=$3
		WHERE s.user_id=$1 AND s.id=$2`, user, session, turn).Scan(&owner))
	return owner
}

func assignWorkerCollaboration(ctx context.Context, t *sql.Tx, user, worker string, origins []dispatchOrigin) {
	if len(origins) == 0 {
		return
	}
	owner := turnCollaboration(ctx, t, user, origins[0].Session, origins[0].Turn)
	if owner != "" {
		changed(ctx, t, `UPDATE workers SET collaboration_id=$3,root_origin=(SELECT root_origin FROM bot_collaborations WHERE user_id=$1 AND id=$3) WHERE user_id=$1 AND id=$2`, user, worker, owner)
	}
	if origin, ok := ctx.Value(workspaceOriginContextKey{}).(string); ok && validRootOrigin(origin) {
		// A directly routed external update must not inherit a more
		// privileged collaboration merely because it addressed that session.
		changed(ctx, t, "UPDATE workers SET root_origin=$3 WHERE user_id=$1 AND id=$2", user, worker, origin)
	}
}

const collaborationHasPending = `(
	(s.collaboration_id IS NOT DISTINCT FROM c.id AND (s.needs_you OR skiff_session_pending(s.id)))
	OR EXISTS(SELECT 1 FROM workers w WHERE w.user_id=c.user_id AND w.session_id=s.id AND coalesce(w.collaboration_id,s.collaboration_id)=c.id AND w.status IN ` + collaborationActive + `)
	OR EXISTS(SELECT 1 FROM worker_completion_listeners l JOIN workers w ON (w.user_id,w.id)=(l.user_id,l.worker_id)
		WHERE l.user_id=c.user_id AND l.session_id=s.id AND l.terminal_at IS NOT NULL AND coalesce(w.collaboration_id,s.collaboration_id)=c.id)
	OR EXISTS(SELECT 1 FROM bot_collaborations child WHERE child.user_id=c.user_id AND child.parent_id=c.id AND child.expect_reply AND child.status IN ` + collaborationActive + `)
	OR EXISTS(SELECT 1 FROM bot_collaboration_turns q WHERE q.user_id=c.user_id AND q.session_id=s.id AND ` + queueCollaborationOwner + `=c.id AND q.turn_id IS NULL)
)`
