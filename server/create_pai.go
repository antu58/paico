package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"
)

func isSecretary(ctx context.Context, q querier, user, bot string) bool {
	return exists(ctx, q, `SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND kind='secretary' AND is_protected AND deleted_at IS NULL AND deleting_at IS NULL`, user, bot)
}

// Recheck the authenticated identity and the original turn under the same
// account lock as insertion. Model arguments never determine either.
func (a *app) authorizeCreatePai(ctx context.Context, t *sql.Tx, call callContext) {
	p := call.Actor
	require(a.owner(ctx, t, p) && isSecretary(ctx, t, p.UserID, call.Bot) &&
		call.RootOrigin == originOwner && call.WorkspaceWriteMode == "direct" && call.workspaceMode() == "direct" &&
		!call.External && !call.IM && !call.Scheduled && !call.Collaboration && call.Project == "" &&
		call.Webhook == (webhookTurn{}) && (call.Permission == "plain_chat" || call.Permission == "full"),
		403, "仅艾拉在主人工作台直发会话中可以创建派派")
	workspaceSessionTurn(ctx, t, call)
	// The legacy full owner chat has no persisted session; the trusted
	// authenticated chat endpoint itself admits the direct turn.
	if call.Permission == "full" && call.Session == "" && call.Turn == "" {
		return
	}
	require(call.Session != "" && call.Turn != "" && exists(ctx, t, `SELECT 1 FROM bot_sessions s
		WHERE s.user_id=$1 AND s.id=$2 AND s.bot_id=$3 AND s.active_turn_id=$4 AND s.status='running'
		AND EXISTS(SELECT 1 FROM session_messages m WHERE m.session_id=s.id AND m.turn_id=s.active_turn_id
			AND m.role='user' AND m.status IN ('sending','sent') AND NOT m.webhook_origin AND NOT (m.queue_input ? 'source'))`,
		p.UserID, call.Session, call.Bot, call.Turn), 403, "需要当前主人直发轮次")
}

func (a *app) createPaiTool(ctx context.Context, call callContext, i input) json.RawMessage {
	p, key := call.Actor, id()
	var created json.RawMessage
	defer a.quotaWriteLock(ctx, p.UserID)()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.authorizeCreatePai(ctx, t, call)
		for field, raw := range i {
			switch field {
			case "name", "summary", "persona", "role_type", "avatar", "project_id":
				var value string
				require(string(raw) != "null" && json.Unmarshal(raw, &value) == nil && !strings.ContainsRune(value, 0), 400, "invalid "+field)
			default:
				fail(400, "unsupported create Pai field")
			}
		}
		require(i.str("name") != "" && len([]rune(i.str("name"))) <= 60, 400, "invalid Pai name")
		require(i.str("summary") != "" && len([]rune(i.str("summary"))) <= 120, 400, "invalid Pai summary")
		require(i.str("persona") != "", 400, "persona required")
		require(i.str("role_type") != "secretary", 400, "reserved role")
		a.insertBot(ctx, t, p, key, i.str("project_id"), i)
		// Existing bot INSERT and project_bots triggers enqueue bot.created
		// and journal entries in the same transaction, driving all clients'
		// SSE / workspace-delta refresh without a second event or migration.
		created = one(ctx, t, "SELECT x.*,"+botProjectRelations+" AS project_relations FROM bots x WHERE x.user_id=$1 AND x.id=$2", p.UserID, key)
	})
	return created
}
