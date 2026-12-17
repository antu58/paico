package main

import (
	"context"
	"database/sql"
	"fmt"
	"net/http"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/antu58/paico/server/internal/connector"
)

type imDispatchContextKey struct{}

const newIMConfirmation = "已为你开启新会话，请直接发消息。"

func splitIMCommand(body string) (string, bool) {
	body = strings.TrimSpace(body)
	for _, cmd := range []string{"/new", "新开会话", "开启新会话"} {
		rest, ok := strings.CutPrefix(body, cmd)
		if !ok {
			continue
		}
		if rest == "" {
			return "", true
		}
		first, _ := utf8.DecodeRuneInString(rest)
		if cmd != "/new" || unicode.IsSpace(first) || strings.ContainsRune("：:", first) {
			return strings.TrimLeftFunc(rest, func(r rune) bool { return unicode.IsSpace(r) || strings.ContainsRune("：:,，", r) }), true
		}
	}
	return body, false
}

// SubmitIM returns after PostgreSQL commits both the message ID and its session.
// Redelivery of an old /new must never create another conversation.
func (a *app) SubmitIM(ctx context.Context, m connector.Inbound) (err error) {
	defer func() {
		if v := recover(); v != nil {
			if cause, ok := v.(error); ok {
				err = fmt.Errorf("IM admission: %w", cause)
			} else {
				err = fmt.Errorf("IM admission: %T", v)
			}
		}
	}()
	body, fresh := splitIMCommand(m.Text)
	if (body == "" && !fresh) || len(body) > 32<<10 || m.MessageID == "" || m.ReplyID == "" || m.ChatID == "" ||
		(m.Kind != "wechat" && m.Kind != "feishu") || (m.ChatType != "p2p" && m.ChatType != "group") {
		return connector.ErrInvalidEvent
	}
	for _, v := range []string{body, m.ChatID, m.MessageID, m.ReplyID, m.SenderOpenID, m.SenderID, m.AppID, m.UserID, m.BotID, m.ConnectorID} {
		if strings.IndexByte(v, 0) >= 0 || !utf8.ValidString(v) {
			return connector.ErrInvalidEvent
		}
	}
	var verification *connector.Delivery
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, m.UserID)
		if !activeUser(ctx, t, m.UserID) || !exists(ctx, t, `SELECT 1 FROM connectors c JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.bot_id)
			WHERE c.user_id=$1 AND c.id=$2 AND c.kind=$3 AND c.bot_id=$4 AND c.app_id=$7 AND c.enabled AND b.deleting_at IS NULL AND b.deleted_at IS NULL
			AND (COALESCE(c.config->'allowed_senders','[]')='[]'::jsonb OR c.config->'allowed_senders' ?| ARRAY[$5,$6])`, m.UserID, m.ConnectorID, m.Kind, m.BotID, m.SenderID, m.SenderOpenID, m.AppID) {
			return
		}
		sender := firstConfigured(m.SenderOpenID, m.SenderID)
		request := digest(string(mustJSON([]string{m.AppID, m.ChatID, m.ChatType, sender, m.ReplyID, m.Text})))
		var previous string
		prior := t.QueryRowContext(ctx, "SELECT request_digest FROM connector_inbox WHERE user_id=$1 AND connector_id=$2 AND external_message_id=$3", m.UserID, m.ConnectorID, m.MessageID).Scan(&previous)
		mustUnlessNoRows(prior)
		if prior == nil {
			require(previous == "" || previous == request, 409, "conflicting message id")
			return
		}
		require(!exists(ctx, t, `SELECT FROM connector_inbox WHERE user_id=$1 AND connector_id=$2 AND received_at>now()-interval '1 minute' OFFSET 59`, m.UserID, m.ConnectorID), 429, "too many incoming messages")
		require(!exists(ctx, t, `SELECT FROM connector_inbox WHERE user_id=$1 AND connector_id=$2 AND received_at>clock_timestamp()-interval '1 minute' OFFSET 119`, m.UserID, m.ConnectorID), 429, "too many messages")
		body = a.connectorText(body, "")
		var mode, bound, chat string
		var revision int64
		must(t.QueryRowContext(ctx, `SELECT trust_mode,bound_sender,bound_chat,policy_revision FROM connectors WHERE user_id=$1 AND id=$2`, m.UserID, m.ConnectorID).Scan(&mode, &bound, &chat, &revision))
		if mode == fullTrust && (sender != bound || m.ChatID != chat || m.ChatType != "p2p") {
			mode = requireApproval
		}
		if sender == "" {
			mode = requireApproval
		}
		var session string
		var reusable bool
		err := t.QueryRowContext(ctx, `SELECT s.id,c.last_activity_at > clock_timestamp()-interval '12 hours' AND s.closed_at IS NULL AND s.deleting_at IS NULL
			FROM connector_conversations c JOIN bot_sessions s ON s.id=c.session_id
			WHERE c.user_id=$1 AND c.connector_id=$2 AND c.external_chat_id=$3 FOR UPDATE OF s,c`,
			m.UserID, m.ConnectorID, m.ChatID).Scan(&session, &reusable)
		if err != sql.ErrNoRows {
			must(err)
		}
		if fresh || !reusable {
			if session != "" {
				exec(ctx, t, `UPDATE bot_sessions SET closed_at=COALESCE(closed_at,clock_timestamp()),updated_at=now() WHERE id=$1`, session)
			}
			session = id()
			title := textPreview(body, 24)
			if title == "" {
				title = localizedSessionTitle(ctx, t, m.UserID, "")
			}
			d := a.platformChatDefaults()
			exec(ctx, t, `INSERT INTO bot_sessions(id,user_id,bot_id,connector_id,connector_kind,external_chat_id,title,chat_engine,chat_model,chat_thinking) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, session, m.UserID, m.BotID, m.ConnectorID, m.Kind, m.ChatID, title, d.Engine, d.Model, d.Thinking)
		}
		exec(ctx, t, `INSERT INTO connector_conversations(user_id,bot_id,connector_id,external_chat_id,chat_type,session_id) VALUES($1,$2,$3,$4,$5,$6)
			ON CONFLICT(user_id,connector_id,external_chat_id) DO UPDATE SET session_id=EXCLUDED.session_id,last_activity_at=clock_timestamp(),chat_type=EXCLUDED.chat_type`,
			m.UserID, m.BotID, m.ConnectorID, m.ChatID, m.ChatType, session)
		state, reply := "waiting", ""
		var binding any
		if body == "/bind" {
			state = "done"
			if m.ChatType == "p2p" && sender != "" {
				code := id()[:16]
				binding = digest(code)
				verification = &connector.Delivery{AppID: m.AppID, ChatID: m.ChatID, ReplyID: m.ReplyID, DeliveryID: id(), Text: localized(userLanguage(ctx, t, m.UserID), "本人私聊验证码（5 分钟有效）：", "Private chat code (5 minutes): ") + code}
			}
		}
		if fresh && body == "" {
			state, reply = "reply", localized(userLanguage(ctx, t, m.UserID), newIMConfirmation, "New chat started. Send a message anytime.")
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)`, id(), session, reply)
			exec(ctx, t, `UPDATE bot_sessions SET last_message_preview=$2 WHERE id=$1`, session, reply)
		}
		var sentAt any
		if !m.SentAt.IsZero() {
			sentAt = m.SentAt
		}
		var source string
		must(t.QueryRowContext(ctx, `INSERT INTO connector_inbox(user_id,bot_id,connector_id,session_id,external_chat_id,external_message_id,reply_id,sender_id,body,state,reply_text,source_app_id,sent_at,request_digest,chat_type,binding_digest,policy_revision)
 VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,COALESCE($13,clock_timestamp()),$14,$15,$16,$17) RETURNING seq::text`, m.UserID, m.BotID, m.ConnectorID, session, m.ChatID, m.MessageID, m.ReplyID, sender, body, state, reply, m.AppID, sentAt, request, m.ChatType, binding, revision).Scan(&source))
		if state == "waiting" {
			a.intake(ctx, t, m.UserID, m.BotID, "im", m.ConnectorID, source, session, mode, sender, body)
		}
	})
	if verification != nil {
		return a.imDispatcher().send(ctx, m.UserID, m.ConnectorID, *verification)
	}
	a.foregroundDispatcher().signal()
	a.imDispatcher().signal()
	return nil
}

func (a *app) closeChatSession(w http.ResponseWriter, r *http.Request) {
	ctx, p, session := r.Context(), who(r), safeID(r.PathValue("id"))
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		a.chatSessionBot(ctx, t, p, session)
		closeSessionTx(ctx, t, p.UserID, session)
	})
	jsonOut(w, http.StatusOK, a.chatPreferenceRow(one(ctx, a.db, `SELECT `+chatSessionColumns+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, session)))
}
