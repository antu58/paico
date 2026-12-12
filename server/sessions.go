package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Sessions belong exclusively to the authenticated human and retain confirmed
// execution results through the messages that initiated each worker.
const chatSessionOwner = `user_id=$1 AND EXISTS(SELECT 1 FROM users WHERE id=$1 AND subject=$2)`
const chatSessionRecent = ` ORDER BY last_message_at DESC,id ASC`
const chatSessionColumns = `id,user_id,bot_id,title,title_customized,source_bot_id,collaboration_id,connector_id,connector_kind,external_chat_id,closed_at,
    CASE WHEN active_turn_id IS NOT NULL OR EXISTS (
      SELECT 1 FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id
        AND w.status IN ('queued','running','waiting_user')) OR EXISTS (
      SELECT 1 FROM bot_collaborations c WHERE c.user_id=bot_sessions.user_id AND
        ((c.origin_session_id=bot_sessions.id AND c.expect_reply) OR c.target_session_id=bot_sessions.id) AND c.status IN ('queued','running','waiting_user'))
    THEN 'running' ELSE status END AS status,chat_engine,chat_model,chat_thinking,active_turn_id,deleting_at,unread_count,has_unread,needs_you,last_read_at,last_message_at,
    CASE WHEN needs_you AND last_message_preview='节点执行需要你确认' THEN '任务执行需要你确认' ELSE last_message_preview END AS last_message_preview,created_at,updated_at,
    COALESCE((SELECT jsonb_agg(w.value ORDER BY m.created_at,m.id,w.ordinality) FROM session_messages m
        CROSS JOIN LATERAL jsonb_array_elements(m.worker_ids) WITH ORDINALITY w WHERE m.session_id=bot_sessions.id),'[]') AS worker_ids,
    COALESCE((SELECT jsonb_agg(w.value ORDER BY m.created_at,m.id,w.ordinality) FROM session_messages m
        CROSS JOIN LATERAL jsonb_array_elements(m.workers) WITH ORDINALITY w WHERE m.session_id=bot_sessions.id),'[]') AS workers` + "," + sessionDraftAttachments

// Keep the checksummed baseline and stored history intact. Only translate the
// exact platform-generated task receipt prefixes in the public projection;
// user messages and arbitrary model replies are not rewritten.
const publicSessionMessageColumns = `m.id,m.session_id,m.role,
    CASE
      WHEN m.role='assistant' AND m.turn_id IS NULL AND
        (m.content LIKE '节点任务已完成%' OR m.content LIKE '节点任务执行失败%' OR m.content LIKE '节点任务已取消%') AND
        EXISTS (SELECT 1 FROM workers w WHERE w.user_id=(SELECT user_id FROM bot_sessions WHERE id=m.session_id)
          AND w.session_id=m.session_id AND m.id=md5(w.id||'worker-final'))
        THEN regexp_replace(m.content,'^节点任务','任务')
      WHEN m.role='assistant' AND m.worker_ids<>'[]'::jsonb AND m.content LIKE '已提交任务，工作节点：%'
        THEN regexp_replace(m.content,'^已提交任务，工作节点：','已提交任务，设备：')
      ELSE m.content END AS content,
    m.thinking,m.question_card,m.execution_route,m.created_project_id,m.created_group_id,m.created_at,
    m.item_id,m.worker_ids,m.workers,m.card_status,m.status,m.error,m.turn_id,m.attachment_count,
    m.queue_input->>'client_message_id' AS client_message_id,m.reply_to_message_id,m.webhook_origin,m.interrupted,m.engine_switch,m.queue_input->'source' AS source,
    COALESCE(m.queue_input->'local_files','[]'::jsonb) AS local_files`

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
	d := a.platformChatDefaults()
	exec(ctx, q, `INSERT INTO bot_sessions(id,user_id,bot_id,title,chat_engine,chat_model,chat_thinking)
	SELECT $4,$1,$3,$5,$6,$7,$8 FROM users WHERE id=$1 AND subject=$2`, p.UserID, p.Subject, bot, key, sessionTitle(title), d.Engine, d.Model, d.Thinking)
	return key
}

