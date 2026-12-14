package main

import (
	"context"
	"database/sql"
	"net/http"
	"strings"
)

const activeWorkersError = "ACTIVE_WORKERS_EXIST: 仍有任务正在执行，请等待完成或停止后再删除"

func refreshSessionNeedsYou(ctx context.Context, t *sql.Tx, user, session string) {
	exec(ctx, t, "UPDATE bot_sessions SET needs_you=skiff_session_pending(id),updated_at=now() WHERE user_id=$1 AND id=$2", user, session)
}

func cancelConfirmation(i input) bool {
	return i.yes("cancel") || string(i["confirm"]) == "false" || i.str("choice") == "skip" || i.str("choice") == "cancel"
}

// card_status records historical outcomes independently of newer pending cards.
func markSessionCards(ctx context.Context, t *sql.Tx, session, kind, status string) {
	switch kind {
	case "execution_route":
		exec(ctx, t, "UPDATE session_messages SET card_status=$2 WHERE session_id=$1 AND execution_route IS NOT NULL AND card_status IS NULL", session, status)
	case "group-bootstrap", "project-relation":
		exec(ctx, t, "UPDATE session_messages SET card_status=$3 WHERE session_id=$1 AND question_card->>'kind'=$2 AND card_status IS NULL", session, kind, status)
	}
}

func (a *app) cancelSessionConfirmation(w http.ResponseWriter, r *http.Request, p actor, session, field, kind, content string, i input) {
	ctx := r.Context()
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.chatSessionBot(ctx, t, p, session)
		checkDecision(ctx, t, session, strings.ReplaceAll(kind, "_", "-"), "", i)
		// Field and kind are server-owned constants at each call site.
		require(field == "execution_state" || field == "group_state", 500, "invalid confirmation kind")
		require(exists(ctx, t, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND active_turn_id IS NULL AND "+field+" IS NOT NULL", p.UserID, session), 409, "no pending confirmation")
		changed(ctx, t, "UPDATE bot_sessions SET "+field+"=NULL,unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$3,updated_at=now() WHERE user_id=$1 AND id=$2", p.UserID, session, content)
		markSessionCards(ctx, t, session, kind, "canceled")
		refreshSessionNeedsYou(ctx, t, p.UserID, session)
		exec(ctx, t, "INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)", id(), session, content)
	})
	jsonOut(w, 200, map[string]any{"session_id": session, "text": content, "canceled": true})
}
