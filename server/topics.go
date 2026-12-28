package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"
)

// Direct connector threads and their separate owner admission chats are both external.
const internalConversation = workbenchSession + ` AND s.connector_id IS NULL AND s.deleting_at IS NULL
 AND NOT EXISTS(SELECT FROM task_cards c WHERE c.user_id=s.user_id AND c.id=s.collaboration_id AND c.origin IN ('external_im','external_webhook'))
 AND NOT EXISTS(SELECT FROM admissions a WHERE a.user_id=s.user_id AND a.session_id=s.id AND a.channel IN ('im','webhook'))`
const internalTopic = internalConversation + ` AND s.activated_at IS NOT NULL AND NOT s.attachment_only`
const topicBusy = "TOPIC_BUSY: active work or pending decision"
const topicDenied = "TOPIC_ACCESS_DENIED: private owner conversation required"
const mainProtected = "MAIN_SESSION_FIXED: main session cannot be archived or deleted"
const topicState = `CASE WHEN is_main THEN NULL WHEN closed_at IS NULL THEN 'active' ELSE 'archived' END AS topic_status`
const topicSelect = `SELECT ` + chatSessionColumns + `,` + topicState + chatSessionFrom + `WHERE user_id=$1 AND id=$2`

func requireNotMain(ctx context.Context, q querier, user, key string) {
	require(!exists(ctx, q, `SELECT FROM bot_sessions WHERE user_id=$1 AND id=$2 AND is_main`, user, key), 409, mainProtected)
}

// All callers hold userLock. Never elect again merely because a topic became newer.
func (a *app) mainSession(ctx context.Context, t *sql.Tx, p actor, bot string) string {
	require(a.owner(ctx, t, p) && exists(ctx, t, `SELECT FROM bots WHERE user_id=$1 AND id=$2 AND deleted_at IS NULL AND deleting_at IS NULL`, p.UserID, bot), 403, topicDenied)
	var key string
	err := t.QueryRowContext(ctx, `SELECT id FROM bot_sessions WHERE user_id=$1 AND bot_id=$2 AND is_main`, p.UserID, bot).Scan(&key)
	if err == nil {
		return key
	}
	mustUnlessNoRows(err)
	err = t.QueryRowContext(ctx, `SELECT s.id FROM bot_sessions s WHERE s.user_id=$1 AND s.bot_id=$2 AND `+internalTopic+`
 AND s.closed_at IS NULL AND s.source_bot_id IS NULL ORDER BY s.last_message_at DESC,s.id LIMIT 1 FOR UPDATE`, p.UserID, bot).Scan(&key)
	if err == sql.ErrNoRows {
		key = id()
		exec(ctx, t, `INSERT INTO bot_sessions(id,user_id,bot_id,title,is_main) VALUES($1,$2,$3,$4,true)`, key, p.UserID, bot, localized(userLanguage(ctx, t, p.UserID), "主会话", "Main"))
	} else {
		must(err)
		changed(ctx, t, `UPDATE bot_sessions SET is_main=true,updated_at=now() WHERE id=$1`, key)
	}
	return key
}

func topicTitle(s string) string {
	require(s != "" && len([]rune(s)) <= sessionTitleLimit && !strings.ContainsRune(s, 0), 400, "INVALID_SESSION_TITLE: expected 1–60 characters")
	return s
}
func createTopic(ctx context.Context, t *sql.Tx, user, bot, title string) string {
	key := id()
	exec(ctx, t, `INSERT INTO bot_sessions(id,user_id,bot_id,title,title_customized) VALUES($1,$2,$3,$4,true)`, key, user, bot, title)
	return key
}
func archivedTopic(status string) bool {
	require(status == "active" || status == "archived", 400, "INVALID_TOPIC_STATUS: active or archived required")
	return status == "archived"
}
func (a *app) topics(w http.ResponseWriter, r *http.Request) {
	p, ctx, bot := who(r), r.Context(), safeID(r.PathValue("id"))
	var result any
	status := 200
	w.Header().Set("Cache-Control", "private, no-store")
	var title string
	if r.Method == http.MethodPost {
		i := readInput(w, r)
		scheduleFields(i, "title")
		title = topicTitle(i.str("title"))
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		main := a.mainSession(ctx, t, p, bot)
		if title != "" {
			key := createTopic(ctx, t, p.UserID, bot, title)
			result, status = one(ctx, t, topicSelect, p.UserID, key), 201
			return
		}
		q := strictQuery(r, "status", "limit", "offset")
		archived := archivedTopic(firstConfigured(q.Get("status"), "active"))
		limit, e := strconv.Atoi(firstConfigured(q.Get("limit"), "4"))
		offset, e2 := strconv.Atoi(firstConfigured(q.Get("offset"), "0"))
		require(e == nil && e2 == nil && limit > 0 && limit <= 100 && offset >= 0, 400, "INVALID_TOPIC_PAGE: limit 1–100 and offset >= 0 required")
		var items []json.RawMessage
		raw := many(ctx, t, `SELECT `+chatSessionColumns+`,`+topicState+chatSessionFrom+`WHERE id IN (
   SELECT s.id FROM bot_sessions s WHERE s.user_id=$1 AND s.bot_id=$2 AND NOT s.is_main AND (s.closed_at IS NOT NULL)=$3 AND `+internalTopic+chatSessionRecent+` LIMIT $4 OFFSET $5)`+chatSessionRecent, p.UserID, bot, archived, limit+1, offset)
		must(json.Unmarshal(raw, &items))
		result = map[string]any{"main_session": one(ctx, t, topicSelect, p.UserID, main), "items": items[:min(limit, len(items))], "has_more": len(items) > limit}
	})
	jsonOut(w, status, result)
}