func (a *app) createBackgroundChatSession(ctx context.Context, q querier, p actor, bot, title string) string {
	key := a.createChatSession(ctx, q, p, bot, title)
	d := a.backgroundChatDefaults(ctx, q, p.UserID, bot, "")
	exec(ctx, q, "UPDATE bot_sessions SET chat_engine=$2,chat_model=$3,chat_thinking=$4 WHERE id=$1", key, d.Engine, d.Model, d.Thinking)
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
		jsonOut(w, 200, map[string]any{"items": a.chatPreferenceRows(many(ctx, a.db, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND bot_id=$3`+visibleChatSessionSQL("bot_sessions")+chatSessionRecent, p.UserID, p.Subject, bot))})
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
				require(exists(ctx, t, `SELECT 1 FROM bot_sessions WHERE id=$1 AND `+unusedChatSessionSQL("bot_sessions"), key), 409, sessionIDConflict)
				status = http.StatusOK
			}
			result = one(ctx, t, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key)
		})
		jsonOut(w, status, a.chatPreferenceRow(result))
		return
	}
	key := a.createChatSession(ctx, a.db, p, bot, i.str("title"))
	jsonOut(w, 201, a.chatPreferenceRow(one(ctx, a.db, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key)))
}

func (a *app) chatSessionMessages(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	a.chatSessionBot(ctx, a.db, p, key)
	jsonOut(w, 200, map[string]any{"items": many(ctx, a.db, `SELECT `+publicSessionMessageColumns+`,`+messageAttachments+` FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.id=$3 AND s.user_id=$1 AND EXISTS(SELECT 1 FROM users WHERE id=$1 AND subject=$2) ORDER BY m.created_at ASC,m.id ASC`, p.UserID, p.Subject, key), "draft_attachments": chatDrafts(ctx, a.db, p, key)})
}

func (a *app) readChatSession(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	a.chatSessionBot(ctx, a.db, p, key)
	changed(ctx, a.db, `UPDATE bot_sessions SET unread_count=0,has_unread=false,last_read_at=now(),updated_at=now() WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key)
	jsonOut(w, 200, a.chatPreferenceRow(one(ctx, a.db, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key)))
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
		*patch.Title = sessionTitle(*patch.Title)
	}
	return patch
}

func (a *app) updateChatSession(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	a.chatSessionBot(ctx, a.db, p, key)
	patch := parsePlainSessionPatch(readInput(w, r))
	var endedTurn sql.NullString
	var abortExternal bool
	var turnGeneration int
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if patch.Status != nil && *patch.Status == "idle" {
			var pending sql.NullString
			var status, engine string
			must(t.QueryRowContext(ctx, `SELECT project_relation_state::text,status,COALESCE(active_turn_engine,chat_engine,''),active_turn_id,coalesce(active_turn_generation,0) FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3 FOR UPDATE`, p.UserID, p.Subject, key).Scan(&pending, &status, &engine, &endedTurn, &turnGeneration))
			abortExternal = status == "running" && engine != "" && engine != "pi"
			persistPendingRelationCard(ctx, t, key, pending)
			exec(ctx, t, `UPDATE session_messages SET status='failed',error='回复中断，请重试' WHERE session_id=$1 AND status='sending' AND EXISTS(SELECT 1 FROM bot_sessions WHERE id=$1 AND user_id=$2)`, key, p.UserID)
		}
		changed(ctx, t, `UPDATE bot_sessions SET
		status=CASE WHEN EXISTS(SELECT 1 FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id AND w.status IN ('queued','running')) THEN 'running' ELSE COALESCE($4::text,status) END,
		needs_you=CASE WHEN $5::boolean IS NULL THEN needs_you ELSE ($5::boolean OR skiff_session_pending(bot_sessions.id)) END,
		has_unread=COALESCE($6::boolean,has_unread),
		unread_count=CASE WHEN $6::boolean IS NULL THEN unread_count WHEN $6 THEN GREATEST(1,unread_count) ELSE 0 END,
		last_read_at=CASE WHEN $6::boolean=false THEN now() ELSE last_read_at END,
		title=COALESCE($7::text,title),
		title_customized=title_customized OR $7::text IS NOT NULL,
		active_turn_id=CASE WHEN $4::text='idle' THEN NULL ELSE active_turn_id END,
		updated_at=now() WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key, patch.Status, patch.NeedsYou, patch.HasUnread, patch.Title)
		if patch.Status != nil && *patch.Status == "idle" {
			exec(ctx, t, "UPDATE bot_sessions SET close_after_turn_id=NULL WHERE user_id=$1 AND id=$2", p.UserID, key)
			refreshSessionNeedsYou(ctx, t, p.UserID, key)
		}
	})
	if endedTurn.Valid {
		a.chatStreams.finish(p.UserID, key, endedTurn.String, "canceled", "")
	}
	if abortExternal {
		a.abortChatTurn(p, key, endedTurn.String, turnGeneration)
	}
	jsonOut(w, 200, a.chatPreferenceRow(one(ctx, a.db, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key)))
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
				UNION ALL SELECT 1 FROM bot_collaborations WHERE user_id=$1 AND (origin_session_id=$2 OR target_session_id=$2) AND status IN `+collaborationActive, p.UserID, key), 409, activeWorkersError)
			require(!exists(ctx, q, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", p.UserID, bot), 409, deletionInProgress)
			require(op != nil || !exists(ctx, q, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", p.UserID, key), 409, deletionInProgress)
		}
		validate(conn)
		a.deleteAttachmentFiles(ctx, conn, p.UserID, key, false)
		tx(ctx, conn, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			notificationLock(ctx, t, p.UserID)
			// A plain Pi turn may finish during attachment cleanup. Read its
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
			exec(ctx, t, `INSERT INTO event_outbox(type,user_id,resource_type,resource_id,payload) VALUES('cloud_storage.updated',$1,'workspace',$1,'{}')`, p.UserID)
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
	if status == "running" && engine != "" && engine != "pi" {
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

// Each conversation has its own runtime namespace. The handler registers only
// a scoped collaborator-lookup capability, never a task or mutation capability.
func plainChatPayload(p actor, bot, key, name, persona, model, thinking, message string) map[string]any {
	return map[string]any{
		"user_id": p.UserID, "bot_id": bot, "session_key": digest("plain-chat|" + p.Subject + "|" + key),
		"name": name, "persona": persona, "model": model, "thinking": thinking,
		"message": message, "permission": "plain_chat", "memory": "", "skills": []any{},
		"token": id() + id(),
	}
}

func (a *app) finishPlainChat(p actor, key, turn, content, thinking string, succeeded bool, failureReason ...string) bool {
	return a.finishForegroundReply(p, key, turn, foregroundReplyID(key, turn), chatModelReply{Text: content, Thinking: thinking}, succeeded, failureReason...)
}

// Retry only the transaction. A failed COMMIT response can still mean the
// deterministic reply and its side effects are already durable.
func (a *app) finishForegroundReply(p actor, key, turn, replyID string, reply chatModelReply, succeeded bool, failureReason ...string) bool {
	stored := false
	for attempt := 0; ; attempt++ {
		err := func() (failure any) {
			defer func() { failure = recover() }()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tx(ctx, a.db, func(t *sql.Tx) {
				userLock(ctx, t, p.UserID)
				if succeeded && exists(ctx, t, `SELECT 1 FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1 AND s.id=$2 AND m.turn_id=$3 AND m.id=$4 AND m.role='assistant' AND m.status='sent'`, p.UserID, key, turn, replyID) {
					stored = true
					return
				}
				stored = finishPlainChatMessageTx(ctx, t, p, key, turn, replyID, reply, succeeded, failureReason...)
				if stored {
					if reply.memorySeen > 0 {
						exec(ctx, t, "UPDATE bot_sessions SET memory_seen_seq=greatest(memory_seen_seq,$2) WHERE id=$1", key, reply.memorySeen)
					}
					a.finishCollaborationResponse(ctx, t, p.UserID, key, turnCollaboration(ctx, t, p.UserID, key, turn), reply.Text)
				}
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
	} else if succeeded {
		status = "canceled"
	}
	a.chatStreams.finish(p.UserID, key, turn, status, message)
	a.collaborationDispatcher().signal()
	a.imDispatcher().signal()
	a.foregroundDispatcher().signal()
	return stored
}

// The scheduler can commit a reply and the schedule outcome/notification in
// one transaction, while regular conversations use the same message updates.
func finishPlainChatMessageTx(ctx context.Context, t *sql.Tx, p actor, key, turn, replyID string, reply chatModelReply, succeeded bool, failureReason ...string) bool {
	content, thinking, externalID := reply.Text, reply.Thinking, reply.ExternalSessionID
	var pending sql.NullString
	err := t.QueryRowContext(ctx, `SELECT project_relation_state::text FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3 AND active_turn_id=$4 FOR UPDATE`, p.UserID, p.Subject, key, turn).Scan(&pending)
	if err == sql.ErrNoRows {
		return false
	}
	must(err)
	if !succeeded {
		// A tool may have proposed a real relationship before the model
		// response failed. Preserve the proposal and its actionable card
		// rather than silently losing it or leaving an invisible pending.
		createdCard := persistPendingRelationCard(ctx, t, key, pending)
		reason := firstConfigured(append(failureReason, "回复失败，请重试")...)
		res, err := t.ExecContext(ctx, `UPDATE session_messages SET status='failed',error=$3 WHERE session_id=$1 AND turn_id=$2 AND status='sending'`, key, turn, reason)
		must(err)
		count, err := res.RowsAffected()
		must(err)
		exec(ctx, t, `UPDATE bot_sessions SET status=CASE WHEN EXISTS(SELECT 1 FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id AND w.status IN ('queued','running')) THEN 'running' ELSE 'idle' END,active_turn_id=NULL,active_turn_expires_at=NULL,updated_at=now(),needs_you=needs_you OR skiff_session_pending(id),has_unread=has_unread OR $2::boolean,unread_count=unread_count+CASE WHEN $2::boolean THEN 1 ELSE 0 END,last_message_at=CASE WHEN $3::boolean THEN now() ELSE last_message_at END,last_message_preview=CASE WHEN $3::boolean THEN '请确认以下项目关系。' ELSE last_message_preview END WHERE id=$1`, key, count > 0 || createdCard, createdCard)
		finishWorkspaceClose(ctx, t, p.UserID, key, turn, false)
		return false
	}
	var card any
	if pending.Valid {
		var proposal projectRelationProposal
		must(json.Unmarshal([]byte(pending.String), &proposal))
		if !hasPendingRelationCard(ctx, t, key, proposal.ProposalID) {
			b, err := json.Marshal(proposal.card())
			must(err)
			card = string(b)
		}
	}
	if !externalChatSessionID.MatchString(externalID) {
		externalID = ""
	}
	res, err := t.ExecContext(ctx, `UPDATE bot_sessions SET external_session_id=CASE WHEN chat_engine<>'pi' AND active_turn_engine=chat_engine AND active_turn_generation=engine_generation AND $6<>'' THEN $6 ELSE external_session_id END,
        external_session_audience=CASE WHEN chat_engine<>'pi' AND active_turn_engine=chat_engine AND active_turn_generation=engine_generation AND $6<>'' THEN $7 ELSE external_session_audience END,
		engine_handoff=CASE WHEN active_turn_engine=chat_engine AND active_turn_generation=engine_generation THEN NULL
			WHEN engine_handoff IS NOT NULL AND engine_handoff->>'from_engine'=active_turn_engine
			AND (engine_handoff->>'previous_engine_generation')::integer=active_turn_generation AND $6<>''
			THEN jsonb_set(engine_handoff,'{previous_external_session_id}',to_jsonb($6::text))
			ELSE engine_handoff END,status=CASE WHEN EXISTS(SELECT 1 FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id AND w.status IN ('queued','running')) THEN 'running' ELSE 'idle' END,active_turn_id=NULL,active_turn_expires_at=NULL,needs_you=needs_you OR skiff_session_pending(id),unread_count=unread_count+1,has_unread=true,last_message_at=now(),last_message_preview=$5,updated_at=now() WHERE `+chatSessionOwner+` AND id=$3 AND active_turn_id=$4`, p.UserID, p.Subject, key, turn, textPreview(content, 160), externalID, reply.historyAudience)
	must(err)
	n, err := res.RowsAffected()
	must(err)
	// Deletion while a reply is in flight is final; never recreate the row.
	if n != 0 {
		exec(ctx, t, `UPDATE session_messages SET status='sent',error='',history_audience=$3 WHERE session_id=$1 AND turn_id=$2 AND status='sending'`, key, turn, reply.historyAudience)
		// Only a pre-upgrade, unprocessed worker receipt can have an existing
		// synthetic reply. Replace that row in place, never append a second bubble.
		changed(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,thinking,question_card,reply_to_message_id,turn_id,created_at,history_audience) VALUES($1,$2,'assistant',$3,$4,$5,(SELECT id FROM session_messages WHERE session_id=$2 AND role='user' AND turn_id=$6),$6,clock_timestamp(),$7)
			ON CONFLICT (id) DO UPDATE SET content=excluded.content,thinking=excluded.thinking,question_card=excluded.question_card,history_audience=excluded.history_audience,turn_id=excluded.turn_id,created_at=excluded.created_at
			WHERE session_messages.session_id=$2 AND session_messages.role='assistant' AND session_messages.turn_id IS NULL AND EXISTS (
				SELECT 1 FROM bot_collaboration_turns q WHERE q.session_id=$2 AND q.turn_id=$6 AND q.kind='worker_receipt' AND md5(q.worker_id||'worker-final')=$1)`, replyID, key, content, thinking, card, turn, reply.historyAudience)
		finishWorkspaceClose(ctx, t, p.UserID, key, turn, true)
		return true
	}
	return false
}

func (a *app) runPlainChatModel(w http.ResponseWriter, ctx context.Context, p actor, bot, key, turn, messageID, name, persona, prompt string, target cloudChatTarget, externalID string, images []piImage, attachments []attachmentMetadata) {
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
		// Publish the failed original message before sending the HTTP response.
		a.finishPlainChat(p, key, turn, "", "", false)
		completed = true
		if w == nil {
			return
		}
		if quota, ok := err.(quotaExceeded); ok {
			jsonOut(w, 413, map[string]any{"error": quota.Error(), "code": quotaExceededCode, "used_bytes": quota.UsedBytes, "quota_bytes": quota.QuotaBytes, "session_id": key, "message_id": messageID})
			return
		}
		if denial, ok := err.(resourceDenial); ok {
			var detail map[string]json.RawMessage
			must(json.Unmarshal(denial.body, &detail))
			detail["session_id"] = mustJSON(key)
			detail["message_id"] = mustJSON(messageID)
			jsonOut(w, denial.status, detail)
			return
		}
		jsonOut(w, 503, map[string]any{"error": "回复失败，请重试", "session_id": key, "message_id": messageID})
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
func (a *app) invokePlainChatModel(ctx context.Context, p actor, bot, key, turn, messageID, name, persona, prompt string, target cloudChatTarget, externalID string, images []piImage, scheduled bool, webhook ...webhookTurn) (chatModelReply, error) {
	im, _ := ctx.Value(imTurnContextKey{}).(bool)
	payload := plainChatPayload(p, bot, key, name, persona, target.Model, target.Thinking, prompt)
	payload["session_key"] = chatRuntimeKey(p, key, target.Generation)
	if im {
		prompt = a.connectorRoutingContext(ctx, p.UserID, bot, key, false) + prompt
		payload["im_connector"] = true
		payload["external"] = true
	}
	target.apply(payload, externalID)
	payload["turn_id"] = turn
	payload["message_id"] = messageID
	if len(images) > 0 {
		payload["images"] = images
	}
	// Profile and project tools are scoped to this trusted actor and member.
	// Task dispatch is scoped to this active owner conversation; item mutation
	// still requires its dedicated pathway.
	token := payload["token"].(string)
	until := time.Now().Add(10 * time.Minute)
	if p.Expires.Before(until) {
		until = p.Expires
	}
	collaboration, _ := ctx.Value(collaborationContextKey{}).(bool)
	call := callContext{Actor: p, Bot: bot, External: im, IM: im, Collaboration: collaboration, Permission: "plain_chat", Session: key, Turn: turn, SourceMessageID: messageID, Until: until, Scheduled: scheduled}
	if len(webhook) > 0 {
		call.Webhook, call.External = webhook[0], true
		payload["webhook_permission"] = call.Webhook.Permission
		if call.Webhook.Permission == "auto_dispatch" {
			prompt = a.connectorRoutingContext(ctx, p.UserID, bot, key, true) + prompt
		}
	}
	// The MCP runtime hides global search outside a real owner input.
	// The callback independently rechecks the persisted turn provenance.
	var seen, profileSeen int64
	var notice, historyAudience string
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		admitWorkspaceOrigin(ctx, t, &call)
		payload["root_origin"], payload["workspace_write_mode"] = call.origin(), call.workspaceMode()
		payload["task_write_allowed"] = taskWriteAllowed(call)
		payload["is_secretary"] = isSecretary(ctx, t, p.UserID, bot)
		runtimeToolHints(ctx, t, payload, p.UserID, bot, key, turn)
		currentName, summary, soul, seq := a.syncSoulProfile(ctx, t, p.UserID, bot, false)
		payload["name"], payload["summary"], payload["soul"] = currentName, summary, soul
		// The seeded welcome is in the UI transcript, not in the model's native
		// history. Carry it into the first successful reply (including a device
		// event) so a short response like “yes” has the same context on both sides.
		var previous int64
		var welcome sql.NullString
		var previousAudience string
		must(t.QueryRowContext(ctx, `SELECT s.profile_seen_seq,s.external_session_audience, (SELECT m.content FROM session_messages m
			WHERE m.id=$3 AND m.session_id=s.id AND m.role='assistant' AND NOT EXISTS
			(SELECT 1 FROM session_messages r WHERE r.session_id=s.id AND r.role='assistant' AND r.turn_id IS NOT NULL AND r.status='sent'))
			FROM bot_sessions s WHERE s.user_id=$1 AND s.id=$2`, p.UserID, key, welcomeMessageID(p.UserID)).Scan(&previous, &previousAudience, &welcome))
		audience := a.projectMemoryView(ctx, t, call, payload)
		historyAudience, _ = payload["audience_key"].(string)
		if historyAudience != previousAudience {
			delete(payload, "external_session_id")
		} else if historyAudience != "" && target.Engine != "pi" && externalChatSessionID.MatchString(externalID) {
			payload["external_session_id"] = externalID
		}
		if historyAudience != "" {
			payload["history_audience"] = historyAudience
		}
		if audience == originOwner && call.Collaboration {
			payload["owner_worker_receipt"] = true
		}
		if seq > previous && audience == originOwner {
			notice = "[系统提示：你作为派派的最新对外名称/简介为 " + memoryQuoted(currentName) + " / " + memoryQuoted(summary) + "。请以 SOUL.md 开头的最新自我介绍为准，并以第一人称与主人交流。]\n"
			profileSeen = seq
		}
		if welcome.Valid && !target.HandoffPending && (audience == originOwner || call.origin() == originBusinessEvent && !call.Scheduled && !call.External && !call.Collaboration) {
			notice += "[此前你在本会话发给主人的欢迎消息，仅作上下文：" + memoryQuoted(welcome.String) + "]\n"
		}
		payload["search_restricted"] = audience != originOwner || !searchOwnerTurn(ctx, t, call)
		evidence, canSave := ownerMemoryEvidence(ctx, t, call)
		direct := audience == originOwner && canSave && !evidence.WorkerReceipt
		payload["owner_memory_write"] = direct
		if canSave && evidence.WorkerReceipt {
			payload["owner_worker_memory_save"] = true
			payload["workspace_write_mode"] = "direct" // MCP still fences every other direct action on !background.
		}
		if direct {
			memoryNotice, seq := a.memoryNotice(ctx, t, call, messageID)
			// Keep cross-engine history a contiguous, trimmable prefix. The
			// memory notice belongs to the current turn and must survive trimming.
			notice += memoryNotice
			seen = seq
		}
	})
	payload["message"] = notice + prompt
	if target.HandoffPending {
		current := notice + prompt
		message := a.handoffPrompt(ctx, p, key, turn, messageID, current, historyAudience)
		payload["message"] = message
		if extra := len(message) - len(current); extra > 0 {
			payload["handoff_context_bytes"] = extra
		}
	}
	a.callsMu.Lock()
	if a.calls == nil {
		a.calls = map[string]callContext{}
	}
	a.calls[token] = call
	a.callsMu.Unlock()
	defer func() { a.callsMu.Lock(); delete(a.calls, token); a.callsMu.Unlock() }()
	// A disconnected browser must not leave the Pi process writing a deleted
	// session's transcript after this handler has already cleaned its files.
	// Keep waiting for the bounded runtime request, but revoke tool capability
	// immediately when the original request is canceled.
	stopRevoke := context.AfterFunc(ctx, func() { a.callsMu.Lock(); delete(a.calls, token); a.callsMu.Unlock() })
	defer stopRevoke()
	payload["skills"] = many(ctx, a.db, `SELECT s.name,s.id AS skill_id,v.version,v.content_hash,v.content,v.references_manifest AS references FROM skills s JOIN bot_skills bs ON (s.user_id,s.id)=(bs.user_id,bs.skill_id) JOIN LATERAL(SELECT version,content_hash,content,references_manifest FROM skill_versions WHERE user_id=s.user_id AND skill_id=s.id ORDER BY version DESC LIMIT 1)v ON true WHERE s.user_id=$1 AND bs.bot_id=$2 AND s.scope IN ('bot','both') AND s.deleted_at IS NULL`, p.UserID, bot)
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
	var result json.RawMessage
	var err error
	if target.Engine == "pi" || target.Engine == "" {
		result, err = a.piRequest(runtimeCtx, path, payload, p, "bot_chat", stream)
	} else {
		result, err = a.runtimeRequest(runtimeCtx, path, payload, stream)
	}
	var reply chatModelReply
	if err == nil && (json.Unmarshal(result, &reply) != nil || strings.TrimSpace(reply.Text) == "") {
		err = modelEmpty
	}
	reply.historyAudience = historyAudience
	reply.memorySeen = seen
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
	reply.sanitize(target)
	return reply, err
}

func (a *app) writeChatModelReply(w http.ResponseWriter, ctx context.Context, p actor, key, messageID, replyID, text, thinking string, attachments []attachmentMetadata) {
	response := map[string]any{"text": text, "thinking": thinking, "session_id": key, "message_id": messageID,
		"attachments": attachments,
		"messages":    many(ctx, a.db, `SELECT `+publicSessionMessageColumns+`,`+messageAttachments+` FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1 AND s.id=$2 AND m.id IN ($3,$4) ORDER BY m.created_at,m.id`, p.UserID, key, messageID, replyID)}
	var pending sql.NullString
	if err := a.db.QueryRowContext(ctx, "SELECT m.question_card::text FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1 AND s.id=$2 AND m.id=$3", p.UserID, key, replyID).Scan(&pending); err == nil && pending.Valid {
		response["question_card"] = json.RawMessage(pending.String)
	}
	jsonOut(w, 200, response)
}
