package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/antu58/paico/packages/protocol"
	"github.com/antu58/paico/server/eventbus"
)

// Sessions belong exclusively to the authenticated human and retain confirmed
// execution results through the messages that initiated each worker.
const chatSessionOwner = `user_id=$1 AND EXISTS(SELECT 1 FROM users WHERE id=$1 AND subject=$2 AND deleted_at IS NULL)`
const chatSessionRecent = ` ORDER BY last_message_at DESC,id ASC`

// A 120-character card title holds at most 60 pairs. PostgreSQL has no
// recursive regex; allow truncation at any depth in the shorter topic title.
func plainPreviewSQL(expr string) string {
	target := `[^()]*`
	for range sessionTitleLimit {
		target = `(?:[^()]|\(` + target + `(?:\)|$))*`
	}
	return `trim(regexp_replace(regexp_replace(regexp_replace(` + expr + `,
		'!?\[([^]]*)\]\(` + target + `(?:\)|$)','\1','g'),'file://[^[:space:]<>]+','','gi'),'[[:space:]]+',' ','g'))`
}

const sessionLocale = `(SELECT lower(split_part(coalesce(preferred_locale,'zh'),'-',1))='zh' AS zh
                       FROM users WHERE id=bot_sessions.user_id)`

// Look up only the newest message, never an older card behind a normal reply.
// Identity determines direction on both anchors. Never quote an outcome.
var handoffPreview = `(
 SELECT concat_ws(' · ', CASE ` + receiptSource + `
   WHEN 'dispatch' THEN CASE WHEN zh THEN '来自 调度系统 · ' ELSE 'From Dispatch · ' END
   WHEN 'unknown' THEN CASE WHEN zh THEN '收到 反馈 · ' ELSE 'Received Feedback · ' END
   ELSE CASE WHEN c.to_bot_id=bot_sessions.bot_id THEN CASE WHEN zh THEN '来自 ' ELSE 'From ' END
             ELSE CASE WHEN zh THEN '发给 ' ELSE 'To ' END END
   END||peer.name,
   nullif(left(` + plainPreviewSQL("c.title") + `,120),''))
 FROM (SELECT id,role,content,queue_input->>'card_id' AS card_id FROM ` + visibleMessages + `
       WHERE session_id=bot_sessions.id ORDER BY position DESC LIMIT 1) m
 JOIN task_cards c ON c.user_id=bot_sessions.user_id AND c.kind<>'decision' AND
   (c.id=m.card_id OR c.origin_message_id=m.id)
 LEFT JOIN task_cards original ON (original.user_id,original.id)=(c.user_id,c.reply_to_card_id)
 LEFT JOIN workers w ON (w.user_id,w.id)=(c.user_id,c.reply_to_card_id)
 LEFT JOIN bots b ON b.user_id=c.user_id AND b.id=CASE WHEN c.to_bot_id=bot_sessions.bot_id THEN c.from_bot_id ELSE c.to_bot_id END
 LEFT JOIN agent_nodes n ON (n.user_id,n.id)=(c.user_id,c.node_id)
 CROSS JOIN LATERAL (SELECT coalesce(b.name,nullif(n.alias,''),n.name,'') AS name) peer
 CROSS JOIN LATERAL ` + sessionLocale + ` locale
 WHERE m.role='assistant' AND m.content='' AND c.from_kind IN ('device','pai')
 LIMIT 1)`

var previewFallback = `CASE WHEN collaboration_id IS NOT NULL THEN ` + plainPreviewSQL("last_message_preview") + `
               ELSE last_message_preview END`
var sessionPreview = "coalesce(" + handoffPreview + "," + previewFallback + ") AS last_message_preview"

var sessionTitleSQL = `CASE WHEN bot_sessions.collaboration_id IS NULL THEN bot_sessions.title
    ELSE coalesce(nullif(` + plainPreviewSQL("bot_sessions.title") + `,''),
        CASE WHEN ` + sessionLocale + ` THEN '协作话题' ELSE 'Collaboration topic' END) END`

