package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
)

// Sessions belong exclusively to the authenticated human and retain confirmed
// execution results through the messages that initiated each worker.
const chatSessionOwner = `user_id=$1 AND EXISTS(SELECT 1 FROM users WHERE id=$1 AND subject=$2 AND deleted_at IS NULL)`
const chatSessionRecent = ` ORDER BY last_message_at DESC,id ASC`
const chatSessionColumns = `id,user_id,bot_id,title,source_bot_id,collaboration_id,connector_id,connector_kind,external_chat_id,closed_at,
    CASE WHEN active_turn_id IS NOT NULL OR EXISTS (
      SELECT 1 FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id
        AND w.status IN ('queued','running','waiting_user')) OR EXISTS (
      SELECT 1 FROM task_cards c WHERE c.to_kind='pai' AND c.user_id=bot_sessions.user_id AND
        ((c.origin_session_id=bot_sessions.id AND c.need_callback) OR c.target_session_id=bot_sessions.id) AND c.status IN ('pending','running'))
    THEN 'running' ELSE status END AS status,chat_engine,chat_model,chat_thinking,active_turn_id,deleting_at,unread_count,needs_you,last_read_at,last_message_at,
    last_message_preview,created_at,updated_at,` + eventbus.SessionActivitySQL + ` AS runtime_activity,
    ` + sessionDraftAttachments

const publicSessionMessageColumns = `m.id,m.session_id,m.role,m.content,
    ` + replyKind + ` AS reply_kind,` + publicQuote + ` AS quote,
    (SELECT row_to_json(card) FROM (` + chatCardProjection + ` WHERE c.kind<>'decision' AND NOT (m.role='user' AND m.queue_input ? 'quoted_message_id') AND
      (c.origin_message_id=m.id OR (c.id=m.queue_input->>'card_id' AND c.target_session_id=m.session_id)) LIMIT 1) card) AS task_card,
    CASE WHEN m.role='assistant' THEN m.queue_input->'secret_export_card' END AS secret_export_card,
    CASE WHEN m.role='assistant' THEN m.queue_input->'resource_card' END AS resource_card,
    m.thinking,` + publicQuestion + ` AS question_card,d.payload_json->'route' AS execution_route,m.created_project_id,m.created_group_id,m.created_at,
    ` + publicCardStatus + ` AS card_status,m.status,m.error,m.turn_id,m.attachment_count,
    (m.status='queued' AND m.queue_input ? 'awaiting_claim') AS awaiting_claim,
    m.queue_input->>'client_message_id' AS client_message_id,coalesce(m.reply_to_message_id,m.queue_input->>'failed_source') AS reply_to_message_id,m.queue_input->>'activity_turn_id' AS activity_turn_id,m.queue_input->'retryable' AS retryable,m.interrupted,m.engine_switch,m.queue_input->'source' AS source,
    COALESCE(m.queue_input->'local_files','[]'::jsonb) AS local_files`

func localizedSessionTitle(ctx context.Context, q querier, user, s string) string {
	if strings.TrimSpace(s) == "" {
		return localized(userLanguage(ctx, q, user), "新会话", "New chat")
	}
	return sessionTitle(s)
}
func sessionTitle(s string) string {
	if s = strings.TrimSpace(s); s == "" {
		return "新会话"
	}
	require(len([]rune(s)) <= 120, 400, "session title too long")
	return s
}

func textPreview(s string, limit int) string {
	runes := []rune(strings.TrimSpace(s))
	if len(runes) > limit {
		runes = runes[:limit]
	}
	return string(runes)
}

func (a *app) createChatSession(ctx context.Context, q querier, p actor, bot, title string) string {
	require(a.botAccess(ctx, q, p, bot), 403, "Pai access denied")
	key := id()
	d := a.initialChat(ctx, q, p.UserID, bot)
	exec(ctx, q, `INSERT INTO bot_sessions(id,user_id,bot_id,title,chat_engine,chat_model,chat_thinking,chat_binding,activated_at)
	SELECT $4,$1,$3,$5,$6,$7,$8,$9,CASE WHEN $5 IN ('新会话','New chat') THEN NULL ELSE now() END FROM users WHERE id=$1 AND subject=$2`, p.UserID, p.Subject, bot, key, localizedSessionTitle(ctx, q, p.UserID, title), d.Engine, d.Model, d.Thinking, d.Binding)
	return key
}

func (a *app) createBackgroundChatSession(ctx context.Context, q querier, p actor, bot, title string) string {
	key := a.createChatSession(ctx, q, p, bot, title)
	exec(ctx, q, "UPDATE bot_sessions SET activated_at=coalesce(activated_at,now()) WHERE id=$1", key)
	return key
}

// Resolve a session only inside the current user's ownership.
// Bot membership must still be valid; knowing another user's ID confers no access.
func (a *app) chatSessionBot(ctx context.Context, q querier, p actor, session string) string {
	var bot string
	must(q.QueryRowContext(ctx, `SELECT bot_id FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, session).Scan(&bot))
	require(a.botAccess(ctx, q, p, bot), 403, "Pai access denied")
	return bot
}

func (a *app) chatSessions(w http.ResponseWriter, r *http.Request) {
	p, ctx, bot := who(r), r.Context(), safeID(r.PathValue("id"))
	require(a.botAccess(ctx, a.db, p, bot), 403, "Pai access denied")
	if r.Method == http.MethodGet {
		jsonOut(w, 200, map[string]any{"items": many(ctx, a.db, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND bot_id=$3`+visibleChatSessionSQL("bot_sessions")+chatSessionRecent, p.UserID, p.Subject, bot)})
		return
	}
	i := readInput(w, r)
	if key := optionalSessionID(i, "session_id"); key != "" {
		var result json.RawMessage
		status := http.StatusCreated
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			if !a.insertChatSession(ctx, t, p, bot, key, i.str("title")) {
				a.lockRequestedChatSession(ctx, t, p, bot, key)
				require(exists(ctx, t, `SELECT 1 FROM bot_sessions WHERE id=$1 AND activated_at IS NULL`, key), 409, sessionIDConflict)
				status = http.StatusOK
			}
			result = one(ctx, t, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key)
		})
		jsonOut(w, status, result)
		return
	}
	key := a.createChatSession(ctx, a.db, p, bot, i.str("title"))
	jsonOut(w, 201, one(ctx, a.db, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key))
}

