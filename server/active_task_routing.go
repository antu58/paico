package main

import (
	"context"
	"database/sql"
)

// Resolve the session from the actual worker. When callers supply multiple
// selectors they must all match the same row.
func resolveActiveTaskTarget(ctx context.Context, t *sql.Tx, user, bot, sourceSession string, i input) (session, workerID string) {
	var target, worker, task string
	scheduleString(i, "target_session_id", &target)
	scheduleString(i, "target_worker_id", &worker)
	scheduleString(i, "target_task_id", &task)
	require(target != "" || worker != "" || task != "", 400, "target task, session or worker required")
	for _, key := range []string{target, worker, task} {
		if key != "" {
			safeID(key)
		}
	}
	if task != "" {
		var active bool
		err := t.QueryRowContext(ctx, `SELECT s.id,i.status IN `+taskActive+` FROM items i
		 JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(i.user_id,i.bot_id,i.session_id)
		 JOIN bots b ON (b.user_id,b.id)=(i.user_id,i.bot_id)
		 WHERE i.user_id=$1 AND i.id=$2 AND i.bot_id=$3 AND ($4='' OR s.id=$4)
		 AND s.deleting_at IS NULL AND b.deleted_at IS NULL AND b.deleting_at IS NULL
		 AND ($5='' OR EXISTS(SELECT 1 FROM workers w WHERE w.user_id=i.user_id AND w.task_id=i.id AND w.id=$5 AND w.session_id=s.id))
		 FOR SHARE OF i,s`, user, task, bot, target, worker).Scan(&session, &active)
		require(err != sql.ErrNoRows, 403, "target task session unavailable")
		must(err)
		require(session != sourceSession, 403, "cannot route to the current session")
		require(active, 409, "target task already closed")
		return session, worker
	}
	err := t.QueryRowContext(ctx, `SELECT s.id,w.id FROM workers w
		JOIN bot_sessions s ON (s.user_id,s.bot_id,s.id)=(w.user_id,w.bot_id,w.session_id)
		JOIN bots b ON (b.user_id,b.id)=(s.user_id,s.bot_id)
		WHERE w.user_id=$1 AND w.bot_id=$2 AND ($3='' OR s.id=$3) AND ($4='' OR w.id=$4)
		  AND s.deleting_at IS NULL
		  AND b.deleted_at IS NULL AND b.deleting_at IS NULL
		ORDER BY (w.status IN `+collaborationActive+`) DESC,w.created_at DESC,w.id LIMIT 1 FOR SHARE OF w,s`,
		user, bot, target, worker).Scan(&session, &workerID)
	require(err != sql.ErrNoRows, 403, "target task session unavailable")
	must(err)
	require(session != sourceSession, 403, "cannot route to the current session")
	return
}

// Routing alone (a forward or a separate parent task) does not start the
// recipient's task. An implicit parent or reopened activity must be executable.
func checkCollaborationParent(ctx context.Context, t *sql.Tx, user, task string) {
	var status string
	err := t.QueryRowContext(ctx, "SELECT status FROM items WHERE user_id=$1 AND id=$2 FOR UPDATE", user, task).Scan(&status)
	require(err != sql.ErrNoRows, 403, "parent task unavailable")
	must(err)
	requireDoing(status)
}