var chatSessionColumns = `id,user_id,bot_id,revision,turn_revision,` + sessionTitleSQL + ` AS title,
    is_main,source_bot_id,collaboration_id,connector_id,connector_kind,external_chat_id,closed_at,
    (SELECT result_id::bigint FROM session_intent_receipts d WHERE d.user_id=bot_sessions.user_id AND d.bot_id=bot_sessions.bot_id
      AND d.session_id=bot_sessions.id AND d.scope='history-clear' AND d.intent_key='latest') AS history_cleared_through,
    ` + eventbus.SessionStatusSQL + ` AS status,chat_engine,chat_provider,chat_model,chat_thinking,
    CASE chat_speed WHEN 'priority' THEN 'fast' WHEN 'default' THEN 'standard' WHEN 'normal' THEN 'standard' ELSE chat_speed END AS chat_speed,active_turn_id,deleting_at,unread_count,needs_you,last_read_at,last_message_at,
    handoff.heading IS NOT NULL AS handoff_preview,coalesce(handoff.heading,` + previewFallback + `) AS last_message_preview,created_at,updated_at,live.runtime_activity,
    ` + sessionDraftAttachments

var chatSessionFrom = eventbus.SessionFromSQL + "CROSS JOIN LATERAL (SELECT " + handoffPreview + " AS heading OFFSET 0) handoff "

const deliveryCards = eventbus.DeliveryCardsSQL

var chatSessionSelect = "SELECT " + chatSessionColumns + chatSessionFrom

// Only link real counterparts. Use the receipt's actual delivery topic after
// an archive, never a guessed main conversation or a similarly named topic.
const chatPeer = `CASE WHEN c.from_kind='pai' AND c.to_kind='pai' AND c.origin='owner_workbench' AND c.grant_ref IS NULL THEN
    (SELECT jsonb_build_object('session_id',s.id,'message_id',p.id) FROM session_messages p
     JOIN bot_sessions s ON s.id=p.session_id JOIN bots peer ON (peer.user_id,peer.id)=(s.user_id,s.bot_id)
     WHERE p.id=CASE WHEN m.id=c.id THEN c.origin_message_id ELSE c.id END AND s.user_id=c.user_id
       AND s.id=CASE WHEN m.session_id=c.origin_session_id THEN c.target_session_id ELSE c.origin_session_id END
       AND peer.deleted_at IS NULL AND peer.deleting_at IS NULL AND ` + internalTopic + `) END AS peer,`

var publicSessionMessageColumns = `m.id,m.session_id,m.position,m.role,m.content,
    CASE WHEN d.kind='task-question' AND d.payload_json#>'{card,worker_decision,options,0}' IS NOT NULL THEN NULL ELSE ` + replyKind + ` END AS reply_kind,` + publicQuote + ` AS quote,
    CASE WHEN m.role='assistant' AND m.queue_input ? 'receipt_feedback' THEN (m.queue_input->'receipt_feedback')::json
    ELSE (SELECT row_to_json(card) FROM (` + cardFields + chatPeer + chatCardDetails + ` WHERE c.kind<>'decision' AND NOT (m.role='user' AND m.queue_input ? 'quoted_message_id') AND
      (c.origin_message_id=m.id OR (c.id=m.queue_input->>'card_id' AND
      (m.id=c.id AND m.session_id=CASE WHEN c.kind='receipt' THEN c.origin_session_id ELSE c.target_session_id END OR
      c.to_kind='device' AND (w.session_id,w.message_id)=(m.session_id,m.id)))) LIMIT 1) card) END AS task_card,
    CASE WHEN m.role='assistant' THEN (` + resourceProjection + `)->'resource_card' END AS resource_card,
    CASE WHEN m.role='assistant' AND m.queue_input ? 'resource_refs' THEN (` + resultCards + `m.queue_input->'resource_refs'` + resultSources + `) END AS resource_links,
    ` + publicTopicSplit + ` AS topic_split,m.queue_input->'topic_context' AS topic_context,m.queue_input->'topic_message' AS topic_message,
    CASE WHEN NOT m.queue_input ? 'sensitive' THEN (m.queue_input#>>'{full_text,length}')::int END AS full_text_length,
    '' AS thinking,m.queue_input->'thinking_ms' AS thinking_ms,` + publicQuestion + ` || CASE WHEN d.kind='task-question' AND EXISTS (
        SELECT FROM task_cards receipt WHERE (receipt.user_id,receipt.id)=(d.user_id,d.result_ref)
        AND receipt.from_kind='owner' AND receipt.status='failed') THEN '{"receipt_failed":true}'::jsonb ELSE '{}'::jsonb END AS question_card,d.payload_json->'route' AS execution_route,m.created_at,
    ` + publicCardStatus + ` AS card_status,m.status,m.error,m.turn_id,
    (m.status='queued' AND m.queue_input ? 'awaiting_claim') AS awaiting_claim,
    m.queue_input->'canvas_ack' AS canvas_ack,
    m.queue_input->>'client_message_id' AS client_message_id,coalesce(m.reply_to_message_id,m.queue_input->>'failed_source') AS reply_to_message_id,m.queue_input->>'activity_turn_id' AS activity_turn_id,m.queue_input->'retryable' AS retryable,m.interrupted,m.engine_switch,CASE WHEN m.role='system' THEN m.queue_input->'memory_update' END AS memory_update,
    CASE WHEN m.role='system' AND m.queue_input ? 'tool_steps' THEN
        CASE WHEN m.queue_input#>>'{tool_steps,-1,status}'='running' AND NOT EXISTS(SELECT FROM bot_sessions live
          WHERE live.id=m.session_id AND live.active_turn_id=m.queue_input->>'activity_turn_id')
          THEN jsonb_set(m.queue_input->'tool_steps','{-1,status}','"canceled"') ELSE m.queue_input->'tool_steps' END END AS tool_steps,
    CASE WHEN m.role='system' THEN m.queue_input->'context_compaction' END AS context_compaction,m.queue_input->'source' AS source`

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
	exec(ctx, q, `INSERT INTO bot_sessions(id,user_id,bot_id,title,activated_at)
	SELECT $4,$1,$3,$5,CASE WHEN $5 IN ('新会话','New chat') THEN NULL ELSE now() END FROM users WHERE id=$1 AND subject=$2`, p.UserID, p.Subject, bot, key, localizedSessionTitle(ctx, q, p.UserID, title))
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
		jsonOut(w, 200, map[string]any{"items": many(ctx, a.db, chatSessionSelect+`WHERE `+chatSessionOwner+` AND bot_id=$3`+visibleChatSessionSQL("bot_sessions")+chatSessionRecent, p.UserID, p.Subject, bot)})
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
			result = one(ctx, t, chatSessionSelect+`WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key)
		})
		jsonOut(w, status, result)
		return
	}
	key := a.createChatSession(ctx, a.db, p, bot, i.str("title"))
	jsonOut(w, 201, one(ctx, a.db, chatSessionSelect+`WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key))
}

