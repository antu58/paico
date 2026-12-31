package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
)

func chatDrafts(ctx context.Context, q querier, p actor, key string) json.RawMessage {
	var drafts []byte
	must(q.QueryRowContext(ctx, `SELECT `+sessionDraftAttachments+` FROM bot_sessions WHERE `+chatSessionOwner+` AND id=$3`, p.UserID, p.Subject, key).Scan(&drafts))
	return json.RawMessage(drafts)
}

// A retry starts a new fenced attempt on the existing user message. No
// attachment record or remote object is created. Repeat requests after a
// successful attempt return the original reply instead of invoking the CLI again.
const retrySource = `id=$2 OR queue_input->>'retried_anchor'=$2 OR id=(SELECT queue_input->>'failed_source' FROM session_messages WHERE session_id=$1 AND id=$2 AND role='assistant' AND status='failed')`

func (a *app) retryChatSession(w http.ResponseWriter, r *http.Request) {
	a.requireOwner(r)
	p, ctx, key := who(r), r.Context(), safeID(r.PathValue("id"))
	messageID := safeID(readInput(w, r).str("message_id"))
	turn := id()
	var bot, message, replyID, reply, thinking string
	var source, localFiles, canvasStates, original []byte
	metadata := make([]attachmentMetadata, 0)
	bot = a.chatSessionBot(ctx, a.db, p, key)
	j := &foregroundJob{p: p, session: key, bot: bot, turn: turn}
	err := a.db.QueryRowContext(ctx, "SELECT id FROM session_messages WHERE session_id=$1 AND role='user' AND ("+retrySource+")", key, messageID).Scan(&j.messageID)
	require(err != sql.ErrNoRows, 404, "message not found")
	must(err)
	if e := a.offerHost(ctx, j, "direct"); e.code != "" {
		panic(e)
	}
	tx(ctx, a.db, func(t *sql.Tx) {
		userLock(ctx, t, p.UserID)
		bot = a.requireWritableChat(ctx, t, p, key)
		var messageStatus string
		var oldTurn sql.NullString
		var expectedAttachments int
		var webhookOrigin, collaborationOrigin bool
		active, _ := lockChatSession(ctx, t, p, key)
		// Keep the last consumed attempt key for replay, but never start the
		// next attempt in response to a delayed click on an older failure.
		requested := messageID
		must(t.QueryRowContext(ctx, `SELECT id,content,status,turn_id,attachment_count,webhook_origin,queue_input->'source',queue_input->'local_files',queue_input->'canvas_states',CASE WHEN NOT queue_input ? 'sensitive' THEN queue_input->'full_text' END,NOT (`+foregroundOwned+`)
            FROM session_messages m WHERE session_id=$1 AND role='user'
 AND (`+retrySource+`) FOR UPDATE`, key, requested).
			Scan(&messageID, &message, &messageStatus, &oldTurn, &expectedAttachments, &webhookOrigin, &source, &localFiles, &canvasStates, &original, &collaborationOrigin))
		require(!exists(ctx, t, "SELECT 1 FROM "+deliveryCards+" c WHERE user_id=$1 AND delivery_session_id=$2 AND id=$3", p.UserID, key, messageID), 409, "回执正在排队重试")
		require(!webhookOrigin, 409, "入站 Webhook 请从接入入口测试或由外部系统重发；如需执行任务，请在会话中明确提出")
		rows, err := t.QueryContext(ctx, `SELECT `+attachmentColumns+` FROM session_attachments WHERE user_id=$1 AND session_id=$2 AND bot_id=$3 AND message_id=$4 ORDER BY created_at,id`, p.UserID, key, bot, messageID)
		must(err)
		var selected []chatAttachment
		func() {
			defer rows.Close()
			for rows.Next() {
				meta, e := scanAttachment(rows)
				must(e)
				require(!meta.Deleting, 409, "附件正在删除，请完成会话删除")
				selected = append(selected, meta)
				metadata = append(metadata, meta.attachmentMetadata)
			}
			must(rows.Err())
		}()
		require(oldTurn.Valid || messageStatus == "failed", 409, "该消息不是可重试的对话请求")
		require(len(selected) == expectedAttachments && !exists(ctx, t, `SELECT FROM session_messages WHERE session_id=$1 AND id=$2 AND queue_input->'local_files' @> '[{"cleared":true}]'`, key, messageID), 409, "ATTACHMENT_CLEARED: 文件已清理，请重新上传。")
		failure := exists(ctx, t, `SELECT 1 FROM session_messages WHERE session_id=$1 AND queue_input->>'failed_source'=$2 AND role='assistant' AND status='failed' AND (id=$3 OR $2=$3) AND queue_input->>'retryable'='true'`, key, messageID, requested)
		if messageStatus == "sent" && !failure {
			err := t.QueryRowContext(ctx, `SELECT id,content,thinking FROM session_messages WHERE session_id=$1 AND reply_to_message_id=$2 AND role='assistant' AND status='sent' AND NOT EXISTS(SELECT FROM decisions d WHERE (d.session_id,d.id)=(session_messages.session_id,session_messages.id)) AND NOT interrupted`, key, messageID).Scan(&replyID, &reply, &thinking)
			require(err != sql.ErrNoRows, 409, "此消息没有可重放的正式回复，请查看原任务")
			must(err)
			return
		}
		require(!exists(ctx, t, "SELECT FROM admissions WHERE user_id=$1 AND id=$2 AND channel='internal'", p.UserID, messageID), 409, "请核对原任务结果")
		require(!collaborationOrigin, 409, "请通过原协作单重新发送")
		require(exists(ctx, t, `SELECT FROM session_messages origin WHERE id=$1 AND NOT (queue_input ? 'effect_attempted')
            AND ((`+ownerInput+`) OR queue_input#>>'{source,kind}' NOT IN ('schedule','admission'))`, messageID), 409, "请核对原任务结果，如需继续请重新发送")
		require(exists(ctx, t, `SELECT FROM bot_sessions s WHERE s.id=$1 AND `+workbenchSession, key), 409, "请在原连接器对话重新发送消息")
		require(!exists(ctx, t, deviceHandoff, key, oldTurn.String), 409, localized(userLanguage(ctx, t, p.UserID), "设备任务已提交，请查看任务卡。", "Device work already submitted. Check the task card."))
		require(!exists(ctx, t, `SELECT FROM session_messages WHERE session_id=$1 AND status='queued' AND NOT(queue_input ? 'canceling') UNION ALL SELECT FROM `+deliveryCards+` c WHERE delivery_session_id=$1 AND status='pending'`, key), 409, localized(userLanguage(ctx, t, p.UserID), "请在当前队列处理完后重试。", "Retry when the conversation queue is empty."))
		require((failure || messageStatus == "failed") && !active, 409, "当前回复仍在处理中")
		require(messageID == j.messageID, 409, "retry source changed")
		if e := a.recheckHost(ctx, t, j); e.code != "" {
			panic(e)
		}
		j.message = message
		j.expectedAttachments = expectedAttachments
		j.options = input{"local_files": localFiles, "canvas_states": canvasStates, "full_text": original}
		a.activateHost(ctx, t, j)
		exec(ctx, t, `DELETE FROM session_messages WHERE session_id=$1 AND (
  (role='assistant' AND status='failed' AND queue_input->>'failed_source'=$2)
  OR (queue_input->>'activity_turn_id'=$3 AND
    ((role='assistant' AND queue_input->>'step_source'=$2) OR (role='system' AND queue_input ? 'tool_steps'))))`, key, messageID, oldTurn)
		changed(ctx, t, `UPDATE session_messages SET status='sent',turn_id=$2,error='',queue_input=queue_input||jsonb_build_object('host_connection_id',$4::text,'host_epoch',$5::bigint,'retried_anchor',$6::text) WHERE id=$1 AND session_id=$3 AND status IN ('sent','failed')`, messageID, turn, key, j.host.frame.ConnectionID, j.host.frame.HostEpoch, requested)
	})
	if replyID == "" {
		go a.startHost(j)
		jsonOut(w, 202, a.chatAccepted(ctx, a.db, j))
		return
	}
	a.writeChatModelReply(w, ctx, p, key, messageID, replyID, reply, thinking, metadata)
}
