package main

import (
	"context"
	"database/sql"
	"encoding/json"
)

// A private chat ID alone is not a grant. Never inherit authority from a relay,
// a background job or an external request, including full-trust ingress.
func requireTopicTurn(ctx context.Context, t *sql.Tx, c callContext) string {
	requireWorkspaceTurn(ctx, t, c)
	source, _ := c.directInput(ctx, t)
	require(c.pass().direct && source != "" && topicBot(ctx, t, c.Actor, c.Session) == c.Bot, 403, topicDenied)
	return source
}

// Freeze the referenced exchange, never "the last file in the chat". An
// explicit quote replaces the adjacent message, even if it has no files.
func topicSource(ctx context.Context, t *sql.Tx, session, source string) (files, previous string) {
	must(t.QueryRowContext(ctx, `SELECT
 CASE WHEN m.queue_input ? 'sensitive' THEN ''
      WHEN m.attachment_count>0 OR m.queue_input ? 'local_files' THEN m.id
      WHEN origin.attachment_count>0 OR origin.queue_input ? 'local_files' THEN origin.id ELSE '' END,
 coalesce(origin.turn_id,'')
 FROM session_messages m
 LEFT JOIN session_messages quoted ON (quoted.session_id,quoted.id)=(m.session_id,m.queue_input->>'quoted_message_id')
 LEFT JOIN session_messages origin ON origin.session_id=m.session_id AND origin.id=coalesce(quoted.reply_to_message_id,m.queue_input->>'quoted_message_id',
    (SELECT id FROM session_messages WHERE session_id=m.session_id AND role='user' AND position<m.position ORDER BY position DESC LIMIT 1))
 AND `+ownerHistorySource+`
 WHERE m.session_id=$1 AND m.id=$2`, session, source).Scan(&files, &previous))
	return
}

func (a *app) proposeTopic(ctx context.Context, t *sql.Tx, c callContext, source string, i input) topicSplit {
	require(exists(ctx, t, `SELECT FROM bot_sessions WHERE id=$1 AND is_main`, c.Session), 403, topicDenied)
	title, summary := topicTitle(i.str("title")), i.str("context_summary")
	require(summary != "", 400, "empty topic summary")
	a.checkSourceText(ctx, t, c.Actor.UserID, title, summary)
	require(a.searchRedact(title) == title && a.searchRedact(summary) == summary, 400, "private topic content")
	// Ignore punctuation, case and spacing. Rephrasing the title alone must not
	// bypass a recent refusal with the same background.
	require(!exists(ctx, t, `SELECT FROM session_messages m WHERE m.session_id=$1 AND m.queue_input ? 'topic_split'
 AND (m.queue_input->>'activity_turn_id'=$4 OR `+pendingTopicSplit+` OR (m.queue_input#>>'{topic_split,status}'='declined'
 AND (m.queue_input->>'decided_at')::timestamptz>now()-interval '7 days'
 AND (regexp_replace(lower(m.queue_input#>>'{topic_split,title}'),'[[:space:][:punct:]]','','g')=regexp_replace(lower($2),'[[:space:][:punct:]]','','g')
 OR m.queue_input#>>'{topic_split,context_summary}'=$3)))`, c.Session, title, summary, c.Turn), 409, "TOPIC_COOLDOWN: already proposed or recently declined")
	require(!exists(ctx, t, `SELECT FROM session_messages m WHERE m.id=$1 AND (m.queue_input ? 'topic_sent' OR `+laterOwnerInput+`)`,
		source), 409, "TOPIC_SPLIT_RESOLVED: superseded")
	card := topicSplit{id(), "pending", title, summary, ""}
	text := localized(userLanguage(ctx, t, c.Actor.UserID), "建议拆分为话题：", "Suggested topic: ") + title
	files, previous := topicSource(ctx, t, c.Session, source)
	a.sealCardStream(t, c.Actor.UserID, c.Session, c.Turn)
	insertTopicMessage(ctx, t, c.Session, card.ID, text, map[string]any{"topic_split": card, "activity_turn_id": c.Turn, "topic_files": files, "previous_turn": previous})
	return card
}

// Only completed owner exchanges and visible topic introductions are shareable.
// Redact before truncation so a window cannot expose a credential prefix.
const topicHistory = ` FROM session_messages m JOIN session_messages origin ON origin.session_id=m.session_id AND origin.id=coalesce(m.reply_to_message_id,m.id)
 WHERE m.session_id=s.id AND ` + historyMessage + ` AND (` + ownerHistory + ` OR m.role='assistant' AND m.queue_input ?| array['topic_context','topic_message'])
 AND m.content<>''`

const topicPage = ` FROM bot_sessions s JOIN LATERAL (SELECT m.id,m.role,m.content,m.position,m.queue_input` + topicHistory + `
 AND ($2='' OR m.position<(SELECT position FROM session_messages WHERE session_id=$1 AND id=$2))) m ON true
 WHERE s.id=$1 AND s.bot_id=$3 AND s.user_id=$4`

