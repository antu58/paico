package eventbus

// SessionActivitySQL is shared by workspace snapshots, delta responses and
// session.updated delivery. Count the one-shot listener until the router
// atomically replaces it with a receipt. Claimed receipts are active turns.
const SessionActivitySQL = `(SELECT jsonb_build_object(
	'running', active OR workers+collaborations+receipts+queued>0,
	'active_turn',active,'running_workers',workers,'active_collaborations',collaborations,
	'pending_receipts',receipts,'queued_messages',queued)
 FROM (SELECT coalesce(bot_sessions.active_turn_id,'')<>'' AS active,
	(SELECT count(*) FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id
	 AND w.status IN ('queued','running','waiting_user')) AS workers,
	(SELECT count(*) FROM bot_collaborations c WHERE c.user_id=bot_sessions.user_id AND
	 ((c.origin_session_id=bot_sessions.id AND c.expect_reply) OR c.target_session_id=bot_sessions.id)
	 AND c.status IN ('queued','running','waiting_user')) AS collaborations,
	(SELECT count(*) FROM bot_collaboration_turns q WHERE q.user_id=bot_sessions.user_id AND q.session_id=bot_sessions.id
	 AND q.turn_id IS NULL AND q.kind IN ('receipt','worker_receipt')) +
	(SELECT count(*) FROM worker_completion_listeners l WHERE l.user_id=bot_sessions.user_id
	 AND l.session_id=bot_sessions.id AND l.terminal_at IS NOT NULL) AS receipts,
	(SELECT count(*) FROM session_messages m WHERE m.session_id=bot_sessions.id AND m.status='queued'
	 AND NOT (m.queue_input ? 'canceling') AND coalesce(m.queue_input->'source'->>'kind','')<>'collaboration') AS queued
 ) activity)`
