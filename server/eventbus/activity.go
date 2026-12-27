package eventbus

// SessionActivitySQL is shared by workspace snapshots, delta responses and
// session.updated delivery. Claimed receipts are already active turns.
const SessionActivitySQL = `(SELECT jsonb_build_object(
	'running', active OR workers+collaborations+receipts+queued>0,
	'active_turn',active,'running_workers',workers,'active_collaborations',collaborations,
	'pending_receipts',receipts,'queued_messages',queued)
 FROM (SELECT coalesce(bot_sessions.active_turn_id,'')<>'' AS active,
	(SELECT count(*) FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id
	 AND w.status IN ('queued','running','waiting_user')) AS workers,
	(SELECT count(*) FROM task_cards c WHERE c.kind='request' AND c.to_kind='pai' AND c.user_id=bot_sessions.user_id AND
	 ((c.origin_session_id=bot_sessions.id AND c.need_callback) OR c.target_session_id=bot_sessions.id)
	 AND c.status IN ('pending','running')) AS collaborations,
	(SELECT count(*) FROM task_cards q WHERE q.user_id=bot_sessions.user_id AND q.target_session_id=bot_sessions.id
	 AND q.status='pending' AND q.kind='receipt') AS receipts,
	(SELECT count(*) FROM session_messages m WHERE m.session_id=bot_sessions.id AND m.status='queued'
	 AND NOT (m.queue_input ? 'canceling') AND coalesce(m.queue_input->'source'->>'kind','')<>'collaboration') AS queued
    OFFSET 0
 ) activity)`

// Keep the count subqueries in one lateral row. OFFSET 0 prevents PostgreSQL
// from substituting a separate copy for every use in status and JSON.
const SessionFromSQL = ` FROM bot_sessions CROSS JOIN LATERAL (
    SELECT ` + SessionActivitySQL + ` AS runtime_activity OFFSET 0
) live `
const SessionStatusSQL = `CASE WHEN (live.runtime_activity->>'running')::boolean THEN 'running' ELSE 'idle' END`
