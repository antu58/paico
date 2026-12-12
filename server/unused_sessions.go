package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

// A history projection may hide only a pristine, ordinary conversation.
// The immutable schema has no "draft session" flag: prefer retaining a row
// whenever there is any evidence of a real conversation or a system origin.
// Foreground queue entries are session_messages; collaboration turns have a
// separate durable queue. Neither a status filter nor a message count alone
// is sufficient to identify an unused session.
const unusedChatSession = `(
	$session.title IN ('','新会话') AND NOT $session.title_customized
	AND $session.status='idle' AND $session.active_turn_id IS NULL
	AND NOT $session.needs_you AND NOT $session.has_unread AND $session.unread_count=0
	AND $session.deleting_at IS NULL AND $session.closed_at IS NULL
	AND $session.last_message_preview='' AND $session.last_message_at=$session.created_at
	AND $session.connector_kind IS NULL AND $session.connector_id IS NULL AND $session.external_chat_id IS NULL
	AND $session.source_bot_id IS NULL AND $session.collaboration_id IS NULL
	AND $session.external_session_id='' AND $session.engine_generation=0 AND $session.engine_handoff IS NULL
	AND $session.active_turn_engine IS NULL AND $session.active_turn_generation IS NULL
	AND $session.close_after_turn_id IS NULL
	AND $session.bootstrap_state IS NULL AND $session.group_state IS NULL
	AND $session.execution_state IS NULL AND $session.project_relation_state IS NULL AND $session.workspace_action_state IS NULL
` + unreferencedChatSession + `
)`

// A deleting attachment still represents an unfinished cleanup operation,
// not a deleted row. Keep it visible until the remote deletion succeeds.
// Also reject an explicit new ID if historical references survived deletion
// of its former session (e.g. a Webhook's reusable session mapping).
const unreferencedChatSession = `
	AND NOT EXISTS (SELECT 1 FROM session_messages m WHERE m.session_id=$session.id)
	AND NOT EXISTS (SELECT 1 FROM session_attachments a WHERE a.user_id=$session.user_id AND a.session_id=$session.id)
	AND NOT EXISTS (SELECT 1 FROM items i WHERE i.user_id=$session.user_id AND i.session_id=$session.id)
	AND NOT EXISTS (SELECT 1 FROM workers w WHERE w.user_id=$session.user_id AND w.session_id=$session.id)
	AND NOT EXISTS (SELECT 1 FROM bot_collaborations c WHERE c.user_id=$session.user_id AND (c.origin_session_id=$session.id OR c.target_session_id=$session.id))
	AND NOT EXISTS (SELECT 1 FROM bot_collaboration_turns q WHERE q.user_id=$session.user_id AND q.session_id=$session.id)
	AND NOT EXISTS (SELECT 1 FROM scheduled_tasks t WHERE t.user_id=$session.user_id AND t.session_id=$session.id)
	AND NOT EXISTS (SELECT 1 FROM user_notifications n WHERE n.user_id=$session.user_id AND ((n.resource_type='session' AND n.resource_id=$session.id) OR n.retry_payload->>'session_id'=$session.id))
	AND NOT EXISTS (SELECT 1 FROM connectors c WHERE c.user_id=$session.user_id AND (c.default_session_id=$session.id OR c.last_session_id=$session.id))
	AND NOT EXISTS (SELECT 1 FROM bot_webhook_deliveries d WHERE d.user_id=$session.user_id AND d.session_id=$session.id)
	AND NOT EXISTS (SELECT 1 FROM bot_webhook_event_sessions e WHERE e.user_id=$session.user_id AND e.session_id=$session.id)
	AND NOT EXISTS (SELECT 1 FROM connector_conversations c WHERE c.user_id=$session.user_id AND c.session_id=$session.id)
	AND NOT EXISTS (SELECT 1 FROM connector_inbox i WHERE i.user_id=$session.user_id AND i.session_id=$session.id)
	AND NOT EXISTS (SELECT 1 FROM bot_memory_events e WHERE e.user_id=$session.user_id AND e.source_session_id=$session.id)
`

// Alias is always a fixed SQL identifier supplied by the caller.
func unusedChatSessionSQL(alias string) string {
	return strings.ReplaceAll(unusedChatSession, "$session.", alias+".")
}

func visibleChatSessionSQL(alias string) string {
	return " AND NOT " + unusedChatSessionSQL(alias)
}

const sessionIDConflict = "SESSION_ID_CONFLICT: session ID is already in use"

// Explicit IDs are not normalized or silently ignored. Old clients can omit
// the field entirely; malformed values are never used to allocate a new ID.
func optionalSessionID(i input, field string) string {
	raw, ok := i[field]
	if !ok {
		return ""
	}
	var key string
	require(json.Unmarshal(raw, &key) == nil && validID.MatchString(key), 400, "INVALID_SESSION_ID: invalid "+field)
	return key
}

func optionalClientMessageID(i input) string {
	raw, ok := i["client_message_id"]
	if !ok {
		return ""
	}
	var key *string
	require(json.Unmarshal(raw, &key) == nil && key != nil && len(*key) > 0 && len(*key) <= 128 && *key == strings.TrimSpace(*key) && !strings.ContainsRune(*key, 0),
		400, "INVALID_CLIENT_MESSAGE_ID: invalid client_message_id")
	return *key
}

// Caller holds the account lock. The global PK also arbitrates simultaneous
// attempts from different accounts; never update an existing row on collision.
func (a *app) insertChatSession(ctx context.Context, q querier, p actor, bot, key, title string) bool {
	require(a.owner(ctx, q, p), 403, "user access denied")
	require(a.botAccess(ctx, q, p, bot), 403, "Pai access denied")
	require(exists(ctx, q, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleting_at IS NULL", p.UserID, bot), 409, deletionInProgress)
	d := a.platformChatDefaults()
	result, err := q.ExecContext(ctx, `INSERT INTO bot_sessions(id,user_id,bot_id,title,chat_engine,chat_model,chat_thinking)
		SELECT $4,$1,$3,$5,$6,$7,$8 FROM users WHERE id=$1 AND subject=$2 ON CONFLICT(id) DO NOTHING`,
		p.UserID, p.Subject, bot, key, sessionTitle(title), d.Engine, d.Model, d.Thinking)
	must(err)
	n, err := result.RowsAffected()
	must(err)
	if n == 1 {
		require(exists(ctx, q, `SELECT 1 FROM bot_sessions WHERE id=$1`+strings.ReplaceAll(unreferencedChatSession, "$session.", "bot_sessions."), key), 409, sessionIDConflict)
	}
	return n == 1
}

// Only a writable conversation in this exact scope may be examined for
// replay. Foreign IDs use the same conflict response as other collisions.
func (a *app) lockRequestedChatSession(ctx context.Context, t *sql.Tx, p actor, bot, key string) {
	var locked string
	err := t.QueryRowContext(ctx, `SELECT bot_sessions.id FROM bot_sessions JOIN bots b ON (b.user_id,b.id)=(bot_sessions.user_id,bot_sessions.bot_id)
		WHERE bot_sessions.user_id=$1 AND bot_sessions.bot_id=$2 AND bot_sessions.id=$3 AND bot_sessions.deleting_at IS NULL
		AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND EXISTS(SELECT 1 FROM users WHERE id=$1 AND subject=$4)
		FOR UPDATE OF bot_sessions`, p.UserID, bot, key, p.Subject).Scan(&locked)
	require(err != sql.ErrNoRows, 409, sessionIDConflict)
	must(err)
}
