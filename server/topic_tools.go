package main

import (
	"context"
	"database/sql"
	"encoding/json"
)

// A private chat ID alone is not a grant. Never inherit authority from a relay,
// a background job or an external request, including full-trust ingress.
func requireTopicTurn(ctx context.Context, t *sql.Tx, c callContext) {
	requireWorkspaceTurn(ctx, t, c)
	source, _ := c.directInput(ctx, t)
	require(c.pass().direct && source != "" && topicBot(ctx, t, c.Actor, c.Session) == c.Bot, 403, topicDenied)
}

func (a *app) proposeTopic(ctx context.Context, t *sql.Tx, c callContext, i input) topicSplit {
	require(exists(ctx, t, `SELECT FROM bot_sessions WHERE id=$1 AND is_main`, c.Session), 403, topicDenied)
	title, summary := topicTitle(i.str("title")), i.str("context_summary")
	require(summary != "", 400, "empty topic summary")
	a.checkSourceText(ctx, t, c.Actor.UserID, title, summary)
	require(a.searchRedact(title) == title && a.searchRedact(summary) == summary, 400, "private topic content")
	// Ignore punctuation, case and spacing. Rephrasing the title alone must not
	// bypass a recent refusal with the same background.
	require(!exists(ctx, t, `SELECT FROM session_messages m WHERE m.session_id=$1 AND m.queue_input ? 'topic_split'
 AND (m.queue_input#>>'{topic_split,status}'='pending' OR (m.queue_input#>>'{topic_split,status}'='declined'
 AND (m.queue_input->>'decided_at')::timestamptz>now()-interval '7 days'
 AND (regexp_replace(lower(m.queue_input#>>'{topic_split,title}'),'[[:space:][:punct:]]','','g')=regexp_replace(lower($2),'[[:space:][:punct:]]','','g')
 OR m.queue_input#>>'{topic_split,context_summary}'=$3)))`, c.Session, title, summary), 409, "TOPIC_COOLDOWN: already proposed or recently declined")
	card := topicSplit{id(), "pending", title, summary, ""}
	text := localized(userLanguage(ctx, t, c.Actor.UserID), "建议拆分为话题：", "Suggested topic: ") + title
	insertTopicMessage(ctx, t, c.Session, card.ID, text, map[string]any{"topic_split": card, "activity_turn_id": c.Turn})
	return card
}

// Only completed owner exchanges and visible topic introductions are shareable.
// Redact before truncation so a window cannot expose a credential prefix.
const topicHistory = ` FROM session_messages m JOIN session_messages origin ON origin.session_id=m.session_id AND origin.id=coalesce(m.reply_to_message_id,m.id)
 WHERE m.session_id=s.id AND ` + historyMessage + ` AND (` + ownerHistory + ` OR m.role='assistant' AND m.queue_input ?| array['topic_context','topic_message'])
 AND length(m.content) BETWEEN 1 AND 16384`

func (a *app) topicExcerpts(ctx context.Context, t *sql.Tx, user, session string) []json.RawMessage {
	raw := many(ctx, t, `SELECT m.role,m.content FROM bot_sessions s JOIN LATERAL (SELECT m.role,m.content,m.created_at,m.id`+topicHistory+` ORDER BY m.created_at DESC,m.id DESC LIMIT 6) m ON true WHERE s.user_id=$1 AND s.id=$2 ORDER BY m.created_at,m.id`, user, session)
	var rows []struct{ Role, Content string }
	must(json.Unmarshal(raw, &rows))
	mask := a.sourceMask(ctx, t, user)
	result := make([]json.RawMessage, 0, len(rows))
	for _, row := range rows {
		result = append(result, mustJSON(map[string]string{"role": row.Role, "content": textPreview(a.searchRedact(mask.text(row.Content)), 512)}))
	}
	return result
}

func (a *app) topicDirectory(ctx context.Context, t *sql.Tx, p actor, bot, title string, offset int) []map[string]any {
	a.mainSession(ctx, t, p, bot)
	raw := many(ctx, t, `SELECT s.id AS session_id,s.title,s.is_main,`+topicState+`,
 (SELECT m.content`+topicHistory+` AND m.role='user' ORDER BY m.created_at DESC,m.id DESC LIMIT 1) AS question,
 (SELECT m.content`+topicHistory+` AND m.role='assistant' ORDER BY m.created_at DESC,m.id DESC LIMIT 1) AS answer
 FROM bot_sessions s WHERE s.user_id=$1 AND s.bot_id=$2 AND `+internalTopic+` AND strpos(lower(s.title),lower($3))>0
 ORDER BY s.is_main DESC,s.last_message_at DESC,s.id LIMIT 12 OFFSET $4`, p.UserID, bot, title, offset)
	var items []map[string]any
	must(json.Unmarshal(raw, &items))
	mask := a.sourceMask(ctx, t, p.UserID)
	for _, item := range items {
		for _, key := range []string{"title", "question", "answer"} {
			if s, ok := item[key].(string); ok {
				item[key] = textPreview(a.searchRedact(mask.text(s)), 120)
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
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		requireTopicTurn(ctx, t, c)
		if tool == "suggest_topic_split" {
			result = struct {
				topicSplit
				WaitingFor string `json:"waiting_for"`
			}{a.proposeTopic(ctx, t, c, i), "owner"}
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
			rows := a.topicDirectory(ctx, t, p, firstConfigured(bot, c.Bot), title, offset)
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
			result = map[string]any{"session_id": key, "items": a.topicExcerpts(ctx, t, p.UserID, key)}
			return
		}
		require(key != c.Session && exists(ctx, t, `SELECT FROM bot_sessions WHERE id=$1 AND closed_at IS NULL`, key), 409, "TOPIC_UNAVAILABLE: select a different open conversation")
		require(message != "" && message == a.searchRedact(message), 400, "invalid topic message")
		a.checkSourceText(ctx, t, p.UserID, message)
		if mid := receipt.lookup(ctx, t); mid != "" {
			result = one(ctx, t, `SELECT session_id,id AS message_id FROM session_messages WHERE id=$1 AND session_id=$2`, mid, key)
			return
		}
		meta := map[string]string{"source_session_id": c.Session, "source_bot_id": c.Bot}
		mid := id()
		insertTopicMessage(ctx, t, key, mid, message, map[string]any{"topic_message": meta})
		receipt.save(ctx, t, mid)
		changed(ctx, t, `UPDATE session_messages SET queue_input=queue_input||'{"effect_attempted":true}' WHERE session_id=$1 AND turn_id=$2 AND role='user'`, c.Session, c.Turn)
		result = map[string]any{"session_id": key, "message_id": mid}
	})
	return result
}
