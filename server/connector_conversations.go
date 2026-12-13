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
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, m.UserID)
		if !exists(ctx, t, `SELECT 1 FROM connectors c JOIN bots b ON (b.user_id,b.id)=(c.user_id,c.bot_id)
			WHERE c.user_id=$1 AND c.id=$2 AND c.kind=$3 AND c.bot_id=$4 AND c.app_id=$7 AND c.enabled AND b.deleting_at IS NULL AND b.deleted_at IS NULL
			AND (COALESCE(c.config->'allowed_senders','[]')='[]'::jsonb OR c.config->'allowed_senders' ?| ARRAY[$5,$6])`, m.UserID, m.ConnectorID, m.Kind, m.BotID, m.SenderID, m.SenderOpenID, m.AppID) {
			return
		}
		if exists(ctx, t, `SELECT 1 FROM connector_inbox WHERE user_id=$1 AND connector_id=$2 AND external_message_id=$3`, m.UserID, m.ConnectorID, m.MessageID) {
			return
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
				title = "新会话"
			}
			d := a.platformChatDefaults()
			exec(ctx, t, `INSERT INTO bot_sessions(id,user_id,bot_id,connector_id,connector_kind,external_chat_id,title,chat_engine,chat_model,chat_thinking) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`, session, m.UserID, m.BotID, m.ConnectorID, m.Kind, m.ChatID, title, d.Engine, d.Model, d.Thinking)
		}
		exec(ctx, t, `INSERT INTO connector_conversations(user_id,bot_id,connector_id,external_chat_id,chat_type,session_id) VALUES($1,$2,$3,$4,$5,$6)
			ON CONFLICT(user_id,connector_id,external_chat_id) DO UPDATE SET session_id=EXCLUDED.session_id,last_activity_at=clock_timestamp(),chat_type=EXCLUDED.chat_type`,
			m.UserID, m.BotID, m.ConnectorID, m.ChatID, m.ChatType, session)
		state, reply := "queued", ""
		if fresh && body == "" {
			state, reply = "reply", newIMConfirmation
			exec(ctx, t, `INSERT INTO session_messages(id,session_id,role,content) VALUES($1,$2,'assistant',$3)`, id(), session, reply)
			exec(ctx, t, `UPDATE bot_sessions SET last_message_preview=$2 WHERE id=$1`, session, reply)
		}
		var sentAt any
		if !m.SentAt.IsZero() {
			sentAt = m.SentAt
		}
		exec(ctx, t, `INSERT INTO connector_inbox(user_id,bot_id,connector_id,session_id,external_chat_id,external_message_id,reply_id,sender_id,body,state,reply_text,source_app_id,sent_at)
			VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,COALESCE($13,clock_timestamp()))`, m.UserID, m.BotID, m.ConnectorID, session, m.ChatID, m.MessageID, m.ReplyID, firstConfigured(m.SenderOpenID, m.SenderID), body, state, reply, m.AppID, sentAt)
	})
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

// Every external capability is tied to the enabled connector and the leased turn,
// including tool requests from a model that was running when the owner disabled it.
func (a *app) authorizeIMTool(ctx context.Context, call callContext, tool string) {
	collaborationCapability(ctx, a.db, call)
	switch tool {
	case "route_to_active_task_session", "forward_to_session", "schedule_turn_valid", "list_workers", "inspect_worker_progress", "cancel_worker", "list_collaborations", "cancel_collaboration", "send_to_bot",
		"list_connectors", "send_connector_message", "lookup_bots", "lookup_projects", "list_project_active_tasks", "list_project_tasks", "lookup_nodes",
		"list_skills", "list_recommended_skills", "dispatch_worker", "run_on_node":
	default:
		fail(http.StatusForbidden, "tool not permitted in an IM conversation")
	}
}

// Show assigned, shared project tasks to direct IM and forwarding-enabled
// webhooks. Never include session titles, prompts, activity results or files.
func (a *app) connectorRoutingContext(ctx context.Context, user, bot, session string, webhook bool) string {
	var routing string
	if !webhook {
		if !exists(ctx, a.db, "SELECT 1 FROM connector_conversations WHERE user_id=$1 AND bot_id=$2 AND session_id=$3 AND chat_type='p2p'", user, bot, session) {
			return ""
		}
		work := many(ctx, a.db, `SELECT id,status,session_id FROM workers WHERE user_id=$1 AND bot_id=$2 AND status IN `+collaborationActive+`
  UNION ALL SELECT id,status,CASE WHEN from_bot_id=$2 THEN origin_session_id ELSE target_session_id END
  FROM bot_collaborations WHERE user_id=$1 AND (from_bot_id=$2 OR to_bot_id=$2) AND status IN `+collaborationActive+` LIMIT 100`, user, bot)
		routing = "当前任务定位信息：" + string(work) + "\n"
	}
	tasks := many(ctx, a.db, `SELECT i.id,i.code,i.status,i.session_id,p.code AS project_code,left(i.title,120) AS title,left(i.description,240) AS description,
 ARRAY(SELECT w.id FROM workers w WHERE w.user_id=i.user_id AND w.task_id=i.id AND w.bot_id=i.bot_id ORDER BY w.updated_at DESC LIMIT 5) AS worker_ids
 FROM items i JOIN projects p ON (p.user_id,p.id)=(i.user_id,i.project_id)
 JOIN bots b ON (b.user_id,b.id)=(i.user_id,i.bot_id)
 WHERE i.user_id=$1 AND i.bot_id=$2 AND i.status IN `+taskActive+`
 AND (b.kind='secretary' OR EXISTS(SELECT 1 FROM project_bots pb WHERE (pb.user_id,pb.project_id,pb.bot_id)=(i.user_id,i.project_id,i.bot_id))
 OR EXISTS(SELECT 1 FROM project_group_bots gb WHERE (gb.user_id,gb.group_id,gb.bot_id)=(i.user_id,p.group_id,i.bot_id)))
 ORDER BY i.updated_at DESC LIMIT 50`, user, bot)
	return routing + "本派派项目任务：" + a.connectorText(string(tasks), "") + "\n\n"
}