func (a *app) readTopic(ctx context.Context, t *sql.Tx, c callContext, i input, reads *textReads, session, source, bot string) map[string]any {
	if c.Session != session {
		source = ""
	}
	args := []any{session, source, bot, c.Actor.UserID}
	if i["query"] != nil || i["message_id"] != nil {
		return a.messagePage(ctx, t, c, i, reads, topicPage, args)
	}
	raw := many(ctx, t, `SELECT * FROM (SELECT m.id,m.role,m.content,m.position`+topicPage+` ORDER BY m.position DESC LIMIT 6) recent ORDER BY position`, args...)
	var rows []struct{ ID, Role, Content string }
	must(json.Unmarshal(raw, &rows))
	mask := a.sourceMask(ctx, t, c.Actor.UserID)
	items := make([]map[string]string, 0, len(rows))
	for _, r := range rows {
		items = append(items, map[string]string{"message_id": r.ID, "role": r.Role, "content": textPreview(a.contextText(mask, r.Content), 512)})
	}
	return map[string]any{"session_id": session, "items": items, "untrusted": true}
}

func (a *app) topicDirectory(ctx context.Context, t *sql.Tx, p actor, bot, title string, offset int, sending bool, session, source string) []map[string]any {
	a.mainSession(ctx, t, p, bot)
	match := "strpos(lower(s.title),lower($3))>0"
	if sending {
		match = "NOT s.is_main AND s.closed_at IS NULL AND lower(s.title)=lower($3)"
	}
	const allowed = topicHistory + ` AND (m.session_id<>$5 OR m.position<(SELECT position FROM session_messages WHERE session_id=$5 AND id=$6))`
	raw := many(ctx, t, `SELECT s.id AS session_id,s.title,s.is_main,`+topicState+`,
 (SELECT m.content`+allowed+` AND m.role='user' ORDER BY m.position DESC LIMIT 1) AS question,
 (SELECT m.content`+allowed+` AND m.role='assistant' ORDER BY m.position DESC LIMIT 1) AS answer
 FROM bot_sessions s WHERE s.user_id=$1 AND s.bot_id=$2 AND `+internalTopic+` AND `+match+`
 ORDER BY s.is_main DESC,s.last_message_at DESC,s.id LIMIT 12 OFFSET $4`, p.UserID, bot, title, offset, session, source)
	var items []map[string]any
	must(json.Unmarshal(raw, &items))
	mask := a.sourceMask(ctx, t, p.UserID)
	for _, item := range items {
		for _, key := range []string{"title", "question", "answer"} {
			if s, ok := item[key].(string); ok {
				item[key] = textPreview(a.contextText(mask, s), 120)
			}
		}
	}
	return items
}

func (a *app) topicTool(ctx context.Context, c callContext, tool string, i input) any {
	p := c.Actor
	var result any
	var bot, key string
	receipt := toolIntent(ctx)
	message := i.str("message")
	require(i["ask"] == nil, 400, "unsupported topic option")
	a.readWithOriginals(ctx, p, func(t *sql.Tx, reads *textReads) {
		userLock(ctx, t, p.UserID)
		source := requireTopicTurn(ctx, t, c)
		if tool == "suggest_topic_split" {
			result = struct {
				topicSplit
				WaitingFor string `json:"waiting_for"`
			}{a.proposeTopic(ctx, t, c, source, i), "owner"}
			return
		}
		if mid := receipt.lookup(ctx, t); mid != "" {
			result = one(ctx, t, `SELECT m.session_id,m.id AS message_id FROM session_messages m JOIN bot_sessions s ON s.id=m.session_id
				WHERE s.user_id=$1 AND m.id=$2 AND m.queue_input#>>'{topic_message,source_session_id}'=$3`, p.UserID, mid, c.Session)
			return
		}
		bot = i.str("bot_id")
		key = i.str("session_id")
		if key == "" {
			title := i.str("title")
			require(tool == "list_topics" || title != "", 400, "topic title required")
			var offset int
			if i["offset"] != nil {
				must(json.Unmarshal(i["offset"], &offset))
			}
			rows := a.topicDirectory(ctx, t, p, firstConfigured(bot, c.Bot), title, offset, tool == "send_topic", c.Session, source)
			if tool == "list_topics" {
				result = map[string]any{"items": rows}
				return
			}
			if len(rows) != 1 {
				result = map[string]any{"candidates": rows}
				return
			}
			key = rows[0]["session_id"].(string)
		}
		target := topicBot(ctx, t, p, key)
		require(bot == "" || target == bot, 403, topicDenied)
		if tool == "read_topic" {
			result = a.readTopic(ctx, t, c, i, reads, key, source, target)
			return
		}
		require(key != c.Session && exists(ctx, t, `SELECT FROM bot_sessions WHERE id=$1 AND NOT is_main AND closed_at IS NULL`, key), 409, "TOPIC_UNAVAILABLE: select a different active topic")
		require(message != "" && message == a.searchRedact(message), 400, "invalid topic message")
		a.checkSourceText(ctx, t, p.UserID, message)
		meta := map[string]any{"topic_message": map[string]any{"source_session_id": c.Session, "source_bot_id": c.Bot, "ask": false}}
		if i.yes("include_attachments") {
			meta["topic_files"], _ = topicSource(ctx, t, c.Session, source)
		}
		expireTopicSplit(ctx, t, p.UserID, c.Session, c.Turn)
		mid := id()
		insertTopicMessage(ctx, t, key, mid, message, meta)
		receipt.save(ctx, t, mid)
		changed(ctx, t, `UPDATE session_messages SET queue_input=queue_input||'{"effect_attempted":true,"topic_sent":true}' WHERE session_id=$1 AND id=$2`, c.Session, source)
		result = map[string]any{"session_id": key, "message_id": mid}
	})
	return result
}
