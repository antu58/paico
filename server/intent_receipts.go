package main

import (
	"context"
	"database/sql"
	"encoding/hex"
)

// A receipt identifies an admission, not an attempt or a content hash. Only
// the request fingerprint is compared, never used to identify another intent.
// All callers hold userLock and have checked the current actor's authority.
// Keep the fence if a queued message is canceled; remove it with its session.
type intentReceipt struct{ user, bot, session, scope, key, fingerprint string }

func (r intentReceipt) lookup(ctx context.Context, t *sql.Tx) string {
	if r.key == "" {
		return ""
	}
	var hash, result string
	err := t.QueryRowContext(ctx, `SELECT request_hash,result_id FROM session_intent_receipts WHERE user_id=$1 AND bot_id=$2 AND session_id IS NOT DISTINCT FROM nullif($3,'') AND scope=$4 AND intent_key=$5`, r.user, r.bot, r.session, r.scope, r.key).Scan(&hash, &result)
	if err == sql.ErrNoRows {
		return ""
	}
	must(err)
	require(hash == r.fingerprint, 409, "INTENT_CONFLICT: intent ID already used for a different request")
	return result
}
func (r intentReceipt) save(ctx context.Context, t *sql.Tx, id string) {
	if r.key != "" {
		exec(ctx, t, `INSERT INTO session_intent_receipts(user_id,bot_id,session_id,scope,intent_key,request_hash,result_id) VALUES($1,$2,nullif($3,''),$4,$5,$6,$7)`, r.user, r.bot, r.session, r.scope, r.key, r.fingerprint, id)
	}
}

type toolIntentContext struct{}

func toolIntent(ctx context.Context) intentReceipt {
	r, _ := ctx.Value(toolIntentContext{}).(intentReceipt)
	return r
}
func withToolIntent(ctx context.Context, c callContext, tool, key string, args input) context.Context {
	if key == "" {
		return ctx
	}
	_, err := hex.DecodeString(key)
	require(len(key) == 64 && err == nil, 400, "invalid tool operation ID")
	// Only the trusted callback grant supplies the actor, origin and source
	// message; never accept these scope fields from MCP tool arguments.
	if c.SourceMessageID == "" && (c.Session == "" || c.Turn == "") {
		return ctx
	}
	origin := firstConfigured(c.ScheduleOccurrence, c.SourceMessageID)
	if origin == "" {
		origin = c.Turn
	}
	hash := digest(string(mustJSON([]any{tool, c.origin(), c.Project, args})))
	return context.WithValue(ctx, toolIntentContext{}, intentReceipt{c.Actor.UserID, c.Bot, c.Session, "tool:" + origin, key, hash})
}
func chatIntentHash(message, delivery string, attachments []string, options input, localFiles []localFileRef) string {
	if attachments == nil {
		attachments = []string{}
	}
	parts := []any{message, delivery, attachments, options}
	// Keep pre-existing attachment/text receipts replayable after an upgrade.
	if len(localFiles) > 0 {
		parts = append(parts, localFiles)
	}
	return digest(string(mustJSON(parts)))
}
