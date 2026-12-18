package main

import (
	"context"
	"database/sql"
)

func (a *app) askOwnerTask(ctx context.Context, t *sql.Tx, p actor, key string) {
	var title, caller string
	must(t.QueryRowContext(ctx, `SELECT i.title,b.id FROM items i JOIN bots b ON b.user_id=i.user_id
	 WHERE i.user_id=$1 AND i.id=$2 AND i.bot_id='' AND b.deleted_at IS NULL AND b.deleting_at IS NULL AND (b.kind='secretary' OR EXISTS(
	   SELECT FROM project_bots pb WHERE pb.user_id=i.user_id AND pb.bot_id=b.id AND pb.project_id=i.project_id))
	 ORDER BY (b.kind='secretary'),b.id LIMIT 1`, p.UserID, key).Scan(&title, &caller))
	session := a.createChatSession(ctx, t, p, caller, textPreview(title, 120))
	insertDecision(ctx, t, p.UserID, session, "", key, id(), title, map[string]any{"kind": "item-decision", "title": title}, nil, nil)
	exec(ctx, t, `UPDATE bot_sessions SET unread_count=unread_count+1,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2`, p.UserID, session, textPreview(title, 160))
}