func (a *app) updateTopic(w http.ResponseWriter, r *http.Request) {
	ctx, p, key := r.Context(), who(r), safeID(r.PathValue("id"))
	i := readInput(w, r)
	scheduleFields(i, "status")
	jsonOut(w, 200, a.changeTopic(ctx, p, key, archivedTopic(i.str("status")), nil))
}

func (a *app) changeTopic(ctx context.Context, p actor, key string, archived bool, guard func(*sql.Tx)) json.RawMessage {
	var result json.RawMessage
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		if guard != nil {
			guard(t)
		}
		bot := topicBot(ctx, t, p, key)
		require(key != a.mainSession(ctx, t, p, bot), 409, mainProtected)
		require(!archived || sessionCanClose(ctx, t, p.UserID, key), 409, topicBusy)
		exec(ctx, t, `UPDATE bot_sessions SET closed_at=CASE WHEN $2 THEN now() END,updated_at=now() WHERE id=$1 AND (closed_at IS NOT NULL)<>$2`, key, archived)
		result = one(ctx, t, topicSelect, p.UserID, key)
	})
	return result
}
func topicBot(ctx context.Context, q querier, p actor, key string) string {
	bot := lookupTopicBot(ctx, q, p, key)
	require(bot != "", 403, topicDenied)
	return bot
}

func lookupTopicBot(ctx context.Context, q querier, p actor, key string) string {
	return lookupConversationBot(ctx, q, p, key, internalTopic)
}

func lookupConversationBot(ctx context.Context, q querier, p actor, key, scope string) string {
	var bot string
	err := q.QueryRowContext(ctx, `SELECT s.bot_id FROM bot_sessions s WHERE `+chatSessionOwner+` AND s.id=$3 AND `+scope+`
 AND EXISTS(SELECT FROM bots b WHERE b.user_id=s.user_id AND b.id=s.bot_id AND b.deleted_at IS NULL AND b.deleting_at IS NULL)`, p.UserID, p.Subject, key).Scan(&bot)
	mustUnlessNoRows(err)
	return bot
}

type topicSplit struct {
	ID      string `json:"proposal_id"`
	Status  string `json:"status"`
	Title   string `json:"title"`
	Summary string `json:"context_summary"`
	Session string `json:"session_id,omitempty"`
}

const proposedInTurn = `SELECT FROM session_messages WHERE session_id=$1 AND queue_input->>'activity_turn_id'=$2 AND queue_input ? 'topic_split'
 AND position>(SELECT position FROM session_messages WHERE session_id=$1 AND turn_id=$2 AND role='user' LIMIT 1)`

// Old sessions can contain a pending suggestion superseded before expiry
// was recorded. The first read and a concurrent decision must agree.
const laterOwnerInput = `EXISTS(SELECT FROM session_messages later WHERE later.session_id=m.session_id AND later.position>m.position
 AND later.role='user' AND later.queue_input ? 'owner_workbench')`
const publicTopicSplit = `(CASE WHEN m.queue_input @> '{"topic_split":{"status":"pending"}}' AND ` + laterOwnerInput + `
 THEN (m.queue_input->'topic_split')||'{"status":"expired"}' ELSE m.queue_input->'topic_split' END)`
const pendingTopicSplit = publicTopicSplit + `->>'status'='pending'`

// Expiry is terminal but is not a decline (no seven-day cooldown).
func expireTopicSplit(ctx context.Context, t *sql.Tx, user, session, turn string) {
	exec(ctx, t, `WITH expired AS (UPDATE session_messages SET queue_input=jsonb_set(queue_input,'{topic_split,status}','"expired"'),content=$3
 WHERE session_id=$1 AND ($2='' OR queue_input->>'activity_turn_id'=$2) AND queue_input#>>'{topic_split,status}'='pending'
 AND position>(SELECT position FROM session_messages WHERE session_id=$1 AND role='user' AND queue_input ? 'owner_workbench' ORDER BY position DESC LIMIT 1)
 RETURNING id)
 UPDATE bot_sessions SET last_message_preview=$3,updated_at=clock_timestamp() WHERE id=$1
 AND (SELECT id FROM session_messages WHERE session_id=$1 ORDER BY position DESC LIMIT 1) IN (SELECT id FROM expired)`,
		session, turn, localized(userLanguage(ctx, t, user), "拆分建议已失效", "Topic suggestion expired"))
}

