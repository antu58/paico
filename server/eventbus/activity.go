package eventbus

// The reverse edge retains the request's immutable return address. Only a
// private device receipt follows the same execution into its owner's topic.
const DeliveryCardsSQL = `(SELECT raw.*,CASE WHEN raw.kind='receipt' AND raw.from_kind='device'
 AND raw.origin='owner_workbench' AND raw.grant_ref IS NULL AND raw.parent_id IS NULL
 THEN coalesce((SELECT w.session_id FROM workers w WHERE (w.user_id,w.id,w.bot_id,w.task_id,w.task_epoch)=
   (raw.user_id,raw.reply_to_card_id,raw.to_bot_id,raw.task_id,raw.task_epoch)),raw.target_session_id)
 ELSE raw.target_session_id END AS delivery_session_id FROM task_cards raw)`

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
	(SELECT count(*) FROM ` + DeliveryCardsSQL + ` q WHERE q.user_id=bot_sessions.user_id AND q.delivery_session_id=bot_sessions.id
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
