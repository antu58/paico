package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
	"unicode/utf8"
)

func visibleChatSessionSQL(alias string) string {
	return " AND " + alias + ".activated_at IS NOT NULL"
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

func validClientMessageID(key string) bool {
	return len(key) > 0 && len(key) <= 128 && utf8.ValidString(key) && key == strings.TrimSpace(key) && !strings.ContainsRune(key, 0)
}

func optionalClientMessageID(i input) string {
	raw, ok := i["client_message_id"]
	if !ok {
		return ""
	}
	var key *string
	require(json.Unmarshal(raw, &key) == nil && key != nil && validClientMessageID(*key),
		400, "INVALID_CLIENT_MESSAGE_ID: invalid client_message_id")
	return *key
}

// Caller holds the account lock. The global PK also arbitrates simultaneous
// attempts from different accounts; never update an existing row on collision.
func (a *app) insertChatSession(ctx context.Context, q querier, p actor, bot, key, title string) bool {
	require(a.owner(ctx, q, p), 403, "user access denied")
	require(a.botAccess(ctx, q, p, bot), 403, "Pai access denied")
	require(exists(ctx, q, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleting_at IS NULL", p.UserID, bot), 409, deletionInProgress)
	d := a.initialChat(ctx, q, p.UserID, bot)
	result, err := q.ExecContext(ctx, `INSERT INTO bot_sessions(id,user_id,bot_id,title,chat_engine,chat_model,chat_thinking,chat_binding,activated_at)
		SELECT $4,$1,$3,$5,$6,$7,$8,$9,CASE WHEN $5 IN ('新会话','New chat') THEN NULL ELSE now() END FROM users WHERE id=$1 AND subject=$2 ON CONFLICT(id) DO NOTHING`,
		p.UserID, p.Subject, bot, key, localizedSessionTitle(ctx, q, p.UserID, title), d.Engine, d.Model, d.Thinking, d.Binding)
	must(err)
	n, err := result.RowsAffected()
	must(err)
	if n == 1 {
		// A webhook mapping may survive session deletion. A client-selected
		// ID cannot adopt that external channel.
		require(!exists(ctx, q, `SELECT FROM bot_webhook_deliveries WHERE event_bound_at IS NOT NULL AND user_id=$1 AND session_id=$2
		   UNION ALL SELECT FROM connectors WHERE user_id=$1 AND (default_session_id=$2 OR last_session_id=$2)`, p.UserID, key), 409, sessionIDConflict)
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