func (a *app) chatSessionMessages(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	query, err := url.ParseQuery(r.URL.RawQuery)
	if err != nil || query.Has("client_message_id") && (query.Has("message_limit") || query.Has("before_cursor")) {
		jsonOut(w, 400, map[string]string{"code": protocol.CodeInvalidInput, "error": "invalid message query"})
		return
	}
	if keys, ok := query["client_message_id"]; ok {
		if len(keys) != 1 || !validClientMessageID(keys[0]) {
			jsonOut(w, 400, map[string]string{"code": protocol.CodeInvalidClientMessageID, "error": "invalid client_message_id"})
			return
		}
		// One snapshot distinguishes an inaccessible session (no row) from a
		// missing message ([]), without loading drafts or changing read state.
		var items json.RawMessage
		must(a.db.QueryRowContext(ctx, `SELECT (SELECT coalesce(json_agg(item),'[]') FROM (
			`+projectedMessages+` WHERE m.session_id=s.id AND m.role='user' AND m.queue_input->>'client_message_id'=$4 LIMIT 1
		) item) FROM bot_sessions s WHERE `+chatSessionOwner+` AND s.id=$3 AND s.deleting_at IS NULL
		AND EXISTS(SELECT FROM bots WHERE user_id=$1 AND id=s.bot_id AND deleted_at IS NULL)`, p.UserID, p.Subject, key, keys[0]).Scan(&items))
		jsonOut(w, 200, map[string]any{"items": items, "has_more": false})
		return
	}
	a.chatSessionBot(ctx, a.db, p, key)
	if limit := messageLimit(r); limit > 0 {
		items, next := historyPage(ctx, a.db, p.UserID, key, limit, r.URL.Query().Get("before_cursor"))
		jsonOut(w, 200, map[string]any{"items": items, "has_more": next != "", "next_before_cursor": next, "draft_attachments": chatDrafts(ctx, a.db, p, key)})
		return
	}
	jsonOut(w, 200, map[string]any{"items": many(ctx, a.db, `SELECT `+publicSessionMessageColumns+`,`+messageAttachments+` FROM session_messages m`+messageDecision+`JOIN bot_sessions s ON s.id=m.session_id WHERE s.id=$3 AND s.user_id=$1 AND EXISTS(SELECT 1 FROM users WHERE id=$1 AND subject=$2) ORDER BY m.created_at ASC,m.id ASC`, p.UserID, p.Subject, key), "draft_attachments": chatDrafts(ctx, a.db, p, key)})
}

func (a *app) readChatSession(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	a.chatSessionBot(ctx, a.db, p, key)
	changed(ctx, a.db, `UPDATE bot_sessions SET unread_count=0,last_read_at=now(),updated_at=now() WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key)
	jsonOut(w, 200, one(ctx, a.db, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key))
}

type plainSessionPatch struct {
	Status    *string `json:"status"`
	NeedsYou  *bool   `json:"needs_you"`
	HasUnread *bool   `json:"has_unread"`
	Title     *string `json:"title"`
}

func parsePlainSessionPatch(i input) plainSessionPatch {
	var patch plainSessionPatch
	encoded, err := json.Marshal(i)
	must(err)
	require(json.Unmarshal(encoded, &patch) == nil, 400, "invalid session state")
	require(patch.Status != nil || patch.NeedsYou != nil || patch.HasUnread != nil || patch.Title != nil, 400, "session state required")
	if patch.Status != nil {
		require(*patch.Status == "idle" || *patch.Status == "running", 400, "invalid session status")
	}
	if patch.Title != nil {
		if strings.TrimSpace(*patch.Title) != "" {
			*patch.Title = sessionTitle(*patch.Title)
		}
	}
	return patch
}

func (a *app) updateChatSession(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	a.chatSessionBot(ctx, a.db, p, key)
	i := readInput(w, r)
	require(i["chat"] == nil, 400, "set the chat model on the Pai")
	patch := parsePlainSessionPatch(i)
	if patch.Title != nil {
		*patch.Title = localizedSessionTitle(ctx, a.db, p.UserID, *patch.Title)
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		// State patches can repair stale display flags, never terminate or
		// manufacture a live turn. Only /stop may interrupt an exact turn.
		changed(ctx, t, `UPDATE bot_sessions SET
		status=CASE WHEN $4::text IS NULL THEN status WHEN active_turn_id IS NOT NULL THEN 'running' ELSE `+sessionInactiveStatus+` END,
		unread_count=CASE WHEN $5::boolean IS NULL THEN unread_count WHEN $5 THEN GREATEST(1,unread_count) ELSE 0 END,
		last_read_at=CASE WHEN $5::boolean=false THEN now() ELSE last_read_at END,
		title=COALESCE($6::text,title),
		title_customized=title_customized OR $6::text IS NOT NULL,
		updated_at=now() WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key, patch.Status, patch.HasUnread, patch.Title)
		if patch.NeedsYou != nil || patch.Status != nil {
			refreshSessionNeedsYou(ctx, t, p.UserID, key)
		}
	})
	jsonOut(w, 200, one(ctx, a.db, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key))
}