func (a *app) chatSessionMessages(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	query, err := url.ParseQuery(r.URL.RawQuery)
	modes := 0
	for _, name := range []string{"client_message_id", "message_id", "before_cursor", "after_cursor"} {
		if query.Has(name) {
			modes += len(query[name])
		}
	}
	if err != nil || modes > 1 || len(query["message_limit"]) > 1 || query.Has("client_message_id") && query.Has("message_limit") {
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
	limit := messageLimit(r)
	if modes == 1 {
		if limit == 0 {
			limit = 48
		}
		page := readMessageWindow(ctx, a.db, p, key, limit, query)
		jsonOut(w, 200, page)
		return
	}
	a.chatSessionBot(ctx, a.db, p, key)
	if limit > 0 {
		items, next := historyPage(ctx, a.db, p.UserID, key, limit)
		jsonOut(w, 200, map[string]any{"items": items, "has_more": next != "", "next_before_cursor": next, "draft_attachments": chatDrafts(ctx, a.db, p, key)})
		return
	}
	jsonOut(w, 200, map[string]any{"items": many(ctx, a.db, projectedMessages+`JOIN bot_sessions s ON s.id=m.session_id WHERE s.id=$3 AND s.user_id=$1 AND EXISTS(SELECT 1 FROM users WHERE id=$1 AND subject=$2) ORDER BY m.position`, p.UserID, p.Subject, key), "draft_attachments": chatDrafts(ctx, a.db, p, key)})
}

func (a *app) readChatSession(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	a.chatSessionBot(ctx, a.db, p, key)
	var revision any
	query, err := url.ParseQuery(r.URL.RawQuery)
	require(err == nil, 400, "invalid through_revision")
	if values, ok := query["through_revision"]; ok {
		v, err := strconv.ParseInt(values[0], 10, 64)
		require(len(values) == 1 && err == nil && v > 0, 400, "invalid through_revision")
		revision = v
	}
	// A late read receipt cannot acknowledge a message that arrived after the
	// client rendered the conversation. Return the newer state on a mismatch.
	exec(ctx, a.db, `UPDATE bot_sessions SET unread_count=0,last_read_at=now(),updated_at=now() WHERE `+chatSessionOwner+`
       AND id=$3 AND ($4::bigint IS NULL OR revision=$4) AND (unread_count>0 OR last_read_at IS NULL)`, p.UserID, p.Subject, key, revision)
	jsonOut(w, 200, one(ctx, a.db, chatSessionSelect+`WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key))
}

type plainSessionPatch struct {
	Status    *string `json:"status"`
	NeedsYou  *bool   `json:"needs_you"`
	HasUnread *bool   `json:"has_unread"`
	Title     *string `json:"-"`
}

func parsePlainSessionPatch(i input) plainSessionPatch {
	var patch plainSessionPatch
	encoded, err := json.Marshal(i)
	must(err)
	if _, ok := i["title"]; ok {
		title := i.str("title")
		require(title != "" && len([]rune(title)) <= sessionTitleLimit && !strings.ContainsRune(title, 0), 400, "INVALID_SESSION_TITLE: expected 1–60 characters")
		patch.Title = &title
	}
	require(json.Unmarshal(encoded, &patch) == nil, 400, "invalid session state")
	require(patch.Status != nil || patch.NeedsYou != nil || patch.HasUnread != nil || patch.Title != nil, 400, "session state required")
	if patch.Status != nil {
		require(*patch.Status == "idle" || *patch.Status == "running", 400, "invalid session status")
	}
	return patch
}

func (a *app) updateChatSession(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	a.editableSessionBot(ctx, p, key)
	i := readInput(w, r)
	require(i["chat"] == nil, 400, "set the chat model on the Pai")
	patch := parsePlainSessionPatch(i)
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
		updated_at=now() WHERE `+chatSessionOwner+` AND id=$3 AND deleting_at IS NULL`, p.UserID, p.Subject, key, patch.Status, patch.HasUnread, patch.Title)
		if patch.NeedsYou != nil || patch.Status != nil {
			refreshSessionNeedsYou(ctx, t, p.UserID, key)
		}
	})
	jsonOut(w, 200, one(ctx, a.db, chatSessionSelect+`WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key))
}

func (a *app) deleteChatSession(w http.ResponseWriter, r *http.Request) {
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	if asyncRequested(r) {
		a.acceptDeletion(w, r, "session", key)
		return
	}
	a.deleteCheckedSession(ctx, p, key, nil, func(t *sql.Tx) {
		if lookupTopicBot(ctx, t, p, key) != "" {
			requireNotMain(ctx, t, p.UserID, key)
			lockChatSession(ctx, t, p, key)
			require(sessionCanClose(ctx, t, p.UserID, key), 409, topicBusy)
		}
	})
	w.WriteHeader(204)
}

func lockChatSession(ctx context.Context, q querier, p actor, key string) (active, workbench bool) {
	must(q.QueryRowContext(ctx, `SELECT active_turn_id IS NOT NULL,`+workbenchSession+`
        FROM bot_sessions s WHERE `+chatSessionOwner+` AND id=$3 FOR UPDATE`, p.UserID, p.Subject, key).Scan(&active, &workbench))
	return
}

func (a *app) deleteSession(ctx context.Context, p actor, key string, op *asyncOperation) {
	a.deleteCheckedSession(ctx, p, key, op, nil)
}
func (a *app) deleteCheckedSession(ctx context.Context, p actor, key string, op *asyncOperation, guard func(*sql.Tx)) {
	if op == nil {
		require(!exists(ctx, a.db, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", p.UserID, key), 409, deletionInProgress)
	}
	var bot string
	var endedTurn sql.NullString
	a.withChatDeletion(ctx, p.UserID, func(conn *sql.Conn) {
		// The connection holds the same user advisory lock through attachment cleanup and commit.
		if guard != nil {
			tx(ctx, conn, guard)
		}
		bot = a.chatSessionBot(ctx, conn, p, key)
		validate := func(q querier) {
			requireNotMain(ctx, q, p.UserID, key)
			require(!exists(ctx, q, localSessionTasks, p.UserID, key), 409, activeTaskError)
			require(!exists(ctx, q, localSessionWork, p.UserID, key), 409, activeWorkersError)
			require(!exists(ctx, q, "SELECT 1 FROM bots WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", p.UserID, bot), 409, deletionInProgress)
			require(op != nil || !exists(ctx, q, "SELECT 1 FROM bot_sessions WHERE user_id=$1 AND id=$2 AND deleting_at IS NOT NULL", p.UserID, key), 409, deletionInProgress)
		}
		validate(conn)
		a.requireCacheIdle(ctx, conn, p.UserID, key)
		a.deleteAttachmentFiles(ctx, conn, p.UserID, key, false)
		tx(ctx, conn, func(t *sql.Tx) {
			userLock(ctx, t, p.UserID)
			notificationLock(ctx, t, p.UserID)
			must(t.QueryRowContext(ctx, "SELECT active_turn_id FROM bot_sessions WHERE "+chatSessionOwner+" AND id=$3 FOR UPDATE", p.UserID, p.Subject, key).Scan(&endedTurn))
			if guard != nil {
				guard(t)
			}
			validate(t)
			exec(ctx, t, `UPDATE connector_inbox SET state='done',body='',reply_text='',sender_id='',reply_id='' WHERE user_id=$1 AND session_id=$2`, p.UserID, key)
			retireSessionDirectories(ctx, t, p.UserID, bot, key)
			changed(ctx, t, `DELETE FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key)
			if op != nil {
				op.complete(ctx, t, p.UserID)
			}
		})
	})
	a.forgetSession(p, bot, key)
	if endedTurn.Valid {
		a.chatStreams.finish(p.UserID, key, endedTurn.String, "canceled", "")
		a.cancelHost(p, endedTurn.String)
	}
}

