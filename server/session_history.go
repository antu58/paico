package main

import (
	"context"
	"database/sql"
	"net/http"
)

// Bind confirmation to the exact conversation and its admitted files. A
// delayed DELETE cannot retire a later upload, turn or recreated session.
func historyVersion(ctx context.Context, q querier, user, session string) string {
	var key string
	err := q.QueryRowContext(ctx, `SELECT concat_ws(':',s.created_at,s.revision,
		(SELECT string_agg(id,',' ORDER BY id) FROM session_attachments WHERE user_id=s.user_id AND session_id=s.id),
		(SELECT string_agg(id,',' ORDER BY id) FROM chat_uploads WHERE user_id=s.user_id AND session_id=s.id AND NOT deleting),
		(SELECT string_agg(v.message_id||':'||v.version,',' ORDER BY v.message_id,v.version) FROM artifact_versions v
		 JOIN session_messages m ON v.message_id=m.id WHERE v.user_id=s.user_id AND m.session_id=s.id),
		(SELECT string_agg(result_id,',' ORDER BY result_id) FROM session_intent_receipts WHERE user_id=s.user_id AND session_id=s.id AND scope='session-cache'))
		FROM bot_sessions s WHERE user_id=$1 AND id=$2`, user, session).Scan(&key)
	require(err != sql.ErrNoRows, 403, topicDenied)
	must(err)
	return digest(session + ":" + key)
}

func (a *app) sessionHistory(w http.ResponseWriter, r *http.Request) {
	ctx, p, session := r.Context(), who(r), safeID(r.PathValue("id"))
	w.Header().Set("Cache-Control", "private, no-store")
	owner := func(q querier) string {
		bot := lookupConversationBot(ctx, q, p, session, internalConversation)
		require(bot != "", 403, topicDenied)
		return bot
	}
	if r.Method == http.MethodGet {
		owner(a.db)
		jsonOut(w, 200, map[string]string{"version": historyVersion(ctx, a.db, p.UserID, session)})
		return
	}
	version := strictQuery(r, "version").Get("version")
	var bot string
	var through int64
	a.withChatDeletion(ctx, p.UserID, func(conn *sql.Conn) {
		bot = owner(conn)
		// A lost acknowledgement can be retried until the next write.
		if err := conn.QueryRowContext(ctx, `SELECT s.revision FROM bot_sessions s JOIN session_intent_receipts d
			ON (s.user_id,s.bot_id,s.id,s.revision::text)=(d.user_id,d.bot_id,d.session_id,d.result_id)
			WHERE d.scope='history-clear' AND d.request_hash=$3 AND s.user_id=$1 AND s.id=$2
			AND NOT EXISTS(SELECT FROM chat_uploads WHERE user_id=$1 AND session_id=$2 AND NOT deleting)
			AND NOT EXISTS(SELECT FROM session_attachments WHERE user_id=$1 AND session_id=$2)`, p.UserID, session, version).Scan(&through); err == nil {
			return
		} else {
			mustUnlessNoRows(err)
		}
		a.requireCacheIdle(ctx, conn, p.UserID, session)
		require(!exists(ctx, conn, `SELECT FROM bot_sessions WHERE user_id=$1 AND id=$2 AND (skiff_session_pending(id) OR EXISTS(`+localSessionTasks+`) OR EXISTS(`+localSessionWork+`))`, p.UserID, session), 409, topicBusy)
		require(version == historyVersion(ctx, conn, p.UserID, session), 409, "SESSION_HISTORY_CHANGED: 聊天记录已变化，请重新确认。")
		a.deleteAttachmentFiles(ctx, conn, p.UserID, session, false)
		tx(ctx, conn, func(t *sql.Tx) {
			notificationLock(ctx, t, p.UserID)
			exec(ctx, t, "DELETE FROM notification_intents WHERE user_id=$1 AND visible_session_id=$2", p.UserID, session)
			exec(ctx, t, "DELETE FROM pending_outputs WHERE user_id=$1 AND session_id=$2", p.UserID, session)
			exec(ctx, t, "DELETE FROM decisions WHERE user_id=$1 AND session_id=$2", p.UserID, session)
			retireSessionDirectories(ctx, t, p.UserID, bot, session)
			exec(ctx, t, "DELETE FROM session_messages WHERE session_id=$1", session)
			must(t.QueryRowContext(ctx, `UPDATE bot_sessions SET topic_key=CASE WHEN NOT is_main THEN $3 END,
				engine_generation=engine_generation+1,engine_handoff=NULL,close_after_turn_id=NULL,
				last_message_preview='',unread_count=0,needs_you=false,last_read_at=now(),updated_at=now()
				WHERE user_id=$1 AND id=$2 RETURNING revision`, p.UserID, session, id()).Scan(&through))
			// One durable cutoff survives any number of missed event windows.
			exec(ctx, t, `INSERT INTO session_intent_receipts(user_id,bot_id,session_id,scope,intent_key,request_hash,result_id)
				VALUES($1,$2,$3,'history-clear','latest',$4,$5::bigint::text)
				ON CONFLICT(user_id,bot_id,session_id,scope,intent_key) DO UPDATE
				SET request_hash=excluded.request_hash,result_id=excluded.result_id`, p.UserID, bot, session, version, through)
		})
		a.forgetSession(p, bot, session)
	})
	pending := exists(ctx, a.db, `SELECT FROM host_bot_cleanup WHERE user_id=$1 AND starts_with(bot_id,$2)
		UNION ALL SELECT FROM chat_uploads WHERE user_id=$1 AND session_id=$3 AND deleting`, p.UserID, bot+":"+session+":", session)
	jsonOut(w, 200, map[string]any{"pending": pending, "history_cleared_through": through})
}