func (a *app) decideTopicSplit(w http.ResponseWriter, r *http.Request) {
	ctx, p, main := r.Context(), who(r), safeID(r.PathValue("id"))
	i := readInput(w, r)
	scheduleFields(i, "proposal_id", "decision", "title")
	proposal, decision := i.str("proposal_id"), i.str("decision")
	require(validID.MatchString(proposal) && (decision == "accept" || decision == "decline" && i["title"] == nil), 400, "INVALID_TOPIC_DECISION: invalid proposal or decision")
	result := map[string]any{}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		bot := topicBot(ctx, t, p, main)
		var raw []byte
		var files string
		err := t.QueryRowContext(ctx, `SELECT `+publicTopicSplit+`,coalesce(queue_input->>'topic_files','') FROM session_messages m WHERE session_id=$1 AND id=$2 AND role='assistant' AND queue_input ? 'topic_split'
   AND EXISTS(SELECT FROM bot_sessions WHERE id=$1 AND is_main) FOR UPDATE`, main, proposal).Scan(&raw, &files)
		require(err != sql.ErrNoRows, 404, "TOPIC_SPLIT_NOT_FOUND: proposal unavailable")
		must(err)
		var card topicSplit
		must(json.Unmarshal(raw, &card))
		require(card.Status == "pending", 409, "TOPIC_SPLIT_RESOLVED: proposal already decided")
		lang := userLanguage(ctx, t, p.UserID)
		card.Status = "declined"
		text := localized(lang, "留在主会话", "Kept in main chat")
		if decision == "accept" {
			if i["title"] != nil {
				card.Title = topicTitle(i.str("title"))
			}
			card.Status = "accepted"
			card.Session = createTopic(ctx, t, p.UserID, bot, card.Title)
			text = localized(lang, "已拆分为话题：", "Split into topic: ") + card.Title
			opening := map[string]string{"proposal_id": proposal, "source_session_id": main, "context_summary": card.Summary}
			insertTopicMessage(ctx, t, card.Session, id(), card.Summary, map[string]any{"topic_context": opening, "topic_files": files})
			moveTopicWork(ctx, t, p.UserID, bot, main, proposal, card.Session)
			var target map[string]any
			must(json.Unmarshal(one(ctx, t, topicSelect, p.UserID, card.Session), &target))
			messages, before := historyPage(ctx, t, p.UserID, card.Session, 30)
			target["messages"], target["next_before_cursor"], target["has_more"] = messages, before, before != ""
			result["session_id"], result["session"] = card.Session, target
		}
		changed(ctx, t, `UPDATE session_messages SET content=$3,queue_input=queue_input||jsonb_build_object('topic_split',$4::jsonb,'decided_at',clock_timestamp()) WHERE session_id=$1 AND id=$2`, main, proposal, text, string(mustJSON(card)))
		exec(ctx, t, `UPDATE bot_sessions SET last_message_preview=CASE WHEN
          (SELECT id FROM session_messages WHERE session_id=$1 ORDER BY position DESC LIMIT 1)=$2 THEN $3 ELSE last_message_preview END,updated_at=clock_timestamp() WHERE id=$1`, main, proposal, textPreview(text, 160))
		result["topic_split"] = card
	})
	jsonOut(w, 200, result)
}

func insertTopicMessage(ctx context.Context, t *sql.Tx, session, key, body string, meta map[string]any) {
	exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content,queue_input,created_at) VALUES($1,$2,'assistant',$3,$4,clock_timestamp())`, key, session, body, string(mustJSON(meta)))
	changed(ctx, t, `UPDATE bot_sessions SET last_message_at=clock_timestamp(),last_message_preview=$2,updated_at=now() WHERE id=$1`, session, textPreview(body, 160))
}

// A card routed through main must keep its original reply address. Under
// userLock, give each participating main chat one topic per task.
func ensureCollaborationTopic(ctx context.Context, t *sql.Tx, user, bot, session, task, card, title string) {
	key := id()
	var code string
	err := t.QueryRowContext(ctx, `INSERT INTO bot_sessions(id,user_id,bot_id,title,collaboration_id)
 SELECT $1,$2,$3,$4,$5 FROM bot_sessions s
 WHERE s.user_id=$2 AND s.bot_id=$3 AND s.id=$6 AND s.is_main AND `+internalTopic+`
 AND NOT EXISTS(SELECT FROM bot_sessions b JOIN task_cards c ON (c.user_id,c.id)=(b.user_id,b.collaboration_id)
 WHERE b.user_id=$2 AND b.bot_id=$3 AND c.task_id=$7 AND b.deleting_at IS NULL)
 RETURNING (SELECT code FROM items WHERE user_id=$2 AND id=$7)`, key, user, bot, textPreview(title, sessionTitleLimit), card, session, task).Scan(&code)
	if err == sql.ErrNoRows {
		return
	}
	must(err)
	insertTopicMessage(ctx, t, key, id(), code+" · "+title, map[string]any{"topic_message": map[string]string{"source_session_id": session, "source_bot_id": bot}})
}