func (a *app) forgetSession(p actor, bot, key string) {
	a.cancelPreparation(key)
	a.contextPlans.Delete(key)
	a.invalidateHost(p, "", bot, key)
	a.callsMu.Lock()
	for token, call := range a.calls {
		if call.Actor.UserID == p.UserID && call.Session == key {
			delete(a.calls, token)
		}
	}
	a.callsMu.Unlock()
}

func (a *app) finishPlainChat(p actor, key, turn, content, thinking string, succeeded bool, failureReason ...string) bool {
	return a.finishForegroundReply(p, key, turn, foregroundReplyID(key, turn), chatModelReply{Text: content, Thinking: thinking}, succeeded, failureReason...)
}

// Retry only the transaction. A failed COMMIT response can still mean the
// deterministic reply and its side effects are already durable.
func (a *app) finishForegroundReply(p actor, key, turn, replyID string, reply chatModelReply, succeeded bool, failureReason ...string) bool {
	stored, _ := a.persistReply(nil, p, key, turn, replyID, reply, succeeded, failureReason...)
	return stored
}
func (a *app) persistReply(host *hostTurn, p actor, key, turn, replyID string, reply chatModelReply, succeeded bool, failureReason ...string) (bool, string) {
	var stored, handoff bool
	var committed string
	for attempt := 0; ; attempt++ {
		err := func() (failure any) {
			defer func() { failure = recover() }()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			tx(ctx, a.db, func(t *sql.Tx) {
				userLock(ctx, t, p.UserID)
				if succeeded && exists(ctx, t, `SELECT 1 FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1 AND s.id=$2 AND m.turn_id=$3 AND m.id=$4 AND m.role='assistant' AND m.status='sent' AND NOT EXISTS(SELECT FROM decisions d WHERE (d.session_id,d.id)=(m.session_id,m.id)) AND NOT m.interrupted`, p.UserID, key, turn, replyID) {
					stored, committed = true, replyID
					return
				}
				if host != nil && !host.live(ctx, t) {
					return
				}
				if !succeeded {
					handoff = exists(ctx, t, deviceHandoff, key, turn)
					a.stopWorkers(ctx, t, p.UserID, "upstream_failed", turnWorkers, key, turn)
				} else if host != nil {
					reply.Text = a.searchRedact(a.sourceMask(ctx, t, p.UserID).text(reply.Text))
				}
				stored, committed = a.finishPlainChatMessageTx(ctx, t, p, key, turn, replyID, reply, succeeded, failureReason...)
				if stored && committed != "" && succeeded && host != nil && host.compaction != nil {
					recordContext(ctx, t, host.call, host.compaction)
				}
			})
			return nil
		}()
		if err == nil {
			break
		}
		if _, ok := err.(unstagedText); ok {
			panic(err)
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
		status, message = "completed", committed
	} else if handoff {
		status = "completed"
	} else if succeeded {
		status = "canceled"
	}
	a.chatStreams.finish(p.UserID, key, turn, status, message)
	a.collaborationDispatcher().signal()
	a.imDispatcher().signal()
	a.foregroundDispatcher().signal()
	return stored, message
}

// Keep the original device card as the receipt anchor, including after stop.
const deviceHandoff = `SELECT card.history_audience` + dispatchCard
const dispatchCard = ` FROM session_messages card
	WHERE card.session_id=$1 AND card.queue_input->>'activity_turn_id'=$2 AND card.queue_input ? 'device_dispatch'`

const handoffRequest = deviceHandoff + `
	 AND EXISTS(SELECT FROM task_cards r WHERE r.user_id=$3 AND r.origin_session_id=card.session_id
	  AND r.origin_message_id=card.id AND r.kind='request' AND r.to_kind='device'
	  AND (
	   (r.need_callback AND (r.status IN ('done','failed','canceled') OR EXISTS(SELECT FROM task_cards receipt
	    WHERE receipt.user_id=r.user_id AND receipt.reply_to_card_id=r.id AND receipt.kind='receipt' AND receipt.status='pending')))
	   OR EXISTS(SELECT FROM decisions d
	    WHERE (d.user_id,d.session_id,d.task_id,d.task_epoch)=(r.user_id,r.origin_session_id,r.task_id,r.task_epoch)
	     AND d.status='pending' AND (d.expires_at IS NULL OR d.expires_at>now())
	     AND CASE WHEN d.kind='worker-decision' THEN d.target_id=r.id
	              ELSE d.turn_id=$2 END)
	  )`

const settledHandoff = handoffRequest + `)`

// A fast receipt supersedes progress, but cannot speak for another task closed in this turn.
const supersededProgress = handoffRequest + ` AND NOT EXISTS(` + importantCompletion + ` AND i.id<>r.task_id))`

func recordReplyFailure(ctx context.Context, t *sql.Tx, session, turn, reason string) string {
	// Includes legacy in-flight rows after an upgrade. Delivery is final.
	exec(ctx, t, `UPDATE session_messages SET status='sent',error='' WHERE session_id=$1 AND turn_id=$2 AND role='user' AND status='sending'`, session, turn)
	var audience string
	err := t.QueryRowContext(ctx, deviceHandoff, session, turn).Scan(&audience)
	mustUnlessNoRows(err)
	if err == nil {
		var user string
		must(t.QueryRowContext(ctx, "SELECT user_id FROM bot_sessions WHERE id=$1", session).Scan(&user))
		if exists(ctx, t, settledHandoff, session, turn, user) {
			return ""
		}
		lang := userLanguage(ctx, t, user)
		note := localized(lang, "已提交设备任务，结果会另行汇报。", "Device tasks submitted. Results will be reported separately.")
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
		SELECT md5('reply-failure:'||m.id||':'||$2),$1,'assistant','',$3,'failed',$2,clock_timestamp(),m.webhook_origin,
			jsonb_strip_nulls(jsonb_build_object('failed_source',m.id,'source',m.queue_input->'source','retryable',
				NOT m.webhook_origin AND NOT (m.queue_input ? 'effect_attempted') AND coalesce(m.queue_input->'source'->>'kind','') NOT IN ('schedule','collaboration','admission')
				AND EXISTS(SELECT FROM bot_sessions s WHERE s.id=m.session_id AND `+workbenchSession+`)
				AND NOT EXISTS (SELECT FROM admissions WHERE id=m.id AND channel='internal')))
		FROM session_messages m WHERE m.session_id=$1 AND m.turn_id=$2 AND m.role='user' AND m.status='sent'
		AND NOT EXISTS (SELECT FROM session_messages a WHERE a.session_id=$1 AND a.turn_id=$2 AND a.role='assistant' AND a.status='sent' AND NOT EXISTS(SELECT FROM decisions d WHERE (d.session_id,d.id)=(a.session_id,a.id)) AND a.content<>'')
		AND NOT EXISTS (SELECT FROM `+deliveryCards+` q WHERE q.delivery_session_id=$1 AND q.turn_id=$2 AND q.kind<>'request')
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
 UNION ALL SELECT FROM session_messages WHERE session_id=$1 AND role='assistant' AND queue_input->>'activity_turn_id'=$2 AND NOT queue_input ? 'step_source'
 UNION ALL SELECT FROM task_cards WHERE target_session_id=$1 AND turn_id=$2 AND kind='request' AND from_kind='pai' AND status='done'
 UNION ALL SELECT FROM task_cards j WHERE j.target_session_id=$1 AND j.turn_id=$2 AND `+scheduleConclusion+`
 UNION ALL SELECT FROM task_cards c JOIN admissions a ON (a.user_id,a.id)=(c.user_id,c.grant_ref)
 JOIN items i ON (i.user_id,i.id,i.epoch)=(a.user_id,a.task_id,a.task_epoch)
 WHERE c.target_session_id=$1 AND c.turn_id=$2 AND i.status='done' AND a.outcome='succeeded'`, session, turn)
}

func (a *app) finishPlainChatMessageTx(ctx context.Context, t *sql.Tx, p actor, key, turn, replyID string, reply chatModelReply, succeeded bool, failureReason ...string) (bool, string) {
	content, thinking := reply.Text, reply.Thinking
	var generation int64
	err := t.QueryRowContext(ctx, `SELECT coalesce(active_turn_generation,engine_generation) FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3 AND active_turn_id=$4 AND (NOT $5 OR active_turn_expires_at IS NULL OR active_turn_expires_at>clock_timestamp()) FOR UPDATE`, p.UserID, p.Subject, key, turn, succeeded).Scan(&generation)
	if err == sql.ErrNoRows {
		return false, ""
	}
	must(err)
	if !succeeded {
		expireTopicSplit(ctx, t, p.UserID, key, turn)
		ingressOutcome(ctx, t, key, turn, "", "failed")
		reason := systemMessage(userLanguage(ctx, t, p.UserID), firstConfigured(append(failureReason, "回复失败，请重试")...))
		feedback := recordReplyFailure(ctx, t, key, turn, reason)
		exec(ctx, t, `UPDATE bot_sessions SET status=`+sessionInactiveStatus+`,active_turn_id=NULL,active_turn_expires_at=NULL,updated_at=now(),
			needs_you=skiff_session_pending(id),unread_count=unread_count+CASE WHEN $2 THEN 1 ELSE 0 END,
			last_message_at=CASE WHEN $2 THEN now() ELSE last_message_at END,last_message_preview=CASE WHEN $2 THEN $3 ELSE last_message_preview END WHERE id=$1`, key, feedback != "", textPreview(feedback, 160))
		finishWorkspaceClose(ctx, t, p.UserID, key, turn, false)
		return false, ""
	}

	// A receipt or pending owner decision supersedes the dispatching turn's progress.
	direct := !reply.background && reply.historyAudience == "" && exists(ctx, t, "SELECT FROM session_messages origin WHERE origin.session_id=$1 AND origin.turn_id=$2 AND "+ownerInput, key, turn)
	if exists(ctx, t, proposedInTurn, key, turn) || exists(ctx, t, supersededProgress, key, turn, p.UserID) {
		content = ""
	} else if direct {
		if silentReply(reply.Text) {
			reply.Text, thinking, reply.reported = "", "", nil
		}
		reply.linkResults(ctx, t, p.UserID, key, turn)
		content = reply.Text
	}
	important := false
	if strings.TrimSpace(content) != "" && reply.historyAudience == "" {
		important = exists(ctx, t, importantOutput, key, turn, p.UserID)
		if reply.background && !important && exists(ctx, t, `SELECT FROM `+deliveryCards+` c JOIN session_messages m ON m.id=c.origin_message_id
 WHERE c.user_id=$1 AND c.delivery_session_id=$2 AND c.turn_id=$3 AND c.kind='receipt' AND m.queue_input ? 'reported_by'`, p.UserID, key, turn) {
			// Never replay covered prose, including in the immediate publication
			// path. Only newly selected versions can produce a supplemental message.
			content, thinking, reply.beforeLinks = "", "", ""
			if len(reply.resources) > 0 {
				content = linkedReply("", selectedResults(ctx, t, p.UserID, key, turn, nil))
			}
		}
		if content != "" && reply.background && !reply.streamed && !important && exists(ctx, t, `SELECT FROM bot_sessions s WHERE s.id=$1 AND s.deleting_at IS NULL AND `+workbenchSession+`
 AND NOT EXISTS(SELECT FROM decisions WHERE session_id=$1 AND turn_id=$2 AND status='pending')
 AND NOT EXISTS(SELECT FROM task_cards WHERE target_session_id=$1 AND turn_id=$2 AND (grant_ref IS NOT NULL OR origin NOT IN ('owner_workbench','schedule')))`, key, turn) {
			// Only queue prose; rebuild generated links under the delivery lock.
			if len(reply.resources) > 0 {
				content = reply.beforeLinks
			}
			changed(ctx, t, "INSERT INTO pending_outputs(user_id,session_id,id,turn_id,body) VALUES($1,$2,$3,$4,$5)", p.UserID, key, replyID, turn, content)
			content = ""
		} else if direct {
			if _, _, body, refs := takeOutputs(ctx, t, p.UserID, key, content); body != "" {
				if reply.resources == nil {
					reply.resources = refs
				} else {
					maps.Copy(reply.resources, refs)
				}
				content = body
			}
		}
		if content != "" && (direct || reply.background) {
			content, reply.resources = a.linkPublished(ctx, t, p.UserID, key, content, reply.resources)
		}
	}
	var original any
	if reply.original != nil && overlong(content) {
		// All server-side links, redactions and pending reports must be included.
		if reply.original.Hash != digest(content) {
			panic(unstagedText(content))
		}
		original = string(mustJSON(reply.original))
		content = textOpening(content)
	}
	res, err := t.ExecContext(ctx, `UPDATE bot_sessions SET engine_handoff=NULL,status=CASE WHEN EXISTS(SELECT 1 FROM workers w WHERE w.user_id=bot_sessions.user_id AND w.session_id=bot_sessions.id AND w.status IN ('queued','running')) THEN 'running' ELSE 'idle' END,active_turn_id=NULL,active_turn_expires_at=NULL,needs_you=skiff_session_pending(id),unread_count=unread_count+($5<>'')::int,last_message_at=CASE WHEN $5<>'' THEN now() ELSE last_message_at END,last_message_preview=coalesce(nullif($5,''),last_message_preview),updated_at=now() WHERE `+chatSessionOwner+` AND id=$3 AND active_turn_id=$4`, p.UserID, p.Subject, key, turn, textPreview(content, 160))
	must(err)
	n, err := res.RowsAffected()
	must(err)
	// Deletion while a reply is in flight is final; never recreate the row.
	if n != 0 {
		// The input outlives a hidden or deleted answer. Commit its window
		// and completion evidence together with the reply, without a new event.
		state := "{}"
		if reply.normalBudget > 0 && strings.TrimSpace(content) != "" {
			stamp := digest(turn + ":" + strconv.FormatInt(generation, 10) + ":" + strconv.Itoa(reply.normalBudget))
			state = string(mustJSON(map[string]any{"context_generation": generation, "context_budget": reply.normalBudget, "context_budget_hash": stamp}))
		}
		exec(ctx, t, `UPDATE session_messages SET status='sent',error='',history_audience=$3,queue_input=queue_input||$4::jsonb||
			CASE WHEN $5 AND queue_input ? 'owner_workbench' THEN jsonb_build_object('upkeep_at',clock_timestamp()) ELSE '{}'::jsonb END
			WHERE session_id=$1 AND turn_id=$2 AND role='user' AND status IN ('sent','sending')`, key, turn, reply.historyAudience, state, strings.TrimSpace(content) != "")
		if strings.TrimSpace(content) != "" {
			changed(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,thinking,reply_to_message_id,turn_id,created_at,history_audience,important,queue_input) VALUES($1,$2,'assistant',$3,$4,(SELECT id FROM session_messages WHERE session_id=$2 AND role='user' AND turn_id=$5),$5,clock_timestamp(),$6,$7,jsonb_strip_nulls(jsonb_build_object('thinking_ms',$8::bigint,'resource_refs',$9::jsonb,'full_text',$10::jsonb)))`, replyID, key, content, thinking, turn, reply.historyAudience, important, reply.thinkingMS, string(mustJSON(reply.resources)), original)
			if direct {
				// Only IDs explicitly selected from this turn's offered receipts.
				for _, anchor := range reply.reported {
					exec(ctx, t, `UPDATE session_messages SET queue_input=queue_input||jsonb_build_object('reported_by',$3::text)
 WHERE session_id=$1 AND id=$2 AND NOT queue_input ? 'reported_by'`, key, anchor, replyID)
				}
			}
		} else {
			replyID = ""
		}
		ingressOutcome(ctx, t, key, turn, replyID, "succeeded")
		finishWorkspaceClose(ctx, t, p.UserID, key, turn, true)
		return true, replyID
	}
	return false, ""
}

func (a *app) writeChatModelReply(w http.ResponseWriter, ctx context.Context, p actor, key, messageID, replyID, text, thinking string, attachments []attachmentMetadata) {
	response := map[string]any{"text": text, "thinking": thinking, "session_id": key, "message_id": messageID,
		"attachments": attachments,
		"messages":    many(ctx, a.db, projectedMessages+`JOIN bot_sessions s ON s.id=m.session_id WHERE s.user_id=$1 AND s.id=$2 AND m.id IN ($3,$4) ORDER BY m.position`, p.UserID, key, messageID, replyID)}
	var pending sql.NullString
	if err := a.db.QueryRowContext(ctx, `SELECT `+publicQuestion+` FROM decisions d WHERE d.user_id=$1 AND d.session_id=$2 AND d.id=$3`, p.UserID, key, replyID).Scan(&pending); err == nil && pending.Valid {
		response["question_card"] = json.RawMessage(pending.String)
	}
	jsonOut(w, 200, response)
}