func (a *app) deleteChatSession(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	if asyncRequested(r) {
		a.acceptDeletion(w, r, "session", key)
		return
	}
	a.deleteSession(ctx, p, key, nil)
	w.WriteHeader(204)
}

func (a *app) deleteSession(ctx context.Context, p actor, key string, op *asyncOperation) {
	if op == nil {
		require(!exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", p.UserID, key), 409, deletionInProgress)
	}
	var bot, status, engine string
	var endedTurn sql.NullString
	var generation, turnGeneration int
	func() {
		conn, release := a.attachmentDeletionConn(ctx, p.UserID)
		defer release()
		bot = a.chatSessionBot(ctx, conn, p, key)
		validate := func(q querier) {
			require(!exists(ctx, q, "SELECT 1 FROM items WHERE user_id=$1 AND session_id=$2 AND status IN "+taskActive, p.UserID, key), 409, activeProjectTaskError)
			require(!exists(ctx, q, `SELECT 1 FROM workers WHERE user_id=$1 AND session_id=$2 AND status IN `+collaborationActive+`
				UNION ALL SELECT 1 FROM task_cards WHERE user_id=$1 AND (origin_session_id=$2 OR target_session_id=$2) AND status IN ('pending','running')`, p.UserID, key), 409, activeWorkersError)
			require(!exists(ctx, q, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", p.UserID, bot), 409, deletionInProgress)
			require(op != nil || !exists(ctx, q, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", p.UserID, key), 409, deletionInProgress)
		}
		validate(conn)
		a.deleteAttachmentFiles(ctx, conn, p.UserID, key, false)
		tx(ctx, conn, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			notificationLock(ctx, t, p.UserID)
			// A plain CLI turn may finish during attachment cleanup. Read its
			// final status under a row lock before deciding transcript cleanup.
			must(t.QueryRowContext(ctx, `SELECT status,COALESCE(active_turn_engine,chat_engine,''),active_turn_id,engine_generation,coalesce(active_turn_generation,0) FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3 FOR UPDATE`, p.UserID, p.Subject, key).Scan(&status, &engine, &endedTurn, &generation, &turnGeneration))
			validate(t)
			exec(ctx, t, `UPDATE connector_inbox SET state='done',body='',reply_text='',sender_id='',reply_id='' WHERE user_id=$1 AND session_id=$2`, p.UserID, key)
			changed(ctx, t, `DELETE FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key)
			// Fence every generation; the model handler also removes any
			// files an in-flight runtime writes after this deletion.
			if op != nil {
				op.complete(ctx, t, p.UserID)
			}
			exec(ctx, t, storageEventSQL, p.UserID)
			for gen := 0; gen <= generation; gen++ {
				removeOperationPath(a.chatRuntimePath(p, bot, key, gen))
			}
		})
	}()
	if endedTurn.Valid {
		a.chatStreams.finish(p.UserID, key, endedTurn.String, "canceled", "")
	}

	a.callsMu.Lock()
	for token, call := range a.calls {
		if call.Actor.UserID == p.UserID && call.Session == key {
			delete(a.calls, token)
		}
	}
	a.callsMu.Unlock()
	if status == "running" && engine != "" {
		a.abortChatTurn(p, key, endedTurn.String, turnGeneration)
	}
}

func (a *app) chatRuntimePath(p actor, bot, key string, generations ...int) string {
	generation := 0
	if len(generations) > 0 {
		generation = generations[0]
	}
	return filepath.Join(a.root, p.UserID, "bots", bot, "rpc", chatRuntimeKey(p, key, generation))
}

// Each conversation has its own namespace. Tool grants are added only after admission.
func plainChatPayload(p actor, bot, key, name, persona, model, thinking, message string) map[string]any {
	return map[string]any{
		"user_id": p.UserID, "bot_id": bot, "session_key": digest("plain-chat|" + p.Subject + "|" + key),
		"name": name, "persona": persona, "model": model, "thinking": thinking,
		"message": message, "permission": "plain_chat", "skills": []any{},
		"token": id() + id(),
	}
}

func (a *app) finishPlainChat(p actor, key, turn, content, thinking string, succeeded bool, failureReason ...string) bool {
	return a.finishForegroundReply(p, key, turn, foregroundReplyID(key, turn), chatModelReply{Text: content, Thinking: thinking}, succeeded, failureReason...)
}

// Retry only the transaction. A failed COMMIT response can still mean the
// deterministic reply and its side effects are already durable.
func (a *app) finishForegroundReply(p actor, key, turn, replyID string, reply chatModelReply, succeeded bool, failureReason ...string) bool {
	stored, handoff := false, false
	for attempt := 0; ; attempt++ {
		err := func() (failure any) {
			defer func() { failure = recover() }()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tx(ctx, a.db, func(t *sql.Tx) {
				userLock(ctx, t, p.UserID)
				if succeeded && exists(ctx, t, `SELECT 1 FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1 AND s.id=$2 AND m.turn_id=$3 AND m.id=$4 AND m.role='assistant' AND m.status='sent' AND NOT EXISTS(SELECT FROM decisions d WHERE (d.session_id,d.id)=(m.session_id,m.id)) AND NOT m.interrupted`, p.UserID, key, turn, replyID) {
					stored = true
					return
				}
				if !succeeded {
					handoff = exists(ctx, t, deviceHandoff, key, turn)
				}
				stored = finishPlainChatMessageTx(ctx, t, p, key, turn, replyID, reply, succeeded, failureReason...)
			})
			return nil
		}()
		if err == nil {
			break
		}
		log.Printf("foreground persistence session=%s turn=%s attempt=%d error=%T", key, turn, attempt+1, err)
		if attempt >= 3 {
			fail(503, "回复保存暂不可用，请稍后查看会话")
		}
		time.Sleep(100 * time.Millisecond << attempt)
	}
	// Do not end a temporary bubble until the authoritative transaction has
	// committed. The stream publisher need not (and must not) block this turn.
	status, message := "failed", ""
	if stored {
		status, message = "completed", replyID
	} else if handoff {
		status = "completed"
	} else if succeeded {
		status = "canceled"
	}
	a.chatStreams.finish(p.UserID, key, turn, status, message)
	a.collaborationDispatcher().signal()
	a.imDispatcher().signal()
	a.foregroundDispatcher().signal()
	return stored
}

// An accepted device execution has its own completion listener. Neither an
// empty closing response nor a later lease expiry may retract that handoff.
const deviceHandoff = `SELECT card.history_audience FROM session_messages card
	WHERE card.session_id=$1 AND card.queue_input->>'activity_turn_id'=$2 AND card.queue_input ? 'device_dispatch'`

func recordReplyFailure(ctx context.Context, t *sql.Tx, session, turn, reason string) string {
	// Includes legacy in-flight rows after an upgrade. Delivery is final.
	exec(ctx, t, `UPDATE session_messages SET status='sent',error='' WHERE session_id=$1 AND turn_id=$2 AND role='user' AND status='sending'`, session, turn)
	var audience string
	err := t.QueryRowContext(ctx, deviceHandoff, session, turn).Scan(&audience)
	mustUnlessNoRows(err)
	if err == nil {
		// The closing turn never committed its native history. Invalidate
		// only that generation, retain any pending switch and do not advance
		// memory_seen_seq: the next successful turn must acknowledge the view.
		exec(ctx, t, `UPDATE bot_sessions SET external_session_id='',external_session_audience='',memory_seen_seq=NULL
     WHERE id=$1 AND active_turn_id=$2 AND active_turn_generation=engine_generation`, session, turn)
		var user string
		must(t.QueryRowContext(ctx, "SELECT user_id FROM bot_sessions WHERE id=$1", session).Scan(&user))
		lang := userLanguage(ctx, t, user)
		note := localized(lang, "已提交设备任务，结果会另行汇报。", "Device tasks submitted. Results will be reported separately.")
		if exists(ctx, t, `SELECT FROM workers w JOIN session_messages m ON w.message_id=m.id WHERE m.session_id=$1 AND m.queue_input->>'activity_turn_id'=$2 AND w.status='failed'`, session, turn) {
			note = localized(lang, "有设备任务未能完成，请查看任务卡。", "Some device work failed. Check the task cards.")
		}
		res, err := t.ExecContext(ctx, `WITH source AS (
			UPDATE session_messages SET history_audience=$5
			WHERE session_id=$1 AND turn_id=$2 AND role='user' AND status='sent'
			RETURNING id,webhook_origin,history_audience
		) INSERT INTO session_messages(id,session_id,role,content,turn_id,reply_to_message_id,created_at,webhook_origin,queue_input,history_audience)
			SELECT $3,$1,'assistant',$4,$2,id,clock_timestamp(),webhook_origin,'{"device_handoff":true}',history_audience
			FROM source ON CONFLICT DO NOTHING`, session, turn, foregroundReplyID(session, turn), note, audience)
		must(err)
		n, err := res.RowsAffected()
		must(err)
		if n > 0 {
			return note
		}
		return ""
	}
	// Failures are attempt projections, not answers. The unique reply slot
	// remains available for the formal response (including a stopped fragment).
	res, err := t.ExecContext(ctx, `INSERT INTO session_messages(id,session_id,role,content,error,status,turn_id,created_at,webhook_origin,queue_input)
		SELECT md5('reply-failure:'||m.id||':'||$2),$1,'assistant',$3,$3,'failed',$2,clock_timestamp(),m.webhook_origin,
			jsonb_strip_nulls(jsonb_build_object('failed_source',m.id,'source',m.queue_input->'source','retryable',
				NOT m.webhook_origin AND NOT (m.queue_input ? 'effect_attempted') AND coalesce(m.queue_input->'source'->>'kind','') NOT IN ('schedule','collaboration','admission')
				AND EXISTS(SELECT FROM bot_sessions s WHERE s.id=m.session_id AND `+workbenchSession+`)
				AND NOT EXISTS (SELECT FROM admissions WHERE id=m.id AND channel='internal')))
		FROM session_messages m WHERE m.session_id=$1 AND m.turn_id=$2 AND m.role='user' AND m.status='sent'
		AND NOT EXISTS (SELECT FROM session_messages a WHERE a.session_id=$1 AND a.turn_id=$2 AND a.role='assistant' AND a.status='sent' AND NOT EXISTS(SELECT FROM decisions d WHERE (d.session_id,d.id)=(a.session_id,a.id)) AND a.content<>'')
		AND NOT EXISTS (SELECT FROM task_cards q WHERE q.target_session_id=$1 AND q.turn_id=$2 AND q.kind<>'request')
		ON CONFLICT DO NOTHING`, session, turn, reason)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	if n > 0 {
		return reason
	}
	return ""
}

// The scheduler can commit a reply and the schedule outcome/notification in
// one transaction, while regular conversations use the same message updates.
func committedCard(ctx context.Context, q querier, session, turn string) bool {
	return exists(ctx, q, `SELECT FROM decisions WHERE session_id=$1 AND turn_id=$2
 UNION ALL SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND queue_input->>'activity_turn_id'=$2
 UNION ALL SELECT FROM task_cards WHERE target_session_id=$1 AND turn_id=$2 AND kind='request' AND from_kind='pai' AND status='done'
 UNION ALL SELECT FROM task_cards j WHERE j.target_session_id=$1 AND j.turn_id=$2 AND `+scheduleConclusion+`
 UNION ALL SELECT FROM task_cards c JOIN admissions a ON (a.user_id,a.id)=(c.user_id,c.grant_ref)
 JOIN items i ON (i.user_id,i.id,i.epoch)=(a.user_id,a.task_id,a.task_epoch)
 WHERE c.target_session_id=$1 AND c.turn_id=$2 AND i.status='done' AND a.outcome='succeeded'`, session, turn)
}

func finishPlainChatMessageTx(ctx context.Context, t *sql.Tx, p actor, key, turn, replyID string, reply chatModelReply, succeeded bool, failureReason ...string) bool {
	content, thinking, externalID := reply.Text, reply.Thinking, reply.ExternalSessionID
	var sameGeneration bool
	err := t.QueryRowContext(ctx, `SELECT coalesce(active_turn_engine=chat_engine AND active_turn_generation=engine_generation,false) FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3 AND active_turn_id=$4 AND (NOT $5 OR active_turn_expires_at IS NULL OR active_turn_expires_at>clock_timestamp()) FOR UPDATE`, p.UserID, p.Subject, key, turn, succeeded).Scan(&sameGeneration)
	if err == sql.ErrNoRows {
		return false
	}
	must(err)
	if !succeeded {
		ingressOutcome(ctx, t, key, turn, "", "failed")
		reason := systemMessage(userLanguage(ctx, t, p.UserID), firstConfigured(append(failureReason, "回复失败，请重试")...))
		feedback := recordReplyFailure(ctx, t, key, turn, reason)
		exec(ctx, t, `UPDATE bot_sessions SET status=`+sessionInactiveStatus+`,active_turn_id=NULL,active_turn_expires_at=NULL,updated_at=now(),
			needs_you=skiff_session_pending(id),unread_count=unread_count+CASE WHEN $2 THEN 1 ELSE 0 END,
			last_message_at=CASE WHEN $2 THEN now() ELSE last_message_at END,last_message_preview=CASE WHEN $2 THEN $3 ELSE last_message_preview END WHERE id=$1`, key, feedback != "", textPreview(feedback, 160))
		finishWorkspaceClose(ctx, t, p.UserID, key, turn, false)
		return false
	}

	if !externalChatSessionID.MatchString(externalID) {
		externalID = ""
	} else if sameGeneration {
		reply.memoryDelivery.confirm(ctx, t, key, turn, reply)
	}
	res, err := t.ExecContext(ctx, `UPDATE bot_sessions SET external_session_id=CASE WHEN active_turn_engine=chat_engine AND active_turn_generation=engine_generation AND $6<>'' THEN $6 ELSE external_session_id END,
        external_session_audience=CASE WHEN active_turn_engine=chat_engine AND active_turn_generation=engine_generation AND $6<>'' THEN $7 ELSE external_session_audience END,
		engine_handoff=CASE WHEN active_turn_engine=chat_engine AND active_turn_generation=engine_generation THEN NULL
			WHEN engine_handoff IS NOT NULL AND engine_handoff->>'from_engine'=active_turn_engine
			AND (engine_handoff->>'previous_engine_generation')::integer=active_turn_generation AND $6<>''
			THEN jsonb_set(engine_handoff,'{previous_external_session_id}',to_jsonb($6::text))
			ELSE engine_handoff END,status=CASE WHEN EXISTS(SELECT 1 FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id AND w.status IN ('queued','running')) THEN 'running' ELSE 'idle' END,active_turn_id=NULL,active_turn_expires_at=NULL,needs_you=skiff_session_pending(id),unread_count=unread_count+($5<>'')::int,last_message_at=CASE WHEN $5<>'' THEN now() ELSE last_message_at END,last_message_preview=coalesce(nullif($5,''),last_message_preview),updated_at=now() WHERE `+chatSessionOwner+` AND id=$3 AND active_turn_id=$4`, p.UserID, p.Subject, key, turn, textPreview(content, 160), externalID, reply.historyAudience)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	// Deletion while a reply is in flight is final; never recreate the row.
	if n != 0 {
		exec(ctx, t, `UPDATE session_messages SET status='sent',error='',history_audience=$3 WHERE session_id=$1 AND turn_id=$2 AND role='user' AND status IN ('sent','sending')`, key, turn, reply.historyAudience)
		if strings.TrimSpace(content) != "" {
			changed(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,thinking,reply_to_message_id,turn_id,created_at,history_audience) VALUES($1,$2,'assistant',$3,$4,(SELECT id FROM session_messages WHERE session_id=$2 AND role='user' AND turn_id=$5),$5,clock_timestamp(),$6)
			`, replyID, key, content, thinking, turn, reply.historyAudience)
		} else {
			replyID = ""
		}
		ingressOutcome(ctx, t, key, turn, replyID, "succeeded")
		finishWorkspaceClose(ctx, t, p.UserID, key, turn, true)
		return true
	}
	return false
}

func (a *app) runPlainChatModel(w http.ResponseWriter, ctx context.Context, p actor, bot, key, turn, messageID, name, persona, prompt string, target cloudChatTarget, externalID string, images []chatImage, attachments []attachmentMetadata) {
	completed := false
	defer func() {
		if !completed {
			a.finishPlainChat(p, key, turn, "", "", false)
		}
	}()
	startCtx, stopStart := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	started := a.startChatStream(startCtx, p, bot, key, turn)
	stopStart()
	if !started {
		if w != nil && ctx.Err() == nil {
			jsonOut(w, 409, map[string]any{"error": "session was reset or deleted", "session_id": key})
		}
		return
	}
	reply, err := a.invokePlainChatModel(ctx, p, bot, key, turn, messageID, name, persona, prompt, target, externalID, images, false)
	if err != nil {
		if ctx.Err() != nil {
			return
		}
		if !exists(ctx, a.db, `SELECT 1 FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3 AND active_turn_id=$4`, p.UserID, p.Subject, key, turn) {
			if w != nil {
				jsonOut(w, 409, map[string]any{"error": "session was reset or deleted", "session_id": key})
			}
			return
		}
		// Handoff is durable even if the model never supplied closing prose.
		handoff := exists(ctx, a.db, deviceHandoff, key, turn)
		var reason, code string
		switch category := failureClass(err); {
		case category == modelTimeout || category == modelEmpty:
			reason = category.reason()
		case category == approvalExpired:
			reason, code = approvalExpired.reason(), approvalExpiredCode
		case category.cliCode() != "":
			reason, code = category.reason(), category.cliCode()
		}
		a.finishPlainChat(p, key, turn, "", "", false, reason)
		completed = true
		if w == nil {
			return
		}
		if handoff {
			jsonOut(w, http.StatusAccepted, map[string]any{"session_id": key, "message_id": messageID, "status": "accepted"})
			return
		}
		if code != "" {
			jsonOut(w, http.StatusConflict, map[string]any{"error": systemMessage(userLanguage(ctx, a.db, p.UserID), reason), "code": code, "session_id": key, "message_id": messageID})
			return
		}
		if quota, ok := err.(quotaExceeded); ok {
			jsonOut(w, 413, map[string]any{"error": quota.Error(), "code": quotaExceededCode, "used_bytes": quota.UsedBytes, "quota_bytes": quota.QuotaBytes, "session_id": key, "message_id": messageID})
			return
		}
		jsonOut(w, 503, map[string]any{"error": systemMessage(userLanguage(ctx, a.db, p.UserID), "回复失败，请重试"), "session_id": key, "message_id": messageID})
		return
	}
	replyID := foregroundReplyID(key, turn)
	// A failure after generation is handled by bounded persistence retries and
	// the online lease reaper. Never issue an independent model-failure write.
	completed = true
	stored := a.finishForegroundReply(p, key, turn, replyID, reply, true)
	if w == nil || ctx.Err() != nil {
		return
	}
	if !stored {
		jsonOut(w, 409, map[string]any{"error": "session was reset or deleted", "session_id": key})
		return
	}
	a.writeChatModelReply(w, ctx, p, key, messageID, replyID, reply.Text, reply.Thinking, attachments)
}

// Both foreground and scheduled turns use the same chat payload, scoped tool
// capability and persisted transcript. The scheduled route stages filesystem
// writes without holding the foreground inference/lease queue.
func (a *app) invokePlainChatModel(ctx context.Context, p actor, bot, key, turn, messageID, name, persona, prompt string, target cloudChatTarget, externalID string, images []chatImage, scheduled bool) (chatModelReply, error) {
	im, _ := ctx.Value(imTurnContextKey{}).(bool)
	payload := plainChatPayload(p, bot, key, name, persona, target.Model, target.Thinking, prompt)
	payload["session_key"] = chatRuntimeKey(p, key, target.Generation)
	if im {
		payload["im_connector"] = true
		payload["external"] = true
	}
	target.apply(payload, externalID)
	payload["turn_id"] = turn
	payload["message_id"] = messageID
	if len(images) > 0 {
		payload["images"] = images
	}
	token := payload["token"].(string)
	until := time.Now().Add(10 * time.Minute)
	if p.Expires.Before(until) {
		until = p.Expires
	}
	collaboration, _ := ctx.Value(collaborationContextKey{}).(bool)
	handoff := make(chan struct{}, 1)
	call := callContext{handoff: handoff, Actor: p, Bot: bot, ChatEngine: target.Engine, External: im, IM: im, Collaboration: collaboration, Permission: "plain_chat", Session: key, Turn: turn, SourceMessageID: messageID, Until: until, Scheduled: scheduled}
	var pass turnPass
	var delivery *memoryDelivery
	var profileSeen int64
	var notice, historyAudience, dispatchTurn string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		admitWorkspaceOrigin(ctx, t, &call)
		pass = call.pass()
		payload["root_origin"], payload["workspace_write_mode"] = call.origin(), pass.mode
		payload["task_write_allowed"] = pass.execute
		if call.IngressID != "" {
			payload["ingress_mode"] = call.TrustMode
			payload["source_task_id"] = call.SourceTaskID
		}
		runtimeToolHints(ctx, t, payload, p.UserID, bot, key, turn)
		currentName, summary, soul, seq := a.syncSoulProfile(ctx, t, p.UserID, bot, false)
		payload["name"], payload["summary"], payload["soul"] = currentName, summary, soul
		payload["profile_notes"] = profileNotes(currentName, summary, soul)
		// The seeded welcome is in the UI transcript, not in the model's native
		// history. Carry it into the first successful reply (including a device
		// event) so a short response like “yes” has the same context on both sides.
		var previous int64
		var welcome sql.NullString
		var previousAudience, quoted string
		must(t.QueryRowContext(ctx, `SELECT s.profile_seen_seq,s.external_session_audience, (SELECT m.content FROM session_messages m
			WHERE m.id=$3 AND m.session_id=s.id AND m.role='assistant' AND NOT EXISTS
			(SELECT 1 FROM session_messages r WHERE r.session_id=s.id AND r.role='assistant' AND r.turn_id IS NOT NULL AND r.status='sent')),
			coalesce((SELECT origin.queue_input->>'quoted_message_id' FROM session_messages origin
			 WHERE origin.session_id=s.id AND origin.id=$4 AND origin.turn_id=s.active_turn_id AND `+ownerInput+`),'')
			FROM bot_sessions s WHERE s.user_id=$1 AND s.id=$2`, p.UserID, key, welcomeMessageID(p.UserID), messageID).Scan(&previous, &previousAudience, &welcome, &quoted))
		audience := a.projectMemoryView(ctx, t, call, payload)
		historyAudience, _ = payload["audience_key"].(string)
		call.historyAudience = historyAudience
		if historyAudience != previousAudience {
			delete(payload, "external_session_id")
		} else if historyAudience != "" && externalChatSessionID.MatchString(externalID) {
			payload["external_session_id"] = externalID
		}
		if historyAudience != "" {
			payload["history_audience"] = historyAudience
		}
		if seq > previous && audience == originOwner {
			notice = "[Profile updated. Current profile applies.]\n"
			profileSeen = seq
		}
		// A cold default-audience handoff already includes the seeded row.
		welcomeInHistory := historyAudience == "" && payload["external_session_id"] == nil
		if welcome.Valid && !welcomeInHistory && !target.HandoffPending && (audience == originOwner || call.origin() == originBusinessEvent && !call.Scheduled && !call.External && !call.Collaboration) {
			notice += "[Prior welcome (context only): " + memoryQuoted(welcomeContext(welcome.String, prompt)) + "]\n"
		}
		if pass.direct && quoted != "" {
			var role, content string
			err := t.QueryRowContext(ctx, `SELECT role,content FROM (`+replyTargets+`) src WHERE session_id=$2 AND id=$3
			 AND reply_kind='message' AND history_audience=$4`, p.UserID, key, quoted, historyAudience).Scan(&role, &content)
			mustUnlessNoRows(err)
			if err == nil {
				content = a.searchRedact(a.sourceMask(ctx, t, p.UserID).text(content))
				notice += string(mustJSON(map[string]string{"quoted_role": role, "reference_only": textPreview(content, 4000)})) + "\n"
			}
		}
		payload["search_restricted"] = !pass.direct
		payload["owner_memory_write"] = pass.original || pass.internal && !call.AllowOwnerWorkerMemorySave
		if call.AllowOwnerWorkerMemorySave {
			evidence, ok := ownerMemoryEvidence(ctx, t, call)
			payload["owner_worker_receipt"], payload["owner_worker_memory_save"] = true, ok
			dispatchTurn = evidence.dispatchTurn
		}
		if audience == originOwner {
			delivery = a.prepareMemorySync(ctx, t, call, target, payload, false)
		}
	})
	if pass.original {
		call.sourceGuard = &sourceGuard{}
	}
	call.issueTools(payload)
	payload["message"] = notice + prompt
	// A receipt can outlive the native thread or be overtaken by another
	// user turn. Pin its own committed request, never the latest user text.
	native, _ := payload["external_session_id"].(string)
	cold := target.HandoffPending || native == ""
	setHistory := func(cold bool) {
		delete(payload, "handoff_context_bytes")
		current := notice + prompt
		message := a.handoffPrompt(ctx, call, current, dispatchTurn, cold)
		payload["message"] = message
		if extra := len(message) - len(current); extra > 0 {
			payload["handoff_context_bytes"] = extra
		}
	}
	if cold || dispatchTurn != "" {
		setHistory(cold)
	}
	a.callsMu.Lock()
	if a.calls == nil {
		a.calls = map[string]callContext{}
	}
	a.calls[token] = call
	a.callsMu.Unlock()
	defer func() { a.callsMu.Lock(); delete(a.calls, token); a.callsMu.Unlock() }()
	// A disconnected browser must not leave the CLI process writing a deleted
	// session's transcript after this handler has already cleaned its files.
	// Keep waiting for the bounded runtime request, but revoke tool capability
	// immediately when the original request is canceled.
	stopRevoke := context.AfterFunc(ctx, func() { a.callsMu.Lock(); delete(a.calls, token); a.callsMu.Unlock() })
	defer stopRevoke()
	if pass.execute || call.origin() == originBusinessEvent {
		payload["skills"] = many(ctx, a.db, `SELECT s.name,s.id AS skill_id,v.version,v.content_hash,v.content,v.references_manifest AS references FROM skills s JOIN bot_skills bs ON (s.user_id,s.id)=(bs.user_id,bs.skill_id) JOIN LATERAL(SELECT version,content_hash,content,references_manifest FROM skill_versions WHERE user_id=s.user_id AND skill_id=s.id ORDER BY version DESC LIMIT 1)v ON true WHERE s.user_id=$1 AND bs.bot_id=$2 AND s.scope IN ('bot','both') AND s.deleted_at IS NULL
   AND NOT(s.builtin AND (s.name='project-bootstrap' OR s.name='device-onboarding' AND NOT $3))`, p.UserID, bot, call.origin() == originBusinessEvent)
	}
	defer func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if !exists(cleanupCtx, a.db, `SELECT 1 FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3 AND engine_generation=$4`, p.UserID, p.Subject, key, target.Generation) {
			if os.RemoveAll(a.chatRuntimePath(p, bot, key, target.Generation)) == nil {
				a.storageCleanupEvent(p.UserID)
			}
		}
	}()
	path := "/chat"
	runtimeCtx := context.WithoutCancel(ctx)
	if scheduled {
		path = "/scheduled-chat"
		if collaboration {
			path = "/collaboration-chat"
		}
		// Background transcripts are staged and revalidate the capability
		// before commit, so cancellation can safely release this request.
		runtimeCtx = ctx
	}
	stream := a.chatStreams.get(p.UserID, key, turn)
	runtimeCtx, stop := context.WithCancel(runtimeCtx)
	defer stop()
	go a.watchDeviceHandoff(runtimeCtx, stop, handoff, p, key, turn, target.Generation)
	invoke := func() (chatModelReply, error) {
		var reply chatModelReply
		result, err := a.runtimeRequest(runtimeCtx, path, payload, stream)
		if err == nil && json.Unmarshal(result, &reply) != nil {
			err = modelEmpty
		}
		return reply, err
	}
	reply, err := invoke()
	// One explicit pre-prompt request, never a retry of inference. Each
	// runtimeRequest issues its own short-lived model lease.
	if err == nil && ctx.Err() == nil && reply.Text == "" && reply.Thinking == "" && reply.ExternalSessionID == "" && reply.MemoryAck == "" &&
		(reply.NeedHandoff && !cold || !reply.NeedHandoff && reply.NeedFull && delivery != nil && payload["memory"] == nil) {
		retry := false
		tx(ctx, a.db, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			if pass.mode != "none" {
				requireWorkspaceTurn(ctx, t, call)
			}
			retry = exists(ctx, t, "SELECT"+activeSession+` AND s.engine_generation=$6 AND s.chat_model=$7 AND s.chat_binding=$8
				AND NOT EXISTS(SELECT FROM session_messages WHERE session_id=s.id AND turn_id=$4 AND queue_input ? 'effect_attempted')
				AND NOT EXISTS(SELECT FROM task_cards WHERE target_session_id=s.id AND turn_id=$4 AND effect_attempted)`,
				append(call.liveArgs(), target.Generation, target.Model, target.Binding)...) && !committedCard(ctx, t, key, turn)
			if retry && delivery != nil {
				delivery = a.prepareMemorySync(ctx, t, call, target, payload, true)
			}
		})
		if retry {
			if reply.NeedHandoff {
				delete(payload, "external_session_id")
				setHistory(true)
			}
			reply, err = invoke()
		}
	}
	if err == nil && (reply.NeedFull || reply.NeedHandoff || strings.TrimSpace(reply.Text) == "" && !committedCard(ctx, a.db, key, turn)) {
		err = modelEmpty
	}
	a.finishSourceGuard(ctx, call, token, err == nil && ctx.Err() == nil)
	reply.historyAudience = historyAudience
	if err == nil && ctx.Err() == nil {
		reply.memoryDelivery = delivery
	}
	if err == nil && profileSeen > 0 {
		exec(ctx, a.db, "UPDATE bot_sessions SET profile_seen_seq=greatest(profile_seen_seq,$2) WHERE id=$1 AND active_turn_id=$3", key, profileSeen, turn)
	}
	// Late assistant excerpts can be read after the turn capability is
	// revoked. Scrub exact runtime values before persistence.
	reply.Text = a.runtimeLiteralsText(reply.Text, token)
	reply.Thinking = a.runtimeLiteralsText(reply.Thinking, token)
	if im {
		reply.Text = a.connectorText(reply.Text, token)
		reply.Thinking = a.connectorText(reply.Thinking, token)
	}
	if call.sourceGuard != nil && err == nil && ctx.Err() == nil {
		tags := a.sourceTags(ctx, a.db, p.UserID)
		for _, field := range []*string{&reply.Text, &reply.Thinking} {
			if tags.contains(a.sourceKey(p.UserID), *field) {
				*field = "[redacted]"
			}
		}
	}
	reply.sanitize(target)
	return reply, err
}

func (a *app) writeChatModelReply(w http.ResponseWriter, ctx context.Context, p actor, key, messageID, replyID, text, thinking string, attachments []attachmentMetadata) {
	response := map[string]any{"text": text, "thinking": thinking, "session_id": key, "message_id": messageID,
		"attachments": attachments,
		"messages":    many(ctx, a.db, `SELECT `+publicSessionMessageColumns+`,`+messageAttachments+` FROM session_messages m`+messageDecision+`JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1 AND s.id=$2 AND m.id IN ($3,$4) ORDER BY m.created_at,m.id`, p.UserID, key, messageID, replyID)}
	var pending sql.NullString
	if err := a.db.QueryRowContext(ctx, `SELECT `+publicQuestion+` FROM decisions d WHERE d.user_id=$1 AND d.session_id=$2 AND d.id=$3`, p.UserID, key, replyID).Scan(&pending); err == nil && pending.Valid {
		response["question_card"] = json.RawMessage(pending.String)
	}
	jsonOut(w, 200, response)
}
